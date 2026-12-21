// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type shadowTarget struct {
	size        int
	faces       []*wgpu.TextureView
	texture     *wgpu.Texture
	view        *wgpu.TextureView
	bind        *wgpu.BindGroup
	scratch     *wgpu.Texture
	scratchView *wgpu.TextureView
}

func (t *shadowTarget) release() {
	for _, v := range t.faces {
		v.Release()
	}
	if t.scratchView != nil {
		t.scratchView.Release()
	}
	if t.scratch != nil {
		t.scratch.Release()
	}
	if t.bind != nil {
		t.bind.Release()
	}
	if t.view != nil {
		t.view.Release()
	}
	if t.texture != nil {
		t.texture.Release()
	}
	*t = shadowTarget{}
}
func (g *gpuRenderer) makeShadowTarget(dev *wgpu.Device, size, layers int) (t shadowTarget, err error) {
	defer func() {
		if err != nil {
			t.release()
		}
	}()
	t.size = size
	t.texture, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "shadow depth", Size: wgpu.Extent3D{Width: uint32(size), Height: uint32(size), DepthOrArrayLayers: uint32(layers)}, MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D, Format: gputypes.TextureFormatDepth32Float, Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding})
	if err != nil {
		return
	}
	t.view, err = dev.CreateTextureView(t.texture, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension2DArray, ArrayLayerCount: uint32(layers), MipLevelCount: 1})
	if err != nil {
		return
	}
	if size > 1 {
		t.scratch, err = dev.CreateTexture(&wgpu.TextureDescriptor{Label: "shadow cutout scratch", Size: wgpu.Extent3D{Width: uint32(size), Height: uint32(size), DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D, Format: gputypes.TextureFormatR8Unorm, Usage: gputypes.TextureUsageRenderAttachment})
		if err != nil {
			return
		}
		t.scratchView, err = dev.CreateTextureView(t.scratch, nil)
		if err != nil {
			return
		}
	}
	for i := 0; i < layers; i++ {
		v, e := dev.CreateTextureView(t.texture, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension2D, BaseArrayLayer: uint32(i), ArrayLayerCount: 1, MipLevelCount: 1})
		if e != nil {
			err = e
			return
		}
		t.faces = append(t.faces, v)
	}
	t.bind, err = g.sceneLightingBind(dev, t.view, &g.reflection)

	return
}
func shadowPass(encoder *wgpu.CommandEncoder, view *wgpu.TextureView) (*wgpu.RenderPassEncoder, error) {
	return encoder.BeginRenderPass(&wgpu.RenderPassDescriptor{DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: view, DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1, StencilReadOnly: true}})
}

func (g *gpuRenderer) shadowPipeline(dev *wgpu.Device, layout *wgpu.PipelineLayout, vertex, fragment string, cull gputypes.CullMode) (*wgpu.RenderPipeline, error) {
	return g.shadowPipelineWithShader(dev, layout, g.shader, vertex, fragment, cull)
}

func (g *gpuRenderer) shadowPipelineWithShader(dev *wgpu.Device, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string, cull gputypes.CullMode) (*wgpu.RenderPipeline, error) {
	label := vertex + fragment
	if cull == gputypes.CullModeNone {
		label += " double"
	}
	d := &wgpu.RenderPipelineDescriptor{Label: label, Layout: layout, Vertex: wgpu.VertexState{Module: shader, EntryPoint: vertex}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: gputypes.DefaultMultisampleState()}
	if fragment != "" {
		d.Fragment = &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: gputypes.TextureFormatR8Unorm, WriteMask: gputypes.ColorWriteMaskAll}}}
	}
	return dev.CreateRenderPipeline(d)
}
func (g *gpuRenderer) setupShadowPipelines(dev *wgpu.Device) (err error) {
	// The mesh and box shadow pipelines are made when a shadow pass first
	// draws with them (shadowScenePipeline).
	return g.clearNoShadow(dev)
}

func (g *gpuRenderer) clearNoShadow(dev *wgpu.Device) error {
	// Initialize the fallback once; queue submission precedes all scene renders.
	enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "clear no shadow"})
	if err != nil {
		return err
	}
	pass, err := shadowPass(enc, g.noShadow.faces[0])
	if err != nil {
		enc.DiscardEncoding()
		return err
	}
	if err = pass.End(); err != nil {
		enc.DiscardEncoding()
		return err
	}
	cmd, err := enc.Finish()
	if err != nil {
		return err
	}
	_, err = dev.Queue().Submit(cmd)
	if err != nil {
		cmd.Release()
		return err
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
	return nil
}

// drawShadow records opaque front faces and alpha-tested cutouts from the light.
// Opaque pipelines have no color targets. Cutouts need a separate pass with
// R8 scratch to satisfy wgpu fragment validation and Vulkan pass compatibility.
// Partly camera-occluded draws (hasVisSpans) still draw all indices here so
// camera-hidden clusters cast shadows onto visible receivers, matching software.
func (g *gpuRenderer) drawShadow(f Frame, encoder *wgpu.CommandEncoder) error {
	for i := range g.shadowTarget.faces {
		if err := g.drawShadowFace(f, encoder, i); err != nil {
			return err
		}
	}
	return nil
}
func (g *gpuRenderer) drawShadowFace(f Frame, encoder *wgpu.CommandEncoder, face int) error {
	pass, err := g.beginRenderPass(encoder, &wgpu.RenderPassDescriptor{DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: g.shadowTarget.faces[face], DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1, StencilReadOnly: true}}, gpuStageShadow)
	if err != nil {
		return err
	}
	// Never bind the map being written; this group is required by the layouts.
	hasCutout := false
	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		if g.shadowClipped(d, geom) {
			// Cut by clip planes: drawn in the second pass, which has the
			// fragment stage that cuts it.
			hasCutout = true
			continue
		}
		if !fd.transparent() && !fd.transmitting() {
			double := geom.Material.doubleSided()
			if mapped(*geom) {
				if d.geom.batches[slotTextured].count > 0 {
					if geom.Material != nil && geom.Material.cutout() {
						hasCutout = true
					} else {
						fallback, hookSlot := 2, 0
						if double {
							fallback, hookSlot = 5, 2
						}
						pass.SetPipeline(g.hookOrShadowPipeline(geom, fallback, hookSlot))
						pass.SetBindGroup(1, g.noShadow.bind, nil)
						g.drawTexturedOffset(pass, f, d, uint32(face)<<28)
					}
				}
			} else if b := d.geom.batches[slotMesh]; b.count > 0 {
				slot := 0
				if double {
					slot = 4
				}
				pass.SetPipeline(g.shadowScenePipeline(slot))
				pass.SetBindGroup(1, g.noShadow.bind, nil)
				pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
				pass.Draw(gputypes.DrawArgs{VertexCount: b.count, InstanceCount: d.count, FirstVertex: uint32(face) << 28})
			}
		}
		if b := d.geom.batches[slotBox]; b.count > 0 {
			pass.SetPipeline(g.shadowScenePipeline(1))
			pass.SetBindGroup(1, g.noShadow.bind, nil)
			pass.SetBindGroup(0, d.set.binds[slotBox], nil)
			pass.Draw(gputypes.DrawArgs{VertexCount: 36, InstanceCount: b.count, FirstVertex: uint32(face) << 28})
		}
	}
	if err := pass.End(); err != nil {
		return err
	}
	if !hasCutout {
		return nil
	}
	// Preserve opaque depth and only use the pipeline with one color target.
	pass, err = g.beginRenderPass(encoder, &wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: g.shadowTarget.scratchView, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpDiscard}}, DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: g.shadowTarget.faces[face], DepthLoadOp: gputypes.LoadOpLoad, DepthStoreOp: gputypes.StoreOpStore, StencilReadOnly: true}}, gpuStageShadow)
	if err != nil {
		return err
	}
	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		if g.shadowClipped(d, geom) {
			g.drawClippedShadow(pass, f, d, fd, face)
			continue
		}
		if !fd.transparent() && !fd.transmitting() && mapped(*geom) && d.geom.batches[slotTextured].count > 0 && geom.Material != nil && geom.Material.cutout() {
			fallback, hookSlot := 3, 1
			if geom.Material.doubleSided() {
				fallback, hookSlot = 6, 3
			}
			pass.SetPipeline(g.hookOrShadowPipeline(geom, fallback, hookSlot))
			pass.SetBindGroup(1, g.noShadow.bind, nil)
			g.drawTexturedOffset(pass, f, d, uint32(face)<<28)
		}
	}
	return pass.End()
}

// shadowClipped reports whether a draw's shadow is cut by clip planes, and
// so drawn by the pipelines that cut it. A geometry with a shader hook has
// pipelines of its own, which do not: it casts its whole shadow.
func (g *gpuRenderer) shadowClipped(d gpuDraw, geom *Geometry) bool {
	if d.set == nil || !d.set.clipped {
		return false
	}
	_, hooked := hookProgramKeyFor(geom)
	return !hooked
}

// drawClippedShadow draws the shadow of a draw that clip planes cut: as
// drawShadowFace's first pass draws the others, with a fragment stage that
// leaves out what is cut away.
func (g *gpuRenderer) drawClippedShadow(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw, fd *Draw, face int) {
	geom := &fd.Geometry
	if !fd.transparent() && !fd.transmitting() {
		double := geom.Material.doubleSided()
		if mapped(*geom) {
			if d.geom.batches[slotTextured].count > 0 {
				slot := 9
				switch cutout := geom.Material != nil && geom.Material.cutout(); {
				case cutout && double:
					slot = 6
				case cutout:
					slot = 3
				case double:
					slot = 11
				}
				pass.SetPipeline(g.shadowScenePipeline(texturedShadowSlot(slot, geom.Material)))
				pass.SetBindGroup(1, g.noShadow.bind, nil)
				g.drawTexturedOffset(pass, f, d, uint32(face)<<28)
			}
		} else if b := d.geom.batches[slotMesh]; b.count > 0 {
			slot := 7
			if double {
				slot = 10
			}
			pass.SetPipeline(g.shadowScenePipeline(slot))
			pass.SetBindGroup(1, g.noShadow.bind, nil)
			pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
			pass.Draw(gputypes.DrawArgs{VertexCount: b.count, InstanceCount: d.count, FirstVertex: uint32(face) << 28})
		}
	}
	if b := d.geom.batches[slotBox]; b.count > 0 {
		pass.SetPipeline(g.shadowScenePipeline(8))
		pass.SetBindGroup(1, g.noShadow.bind, nil)
		pass.SetBindGroup(0, d.set.binds[slotBox], nil)
		pass.Draw(gputypes.DrawArgs{VertexCount: 36, InstanceCount: b.count, FirstVertex: uint32(face) << 28})
	}
}
