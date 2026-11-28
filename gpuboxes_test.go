// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"strings"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// fakeGPUBuffers stands in for device buffers in CPU tests: placeholder
// buffers whose size and usage Validate reads from the map.
func fakeGPUBuffers(t *testing.T, info map[*wgpu.Buffer]gpuBufferFacts) {
	t.Helper()
	saved := gpuBufferInfo
	gpuBufferInfo = func(b *wgpu.Buffer) gpuBufferFacts { return info[b] }
	t.Cleanup(func() { gpuBufferInfo = saved })
}

func boxBounds(min, max nt3dmath.Vec3) nt3dmath.AABB {
	var b nt3dmath.AABB
	b.Include(min)
	b.Include(max)
	return b
}

// placeholderGPUBoxes is a valid GPUBoxes over placeholder buffers.
func placeholderGPUBoxes(t *testing.T, capacity uint32) *GPUBoxes {
	t.Helper()
	records, indirect := new(wgpu.Buffer), new(wgpu.Buffer)
	fakeGPUBuffers(t, map[*wgpu.Buffer]gpuBufferFacts{
		records:  {size: uint64(capacity) * GPUBoxRecordBytes, usage: gputypes.BufferUsageStorage},
		indirect: {size: GPUBoxIndirectBytes, usage: gputypes.BufferUsageStorage | gputypes.BufferUsageIndirect},
	})
	return &GPUBoxes{Records: records, Indirect: indirect, Capacity: capacity, Bounds: boxBounds(nt3dmath.Vec3{X: -1, Y: -1, Z: -1}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})}
}

// Validate takes GPU boxes whose buffers, usages, sizes, capacity and bounds
// are right, and returns ErrGPUBoxes for each one that is wrong.
func TestGPUBoxesValidate(t *testing.T) {
	records, indirect, small, plain := new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer)
	storage := gputypes.BufferUsageStorage
	fakeGPUBuffers(t, map[*wgpu.Buffer]gpuBufferFacts{
		records:  {size: 10 * GPUBoxRecordBytes, usage: storage | gputypes.BufferUsageCopyDst},
		indirect: {size: GPUBoxIndirectBytes, usage: storage}, // Indirect usage is not required.
		small:    {size: GPUBoxIndirectBytes - 4, usage: storage},
		plain:    {size: 1 << 20, usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageIndirect},
	})
	bounds := boxBounds(nt3dmath.Vec3{}, nt3dmath.Vec3{X: 1, Y: 2, Z: 3})
	valid := GPUBoxes{Records: records, Indirect: indirect, Capacity: 10, Bounds: bounds}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid GPU boxes: %v", err)
	}
	if got := GPUBoxRecordBytes; got != 48 {
		t.Fatalf("GPUBoxRecordBytes = %d, want 48", got)
	}
	if got := GPUBoxIndirectBytes; got != 16 {
		t.Fatalf("GPUBoxIndirectBytes = %d, want 16", got)
	}
	with := func(edit func(*GPUBoxes)) *GPUBoxes {
		b := valid
		edit(&b)
		return &b
	}
	cases := map[string]*GPUBoxes{
		"nil":                       nil,
		"nil records":               with(func(b *GPUBoxes) { b.Records = nil }),
		"nil indirect":              with(func(b *GPUBoxes) { b.Indirect = nil }),
		"zero capacity":             with(func(b *GPUBoxes) { b.Capacity = 0 }),
		"records past capacity":     with(func(b *GPUBoxes) { b.Capacity = 11 }),
		"records without storage":   with(func(b *GPUBoxes) { b.Records = plain; b.Capacity = 1 }),
		"indirect without storage":  with(func(b *GPUBoxes) { b.Indirect = plain }),
		"indirect too small":        with(func(b *GPUBoxes) { b.Indirect = small }),
		"no bounds":                 with(func(b *GPUBoxes) { b.Bounds = nt3dmath.AABB{} }),
		"capacity past GPUBoxLimit": with(func(b *GPUBoxes) { b.Capacity = GPUBoxLimit() + 1 }),
	}
	for name, b := range cases {
		if err := b.Validate(); !errors.Is(err, ErrGPUBoxes) {
			t.Errorf("%s: Validate = %v, want ErrGPUBoxes", name, err)
		}
		if b != nil {
			if err := (Geometry{GPUBoxes: b}).Validate(); !errors.Is(err, ErrGPUBoxes) {
				t.Errorf("%s: Geometry.Validate = %v, want ErrGPUBoxes", name, err)
			}
		}
	}
	// A records buffer bigger than the capacity is fine: only the capacity is bound.
	if err := with(func(b *GPUBoxes) { b.Capacity = 3 }).Validate(); err != nil {
		t.Fatalf("records larger than capacity: %v", err)
	}
}

// GPUBoxes.Validate holds the capacity to GPUBoxLimit, MaxBindingLimit's
// worth of records, and not to BindingLimit: a capacity past the default
// 128 MiB binding validates (the session device's limit is checked at
// Encode), and one whose records pass MaxBindingLimit does not.
func TestGPUBoxesValidateBindingContract(t *testing.T) {
	if BindingLimit() != DefaultBindingLimit {
		t.Fatalf("BindingLimit() = %d, want the default", BindingLimit())
	}
	if GPUBoxLimit() != MaxBindingLimit/GPUBoxRecordBytes {
		t.Fatalf("GPUBoxLimit() = %d", GPUBoxLimit())
	}
	above := uint32(DefaultBindingLimit/GPUBoxRecordBytes + 1)
	if err := placeholderGPUBoxes(t, above).Validate(); err != nil {
		t.Errorf("capacity %d past the default binding: %v", above, err)
	}
	if err := placeholderGPUBoxes(t, GPUBoxLimit()).Validate(); err != nil {
		t.Errorf("capacity GPUBoxLimit: %v", err)
	}
	over := placeholderGPUBoxes(t, GPUBoxLimit()+1)
	if uint64(over.Capacity)*GPUBoxRecordBytes <= MaxBindingLimit {
		t.Fatal("GPUBoxLimit()+1 records fit MaxBindingLimit")
	}
	if err := over.Validate(); !errors.Is(err, ErrGPUBoxes) {
		t.Errorf("capacity past MaxBindingLimit: Validate = %v, want ErrGPUBoxes", err)
	}
}

// GPU boxes are a geometry's only content, so it stays one draw: anything
// else alongside them is ErrGPUBoxes.
func TestGPUBoxesExclusive(t *testing.T) {
	gb := placeholderGPUBoxes(t, 4)
	if err := (Geometry{GPUBoxes: gb}).Validate(); err != nil {
		t.Fatalf("GPU boxes alone: %v", err)
	}
	red := color.RGBA{255, 0, 0, 255}
	tri := []Vertex{{Position: nt3dmath.Vec3{}}, {Position: nt3dmath.Vec3{X: 1}}, {Position: nt3dmath.Vec3{Y: 1}}}
	cases := map[string]Geometry{
		"boxes":       {Boxes: []Box{{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: red}}},
		"points":      {Points: []Point{{Radius: 2, Color: red}}},
		"mesh":        {Vertices: tri, Indices: []uint32{0, 1, 2}},
		"lines":       {Lines: tri[:2]},
		"arrows":      {Arrows: []Arrow{{End: nt3dmath.Vec3{X: 1}, Color: red}}},
		"material":    {Material: &Material{}},
		"drop shadow": {DropShadow: DropShadow{Strength: .5}},
		"outline":     {Outline: OutlineStyle{Width: 2, Color: red}},
		// The GPU pick pass skips a displaced or billboarded draw, so boxes
		// with either would draw and never be picked.
		"displacement": {Displacement: &VertexDisplacement{}},
		"billboard":    {Billboard: &Billboard{}},
		"light map UV": {LightMapUV: []UV{{}}},
		"wire grid":    {WireGrid: [2]int{2, 2}},
		"point style":  {PointStyle: PointStyle{ToonBands: 3}},
		"line width":   {LineWidth: 2},
	}
	for name, g := range cases {
		g.GPUBoxes = gb
		if err := g.Validate(); !errors.Is(err, ErrGPUBoxes) {
			t.Errorf("GPU boxes with %s: Validate = %v, want ErrGPUBoxes", name, err)
		}
	}
	// Geometry operations cannot reach the boxes' records.
	if _, err := TransformGeometry(Geometry{GPUBoxes: gb}, nt3dmath.Translation(nt3dmath.Vec3{X: 1})); !errors.Is(err, ErrGPUBoxes) {
		t.Errorf("TransformGeometry = %v, want ErrGPUBoxes", err)
	}
	if _, err := MergeGeometry(Geometry{GPUBoxes: gb}, Geometry{Boxes: cases["boxes"].Boxes}); !errors.Is(err, ErrGPUBoxes) {
		t.Errorf("MergeGeometry = %v, want ErrGPUBoxes", err)
	}
	if _, err := Clip(Geometry{GPUBoxes: gb}, gb.Bounds); !errors.Is(err, ErrGPUBoxes) {
		t.Errorf("Clip = %v, want ErrGPUBoxes", err)
	}
	if _, err := NewSharedGeometry(Geometry{GPUBoxes: gb}); err == nil {
		t.Error("NewSharedGeometry accepted GPU boxes")
	}
}

// The caller's bounds are the geometry's: a scene node's bounds, through
// its transform, for culling, camera fit, and shadow fitting. The scene
// keeps the GPUBoxes value it was given, not the caller's struct.
func TestGPUBoxesBounds(t *testing.T) {
	gb := placeholderGPUBoxes(t, 4)
	if b := GeometryBounds(Geometry{GPUBoxes: gb}); !b.IsValid() || b.Min != gb.Bounds.Min || b.Max != gb.Bounds.Max {
		t.Fatalf("GeometryBounds = %+v, want %+v", b, gb.Bounds)
	}
	s := NewScene()
	id, err := s.SetGeometry("gpu", Geometry{GPUBoxes: gb})
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 5})))
	recorded := gb.Capacity
	gb.Capacity = 99 // The caller's struct, after the set.
	f, err := s.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	g := f.Draws[0].Geometry
	if g.GPUBoxes == nil || g.GPUBoxes == gb || g.GPUBoxes.Capacity != recorded {
		t.Fatalf("frame GPU boxes = %+v, want a copy with capacity %d", g.GPUBoxes, recorded)
	}
	if g.Bounds.Min != gb.Bounds.Min || g.Bounds.Max != gb.Bounds.Max {
		t.Fatalf("frame bounds = %+v, want the caller's %+v", g.Bounds, gb.Bounds)
	}
	world := g.Bounds.Transformed(f.Draws[0].World)
	if world.Min.X != 4 || world.Max.X != 6 {
		t.Fatalf("world bounds = %+v, want x 4..6", world)
	}
	// Culled when the bounds leave the view, as any geometry is.
	f.Cull = true
	f.Draws[0].World = nt3dmath.Translation(nt3dmath.Vec3{X: 1e4})
	if f.drawn(1)[0] {
		t.Fatal("GPU boxes outside the view were not culled")
	}
}

// The software and wireframe renderers, and CPU picking, have no records
// to read: they draw and pick none of the GPU boxes. (The geometry's bounds
// still count in camera and shadow fitting; this scene has no shadows and
// a fixed camera, so the images match the scene without it.)
func TestSoftwareSkipsGPUBoxes(t *testing.T) {
	gb := placeholderGPUBoxes(t, 4)
	red := color.RGBA{220, 30, 20, 255}
	build := func(withGPU bool) (*Scene, Frame) {
		s := NewScene()
		_, err := s.SetGeometry("cpu", Geometry{Boxes: []Box{{Min: nt3dmath.Vec3{X: -2, Y: -.5, Z: -.5}, Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: red, Datum: 7}}})
		check(t, err)
		if withGPU {
			_, err = s.SetGeometry("gpu", Geometry{GPUBoxes: gb})
			check(t, err)
		}
		f, err := s.Frame(DefaultCamera(), 96, 64)
		check(t, err)
		return s, f
	}
	s, with := build(true)
	_, without := build(false)
	got, err := RenderSoftware(with)
	check(t, err)
	want, err := RenderSoftware(without)
	check(t, err)
	if string(got.Image.Pix) != string(want.Image.Pix) {
		t.Fatal("software render drew something for GPU boxes")
	}
	wireGot, err := RenderWireframe(with, 48, 24)
	check(t, err)
	wireWant, err := RenderWireframe(without, 48, 24)
	check(t, err)
	if wireGot != wireWant {
		t.Fatal("wireframe drew something for GPU boxes")
	}
	if strings.TrimSpace(wireGot) == "" {
		t.Fatal("wireframe drew nothing at all; the comparison proves nothing")
	}
	// The GPU boxes' bounds fill the view's center; a pick there misses.
	if hit := s.Pick(DefaultCamera(), with, 48, 32, 1); hit != nil && hit.Datum != 7 {
		t.Fatalf("CPU pick hit %+v inside GPU boxes", hit)
	}
}

// GPUBoxRecordWGSL declares the record and its packer, for callers'
// compute shaders.
func TestGPUBoxRecordWGSL(t *testing.T) {
	for _, want := range []string{"struct GPUBoxRecord {", "-> GPUBoxRecord", "fn pack_gpu_box(", "bitcast<f32>(datum)", "rgba_srgb.rgb, 0.0)"} {
		if !strings.Contains(GPUBoxRecordWGSL, want) {
			t.Errorf("GPUBoxRecordWGSL lacks %q", want)
		}
	}
	if strings.Contains(GPUBoxRecordWGSL, "Item") {
		t.Error("GPUBoxRecordWGSL declares Item, a name caller shaders use")
	}
}

// A node that draws GPU boxes is drawn: a frame's stats count it as a drawn
// instance, though the boxes' number is the GPU's to know, and a level of
// detail that holds only GPU boxes counts in its node's bounds.
func TestGPUBoxesCountAsDrawn(t *testing.T) {
	gb := placeholderGPUBoxes(t, 4)
	s := NewScene()
	_, err := s.SetGeometry("boxes", Geometry{GPUBoxes: gb})
	check(t, err)
	c := DefaultCamera()
	f, err := s.Frame(c, 64, 64)
	check(t, err)
	if st := f.Stats(); st.DrawnInstances != 1 || st.Triangles != 0 {
		t.Errorf("stats = %+v, want one drawn instance of no counted triangles", st)
	}
	if !hasPrimitives(&Geometry{GPUBoxes: gb}) {
		t.Error("a geometry of GPU boxes has nothing to draw")
	}
}

// A hand-built frame's geometry is told apart by what it holds: one with
// GPU boxes, one without, and one with other GPU boxes are three, so a
// session does not keep drawing boxes a frame no longer has.
func TestManualSignatureTellsGPUBoxesApart(t *testing.T) {
	a, b := placeholderGPUBoxes(t, 4), placeholderGPUBoxes(t, 4)
	if manualSig(Geometry{GPUBoxes: a}) == manualSig(Geometry{}) {
		t.Error("a geometry with GPU boxes has the signature of an empty one")
	}
	if manualSig(Geometry{GPUBoxes: a}) == manualSig(Geometry{GPUBoxes: b}) {
		t.Error("two geometries of different GPU boxes share a signature")
	}
	// Told by their buffers, not by the pointer a caller may make anew.
	again := *a
	if manualSig(Geometry{GPUBoxes: a}) != manualSig(Geometry{GPUBoxes: &again}) {
		t.Error("the same GPU boxes, held twice, have two signatures")
	}
}
