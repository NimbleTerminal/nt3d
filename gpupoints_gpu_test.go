// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d/clod"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// GPUPoints draws points straight from nt3dclod.GPU's Items and Indirect
// buffers on the GPU, matching the picture drawn from CPU-selected Set.Select
// + Gather points without copying selected items through Go memory.
func TestGPUCLODPointsMatchCPUSelection(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	const n = 512
	pts := make([]Point, n)
	positions := make([]nt3dmath.Vec3, n)
	var bounds nt3dmath.AABB
	for i := range n {
		tFrac := float64(i) / float64(n)
		ang := tFrac * 14 * math.Pi
		r := 0.25 + 1.4*tFrac
		pos := nt3dmath.Vec3{
			X: float32(r * math.Cos(ang)),
			Y: float32(r * math.Sin(ang)),
			Z: float32(math.Sin(tFrac*6*math.Pi) * 0.6),
		}
		pts[i] = Point{
			Position: pos,
			Radius:   3,
			Color: color.RGBA{
				R: uint8(60 + 180*tFrac),
				G: uint8(220 - 140*tFrac),
				B: uint8(120 + 100*math.Sin(ang)),
				A: 220,
			},
			Datum: i,
		}
		positions[i] = pos
		bounds.Include(pos)
	}

	set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 32})
	check(t, err)
	clodGPU, err := nt3dclod.NewGPU(dev)
	check(t, err)
	defer clodGPU.Release()
	check(t, clodGPU.Upload(dev, set))

	levels := []nt3dclod.Level{
		{Range: 2.5, Fraction: 1},
		{Range: 4.5, Fraction: 0.5},
		{Range: 8.0, Fraction: 0.25},
		{Fraction: 0.125},
	}

	const w, h = 96, 80
	const format = gputypes.TextureFormatRGBA8Unorm
	texGPU, viewGPU := createHostTarget(t, dev, w, h, format)
	texCPU, viewCPU := createHostTarget(t, dev, w, h, format)
	targetGPU := GPUTarget{Color: viewGPU, Format: format, Width: w, Height: h}
	targetCPU := GPUTarget{Color: viewCPU, Format: format, Width: w, Height: h}

	sessCPU, err := sess.NewView()
	check(t, err)
	defer sessCPU.Close()

	for _, style := range []PointStyle{
		{Shape: HardPoint, Units: PixelUnits, Blend: OpaqueBlend, ToonBands: 4},
		{Shape: SoftPoint, Units: WorldUnits, Blend: AdditiveBlend},
	} {
		usePts := make([]Point, len(pts))
		copy(usePts, pts)
		if style.Units == WorldUnits {
			for i := range usePts {
				usePts[i].Radius = 0.06
			}
		}
		raw, err := EncodeGPUPointRecords(nil, usePts, style.Units)
		check(t, err)
		recBuf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "test clod point records",
			Size:  uint64(len(raw)),
			Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
		})
		check(t, err)
		defer recBuf.Release()
		check(t, dev.Queue().WriteBuffer(recBuf, 0, raw))

		gpuScene := NewScene()
		nodeXform := nt3dmath.Translation(nt3dmath.Vec3{X: 0.15, Y: -0.1, Z: 0.05}).Mul(nt3dmath.RotationZ(0.35))
		gpuNode, err := gpuScene.SetGeometry("clod-gpu", Geometry{
			PointStyle: style,
			GPUPoints: &GPUPoints{
				Records:  recBuf,
				Items:    clodGPU.Items(),
				Indirect: clodGPU.Indirect(),
				Capacity: uint32(len(usePts)),
				Bounds:   bounds,
			},
		})
		check(t, err)
		check(t, gpuScene.SetTransform(gpuNode, nodeXform))

		cam := DefaultCamera()
		cam.Projection = Perspective
		cam.Distance = 4.2
		fGPU, err := gpuScene.Frame(cam, w, h)
		check(t, err)
		fGPU.Linear = true

		// Transform frame view into the node's local space for clod selection.
		invNode, _ := nodeXform.InverseAffine()
		margin := float32(4)
		if style.Units == WorldUnits {
			margin = MaxPointPixels + 1
		}
		clodView := nt3dclod.View{
			Matrix:      fGPU.Matrix.Mul(nodeXform),
			Eye:         invNode.Point(fGPU.Eye),
			Perspective: fGPU.Perspective,
			Width:       fGPU.Width,
			Height:      fGPU.Height,
			Margin:      margin,
		}

		var sel nt3dclod.Selection
		check(t, set.Select(clodView, levels, &sel))
		if len(sel.Items) == 0 || len(sel.Items) == len(usePts) {
			t.Fatalf("expected partial LOD selection, got %d of %d", len(sel.Items), len(usePts))
		}
		gathered := nt3dclod.Gather(nil, usePts, sel.Items)

		cpuScene := NewScene()
		cpuNode, err := cpuScene.SetGeometry("clod-cpu", Geometry{
			PointStyle: style,
			Points:     gathered,
		})
		check(t, err)
		check(t, cpuScene.SetTransform(cpuNode, nodeXform))
		fCPU, err := cpuScene.Frame(cam, w, h)
		check(t, err)
		fCPU.Linear = true

		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		// Encode clod selection and nt3d rendering in one command buffer without CPU readback.
		check(t, clodGPU.Encode(dev, enc, clodView, levels, 6))
		check(t, sess.Encode(fGPU, enc, targetGPU))
		check(t, sessCPU.Encode(fCPU, enc, targetCPU))
		cmd, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cmd)
		check(t, err)

		got := readHostTarget(t, dev, texGPU, w, h, format, true)
		want := readHostTarget(t, dev, texCPU, w, h, format, true)
		diff := 0
		nonBg := 0
		for y := range h {
			for x := range w {
				gCol := got.NRGBAAt(x, y)
				wCol := want.NRGBAAt(x, y)
				if wCol.R > 25 || wCol.G > 25 || wCol.B > 25 {
					nonBg++
				}
				if !closeRGB(color.RGBA(gCol), color.RGBA(wCol), 2) {
					diff++
				}
			}
		}
		if nonBg < 40 {
			t.Fatalf("style %+v: reference drew only %d lit pixels", style, nonBg)
		}
		if diff > 4 {
			t.Fatalf("style %+v: %d pixels differ between nt3dclod.GPU GPUPoints and CPU Gather", style, diff)
		}
	}
}

// Host compute shaders can pack GPUPointRecordWGSL records directly, clamp
// oversized counts and out-of-range item indices safely, and resolve GPU picks
// to the selected record index.
func TestGPUPointsComputeShaderClampAndPick(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	const capPts = 4
	records, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "host gpu points",
		Size:  capPts * GPUPointRecordBytes,
		Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc,
	})
	check(t, err)
	defer records.Release()

	items, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "host gpu point items",
		Size:  capPts * 4,
		Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
	})
	check(t, err)
	defer items.Release()

	indirect, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "host gpu point indirect",
		Size:  GPUPointIndirectBytes,
		Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
	})
	check(t, err)
	defer indirect.Release()

	// Write records in a host compute shader via GPUPointRecordWGSL, with bogus
	// indirect args {99, 500, 7, 3} (clamped to capPts) and item[1] = 9999 (out
	// of range of Capacity, safely clipped) while item[0] = 2 sits at screen center!
	shaderSrc := GPUPointRecordWGSL + `
struct PointRecord { unused: u32 };
struct Item { unused: vec4<f32> };
@group(0) @binding(0) var<storage, read_write> outRecords: array<GPUPointRecord>;
@group(0) @binding(1) var<storage, read_write> outArgs: array<u32>;
@compute @workgroup_size(4) fn main(@builtin(global_invocation_id) id: vec3<u32>) {
	if id.x == 0u {
		outArgs[0] = 99u;
		outArgs[1] = 500u;
		outArgs[2] = 7u;
		outArgs[3] = 3u;
		outRecords[0] = pack_gpu_point(vec3<f32>(-0.9, 0.0, 0.0), 6.0, vec4<f32>(1.0, 0.0, 0.0, 1.0));
		outRecords[1] = pack_gpu_point(vec3<f32>(0.9, 0.0, 0.0), 6.0, vec4<f32>(0.0, 1.0, 0.0, 1.0));
		outRecords[2] = pack_gpu_point(vec3<f32>(0.0, 0.0, 0.0), 10.0, vec4<f32>(0.1, 0.8, 1.0, 1.0));
		outRecords[3] = pack_gpu_point(vec3<f32>(0.0, 0.8, 0.0), 6.0, vec4<f32>(1.0, 1.0, 0.0, 1.0));
	}
}`
	mod, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "host point writer", WGSL: shaderSrc})
	check(t, err)
	defer mod.Release()
	bgl, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{
		{Binding: 0, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
		{Binding: 1, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
	}})
	check(t, err)
	defer bgl.Release()
	pl, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{bgl}})
	check(t, err)
	defer pl.Release()
	cp, err := dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Layout: pl, Module: mod, EntryPoint: "main"})
	check(t, err)
	defer cp.Release()
	bg, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: bgl, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: records, Size: capPts * GPUPointRecordBytes},
		{Binding: 1, Buffer: indirect, Size: GPUPointIndirectBytes},
	}})
	check(t, err)
	defer bg.Release()

	// Item 0 selects record 2 (at center), item 1 is out-of-bounds (9999 -> clipped), items 2..3 select records 0, 1.
	var itemBytes [16]byte
	binary.LittleEndian.PutUint32(itemBytes[0:4], 2)
	binary.LittleEndian.PutUint32(itemBytes[4:8], 9999)
	binary.LittleEndian.PutUint32(itemBytes[8:12], 0)
	binary.LittleEndian.PutUint32(itemBytes[12:16], 1)
	check(t, dev.Queue().WriteBuffer(items, 0, itemBytes[:]))

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	tex, view := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: view, Format: format, Width: w, Height: h}

	s := NewScene()
	bounds := boxBounds(nt3dmath.Vec3{X: -1, Y: -1, Z: -1}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	nodeID, err := s.SetGeometry("pts", Geometry{
		GPUPoints: &GPUPoints{
			Records:  records,
			Items:    items,
			Indirect: indirect,
			Capacity: capPts,
			Bounds:   bounds,
		},
	})
	check(t, err)

	cam := DefaultCamera()
	cam.Azimuth = 90
	cam.Elevation = 0
	cam.Distance = 3
	f, err := s.Frame(cam, w, h)
	check(t, err)

	ticket, err := sess.RequestPick(GPUTarget{Width: w, Height: h}, w/2, h/2)
	check(t, err)

	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	cpass, err := enc.BeginComputePass(nil)
	check(t, err)
	cpass.SetPipeline(cp)
	cpass.SetBindGroup(0, bg, nil)
	cpass.Dispatch(1, 1, 1)
	check(t, cpass.End())
	check(t, sess.Encode(f, enc, target))
	cmd, err := enc.Finish()
	check(t, err)
	_, err = dev.Queue().Submit(cmd)
	check(t, err)
	check(t, sess.MarkSubmitted())

	img := readHostTarget(t, dev, tex, w, h, format, true)
	center := img.NRGBAAt(w/2, h/2)
	if center.B < 200 || center.G < 150 {
		t.Fatalf("center pixel = %v, want cyan point record 2", center)
	}

	var gotHit *GPUHit
	for range 20 {
		for _, h := range sess.PollPick() {
			if h.Ticket == ticket {
				hCopy := h
				gotHit = &hCopy
			}
		}
		if gotHit != nil {
			break
		}
		dev.Poll(wgpu.PollWait)
	}
	if gotHit == nil || !gotHit.Hit {
		t.Fatalf("expected GPU pick hit at center, got %+v", gotHit)
	}
	if gotHit.Node != nodeID || gotHit.Primitive != PointPrimitive || gotHit.Index != 2 || gotHit.Datum != 2 {
		t.Fatalf("GPUHit = %+v, want Node=%d PointPrimitive Index=2 Datum=2", *gotHit, nodeID)
	}

	// Standalone NewGPURenderer ignores GPUPoints without error, and a tiny
	// deviceLimit refuses oversized GPUPoints with ErrGPUPoints.
	standalone := &gpuRenderer{}
	defer standalone.Close()
	if _, err := standalone.Render(f); err != nil {
		t.Fatalf("standalone GPU render with GPUPoints failed: %v", err)
	}

	savedLimit := sess.g.deviceLimit
	sess.g.deviceLimit = 32
	enc2, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	err = sess.Encode(f, enc2, target)
	sess.g.deviceLimit = savedLimit
	enc2.DiscardEncoding()
	if !errors.Is(err, ErrGPUPoints) {
		t.Fatalf("Encode past deviceLimit: err = %v, want ErrGPUPoints", err)
	}
}
