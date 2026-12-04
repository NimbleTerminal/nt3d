// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// gpuBoxKey is what a GPU box draw's bind groups hold: the caller's
// buffers, the capacity bound of the records, and the set's transforms.
type gpuBoxKey struct {
	records, indirect, transform *wgpu.Buffer
	capacity                     uint32
}

// gpuBoxDraw is an instance set's draw of GPU boxes: nt3d's indirect
// arguments, which the clamp pass writes each frame and the scene pass
// draws from, the capacity the pass clamps to, and the bind groups over the
// caller's buffers: the scene's (the records in place of the items) and the
// clamp pass's. It lives as long as its set, across frames; its bind groups
// are made again when the buffers change, and released, with the set, by
// the first frame encoded without them.
type gpuBoxDraw struct {
	key          gpuBoxKey
	args, params *wgpu.Buffer
	bind, clamp  *wgpu.BindGroup
}

func (d *gpuBoxDraw) releaseBinds() {
	if d.bind != nil {
		d.bind.Release()
	}
	if d.clamp != nil {
		d.clamp.Release()
	}
	d.bind, d.clamp, d.key = nil, nil, gpuBoxKey{}
}

func (d *gpuBoxDraw) release() {
	if d == nil {
		return
	}
	d.releaseBinds()
	if d.args != nil {
		d.args.Release()
	}
	if d.params != nil {
		d.params.Release()
	}
	*d = gpuBoxDraw{}
}

// gpuBoxArgsBytes is nt3d's indirect arguments for a GPU box draw: the
// scene's, then one for each GPU pick column, whose first vertex carries the
// column in its high bits (see pick.wgsl).
const gpuBoxArgsBytes = GPUBoxIndirectBytes * (1 + maxPicks)

// gpuBoxParamsBytes is the clamp pass's uniform, the shader's Params: the
// capacity, padded to a uniform's sixteen bytes.
const gpuBoxParamsBytes = 16

// gpuBoxClampShader writes a GPU box draw's arguments from the caller's:
// its instance count clamped to the capacity, and nothing else of the
// caller's, so the draw is 36 vertices of records 0..count-1 whatever the
// caller wrote; then the same for each pick column, from vertex column<<28.
// It is a module of its own, its bindings from 0 (as Metal needs; see
// setupDevice), where the scene shader's are taken.
var gpuBoxClampShader = fmt.Sprintf(`
struct Params { capacity: u32, pad0: u32, pad1: u32, pad2: u32 };
@group(0) @binding(0) var<storage, read> callerArgs: array<u32>;
@group(0) @binding(1) var<storage, read_write> boxArgs: array<u32>;
@group(0) @binding(2) var<uniform> params: Params;
@compute @workgroup_size(1) fn clamp_gpu_boxes() {
	let count = min(callerArgs[1], params.capacity);
	for (var k = 0u; k <= %du; k++) {
		boxArgs[4u * k] = 36u;
		boxArgs[4u * k + 1u] = count;
		boxArgs[4u * k + 2u] = select(0u, (k - 1u) << 28u, k > 0u);
		boxArgs[4u * k + 3u] = 0u;
	}
}`, maxPicks)

// ensureGPUBoxClamp makes the clamp pass's pipeline, once.
func (g *gpuRenderer) ensureGPUBoxClamp(dev *wgpu.Device) (err error) {
	if g.boxClampPipeline != nil {
		return nil
	}
	if g.boxClampLayout == nil {
		g.boxClampLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d GPU box clamp", Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 1, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 2, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
		}})
		if err != nil {
			return err
		}
	}
	shader, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d GPU box clamp", WGSL: gpuBoxClampShader})
	if err != nil {
		return err
	}
	defer shader.Release()
	layout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "nt3d GPU box clamp", BindGroupLayouts: []*wgpu.BindGroupLayout{g.boxClampLayout}})
	if err != nil {
		return err
	}
	defer layout.Release()
	g.boxClampPipeline, err = dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "nt3d GPU box clamp", Layout: layout, Module: shader, EntryPoint: "clamp_gpu_boxes"})
	return err
}

// bindGPUBoxes readies a set's draw of GPU boxes b: its arguments and
// capacity buffers, made once, and its bind groups, made again when the
// buffers or capacity change. The groups it replaces were the previous
// frame's, which a session has submitted (see prepareTextures).
func (g *gpuRenderer) bindGPUBoxes(dev *wgpu.Device, s *instanceSet, b *GPUBoxes) error {
	size := uint64(b.Capacity) * GPUBoxRecordBytes
	if err := g.checkUpload(int(size)); err != nil {
		return fmt.Errorf("%w: %d records need %d bytes, more than the device's %d-byte binding limit", ErrGPUBoxes, b.Capacity, size, g.deviceLimit)
	}
	if err := g.ensureGPUBoxClamp(dev); err != nil {
		return err
	}
	d := s.gpuBoxes
	if d == nil {
		d = &gpuBoxDraw{}
		var err error
		if d.args, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d GPU box args", Size: gpuBoxArgsBytes, Usage: wgpu.BufferUsageIndirect | wgpu.BufferUsageStorage | wgpu.BufferUsageCopySrc}); err != nil {
			return err
		}
		if d.params, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d GPU box capacity", Size: gpuBoxParamsBytes, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
			d.release()
			return err
		}
		s.gpuBoxes = d
	}
	key := gpuBoxKey{records: b.Records, indirect: b.Indirect, transform: s.transform, capacity: b.Capacity}
	if d.key == key {
		return nil
	}
	// Until both groups exist the key stays zero: a draw that fails here
	// is made again next frame, not drawn from half made.
	d.releaseBinds()
	params := make([]byte, gpuBoxParamsBytes)
	binary.LittleEndian.PutUint32(params, b.Capacity)
	if err := dev.Queue().WriteBuffer(d.params, 0, params); err != nil {
		return err
	}
	var err error
	d.bind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d GPU boxes", Layout: g.bindLayout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: g.uniform, Size: uniformSize},
		{Binding: 1, Buffer: b.Records, Size: size},
		{Binding: 2, Buffer: s.transform, Size: uint64(s.capacity) * instanceRecordSize},
	}})
	if err != nil {
		return err
	}
	d.clamp, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d GPU box clamp", Layout: g.boxClampLayout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: b.Indirect, Size: GPUBoxIndirectBytes},
		{Binding: 1, Buffer: d.args, Size: gpuBoxArgsBytes},
		{Binding: 2, Buffer: d.params, Size: gpuBoxParamsBytes},
	}})
	if err != nil {
		d.releaseBinds()
		return err
	}
	d.key = key
	return nil
}

// clampGPUBoxes records the pass that writes every GPU box draw's
// arguments, ahead of the passes that draw them, and after any host compute
// recorded earlier into the encoder, whose writes it and they see.
func (g *gpuRenderer) clampGPUBoxes(enc *wgpu.CommandEncoder) error {
	var pass *wgpu.ComputePassEncoder
	for _, d := range g.draws {
		if d.set.gpuBoxes == nil {
			continue
		}
		if pass == nil {
			var err error
			if pass, err = g.beginComputePass(enc, &wgpu.ComputePassDescriptor{Label: "nt3d GPU box clamp"}, gpuStageCompute); err != nil {
				return err
			}
			pass.SetPipeline(g.boxClampPipeline)
		}
		pass.SetBindGroup(0, d.set.gpuBoxes.clamp, nil)
		pass.Dispatch(1, 1, 1)
	}
	if pass == nil {
		return nil
	}
	return pass.End()
}

// drawGPUBoxes draws a set's GPU boxes from nt3d's arguments, at offset 0,
// through the box pipeline, the caller's records bound as its items.
func (g *gpuRenderer) drawGPUBoxes(pass *wgpu.RenderPassEncoder, d gpuDraw) {
	g.setScenePipeline(pass, g.slotPipeline(slotBox))
	pass.SetBindGroup(0, d.set.gpuBoxes.bind, nil)
	pass.DrawIndirect(d.set.gpuBoxes.args, 0)
}

func (g *gpuRenderer) releaseGPUBoxClamp() {
	if g.boxClampPipeline != nil {
		g.boxClampPipeline.Release()
		g.boxClampPipeline = nil
	}
	if g.boxClampLayout != nil {
		g.boxClampLayout.Release()
		g.boxClampLayout = nil
	}
}
