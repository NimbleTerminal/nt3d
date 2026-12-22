// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// A pipelineSpec is a render pipeline by what sets it apart. What it leaves
// out is as most of the scene's pipelines have it: triangles drawn from both
// sides, the nearest winning, at one sample, over all the channels of a
// target of sceneFormat.
type pipelineSpec struct {
	label            string
	layout           *wgpu.PipelineLayout
	shader           *wgpu.ShaderModule
	vertex, fragment string // Entry points. With no fragment, only depth is drawn.
	cull             gputypes.CullMode
	depth            depthUse
	ms               gputypes.MultisampleState
	format           gputypes.TextureFormat
	blend            *gputypes.BlendState        // Over what is there; nil replaces it.
	targets          []gputypes.ColorTargetState // In place of the one that format and blend describe.
}

// depthUse is how a pipeline uses its pass's depth.
type depthUse int

const (
	depthNearest  depthUse = iota // Tested, and written.
	depthTested                   // Tested, and left as it is: blended work.
	depthIgnored                  // Left as it is, untested: what covers the target.
	depthReplaced                 // Written, untested.
	depthAbsent                   // The pass has none.
)

// noColor is the targets of a pipeline whose pass has none: what its
// fragment stage does is discard.
var noColor = []gputypes.ColorTargetState{}

func (p pipelineSpec) descriptor() *wgpu.RenderPipelineDescriptor {
	d := &wgpu.RenderPipelineDescriptor{
		Label: p.label, Layout: p.layout,
		Vertex:      wgpu.VertexState{Module: p.shader, EntryPoint: p.vertex},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: p.cull},
		Multisample: p.ms,
	}
	if p.ms.Count == 0 {
		d.Multisample = gputypes.DefaultMultisampleState()
	}
	if p.depth != depthAbsent {
		d.DepthStencil = &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: p.depth == depthNearest || p.depth == depthReplaced,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		}
		if p.depth == depthIgnored || p.depth == depthReplaced {
			d.DepthStencil.DepthCompare = gputypes.CompareFunctionAlways
		}
	}
	if p.fragment == "" {
		return d
	}
	d.Fragment = &wgpu.FragmentState{Module: p.shader, EntryPoint: p.fragment, Targets: p.targets}
	if p.targets == nil {
		format := p.format
		if format == gputypes.TextureFormatUndefined {
			format = sceneFormat
		}
		d.Fragment.Targets = []gputypes.ColorTargetState{{Format: format, Blend: p.blend, WriteMask: gputypes.ColorWriteMaskAll}}
	}
	return d
}

func (p pipelineSpec) create(dev *wgpu.Device) (*wgpu.RenderPipeline, error) {
	return dev.CreateRenderPipeline(p.descriptor())
}

// ensure makes the pipeline that to holds, unless it is made.
func (p pipelineSpec) ensure(dev *wgpu.Device, to **wgpu.RenderPipeline) error {
	if *to != nil {
		return nil
	}
	made, err := p.create(dev)
	if err == nil {
		*to = made
	}
	return err
}

// blended draws a transparent mesh's back faces (side 0), front faces (1) or
// both (2), over what is there by alpha.
func (p pipelineSpec) blended(side int) pipelineSpec {
	p.label = "transparent " + p.vertex
	p.cull = [3]gputypes.CullMode{gputypes.CullModeFront, gputypes.CullModeBack, gputypes.CullModeNone}[side]
	p.depth, p.blend = depthTested, blendOver()
	return p
}

// blendedPoints draws points over what is there by alpha, or adds them to
// it.
func (p pipelineSpec) blendedPoints(additive bool) pipelineSpec {
	p.label, p.depth, p.blend = p.fragment, depthTested, blendOver()
	if additive {
		p.blend.Color = gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorSrcAlpha, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd}
		p.blend.Alpha = gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorZero, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd}
	}
	return p
}

// shadow draws a caster into a shadow map. A fragment stage is there to cut
// by: the pass has no color target.
func (p pipelineSpec) shadow() pipelineSpec {
	p.label = p.vertex + p.fragment
	if p.cull == gputypes.CullModeNone {
		p.label += " double"
	}
	p.targets = noColor
	return p
}

func blendOver() *gputypes.BlendState {
	b := gputypes.BlendStateAlpha()
	return &b
}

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
	p := pipelineSpec{layout: g.layout, shader: g.shader, ms: ms}
	switch {
	case id < pipeMeshDouble:
		i := int(id)
		p.vertex, p.fragment = slotEntryPoints[i], "fs_main"
		p.label = p.vertex
		if i != slotPoint && i != slotLine && i < slotUI {
			p.cull = gputypes.CullModeBack
		}
		if i == slotUI {
			p.fragment = "fs_overlay" // Overlays: no highlight or fog.
		}
		if i == slotPoint {
			p.layout = g.pointLayout
		}
	case id == pipeMeshDouble:
		p.label, p.vertex, p.fragment = "double-sided mesh", "vs_mesh", "fs_mesh_double"
	case id == pipeHoldout, id == pipeHoldoutDouble:
		p.label, p.vertex, p.fragment = "double-sided holdout mesh", "vs_holdout", "fs_holdout"
		if id == pipeHoldout {
			p.label, p.cull = "holdout mesh", gputypes.CullModeBack
		}
		// Only depth is drawn: the scene pass has a color target, which the
		// write mask leaves untouched.
		p.targets = []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskNone}}
	case id < pipePoint:
		side := int(id - pipeBlend)
		p.vertex, p.fragment = [2]string{"vs_mesh_back", "vs_mesh"}[side], "fs_main"
		p = p.blended(side)
	case id < pipeDrop:
		blend, shape := int(id-pipePoint)/4, int(id-pipePoint)%4
		p.layout = g.pointLayout
		if blend == 0 && shape == resolvedSplats {
			// The shared slot's resolved splats.
			p.vertex, p.fragment = "vs_gaussian_resolved", "fs_gaussian"
			p = p.blendedPoints(false)
			break
		}
		if blend == 1 && shape >= int(GaussianPoint) {
			return nil, fmt.Errorf("nt3d: no additive pipeline for point shape %d", shape) // Gaussians require alpha blending.
		}
		p.vertex = [2]string{"vs_point_sorted", "vs_point"}[blend]
		if shape == int(GaussianPoint) {
			p.vertex = "vs_gaussian"
		}
		p.fragment = [2][3]string{{"fs_point_alpha", "fs_point_alpha_soft", "fs_gaussian"}, {"fs_point_add", "fs_point_add_soft", "fs_gaussian"}}[blend][shape]
		p = p.blendedPoints(blend == 1)
	case id == pipeDrop:
		p.vertex, p.fragment = "vs_drop", "fs_point_alpha_soft"
		p = p.blendedPoints(false)
	case id < pipeSprite, id >= pipeArrayTexture:
		kind, layered := id-pipeTexture, ""
		p.layout = g.textureLayout
		if id >= pipeArrayTexture {
			kind, layered = id-pipeArrayTexture, "layered "
			p.layout, p.shader = g.arrayTextureLayout, g.arrayShader
		}
		if side := int(kind - (pipeTextureBlend - pipeTexture)); side >= 0 {
			p.vertex, p.fragment = [2]string{"vs_texture_back", "vs_texture"}[side], "fs_blend_texture"
			p = p.blended(side)
			break
		}
		p.label, p.vertex, p.fragment = layered+"textured mesh", "vs_texture", "fs_texture"
		if kind >= pipeCutout-pipeTexture {
			p.label, p.fragment = layered+"cutout mesh", "fs_cutout"
		}
		if kind%2 == 0 {
			p.cull = gputypes.CullModeBack
		} else {
			p.label = "double-sided " + p.label
		}
	case id == pipeSprite:
		p.label, p.layout, p.vertex, p.fragment = "opaque sprites", g.spriteLayout, "vs_sprite", "fs_sprite"
	case id == pipeSprite+1:
		p.layout, p.vertex, p.fragment = g.spriteLayout, "vs_sprite_sorted", "fs_sprite_alpha"
		p = p.blendedPoints(false)
	case id == pipeSprite+2:
		p.layout, p.vertex, p.fragment = g.spriteLayout, "vs_sprite", "fs_sprite_add"
		p = p.blendedPoints(true)
	case id == pipeGPUPointIndexed:
		p.label, p.layout, p.vertex, p.fragment = "indexed GPU points", g.pointLayout, "vs_gpu_point_indexed", "fs_main"
	default:
		p.layout, p.vertex = g.pointLayout, "vs_gpu_point_indexed"
		p.fragment = [2]string{"fs_point_add", "fs_point_add_soft"}[id-pipeGPUPointAddIndexed]
		p = p.blendedPoints(true)
	}
	return p.create(dev)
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
	*g.set().scene(id) = *shared
	return *shared
}

// slotPipeline draws a slot's primitives.
func (g *gpuRenderer) slotPipeline(kind int) *wgpu.RenderPipeline {
	if p := g.set().pipelines[kind]; p != nil {
		return p
	}
	return g.scenePipeline(pipeSlot + scenePipe(kind))
}

// meshScenePipeline draws untextured opaque or transmissive meshes.
func (g *gpuRenderer) meshScenePipeline(doubleSided bool) *wgpu.RenderPipeline {
	if !doubleSided {
		return g.slotPipeline(slotMesh)
	}
	if p := g.set().meshDoublePipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeMeshDouble)
}

// holdoutScenePipeline draws depth-only occluders.
func (g *gpuRenderer) holdoutScenePipeline(doubleSided bool) *wgpu.RenderPipeline {
	if doubleSided {
		if p := g.set().holdoutDoublePipeline; p != nil {
			return p
		}
		return g.scenePipeline(pipeHoldoutDouble)
	}
	if p := g.set().holdoutPipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeHoldout)
}

// blendPipeline draws transparent meshes' back faces (side 0) or front.
func (g *gpuRenderer) blendPipeline(side int) *wgpu.RenderPipeline {
	if p := g.set().blendPipelines[side]; p != nil {
		return p
	}
	return g.scenePipeline(pipeBlend + scenePipe(side))
}

// pointBlendPipeline draws blended points: alpha (blend 0) or additive, by
// shape, with resolvedSplats the shared slot's resolved splats.
func (g *gpuRenderer) pointBlendPipeline(blend, shape int) *wgpu.RenderPipeline {
	if p := g.set().pointBlends[blend][shape]; p != nil {
		return p
	}
	return g.scenePipeline(pipePoint + scenePipe(blend*4+shape))
}

// dropScenePipeline draws drop shadows.
func (g *gpuRenderer) dropScenePipeline() *wgpu.RenderPipeline {
	if p := g.set().dropPipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeDrop)
}

// spriteScenePipeline draws sprites (0 opaque, 1 alpha, 2 additive).
func (g *gpuRenderer) spriteScenePipeline(blend int) *wgpu.RenderPipeline {
	if p := g.set().spritePipelines[blend]; p != nil {
		return p
	}
	return g.scenePipeline(pipeSprite + scenePipe(blend))
}

func (g *gpuRenderer) gpuPointIndexedPipeline() *wgpu.RenderPipeline {
	if p := g.set().gpuPointIndexedPipeline; p != nil {
		return p
	}
	return g.scenePipeline(pipeGPUPointIndexed)
}

func (g *gpuRenderer) gpuPointAddIndexedPipeline(shape int) *wgpu.RenderPipeline {
	if p := g.set().gpuPointAddIndexed[shape]; p != nil {
		return p
	}
	return g.scenePipeline(pipeGPUPointAddIndexed + scenePipe(shape))
}

// shadowSlots is what draws each kind of caster into a shadow map. The
// clipped ones are for casters a node's clip planes cut, which need a
// fragment stage to be cut in: see shadowClipped.
var shadowSlots = [18]struct {
	vertex, fragment string
	double, layered  bool
}{
	0:  {vertex: "vs_shadow_mesh"},
	1:  {vertex: "vs_shadow_box"},
	2:  {vertex: "vs_shadow_texture"},
	3:  {vertex: "vs_shadow_texture", fragment: "fs_shadow_cutout"},
	4:  {vertex: "vs_shadow_mesh", double: true},
	5:  {vertex: "vs_shadow_texture", double: true},
	6:  {vertex: "vs_shadow_texture", fragment: "fs_shadow_cutout", double: true},
	7:  {vertex: "vs_shadow_mesh", fragment: "fs_shadow_clip"},
	8:  {vertex: "vs_shadow_box", fragment: "fs_shadow_clip"},
	9:  {vertex: "vs_shadow_texture", fragment: "fs_shadow_clip"},
	10: {vertex: "vs_shadow_mesh", fragment: "fs_shadow_clip", double: true},
	11: {vertex: "vs_shadow_texture", fragment: "fs_shadow_clip", double: true},
	12: {vertex: "vs_shadow_texture", layered: true},
	13: {vertex: "vs_shadow_texture", fragment: "fs_shadow_cutout", layered: true},
	14: {vertex: "vs_shadow_texture", double: true, layered: true},
	15: {vertex: "vs_shadow_texture", fragment: "fs_shadow_cutout", double: true, layered: true},
	16: {vertex: "vs_shadow_texture", fragment: "fs_shadow_clip", layered: true},
	17: {vertex: "vs_shadow_texture", fragment: "fs_shadow_clip", double: true, layered: true},
}

// shadowScenePipeline draws a slot of shadowSlots, made when a shadow pass
// first draws with it.
func (g *gpuRenderer) shadowScenePipeline(i int) *wgpu.RenderPipeline {
	if p := g.shadowPipelines[i]; p != nil {
		return p
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	slot := shadowSlots[i]
	p := pipelineSpec{layout: g.layout, shader: g.shader, vertex: slot.vertex, fragment: slot.fragment, cull: gputypes.CullModeBack}
	if slot.double {
		p.cull = gputypes.CullModeNone
	}
	if slot.layered {
		p.layout, p.shader = g.arrayTextureLayout, g.arrayShader
	} else if slot.vertex == "vs_shadow_texture" {
		p.layout = g.textureLayout
	}
	if err := p.shadow().ensure(g.dev, &g.shared.shadowPipelines[i]); err != nil {
		if g.pipelineErr == nil {
			g.pipelineErr = err
		}
		return nil
	}
	g.shadowPipelines[i] = g.shared.shadowPipelines[i]
	return g.shadowPipelines[i]
}
