// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	_ "embed"
	"encoding/binary"
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dsh "nimbleterminal.dev/nt3d/sh"
)

// The frame's Gaussian clouds are keyed as one slot (blendPlan.keySlots), so
// a run of the sorted order mixes clouds, and no one cloud's buffers can be
// bound to draw it. Each selected splat of those clouds is resolved once a
// frame, by a compute pass, into a record the shared slot's draw reads in
// sorted order: resolvedSplatBytes each.

//go:embed splat_resolve.wgsl
var splatResolveShader string

// resolvedSplats is the pipeline, among pointBlends' alpha ones, that draws
// the shared slot's resolved splats.
const resolvedSplats = 3

// splatResolveSource is the resolve module: the constant it shares with Go,
// the harmonics it shares with the scene shader, and the pass itself.
func splatResolveSource() string {
	harmonics, err := sceneShaderFiles.ReadFile("wgsl/scene_splat_sh.wgsl")
	if err != nil {
		panic("nt3d: missing scene shader part splat_sh")
	}
	return fmt.Sprintf("const maxPointPixels: f32 = %d.0;\n", MaxPointPixels) + nt3dsh.WGSL() + string(harmonics) + splatResolveShader
}

// resolveBind is a cloud's resolve bind group and the buffers it was made
// over; it is made again when any of them is another.
type resolveBind struct {
	bind    *wgpu.BindGroup
	buffers [9]*wgpu.Buffer
}

// initResolve makes the resolve pass's layout and its two pipelines.
func (s *gpuSort) initResolve(dev *wgpu.Device) error {
	entries := []gputypes.BindGroupLayoutEntry{{Binding: 0, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform, HasDynamicOffset: true}}}
	for binding := uint32(1); binding <= 8; binding++ {
		kind := gputypes.BufferBindingTypeReadOnlyStorage
		if binding == 8 {
			kind = gputypes.BufferBindingTypeStorage
		}
		entries = append(entries, gputypes.BindGroupLayoutEntry{Binding: binding, Visibility: wgpu.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: kind}})
	}
	var err error
	if s.resolveLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "splat resolve", Entries: entries}); err != nil {
		return err
	}
	module, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "splat resolve", WGSL: splatResolveSource()})
	if err != nil {
		return err
	}
	defer module.Release()
	layout, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "splat resolve", BindGroupLayouts: []*wgpu.BindGroupLayout{s.resolveLayout}})
	if err != nil {
		return err
	}
	defer layout.Release()
	if s.resolvePipeline, err = dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "splat resolve", Layout: layout, Module: module, EntryPoint: "resolve"}); err != nil {
		return err
	}
	s.resolveClusteredPipeline, err = dev.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: "splat resolve clustered", Layout: layout, Module: module, EntryPoint: "resolveClustered"})
	return err
}

// releaseResolveBinds drops the resolve bind groups and the shared slot's
// draw group, which hold the sort's buffers and the resolved splats.
func (s *gpuSort) releaseResolveBinds() {
	for _, b := range s.resolveBinds {
		if b.bind != nil {
			b.bind.Release()
		}
	}
	s.resolveBinds = nil
	if s.splatBind != nil {
		s.splatBind.Release()
	}
	s.splatBind, s.splatBound = nil, [4]*wgpu.Buffer{}
}

// encodeResolve records the resolve of the shared slot's clouds, total
// splats in all, and makes the bind group their one draw reads: the sorted
// order, the run table, and the resolved splats.
func (g *gpuRenderer) encodeResolve(dev *wgpu.Device, encoder *wgpu.CommandEncoder, f Frame, slots []sortSlot, total int) error {
	s := &g.sort
	if total == 0 {
		return nil
	}
	clouds := 0
	for _, sl := range slots {
		if sl.resolved > 0 {
			clouds++
		}
	}
	limit := s.limit()
	for _, b := range []struct {
		to    **wgpu.Buffer
		size  uint64
		usage gputypes.BufferUsage
		label string
	}{
		{&s.resolved, uint64(total) * resolvedSplatBytes, wgpu.BufferUsageStorage, "resolved splats"},
		{&s.resolveParams, uint64(clouds) * sortRecord, wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst, "resolve params"},
		// Zeros, for the bindings a cloud or the shared draw has nothing for:
		// as large as the largest record read from one, an instance's.
		{&s.blank, max(512, instanceRecordSize), wgpu.BufferUsageStorage, "blank"},
	} {
		grown, err := growSort(dev, b.to, b.size, limit, b.usage, b.label)
		if grown {
			s.releaseResolveBinds()
		}
		if err != nil {
			return err
		}
	}
	data := make([]byte, 0, clouds*sortRecord)
	for _, sl := range slots {
		if sl.resolved == 0 {
			continue
		}
		rec := appendResolveParams(data, f, &f.Draws[sl.draw], sl.matrix, sl.resolved-1, sl.count, sl.rangeBase, len(sl.ranges))
		data = append(rec, make([]byte, sortRecord-(len(rec)-len(data)))...)
	}
	if err := dev.Queue().WriteBuffer(s.resolveParams, 0, data); err != nil {
		return err
	}
	// A cloud's group binds what it has, and zeros for what it has not: a
	// cloud that draws every point has no order or ranges, a compact one no
	// precise axes, and so on.
	or := func(b *wgpu.Buffer) *wgpu.Buffer {
		if b == nil {
			return s.blank
		}
		return b
	}
	for len(s.resolveBinds) < clouds {
		s.resolveBinds = append(s.resolveBinds, resolveBind{})
	}
	cloud := 0
	for _, sl := range slots {
		if sl.resolved == 0 {
			continue
		}
		k := cloud
		cloud++
		if sl.count == 0 {
			continue
		}
		node := g.nodes[sl.draw]
		var order, ranges *wgpu.Buffer
		if sl.ranges != nil {
			order, ranges = sl.order, s.ranges
		}
		want := [9]*wgpu.Buffer{s.resolveParams, sl.points, or(order), or(ranges), or(node.sh.buffer), or(node.axes.buffer), or(node.shBytes.buffer), or(node.sprite.buffer), s.resolved}
		have := &s.resolveBinds[k]
		if have.bind != nil && have.buffers == want {
			continue
		}
		if have.bind != nil {
			have.bind.Release()
			have.bind = nil
		}
		entries := make([]wgpu.BindGroupEntry, len(want))
		for i, b := range want {
			entries[i] = wgpu.BindGroupEntry{Binding: uint32(i), Buffer: b}
		}
		entries[0].Size = sortRecord
		bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "splat resolve", Layout: s.resolveLayout, Entries: entries})
		if err != nil {
			return err
		}
		have.bind, have.buffers = bind, want
	}
	pass, err := s.timer.beginComputePass(encoder, &wgpu.ComputePassDescriptor{Label: "splat resolve"}, gpuStageCompute)
	if err != nil {
		return err
	}
	var pipeline *wgpu.ComputePipeline
	cloud = 0
	for _, sl := range slots {
		if sl.resolved == 0 {
			continue
		}
		k := cloud
		cloud++
		if sl.count == 0 {
			continue
		}
		want, groups := s.resolvePipeline, (sl.count+63)/64
		if sl.ranges != nil {
			want, groups = s.resolveClusteredPipeline, len(sl.ranges)
		}
		if pipeline != want {
			pipeline = want
			pass.SetPipeline(pipeline)
		}
		pass.SetBindGroup(0, s.resolveBinds[k].bind, []uint32{uint32(k * sortRecord)})
		dispatchFolded(pass, groups)
	}
	if err := pass.End(); err != nil {
		return err
	}
	// The shared draw's group, in the points' layout: the frame's uniform,
	// the sorted order, the run table, and the resolved splats where a
	// cloud's compact axes go. Nothing else is read.
	order, runs := s.payload[s.final], s.runs
	bound := [4]*wgpu.Buffer{g.uniform, order, runs, s.resolved}
	if s.splatBind != nil && s.splatBound == bound {
		return nil
	}
	if s.splatBind != nil {
		s.splatBind.Release()
		s.splatBind = nil
	}
	s.splatBind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "resolved splats", Layout: g.pointBindLayout, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: g.uniform, Size: uniformSize},
		{Binding: 1, Buffer: s.blank},
		{Binding: 2, Buffer: s.blank},
		{Binding: 3, Buffer: s.blank},
		{Binding: 4, Buffer: order},
		{Binding: 5, Buffer: s.blank},
		{Binding: 6, Buffer: runs, Size: 16},
		{Binding: 7, Buffer: s.resolved},
		{Binding: 8, Buffer: s.blank},
	}})
	s.splatBound = bound
	return err
}

// appendResolveParams appends a cloud's ResolveParams, as the resolve shader
// declares them: the cloud's draw under matrix, its records from base, and
// what it resolves, count points or rangeCount ranges from rangeBase.
func appendResolveParams(dst []byte, f Frame, draw *Draw, matrix nt3dmath.Mat4, base, count, rangeBase, rangeCount int) []byte {
	perspective := float32(0)
	if f.Perspective {
		perspective = 1
	}
	world := draw.world()
	inverse, _ := world.InverseAffine()
	normal := inverse.Transpose() // As an instance record's (transformRecord).
	dst = appendFloats(dst, matrix[:]...)
	dst = appendFloats(dst, world[:]...)
	dst = appendFloats(dst, normal[:12]...)
	dst = appendFloats(dst, f.Eye.X, f.Eye.Y, f.Eye.Z, perspective, f.Forward.X, f.Forward.Y, f.Forward.Z, 0)
	dst = appendFloats(dst, float32(f.Width), float32(f.Height), float32(draw.Geometry.PointStyle.ToonBands), draw.Geometry.PointStyle.SoftDistance)
	for _, v := range []int{base, count, rangeBase, rangeCount} {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(v))
	}
	return dst
}
