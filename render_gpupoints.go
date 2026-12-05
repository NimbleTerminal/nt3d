// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type gpuPointKey struct {
	records, items, indirect, transform *wgpu.Buffer
	capacity, drawCap                   uint32
}

// gpuPointDraw holds an instance set's GPU point indirect arguments, clamped
// count uniform, run-bounds uniform, and bind groups over caller-owned buffers.
type gpuPointDraw struct {
	key               gpuPointKey
	args, params, run *wgpu.Buffer
	bind, clamp       *wgpu.BindGroup
	indexed           bool
}

func (d *gpuPointDraw) releaseBinds() {
	if d.bind != nil {
		d.bind.Release()
	}
	if d.clamp != nil {
		d.clamp.Release()
	}
	d.bind, d.clamp, d.key = nil, nil, gpuPointKey{}
}

func (d *gpuPointDraw) release() {
	if d == nil {
		return
	}
	d.releaseBinds()
	for _, b := range []*wgpu.Buffer{d.args, d.params, d.run} {
		if b != nil {
			b.Release()
		}
	}
	*d = gpuPointDraw{}
}

const (
	gpuPointArgsBytes   = GPUPointIndirectBytes * (1 + maxPicks)
	gpuPointParamsBytes = 16
	gpuPointRunBytes    = 16
)

var gpuPointClampShader = fmt.Sprintf(`
struct Params { capacity: u32, pad0: u32, pad1: u32, pad2: u32 };
@group(0) @binding(0) var<storage, read> callerArgs: array<u32>;
@group(0) @binding(1) var<storage, read_write> pointArgs: array<u32>;
@group(0) @binding(2) var<uniform> params: Params;
@compute @workgroup_size(1) fn clamp_gpu_points() {
	let count = min(callerArgs[1], params.capacity);
	for (var k = 0u; k <= %du; k++) {
		pointArgs[4u * k] = 6u;
		pointArgs[4u * k + 1u] = count;
		pointArgs[4u * k + 2u] = select(0u, (k - 1u) << 28u, k > 0u);
		pointArgs[4u * k + 3u] = 0u;
	}
}`, maxPicks)

func (g *gpuRenderer) ensureGPUPointClamp(dev *wgpu.Device) (err error) {
	if g.pointClampPipeline != nil {
		return nil
	}
	if g.boxClampLayout == nil {
		g.boxClampLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d GPU indirect clamp", Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 1, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 2, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
		}})
		if err != nil {
			return err
		}
	}
	shader, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d GPU point clamp", WGSL: gpuPointClampShader})
	if err != nil {
		return err
	}
	defer shader.Release()
	layout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "nt3d GPU point clamp", BindGroupLayouts: []*wgpu.BindGroupLayout{g.boxClampLayout}})
	if err != nil {
		return err
	}
	defer layout.Release()
	g.pointClampPipeline, err = dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "nt3d GPU point clamp", Layout: layout, Module: shader, EntryPoint: "clamp_gpu_points"})
	return err
}

func (g *gpuRenderer) bindGPUPoints(dev *wgpu.Device, s *instanceSet, p *GPUPoints) error {
	recSize := uint64(p.Capacity) * GPUPointRecordBytes
	if err := g.checkUpload(int(recSize)); err != nil {
		return fmt.Errorf("%w: %d point records need %d bytes, more than the device's %d-byte binding limit", ErrGPUPoints, p.Capacity, recSize, g.deviceLimit)
	}
	drawCap := p.drawCapacity()
	var itemsSize uint64
	if p.Items != nil {
		itemsSize = uint64(drawCap) * 4
		if err := g.checkUpload(int(itemsSize)); err != nil {
			return fmt.Errorf("%w: %d point item indices need %d bytes, more than the device's %d-byte binding limit", ErrGPUPoints, drawCap, itemsSize, g.deviceLimit)
		}
	}
	if err := g.ensureGPUPointClamp(dev); err != nil {
		return err
	}

	d := s.gpuPoints
	if d == nil {
		d = &gpuPointDraw{}
		var err error
		if d.args, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d GPU point args", Size: gpuPointArgsBytes, Usage: wgpu.BufferUsageIndirect | wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc}); err != nil {
			return err
		}
		if d.params, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d GPU point capacity", Size: gpuPointParamsBytes, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
			d.release()
			return err
		}
		if d.run, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d GPU point run", Size: gpuPointRunBytes, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
			d.release()
			return err
		}
		s.gpuPoints = d
	}

	key := gpuPointKey{
		records:   p.Records,
		items:     p.Items,
		indirect:  p.Indirect,
		transform: s.transform,
		capacity:  p.Capacity,
		drawCap:   drawCap,
	}
	if d.key == key {
		return nil
	}
	d.releaseBinds()

	var params [gpuPointParamsBytes]byte
	binary.LittleEndian.PutUint32(params[:4], drawCap)
	if err := dev.Queue().WriteBuffer(d.params, 0, params[:]); err != nil {
		return err
	}
	// Run.count holds p.Capacity so indexed GPU point shaders clamp/cull any
	// out-of-range item index before indexing points[].
	var run [gpuPointRunBytes]byte
	binary.LittleEndian.PutUint32(run[4:8], p.Capacity)
	if err := dev.Queue().WriteBuffer(d.run, 0, run[:]); err != nil {
		return err
	}

	orderBuf, orderSize := g.zeros, uint64(4)
	if p.Items != nil {
		orderBuf, orderSize = p.Items, itemsSize
	}

	var err error
	d.bind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d GPU points", Layout: g.pointBindLayout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: g.uniform, Size: uniformSize},
		{Binding: 1, Buffer: g.zeros, Size: 48},
		{Binding: 2, Buffer: s.transform, Size: uint64(s.capacity) * instanceRecordSize},
		{Binding: 3, Buffer: p.Records, Size: recSize},
		{Binding: 4, Buffer: orderBuf, Size: orderSize},
		{Binding: 5, Buffer: g.zeros, Size: 64},
		{Binding: 6, Buffer: d.run, Size: gpuPointRunBytes},
		{Binding: 7, Buffer: g.zeros, Size: 48},
		{Binding: 8, Buffer: g.zeros, Size: 48},
	}})
	if err != nil {
		return err
	}
	d.clamp, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d GPU point clamp", Layout: g.boxClampLayout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: p.Indirect, Size: GPUPointIndirectBytes},
		{Binding: 1, Buffer: d.args, Size: gpuPointArgsBytes},
		{Binding: 2, Buffer: d.params, Size: gpuPointParamsBytes},
	}})
	if err != nil {
		d.releaseBinds()
		return err
	}
	d.indexed = p.Items != nil
	d.key = key
	return nil
}

func (g *gpuRenderer) clampGPUPoints(enc *wgpu.CommandEncoder) error {
	var pass *wgpu.ComputePassEncoder
	for _, d := range g.draws {
		if d.set.gpuPoints == nil {
			continue
		}
		if pass == nil {
			var err error
			if pass, err = g.beginComputePass(enc, &wgpu.ComputePassDescriptor{Label: "nt3d GPU point clamp"}, gpuStageCompute); err != nil {
				return err
			}
			pass.SetPipeline(g.pointClampPipeline)
		}
		pass.SetBindGroup(0, d.set.gpuPoints.clamp, nil)
		pass.Dispatch(1, 1, 1)
	}
	if pass == nil {
		return nil
	}
	return pass.End()
}

func (g *gpuRenderer) drawGPUPoints(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw, additive bool) {
	gp := d.set.gpuPoints
	style := f.Draws[d.index].Geometry.PointStyle
	var pipe *wgpu.RenderPipeline
	switch {
	case additive && gp.indexed:
		pipe = g.gpuPointAddIndexedPipeline(int(style.Shape))
	case additive:
		pipe = g.pointBlendPipeline(1, int(style.Shape))
	case gp.indexed:
		pipe = g.gpuPointIndexedPipeline()
	default:
		pipe = g.slotPipeline(slotPoint)
	}
	g.setScenePipeline(pass, pipe)
	pass.SetBindGroup(0, gp.bind, noRunOffset)
	pass.DrawIndirect(gp.args, 0)
}

func (g *gpuRenderer) releaseGPUPointClamp() {
	if g.pointClampPipeline != nil {
		g.pointClampPipeline.Release()
		g.pointClampPipeline = nil
	}
}
