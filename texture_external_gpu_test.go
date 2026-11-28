// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"fmt"
	"image"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// hostExternal makes a host-owned texture holding externalPattern(w, h,
// seed): filled by a compute pass recorded into enc for formats a shader can
// store (RGBA8Unorm, RGBA16Float, which stores the pattern decoded to linear
// light), and by WriteTexture for the others.
func hostExternal(t *testing.T, dev *wgpu.Device, enc *wgpu.CommandEncoder, w, h, seed int, format gputypes.TextureFormat) *wgpu.TextureView {
	t.Helper()
	storage := format == gputypes.TextureFormatRGBA8Unorm || format == gputypes.TextureFormatRGBA16Float
	usage := gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst
	if storage {
		usage |= gputypes.TextureUsageStorageBinding
	}
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "host external",
		Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        format,
		Usage:         usage,
	})
	check(t, err)
	view, err := dev.CreateTextureView(tex, nil)
	check(t, err)
	t.Cleanup(func() {
		view.Release()
		tex.Release()
	})
	if !storage {
		pattern := externalPattern(w, h, seed)
		pix := pattern.Pix
		if format == gputypes.TextureFormatBGRA8Unorm || format == gputypes.TextureFormatBGRA8UnormSrgb {
			pix = append([]byte(nil), pix...)
			for i := 0; i < len(pix); i += 4 {
				pix[i], pix[i+2] = pix[i+2], pix[i]
			}
		}
		check(t, dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: tex, Aspect: gputypes.TextureAspectAll}, pix,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(w * 4), RowsPerImage: uint32(h)},
			&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}))
		return view
	}
	fillExternal(t, dev, enc, view, w, h, seed, format)
	return view
}

// fillExternal records a compute pass into enc storing externalPattern(w,
// h, seed) into view, of format RGBA8Unorm or RGBA16Float (decoded to
// linear light).
func fillExternal(t *testing.T, dev *wgpu.Device, enc *wgpu.CommandEncoder, view *wgpu.TextureView, w, h, seed int, format gputypes.TextureFormat) {
	t.Helper()
	wgslFormat, decode := "rgba8unorm", "c"
	if format == gputypes.TextureFormatRGBA16Float {
		wgslFormat, decode = "rgba16float", "select(pow((c + 0.055) / 1.055, vec3<f32>(2.4)), c / 12.92, c <= vec3<f32>(0.04045))"
	}
	source := fmt.Sprintf(`
@group(0) @binding(0) var dst: texture_storage_2d<%s, write>;
@compute @workgroup_size(8, 8) fn main(@builtin(global_invocation_id) id: vec3<u32>) {
	if id.x >= %du || id.y >= %du { return; }
	let s = %du;
	let c = vec3<f32>(f32((16u + 29u * id.x + s) %% 256u), f32((16u + 29u * id.y + s) %% 256u), f32(((id.x * 7u + id.y * 13u + s) %% 8u) * 32u + 10u)) / 255.0;
	textureStore(dst, vec2<i32>(id.xy), vec4<f32>(%s, 1.0));
}`, wgslFormat, w, h, seed, decode)
	module, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "host external fill", WGSL: source})
	check(t, err)
	layout, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{
		Binding: 0, Visibility: gputypes.ShaderStageCompute,
		StorageTexture: &gputypes.StorageTextureBindingLayout{Access: gputypes.StorageTextureAccessWriteOnly, Format: format, ViewDimension: gputypes.TextureViewDimension2D},
	}}})
	check(t, err)
	pipelineLayout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{layout}})
	check(t, err)
	pipeline, err := dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Layout: pipelineLayout, Module: module, EntryPoint: "main"})
	check(t, err)
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: layout, Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: view}}})
	check(t, err)
	t.Cleanup(func() {
		bind.Release()
		pipeline.Release()
		pipelineLayout.Release()
		layout.Release()
		module.Release()
	})
	pass, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "host external fill"})
	check(t, err)
	pass.SetPipeline(pipeline)
	pass.SetBindGroup(0, bind, nil)
	pass.Dispatch(uint32((w+7)/8), uint32((h+7)/8), 1)
	check(t, pass.End())
}

// submit finishes and submits enc, waiting for the device.
func submit(t *testing.T, dev *wgpu.Device, enc *wgpu.CommandEncoder) {
	t.Helper()
	cmd, err := enc.Finish()
	check(t, err)
	if _, err := dev.Queue().Submit(cmd); err != nil {
		cmd.Release()
		t.Fatalf("Submit: %v", err)
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
}

// comparePattern fails unless img matches want within one level a channel.
func comparePattern(t *testing.T, label string, img *image.NRGBA, want *image.NRGBA) {
	t.Helper()
	b := want.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g, w := img.NRGBAAt(x, y), want.NRGBAAt(x, y)
			for _, p := range [][2]uint8{{g.R, w.R}, {g.G, w.G}, {g.B, w.B}} {
				if d := int(p[0]) - int(p[1]); d > 1 || d < -1 {
					t.Fatalf("%s: pixel (%d,%d) = %v, want %v", label, x, y, g, w)
				}
			}
		}
	}
}

// encodeExternal encodes f into a fresh RGBA8Unorm host target on enc (a
// fresh encoder when nil), submits it, and reads the target back.
func encodeExternal(t *testing.T, dev *wgpu.Device, session *GPUSession, f Frame, enc *wgpu.CommandEncoder) *image.NRGBA {
	t.Helper()
	target, targetView := createHostTarget(t, dev, f.Width, f.Height, gputypes.TextureFormatRGBA8Unorm)
	if enc == nil {
		var err error
		enc, err = dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "external test"})
		check(t, err)
	}
	check(t, session.Encode(f, enc, GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: f.Width, Height: f.Height}))
	submit(t, dev, enc)
	return readHostTarget(t, dev, target, f.Width, f.Height, gputypes.TextureFormatRGBA8Unorm, false)
}

// A compute pass writes a pattern into a host texture, in the encoder the
// frame records into, as a host computing it each frame does; an unlit quad
// samples it through GPUSession, showing the pattern, as NewTexture of the
// same pixels does, in every supported format, both lighting modes, and
// cutout or not.
func TestGPUExternalTexture(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const size = 16
	pattern := externalPattern(size, size, 3)
	plain, err := NewTexture(pattern)
	check(t, err)
	for _, format := range []gputypes.TextureFormat{
		gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb,
		gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatBGRA8UnormSrgb,
		gputypes.TextureFormatRGBA16Float,
	} {
		for _, linear := range []bool{false, true} {
			for _, cutout := range []bool{false, true} {
				label := fmt.Sprintf("%v linear=%v cutout=%v", format, linear, cutout)
				session, err := NewGPUSession(dev)
				check(t, err)
				enc, err := dev.CreateCommandEncoder(nil)
				check(t, err)
				view := hostExternal(t, dev, enc, size, size, 3, format)
				external, err := NewExternalTexture(view, format, externalPattern(size, size, 0))
				check(t, err)
				f := externalScene(t, external, size, cutout)
				f.Linear = linear
				got := encodeExternal(t, dev, session, f, enc)
				comparePattern(t, label+" vs pattern", got, pattern)
				g := externalScene(t, plain, size, cutout)
				g.Linear = linear
				comparePattern(t, label+" vs NewTexture", got, encodeExternal(t, dev, session, g, nil))
				check(t, session.Close())
			}
		}
	}
}

// Review Focus 1: a view replaced while a frame that sampled the old one is
// recorded but not submitted. The recorded frame still submits and shows
// the old view; the next frame samples the new one; the old bind group is
// released by that next frame, not before.
func TestGPUExternalTextureReplace(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const size = 8
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	setup, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	viewA := hostExternal(t, dev, setup, size, size, 0, gputypes.TextureFormatRGBA8Unorm)
	viewB := hostExternal(t, dev, setup, size, size, 5, gputypes.TextureFormatRGBA8UnormSrgb)
	submit(t, dev, setup)
	external, err := NewExternalTexture(viewA, gputypes.TextureFormatRGBA8Unorm, externalPattern(size, size, 0))
	check(t, err)
	s, camera, _ := externalSceneCamera(t, external, size, false)
	frame := func() Frame {
		f, err := s.Frame(camera, size, size)
		check(t, err)
		return f
	}
	entries := func() map[*wgpu.TextureView]int {
		views := map[*wgpu.TextureView]int{}
		for key := range session.g.externals {
			views[key.view]++
		}
		return views
	}

	// Frame 1 samples A and is recorded, not yet submitted.
	target, targetView := createHostTarget(t, dev, size, size, gputypes.TextureFormatRGBA8Unorm)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, session.Encode(frame(), enc, GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: size, Height: size}))
	cmd, err := enc.Finish()
	check(t, err)
	// Replacing the view releases nothing: frame 1's bind group lives on.
	check(t, external.SetExternalView(viewB, gputypes.TextureFormatRGBA8UnormSrgb))
	if got := entries(); got[viewA] != 1 || len(got) != 1 {
		t.Fatalf("after SetExternalView, cached views = %v, want only A", got)
	}
	if _, err := dev.Queue().Submit(cmd); err != nil {
		t.Fatalf("submitting the frame recorded before the replacement: %v", err)
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
	comparePattern(t, "frame 1 (view A)", readHostTarget(t, dev, target, size, size, gputypes.TextureFormatRGBA8Unorm, false), externalPattern(size, size, 0))

	// Frame 2 samples B; encoding it, after frame 1's submission, retires A.
	got := encodeExternal(t, dev, session, frame(), nil)
	comparePattern(t, "frame 2 (view B)", got, externalPattern(size, size, 5))
	if got := entries(); got[viewB] != 1 || len(got) != 1 {
		t.Fatalf("after frame 2, cached views = %v, want only B", got)
	}
	var kept *externalTexture
	for _, e := range session.g.externals {
		kept = e
	}

	// Frame 3 reuses B's bind group.
	comparePattern(t, "frame 3 (view B)", encodeExternal(t, dev, session, frame(), nil), externalPattern(size, size, 5))
	for _, e := range session.g.externals {
		if e != kept {
			t.Fatal("frame 3 rebuilt B's bind group")
		}
	}

	// Back to A, through a frame recorded with Render.
	check(t, external.SetExternalView(viewA, gputypes.TextureFormatRGBA8Unorm))
	target, targetView = createHostTarget(t, dev, size, size, gputypes.TextureFormatRGBA8Unorm)
	check(t, session.Render(frame(), GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: size, Height: size}))
	comparePattern(t, "frame 4 (view A)", readHostTarget(t, dev, target, size, size, gputypes.TextureFormatRGBA8Unorm, false), externalPattern(size, size, 0))

	// Frame 5 samples a new unorm view; frame 6 decodes it again, into the
	// copy frame 5 filled, after the host rewrites it in frame 6's encoder.
	enc, err = dev.CreateCommandEncoder(nil)
	check(t, err)
	rewritten := hostExternal(t, dev, enc, size, size, 9, gputypes.TextureFormatRGBA8Unorm)
	submit(t, dev, enc)
	check(t, external.SetExternalView(rewritten, gputypes.TextureFormatRGBA8Unorm))
	comparePattern(t, "frame 5 (rewritten)", encodeExternal(t, dev, session, frame(), nil), externalPattern(size, size, 9))
	enc, err = dev.CreateCommandEncoder(nil)
	check(t, err)
	fillExternal(t, dev, enc, rewritten, size, size, 2, gputypes.TextureFormatRGBA8Unorm)
	comparePattern(t, "frame 6 (rewritten in place)", encodeExternal(t, dev, session, frame(), enc), externalPattern(size, size, 2))
}

// NewGPURenderer owns its device, so it cannot sample a host view: it draws
// the fallback image, as NewTexture of it.
func TestGPUExternalTextureStandaloneFallback(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const size = 8
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	view := hostExternal(t, dev, enc, size, size, 5, gputypes.TextureFormatRGBA8Unorm)
	submit(t, dev, enc)
	fallback := externalPattern(size, size, 0)
	external, err := NewExternalTexture(view, gputypes.TextureFormatRGBA8Unorm, fallback)
	check(t, err)
	plain, err := NewTexture(fallback)
	check(t, err)
	r := NewGPURenderer()
	defer r.Close()
	got, err := r.Render(externalScene(t, external, size, false))
	check(t, err)
	want, err := r.Render(externalScene(t, plain, size, false))
	check(t, err)
	if string(got.(*image.NRGBA).Pix) != string(want.(*image.NRGBA).Pix) {
		t.Fatal("standalone GPU render of an external texture differs from its fallback's")
	}
}

// A view sampled in place (sRGB or RGBA16Float) may have any size: a 1×1
// fallback does not limit what a session draws. The session shows the 16×16
// view texel for pixel, while the software renderer shows the fallback.
func TestGPUExternalTextureAnyFallbackSize(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const size = 16
	pattern := externalPattern(size, size, 7)
	fallback := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	fallback.Pix = []byte{200, 40, 90, 255}
	for _, format := range []gputypes.TextureFormat{
		gputypes.TextureFormatRGBA8UnormSrgb, gputypes.TextureFormatBGRA8UnormSrgb, gputypes.TextureFormatRGBA16Float,
	} {
		session, err := NewGPUSession(dev)
		check(t, err)
		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		view := hostExternal(t, dev, enc, size, size, 7, format)
		external, err := NewExternalTexture(view, format, fallback)
		check(t, err)
		if b := external.Bounds(); b.Dx() != 1 || b.Dy() != 1 {
			t.Fatalf("%v: Bounds = %v, want the fallback's 1×1", format, b)
		}
		comparePattern(t, fmt.Sprintf("%v session", format), encodeExternal(t, dev, session, externalScene(t, external, size, false), enc), pattern)
		check(t, session.Close())

		img, err := NewSoftwareRenderer().Render(externalScene(t, external, size, false))
		check(t, err)
		sw := img.(*image.RGBA)
		for y := range size {
			for x := range size {
				if d := maxChannelDiff(sw.RGBAAt(x, y), fallback.NRGBAAt(0, 0)); d > 1 {
					t.Fatalf("%v software: pixel (%d,%d) = %v, want the fallback's %v", format, x, y, sw.RGBAAt(x, y), fallback.NRGBAAt(0, 0))
				}
			}
		}
	}
}

// A sprite's PointStyle.Texture backed by an external view samples the view,
// opaque (drawSprite) and blended (the sorted runs), as NewTexture of the
// view's pixels does.
func TestGPUExternalTextureSprite(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	const size = 8
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	view := hostExternal(t, dev, enc, size, size, 5, gputypes.TextureFormatRGBA8UnormSrgb)
	submit(t, dev, enc)
	external, err := NewExternalTexture(view, gputypes.TextureFormatRGBA8UnormSrgb, externalPattern(size, size, 0))
	check(t, err)
	plain, err := NewTexture(externalPattern(size, size, 5))
	check(t, err)
	for _, blend := range []PointBlend{OpaqueBlend, AlphaBlend} {
		render := func(tex *Texture) *image.NRGBA {
			g := styled(PointStyle{Texture: tex, Blend: blend}, Point{Position: nt3dmath.Vec3{Z: .5}, Radius: 20, Color: white})
			f := flatFrame(64, 64, g)
			f.Revision = nextRevision.Add(1)
			return encodeExternal(t, dev, session, f, nil)
		}
		got, want := render(external), render(plain)
		fallback := render(must(NewTexture(externalPattern(size, size, 0))))
		comparePattern(t, fmt.Sprintf("sprite blend %d", blend), got, want)
		if string(got.Pix) == string(fallback.Pix) {
			t.Fatalf("sprite blend %d drew the fallback, not the view", blend)
		}
	}
}

// Review I1: a step of making an external entry that fails returns the
// error, without panicking, and releases what the entry had made.
func TestGPUExternalTextureCreateFault(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const size = 8
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	view := hostExternal(t, dev, enc, size, size, 0, gputypes.TextureFormatRGBA8Unorm)
	submit(t, dev, enc)
	defer func() { externalFault = nil }()
	for _, step := range []string{"sampler", "decode"} {
		session, err := NewGPUSession(dev)
		check(t, err)
		external, err := NewExternalTexture(view, gputypes.TextureFormatRGBA8Unorm, externalPattern(size, size, 0))
		check(t, err)
		var partial *externalTexture
		var made bool
		injected := fmt.Errorf("injected %s fault", step)
		externalFault = func(at string, e *externalTexture) error {
			if at != step {
				return nil
			}
			partial = e
			made = e.sampler != nil && (step != "decode" || e.decoded != nil && e.decoded.texture != nil && e.decoded.bind != nil)
			return injected
		}
		f := externalScene(t, external, size, false)
		_, targetView := createHostTarget(t, dev, size, size, gputypes.TextureFormatRGBA8Unorm)
		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		if err := session.Encode(f, enc, GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: size, Height: size}); err != injected {
			t.Fatalf("step %s: Encode err = %v, want the injected fault", step, err)
		}
		enc.DiscardEncoding()
		if partial == nil || !made {
			t.Fatalf("step %s: fault did not run after the step's resources were made", step)
		}
		if *partial != (externalTexture{}) {
			t.Fatalf("step %s: partial entry not released: %+v", step, *partial)
		}
		if len(session.g.externals) != 0 || len(session.g.externalCopies) != 0 {
			t.Fatalf("step %s: failed entry cached", step)
		}
		// Without the fault, the session recovers.
		externalFault = nil
		comparePattern(t, "after fault "+step, encodeExternal(t, dev, session, f, nil), externalPattern(size, size, 0))
		check(t, session.Close())
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// A unorm view sampled both repeated and clamped (two materials over one
// external texture) is decoded into one copy, once a frame: the two
// sampler entries share it, and both draws show the pattern.
func TestGPUExternalTextureDecodeShared(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	const size = 16
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	view := hostExternal(t, dev, enc, size, size, 2, gputypes.TextureFormatRGBA8Unorm)
	submit(t, dev, enc)
	external, err := NewExternalTexture(view, gputypes.TextureFormatRGBA8Unorm, externalPattern(size, size, 2))
	check(t, err)
	s, camera, _ := externalSceneCamera(t, external, size, false)
	g := Geometry{ // The quad again, behind the first, repeated.
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -1, Y: 1, Z: -2}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: 1, Z: -2}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: -1, Z: -2}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: -1, Y: -1, Z: -2}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
		},
		Indices:  []uint32{3, 2, 1, 3, 1, 0},
		UV:       []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Material: &Material{Texture: external, Shading: ShadeUnlit, Repeat: true},
	}
	g.Bounds = GeometryBounds(g)
	repeated, err := s.SetGeometry("repeated", g)
	check(t, err)
	f, err := s.Frame(camera, size, size)
	check(t, err)
	comparePattern(t, "shared decode", encodeExternal(t, dev, session, f, nil), externalPattern(size, size, 2))
	repeats := map[bool]bool{}
	for key := range session.g.externals {
		repeats[key.repeat] = true
	}
	if len(session.g.externals) != 2 || !repeats[true] || !repeats[false] {
		t.Fatalf("external entries %d (repeat %v), want a clamped and a repeated one", len(session.g.externals), repeats)
	}
	if len(session.g.externalCopies) != 1 {
		t.Fatalf("decoded copies = %d, want 1", len(session.g.externalCopies))
	}
	for _, e := range session.g.externals {
		if e.decoded == nil || e.decoded != session.g.externalCopies[decodeKey{src: external, view: view, format: gputypes.TextureFormatRGBA8Unorm}] {
			t.Fatal("an entry does not sample the shared copy")
		}
	}
	// A frame without the repeated draw keeps the copy; one without the
	// texture releases it.
	check(t, s.Remove(repeated))
	f, err = s.Frame(camera, size, size)
	check(t, err)
	comparePattern(t, "clamped only", encodeExternal(t, dev, session, f, nil), externalPattern(size, size, 2))
	if len(session.g.externals) != 1 || len(session.g.externalCopies) != 1 {
		t.Fatalf("after dropping the repeated draw: %d entries, %d copies", len(session.g.externals), len(session.g.externalCopies))
	}
}
