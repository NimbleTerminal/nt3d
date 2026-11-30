// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// The scene shader's own pipelines are made when a frame first draws with
// them, never all at once: a browser compiles every pipeline it is asked for
// before it shows another frame (seconds for the whole set on a phone), so a
// scene pays only for the kinds it holds. GPUSession.Warm pays ahead of time.
//
// A scenePipe names one of them within a scenePipelineSet.
type scenePipe int

const (
	pipeSlot    scenePipe = 0                                   // Plus the slot: slotPipelines of them.
	pipeHoldout           = pipeSlot + scenePipe(slotPipelines) // Depth-only occluders.
	pipeBlend             = pipeHoldout + 1                     // Plus the side: transparent meshes' back faces, then front.
	pipePoint             = pipeBlend + 2                       // Plus blend*4 + shape: blended points.
	pipeDrop              = pipePoint + 8                       // Drop shadows.
)

// scene is where the set keeps the pipeline id names.
func (ps *scenePipelineSet) scene(id scenePipe) **wgpu.RenderPipeline {
	switch {
	case id < pipeHoldout:
		return &ps.pipelines[id]
	case id == pipeHoldout:
		return &ps.holdoutPipeline
	case id < pipePoint:
		return &ps.blendPipelines[id-pipeBlend]
	case id < pipeDrop:
		return &ps.pointBlends[(id-pipePoint)/4][(id-pipePoint)%4]
	}
	return &ps.dropPipeline
}

// createScenePipeline makes the pipeline id names, at a sample count.
func (g *gpuRenderer) createScenePipeline(dev *wgpu.Device, id scenePipe, ms gputypes.MultisampleState) (*wgpu.RenderPipeline, error) {
	switch {
	case id < pipeHoldout:
		i := int(id)
		entry := slotEntryPoints[i]
		primitive := gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeBack}
		if i == slotPoint || i == slotLine || i >= slotUI {
			primitive.CullMode = gputypes.CullModeNone
		}
		fragment := "fs_main"
		if i == slotUI {
			fragment = "fs_overlay" // Overlays: no highlight or fog.
		}
		layout := g.layout
		if i == slotPoint {
			layout = g.pointLayout
		}
		return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: entry, Layout: layout, Vertex: wgpu.VertexState{Module: g.shader, EntryPoint: entry}, Primitive: primitive, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
	case id == pipeHoldout:
		return holdoutPipelineMS(dev, g.layout, g.shader, ms)
	case id < pipePoint:
		side := int(id - pipeBlend)
		return blendPipelineMS(dev, g.layout, g.shader, [2]string{"vs_mesh_back", "vs_mesh"}[side], "fs_main", side, ms)
	case id < pipeDrop:
		blend, shape := int(id-pipePoint)/4, int(id-pipePoint)%4
		if blend == 0 && shape == resolvedSplats {
			// The shared slot's resolved splats.
			return pointPipelineMS(dev, g.pointLayout, g.shader, "vs_gaussian_resolved", "fs_gaussian", false, ms)
		}
		if blend == 1 && shape >= int(GaussianPoint) {
			return nil, fmt.Errorf("nt3d: no additive pipeline for point shape %d", shape) // Gaussians require alpha blending.
		}
		vertex := [2]string{"vs_point_sorted", "vs_point"}[blend]
		if shape == int(GaussianPoint) {
			vertex = "vs_gaussian"
		}
		fragment := [2][3]string{{"fs_point_alpha", "fs_point_alpha_soft", "fs_gaussian"}, {"fs_point_add", "fs_point_add_soft", "fs_gaussian"}}[blend][shape]
		return pointPipelineMS(dev, g.pointLayout, g.shader, vertex, fragment, blend == 1, ms)
	}
	return pointPipelineMS(dev, g.layout, g.shader, "vs_drop", "fs_point_alpha_soft", false, ms)
}

// scenePipeline is the pipeline id names at the frame's sample count, made
// now if no view of the device has drawn with it. One that cannot be made is
// nil, which fails the encoder, and the frame's encode returns why.
func (g *gpuRenderer) scenePipeline(id scenePipe) *wgpu.RenderPipeline {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	shared := g.shared.msaaSets[g.sampleIdx].scene(id)
	if *shared == nil {
		p, err := g.createScenePipeline(g.dev, id, g.multisample())
		if err != nil {
			if g.pipelineErr == nil {
				g.pipelineErr = err
			}
			return nil
		}
		*shared = p
	}
	set := g.currentPipelineSet()
	*set.scene(id) = *shared
	g.applyPipelineSet(set)
	g.msaaSets[g.sampleIdx] = set
	return *shared
}

// slotPipeline draws a slot's primitives.
func (g *gpuRenderer) slotPipeline(kind int) *wgpu.RenderPipeline {
	if p := g.pipelines[kind]; p != nil {
		return p
	}
	return g.scenePipeline(pipeSlot + scenePipe(kind))
}

// holdoutScenePipeline draws depth-only occluders.
func (g *gpuRenderer) holdoutScenePipeline() *wgpu.RenderPipeline {
	if p := g.holdoutPipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeHoldout)
}

// blendPipeline draws transparent meshes' back faces (side 0) or front.
func (g *gpuRenderer) blendPipeline(side int) *wgpu.RenderPipeline {
	if p := g.blendPipelines[side]; p != nil {
		return p
	}
	return g.scenePipeline(pipeBlend + scenePipe(side))
}

// pointBlendPipeline draws blended points: alpha (blend 0) or additive, by
// shape, with resolvedSplats the shared slot's resolved splats.
func (g *gpuRenderer) pointBlendPipeline(blend, shape int) *wgpu.RenderPipeline {
	if p := g.pointBlends[blend][shape]; p != nil {
		return p
	}
	return g.scenePipeline(pipePoint + scenePipe(blend*4+shape))
}

// dropScenePipeline draws drop shadows.
func (g *gpuRenderer) dropScenePipeline() *wgpu.RenderPipeline {
	if p := g.dropPipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeDrop)
}

// shadowScenePipeline draws untextured meshes (0) or boxes (1) into a shadow
// map, made when a shadow pass first draws with it.
func (g *gpuRenderer) shadowScenePipeline(i int) *wgpu.RenderPipeline {
	if p := g.shadowPipelines[i]; p != nil {
		return p
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.shadowPipelines[i] == nil {
		p, err := g.shadowPipeline(g.dev, g.layout, [2]string{"vs_shadow_mesh", "vs_shadow_box"}[i], "")
		if err != nil {
			if g.pipelineErr == nil {
				g.pipelineErr = err
			}
			return nil
		}
		g.shared.shadowPipelines[i] = p
	}
	g.shadowPipelines[i] = g.shared.shadowPipelines[i]
	return g.shadowPipelines[i]
}
