// Copyright (c) 2026 Neomantra Corp.

// Command gpuboxes shows nt3d's GPU-resident primitives together, in a
// native window and, built for the browser, on a page, through the host
// module (nimbleterminal.dev/nt3d/host): a compute shader animates a grid
// of GPU boxes (a heightfield wave) in a buffer nt3d draws in place
// (Geometry.GPUBoxes), another writes a pattern into a texture a ground
// quad samples in place (NewExternalTexture), and taps pick asynchronously
// on the GPU (GPUSession.RequestPick, polled each frame, never waited on).
// The app's compute passes and nt3d's go into the one command encoder the
// host hands each frame.
//
// Controls, by mouse or by touch:
//   - Drag: orbit
//   - Pinch, or the mouse wheel: zoom
//   - Tap or click: pick; the title shows the box's datum, and the compute
//     shader highlights it. A tap inside the picture-in-picture top view (a
//     second GPUSession drawing a sub-viewport) picks through it
//   - Long press, or R: recreate the box buffers and the texture at the next size
//   - V: show or hide the picture-in-picture view
//   - Escape: quit
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"slices"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// sizes are the grids (n×n boxes) and texture sizes R cycles through.
var sizes = []struct{ grid, tex int }{{48, 256}, {96, 512}, {24, 128}}

// The compute shader: params, then the box records and count nt3d reads,
// then the texture the ground samples.
const computeWGSL = nt3d.GPUBoxRecordWGSL + `
struct Params { time: f32, n: u32, selected: u32, tex: u32 };
@group(0) @binding(0) var<uniform> params: Params;
@group(0) @binding(1) var<storage, read_write> records: array<GPUBoxRecord>;
@group(0) @binding(2) var<storage, read_write> args: array<u32>;
@group(0) @binding(3) var pattern: texture_storage_2d<rgba8unorm, write>;

@compute @workgroup_size(8, 8) fn boxes(@builtin(global_invocation_id) id: vec3<u32>) {
	let n = params.n;
	if id.x == 0u && id.y == 0u {
		args[0] = 36u; args[1] = n * n; args[2] = 0u; args[3] = 0u;
	}
	if id.x >= n || id.y >= n { return; }
	let cell = 2.0 / f32(n);
	let p = vec2<f32>(f32(id.x) + 0.5, f32(id.y) + 0.5) * cell - 1.0;
	let wave = 0.5 + 0.5 * sin(length(p) * 9.0 - params.time * 2.2);
	let h = 0.04 + 0.45 * wave + 0.08 * sin(3.0 * p.x + params.time);
	let datum = id.y * n + id.x;
	var c = mix(vec3<f32>(0.10, 0.35, 0.80), vec3<f32>(0.98, 0.55, 0.18), wave);
	if datum == params.selected { c = vec3<f32>(1.0, 0.95, 0.25); }
	let gap = 0.12 * cell;
	records[datum] = pack_gpu_box(vec3<f32>(p - 0.5 * cell + gap, 0.0), vec3<f32>(cell - 2.0 * gap, cell - 2.0 * gap, max(h, 0.02)), vec4<f32>(c, 1.0), datum);
}

@compute @workgroup_size(8, 8) fn paint_pattern(@builtin(global_invocation_id) id: vec3<u32>) {
	let t = params.tex;
	if id.x >= t || id.y >= t { return; }
	let uv = (vec2<f32>(id.xy) + 0.5) / f32(t) - 0.5;
	let check = f32(((id.x * 16u / t) + (id.y * 16u / t)) % 2u);
	let ring = 0.5 + 0.5 * sin(length(uv) * 40.0 - params.time * 3.0);
	let c = mix(vec3<f32>(0.16, 0.18, 0.22), vec3<f32>(0.30, 0.62, 0.55), 0.35 * check + 0.65 * ring);
	textureStore(pattern, vec2<i32>(id.xy), vec4<f32>(c, 1.0)); // sRGB-encoded, as nt3d reads RGBA8Unorm.
}
`

// field is the GPU data the compute shader writes and nt3d reads: the
// box records and count, the texture, and the bind group over them.
type field struct {
	grid, texSize     int
	records, indirect *wgpu.Buffer
	tex               *wgpu.Texture
	view              *wgpu.TextureView
	bind              *wgpu.BindGroup
	texture           *nt3d.Texture
}

// unheld splits retired fields into those no session holds, which may be
// released, and those to keep: held names, for each session, the field its
// last Encode drew, whose buffers and view its bind groups still name.
func unheld(retired []*field, held ...*field) (free, keep []*field) {
	for _, f := range retired {
		if slices.Contains(held, f) {
			keep = append(keep, f)
		} else {
			free = append(free, f)
		}
	}
	return free, keep
}

func (f *field) release() {
	f.bind.Release()
	f.view.Release()
	f.tex.Release()
	f.records.Release()
	f.indirect.Release()
}

// gpu is the example's own compute work on the window's device.
type gpu struct {
	dev              *wgpu.Device
	params           *wgpu.Buffer
	layout           *wgpu.BindGroupLayout
	boxes, patternPl *wgpu.ComputePipeline
}

func (g *gpu) release() {
	g.boxes.Release()
	g.patternPl.Release()
	g.layout.Release()
	g.params.Release()
}

// must returns v, or exits on err: GPU setup failures end this example.
func must[T any](v T, err error) T {
	if err != nil {
		log.Fatalf("GPU setup: %v", err)
	}
	return v
}

func newGPU(dev *wgpu.Device) *gpu {
	g := &gpu{dev: dev}
	g.params = must(dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "gpuboxes params", Size: 16, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}))
	entry := func(b uint32, typ gputypes.BufferBindingType) gputypes.BindGroupLayoutEntry {
		return gputypes.BindGroupLayoutEntry{Binding: b, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: typ}}
	}
	g.layout = must(dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "gpuboxes", Entries: []gputypes.BindGroupLayoutEntry{
		entry(0, gputypes.BufferBindingTypeUniform), entry(1, gputypes.BufferBindingTypeStorage), entry(2, gputypes.BufferBindingTypeStorage),
		{Binding: 3, Visibility: gputypes.ShaderStageCompute, StorageTexture: &gputypes.StorageTextureBindingLayout{Access: gputypes.StorageTextureAccessWriteOnly, Format: gputypes.TextureFormatRGBA8Unorm, ViewDimension: gputypes.TextureViewDimension2D}},
	}}))
	module := must(dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "gpuboxes", WGSL: computeWGSL}))
	defer module.Release()
	pl := must(dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{g.layout}}))
	defer pl.Release()
	g.boxes = must(dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "gpuboxes boxes", Layout: pl, Module: module, EntryPoint: "boxes"}))
	g.patternPl = must(dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "gpuboxes pattern", Layout: pl, Module: module, EntryPoint: "paint_pattern"}))
	return g
}

// newField makes the buffers and texture of an n×n grid and a t×t texture.
func (g *gpu) newField(n, t int) *field {
	f := &field{grid: n, texSize: t}
	f.records = must(g.dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "gpuboxes records", Size: uint64(n*n) * nt3d.GPUBoxRecordBytes, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc}))
	f.indirect = must(g.dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "gpuboxes count", Size: nt3d.GPUBoxIndirectBytes, Usage: wgpu.BufferUsageStorage}))
	f.tex = must(g.dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "gpuboxes pattern", Size: wgpu.Extent3D{Width: uint32(t), Height: uint32(t), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageStorageBinding | gputypes.TextureUsageCopySrc, // CopySrc for the test.
	}))
	f.view = must(g.dev.CreateTextureView(f.tex, nil))
	f.bind = must(g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.layout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: g.params, Size: 16},
		{Binding: 1, Buffer: f.records, Size: f.records.Size()},
		{Binding: 2, Buffer: f.indirect, Size: nt3d.GPUBoxIndirectBytes},
		{Binding: 3, TextureView: f.view},
	}}))
	// The fallback, for renderers that cannot sample the view, sets the size.
	fallback := image.NewNRGBA(image.Rect(0, 0, t, t))
	for i := range fallback.Pix {
		fallback.Pix[i] = 90
	}
	f.texture = must(nt3d.NewExternalTexture(f.view, gputypes.TextureFormatRGBA8Unorm, fallback))
	return f
}

// compute records the frame's box and texture passes into enc, ahead of
// the Encode that reads them.
func (g *gpu) compute(enc *wgpu.CommandEncoder, f *field, time float64, selected uint32) error {
	params := make([]byte, 16)
	binary.LittleEndian.PutUint32(params, math.Float32bits(float32(time)))
	binary.LittleEndian.PutUint32(params[4:], uint32(f.grid))
	binary.LittleEndian.PutUint32(params[8:], selected)
	binary.LittleEndian.PutUint32(params[12:], uint32(f.texSize))
	if err := g.dev.Queue().WriteBuffer(g.params, 0, params); err != nil {
		return err
	}
	pass, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "gpuboxes"})
	if err != nil {
		return err
	}
	// The pipeline first: Vulkan binds a group through its layout.
	pass.SetPipeline(g.boxes)
	pass.SetBindGroup(0, f.bind, nil)
	pass.Dispatch(uint32(f.grid+7)/8, uint32(f.grid+7)/8, 1)
	pass.SetPipeline(g.patternPl)
	pass.SetBindGroup(0, f.bind, nil)
	pass.Dispatch(uint32(f.texSize+7)/8, uint32(f.texSize+7)/8, 1)
	return pass.End()
}

// geometries are the scene's two nodes for f: the boxes, and the ground.
func geometries(f *field) (boxes, ground nt3d.Geometry) {
	var b nt3dmath.AABB
	b.Include(nt3dmath.Vec3{X: -1, Y: -1})
	b.Include(nt3dmath.Vec3{X: 1, Y: 1, Z: .65})
	boxes = nt3d.Geometry{GPUBoxes: &nt3d.GPUBoxes{Records: f.records, Indirect: f.indirect, Capacity: uint32(f.grid * f.grid), Bounds: b}}
	ground = nt3d.Geometry{Indices: []uint32{3, 2, 1, 3, 1, 0}, Material: &nt3d.Material{Texture: f.texture, Shading: nt3d.ShadeUnlit}}
	for _, c := range [][2]float32{{0, 0}, {1, 0}, {1, 1}, {0, 1}} { // A quad under the grid.
		p := nt3dmath.Vec3{X: 2.5*c[0] - 1.25, Y: 1.25 - 2.5*c[1], Z: -.002}
		ground.Vertices = append(ground.Vertices, nt3d.Vertex{Position: p, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{255, 255, 255, 255}})
		ground.UV = append(ground.UV, nt3d.UV{U: c[0], V: c[1]})
	}
	ground.Bounds = nt3d.GeometryBounds(ground)
	return boxes, ground
}

func main() {
	width := flag.Int("width", 1024, "initial window width")
	height := flag.Int("height", 680, "initial window height")
	maxFrames := flag.Int("frames", 0, "exit after N frames (0 = interactive)")
	flag.Parse()

	camera := nt3d.DefaultCamera()
	camera.Elevation, camera.Azimuth, camera.Distance = 35, -40, 3.4

	var (
		host              *nt3dhost.Host
		g                 *gpu
		session, pip      *nt3d.GPUSession
		cur               *field
		retired           []*field // Replaced; released once no session holds them.
		mainHeld, pipHeld *field   // The field each session's last Encode drew.
		scene             *nt3d.Scene
		boxID, groundID   nt3d.NodeID
		sizeIndex         int
		wantResize        bool
		pipOff            bool // V hides the picture-in-picture view.
		elapsed           time.Duration
		frames            int
		surfW, surfH      int // The last frame's target, in pixels.
		pipRect           image.Rectangle
		gen               uint64
		selected          = ^uint32(0)
		pickText          = "tap a box"
	)
	title := func() { // The HUD.
		if cur != nil {
			host.SetTitle(fmt.Sprintf("nt3d GPU boxes: %d×%d boxes, %d² texture | %s", cur.grid, cur.grid, cur.texSize, pickText))
		}
	}
	moved := func() { // The camera changed: picks in flight describe another view.
		gen++
		for _, s := range []*nt3d.GPUSession{session, pip} {
			if s != nil {
				s.SetPickGeneration(gen)
			}
		}
	}

	err := nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			host = h
			var err error
			if session, err = nt3d.NewGPUSession(h.Device()); err != nil {
				return err
			}
			if pip, err = nt3d.NewGPUSession(h.Device()); err != nil { // The PiP's own session: one viewport each.
				return err
			}
			g = newGPU(h.Device()) // The host's device, for the example's compute.
			cur = g.newField(sizes[0].grid, sizes[0].tex)
			scene = nt3d.NewScene()
			scene.SetEnvironment(nt3d.GradientEnvironment(color.RGBA{30, 40, 70, 255}, color.RGBA{110, 130, 165, 255}, color.RGBA{20, 22, 28, 255}))
			boxes, ground := geometries(cur)
			boxID = must(scene.SetGeometry("boxes", boxes))
			groundID = must(scene.SetGeometry("ground", ground))
			title()
			return nil
		},
		// The host has submitted the frame's encoder: report it, so the
		// picks that frame extracted start their readback.
		Submitted: func() {
			for _, s := range []*nt3d.GPUSession{session, pip} {
				if err := s.MarkSubmitted(); err != nil {
					log.Printf("MarkSubmitted: %v", err)
				}
			}
		},
		// Where there is a keyboard, the keys the example had before the host.
		Key: func(k nt3dhost.Key) {
			if !k.Down || k.Repeat {
				return
			}
			switch k.Code {
			case "KeyR":
				wantResize = true
			case "KeyV":
				pipOff = !pipOff
			case "Escape":
				host.Stop()
			}
		},
		Gesture: func(gs nt3dhost.Gesture) {
			switch gs.Type {
			case nt3dgesture.Drag:
				camera = camera.Orbit(-gs.DX*.4, gs.DY*.4)
				moved()
			case nt3dgesture.Pinch:
				camera = camera.Zoom(1 / gs.Scale)
				moved()
			case nt3dgesture.LongPress:
				wantResize = true
			case nt3dgesture.Tap:
				if session == nil || surfW == 0 {
					return
				}
				// The gesture carries the target pixel under it. A nil Color
				// matches the target's view, which changes each frame.
				s, target := session, nt3d.GPUTarget{Width: surfW, Height: surfH}
				if image.Pt(gs.PX, gs.PY).In(pipRect) {
					s, target.Viewport = pip, pipRect
				}
				if _, err := s.RequestPick(target, gs.PX, gs.PY); err != nil {
					pickText = err.Error()
					title()
				}
			}
		},
		Frame: func(f *nt3dhost.Frame) error {
			elapsed += f.Step
			// A replaced field is released once each session has encoded a
			// frame without it, and that frame was submitted: the Encode
			// released nt3d's bind groups over it. A session that sat frames
			// out (the PiP while too small to draw) holds its last field
			// until it draws again, so the field waits for it.
			var free []*field
			free, retired = unheld(retired, mainHeld, pipHeld)
			for _, f := range free {
				f.release()
			}
			// Picks are polled, never waited on.
			for _, s := range []*nt3d.GPUSession{session, pip} {
				for _, h := range s.PollPick() {
					switch {
					case h.Stale: // Of another view or grid: its datum may name another cell.
						pickText = "pick stale (view changed); tap again"
					case h.Hit && h.Name == "boxes":
						selected = uint32(h.Datum) // A GPU box's datum is its record's bits.
						n := cur.grid
						pickText = fmt.Sprintf("box datum %d (cell %d,%d), depth %.3f", h.Datum, h.Datum%n, h.Datum/n, h.Depth)
					case h.Hit:
						pickText = fmt.Sprintf("%s at (%.2f, %.2f)", h.Name, h.Position.X, h.Position.Y)
					default:
						selected, pickText = ^uint32(0), "nothing there"
					}
					title()
				}
			}
			if wantResize {
				// The frame in flight holds the old buffers and view; nt3d
				// reads the new ones from the next Encode.
				wantResize = false
				sizeIndex = (sizeIndex + 1) % len(sizes)
				next := g.newField(sizes[sizeIndex].grid, sizes[sizeIndex].tex)
				boxes, ground := geometries(next)
				must(0, errors.Join(scene.SetNodeGeometry(boxID, boxes), scene.SetNodeGeometry(groundID, ground)))
				retired, cur, selected = append(retired, cur), next, ^uint32(0)
				moved() // Picks in flight name the old boxes.
				title()
			}

			surfW, surfH = f.Size.Width, f.Size.Height
			// The app's own passes first, into the frame's encoder, then
			// nt3d's, which read what they wrote.
			if err := g.compute(f.Encoder, cur, elapsed.Seconds(), selected); err != nil {
				return fmt.Errorf("compute: %w", err)
			}
			frame, err := scene.Frame(camera, surfW, surfH)
			if err != nil {
				return fmt.Errorf("frame: %w", err)
			}
			if err := session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: surfW, Height: surfH}); err != nil {
				return fmt.Errorf("encode: %w", err)
			}
			mainHeld = cur
			pipRect = image.Rectangle{}
			if !pipOff && surfW >= 320 && surfH >= 240 {
				pw, ph := surfW/3, surfH/3
				pipRect = image.Rect(surfW-pw-16, 16, surfW-16, 16+ph)
				top := camera
				top.Elevation, top.Distance = 85, camera.Distance*1.2
				if pf, err := scene.Frame(top, pw, ph); err == nil {
					if err := pip.Encode(pf, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: surfW, Height: surfH, Viewport: pipRect}); err != nil {
						log.Printf("PiP encode: %v", err)
					} else {
						pipHeld = cur
					}
				}
			}
			if frames++; *maxFrames > 0 && frames >= *maxFrames {
				host.Stop()
			}
			return nil
		},
	}, nt3dhost.Options{Title: "nt3d GPU boxes", Width: *width, Height: *height})

	// The sessions first, whose bind groups name the buffers and views.
	for _, s := range []*nt3d.GPUSession{pip, session} {
		if s != nil {
			_ = s.Close()
		}
	}
	for _, f := range append(retired, cur) {
		if f != nil {
			f.release()
		}
	}
	if g != nil {
		g.release()
	}
	if err != nil {
		log.Fatal(err)
	}
}
