// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type shadowTarget struct {
	size    int
	faces   []*wgpu.TextureView
	texture *wgpu.Texture
	view    *wgpu.TextureView
	bind    *wgpu.BindGroup
}

func (t *shadowTarget) release() {
	for _, v := range t.faces {
		v.Release()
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

func (g *gpuRenderer) shadowPipelineWithShader(dev *wgpu.Device, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string, cull gputypes.CullMode) (*wgpu.RenderPipeline, error) {
	label := vertex + fragment
	if cull == gputypes.CullModeNone {
		label += " double"
	}
	d := &wgpu.RenderPipelineDescriptor{Label: label, Layout: layout, Vertex: wgpu.VertexState{Module: shader, EntryPoint: vertex}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: gputypes.DefaultMultisampleState()}
	if fragment != "" {
		d.Fragment = &wgpu.FragmentState{Module: shader, EntryPoint: fragment} // To cut by: a shadow pass has no color target.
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

// drawShadow records every caster's depth from the light, a pass for each of
// the map's faces. Opaque pipelines have no fragment stage; cutouts, and what
// clip planes cut, have one that only discards.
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
	first := uint32(face) << 28
	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		clipped := g.shadowClipped(d, geom)
		if !fd.transparent() && !fd.transmitting() {
			if mapped(*geom) {
				if d.geom.batches[slotTextured].count > 0 {
					pass.SetPipeline(g.texturedShadowPipeline(geom, clipped))
					// Never bind the map being written; this group is required by the layouts.
					pass.SetBindGroup(1, g.noShadow.bind, nil)
					g.drawTexturedOffset(pass, f, d, first)
				}
			} else if b := d.geom.batches[slotMesh]; b.count > 0 {
				slot := 0
				switch double := geom.Material.doubleSided(); {
				case clipped && double:
					slot = 10
				case clipped:
					slot = 7
				case double:
					slot = 4
				}
				pass.SetPipeline(g.shadowScenePipeline(slot))
				pass.SetBindGroup(1, g.noShadow.bind, nil)
				pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
				pass.Draw(gputypes.DrawArgs{VertexCount: b.count, InstanceCount: d.count, FirstVertex: first})
			}
		}
		if b := d.geom.batches[slotBox]; b.count > 0 {
			slot := 1
			if clipped {
				slot = 8
			}
			pass.SetPipeline(g.shadowScenePipeline(slot))
			pass.SetBindGroup(1, g.noShadow.bind, nil)
			pass.SetBindGroup(0, d.set.binds[slotBox], nil)
			pass.Draw(gputypes.DrawArgs{VertexCount: 36, InstanceCount: b.count, FirstVertex: first})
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

// texturedShadowPipeline draws a textured mesh into a shadow map: whole, cut
// out by its texture (which cuts by clip planes too), or cut by clip planes
// alone.
func (g *gpuRenderer) texturedShadowPipeline(geom *Geometry, clipped bool) *wgpu.RenderPipeline {
	cutout, double := geom.Material != nil && geom.Material.cutout(), geom.Material.doubleSided()
	slot, hookSlot := 2, 0
	switch {
	case cutout && double:
		slot, hookSlot = 6, 3
	case cutout:
		slot, hookSlot = 3, 1
	case clipped && double:
		slot = 11
	case clipped:
		slot = 9
	case double:
		slot, hookSlot = 5, 2
	}
	return g.hookOrShadowPipeline(geom, slot, hookSlot)
}
