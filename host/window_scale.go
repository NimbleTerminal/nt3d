// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// windowViewport is what a window's target is fitted to, and whether it is
// smaller than the window's surface, in which case the app draws into a
// texture of the host's and the host scales it up. w and h are the
// surface's pixels and factor its pixels a point. A window asked for
// nothing draws into the surface itself, at exactly its size.
func windowViewport(w, h uint32, factor float64, opt Options) (Viewport, bool) {
	if !(factor > 0) {
		factor = 1
	}
	v := Viewport{Width: float64(w) / factor, Height: float64(h) / factor, PixelRatio: factor, RenderScale: opt.RenderScale, PixelBudget: opt.PixelBudget}
	fewer := opt.RenderScale > 0 && opt.RenderScale < 1
	if opt.PixelBudget > 0 && uint64(w)*uint64(h) > uint64(opt.PixelBudget) {
		fewer = true
	}
	return v, fewer
}

// scaleShader draws a texture over the whole of its target, filtered.
const scaleShader = `
@group(0) @binding(0) var source: texture_2d<f32>;
@group(0) @binding(1) var filtering: sampler;

struct Corner {
	@builtin(position) position: vec4f,
	@location(0) uv: vec2f,
}

@vertex
fn vs_scale(@builtin(vertex_index) i: u32) -> Corner {
	// One triangle that covers the target.
	let p = vec2f(f32((i << 1u) & 2u), f32(i & 2u));
	var c: Corner;
	c.position = vec4f(p * 2.0 - 1.0, 0.0, 1.0);
	c.uv = vec2f(p.x, 1.0 - p.y);
	return c;
}

@fragment
fn fs_scale(c: Corner) -> @location(0) vec4f {
	return textureSampleLevel(source, filtering, c.uv, 0.0);
}
`

// scaler is the texture a window's app draws into when it draws fewer
// pixels than the surface has, and the pass that scales it up.
type scaler struct {
	format   gputypes.TextureFormat
	shader   *wgpu.ShaderModule
	group    *wgpu.BindGroupLayout
	layout   *wgpu.PipelineLayout
	pipeline *wgpu.RenderPipeline
	sampler  *wgpu.Sampler

	width, height int
	texture       *wgpu.Texture
	view          *wgpu.TextureView
	bind          *wgpu.BindGroup
}

// target is the view to draw into, width by height pixels in format, made
// again when any of those changes.
func (s *scaler) target(dev *wgpu.Device, format gputypes.TextureFormat, width, height int) (*wgpu.TextureView, error) {
	if s.pipeline == nil || s.format != format {
		s.release()
		if err := s.setup(dev, format); err != nil {
			s.release()
			return nil, err
		}
	}
	if s.view != nil && s.width == width && s.height == height {
		return s.view, nil
	}
	s.releaseTexture()
	var err error
	if s.texture, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "nt3dhost scaled target",
		Size:          wgpu.Extent3D{Width: uint32(width), Height: uint32(height), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     wgpu.TextureDimension2D,
		Format:        format,
		Usage:         wgpu.TextureUsageRenderAttachment | wgpu.TextureUsageTextureBinding,
	}); err != nil {
		return nil, err
	}
	if s.view, err = dev.CreateTextureView(s.texture, nil); err != nil {
		s.releaseTexture()
		return nil, err
	}
	if s.bind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: s.group, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, TextureView: s.view},
		{Binding: 1, Sampler: s.sampler},
	}}); err != nil {
		s.releaseTexture()
		return nil, err
	}
	s.width, s.height = width, height
	return s.view, nil
}

func (s *scaler) setup(dev *wgpu.Device, format gputypes.TextureFormat) error {
	var err error
	if s.shader, err = dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3dhost scale", WGSL: scaleShader}); err != nil {
		return err
	}
	if s.group, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "nt3dhost scale",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 1, Visibility: wgpu.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
		},
	}); err != nil {
		return err
	}
	if s.layout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{s.group}}); err != nil {
		return err
	}
	if s.pipeline, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:       "nt3dhost scale",
		Layout:      s.layout,
		Vertex:      wgpu.VertexState{Module: s.shader, EntryPoint: "vs_scale"},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
		Multisample: gputypes.DefaultMultisampleState(),
		Fragment:    &wgpu.FragmentState{Module: s.shader, EntryPoint: "fs_scale", Targets: []gputypes.ColorTargetState{{Format: format, WriteMask: gputypes.ColorWriteMaskAll}}},
	}); err != nil {
		return err
	}
	if s.sampler, err = dev.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "nt3dhost scale",
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		AddressModeW: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
	}); err != nil {
		return err
	}
	s.format = format
	return nil
}

// draw scales what the app drew into the target up to the surface, in the
// frame's encoder, after the app's passes.
func (s *scaler) draw(enc *wgpu.CommandEncoder, surface *wgpu.TextureView) error {
	pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
		Label:            "nt3dhost scale",
		ColorAttachments: []wgpu.RenderPassColorAttachment{{View: surface, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}},
	})
	if err != nil {
		return err
	}
	pass.SetPipeline(s.pipeline)
	pass.SetBindGroup(0, s.bind, nil)
	pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	return pass.End()
}

func (s *scaler) releaseTexture() {
	if s.bind != nil {
		s.bind.Release()
	}
	if s.view != nil {
		s.view.Release()
	}
	if s.texture != nil {
		s.texture.Release()
	}
	s.bind, s.view, s.texture, s.width, s.height = nil, nil, nil, 0, 0
}

func (s *scaler) release() {
	s.releaseTexture()
	if s.sampler != nil {
		s.sampler.Release()
	}
	if s.pipeline != nil {
		s.pipeline.Release()
	}
	if s.layout != nil {
		s.layout.Release()
	}
	if s.group != nil {
		s.group.Release()
	}
	if s.shader != nil {
		s.shader.Release()
	}
	*s = scaler{}
}
