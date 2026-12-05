// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func placeholderGPUPoints(t *testing.T, capacity uint32, withItems bool) *GPUPoints {
	t.Helper()
	records, items, indirect := new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer)
	info := map[*wgpu.Buffer]gpuBufferFacts{
		records:  {size: uint64(capacity) * GPUPointRecordBytes, usage: gputypes.BufferUsageStorage},
		indirect: {size: GPUPointIndirectBytes, usage: gputypes.BufferUsageStorage | gputypes.BufferUsageIndirect},
	}
	var itemsBuf *wgpu.Buffer
	if withItems {
		info[items] = gpuBufferFacts{size: max(16, uint64(capacity)*4), usage: gputypes.BufferUsageStorage}
		itemsBuf = items
	}
	fakeGPUBuffers(t, info)
	return &GPUPoints{
		Records:  records,
		Items:    itemsBuf,
		Indirect: indirect,
		Capacity: capacity,
		Bounds:   boxBounds(nt3dmath.Vec3{X: -2, Y: -2, Z: -2}, nt3dmath.Vec3{X: 2, Y: 2, Z: 2}),
	}
}

// GPUPoints.Validate checks caller point records, optional item index buffers
// (such as nt3dclod.GPU.Items), indirect arguments, capacities, and bounds,
// returning ErrGPUPoints for any fault.
func TestGPUPointsValidate(t *testing.T) {
	records, items, indirect, smallItems, smallInd, plain := new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer), new(wgpu.Buffer)
	storage := gputypes.BufferUsageStorage
	fakeGPUBuffers(t, map[*wgpu.Buffer]gpuBufferFacts{
		records:    {size: 10 * GPUPointRecordBytes, usage: storage | gputypes.BufferUsageCopyDst},
		items:      {size: 10 * 4, usage: storage | gputypes.BufferUsageCopySrc},
		indirect:   {size: GPUPointIndirectBytes, usage: storage},
		smallItems: {size: 3 * 4, usage: storage},
		smallInd:   {size: GPUPointIndirectBytes - 4, usage: storage},
		plain:      {size: 1 << 20, usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageIndirect},
	})
	if GPUPointRecordBytes != 20 {
		t.Fatalf("GPUPointRecordBytes = %d, want 20", GPUPointRecordBytes)
	}
	if GPUPointIndirectBytes != 16 {
		t.Fatalf("GPUPointIndirectBytes = %d, want 16", GPUPointIndirectBytes)
	}
	if GPUPointLimit() != MaxPointIndex {
		t.Fatalf("GPUPointLimit() = %d, want %d", GPUPointLimit(), MaxPointIndex)
	}

	bounds := boxBounds(nt3dmath.Vec3{X: -1, Y: -1, Z: -1}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	valid := GPUPoints{Records: records, Items: items, Indirect: indirect, Capacity: 10, Bounds: bounds}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid indexed GPUPoints: %v", err)
	}
	dense := GPUPoints{Records: records, Indirect: indirect, Capacity: 10, Bounds: bounds}
	if err := dense.Validate(); err != nil {
		t.Fatalf("valid dense GPUPoints: %v", err)
	}
	subItems := GPUPoints{Records: records, Items: smallItems, Indirect: indirect, Capacity: 10, ItemsCapacity: 3, Bounds: bounds}
	if err := subItems.Validate(); err != nil {
		t.Fatalf("valid GPUPoints with smaller ItemsCapacity: %v", err)
	}

	with := func(edit func(*GPUPoints)) *GPUPoints {
		p := valid
		edit(&p)
		return &p
	}
	cases := map[string]*GPUPoints{
		"nil":                          nil,
		"nil records":                  with(func(p *GPUPoints) { p.Records = nil }),
		"nil indirect":                 with(func(p *GPUPoints) { p.Indirect = nil }),
		"zero capacity":                with(func(p *GPUPoints) { p.Capacity = 0 }),
		"records too small":            with(func(p *GPUPoints) { p.Capacity = 11 }),
		"items too small":              with(func(p *GPUPoints) { p.Items = smallItems }),
		"items without storage":        with(func(p *GPUPoints) { p.Items = plain }),
		"items capacity without items": with(func(p *GPUPoints) { p.Items = nil; p.ItemsCapacity = 4 }),
		"records without storage":      with(func(p *GPUPoints) { p.Records = plain; p.Capacity = 1 }),
		"indirect without storage":     with(func(p *GPUPoints) { p.Indirect = plain }),
		"indirect too small":           with(func(p *GPUPoints) { p.Indirect = smallInd }),
		"invalid bounds":               with(func(p *GPUPoints) { p.Bounds = nt3dmath.AABB{} }),
		"capacity past GPUPointLimit":  with(func(p *GPUPoints) { p.Capacity = GPUPointLimit() + 1 }),
		"itemsCap past GPUPointLimit":  with(func(p *GPUPoints) { p.ItemsCapacity = GPUPointLimit() + 1 }),
	}
	for name, p := range cases {
		if err := p.Validate(); !errors.Is(err, ErrGPUPoints) {
			t.Errorf("%s: Validate = %v, want ErrGPUPoints", name, err)
		}
		if p != nil {
			if err := (Geometry{GPUPoints: p}).Validate(); !errors.Is(err, ErrGPUPoints) {
				t.Errorf("%s: Geometry.Validate = %v, want ErrGPUPoints", name, err)
			}
		}
	}

	// Capacity past DefaultBindingLimit (128 MiB / 20 = 6,710,886) up to GPUPointLimit (16,777,216) validates.
	above := uint32(DefaultBindingLimit/GPUPointRecordBytes + 100)
	if err := placeholderGPUPoints(t, above, true).Validate(); err != nil {
		t.Fatalf("capacity %d past DefaultBindingLimit: %v", above, err)
	}
}

// Geometry with GPUPoints accepts HardPoint/SoftPoint, PixelUnits/WorldUnits,
// OpaqueBlend/AdditiveBlend, ToonBands, and SoftDistance, while refusing CPU
// primitives, AlphaBlend, GaussianPoint, sprites, and geometry transforms.
func TestGPUPointsGeometryExclusivityAndPointStyle(t *testing.T) {
	gp := placeholderGPUPoints(t, 8, true)
	for _, style := range []PointStyle{
		{},
		{Shape: HardPoint, Units: WorldUnits, Blend: OpaqueBlend, ToonBands: 4},
		{Shape: SoftPoint, Units: PixelUnits, Blend: AdditiveBlend, SoftDistance: 0.25},
		{Shape: SoftPoint, Units: WorldUnits, Blend: AdditiveBlend, ToonBands: 3},
	} {
		if err := (Geometry{GPUPoints: gp, PointStyle: style}).Validate(); err != nil {
			t.Errorf("PointStyle %+v rejected: %v", style, err)
		}
	}

	tex, err := NewTexture(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	check(t, err)
	redPt := color.RGBA{R: 255, A: 255}
	for name, g := range map[string]Geometry{
		"with CPU points": {GPUPoints: gp, Points: []Point{{Position: nt3dmath.Vec3{}, Radius: 2, Color: redPt}}},
		"with GPUBoxes":   {GPUPoints: gp, GPUBoxes: placeholderGPUBoxes(t, 2)},
		"with material":   {GPUPoints: gp, Material: &Material{}},
		"with AlphaBlend": {GPUPoints: gp, PointStyle: PointStyle{Blend: AlphaBlend}},
		"with Gaussian":   {GPUPoints: gp, PointStyle: PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend}},
		"with sprite":     {GPUPoints: gp, PointStyle: PointStyle{Texture: tex}},
		"with Precise":    {GPUPoints: gp, PointStyle: PointStyle{Precise: true}},
		"with SHDCOnly":   {GPUPoints: gp, PointStyle: PointStyle{SHDCOnly: true}},
	} {
		if err := g.Validate(); !errors.Is(err, ErrGPUPoints) {
			t.Errorf("%s: Geometry.Validate = %v, want ErrGPUPoints", name, err)
		}
	}

	g := Geometry{GPUPoints: gp}
	if _, err := TransformGeometry(g, nt3dmath.Identity()); !errors.Is(err, ErrGPUPoints) {
		t.Errorf("TransformGeometry = %v, want ErrGPUPoints", err)
	}
	if _, err := MergeGeometry(g); !errors.Is(err, ErrGPUPoints) {
		t.Errorf("MergeGeometry = %v, want ErrGPUPoints", err)
	}
	if _, err := Clip(g, gp.Bounds); !errors.Is(err, ErrGPUPoints) {
		t.Errorf("Clip = %v, want ErrGPUPoints", err)
	}
	if _, err := NewSharedGeometry(g); err == nil {
		t.Error("NewSharedGeometry accepted GPUPoints")
	}
}

// EncodeGPUPointRecords packs CPU Points into 20-byte PointRecords matching
// the scene shader's layout, negating world-unit radii and rejecting invalid points.
func TestEncodeGPUPointRecords(t *testing.T) {
	pts := []Point{
		{Position: nt3dmath.Vec3{X: 1.5, Y: -2.0, Z: 3.25}, Radius: 4, Color: color.RGBA{R: 10, G: 20, B: 30, A: 240}},
	}
	pix, err := EncodeGPUPointRecords(nil, pts, PixelUnits)
	check(t, err)
	if len(pix) != GPUPointRecordBytes {
		t.Fatalf("len(pix) = %d, want %d", len(pix), GPUPointRecordBytes)
	}
	if r := math.Float32frombits(binary.LittleEndian.Uint32(pix[12:16])); r != 4 {
		t.Fatalf("pixel radius = %v, want 4", r)
	}
	wantCol := uint32(10) | uint32(20)<<8 | uint32(30)<<16 | uint32(240)<<24
	if gotCol := binary.LittleEndian.Uint32(pix[16:20]); gotCol != wantCol {
		t.Fatalf("color word = %#x, want %#x", gotCol, wantCol)
	}

	world, err := EncodeGPUPointRecords(nil, pts, WorldUnits)
	check(t, err)
	if r := math.Float32frombits(binary.LittleEndian.Uint32(world[12:16])); r != -4 {
		t.Fatalf("world radius = %v, want -4", r)
	}

	if _, err := EncodeGPUPointRecords(nil, []Point{{Position: nt3dmath.Vec3{}, Radius: 64}}, PixelUnits); !errors.Is(err, ErrGPUPoints) {
		t.Fatalf("pixel radius 64: err = %v, want ErrGPUPoints", err)
	}
}

// Non-session renderers and CPU picking skip GPUPoints without error while
// keeping their Bounds, overhang, and DrawnInstances telemetry.
func TestGPUPointsNonSessionRenderersAndStats(t *testing.T) {
	gp := placeholderGPUPoints(t, 16, true)
	if got := GeometryBounds(Geometry{GPUPoints: gp}); got != gp.Bounds {
		t.Fatalf("GeometryBounds = %v, want %v", got, gp.Bounds)
	}
	if pad := overhang(&Geometry{GPUPoints: gp, PointStyle: PointStyle{Units: PixelUnits}}, &geometryState{}); pad != 33 {
		t.Fatalf("pixel GPUPoints overhang = %v, want 33", pad)
	}
	if pad := overhang(&Geometry{GPUPoints: gp, PointStyle: PointStyle{Units: WorldUnits}}, &geometryState{}); pad != MaxPointPixels+1 {
		t.Fatalf("world GPUPoints overhang = %v, want %d", pad, MaxPointPixels+1)
	}

	s := NewScene()
	backdrop := Box{Min: nt3dmath.Vec3{X: -0.5, Y: 0.5, Z: -0.5}, Size: nt3dmath.Vec3{X: 1, Y: 0.2, Z: 1}, Color: blue, Datum: 9}
	_, err := s.SetGeometry("back", Geometry{Boxes: []Box{backdrop}})
	check(t, err)
	without, err := s.Frame(DefaultCamera(), 64, 48)
	check(t, err)

	_, err = s.SetGeometry("pts", Geometry{GPUPoints: gp})
	check(t, err)
	with, err := s.Frame(DefaultCamera(), 64, 48)
	check(t, err)
	if st := with.Stats(); st.DrawnInstances != 2 {
		t.Fatalf("Stats.DrawnInstances = %d, want 2", st.DrawnInstances)
	}

	swWith, err := RenderSoftware(with)
	check(t, err)
	swWithout, err := RenderSoftware(without)
	check(t, err)
	if string(swWith.Image.Pix) != string(swWithout.Image.Pix) {
		t.Fatal("software renderer drew something for GPUPoints")
	}
	wWith, err := RenderWireframe(with, 40, 20)
	check(t, err)
	wWithout, err := RenderWireframe(without, 40, 20)
	check(t, err)
	if wWith != wWithout {
		t.Fatal("wireframe renderer drew something for GPUPoints")
	}
	if hit := s.Pick(DefaultCamera(), with, 32, 24, 2); hit != nil && hit.Datum != 9 {
		t.Fatalf("CPU Pick hit GPUPoints: %+v", hit)
	}
}

// GPUPointRecordWGSL declares only GPUPointRecord and pack_gpu_point so caller
// compute shaders keep their own PointRecord and Item names.
func TestGPUPointRecordWGSL(t *testing.T) {
	for _, want := range []string{"struct GPUPointRecord {", "fn pack_gpu_point(", "-> GPUPointRecord"} {
		if !strings.Contains(GPUPointRecordWGSL, want) {
			t.Errorf("GPUPointRecordWGSL lacks %q", want)
		}
	}
	for _, banned := range []string{"struct PointRecord", "struct Item"} {
		if strings.Contains(GPUPointRecordWGSL, banned) {
			t.Errorf("GPUPointRecordWGSL declares %q", banned)
		}
	}
}
