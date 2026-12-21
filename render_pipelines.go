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
	pipeSlot               scenePipe = 0                                   // Plus the slot: slotPipelines of them.
	pipeMeshDouble                   = pipeSlot + scenePipe(slotPipelines) // Double-sided untextured meshes.
	pipeHoldout                      = pipeMeshDouble + 1                  // Depth-only occluders.
	pipeHoldoutDouble                = pipeHoldout + 1                     // Double-sided depth-only occluders.
	pipeBlend                        = pipeHoldoutDouble + 1               // Plus the side: transparent meshes' back faces, then front.
	pipePoint                        = pipeBlend + 2                       // Plus blend*4 + shape: blended points.
	pipeDrop                         = pipePoint + 8                       // Drop shadows.
	pipeTexture                      = pipeDrop + 1                        // Opaque textured meshes.
	pipeTextureDouble                = pipeTexture + 1                     // Double-sided opaque textured meshes.
	pipeCutout                       = pipeTextureDouble + 1               // Cutout textured meshes.
	pipeCutoutDouble                 = pipeCutout + 1                      // Double-sided cutout textured meshes.
	pipeTextureBlend                 = pipeCutoutDouble + 1                // Plus the side: transparent textured meshes' back faces, then front.
	pipeSprite                       = pipeTextureBlend + 2                // Plus blend: opaque, alpha, or additive sprites.
	pipeGPUPointIndexed              = pipeSprite + 3                      // Opaque GPU points indexed through Items.
	pipeGPUPointAddIndexed           = pipeGPUPointIndexed + 1             // Plus shape (HardPoint, SoftPoint): additive GPU points indexed through Items.
	pipeArrayTexture                 = pipeGPUPointAddIndexed + 2          // Opaque layered textured meshes.
	pipeArrayTextureDouble           = pipeArrayTexture + 1                // Double-sided opaque layered textured meshes.
	pipeArrayCutout                  = pipeArrayTextureDouble + 1          // Cutout layered textured meshes.
	pipeArrayCutoutDouble            = pipeArrayCutout + 1                 // Double-sided cutout layered textured meshes.
	pipeArrayTextureBlend            = pipeArrayCutoutDouble + 1           // Plus side: transparent layered textured meshes' back faces, then front.
)

func texturedScenePipe(base scenePipe, m *Material) scenePipe {
	if !m.layered() {
		return base
	}
	switch base {
	case pipeTexture:
		return pipeArrayTexture
	case pipeTextureDouble:
		return pipeArrayTextureDouble
	case pipeCutout:
		return pipeArrayCutout
	case pipeCutoutDouble:
		return pipeArrayCutoutDouble
	case pipeTextureBlend, pipeTextureBlend + 1:
		return pipeArrayTextureBlend + (base - pipeTextureBlend)
	default:
		return base
	}
}

func texturedShadowSlot(slot int, m *Material) int {
	if !m.layered() {
		return slot
	}
	switch slot {
	case 2:
		return 12
	case 3:
		return 13
	case 5:
		return 14
	case 6:
		return 15
	case 9:
		return 16
	case 11:
		return 17
	default:
		return slot
	}
}

// scene is where the set keeps the pipeline id names.
func (ps *scenePipelineSet) scene(id scenePipe) **wgpu.RenderPipeline {
	switch {
	case id < pipeMeshDouble:
		return &ps.pipelines[id]
	case id == pipeMeshDouble:
		return &ps.meshDoublePipeline
	case id == pipeHoldout:
		return &ps.holdoutPipeline
	case id == pipeHoldoutDouble:
		return &ps.holdoutDoublePipeline
	case id < pipePoint:
		return &ps.blendPipelines[id-pipeBlend]
	case id < pipeDrop:
		return &ps.pointBlends[(id-pipePoint)/4][(id-pipePoint)%4]
	case id == pipeDrop:
		return &ps.dropPipeline
	case id == pipeTexture:
		return &ps.texturePipeline
	case id == pipeTextureDouble:
		return &ps.textureDoublePipeline
	case id == pipeCutout:
		return &ps.cutoutPipeline
	case id == pipeCutoutDouble:
		return &ps.cutoutDoublePipeline
	case id < pipeSprite:
		return &ps.textureBlends[id-pipeTextureBlend]
	case id < pipeGPUPointIndexed:
		return &ps.spritePipelines[id-pipeSprite]
	case id == pipeGPUPointIndexed:
		return &ps.gpuPointIndexedPipeline
	case id < pipeArrayTexture:
		return &ps.gpuPointAddIndexed[id-pipeGPUPointAddIndexed]
	case id == pipeArrayTexture:
		return &ps.arrayTexturePipeline
	case id == pipeArrayTextureDouble:
		return &ps.arrayTextureDoublePipeline
	case id == pipeArrayCutout:
		return &ps.arrayCutoutPipeline
	case id == pipeArrayCutoutDouble:
		return &ps.arrayCutoutDoublePipeline
	}
	return &ps.arrayTextureBlends[id-pipeArrayTextureBlend]
}

// createScenePipeline makes the pipeline id names, at a sample count.
func (g *gpuRenderer) createScenePipeline(dev *wgpu.Device, id scenePipe, ms gputypes.MultisampleState) (*wgpu.RenderPipeline, error) {
	switch {
	case id < pipeMeshDouble:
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
	case id == pipeMeshDouble:
		return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: "double-sided mesh", Layout: g.layout, Vertex: wgpu.VertexState{Module: g.shader, EntryPoint: "vs_mesh"}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.shader, EntryPoint: "fs_mesh_double", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
	case id == pipeHoldout:
		return holdoutPipelineMS(dev, g.layout, g.shader, gputypes.CullModeBack, ms)
	case id == pipeHoldoutDouble:
		return holdoutPipelineMS(dev, g.layout, g.shader, gputypes.CullModeNone, ms)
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
	case id == pipeDrop:
		return pointPipelineMS(dev, g.layout, g.shader, "vs_drop", "fs_point_alpha_soft", false, ms)
	case id == pipeTexture, id == pipeTextureDouble, id == pipeCutout, id == pipeCutoutDouble:
		label, fragment := "textured mesh", "fs_texture"
		if id == pipeCutout || id == pipeCutoutDouble {
			label, fragment = "cutout mesh", "fs_cutout"
		}
		cull := gputypes.CullModeBack
		if id == pipeTextureDouble || id == pipeCutoutDouble {
			label = "double-sided " + label
			cull = gputypes.CullModeNone
		}
		return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: label, Layout: g.textureLayout, Vertex: wgpu.VertexState{Module: g.shader, EntryPoint: "vs_texture"}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
	case id < pipeSprite:
		side := int(id - pipeTextureBlend)
		return blendPipelineMS(dev, g.textureLayout, g.shader, [2]string{"vs_texture_back", "vs_texture"}[side], "fs_blend_texture", side, ms)
	case id < pipeGPUPointIndexed:
		switch id - pipeSprite {
		case 0:
			return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: "opaque sprites", Layout: g.spriteLayout, Vertex: wgpu.VertexState{Module: g.shader, EntryPoint: "vs_sprite"}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.shader, EntryPoint: "fs_sprite", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
		case 1:
			return pointPipelineMS(dev, g.spriteLayout, g.shader, "vs_sprite_sorted", "fs_sprite_alpha", false, ms)
		default:
			return pointPipelineMS(dev, g.spriteLayout, g.shader, "vs_sprite", "fs_sprite_add", true, ms)
		}
	case id == pipeGPUPointIndexed:
		return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: "indexed GPU points", Layout: g.pointLayout, Vertex: wgpu.VertexState{Module: g.shader, EntryPoint: "vs_gpu_point_indexed"}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.shader, EntryPoint: "fs_main", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
	case id < pipeArrayTexture:
		shape := int(id - pipeGPUPointAddIndexed)
		fragment := [2]string{"fs_point_add", "fs_point_add_soft"}[shape]
		return pointPipelineMS(dev, g.pointLayout, g.shader, "vs_gpu_point_indexed", fragment, true, ms)
	case id == pipeArrayTexture, id == pipeArrayTextureDouble, id == pipeArrayCutout, id == pipeArrayCutoutDouble:
		label, fragment := "layered textured mesh", "fs_texture"
		if id == pipeArrayCutout || id == pipeArrayCutoutDouble {
			label, fragment = "layered cutout mesh", "fs_cutout"
		}
		cull := gputypes.CullModeBack
		if id == pipeArrayTextureDouble || id == pipeArrayCutoutDouble {
			label = "double-sided " + label
			cull = gputypes.CullModeNone
		}
		return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: label, Layout: g.arrayTextureLayout, Vertex: wgpu.VertexState{Module: g.arrayShader, EntryPoint: "vs_texture"}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: g.arrayShader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}}})
	}
	side := int(id - pipeArrayTextureBlend)
	return blendPipelineMS(dev, g.arrayTextureLayout, g.arrayShader, [2]string{"vs_texture_back", "vs_texture"}[side], "fs_blend_texture", side, ms)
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

// meshScenePipeline draws untextured opaque or transmissive meshes.
func (g *gpuRenderer) meshScenePipeline(doubleSided bool) *wgpu.RenderPipeline {
	if !doubleSided {
		return g.slotPipeline(slotMesh)
	}
	if p := g.meshDoublePipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeMeshDouble)
}

// holdoutScenePipeline draws depth-only occluders.
func (g *gpuRenderer) holdoutScenePipeline(doubleSided bool) *wgpu.RenderPipeline {
	if doubleSided {
		if p := g.holdoutDoublePipeline; p != nil {
			return p
		}
		return g.scenePipeline(pipeHoldoutDouble)
	}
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

// spriteScenePipeline draws sprites (0 opaque, 1 alpha, 2 additive).
func (g *gpuRenderer) spriteScenePipeline(blend int) *wgpu.RenderPipeline {
	if p := g.spritePipelines[blend]; p != nil {
		return p
	}
	return g.scenePipeline(pipeSprite + scenePipe(blend))
}

func (g *gpuRenderer) gpuPointIndexedPipeline() *wgpu.RenderPipeline {
	if p := g.gpuPointIndexedPipe; p != nil {
		return p
	}
	return g.scenePipeline(pipeGPUPointIndexed)
}

func (g *gpuRenderer) gpuPointAddIndexedPipeline(shape int) *wgpu.RenderPipeline {
	if p := g.gpuPointAddIndexed[shape]; p != nil {
		return p
	}
	return g.scenePipeline(pipeGPUPointAddIndexed + scenePipe(shape))
}

// shadowScenePipeline draws untextured meshes (0, or 4 double-sided), boxes
// (1), opaque textured meshes (2, or 5 double-sided), or cutout textured
// meshes (3, or 6 double-sided) into a shadow map, made when a shadow pass
// first draws with it.
func (g *gpuRenderer) shadowScenePipeline(i int) *wgpu.RenderPipeline {
	if p := g.shadowPipelines[i]; p != nil {
		return p
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.shadowPipelines[i] == nil {
		layout, shader, vertex, fragment := g.layout, g.shader, "vs_shadow_mesh", ""
		cull := gputypes.CullModeBack
		switch i {
		case 1:
			vertex = "vs_shadow_box"
		case 2:
			layout, vertex = g.textureLayout, "vs_shadow_texture"
		case 3:
			layout, vertex, fragment = g.textureLayout, "vs_shadow_texture", "fs_shadow_cutout"
		case 4:
			cull = gputypes.CullModeNone
		case 5:
			layout, vertex, cull = g.textureLayout, "vs_shadow_texture", gputypes.CullModeNone
		case 6:
			layout, vertex, fragment, cull = g.textureLayout, "vs_shadow_texture", "fs_shadow_cutout", gputypes.CullModeNone
		// The same for casters a node's clip planes cut, which need a
		// fragment stage to be cut in: see shadowClipSlot.
		case 7:
			fragment = "fs_shadow_clip"
		case 8:
			vertex, fragment = "vs_shadow_box", "fs_shadow_clip"
		case 9:
			layout, vertex, fragment = g.textureLayout, "vs_shadow_texture", "fs_shadow_clip"
		case 10:
			fragment, cull = "fs_shadow_clip", gputypes.CullModeNone
		case 11:
			layout, vertex, fragment, cull = g.textureLayout, "vs_shadow_texture", "fs_shadow_clip", gputypes.CullModeNone
		case 12:
			layout, shader, vertex = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture"
		case 13:
			layout, shader, vertex, fragment = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture", "fs_shadow_cutout"
		case 14:
			layout, shader, vertex, cull = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture", gputypes.CullModeNone
		case 15:
			layout, shader, vertex, fragment, cull = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture", "fs_shadow_cutout", gputypes.CullModeNone
		case 16:
			layout, shader, vertex, fragment = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture", "fs_shadow_clip"
		case 17:
			layout, shader, vertex, fragment, cull = g.arrayTextureLayout, g.arrayShader, "vs_shadow_texture", "fs_shadow_clip", gputypes.CullModeNone
		}
		p, err := g.shadowPipelineWithShader(g.dev, layout, shader, vertex, fragment, cull)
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
