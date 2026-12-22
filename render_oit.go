// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

const oitRevealFormat = gputypes.TextureFormatR8Unorm

const oitCompositeShader = `
@group(0) @binding(0) var oitAccum: texture_2d<f32>;
@group(0) @binding(1) var oitReveal: texture_2d<f32>;

@vertex fn vs_oit_composite(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u));
	return vec4<f32>(p * 2.0 - 1.0, 0.0, 1.0);
}

@fragment fn fs_oit_composite(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	let c = vec2<i32>(pos.xy);
	let reveal = textureLoad(oitReveal, c, 0).r;
	if reveal >= 0.99999 {
		discard;
	}
	let accum = textureLoad(oitAccum, c, 0);
	let avg = accum.rgb / max(accum.a, 1e-5);
	return vec4<f32>(avg, 1.0 - reveal);
}
`

type gpuOITShared struct {
	meshPipelines      [2]*wgpu.RenderPipeline
	texPipelines       [2]*wgpu.RenderPipeline
	arrayTexPipelines  [2]*wgpu.RenderPipeline
	outlinePipelines   [2][3]*wgpu.RenderPipeline
	creasePipelines    [2][3]*wgpu.RenderPipeline
	compositeShader    *wgpu.ShaderModule
	compositeGroup     *wgpu.BindGroupLayout
	compositeLayout    *wgpu.PipelineLayout
	compositePipelines [2]*wgpu.RenderPipeline
}

func (s *gpuOITShared) release() {
	for i := range 2 {
		if s.meshPipelines[i] != nil {
			s.meshPipelines[i].Release()
		}
		if s.texPipelines[i] != nil {
			s.texPipelines[i].Release()
		}
		if s.arrayTexPipelines[i] != nil {
			s.arrayTexPipelines[i].Release()
		}
		if s.compositePipelines[i] != nil {
			s.compositePipelines[i].Release()
		}
		for k := range 3 {
			if s.outlinePipelines[i][k] != nil {
				s.outlinePipelines[i][k].Release()
			}
			if s.creasePipelines[i][k] != nil {
				s.creasePipelines[i][k].Release()
			}
		}
	}
	if s.compositeLayout != nil {
		s.compositeLayout.Release()
	}
	if s.compositeGroup != nil {
		s.compositeGroup.Release()
	}
	if s.compositeShader != nil {
		s.compositeShader.Release()
	}
	*s = gpuOITShared{}
}

type gpuOITTarget struct {
	w, h, samples  int
	accum          *wgpu.Texture
	accumView      *wgpu.TextureView
	reveal         *wgpu.Texture
	revealView     *wgpu.TextureView
	accumMSAA      *wgpu.Texture
	accumMSAAView  *wgpu.TextureView
	revealMSAA     *wgpu.Texture
	revealMSAAView *wgpu.TextureView
	compositeBind  *wgpu.BindGroup
}

func (t *gpuOITTarget) release() {
	if t.compositeBind != nil {
		t.compositeBind.Release()
	}
	for _, v := range []*wgpu.TextureView{t.accumMSAAView, t.revealMSAAView, t.accumView, t.revealView} {
		if v != nil {
			v.Release()
		}
	}
	for _, tex := range []*wgpu.Texture{t.accumMSAA, t.revealMSAA, t.accum, t.reveal} {
		if tex != nil {
			tex.Release()
		}
	}
	*t = gpuOITTarget{}
}

func oitFragmentTargets() []gputypes.ColorTargetState {
	accumBlend := gputypes.BlendState{
		Color: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorOne, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd},
		Alpha: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorOne, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd},
	}
	revealBlend := gputypes.BlendState{
		Color: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorZero, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd},
		Alpha: gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorZero, DstFactor: gputypes.BlendFactorOneMinusSrcAlpha, Operation: gputypes.BlendOperationAdd},
	}
	return []gputypes.ColorTargetState{
		{Format: sceneFormat, Blend: &accumBlend, WriteMask: gputypes.ColorWriteMaskAll},
		{Format: oitRevealFormat, Blend: &revealBlend, WriteMask: gputypes.ColorWriteMaskAll},
	}
}

// weighted draws a transparent surface into the accumulation and revealage
// targets.
func (p pipelineSpec) weighted() pipelineSpec {
	p.label = "oit " + p.vertex + " " + p.fragment
	p.depth, p.targets = depthTested, oitFragmentTargets()
	return p
}

// oitKinds is which kinds of mesh something is wanted for: untextured,
// textured, and textured by a layer.
type oitKinds [3]bool

func (g *gpuRenderer) prepareOIT(dev *wgpu.Device, f Frame, drawn []bool) error {
	if !hasOITWork(f, drawn) {
		return nil
	}
	var needMesh, needOutline, needCrease oitKinds
	for i := range f.Draws {
		fd := &f.Draws[i]
		geom := &fd.Geometry
		if !drawn[i] || (!g.warming && fd.state.cameraOccluded) || !fd.transparent() {
			continue
		}
		kind := 0
		if mapped(*geom) {
			if hasShaderHook(*geom) {
				continue
			}
			kind = 1
			if geom.Material.layered() {
				kind = 2
			}
		}
		needMesh[kind] = true
		if geom.hasOutline() && fd.indexCount() > 0 {
			needOutline[kind] = true
			if fd.creased() {
				needCrease[kind] = true
			}
		}
	}
	if needMesh[1] && g.textureLayout == nil {
		if err := g.ensureTexturePipelines(dev); err != nil {
			return err
		}
	}
	if needMesh[2] && (g.arrayTextureLayout == nil || g.arrayShader == nil) {
		if err := g.ensureArrayTexturePipelines(dev); err != nil {
			return err
		}
	}

	compGroup, err := g.ensureOITPipelines(dev, needMesh, needOutline, needCrease)
	if err != nil {
		return err
	}
	return g.ensureOITTarget(dev, g.target.w, g.target.h, g.target.samples, compGroup)
}

// ensureOITPipelines makes the pipelines wanted, and what composites their
// targets, whose bind group layout it returns.
func (g *gpuRenderer) ensureOITPipelines(dev *wgpu.Device, needMesh, needOutline, needCrease oitKinds) (compGroup *wgpu.BindGroupLayout, err error) {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	os, idx, ms := &g.shared.oit, g.sampleIdx, g.multisample()
	if os.compositeShader == nil {
		if os.compositeShader, err = dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d oit composite", WGSL: oitCompositeShader}); err != nil {
			return nil, err
		}
		if os.compositeGroup, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
			Label: "nt3d oit composite group",
			Entries: []gputypes.BindGroupLayoutEntry{
				{Binding: 0, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat, ViewDimension: gputypes.TextureViewDimension2D}},
				{Binding: 1, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			},
		}); err != nil {
			return nil, err
		}
		if os.compositeLayout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{os.compositeGroup}}); err != nil {
			return nil, err
		}
	}
	composite := pipelineSpec{label: "nt3d oit composite", layout: os.compositeLayout, shader: os.compositeShader, vertex: "vs_oit_composite", fragment: "fs_oit_composite", depth: depthIgnored, ms: ms, blend: blendOver()}
	if err := composite.ensure(dev, &os.compositePipelines[idx]); err != nil {
		return nil, err
	}
	for kind, p := range [3]pipelineSpec{
		{layout: g.layout, shader: g.shader, ms: ms},
		{layout: g.textureLayout, shader: g.shader, ms: ms},
		{layout: g.arrayTextureLayout, shader: g.arrayShader, ms: ms},
	} {
		mesh, outline, crease := p, p, p
		mesh.vertex, mesh.fragment = "vs_texture", "fs_oit_texture"
		outline.vertex, outline.fragment, outline.cull = "vs_outline_map", "fs_oit_outline_blend", gputypes.CullModeFront
		crease.vertex, crease.fragment = "vs_crease", "fs_oit_outline_blend"
		if kind == 0 {
			mesh.vertex, outline.vertex = "vs_mesh", "vs_outline"
			mesh.fragment, outline.fragment, crease.fragment = "fs_oit_main", "fs_oit_main", "fs_oit_main"
		}
		for _, w := range [3]struct {
			need bool
			spec pipelineSpec
			to   **wgpu.RenderPipeline
		}{
			{needMesh[kind], mesh, [3]**wgpu.RenderPipeline{&os.meshPipelines[idx], &os.texPipelines[idx], &os.arrayTexPipelines[idx]}[kind]},
			{needOutline[kind], outline, &os.outlinePipelines[idx][kind]},
			{needCrease[kind], crease, &os.creasePipelines[idx][kind]},
		} {
			if !w.need {
				continue
			}
			if err := w.spec.weighted().ensure(dev, w.to); err != nil {
				return nil, err
			}
		}
	}
	return os.compositeGroup, nil
}

func (g *gpuRenderer) ensureOITTarget(dev *wgpu.Device, w, h, samples int, compGroup *wgpu.BindGroupLayout) (err error) {
	if g.oit.accum != nil && g.oit.w == w && g.oit.h == h && g.oit.samples == samples {
		return nil
	}
	g.oit.release()
	var next gpuOITTarget
	defer func() {
		if err != nil {
			next.release()
		}
	}()
	next.w, next.h, next.samples = w, h, samples
	size := wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}
	usage1x := wgpu.TextureUsageRenderAttachment | wgpu.TextureUsageTextureBinding

	if next.accum, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "oit accum", Size: size, MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D, Format: sceneFormat, Usage: usage1x}); err != nil {
		return err
	}
	if next.accumView, err = dev.CreateTextureView(next.accum, nil); err != nil {
		return err
	}
	if next.reveal, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "oit reveal", Size: size, MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D, Format: oitRevealFormat, Usage: usage1x}); err != nil {
		return err
	}
	if next.revealView, err = dev.CreateTextureView(next.reveal, nil); err != nil {
		return err
	}
	if samples > 1 {
		if next.accumMSAA, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "oit accum msaa", Size: size, MipLevelCount: 1, SampleCount: uint32(samples), Dimension: wgpu.TextureDimension2D, Format: sceneFormat, Usage: wgpu.TextureUsageRenderAttachment}); err != nil {
			return err
		}
		if next.accumMSAAView, err = dev.CreateTextureView(next.accumMSAA, nil); err != nil {
			return err
		}
		if next.revealMSAA, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "oit reveal msaa", Size: size, MipLevelCount: 1, SampleCount: uint32(samples), Dimension: wgpu.TextureDimension2D, Format: oitRevealFormat, Usage: wgpu.TextureUsageRenderAttachment}); err != nil {
			return err
		}
		if next.revealMSAAView, err = dev.CreateTextureView(next.revealMSAA, nil); err != nil {
			return err
		}
	}
	if next.compositeBind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "oit composite bind",
		Layout: compGroup,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, TextureView: next.accumView},
			{Binding: 1, TextureView: next.revealView},
		},
	}); err != nil {
		return err
	}
	g.oit = next
	return nil
}

func (g *gpuRenderer) encodeOITPass(f Frame, encoder *wgpu.CommandEncoder, depth *wgpu.TextureView) error {
	accumAtt := wgpu.RenderPassColorAttachment{
		View:       g.oit.accumView,
		LoadOp:     gputypes.LoadOpClear,
		StoreOp:    gputypes.StoreOpStore,
		ClearValue: gputypes.Color{R: 0, G: 0, B: 0, A: 0},
	}
	revealAtt := wgpu.RenderPassColorAttachment{
		View:       g.oit.revealView,
		LoadOp:     gputypes.LoadOpClear,
		StoreOp:    gputypes.StoreOpStore,
		ClearValue: gputypes.Color{R: 1, G: 0, B: 0, A: 1},
	}
	if g.target.samples > 1 {
		accumAtt.View = g.oit.accumMSAAView
		accumAtt.ResolveTarget = g.oit.accumView
		revealAtt.View = g.oit.revealMSAAView
		revealAtt.ResolveTarget = g.oit.revealView
	}
	pass, err := g.beginRenderPass(encoder, &wgpu.RenderPassDescriptor{
		ColorAttachments:       []wgpu.RenderPassColorAttachment{accumAtt, revealAtt},
		DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: depth, DepthLoadOp: gputypes.LoadOpLoad, DepthStoreOp: gputypes.StoreOpStore, StencilReadOnly: true},
	}, gpuStageScene)
	if err != nil {
		return err
	}
	g.bindLighting(pass)

	idx := g.sampleIdx
	g.shared.mu.Lock()
	meshPipe := g.shared.oit.meshPipelines[idx]
	texPipe := g.shared.oit.texPipelines[idx]
	arrayTexPipe := g.shared.oit.arrayTexPipelines[idx]
	outlinePipes := g.shared.oit.outlinePipelines[idx]
	creasePipes := g.shared.oit.creasePipelines[idx]
	g.shared.mu.Unlock()

	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		if fd.state.cameraOccluded || !fd.transparent() {
			continue
		}
		if geom.hasOutline() && fd.indexCount() > 0 {
			if mapped(*geom) {
				if d.geom.batches[slotTextured].count > 0 {
					op := outlinePipes[1]
					if geom.Material.layered() {
						op = outlinePipes[2]
					}
					g.setHookOrScenePipeline(pass, geom, op, hookPipeOITOutline)
					g.drawTextured(pass, f, d)
				}
			} else if d.geom.batches[slotMesh].count > 0 {
				pass.SetPipeline(outlinePipes[0])
				pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
				g.drawMeshSpansGPU(pass, fd, d, d.geom.batches[slotMesh].count, 0)
			}
		}
		if mapped(*geom) {
			if d.geom.batches[slotTextured].count > 0 {
				tp := texPipe
				if geom.Material.layered() {
					tp = arrayTexPipe
				}
				g.setHookOrScenePipeline(pass, geom, tp, hookPipeOIT)
				g.drawTextured(pass, f, d)
			}
		} else if b := d.geom.batches[slotMesh]; b.count > 0 {
			pass.SetPipeline(meshPipe)
			pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
			g.drawMeshSpansGPU(pass, fd, d, b.count, 0)
		}
		g.drawCreaseOIT(pass, f, d, creasePipes)
	}
	return pass.End()
}

func (g *gpuRenderer) drawOITComposite(pass *wgpu.RenderPassEncoder) {
	idx := g.sampleIdx
	g.shared.mu.Lock()
	compPipe := g.shared.oit.compositePipelines[idx]
	g.shared.mu.Unlock()
	pass.SetPipeline(compPipe)
	pass.SetBindGroup(0, g.oit.compositeBind, nil)
	pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
}
