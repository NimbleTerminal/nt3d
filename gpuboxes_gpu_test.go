// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// hostBoxes is a host's GPU box buffers, as a caller's compute shader fills
// them: Records (Storage) and Indirect (Storage).
type hostBoxes struct {
	records, indirect *wgpu.Buffer
	slots             int // Records the buffer holds.
}

func newHostBoxes(t *testing.T, dev *wgpu.Device, slots int) hostBoxes {
	t.Helper()
	records, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "host boxes", Size: uint64(slots) * GPUBoxRecordBytes, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc})
	check(t, err)
	indirect, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "host box count", Size: GPUBoxIndirectBytes, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc})
	check(t, err)
	t.Cleanup(func() {
		records.Release()
		indirect.Release()
	})
	return hostBoxes{records, indirect, slots}
}

// fill records a compute pass into enc that writes boxes through
// GPUBoxRecordWGSL's pack_gpu_box, as a caller does, and the indirect
// arguments args.
func (h hostBoxes) fill(t *testing.T, dev *wgpu.Device, enc *wgpu.CommandEncoder, boxes []Box, args [4]uint32) {
	t.Helper()
	if len(boxes) > h.slots {
		t.Fatalf("%d boxes for %d slots", len(boxes), h.slots)
	}
	// The input: args, the box count, then twelve words a box.
	in := make([]byte, 0, 32+48*len(boxes))
	for _, a := range args {
		in = binary.LittleEndian.AppendUint32(in, a)
	}
	in = binary.LittleEndian.AppendUint32(in, uint32(len(boxes)))
	in = append(in, make([]byte, 12)...)
	for _, b := range boxes {
		in = appendFloats(in, b.Min.X, b.Min.Y, b.Min.Z, b.Size.X, b.Size.Y, b.Size.Z)
		for _, c := range []uint8{b.Color.R, b.Color.G, b.Color.B, b.Color.A} {
			in = binary.LittleEndian.AppendUint32(in, uint32(c))
		}
		in = binary.LittleEndian.AppendUint32(in, uint32(b.Datum))
		in = append(in, make([]byte, 4)...)
	}
	input, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "host box input", Size: uint64(len(in)), Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst})
	check(t, err)
	check(t, dev.Queue().WriteBuffer(input, 0, in))
	source := GPUBoxRecordWGSL + `
@group(0) @binding(0) var<storage, read> src: array<u32>;
@group(0) @binding(1) var<storage, read_write> records: array<GPUBoxRecord>;
@group(0) @binding(2) var<storage, read_write> args: array<u32>;
@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3<u32>) {
	if id.x == 0u {
		for (var k = 0u; k < 4u; k++) { args[k] = src[k]; }
	}
	if id.x >= src[4] { return; }
	let o = 8u + id.x * 12u;
	let f = vec3<f32>(bitcast<f32>(src[o]), bitcast<f32>(src[o + 1u]), bitcast<f32>(src[o + 2u]));
	let s = vec3<f32>(bitcast<f32>(src[o + 3u]), bitcast<f32>(src[o + 4u]), bitcast<f32>(src[o + 5u]));
	let c = vec4<f32>(f32(src[o + 6u]), f32(src[o + 7u]), f32(src[o + 8u]), f32(src[o + 9u])) / 255.0;
	records[id.x] = pack_gpu_box(f, s, c, src[o + 10u]);
}`
	module, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "host boxes", WGSL: source})
	check(t, err)
	var entries []gputypes.BindGroupLayoutEntry
	for i, typ := range []gputypes.BufferBindingType{gputypes.BufferBindingTypeReadOnlyStorage, gputypes.BufferBindingTypeStorage, gputypes.BufferBindingTypeStorage} {
		entries = append(entries, gputypes.BindGroupLayoutEntry{Binding: uint32(i), Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: typ}})
	}
	layout, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: entries})
	check(t, err)
	pipelineLayout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{layout}})
	check(t, err)
	pipeline, err := dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Layout: pipelineLayout, Module: module, EntryPoint: "main"})
	check(t, err)
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: layout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: input, Size: uint64(len(in))},
		{Binding: 1, Buffer: h.records, Size: h.records.Size()},
		{Binding: 2, Buffer: h.indirect, Size: GPUBoxIndirectBytes},
	}})
	check(t, err)
	t.Cleanup(func() {
		bind.Release()
		pipeline.Release()
		pipelineLayout.Release()
		layout.Release()
		module.Release()
		input.Release()
	})
	pass, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "host boxes"})
	check(t, err)
	pass.SetPipeline(pipeline)
	pass.SetBindGroup(0, bind, nil)
	pass.Dispatch(uint32(max(1, (len(boxes)+63)/64)), 1, 1)
	check(t, pass.End())
}

// readGPUBuffer copies size bytes of b (CopySrc) back.
func readGPUBuffer(t *testing.T, dev *wgpu.Device, b *wgpu.Buffer, size uint64) []byte {
	t.Helper()
	staging, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "readback", Size: size, Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead})
	check(t, err)
	defer staging.Release()
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	enc.CopyBufferToBuffer(b, 0, staging, 0, size)
	submit(t, dev, enc)
	check(t, staging.Map(context.Background(), wgpu.MapModeRead, 0, size))
	mapped, err := staging.MappedRange(0, size)
	check(t, err)
	raw := slices.Clone(mapped.Bytes())
	check(t, staging.Unmap())
	return raw
}

// testBoxes are n boxes in a row along x, of varied colors, heights, and
// data, within x 0..n, y and z 0..2.
func testBoxes(n, seed int) []Box {
	boxes := make([]Box, n)
	for i := range boxes {
		k := i + seed
		boxes[i] = Box{
			Min:   nt3dmath.Vec3{X: float32(i), Y: .1 * float32(k%3)},
			Size:  nt3dmath.Vec3{X: .8, Y: 1.5, Z: .6 + .2*float32(k%5)},
			Color: color.RGBA{uint8(40 + 37*k%200), uint8(200 - 23*k%150), uint8(60 + 51*k%180), 255},
			Datum: 1000*k + 3,
		}
	}
	return boxes
}

// boxView is the camera both renders share: the row of n boxes from in
// front, above, and to the side.
func boxView(n int) Camera {
	c := DefaultCamera()
	c.Projection = Perspective
	c.Target = nt3dmath.Vec3{X: float32(n) / 2, Y: .5, Z: .4}
	c.Distance = float64(n) * .8
	c.Elevation, c.Azimuth = 25, -70
	return c
}

// boxFrame is a scene of one node showing g, moved by a transform, framed by
// boxView(n), lit by the default key light.
func boxFrame(t *testing.T, g Geometry, n int) Frame {
	t.Helper()
	s := NewScene()
	id, err := s.SetGeometry("boxes", g)
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{Y: .2, Z: -.1})))
	f, err := s.Frame(boxView(n), 160, 96)
	check(t, err)
	f.Lighting = DefaultLighting()
	return f
}

// renderBoxes renders f through a fresh session, the host's encoder
// recording before (fill) when given.
func renderBoxes(t *testing.T, dev *wgpu.Device, f Frame, fill func(enc *wgpu.CommandEncoder)) *image.NRGBA {
	t.Helper()
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	if fill != nil {
		fill(enc)
	}
	return encodeExternal(t, dev, session, f, enc)
}

// cpuBoxes renders boxes given as Geometry.Boxes, the reference.
func cpuBoxes(t *testing.T, dev *wgpu.Device, boxes []Box, n int) *image.NRGBA {
	t.Helper()
	return renderBoxes(t, dev, boxFrame(t, Geometry{Boxes: boxes}, n), nil)
}

func gpuBoxesOf(h hostBoxes, capacity uint32, n int) *GPUBoxes {
	var b nt3dmath.AABB
	b.Include(nt3dmath.Vec3{})
	b.Include(nt3dmath.Vec3{X: float32(n), Y: 2, Z: 2})
	return &GPUBoxes{Records: h.records, Indirect: h.indirect, Capacity: capacity, Bounds: b}
}

// debugBoxes, when set, is a directory the draw test saves its reference to.
var debugBoxes = os.Getenv("NT3D_DEBUG_BOXES")

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	check(t, err)
	defer f.Close()
	check(t, png.Encode(f, img))
}

// covered counts the pixels of img that differ from its corner, the
// background, to show that a comparison compares something.
func covered(img *image.NRGBA) int {
	bg, n := img.NRGBAAt(0, 0), 0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if img.NRGBAAt(x, y) != bg {
				n++
			}
		}
	}
	return n
}

// A host compute pass writes N boxes and their count in the encoder the
// frame records into; GPUSession draws them as it draws the same boxes given
// as Geometry.Boxes, within a level a channel, lit, through the node's
// transform. The records keep each datum's bits.
func TestGPUBoxesDraw(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	for _, linear := range []bool{false, true} {
		const n = 12
		boxes := testBoxes(n, 0)
		// Data whose bits are NaN patterns (quiet, signaling, all ones),
		// infinity and a subnormal survive the float store bit for bit.
		for i, bits := range []uint32{0x7FC00001, 0x7F800001, 0xFFFFFFFF, 0x7F800000, 1} {
			boxes[1+i].Datum = int(bits)
		}
		h := newHostBoxes(t, dev, n)
		f := boxFrame(t, Geometry{GPUBoxes: gpuBoxesOf(h, n, n)}, n)
		f.Linear = linear
		got := renderBoxes(t, dev, f, func(enc *wgpu.CommandEncoder) { h.fill(t, dev, enc, boxes, [4]uint32{36, n, 0, 0}) })
		ref := boxFrame(t, Geometry{Boxes: boxes}, n)
		ref.Linear = linear
		want := renderBoxes(t, dev, ref, nil)
		if debugBoxes != "" {
			savePNG(t, fmt.Sprintf("%s/ref-%v.png", debugBoxes, linear), want)
		}
		if covered(want) < 1500 {
			t.Fatalf("reference covers %d pixels; the view misses the boxes", covered(want))
		}
		comparePattern(t, fmt.Sprintf("GPU boxes linear=%v", linear), got, want)
		raw := readGPUBuffer(t, dev, h.records, n*GPUBoxRecordBytes)
		for i, b := range boxes {
			r := raw[i*GPUBoxRecordBytes:]
			if a, d := math.Float32frombits(binary.LittleEndian.Uint32(r[12:])), binary.LittleEndian.Uint32(r[28:]); a != 1 || d != uint32(b.Datum) {
				t.Fatalf("record %d: a.w = %v, datum bits = %#x, want 1 and %#x", i, a, d, uint32(b.Datum))
			}
		}
	}
}

// Review Focus 2: a caller's count past Capacity draws Capacity boxes and
// never reads past them: records beyond the capacity, which would show,
// stay hidden, and nt3d's arguments hold the clamped count.
func TestGPUBoxesCountClamped(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const capacity, extra = 8, 4
	boxes := testBoxes(capacity+extra, 0)
	h := newHostBoxes(t, dev, capacity+extra)
	gb := gpuBoxesOf(h, capacity, capacity+extra)
	f := boxFrame(t, Geometry{GPUBoxes: gb}, capacity+extra)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	h.fill(t, dev, enc, boxes, [4]uint32{36, capacity + 1000, 0, 0})
	got := encodeExternal(t, dev, session, f, enc)
	want := renderBoxes(t, dev, boxFrame(t, Geometry{Boxes: boxes[:capacity]}, capacity+extra), nil)
	all := renderBoxes(t, dev, boxFrame(t, Geometry{Boxes: boxes}, capacity+extra), nil)
	if string(want.Pix) == string(all.Pix) {
		t.Fatal("the boxes past capacity do not show; the test proves nothing")
	}
	comparePattern(t, "clamped count", got, want)
	if len(session.g.draws) != 1 || session.g.draws[0].set.gpuBoxes == nil {
		t.Fatal("no GPU box draw recorded")
	}
	args := readGPUBuffer(t, dev, session.g.draws[0].set.gpuBoxes.args, GPUBoxIndirectBytes)
	for k, w := range []uint32{36, capacity, 0, 0} {
		if v := binary.LittleEndian.Uint32(args[4*k:]); v != w {
			t.Fatalf("nt3d args word %d = %d, want %d", k, v, w)
		}
	}
}

// Only the caller's instanceCount is read: a wrong vertex count and a
// nonzero first vertex and first instance draw exactly what {36, n, 0, 0}
// draws.
func TestGPUBoxesMalformedArgs(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 6
	boxes := testBoxes(n, 2)
	render := func(args [4]uint32) *image.NRGBA {
		h := newHostBoxes(t, dev, n)
		f := boxFrame(t, Geometry{GPUBoxes: gpuBoxesOf(h, n, n)}, n)
		return renderBoxes(t, dev, f, func(enc *wgpu.CommandEncoder) { h.fill(t, dev, enc, boxes, args) })
	}
	want := render([4]uint32{36, n, 0, 0})
	if covered(want) < 300 {
		t.Fatal("well-formed arguments drew nothing")
	}
	if got := render([4]uint32{7, n, 5, 3}); string(got.Pix) != string(want.Pix) {
		t.Fatal("malformed arguments drew differently from {36, n, 0, 0}")
	}
	// A count of zero draws none.
	empty := render([4]uint32{36, 0, 0, 0})
	if string(empty.Pix) != string(renderBoxes(t, dev, boxFrame(t, Geometry{GPUBoxes: gpuBoxesOf(newHostBoxes(t, dev, 1), 1, n)}, n), nil).Pix) || covered(empty) != 0 {
		t.Fatal("a zero count drew boxes")
	}
}

// Host compute recorded into the frame's encoder before Encode is what the
// frame draws: each frame shows the records and count written just before
// it, with the session's cached bind group reused.
func TestGPUBoxesHostComputeOrdering(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 10
	h := newHostBoxes(t, dev, n)
	s := NewScene()
	_, err := s.SetGeometry("boxes", Geometry{GPUBoxes: gpuBoxesOf(h, n, n)})
	check(t, err)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	var kept *gpuBoxDraw
	for i, step := range []struct {
		boxes []Box
	}{{testBoxes(n, 0)}, {testBoxes(n, 3)[:4]}, {testBoxes(n, 1)}} {
		f, err := s.Frame(boxView(n), 160, 96)
		check(t, err)
		f.Lighting = DefaultLighting()
		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		h.fill(t, dev, enc, step.boxes, [4]uint32{36, uint32(len(step.boxes)), 0, 0})
		got := encodeExternal(t, dev, session, f, enc)
		ref := NewScene()
		_, err = ref.SetGeometry("boxes", Geometry{Boxes: step.boxes})
		check(t, err)
		rf, err := ref.Frame(boxView(n), 160, 96)
		check(t, err)
		rf.Lighting = DefaultLighting()
		comparePattern(t, fmt.Sprintf("frame %d", i), got, renderBoxes(t, dev, rf, nil))
		d := session.g.draws[0].set.gpuBoxes
		if i > 0 && d != kept {
			t.Fatalf("frame %d rebuilt the GPU box draw", i)
		}
		kept = d
	}
}

// NewGPURenderer owns its device and cannot see the host's buffers: it
// draws none of the GPU boxes, drawing the rest of the frame (a flat frame,
// without shadows, whose camera the boxes' bounds do not move).
func TestGPUBoxesStandaloneSkipped(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	h := newHostBoxes(t, dev, 4)
	r := NewGPURenderer()
	defer r.Close()
	cpu := Geometry{Boxes: testBoxes(2, 0)}
	with := flatFrame(64, 64, cpu, Geometry{GPUBoxes: gpuBoxesOf(h, 4, 4)})
	without := flatFrame(64, 64, cpu)
	with.Revision, without.Revision = nextRevision.Add(1), nextRevision.Add(1)
	got, err := r.Render(with)
	check(t, err)
	want, err := r.Render(without)
	check(t, err)
	if string(got.(*image.NRGBA).Pix) != string(want.(*image.NRGBA).Pix) {
		t.Fatal("standalone GPU renderer drew GPU boxes")
	}
}

// Buffers of the wrong usage or size are ErrGPUBoxes.
func TestGPUBoxesValidateBuffers(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	h := newHostBoxes(t, dev, 4)
	if err := gpuBoxesOf(h, 4, 4).Validate(); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if err := gpuBoxesOf(h, 5, 4).Validate(); err == nil {
		t.Fatal("capacity past the records buffer accepted")
	}
	uniform, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Size: 256, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
	check(t, err)
	defer uniform.Release()
	bad := gpuBoxesOf(h, 4, 4)
	bad.Indirect = uniform
	if err := bad.Validate(); err == nil {
		t.Fatal("an indirect buffer without Storage accepted")
	}
	bad = gpuBoxesOf(h, 4, 4)
	bad.Records = uniform
	bad.Capacity = 1
	if err := bad.Validate(); err == nil {
		t.Fatal("a records buffer without Storage accepted")
	}
}

// A caller's shader may declare its own Item (and the like) beside
// GPUBoxRecordWGSL: the snippet's only names are GPUBoxRecord and
// pack_gpu_box.
func TestGPUBoxRecordWGSLCompiles(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	source := GPUBoxRecordWGSL + `
struct Item { x: u32, y: f32 };
fn helper(i: Item) -> f32 { return f32(i.x) + i.y; }
@group(0) @binding(0) var<storage, read_write> records: array<GPUBoxRecord>;
@compute @workgroup_size(1) fn main() {
	let it = Item(2u, 0.5);
	records[0] = pack_gpu_box(vec3<f32>(helper(it)), vec3<f32>(1.0), vec4<f32>(1.0), 7u);
}`
	module, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "caller with Item", WGSL: source})
	check(t, err)
	defer module.Release()
	layout, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}}}})
	check(t, err)
	defer layout.Release()
	pipelineLayout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{layout}})
	check(t, err)
	defer pipelineLayout.Release()
	pipeline, err := dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Layout: pipelineLayout, Module: module, EntryPoint: "main"})
	check(t, err)
	pipeline.Release()
}

// A capacity whose records the session's device cannot bind is refused at
// Encode as ErrGPUBoxes, naming GPU boxes, not left to device validation;
// one that fits draws.
func TestGPUBoxesEncodeDeviceLimit(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	h := newHostBoxes(t, dev, 4)
	f := boxFrame(t, Geometry{GPUBoxes: gpuBoxesOf(h, 4, 4)}, 4)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	limit := session.g.deviceLimit
	session.g.deviceLimit = 4*GPUBoxRecordBytes - 1
	_, targetView := createHostTarget(t, dev, f.Width, f.Height, gputypes.TextureFormatRGBA8Unorm)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	err = session.Encode(f, enc, GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: f.Width, Height: f.Height})
	enc.DiscardEncoding()
	if !errors.Is(err, ErrGPUBoxes) || !strings.Contains(err.Error(), "GPU boxes") || !strings.Contains(err.Error(), "binding limit") {
		t.Fatalf("4 records over a %d-byte device limit: Encode = %v, want ErrGPUBoxes naming the binding limit", session.g.deviceLimit, err)
	}
	session.g.deviceLimit = limit
	enc, err = dev.CreateCommandEncoder(nil)
	check(t, err)
	h.fill(t, dev, enc, testBoxes(4, 0), [4]uint32{36, 4, 0, 0})
	if covered(encodeExternal(t, dev, session, f, enc)) == 0 {
		t.Fatal("the boxes within the limit draw nothing")
	}
}

// A hand-built frame that drew GPU boxes and then, at the same draw, holds
// a geometry without them draws no boxes: the session lets go of the
// caller's buffers with the first frame encoded without them, as the guide
// says, though the draw kept its place in the frame.
func TestGPUBoxesGoneFromAManualFrame(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 6
	h := newHostBoxes(t, dev, n)
	f := boxFrame(t, Geometry{GPUBoxes: gpuBoxesOf(h, n, n)}, n)
	f.Draws[0].Revision = 0 // Hand built: keyed by its place in the frame.
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	h.fill(t, dev, enc, testBoxes(n, 0), [4]uint32{36, n, 0, 0})
	if with := covered(encodeExternal(t, dev, session, f, enc)); with < 500 {
		t.Fatalf("the boxes cover %d pixels; the view misses them", with)
	}
	f.Draws[0].Geometry = Geometry{}
	if without := covered(encodeExternal(t, dev, session, f, nil)); without != 0 {
		t.Errorf("a frame without the GPU boxes still draws %d pixels of them", without)
	}
}
