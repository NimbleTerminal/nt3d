// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"strings"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	nt3dsh "nimbleterminal.dev/nt3d/sh"
)

const defaultHookPreamble = `
struct NT3DVertexOutput {
 position: vec3<f32>,
 normal: vec3<f32>,
};
const nt3dHasDisplace: bool = false;
const nt3dHasMaterial: bool = false;
fn nt3d_displace(pos: vec3<f32>, norm: vec3<f32>, world: vec3<f32>, uv: vec2<f32>) -> NT3DVertexOutput {
 return NT3DVertexOutput(pos, norm);
}
fn nt3d_material(world: vec3<f32>, normal: vec3<f32>, view: vec3<f32>, uv: vec2<f32>, gx: vec2<f32>, gy: vec2<f32>, color: vec4<f32>) -> vec4<f32> {
 return color;
}
`

const hookCommonHeader = `
struct NT3DHookBlock {
 time: vec4<f32>,
 params: array<vec4<f32>, 16>,
};
struct NT3DHookUniforms {
 displace: NT3DHookBlock,
 material: NT3DHookBlock,
};
@group(3) @binding(0) var<uniform> nt3dHooks: NT3DHookUniforms;
@group(3) @binding(1) var nt3dHookTexture: texture_2d<f32>;
@group(3) @binding(2) var nt3dHookSampler: sampler;
struct NT3DVertexInput {
 position: vec3<f32>,
 normal: vec3<f32>,
 world: vec3<f32>,
 uv: vec2<f32>,
 time: f32,
};
struct NT3DVertexOutput {
 position: vec3<f32>,
 normal: vec3<f32>,
};
struct NT3DMaterialInput {
 world: vec3<f32>,
 normal: vec3<f32>,
 view: vec3<f32>,
 uv: vec2<f32>,
 uvDX: vec2<f32>,
 uvDY: vec2<f32>,
 color: vec4<f32>,
 time: f32,
};
fn nt3dSampleTexture(uv: vec2<f32>, gx: vec2<f32>, gy: vec2<f32>) -> vec4<f32> {
 if nt3dHooks.material.time.y < 0.5 {
  return textureSampleGrad(nt3dHookTexture, nt3dHookSampler, uv, gx, gy);
 }
 let size = vec2<i32>(textureDimensions(nt3dHookTexture, 0));
 let p = uv * vec2<f32>(size) - 0.5;
 let f = floor(p);
 let t = p - f;
 let i = vec2<i32>(f);
 let i0 = ((i % size) + size) % size;
 let i1 = (((i + 1) % size) + size) % size;
 let a = textureLoad(nt3dHookTexture, i0, 0);
 let b = textureLoad(nt3dHookTexture, vec2<i32>(i1.x, i0.y), 0);
 let c = textureLoad(nt3dHookTexture, vec2<i32>(i0.x, i1.y), 0);
 let d = textureLoad(nt3dHookTexture, i1, 0);
 return mix(mix(a, b, t.x), mix(c, d, t.x), t.y);
}
fn nt3dDisplaceParam(i: u32) -> vec4<f32> {
 switch i {
  case 0u: { return nt3dHooks.displace.params[0]; }
  case 1u: { return nt3dHooks.displace.params[1]; }
  case 2u: { return nt3dHooks.displace.params[2]; }
  case 3u: { return nt3dHooks.displace.params[3]; }
  case 4u: { return nt3dHooks.displace.params[4]; }
  case 5u: { return nt3dHooks.displace.params[5]; }
  case 6u: { return nt3dHooks.displace.params[6]; }
  case 7u: { return nt3dHooks.displace.params[7]; }
  case 8u: { return nt3dHooks.displace.params[8]; }
  case 9u: { return nt3dHooks.displace.params[9]; }
  case 10u: { return nt3dHooks.displace.params[10]; }
  case 11u: { return nt3dHooks.displace.params[11]; }
  case 12u: { return nt3dHooks.displace.params[12]; }
  case 13u: { return nt3dHooks.displace.params[13]; }
  case 14u: { return nt3dHooks.displace.params[14]; }
  default: { return nt3dHooks.displace.params[15]; }
 }
}
fn nt3dMaterialParam(i: u32) -> vec4<f32> {
 switch i {
  case 0u: { return nt3dHooks.material.params[0]; }
  case 1u: { return nt3dHooks.material.params[1]; }
  case 2u: { return nt3dHooks.material.params[2]; }
  case 3u: { return nt3dHooks.material.params[3]; }
  case 4u: { return nt3dHooks.material.params[4]; }
  case 5u: { return nt3dHooks.material.params[5]; }
  case 6u: { return nt3dHooks.material.params[6]; }
  case 7u: { return nt3dHooks.material.params[7]; }
  case 8u: { return nt3dHooks.material.params[8]; }
  case 9u: { return nt3dHooks.material.params[9]; }
  case 10u: { return nt3dHooks.material.params[10]; }
  case 11u: { return nt3dHooks.material.params[11]; }
  case 12u: { return nt3dHooks.material.params[12]; }
  case 13u: { return nt3dHooks.material.params[13]; }
  case 14u: { return nt3dHooks.material.params[14]; }
  default: { return nt3dHooks.material.params[15]; }
 }
}
`

// hookUniformSize is two NT3DHookBlocks (time vec4 + 16 param vec4s each).
const hookUniformSize = 2 * (1 + MaxShaderParameters) * 16

type hookProgramKey struct {
	displace string
	material string
	layered  bool
}

type hookPipelineKind int

const (
	hookPipeOpaque hookPipelineKind = iota
	hookPipeOpaqueDouble
	hookPipeCutout
	hookPipeCutoutDouble
	hookPipeBlendBack
	hookPipeBlendFront
	hookPipeOutlineOpaque
	hookPipeOutlineCutout
	hookPipeOutlineBlend
	hookPipeCreaseOpaque
	hookPipeCreaseCutout
	hookPipeCreaseBlend
	hookPipeOIT
	hookPipeOITOutline
	hookPipeOITCrease
)

func hookOutlinePipeKind(outlineKind int) hookPipelineKind {
	switch outlineKind {
	case 3:
		return hookPipeOutlineCutout
	case 4:
		return hookPipeOutlineBlend
	default:
		return hookPipeOutlineOpaque
	}
}

func hookCreasePipeKind(creaseKind int) hookPipelineKind {
	switch creaseKind {
	case creaseCutoutPipeline:
		return hookPipeCreaseCutout
	case creaseBlendPipeline, creaseBlendMapPipeline:
		return hookPipeCreaseBlend
	default:
		return hookPipeCreaseOpaque
	}
}

type gpuHookSampleSet struct {
	opaque       *wgpu.RenderPipeline
	opaqueDouble *wgpu.RenderPipeline
	cutout       *wgpu.RenderPipeline
	cutoutDouble *wgpu.RenderPipeline
	blends       [2]*wgpu.RenderPipeline
	outlines     [3]*wgpu.RenderPipeline
	creases      [3]*wgpu.RenderPipeline
	oit          *wgpu.RenderPipeline
	oitOutline   *wgpu.RenderPipeline
	oitCrease    *wgpu.RenderPipeline
}

func (s *gpuHookSampleSet) release() {
	for _, p := range []*wgpu.RenderPipeline{
		s.opaque, s.opaqueDouble, s.cutout, s.cutoutDouble, s.blends[0], s.blends[1],
		s.outlines[0], s.outlines[1], s.outlines[2],
		s.creases[0], s.creases[1], s.creases[2],
		s.oit, s.oitOutline, s.oitCrease,
	} {
		if p != nil {
			p.Release()
		}
	}
	*s = gpuHookSampleSet{}
}

// hookProgramIdleFrames is how many frames, counted across every view of a
// device, a hook program may go undrawn before it is released. Programs are
// keyed by shader source, so an application that generates sources would
// otherwise fill the cache for as long as the device is in use; a released
// program is compiled again when a frame next draws its source.
var hookProgramIdleFrames uint64 = 600

type gpuHookProgram struct {
	used    uint64 // gpuShared.hookClock when a frame last asked for it.
	pinned  bool   // Explicit GPUSession.Warm keeps the program compiled across idle stretches.
	shader  *wgpu.ShaderModule
	layered bool
	samples [2]gpuHookSampleSet
	shadows [4]*wgpu.RenderPipeline
}

func (p *gpuHookProgram) release() {
	if p == nil {
		return
	}
	for i := range p.samples {
		p.samples[i].release()
	}
	for i, sp := range p.shadows {
		if sp != nil {
			sp.Release()
			p.shadows[i] = nil
		}
	}
	if p.shader != nil {
		p.shader.Release()
		p.shader = nil
	}
}

type hookUniformKey struct {
	displaceTime   float32
	displaceParams [MaxShaderParameters][4]float32
	materialTime   float32
	manualRepeat   float32
	materialParams [MaxShaderParameters][4]float32
}

type hookBindKey struct {
	uniform hookUniformKey
	view    *wgpu.TextureView
	sampler *wgpu.Sampler
}

func hookProgramKeyFor(geom *Geometry) (hookProgramKey, bool) {
	if geom == nil || !hasShaderHook(*geom) {
		return hookProgramKey{}, false
	}
	var key hookProgramKey
	if geom.Displacement != nil {
		key.displace = geom.Displacement.shader
	}
	if geom.Material != nil && geom.Material.Shader != nil {
		key.material = geom.Material.Shader.shader
	}
	key.layered = geom.Material.layered()
	return key, true
}

func hookUniformKeyFor(geom *Geometry) (hookUniformKey, bool) {
	if geom == nil || !hasShaderHook(*geom) {
		return hookUniformKey{}, false
	}
	var key hookUniformKey
	if geom.Displacement != nil {
		key.displaceTime = geom.Displacement.time
		key.displaceParams = geom.Displacement.params
	}
	if geom.Material != nil && geom.Material.Shader != nil {
		key.materialTime = geom.Material.Shader.time
		key.materialParams = geom.Material.Shader.params
		if geom.Material.Shader.texture != nil && geom.Material.Shader.texture.shader != "" && geom.Material.Shader.repeat {
			key.manualRepeat = 1
		}
	}
	return key, true
}

func encodeHookUniforms(dst []byte, k hookUniformKey) []byte {
	dst = appendFloats(dst[:0], k.displaceTime, 0, 0, 0)
	for _, p := range k.displaceParams {
		dst = appendFloats(dst, p[0], p[1], p[2], p[3])
	}
	dst = appendFloats(dst, k.materialTime, k.manualRepeat, 0, 0)
	for _, p := range k.materialParams {
		dst = appendFloats(dst, p[0], p[1], p[2], p[3])
	}
	return dst
}

func stripPointOnlyWGSL(s string) string {
	const beginMarker = "// BEGIN_POINT_ONLY"
	const endMarker = "// END_POINT_ONLY"
	var b strings.Builder
	b.Grow(len(s))
	for {
		i := strings.Index(s, beginMarker)
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		rest := s[i+len(beginMarker):]
		j := strings.Index(rest, endMarker)
		if j < 0 {
			break
		}
		s = rest[j+len(endMarker):]
	}
	return b.String()
}

func meshOnlySceneShader() string {
	return stripPointOnlyWGSL(sceneShader)
}

func hookShaderSource(displaceSrc, materialSrc string) string {
	return hookShaderSourceLayered(displaceSrc, materialSrc, false)
}

func hookShaderSourceLayered(displaceSrc, materialSrc string, layered bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "const maxLights: u32 = %du;\nconst maxPointPixels: f32 = %d.0;\nconst maxReflectionProbes: u32 = %du;\nconst clipPlanes: u32 = %du;\nconst clipSlots: u32 = %du;\nconst clipSetCount: u32 = %du;\n", MaxLights, MaxPointPixels, MaxReflectionProbes, MaxClipPlanes, MaxClipSets*MaxClipPlanes, MaxClipSets)
	b.WriteString(nt3dsh.WGSL())
	b.WriteString(hookCommonHeader)
	if displaceSrc != "" {
		b.WriteString("const nt3dHasDisplace: bool = true;\n")
		b.WriteString(displaceSrc)
		b.WriteString(`
fn nt3d_displace(pos: vec3<f32>, norm: vec3<f32>, world: vec3<f32>, uv: vec2<f32>) -> NT3DVertexOutput {
 return nt3dDisplace(NT3DVertexInput(pos, norm, world, uv, nt3dHooks.displace.time.x));
}
`)
	} else {
		b.WriteString(`
const nt3dHasDisplace: bool = false;
fn nt3d_displace(pos: vec3<f32>, norm: vec3<f32>, world: vec3<f32>, uv: vec2<f32>) -> NT3DVertexOutput {
 let _unused = nt3dHooks.displace.time.x;
 return NT3DVertexOutput(pos, norm);
}
`)
	}
	if materialSrc != "" {
		b.WriteString("const nt3dHasMaterial: bool = true;\n")
		b.WriteString(materialSrc)
		b.WriteString(`
fn nt3d_material(world: vec3<f32>, normal: vec3<f32>, view: vec3<f32>, uv: vec2<f32>, gx: vec2<f32>, gy: vec2<f32>, color: vec4<f32>) -> vec4<f32> {
 let out = nt3dMaterial(NT3DMaterialInput(world, normal, view, uv, gx, gy, color, nt3dHooks.material.time.x));
 return vec4<f32>(max(out.rgb, vec3<f32>(0.0)), clamp(out.a, 0.0, 1.0));
}
`)
	} else {
		b.WriteString(`
const nt3dHasMaterial: bool = false;
fn nt3d_material(world: vec3<f32>, normal: vec3<f32>, view: vec3<f32>, uv: vec2<f32>, gx: vec2<f32>, gy: vec2<f32>, color: vec4<f32>) -> vec4<f32> {
 let _unused = nt3dHooks.material.time.x;
 return color;
}
`)
	}
	body := meshOnlySceneShader()
	if layered {
		body = toLayeredWGSL(body)
	}
	b.WriteString(body)
	return b.String()
}

func (g *gpuRenderer) ensureHookLayouts(dev *wgpu.Device) error {
	if g.hookLayout != nil && g.hookBindLayout != nil {
		return nil
	}
	if err := g.ensureTexturePipelines(dev); err != nil {
		return err
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.hookBindLayout == nil {
		bl, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
			Label: "nt3d shader hooks",
			Entries: []gputypes.BindGroupLayoutEntry{
				{
					Binding:    0,
					Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment,
					Buffer: &gputypes.BufferBindingLayout{
						Type:           gputypes.BufferBindingTypeUniform,
						MinBindingSize: hookUniformSize,
					},
				},
				{
					Binding:    1,
					Visibility: wgpu.ShaderStageFragment,
					Texture:    &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D},
				},
				{
					Binding:    2,
					Visibility: wgpu.ShaderStageFragment,
					Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
				},
			},
		})
		if err != nil {
			return err
		}
		g.shared.hookBindLayout = bl
	}
	if g.shared.hookLayout == nil {
		pl, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
			Label:            "nt3d hook pipeline",
			BindGroupLayouts: []*wgpu.BindGroupLayout{g.bindLayout, g.shadowLayout, g.materialBindLayout, g.shared.hookBindLayout},
		})
		if err != nil {
			return err
		}
		g.shared.hookLayout = pl
	}
	if g.arrayMaterialBindLayout != nil && g.shared.arrayHookLayout == nil {
		pl, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
			Label:            "nt3d layered hook pipeline",
			BindGroupLayouts: []*wgpu.BindGroupLayout{g.bindLayout, g.shadowLayout, g.arrayMaterialBindLayout, g.shared.hookBindLayout},
		})
		if err != nil {
			return err
		}
		g.shared.arrayHookLayout = pl
	}
	g.hookBindLayout = g.shared.hookBindLayout
	g.hookLayout = g.shared.hookLayout
	g.arrayHookLayout = g.shared.arrayHookLayout
	return nil
}

func (g *gpuRenderer) ensureHookProgram(dev *wgpu.Device, key hookProgramKey) (*gpuHookProgram, error) {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.hookPrograms == nil {
		g.shared.hookPrograms = make(map[hookProgramKey]*gpuHookProgram)
	}
	if prog := g.shared.hookPrograms[key]; prog != nil {
		prog.used = g.shared.hookClock
		if g.warming {
			prog.pinned = true
		}
		return prog, nil
	}
	if err := checkHookPair(key.displace, key.material); err != nil {
		return nil, err
	}
	mod, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{
		Label: "nt3d shader hook",
		WGSL:  hookShaderSourceLayered(key.displace, key.material, key.layered),
	})
	if err != nil {
		return nil, err
	}
	prog := &gpuHookProgram{shader: mod, layered: key.layered, used: g.shared.hookClock, pinned: g.warming}
	g.shared.hookPrograms[key] = prog
	return prog, nil
}

func (g *gpuRenderer) ensureHookPipeline(dev *wgpu.Device, prog *gpuHookProgram, kind hookPipelineKind) error {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	layout := g.hookLayout
	if prog.layered {
		layout = g.arrayHookLayout
	}
	idx := g.sampleIdx
	ms := g.multisample()
	s := &prog.samples[idx]
	var err error
	switch kind {
	case hookPipeOpaque:
		if s.opaque == nil {
			s.opaque, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook textured mesh",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_texture"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeBack},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_texture", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeOpaqueDouble:
		if s.opaqueDouble == nil {
			s.opaqueDouble, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook double-sided textured mesh",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_texture"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_texture", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeCutout:
		if s.cutout == nil {
			s.cutout, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook cutout mesh",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_texture"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeBack},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_cutout", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeCutoutDouble:
		if s.cutoutDouble == nil {
			s.cutoutDouble, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook double-sided cutout mesh",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_texture"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_cutout", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeBlendBack:
		if s.blends[0] == nil {
			s.blends[0], err = blendPipelineMS(dev, layout, prog.shader, "vs_texture_back", "fs_blend_texture", 0, ms)
		}
	case hookPipeBlendFront:
		if s.blends[1] == nil {
			s.blends[1], err = blendPipelineMS(dev, layout, prog.shader, "vs_texture", "fs_blend_texture", 1, ms)
		}
	case hookPipeOutlineOpaque:
		if s.outlines[0] == nil {
			s.outlines[0], err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook outline hull",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_outline_map"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeFront},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_main", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeOutlineCutout:
		if s.outlines[1] == nil {
			s.outlines[1], err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook outline cutout",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_outline_map"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeFront},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_outline_cutout", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeOutlineBlend:
		if s.outlines[2] == nil {
			s.outlines[2], err = blendPipelineMS(dev, layout, prog.shader, "vs_outline_map", "fs_outline_blend", 0, ms)
		}
	case hookPipeCreaseOpaque:
		if s.creases[0] == nil {
			s.creases[0], err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook crease lines",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_crease"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_main", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeCreaseCutout:
		if s.creases[1] == nil {
			s.creases[1], err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "hook crease cutout",
				Layout:       layout,
				Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_crease"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
				Multisample:  ms,
				Fragment:     &wgpu.FragmentState{Module: prog.shader, EntryPoint: "fs_outline_cutout", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
		}
	case hookPipeCreaseBlend:
		if s.creases[2] == nil {
			s.creases[2], err = blendPipelineMS(dev, layout, prog.shader, "vs_crease", "fs_outline_blend", 2, ms)
		}
	case hookPipeOIT:
		if s.oit == nil {
			s.oit, err = createOITPipeline(dev, layout, prog.shader, "vs_texture", "fs_oit_texture", gputypes.CullModeNone, ms)
		}
	case hookPipeOITOutline:
		if s.oitOutline == nil {
			s.oitOutline, err = createOITPipeline(dev, layout, prog.shader, "vs_outline_map", "fs_oit_outline_blend", gputypes.CullModeFront, ms)
		}
	case hookPipeOITCrease:
		if s.oitCrease == nil {
			s.oitCrease, err = createOITPipeline(dev, layout, prog.shader, "vs_crease", "fs_oit_outline_blend", gputypes.CullModeNone, ms)
		}
	}
	return err
}

func (g *gpuRenderer) ensureHookShadowPipeline(dev *wgpu.Device, prog *gpuHookProgram, cutout, doubleSided bool) error {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	layout := g.hookLayout
	if prog.layered {
		layout = g.arrayHookLayout
	}
	slot, fragment := 0, ""
	if cutout {
		slot, fragment = 1, "fs_shadow_cutout"
	}
	cull := gputypes.CullModeBack
	if doubleSided {
		slot += 2
		cull = gputypes.CullModeNone
	}
	if prog.shadows[slot] != nil {
		return nil
	}
	label := "hook vs_shadow_texture" + fragment
	if doubleSided {
		label += " double"
	}
	d := &wgpu.RenderPipelineDescriptor{
		Label:        label,
		Layout:       layout,
		Vertex:       wgpu.VertexState{Module: prog.shader, EntryPoint: "vs_shadow_texture"},
		Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull},
		DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
		Multisample:  gputypes.DefaultMultisampleState(),
	}
	if fragment != "" {
		d.Fragment = &wgpu.FragmentState{
			Module:     prog.shader,
			EntryPoint: fragment,
			Targets:    []gputypes.ColorTargetState{{Format: gputypes.TextureFormatR8Unorm, WriteMask: gputypes.ColorWriteMaskAll}},
		}
	}
	var err error
	prog.shadows[slot], err = dev.CreateRenderPipeline(d)
	return err
}

// releaseIdleHookPrograms counts a frame and releases the hook programs no
// frame has asked for in hookProgramIdleFrames frames. It runs before a frame
// asks for its own, which are stamped with the new count and so are kept.
func (g *gpuRenderer) releaseIdleHookPrograms() {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	g.shared.hookClock++
	for key, prog := range g.shared.hookPrograms {
		if !prog.pinned && g.shared.hookClock-prog.used > hookProgramIdleFrames {
			prog.release()
			delete(g.shared.hookPrograms, key)
		}
	}
}

func (g *gpuRenderer) hookBindKeyFor(geom *Geometry, aniso int) (hookBindKey, bool) {
	uk, ok := hookUniformKeyFor(geom)
	if !ok {
		return hookBindKey{}, false
	}
	hv, hs := g.slotBinding(textureKey{src: hookMap(geom.Material), repeat: hookRepeat(geom.Material), aniso: aniso})
	return hookBindKey{uniform: uk, view: hv, sampler: hs}, true
}

func (g *gpuRenderer) prepareHooks(dev *wgpu.Device, f Frame, activeDraws []int) error {
	g.releaseIdleHookPrograms()
	var usedUniforms map[hookUniformKey]bool
	var usedBinds map[hookBindKey]bool
	needHooks := false
	aniso := f.anisotropy()
	for _, i := range activeDraws {
		d := &f.Draws[i]
		geom := &d.Geometry
		if d.indexCount() == 0 || !hasShaderHook(*geom) {
			continue
		}
		if !needHooks {
			needHooks = true
			usedUniforms = make(map[hookUniformKey]bool, 4)
			usedBinds = make(map[hookBindKey]bool, 4)
		}
		bk, _ := g.hookBindKeyFor(geom, aniso)
		usedUniforms[bk.uniform] = true
		usedBinds[bk] = true
	}
	if !needHooks && len(g.hookBinds) == 0 && len(g.hookUniforms) == 0 {
		return nil
	}

	for bk, bind := range g.hookBinds {
		if !usedBinds[bk] {
			bind.Release()
			delete(g.hookBinds, bk)
		}
	}

	var spare []*wgpu.Buffer
	for uk, ubuf := range g.hookUniforms {
		if !usedUniforms[uk] {
			spare = append(spare, ubuf)
			delete(g.hookUniforms, uk)
		}
	}
	defer func() {
		for _, ubuf := range spare {
			ubuf.Release()
		}
	}()

	if !needHooks {
		return nil
	}
	if g.hookLayout == nil || g.hookBindLayout == nil || (g.arrayMaterialBindLayout != nil && g.arrayHookLayout == nil) {
		g.hookLayout = nil
		if err := g.ensureHookLayouts(dev); err != nil {
			return err
		}
	}
	if g.hookUniforms == nil {
		g.hookUniforms = make(map[hookUniformKey]*wgpu.Buffer)
	}
	if g.hookBinds == nil {
		g.hookBinds = make(map[hookBindKey]*wgpu.BindGroup)
	}

	for _, i := range activeDraws {
		d := &f.Draws[i]
		geom := &d.Geometry
		if d.indexCount() == 0 {
			continue
		}
		pk, ok := hookProgramKeyFor(geom)
		if !ok {
			continue
		}
		prog, err := g.ensureHookProgram(dev, pk)
		if err != nil {
			return err
		}
		if d.transparent() {
			if f.OIT {
				if err := g.ensureHookPipeline(dev, prog, hookPipeOIT); err != nil {
					return err
				}
				if geom.Outline.Width != 0 {
					if err := g.ensureHookPipeline(dev, prog, hookPipeOITOutline); err != nil {
						return err
					}
					if d.creased() {
						if err := g.ensureHookPipeline(dev, prog, hookPipeOITCrease); err != nil {
							return err
						}
					}
				}
			} else {
				if err := g.ensureHookPipeline(dev, prog, hookPipeBlendBack); err != nil {
					return err
				}
				if err := g.ensureHookPipeline(dev, prog, hookPipeBlendFront); err != nil {
					return err
				}
				if geom.Outline.Width != 0 {
					if err := g.ensureHookPipeline(dev, prog, hookPipeOutlineBlend); err != nil {
						return err
					}
					if d.creased() {
						if err := g.ensureHookPipeline(dev, prog, hookPipeCreaseBlend); err != nil {
							return err
						}
					}
				}
			}
		} else {
			cutout := geom.Material != nil && geom.Material.cutout()
			double := geom.Material.doubleSided()
			kind := hookPipeOpaque
			switch {
			case cutout && double:
				kind = hookPipeCutoutDouble
			case cutout:
				kind = hookPipeCutout
			case double:
				kind = hookPipeOpaqueDouble
			}
			if err := g.ensureHookPipeline(dev, prog, kind); err != nil {
				return err
			}
			if g.shadowActive && !d.transmitting() {
				if err := g.ensureHookShadowPipeline(dev, prog, cutout, double); err != nil {
					return err
				}
			}
			if geom.Outline.Width != 0 {
				if err := g.ensureHookPipeline(dev, prog, hookOutlinePipeKind(outlinePipelineKindDraw(d))); err != nil {
					return err
				}
				if d.creased() {
					if err := g.ensureHookPipeline(dev, prog, hookCreasePipeKind(creasePipelineKindDraw(d))); err != nil {
						return err
					}
				}
			}
		}
	}

	var buf [hookUniformSize]byte
	raw := buf[:0]
	for uk := range usedUniforms {
		if g.hookUniforms[uk] != nil {
			continue
		}
		raw = encodeHookUniforms(raw, uk)
		if n := len(spare); n > 0 {
			ubuf := spare[n-1]
			spare = spare[:n-1]
			if err := dev.Queue().WriteBuffer(ubuf, 0, raw); err != nil {
				ubuf.Release()
				return err
			}
			g.hookUniforms[uk] = ubuf
			continue
		}
		ubuf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "nt3d hook uniform",
			Size:  hookUniformSize,
			Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst,
		})
		if err != nil {
			return err
		}
		if err := dev.Queue().WriteBuffer(ubuf, 0, raw); err != nil {
			ubuf.Release()
			return err
		}
		g.hookUniforms[uk] = ubuf
	}
	for bk := range usedBinds {
		if g.hookBinds[bk] != nil {
			continue
		}
		bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Label:  "nt3d hook bind",
			Layout: g.hookBindLayout,
			Entries: []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: g.hookUniforms[bk.uniform], Size: hookUniformSize},
				{Binding: 1, TextureView: bk.view},
				{Binding: 2, Sampler: bk.sampler},
			},
		})
		if err != nil {
			return err
		}
		g.hookBinds[bk] = bind
	}
	return nil
}

func (g *gpuRenderer) lookupHookProgram(key hookProgramKey) *gpuHookProgram {
	g.shared.mu.Lock()
	prog := g.shared.hookPrograms[key]
	g.shared.mu.Unlock()
	return prog
}

func (g *gpuRenderer) hookPipelineFor(geom *Geometry, kind hookPipelineKind) *wgpu.RenderPipeline {
	pk, ok := hookProgramKeyFor(geom)
	if !ok {
		return nil
	}
	prog := g.lookupHookProgram(pk)
	if prog == nil {
		return nil
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	s := &prog.samples[g.sampleIdx]
	switch kind {
	case hookPipeOpaque:
		return s.opaque
	case hookPipeOpaqueDouble:
		return s.opaqueDouble
	case hookPipeCutout:
		return s.cutout
	case hookPipeCutoutDouble:
		return s.cutoutDouble
	case hookPipeBlendBack:
		return s.blends[0]
	case hookPipeBlendFront:
		return s.blends[1]
	case hookPipeOutlineOpaque:
		return s.outlines[0]
	case hookPipeOutlineCutout:
		return s.outlines[1]
	case hookPipeOutlineBlend:
		return s.outlines[2]
	case hookPipeCreaseOpaque:
		return s.creases[0]
	case hookPipeCreaseCutout:
		return s.creases[1]
	case hookPipeCreaseBlend:
		return s.creases[2]
	case hookPipeOIT:
		return s.oit
	case hookPipeOITOutline:
		return s.oitOutline
	case hookPipeOITCrease:
		return s.oitCrease
	default:
		return nil
	}
}

func (g *gpuRenderer) setHookOrScenePipeline(pass *wgpu.RenderPassEncoder, geom *Geometry, fallback *wgpu.RenderPipeline, kind hookPipelineKind) {
	if hp := g.hookPipelineFor(geom, kind); hp != nil {
		g.setScenePipeline(pass, hp)
		return
	}
	g.setScenePipeline(pass, fallback)
}

func (g *gpuRenderer) setHookOrTexturedPipeline(pass *wgpu.RenderPassEncoder, geom *Geometry, fallback scenePipe, kind hookPipelineKind) {
	if hp := g.hookPipelineFor(geom, kind); hp != nil {
		g.setScenePipeline(pass, hp)
		return
	}
	g.setScenePipeline(pass, g.scenePipeline(texturedScenePipe(fallback, geom.Material)))
}

func (g *gpuRenderer) hookOrShadowPipeline(geom *Geometry, fallbackSlot int, slot int) *wgpu.RenderPipeline {
	if pk, ok := hookProgramKeyFor(geom); ok {
		if prog := g.lookupHookProgram(pk); prog != nil {
			g.shared.mu.Lock()
			hp := prog.shadows[slot]
			g.shared.mu.Unlock()
			if hp != nil {
				return hp
			}
		}
	}
	return g.shadowScenePipeline(texturedShadowSlot(fallbackSlot, geom.Material))
}

func (g *gpuRenderer) hookBindFor(geom *Geometry, aniso int) *wgpu.BindGroup {
	bk, ok := g.hookBindKeyFor(geom, aniso)
	if !ok {
		return nil
	}
	return g.hookBinds[bk]
}
