// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"context"
	"embed"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d/math"
	nt3dsh "nimbleterminal.dev/nt3d/sh"
	gpuimage "nimbleterminal.dev/ntgpuimage"
)

// The scene shader is one WGSL module written as several files, joined in
// this order. They share one namespace; the split is for reading, by topic.
//
//go:embed wgsl/scene_*.wgsl
var sceneShaderFiles embed.FS

var sceneShaderParts = []string{
	"bindings",     // Bind groups, the uniform and record structs, positions and outputs.
	"shadows",      // Light directions and shadow-map visibility.
	"indirect",     // Ambient occlusion, probes, and the indirect diffuse and specular terms.
	"shading",      // Lights, fog, toon and PBR lobes, and shadeSurface.
	"primitives",   // Points, meshes, strokes, lines, creases, arrows, overlays, and their fragments.
	"textured",     // Meshes with a texture or maps: sampling, normals, and the material hook.
	"passes",       // Boxes, the shadow passes, drop shadows, and the environment.
	"outline",      // Inverted-hull outlines.
	"points",       // Sprites and Gaussian splats.
	"splat_sh",     // A Gaussian cloud's spherical harmonics, shared with the splat resolve pass.
	"transmission", // Transmission through the opaque scene, order-independent transparency, lightmaps.
}

var sceneShader = func() string {
	var b strings.Builder
	for _, part := range sceneShaderParts {
		text, err := sceneShaderFiles.ReadFile("wgsl/scene_" + part + ".wgsl")
		if err != nil {
			panic("nt3d: missing scene shader part " + part)
		}
		b.Write(text)
	}
	return b.String()
}()

//go:embed wgsl/pick.wgsl
var pickShader string

// sceneShaderSource is the scene shader with the constants it shares with
// Go declared ahead of it: maxLights sizes its lights, and maxPointPixels
// clamps points in world units. The GPU pick's entry points (pick.wgsl)
// follow it, in the same module, as they call its vertex code.
func sceneShaderSource() string {
	return fmt.Sprintf("const maxLights: u32 = %du;\nconst maxPointPixels: f32 = %d.0;\nconst maxReflectionProbes: u32 = %du;\nconst clipPlanes: u32 = %du;\nconst clipSlots: u32 = %du;\nconst clipSetCount: u32 = %du;\n", MaxLights, MaxPointPixels, MaxReflectionProbes, MaxClipPlanes, MaxClipSets*MaxClipPlanes, MaxClipSets) + nt3dsh.WGSL() + defaultHookPreamble + sceneShader + pickShader
}

func replaceWGSLSection(src, beginMarker, endMarker, replacement string) string {
	i := strings.Index(src, beginMarker)
	if i < 0 {
		panic("nt3d: missing WGSL marker " + beginMarker)
	}
	rest := src[i+len(beginMarker):]
	j := strings.Index(rest, endMarker)
	if j < 0 {
		panic("nt3d: missing WGSL marker " + endMarker)
	}
	return src[:i] + replacement + rest[j+len(endMarker):]
}

const (
	layeredScalarsWGSL = `
@group(2) @binding(10) var<storage, read> nt3dLayerStyles: array<vec4<f32>>;
fn layerFactorsA(layer:u32)->vec4<f32> {
 let n=arrayLength(&nt3dLayerStyles)/2u;
 if n==0u {return vec4<f32>(1.0);}
 return nt3dLayerStyles[min(layer,n-1u)*2u];
}
fn layerFactorsB(layer:u32)->vec4<f32> {
 let n=arrayLength(&nt3dLayerStyles)/2u;
 if n==0u {return vec4<f32>(1.0,-1.0,-1.0,0.0);}
 return nt3dLayerStyles[min(layer,n-1u)*2u+1u];
}`

	layeredMapDeclWGSL = `
@group(2) @binding(0) var mapTexture: texture_2d_array<f32>;
@group(2) @binding(1) var mapSampler: sampler;`

	layeredSampleMapWGSL = `
fn sampleMap(layer:u32,uv:vec2<f32>,gx:vec2<f32>,gy:vec2<f32>,manual:f32)->vec4<f32> {
 let li=i32(min(layer,max(1u,textureNumLayers(mapTexture))-1u));
 if manual<0.5 {return textureSampleGrad(mapTexture,mapSampler,uv,li,gx,gy);}
 let size=vec2<i32>(textureDimensions(mapTexture,0));
 let p=uv*vec2<f32>(size)-0.5;let f=floor(p);let t=p-f;let i=vec2<i32>(f);
 let i0=((i%size)+size)%size;let i1=(((i+1)%size)+size)%size;
 let a=textureLoad(mapTexture,i0,li,0);let b=textureLoad(mapTexture,vec2<i32>(i1.x,i0.y),li,0);
 let c=textureLoad(mapTexture,vec2<i32>(i0.x,i1.y),li,0);let d=textureLoad(mapTexture,i1,li,0);
 return mix(mix(a,b,t.x),mix(c,d,t.x),t.y);
}`

	layeredPBRMapsWGSL = `
@group(2) @binding(2) var normalTexture: texture_2d_array<f32>;
@group(2) @binding(3) var normalSampler: sampler;
@group(2) @binding(4) var ormTexture: texture_2d_array<f32>;
@group(2) @binding(5) var ormSampler: sampler;
@group(2) @binding(6) var emissiveTexture: texture_2d_array<f32>;
@group(2) @binding(7) var emissiveSampler: sampler;
fn sampleORM(layer:u32,uv:vec2<f32>,gx:vec2<f32>,gy:vec2<f32>)->vec3<f32> {
 let li=i32(min(layer,max(1u,textureNumLayers(ormTexture))-1u));
 return textureSampleGrad(ormTexture,ormSampler,uv,li,gx,gy).rgb;
}
fn sampleEmissive(layer:u32,uv:vec2<f32>,gx:vec2<f32>,gy:vec2<f32>)->vec3<f32> {
 let li=i32(min(layer,max(1u,textureNumLayers(emissiveTexture))-1u));
 return textureSampleGrad(emissiveTexture,emissiveSampler,uv,li,gx,gy).rgb;
}`

	layeredNormalTapWGSL = `
fn normalFlowTap(layer:u32,at:vec2<f32>,gx:vec2<f32>,gy:vec2<f32>,repeat:f32)->vec3<f32> {
 let li=i32(min(layer,max(1u,textureNumLayers(normalTexture))-1u));
 var uv=at;
 if repeat<0.5 {let half=vec2<f32>(0.5)/vec2<f32>(textureDimensions(normalTexture));uv=clamp(uv,half,vec2<f32>(1.0)-half);}
 return textureSampleGrad(normalTexture,normalSampler,uv,li,gx,gy).rgb;
}`
)

func toLayeredWGSL(src string) string {
	src = replaceWGSLSection(src, "// BEGIN_LAYER_SCALARS_2D", "// END_LAYER_SCALARS_2D", layeredScalarsWGSL)
	src = replaceWGSLSection(src, "// BEGIN_MAP_2D", "// END_MAP_2D", layeredMapDeclWGSL)
	src = replaceWGSLSection(src, "// BEGIN_SAMPLE_MAP_2D", "// END_SAMPLE_MAP_2D", layeredSampleMapWGSL)
	src = replaceWGSLSection(src, "// BEGIN_PBR_MAPS_2D", "// END_PBR_MAPS_2D", layeredPBRMapsWGSL)
	src = replaceWGSLSection(src, "// BEGIN_NORMAL_TAP_2D", "// END_NORMAL_TAP_2D", layeredNormalTapWGSL)
	return src
}

func layeredSceneShaderSource() string {
	body := toLayeredWGSL(stripPointOnlyWGSL(sceneShader + pickShader))
	return fmt.Sprintf("const maxLights: u32 = %du;\nconst maxPointPixels: f32 = %d.0;\nconst maxReflectionProbes: u32 = %du;\nconst clipPlanes: u32 = %du;\nconst clipSlots: u32 = %du;\nconst clipSetCount: u32 = %du;\n", MaxLights, MaxPointPixels, MaxReflectionProbes, MaxClipPlanes, MaxClipSets*MaxClipPlanes, MaxClipSets) + nt3dsh.WGSL() + defaultHookPreamble + body
}

// uniformSize is the scene uniform's bytes: matrix, viewport, sky ambient
// and light count, eye, forward, fog, fog color, ground ambient, and
// MaxLights lights of three vec4s each, shadow matrix and lookup params,
// nine diffuse environment coefficients, three sky camera basis vectors, and
// six light-view matrices (one used for directional and spot lights), inverse
// projection, reflection probe positions/bounds (three vec4s per probe),
// and the GPU pick's pixels (pickParamsOffset).
const uniformSize = 160 + 16 + MaxLights*48 + 80 + 192 + 6*64 + 64 + MaxReflectionProbes*48 + clipTableBytes + pickParamsBytes

// clipTableBytes is the scene uniform's clip planes, MaxClipSets sets of
// MaxClipPlanes, a vec4 each, and a vec4 for each set's cap.
const clipTableBytes = MaxClipSets*MaxClipPlanes*16 + MaxClipSets*16

type gpuBatch struct {
	buffer *wgpu.Buffer
	bind   *wgpu.BindGroup // Frame-wide batches only; geometry binds per instance set.
	count  uint32
	size   uint64
}

type scenePipelineSet struct {
	pipelines                  [slotPipelines]*wgpu.RenderPipeline
	meshDoublePipeline         *wgpu.RenderPipeline
	holdoutPipeline            *wgpu.RenderPipeline
	holdoutDoublePipeline      *wgpu.RenderPipeline
	blendPipelines             [2]*wgpu.RenderPipeline
	pointBlends                [2][4]*wgpu.RenderPipeline // by blend, then shape; [0][resolvedSplats] draws the shared slot's resolved splats
	dropPipeline               *wgpu.RenderPipeline
	outlinePipelines           [18]*wgpu.RenderPipeline
	texturePipeline            *wgpu.RenderPipeline
	textureDoublePipeline      *wgpu.RenderPipeline
	cutoutPipeline             *wgpu.RenderPipeline
	cutoutDoublePipeline       *wgpu.RenderPipeline
	textureBlends              [2]*wgpu.RenderPipeline
	arrayTexturePipeline       *wgpu.RenderPipeline
	arrayTextureDoublePipeline *wgpu.RenderPipeline
	arrayCutoutPipeline        *wgpu.RenderPipeline
	arrayCutoutDoublePipeline  *wgpu.RenderPipeline
	arrayTextureBlends         [2]*wgpu.RenderPipeline
	spritePipelines            [3]*wgpu.RenderPipeline
	gpuPointIndexedPipeline    *wgpu.RenderPipeline
	gpuPointAddIndexed         [2]*wgpu.RenderPipeline
	environmentPipeline        *wgpu.RenderPipeline
}

func (ps *scenePipelineSet) release() {
	for _, p := range []*wgpu.RenderPipeline{
		ps.environmentPipeline,
		ps.meshDoublePipeline,
		ps.holdoutPipeline,
		ps.holdoutDoublePipeline,
		ps.dropPipeline,
		ps.cutoutPipeline,
		ps.cutoutDoublePipeline,
		ps.texturePipeline,
		ps.textureDoublePipeline,
		ps.arrayCutoutPipeline,
		ps.arrayCutoutDoublePipeline,
		ps.arrayTexturePipeline,
		ps.arrayTextureDoublePipeline,
		ps.gpuPointIndexedPipeline,
	} {
		if p != nil {
			p.Release()
		}
	}
	for _, p := range slices.Concat(
		ps.pipelines[:],
		ps.blendPipelines[:],
		ps.pointBlends[0][:],
		ps.pointBlends[1][:],
		ps.outlinePipelines[:],
		ps.textureBlends[:],
		ps.arrayTextureBlends[:],
		ps.spritePipelines[:],
		ps.gpuPointAddIndexed[:],
	) {
		if p != nil {
			p.Release()
		}
	}
	*ps = scenePipelineSet{}
}

func multisampleState(samples int) gputypes.MultisampleState {
	if samples > 1 {
		return gputypes.MultisampleState{Count: uint32(samples), Mask: 0xFFFFFFFF}
	}
	return gputypes.DefaultMultisampleState()
}

type gpuShared struct {
	mu                      sync.Mutex
	refs                    int
	shader                  *wgpu.ShaderModule
	bindLayout              *wgpu.BindGroupLayout
	shadowLayout            *wgpu.BindGroupLayout
	layout                  *wgpu.PipelineLayout
	pointBindLayout         *wgpu.BindGroupLayout
	pointLayout             *wgpu.PipelineLayout
	msaaSets                [2]scenePipelineSet
	zeros, zeroRun          *wgpu.Buffer
	shadowPipelines         [18]*wgpu.RenderPipeline
	materialBindLayout      *wgpu.BindGroupLayout
	spriteBindLayout        *wgpu.BindGroupLayout
	textureLayout           *wgpu.PipelineLayout
	spriteLayout            *wgpu.PipelineLayout
	arrayShader             *wgpu.ShaderModule
	arrayMaterialBindLayout *wgpu.BindGroupLayout
	arrayTextureLayout      *wgpu.PipelineLayout
	arrayHookLayout         *wgpu.PipelineLayout
	defaultLayerBuffer      *wgpu.Buffer
	hookBindLayout          *wgpu.BindGroupLayout
	hookLayout              *wgpu.PipelineLayout
	hookPrograms            map[hookProgramKey]*gpuHookProgram
	hookClock               uint64 // Frames prepared on the device; see hookProgramIdleFrames.
	procDownShader          *wgpu.ShaderModule
	procDownGroup           *wgpu.BindGroupLayout
	procDownLayout          *wgpu.PipelineLayout
	procDownPipes           [2]*wgpu.RenderPipeline
	environmentUniform      *wgpu.BindGroupLayout
	skinLayout              *wgpu.BindGroupLayout
	skinPipeline            *wgpu.ComputePipeline
	sortKeyLayout           *wgpu.BindGroupLayout
	sortKeyClusteredLayout  *wgpu.BindGroupLayout
	sortLayout              *wgpu.BindGroupLayout
	sortRunLayout           *wgpu.BindGroupLayout
	sortResolveLayout       *wgpu.BindGroupLayout
	sortResolvePipeline     *wgpu.ComputePipeline
	sortResolveClustered    *wgpu.ComputePipeline
	sortKeyPipeline         *wgpu.ComputePipeline
	sortKeyClustered        *wgpu.ComputePipeline
	sortHistPipeline        *wgpu.ComputePipeline
	sortScanPipeline        *wgpu.ComputePipeline
	sortScatterPipeline     *wgpu.ComputePipeline
	sortCountPipeline       *wgpu.ComputePipeline
	sortRunPipeline         *wgpu.ComputePipeline
	resolveShader           *wgpu.ShaderModule
	resolveGroup            *wgpu.BindGroupLayout
	resolveSampledGroup     *wgpu.BindGroupLayout
	resolveLayout           *wgpu.PipelineLayout
	resolvePipelines        map[resolveKey]*wgpu.RenderPipeline
	depthPickLayouts        [2]*wgpu.BindGroupLayout
	depthPickPipelines      [2]*wgpu.ComputePipeline
	post                    gpuPostShared
	oit                     gpuOITShared
	volume                  gpuVolumeShared
	geometries              map[geometryKey]*sharedGeometry
	textures                map[textureKey]*sharedTexture
	texData                 map[sharedTexDataKey]*sharedTexData
	environments            map[envTextureKey]*gpuEnvironmentTexture
	releasedTexData         map[releasedTexKey]*sharedTexData
	releasedGeoms           map[uint64]*sharedGeometry
	deferredTexIDs          []uint64
	deferredGeomIDs         []uint64
	closed                  bool
	releaseCPU              atomic.Bool
	skipReleasedCPU         atomic.Bool
	releasedCPUBytes        atomic.Int64
	encodeUploadBytes       atomic.Int64
	encodeUploadGeoms       atomic.Int64
	encodeUploadTextures    atomic.Int64
	stageUploadBytes        atomic.Int64
	stageUploadGeoms        atomic.Int64
	stageUploadTextures     atomic.Int64
	deferredGPUTextures     atomic.Int64
	stageUploadNanos        atomic.Int64
	skippedReleasedCPU      atomic.Int64
}

func releaseTexDataResources(td *sharedTexData) {
	if td == nil {
		return
	}
	releaseProceduralMips(td.gpuMips)
	td.gpuMips = nil
	if td.arrayView != nil && td.arrayView != td.view {
		td.arrayView.Release()
	}
	if td.view != nil {
		td.view.Release()
	}
	if td.tex != nil {
		td.tex.Release()
	}
}

func releaseSharedGeometryResources(sg *sharedGeometry) {
	if sg == nil {
		return
	}
	sg.skin.release()
	releaseBatch(sg.sprite)
	releaseBatch(sg.sh)
	releaseBatch(sg.axes)
	releaseBatch(sg.shBytes)
	releaseBatch(sg.order)
	for _, b := range sg.batches {
		releaseBatch(b)
	}
	for _, c := range sg.creases {
		releaseBatch(c.batch)
	}
	sg.creases = nil
}

func (s *gpuShared) retainReleasedTexture(src *Texture, id uint64) {
	if s == nil || src == nil || id == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.releasedTexData == nil {
		s.releasedTexData = make(map[releasedTexKey]*sharedTexData)
	}
	for dk, td := range s.texData {
		if dk.src != src || td == nil {
			continue
		}
		rk := releasedTexKey{texID: id, cutout: dk.cutout, fullSize: dk.fullSize}
		if s.releasedTexData[rk] == nil {
			td.refs++
			s.releasedTexData[rk] = td
		}
	}
}

func (s *gpuShared) retainReleasedGeometry(id uint64) {
	if s == nil || id == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	sg := s.geometries[geometryKey{shared: id}]
	if sg == nil {
		return
	}
	if s.releasedGeoms == nil {
		s.releasedGeoms = make(map[uint64]*sharedGeometry)
	}
	if s.releasedGeoms[id] == nil {
		sg.refs++
		s.releasedGeoms[id] = sg
	}
}

func (s *gpuShared) enqueueReleasedTexCleanup(id uint64) {
	if s == nil || id == 0 {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.deferredTexIDs = append(s.deferredTexIDs, id)
	}
	s.mu.Unlock()
}

func (s *gpuShared) enqueueReleasedGeomCleanup(id uint64) {
	if s == nil || id == 0 {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.deferredGeomIDs = append(s.deferredGeomIDs, id)
	}
	s.mu.Unlock()
}

func (s *gpuShared) drainDeferredReleases() {
	if s == nil {
		return
	}
	var deadTex []*sharedTexData
	var deadGeom []*sharedGeometry
	s.mu.Lock()
	for _, id := range s.deferredTexIDs {
		for rk, td := range s.releasedTexData {
			if rk.texID != id {
				continue
			}
			delete(s.releasedTexData, rk)
			td.refs--
			if td.refs <= 0 {
				if s.texData[td.key] == td {
					delete(s.texData, td.key)
				}
				deadTex = append(deadTex, td)
			}
		}
	}
	s.deferredTexIDs = s.deferredTexIDs[:0]

	for _, id := range s.deferredGeomIDs {
		if sg := s.releasedGeoms[id]; sg != nil {
			delete(s.releasedGeoms, id)
			sg.refs--
			if sg.refs <= 0 {
				if s.geometries[sg.key] == sg {
					delete(s.geometries, sg.key)
				}
				deadGeom = append(deadGeom, sg)
			}
		}
	}
	s.deferredGeomIDs = s.deferredGeomIDs[:0]
	s.mu.Unlock()

	for _, td := range deadTex {
		releaseTexDataResources(td)
	}
	for _, sg := range deadGeom {
		releaseSharedGeometryResources(sg)
	}
}

func (s *gpuShared) recordTextureUpload(staging bool, bytes int64, standIn bool) {
	if s == nil || bytes <= 0 {
		return
	}
	if staging {
		s.stageUploadBytes.Add(bytes)
		if !standIn {
			s.stageUploadTextures.Add(1)
		}
		return
	}
	s.encodeUploadBytes.Add(bytes)
	if !standIn {
		s.encodeUploadTextures.Add(1)
	}
}

func (s *gpuShared) recordGeometryUpload(staging bool, bytes int64, newGeom bool) {
	if s == nil {
		return
	}
	if staging {
		if bytes > 0 {
			s.stageUploadBytes.Add(bytes)
		}
		if newGeom {
			s.stageUploadGeoms.Add(1)
		}
		return
	}
	if bytes > 0 {
		s.encodeUploadBytes.Add(bytes)
	}
	if newGeom {
		s.encodeUploadGeoms.Add(1)
	}
}

func (s *gpuShared) uploadStats() GPUUploadStats {
	if s == nil {
		return GPUUploadStats{}
	}
	return GPUUploadStats{
		EncodeBytes:         s.encodeUploadBytes.Load(),
		EncodeGeometries:    s.encodeUploadGeoms.Load(),
		EncodeTextures:      s.encodeUploadTextures.Load(),
		UploadBytes:         s.stageUploadBytes.Load(),
		UploadGeometries:    s.stageUploadGeoms.Load(),
		UploadTextures:      s.stageUploadTextures.Load(),
		DeferredGPUTextures: s.deferredGPUTextures.Load(),
		UploadDuration:      time.Duration(s.stageUploadNanos.Load()),
		SkippedReleasedCPU:  s.skippedReleasedCPU.Load(),
	}
}

func (s *gpuShared) resetUploadStats() {
	if s == nil {
		return
	}
	s.encodeUploadBytes.Store(0)
	s.encodeUploadGeoms.Store(0)
	s.encodeUploadTextures.Store(0)
	s.stageUploadBytes.Store(0)
	s.stageUploadGeoms.Store(0)
	s.stageUploadTextures.Store(0)
	s.deferredGPUTextures.Store(0)
	s.stageUploadNanos.Store(0)
	s.skippedReleasedCPU.Store(0)
}

func (s *gpuShared) syncFrom(g *gpuRenderer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shader = g.shader
	s.bindLayout = g.bindLayout
	s.shadowLayout = g.shadowLayout
	s.layout = g.layout
	s.pointBindLayout = g.pointBindLayout
	s.pointLayout = g.pointLayout
	s.msaaSets = g.msaaSets
	s.zeros = g.zeros
	s.zeroRun = g.zeroRun
	s.shadowPipelines = g.shadowPipelines
}

func (s *gpuShared) copyTo(g *gpuRenderer) {
	g.shader = s.shader
	g.bindLayout = s.bindLayout
	g.shadowLayout = s.shadowLayout
	g.layout = s.layout
	g.pointBindLayout = s.pointBindLayout
	g.pointLayout = s.pointLayout
	g.msaaSets = s.msaaSets
	g.sampleIdx = 0
	g.applyPipelineSet(g.msaaSets[0])
	g.zeros = s.zeros
	g.zeroRun = s.zeroRun
	g.shadowPipelines = s.shadowPipelines
	g.materialBindLayout = s.materialBindLayout
	g.spriteBindLayout = s.spriteBindLayout
	g.textureLayout = s.textureLayout
	g.spriteLayout = s.spriteLayout
	g.arrayShader = s.arrayShader
	g.arrayMaterialBindLayout = s.arrayMaterialBindLayout
	g.arrayTextureLayout = s.arrayTextureLayout
	g.arrayHookLayout = s.arrayHookLayout
	g.hookBindLayout = s.hookBindLayout
	g.hookLayout = s.hookLayout
	g.procDownGroup = s.procDownGroup
	g.procDownPipes = s.procDownPipes
	g.environmentUniform = s.environmentUniform
	g.skinLayout = s.skinLayout
	g.skinPipeline = s.skinPipeline
	g.sort.keyLayout = s.sortKeyLayout
	g.sort.keyClusteredLayout = s.sortKeyClusteredLayout
	g.sort.sortLayout = s.sortLayout
	g.sort.runLayout = s.sortRunLayout
	g.sort.keyPipeline = s.sortKeyPipeline
	g.sort.keyClusteredPipeline = s.sortKeyClustered
	g.sort.histPipeline = s.sortHistPipeline
	g.sort.scanPipeline = s.sortScanPipeline
	g.sort.scatterPipeline = s.sortScatterPipeline
	g.sort.countPipeline = s.sortCountPipeline
	g.sort.runPipeline = s.sortRunPipeline
	g.sort.resolveLayout = s.sortResolveLayout
	g.sort.resolvePipeline = s.sortResolvePipeline
	g.sort.resolveClusteredPipeline = s.sortResolveClustered
}

func (s *gpuShared) release() {
	var deadTex []*sharedTexData
	var deadGeom []*sharedGeometry
	s.mu.Lock()
	s.refs--
	if s.refs > 0 {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.deferredTexIDs = nil
	s.deferredGeomIDs = nil
	for rk, td := range s.releasedTexData {
		delete(s.releasedTexData, rk)
		td.refs--
		if td.refs <= 0 {
			if s.texData[td.key] == td {
				delete(s.texData, td.key)
			}
			deadTex = append(deadTex, td)
		}
	}
	for id, sg := range s.releasedGeoms {
		delete(s.releasedGeoms, id)
		sg.refs--
		if sg.refs <= 0 {
			if s.geometries[sg.key] == sg {
				delete(s.geometries, sg.key)
			}
			deadGeom = append(deadGeom, sg)
		}
	}
	s.mu.Unlock()
	for _, td := range deadTex {
		releaseTexDataResources(td)
	}
	for _, sg := range deadGeom {
		releaseSharedGeometryResources(sg)
	}
	s.post.release()
	s.oit.release()
	s.volume.release()
	for i := range s.msaaSets {
		s.msaaSets[i].release()
	}
	if s.environmentUniform != nil {
		s.environmentUniform.Release()
		s.environmentUniform = nil
	}
	if s.skinPipeline != nil {
		s.skinPipeline.Release()
		s.skinPipeline = nil
	}
	if s.skinLayout != nil {
		s.skinLayout.Release()
		s.skinLayout = nil
	}
	for _, p := range []*wgpu.ComputePipeline{s.sortKeyPipeline, s.sortKeyClustered, s.sortHistPipeline, s.sortScanPipeline, s.sortScatterPipeline, s.sortCountPipeline, s.sortRunPipeline, s.sortResolvePipeline, s.sortResolveClustered} {
		if p != nil {
			p.Release()
		}
	}
	for _, l := range []*wgpu.BindGroupLayout{s.sortKeyLayout, s.sortKeyClusteredLayout, s.sortLayout, s.sortRunLayout, s.sortResolveLayout} {
		if l != nil {
			l.Release()
		}
	}
	for pk, prog := range s.hookPrograms {
		prog.release()
		delete(s.hookPrograms, pk)
	}
	if s.arrayHookLayout != nil {
		s.arrayHookLayout.Release()
		s.arrayHookLayout = nil
	}
	if s.hookLayout != nil {
		s.hookLayout.Release()
		s.hookLayout = nil
	}
	if s.hookBindLayout != nil {
		s.hookBindLayout.Release()
		s.hookBindLayout = nil
	}
	if s.arrayTextureLayout != nil {
		s.arrayTextureLayout.Release()
		s.arrayTextureLayout = nil
	}
	if s.arrayMaterialBindLayout != nil {
		s.arrayMaterialBindLayout.Release()
		s.arrayMaterialBindLayout = nil
	}
	if s.arrayShader != nil {
		s.arrayShader.Release()
		s.arrayShader = nil
	}
	if s.defaultLayerBuffer != nil {
		s.defaultLayerBuffer.Release()
		s.defaultLayerBuffer = nil
	}
	if s.spriteLayout != nil {
		s.spriteLayout.Release()
		s.spriteLayout = nil
	}
	if s.textureLayout != nil {
		s.textureLayout.Release()
		s.textureLayout = nil
	}
	if s.spriteBindLayout != nil {
		s.spriteBindLayout.Release()
		s.spriteBindLayout = nil
	}
	if s.materialBindLayout != nil {
		s.materialBindLayout.Release()
		s.materialBindLayout = nil
	}
	for i, p := range s.procDownPipes {
		if p != nil {
			p.Release()
			s.procDownPipes[i] = nil
		}
	}
	if s.procDownLayout != nil {
		s.procDownLayout.Release()
		s.procDownLayout = nil
	}
	if s.procDownGroup != nil {
		s.procDownGroup.Release()
		s.procDownGroup = nil
	}
	if s.procDownShader != nil {
		s.procDownShader.Release()
		s.procDownShader = nil
	}
	if s.zeros != nil {
		s.zeros.Release()
		s.zeros = nil
	}
	if s.zeroRun != nil {
		s.zeroRun.Release()
		s.zeroRun = nil
	}
	if s.pointLayout != nil {
		s.pointLayout.Release()
		s.pointLayout = nil
	}
	if s.pointBindLayout != nil {
		s.pointBindLayout.Release()
		s.pointBindLayout = nil
	}
	if s.layout != nil {
		s.layout.Release()
		s.layout = nil
	}
	if s.bindLayout != nil {
		s.bindLayout.Release()
		s.bindLayout = nil
	}
	for i, p := range s.shadowPipelines {
		if p != nil {
			p.Release()
			s.shadowPipelines[i] = nil
		}
	}
	if s.shadowLayout != nil {
		s.shadowLayout.Release()
		s.shadowLayout = nil
	}
	if s.shader != nil {
		s.shader.Release()
		s.shader = nil
	}
	for key, p := range s.resolvePipelines {
		if p != nil {
			p.Release()
		}
		delete(s.resolvePipelines, key)
	}
	if s.resolveLayout != nil {
		s.resolveLayout.Release()
		s.resolveLayout = nil
	}
	for _, l := range []*wgpu.BindGroupLayout{s.resolveGroup, s.resolveSampledGroup} {
		if l != nil {
			l.Release()
		}
	}
	if s.resolveShader != nil {
		s.resolveShader.Release()
		s.resolveShader = nil
	}
	for i := range s.depthPickPipelines {
		if s.depthPickPipelines[i] != nil {
			s.depthPickPipelines[i].Release()
			s.depthPickPipelines[i] = nil
		}
		if s.depthPickLayouts[i] != nil {
			s.depthPickLayouts[i].Release()
			s.depthPickLayouts[i] = nil
		}
	}
}

type gpuRenderer struct {
	probeTextures              [MaxReflectionProbes]*gpuEnvironmentTexture
	aoPrepassBinds             []*wgpu.BindGroup // Keep encoded prepass bindings alive through submission.
	lightingAO                 *wgpu.TextureView // Borrowed post texture; nil disables screen-space AO.
	shared                     *gpuShared
	msaaSets                   [2]scenePipelineSet
	sampleIdx                  int
	screen                     sceneSnapshot
	reflection                 reflectionTexture
	environmentSource          *Environment
	environmentTexture         *gpuEnvironmentTexture
	environmentUniform         *wgpu.BindGroupLayout
	environmentPipeline        *wgpu.RenderPipeline
	environmentBind            *wgpu.BindGroup
	skinPipeline               *wgpu.ComputePipeline
	skinLayout                 *wgpu.BindGroupLayout
	sort                       gpuSort   // The frame-wide blended point sort.
	plan                       blendPlan // The frame's blended work, as the sort and the draws see it.
	lod                        lodPlan   // The splats of plan's slots the sort keys: its points are their total.
	dropPipeline               *wgpu.RenderPipeline
	outlinePipelines           [18]*wgpu.RenderPipeline
	creaseFrame                uint64 // Counts frames, to tell which crease edges are in use.
	shadowLayout               *wgpu.BindGroupLayout
	noShadow, shadowTarget     shadowTarget
	shadowActive               bool
	shadowPipelines            [18]*wgpu.RenderPipeline
	materialBindLayout         *wgpu.BindGroupLayout
	spriteBindLayout           *wgpu.BindGroupLayout
	textureLayout              *wgpu.PipelineLayout
	arrayShader                *wgpu.ShaderModule
	arrayMaterialBindLayout    *wgpu.BindGroupLayout
	arrayTextureLayout         *wgpu.PipelineLayout
	arrayHookLayout            *wgpu.PipelineLayout
	hookBindLayout             *wgpu.BindGroupLayout
	hookLayout                 *wgpu.PipelineLayout
	hookUniforms               map[hookUniformKey]*wgpu.Buffer
	hookBinds                  map[hookBindKey]*wgpu.BindGroup
	texturePipeline            *wgpu.RenderPipeline
	textureDoublePipeline      *wgpu.RenderPipeline
	cutoutPipeline             *wgpu.RenderPipeline
	cutoutDoublePipeline       *wgpu.RenderPipeline
	arrayTexturePipeline       *wgpu.RenderPipeline
	arrayTextureDoublePipeline *wgpu.RenderPipeline
	arrayCutoutPipeline        *wgpu.RenderPipeline
	arrayCutoutDoublePipeline  *wgpu.RenderPipeline
	procDownGroup              *wgpu.BindGroupLayout
	procDownPipes              [2]*wgpu.RenderPipeline
	// Transparent meshes' back faces, then front faces: untextured and textured.
	meshDoublePipeline    *wgpu.RenderPipeline
	holdoutPipeline       *wgpu.RenderPipeline
	holdoutDoublePipeline *wgpu.RenderPipeline
	blendPipelines        [2]*wgpu.RenderPipeline
	textureBlends         [2]*wgpu.RenderPipeline
	arrayTextureBlends    [2]*wgpu.RenderPipeline
	// Points bind their records and order in place of items: opaque points
	// through pipelines[0], blended ones through pointBlends, alpha then
	// additive, hard then soft then Gaussian. Alpha points read the sort's
	// order from their run of it (binding 6, at a dynamic offset). zeros
	// stands in for unsorted points' order and fills binding 1 (see setup);
	// zeroRun stands in for the run table, an empty run at offset 0.
	pointBindLayout     *wgpu.BindGroupLayout
	pointLayout         *wgpu.PipelineLayout
	spriteLayout        *wgpu.PipelineLayout
	spritePipelines     [3]*wgpu.RenderPipeline
	gpuPointIndexedPipe *wgpu.RenderPipeline
	gpuPointAddIndexed  [2]*wgpu.RenderPipeline
	pointBlends         [2][4]*wgpu.RenderPipeline
	zeros, zeroRun      *wgpu.Buffer
	textures            map[textureKey]*gpuTexture // Image textures, by addressing.
	procedural          map[proceduralKey]*proceduralTexture
	materialBinds       map[materialBindKey]*wgpu.BindGroup
	layerBuffers        map[uint64]*wgpu.Buffer
	arrayLayerLimit     uint32 // Override for device MaxTextureArrayLayers in tests; 0 queries device.
	geometries          map[geometryKey]*gpuGeometry
	texRetireSeq        map[uint64]uint64
	geomRetireSeq       map[uint64]uint64
	sceneLiveSeen       map[uint64]*sceneLiveSet
	nodes               []*gpuGeometry // By frame geometry index.
	activeGeomNodes     []*gpuGeometry
	prevGeomNodes       []*gpuGeometry
	drawnScratch        []bool
	activeDraws         []int
	uniformScratch      []byte
	groupPool           []geomGroup
	groupsScratch       []*geomGroup
	byGroupKey          map[geomGroupKey]*geomGroup
	groupOfScratch      []*geomGroup
	groupBounds         []nt3dmath.AABB
	groupBounded        []int8
	transformScratch    []transformState
	transformBytes      []byte
	draws               []gpuDraw   // The frame's draws of geometry.
	blendDraw           map[int]int // A transparent frame geometry's draw.
	sortedRuns          []sortedRun // The frame's alpha point slots, resolved once, in plan order.
	runOffsets          []uint32    // Each slice's run offset for each slot, one dynamic offset apiece.
	meshScratch         []byte      // Reusable encoding scratch for in-place mesh updates.
	flowScratch         []UV        // Reusable vertex flow scratch for in-place mesh updates.
	uploadSeenGroups    map[uploadSetGroup]bool
	uploadWantSets      map[geometryKey]int
	uploadCountedTex    map[sharedTexDataKey]bool
	uploadCountGeom     map[geometryKey]uint8
	gpuMipScratch       gpuMipScratch
	gpuTimer            sessionGPUTimer
	statsScratch        StatsScratch
	lastStats           FrameStats
	textureUploads      uint64
	mu                  sync.Mutex
	closed              bool
	warming             bool // True during GPUSession.Warm so warmed hook programs stay pinned.
	stagingUpload       bool // True during Upload, Warm, UploadTexture, UploadSharedGeometry.
	measureTimings      bool // Set by GPU benchmarks to time Encode sub-stages without per-frame overhead in production.
	lastTimings         gpuEncodeTimings
	initErr             error
	r                   *gpuimage.Renderer
	shader              *wgpu.ShaderModule
	dev                 *wgpu.Device // The device of the frame being encoded, for pipelines made as they are first drawn with.
	pipelineErr         error        // The first such pipeline that could not be made this frame.
	bindLayout          *wgpu.BindGroupLayout
	layout              *wgpu.PipelineLayout
	uniform             *wgpu.Buffer
	transforms          *wgpu.Buffer
	pipelines           [slotPipelines]*wgpu.RenderPipeline
	batches             [7]gpuBatch // points, triangles, boxes, lines, overlays, dynamic lines, arrows
	uploads             uint64
	target              sceneTarget
	post                gpuPost
	oit                 gpuOITTarget
	volumes             gpuVolumes
	volumeBudget        VolumeBudget // Set by setVolumeBudget, for the device when it next draws.
	volumeBudgetSet     bool
	clipSets            clipSets // The frame's sets of clip planes, as the scene uniform holds them.
	volumeWait          bool     // True while a picture is drawn that is returned: it waits for its volumes' bricks.
	depthPick           gpuDepthPicker
	// deviceLimit is the most bytes one storage binding on the device holds,
	// the smaller of its binding and buffer limits, read at setup; a geometry
	// past it is refused at upload. Zero before setup. Tests lower it.
	deviceLimit int
	// A session's external textures, by view, and the frame's entry for
	// each key whose texture is external (see prepareExternal), with the
	// pipeline that decodes unorm views.
	externals          map[externalKey]*externalTexture
	externalCopies     map[decodeKey]*externalCopy
	externalSlots      map[textureKey]*externalTexture
	externalShader     *wgpu.ShaderModule
	externalBindLayout *wgpu.BindGroupLayout
	externalLayout     *wgpu.PipelineLayout
	externalPipeline   *wgpu.RenderPipeline
	// session marks a GPUSession's renderer, on the host's device, the
	// only one that samples external textures' views and draws GPU boxes.
	session bool
	// The pass that clamps GPU box and GPU point draws' counts.
	boxClampLayout     *wgpu.BindGroupLayout
	boxClampPipeline   *wgpu.ComputePipeline
	pointClampPipeline *wgpu.ComputePipeline
}

// deviceBinding is the bytes one storage binding may hold on a device with
// these limits, within what an int holds.
func deviceBinding(l gputypes.Limits) int {
	bytes := min(l.MaxStorageBufferBindingSize, l.MaxBufferSize)
	if bytes > uint64(math.MaxInt) {
		return math.MaxInt
	}
	return int(bytes)
}

// checkUpload refuses a buffer the device's binding cannot hold, as a frame
// error, before the device would fail to create or bind it.
func (g *gpuRenderer) checkUpload(size int) error {
	if g.deviceLimit > 0 && size > g.deviceLimit {
		return fmt.Errorf("nt3d: geometry needs %d bytes in one buffer, more than the device's %d-byte binding limit", size, g.deviceLimit)
	}
	return nil
}

func (g *gpuRenderer) setup() (err error) {
	g.r, err = gpuimage.New(context.Background(), gpuimage.Options{Width: 1, Height: 1, Depth: true, Label: "nt3d", PowerPreference: gputypes.PowerPreferenceHighPerformance})
	if err != nil {
		return err
	}
	if g.r.AdapterInfo().DeviceType == gputypes.DeviceTypeCPU {
		_ = g.r.Close()
		g.r = nil
		return gpuimage.ErrNoAdapter
	}
	if err = g.r.Do(func(dev *wgpu.Device) error {
		return g.setupDevice(dev)
	}); err != nil {
		_ = g.r.Close()
		g.r = nil
		return err
	}
	return nil
}

func (g *gpuRenderer) setupDevice(dev *wgpu.Device) (err error) {
	g.shared = &gpuShared{
		refs:         1,
		geometries:   make(map[geometryKey]*sharedGeometry),
		textures:     make(map[textureKey]*sharedTexture),
		texData:      make(map[sharedTexDataKey]*sharedTexData),
		environments: make(map[envTextureKey]*gpuEnvironmentTexture),
	}
	defer func() {
		g.shared.syncFrom(g)
		if err != nil {
			g.releaseResources()
		}
	}()
	g.dev = dev
	g.deviceLimit = deviceBinding(dev.Limits())
	g.sort.deviceLimit = g.deviceLimit
	g.shader, err = dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d", WGSL: sceneShaderSource()})
	if err != nil {
		return err
	}
	g.bindLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0, Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}}, {Binding: 1, Visibility: wgpu.ShaderStageVertex, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}}, {Binding: 2, Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}}}})
	if err != nil {
		return err
	}
	lightingEntries := []gputypes.BindGroupLayoutEntry{{Binding: 0, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeDepth, ViewDimension: gputypes.TextureViewDimension2DArray}}, {Binding: 1, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}}, {Binding: 2, Visibility: wgpu.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}}, {Binding: 3, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat, ViewDimension: gputypes.TextureViewDimension2D}}, {Binding: 4, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeDepth, ViewDimension: gputypes.TextureViewDimension2D}}, {Binding: 5, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat, ViewDimension: gputypes.TextureViewDimension2D}}}
	for i := 0; i < MaxReflectionProbes; i++ {
		lightingEntries = append(lightingEntries, gputypes.BindGroupLayoutEntry{Binding: uint32(6 + i), Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}})
	}
	g.shadowLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: lightingEntries})
	if err != nil {
		return err
	}
	g.layout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{g.bindLayout, g.shadowLayout}})
	if err != nil {
		return err
	}
	// Metal binds a group's buffers to consecutive slots, while the
	// translated shader reads binding n from slot n, so the bindings run
	// 0 to 8 without a gap. The shader also reads array lengths, for its
	// bounds checks, from its first unused slot, 1 in the point entry
	// points; zeros there leave them unchecked, as an unbound slot
	// leaves the other entry points.
	// The fragment stage reads binding 2, the instance records, for a
	// mesh's toon style: every entry point that lights a fragment names it.
	storage := func(binding uint32) gputypes.BindGroupLayoutEntry {
		visibility := wgpu.ShaderStageVertex
		if binding == 2 {
			visibility |= wgpu.ShaderStageFragment
		}
		return gputypes.BindGroupLayoutEntry{Binding: binding, Visibility: visibility, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}}
	}
	g.pointBindLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0, Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}}, storage(1), storage(2), storage(3), storage(4), storage(5), {Binding: 6, Visibility: wgpu.ShaderStageVertex, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform, HasDynamicOffset: true, MinBindingSize: 16}}, storage(7), storage(8)}})
	if err != nil {
		return err
	}
	g.pointLayout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{g.pointBindLayout, g.shadowLayout}})
	if err != nil {
		return err
	}
	// The scene's pipelines are made when a frame first draws with them
	// (render_pipelines.go).
	g.sampleIdx = 0
	if g.zeros, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: 4 * shHeaderFloats, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst}); err != nil {
		return err
	}
	if g.zeroRun, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: sortRecord, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
		return err
	}
	g.uniform, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if err = g.prepareSnapshot(dev, 1, 1); err != nil {
		return err
	}
	if err = g.updateReflection(dev, nil); err != nil {
		return err
	}
	g.noShadow, err = g.makeShadowTarget(dev, 1, 1)
	if err != nil {
		return err
	}
	return g.setupShadowPipelines(dev)
}

func (g *gpuRenderer) setupView(dev *wgpu.Device, parent *gpuRenderer) (err error) {
	parent.shared.mu.Lock()
	parent.shared.refs++
	g.shared = parent.shared
	g.shared.copyTo(g)
	parent.shared.mu.Unlock()
	defer func() {
		if err != nil {
			g.releaseResources()
		}
	}()
	g.dev = dev
	g.deviceLimit = parent.deviceLimit
	g.sort.deviceLimit = g.deviceLimit
	g.uniform, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if err = g.prepareSnapshot(dev, 1, 1); err != nil {
		return err
	}
	if err = g.updateReflection(dev, nil); err != nil {
		return err
	}
	g.noShadow, err = g.makeShadowTarget(dev, 1, 1)
	if err != nil {
		return err
	}
	return g.clearNoShadow(dev)
}

func floats(values ...float32) []byte { return appendFloats(make([]byte, 0, len(values)*4), values...) }

// appendFloats appends values to dst, little-endian.
func appendFloats(dst []byte, values ...float32) []byte {
	for _, v := range values {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
	}
	return dst
}

func (g *gpuRenderer) uploadUI(dev *wgpu.Device, f Frame) error {
	var data []byte
	vertex := func(x, y int, c color.RGBA) {
		data = append(data, floats(float32(x), float32(y), 0, 1, 0, 0, 0, 0, float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, float32(c.A)/255)...)
	}
	for _, r := range f.Overlays {
		if r.Width <= 0 || r.Height <= 0 {
			continue
		}
		x0, y0, x1, y1 := r.X, r.Y, r.X+r.Width, r.Y+r.Height
		vertex(x0, y0, r.Color)
		vertex(x1, y0, r.Color)
		vertex(x1, y1, r.Color)
		vertex(x0, y0, r.Color)
		vertex(x1, y1, r.Color)
		vertex(x0, y1, r.Color)
	}
	return g.uploadDynamic(dev, 4, data)
}

func (g *gpuRenderer) uploadLines(dev *wgpu.Device, f Frame) error {
	w := lineWidth(f.DynamicLineWidth)
	var data []byte
	for _, v := range f.DynamicLines {
		data = append(data, floats(v.Position.X, v.Position.Y, v.Position.Z, w, 0, 0, 0, 0, float32(v.Color.R)/255, float32(v.Color.G)/255, float32(v.Color.B)/255, 0)...)
	}
	return g.uploadDynamic(dev, 5, data)
}

func (g *gpuRenderer) uploadDynamic(dev *wgpu.Device, index int, data []byte) error {
	b := &g.batches[index]
	releaseBatch(*b)
	*b = gpuBatch{}
	return g.uploadBatch(dev, b, data, g.transforms)
}

// BindingLimit sets the device up if it has to and returns the bytes one
// storage binding on it holds, at most MaxBindingLimit; see AdoptBindingLimit.
func (g *gpuRenderer) BindingLimit() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return 0, fmt.Errorf("%w: renderer closed", ErrGPUUnavailable)
	}
	if g.initErr != nil {
		return 0, g.initErr
	}
	if g.r == nil {
		if err := g.setup(); err != nil {
			g.initErr = fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
			return 0, g.initErr
		}
	}
	return min(g.deviceLimit, MaxBindingLimit), nil
}

// Render draws f on the WebGPU backend and reads back the resulting image.
func (g *gpuRenderer) Render(f Frame) (image.Image, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	drawn, err := validateFrameDrawn(f, g.drawnScratch[:0])
	if err != nil {
		return nil, err
	}
	g.drawnScratch = drawn
	if g.closed {
		return nil, fmt.Errorf("%w: renderer closed", ErrGPUUnavailable)
	}
	if g.initErr != nil {
		return nil, g.initErr
	}
	if g.r == nil {
		if err := g.setup(); err != nil {
			g.initErr = fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
			return nil, g.initErr
		}
	}
	if w, h := g.r.Size(); w != f.Width || h != f.Height {
		if err := g.r.Resize(f.Width, f.Height); err != nil {
			return nil, err
		}
	}
	img, _, err := g.r.Render(context.Background(), func(frame *gpuimage.Frame) error {
		return g.encodeWithDrawn(frame.Device, frame.Encoder, f, GPUTarget{
			Color:  frame.Color,
			Format: gputypes.TextureFormatRGBA8Unorm,
			Width:  f.Width,
			Height: f.Height,
		}, drawn)
	})
	return img, err
}

type gpuEncodeTimings struct {
	textures time.Duration
	plan     time.Duration
	geometry time.Duration
	passes   time.Duration
}

func (g *gpuRenderer) encode(dev *wgpu.Device, encoder *wgpu.CommandEncoder, f Frame, target GPUTarget) error {
	g.drawnScratch = f.drawnInto(g.drawnScratch[:0], 1)
	return g.encodeWithDrawn(dev, encoder, f, target, g.drawnScratch)
}

func (g *gpuRenderer) encodeWithDrawn(dev *wgpu.Device, encoder *wgpu.CommandEncoder, f Frame, target GPUTarget, drawn []bool) (err error) {
	var stageStart time.Time
	if g.measureTimings {
		g.lastTimings = gpuEncodeTimings{}
		stageStart = time.Now()
	}
	g.releaseAOPrepassBinds()
	g.dev = dev
	defer func() {
		// A pipeline a draw could not make: the draw was skipped.
		if err == nil {
			err = g.pipelineErr
		}
		g.pipelineErr = nil
		if err != nil {
			for _, node := range g.activeGeomNodes {
				if node.skin != nil {
					node.skin.revision = 0
				}
			}
		}
	}()

	// Determine active draws up front (in DrawOrder order) so texture, hook,
	// outline, skin, and geometry preparation touch only active draws. During
	// GPUSession.Warm, hidden and off-screen draws are included so preloaded
	// nodes upload and compile pipelines ahead of time.
	if g.warming {
		blendCount := 0
		for i := range drawn {
			fd := &f.Draws[i]
			if fd.blendedPoints() && fd.Geometry.PointStyle.Blend == AlphaBlend {
				if blendCount >= maxBlendSlots {
					drawn[i] = false
					continue
				}
				blendCount++
			}
			drawn[i] = true
		}
	}
	g.activeDraws = g.activeDraws[:0]
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		if drawn[i] {
			g.activeDraws = append(g.activeDraws, i)
		}
	}
	g.clipSets = clipSets{}
	for _, i := range g.activeDraws {
		g.clipSets.index(f.Draws[i].Clip, f.Draws[i].ClipCap)
	}
	// Volumes are drawn by a shader of their own, from a texture apiece.
	if err = g.prepareVolumes(dev, f); err != nil {
		return err
	}

	g.activateSampleCount(f.MSAA)
	if err = g.prepareProcedural(dev, f, g.activeDraws); err != nil {
		return err
	}
	if err = g.prepareTextures(dev, encoder, f, drawn); err != nil {
		return err
	}
	if err = g.prepareEnvironment(dev, f, g.activeDraws); err != nil {
		return err
	}
	if err = g.prepareReflectionProbes(dev, f.ReflectionProbes); err != nil {
		return err
	}
	if err = g.prepareTarget(dev, f); err != nil {
		return err
	}
	if g.measureTimings {
		g.lastTimings.textures = time.Since(stageStart)
		stageStart = time.Now()
	}
	perspective, linear := float32(0), float32(0)
	if f.Perspective {
		perspective = 1
	}
	if f.Linear {
		linear = 1
	}
	rig := newRig(&f)
	environmentActive := float32(0)
	if rig.environmentActive {
		environmentActive = 1
	}
	maxEnvMip := float32(0)
	if g.environmentTexture != nil {
		maxEnvMip = float32(max(0, g.environmentTexture.mips-1))
	}
	if cap(g.uniformScratch) < uniformSize {
		g.uniformScratch = make([]byte, 0, uniformSize)
	}
	ub := appendFloats(g.uniformScratch[:0], f.Matrix[:]...)
	ub = appendFloats(ub, float32(f.Width), float32(f.Height), linear, environmentActive, rig.sky[0], rig.sky[1], rig.sky[2], float32(len(rig.lights)),
		f.Eye.X, f.Eye.Y, f.Eye.Z, perspective, f.Forward.X, f.Forward.Y, f.Forward.Z, maxEnvMip)
	var fog [8]float32
	if f.Fog.on() {
		c := f.Fog.color(&f)
		fog = [8]float32{f.Fog.Near, f.Fog.Far, 0, 0, float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, 1}
		if f.Linear {
			for i := 4; i < 7; i++ {
				fog[i] = float32(decodeSRGB(float64(fog[i])))
			}
		}
	}
	ub = appendFloats(ub, fog[:]...)
	var lights [MaxLights * 12]float32
	for i, l := range rig.lights {
		kind := float32(l.kind)
		if l.kind == SpotLight {
			kind = -l.invSpan
		}
		off := i * 12
		lights[off+0], lights[off+1], lights[off+2], lights[off+3] = l.v.X, l.v.Y, l.v.Z, kind
		lights[off+4], lights[off+5], lights[off+6], lights[off+7] = l.color[0], l.color[1], l.color[2], l.rng
		lights[off+8], lights[off+9], lights[off+10], lights[off+11] = l.spotDir.X, l.spotDir.Y, l.spotDir.Z, l.cosOuter
	}
	environmentStrength := f.EnvironmentStrength
	if environmentStrength == 0 {
		environmentStrength = 1
	}
	ub = appendFloats(ub, rig.ground[0], rig.ground[1], rig.ground[2], environmentStrength)
	ub = appendFloats(ub, lights[:]...)
	snapshot := needsSceneSnapshot(f, drawn)
	plan, err := f.planBlend(drawn)
	if err != nil {
		return err
	}
	g.plan = plan
	g.lod = f.planLOD(&g.plan)
	size := shadowMapSize
	if i := shadowCaster(f.Lighting); i >= 0 && f.Lighting.Lights[i].Kind == PointLight {
		size = pointShadowMapSize
	}
	views := fitShadows(&f, drawn, size)
	g.shadowActive = len(views) > 0
	var view shadowView
	params := [4]float32{-1, 0, 0, 0}
	if g.shadowActive {
		view = views[0]
		params = [4]float32{float32(view.light), 1 / float32(size), view.texel, float32(size)}
	}
	ub = appendFloats(ub, view.matrix[:]...)
	ub = appendFloats(ub, params[:]...)
	for _, c := range rig.environment {
		ub = appendFloats(ub, c[0], c[1], c[2], 0)
	}
	right, up, forward := f.skyBasis()
	for i, v := range [3]nt3dmath.Vec3{right, up, forward} {
		extra := float32(0)
		if i == 0 && f.PostProcess.SSAO.on() {
			extra = 1
		}
		if i == 1 {
			extra = float32(len(f.ReflectionProbes))
		}
		ub = appendFloats(ub, v.X, v.Y, v.Z, extra)
	}
	for i := 0; i < 6; i++ {
		var matrix nt3dmath.Mat4
		if i < len(views) {
			matrix = views[i].matrix
		}
		ub = appendFloats(ub, matrix[:]...)
	}
	inverse, _ := f.Matrix.Inverse()
	ub = appendFloats(ub, inverse[:]...)
	for i := 0; i < MaxReflectionProbes; i++ {
		var record [12]float32
		if i < len(f.ReflectionProbes) && !f.ReflectionProbes[i].Off {
			p := f.ReflectionProbes[i]
			strength := p.Strength
			if strength == 0 {
				strength = 1
			}
			record = [12]float32{p.Position.X, p.Position.Y, p.Position.Z, strength, p.Bounds.Min.X, p.Bounds.Min.Y, p.Bounds.Min.Z, float32(p.Environment.specMipCount() - 1), p.Bounds.Max.X, p.Bounds.Max.Y, p.Bounds.Max.Z, 0}
		}
		ub = appendFloats(ub, record[:]...)
	}
	// The frame's sets of clip planes: a set's unused places hold a plane
	// that cuts nothing.
	for set := range MaxClipSets {
		for i := range MaxClipPlanes {
			plane := [4]float32{0, 0, 0, -1}
			if set < g.clipSets.count && i < len(g.clipSets.sets[set]) {
				p := g.clipSets.sets[set][i]
				plane = [4]float32{p.Normal.X, p.Normal.Y, p.Normal.Z, p.Offset}
			}
			ub = appendFloats(ub, plane[:]...)
		}
	}
	// And each set's cap: its color as encoded, and its opacity, 0 for none.
	for set := range MaxClipSets {
		c := g.clipSets.caps[set].Color
		ub = appendFloats(ub, float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, float32(c.A)/255)
	}
	var zeroPick [pickParamsBytes]byte
	ub = append(ub, zeroPick[:]...)
	g.uniformScratch = ub
	if err = g.drawProcedural(dev, encoder); err != nil {
		return err
	}
	if err = g.drawExternal(encoder); err != nil {
		return err
	}
	if snapshot {
		if err = g.prepareSnapshot(dev, g.target.w, g.target.h); err != nil {
			return err
		}
	}
	if err = g.bindVolumes(dev); err != nil {
		return err
	}
	if err = g.prepareOutlines(dev, f, g.activeDraws); err != nil {
		return err
	}
	oitActive := hasOITWork(f, drawn)
	if err = g.prepareOIT(dev, f, drawn); err != nil {
		return err
	}
	if g.shadowActive && (g.shadowTarget.texture == nil || g.shadowTarget.size != size || len(g.shadowTarget.faces) != len(views)) {
		g.shadowTarget.release()
		g.shadowTarget, err = g.makeShadowTarget(dev, size, len(views))
		if err != nil {
			return err
		}
	}
	if err = g.uploadIdentity(dev); err != nil {
		return err
	}
	if g.plan.points > 0 {
		if err = g.initSort(dev); err != nil {
			return err
		}
		if err = g.sort.ensure(dev, g.plan.points, len(g.plan.slots)); err != nil {
			return err
		}
	}
	if g.measureTimings {
		g.lastTimings.plan = time.Since(stageStart)
		stageStart = time.Now()
	}
	if err = g.prepareGeometry(dev, f, g.activeDraws, drawn); err != nil {
		return err
	}
	if err = g.prepareHooks(dev, f, g.activeDraws); err != nil {
		return err
	}
	if err = g.prepareCreases(dev, f); err != nil {
		return err
	}
	if err = g.skinGeometry(dev, encoder, f, g.activeDraws); err != nil {
		return err
	}
	g.releaseUploadedCPU(f, g.activeDraws)
	if err = g.clampGPUBoxes(encoder); err != nil {
		return err
	}
	if err = g.clampGPUPoints(encoder); err != nil {
		return err
	}
	if err = g.encodeSort(dev, encoder, f, &g.plan, &g.lod); err != nil {
		return err
	}
	if err = g.uploadLines(dev, f); err != nil {
		return err
	}
	if err = g.uploadUI(dev, f); err != nil {
		return err
	}
	// The uniform is assembled above by appending, field after field in the
	// order of the shader's Uniforms struct; a field added to one and not the
	// other is caught here rather than drawn.
	if len(ub) != uniformSize {
		return fmt.Errorf("nt3d: scene uniform is %d bytes, the shader's is %d", len(ub), uniformSize)
	}
	if err = dev.Queue().WriteBuffer(g.uniform, 0, ub); err != nil {
		return err
	}
	if g.measureTimings {
		g.lastTimings.geometry = time.Since(stageStart)
		stageStart = time.Now()
	}
	// The scene draws into the scene target, which a resolve pass
	// averages down and encodes. Pixel sizes stay the frame's, through
	// the uniform viewport, so points and lines keep their size when
	// supersampled.
	err = g.renderScene(dev, encoder, f, target, func(color, depth *wgpu.TextureView) error {
		var ps *gpuPostShared
		var ao *wgpu.TextureView
		if f.PostProcess.SSAO.on() {
			var err error
			ps, err = g.postShared(dev)
			if err != nil {
				return err
			}
			if err = g.ensurePostUniforms(dev, ps); err != nil {
				return err
			}
			ao = ps.whiteV
		}
		// Shadow passes also bind the lighting group. Select the neutral
		// input before recording either shadows or the opaque prepass.
		if err := g.bindLightingAO(dev, ao, false); err != nil {
			return err
		}
		if g.shadowActive {
			if err := g.drawShadow(f, encoder); err != nil {
				return err
			}
		}
		if ps != nil {
			// Reuse the opaque draw paths so alpha tests, skinning, and
			// custom displacement agree exactly with the beauty pass.
			if err := g.drawScene(f, false, false, target.Load, true, encoder, color, depth); err != nil {
				return err
			}
			ao, err := g.encodeSSAO(dev, encoder, ps, f, supersampleFactor(f), g.target.samples > 1)
			if err != nil {
				return err
			}
			if err = g.bindLightingAO(dev, ao, true); err != nil {
				return err
			}
		}
		return g.drawScene(f, snapshot, oitActive, target.Load, false, encoder, color, depth)
	})
	if err == nil && !g.warming {
		g.lastStats = f.statsWithDrawn(drawn, &g.statsScratch, true, g.lod.drawn)
	}
	if g.measureTimings {
		g.lastTimings.passes = time.Since(stageStart)
	}
	return err
}

// background is the frame's background in the scene target's color space.
func background(f Frame, load bool) gputypes.Color {
	c := [3]float64{float64(f.Background.R) / 255, float64(f.Background.G) / 255, float64(f.Background.B) / 255}
	if f.Linear {
		for i := range c {
			c[i] = decodeSRGB(c[i])
		}
	}
	if load {
		a := float64(f.Background.A) / 255
		return gputypes.Color{R: c[0] * a, G: c[1] * a, B: c[2] * a, A: a}
	}
	return gputypes.Color{R: c[0], G: c[1], B: c[2], A: 1}
}

// setScenePipeline binds lighting after selecting the pipeline. Vulkan needs
// the current pipeline layout to bind descriptor sets; changing group 0's
// layout can also invalidate group 1, so restore lighting on every switch.
func (g *gpuRenderer) setScenePipeline(pass *wgpu.RenderPassEncoder, pipeline *wgpu.RenderPipeline) {
	pass.SetPipeline(pipeline)
	lighting := g.noShadow.bind
	if g.shadowActive {
		lighting = g.shadowTarget.bind
	}
	pass.SetBindGroup(1, lighting, nil)
}

// drawScene records the scene's pass into a color and depth target.
func (g *gpuRenderer) drawScene(f Frame, snapshot, oitActive, load, prepass bool, encoder *wgpu.CommandEncoder, color, depth *wgpu.TextureView) error {
	{
		colorAtt := wgpu.RenderPassColorAttachment{View: color, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore, ClearValue: background(f, load)}
		if g.target.samples > 1 {
			colorAtt.View = g.target.msaaColorView
			colorAtt.ResolveTarget = color
		}
		pass, err := g.beginRenderPass(encoder, &wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{colorAtt}, DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: depth, DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1, StencilReadOnly: true}}, gpuStageScene)
		if err != nil {
			return err
		}
		if f.Environment != nil && !prepass {
			g.setScenePipeline(pass, g.environmentPipeline)
			pass.SetBindGroup(0, g.environmentBind, nil)
			pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		}
		// Draws hold the drawn instances: hidden and culled nodes keep their
		// buffers but are not drawn. Meshes draw each run of instances at once;
		// other primitives belong to unshared geometry, one instance each.
		// Transparent triangles wait for everything opaque.
		for _, i := range slotDrawOrder {
			if prepass && i == slotDynamic {
				continue
			}
			if prepass && i == slotUI {
				break
			}
			if i == slotUI {
				for _, d := range g.draws {
					fd := &f.Draws[d.index]
					if fd.state.cameraOccluded {
						continue
					}
					if !fd.transparent() && !fd.holdout() {
						g.drawOutline(pass, f, d)
					}
					g.drawCap(pass, f, d)
				}
				for _, d := range g.draws {
					fd := &f.Draws[d.index]
					if fd.state.cameraOccluded {
						continue
					}
					if !fd.transparent() && !fd.transmitting() && !fd.holdout() {
						g.drawCrease(pass, f, d)
					}
				}
				for _, d := range g.draws {
					if f.Draws[d.index].state.cameraOccluded {
						continue
					}
					if d.geom.batches[slotDrop].count > 0 {
						g.setScenePipeline(pass, g.dropScenePipeline())
						pass.SetBindGroup(0, d.set.binds[slotDrop], nil)
						pass.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: d.count})
					}
				}
				// Freeze opaque color/depth, then transmit from that immutable snapshot.
				if snapshot {
					if err := pass.End(); err != nil {
						return err
					}
					if err = g.captureScene(encoder); err != nil {
						return err
					}
					pass, err = g.resumeScene(encoder, color, depth)
					if err != nil {
						return err
					}
					transmitted := false
					for _, d := range g.draws {
						fd := &f.Draws[d.index]
						geom := &fd.Geometry
						if fd.state.cameraOccluded || !fd.transmitting() {
							continue
						}
						transmitted = true
						double := geom.Material.doubleSided()
						if mapped(*geom) {
							if d.geom.batches[slotTextured].count > 0 {
								texPipe, hookKind := pipeTexture, hookPipeOpaque
								if double {
									texPipe, hookKind = pipeTextureDouble, hookPipeOpaqueDouble
								}
								g.setHookOrTexturedPipeline(pass, geom, texPipe, hookKind)
								g.drawTextured(pass, f, d)
							}
						} else if b := d.geom.batches[slotMesh]; b.count > 0 {
							g.setScenePipeline(pass, g.meshScenePipeline(double))
							pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
							g.drawMeshSpansGPU(pass, fd, d, b.count, 0)
						}
					}
					if transmitted {
						for _, d := range g.draws {
							fd := &f.Draws[d.index]
							if !fd.state.cameraOccluded && fd.transmitting() {
								g.drawCrease(pass, f, d)
							}
						}
						if err := pass.End(); err != nil {
							return err
						}
						// Particles see the transmissive surface depth as well as opaque geometry.
						if err = g.captureScene(encoder); err != nil {
							return err
						}
						pass, err = g.resumeScene(encoder, color, depth)
						if err != nil {
							return err
						}
					}
				}
				if oitActive {
					if err := pass.End(); err != nil {
						return err
					}
					if err = g.encodeOITPass(f, encoder, depth); err != nil {
						return err
					}
					pass, err = g.resumeScene(encoder, color, depth)
					if err != nil {
						return err
					}
					g.drawOITComposite(pass)
				}
				// Then blend them, far to near in depth slices: each slice's
				// transparent meshes and additive points, then its run of every
				// alpha geometry's sorted points, for the slices its bounds span.
				g.resolveSortedRuns(f)
				var last *wgpu.RenderPipeline
				for slice := range blendSlices {
					if len(g.plan.bySlice[slice]) > 0 {
						for _, index := range g.plan.bySlice[slice] {
							if di, ok := g.blendDraw[index]; ok {
								g.drawBlended(pass, f, g.draws[di])
							} else if v := g.volumeDraw(index); v != nil {
								g.drawVolume(pass, v)
							}
						}
						last = nil
					}
					for slot := range g.sortedRuns {
						if span, ok := g.plan.runSlices(slot); ok && slice >= span[0] && slice <= span[1] {
							last = g.drawSortedRun(pass, g.sortedRuns[slot], slice, slot, last)
						}
					}
				}
				for _, index := range g.plan.onTop {
					if di, ok := g.blendDraw[index]; ok {
						g.drawBlended(pass, f, g.draws[di])
					}
				}
				for _, d := range g.draws {
					fd := &f.Draws[d.index]
					if !fd.state.cameraOccluded && fd.holdout() {
						g.drawOutline(pass, f, d)
					}
				}
				for _, d := range g.draws {
					fd := &f.Draws[d.index]
					if !fd.state.cameraOccluded && fd.holdout() {
						g.drawCrease(pass, f, d)
					}
				}
			}
			if i == slotUI || i == slotDynamic {
				if i == slotUI && f.PostProcess.on() {
					continue
				}
				g.drawBatch(pass, i, g.batches[i], g.batches[i].bind)
				continue
			}
			// Each geometry's opaque primitives, geometry by geometry in the
			// frame's order; see geometrySlots.
			var curPipe *wgpu.RenderPipeline
			setPipe := func(p *wgpu.RenderPipeline) {
				if p != curPipe {
					g.setScenePipeline(pass, p)
					curPipe = p
				}
			}
			for _, d := range g.draws {
				fd := &f.Draws[d.index]
				if fd.state.cameraOccluded {
					continue
				}
				geom := &fd.Geometry
				for _, i := range geometrySlots {
					if i == slotPoint && d.set.gpuPoints != nil && !fd.blendedPoints() {
						g.drawGPUPoints(pass, f, d, false)
						curPipe = nil
						continue
					}
					if i == slotBox && d.set.gpuBoxes != nil {
						g.drawGPUBoxes(pass, d)
						curPipe = nil
						continue
					}
					if i == slotBox && mapped(*geom) && !fd.transparent() && !fd.transmitting() && d.geom.batches[slotTextured].count > 0 {
						double := geom.Material.doubleSided()
						cutout := geom.Material != nil && geom.Material.cutout()
						var pipe *wgpu.RenderPipeline
						if hasShaderHook(*geom) {
							kind := hookPipeOpaque
							switch {
							case cutout && double:
								kind = hookPipeCutoutDouble
							case cutout:
								kind = hookPipeCutout
							case double:
								kind = hookPipeOpaqueDouble
							}
							pipe = g.hookPipelineFor(geom, kind)
						}
						if pipe == nil {
							basePipe := pipeTexture
							switch {
							case cutout && double:
								basePipe = pipeCutoutDouble
							case cutout:
								basePipe = pipeCutout
							case double:
								basePipe = pipeTextureDouble
							}
							pipe = g.scenePipeline(texturedScenePipe(basePipe, geom.Material))
						}
						setPipe(pipe)
						g.drawTextured(pass, f, d)
					}
					b := d.geom.batches[i]
					switch {
					case b.count == 0 || i == slotMesh && (mapped(*geom) || fd.transparent() || fd.transmitting()) || i == slotPoint && fd.blendedPoints():
					case i == slotPoint && geom.PointStyle.Texture != nil:
						g.drawSprite(pass, f, d)
						curPipe = nil
					case i == slotMesh:
						double := geom.Material.doubleSided()
						var pipe *wgpu.RenderPipeline
						if fd.holdout() {
							pipe = g.holdoutScenePipeline(double)
						} else {
							pipe = g.meshScenePipeline(double)
						}
						setPipe(pipe)
						pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
						g.drawMeshSpansGPU(pass, fd, d, b.count, 0)
					default:
						g.drawBatch(pass, i, b, d.set.binds[i])
						curPipe = nil
					}
				}
			}
		}
		return pass.End()
	}
}

// drawBlended draws a transparent mesh, its outline then back faces then
// front faces, or additive points, unsorted. Under order-independent
// transparency the mesh is drawn by that pass, and only the points here.
func (g *gpuRenderer) drawBlended(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	if fd.transparent() && !f.OIT {
		g.drawOutline(pass, f, d)
		for side := range 2 {
			if mapped(*geom) {
				if d.geom.batches[slotTextured].count > 0 {
					kind := hookPipeBlendBack
					if side == 1 {
						kind = hookPipeBlendFront
					}
					g.setHookOrTexturedPipeline(pass, geom, pipeTextureBlend+scenePipe(side), kind)
					g.drawTextured(pass, f, d)
				}
			} else if b := d.geom.batches[slotMesh]; b.count > 0 {
				g.setScenePipeline(pass, g.blendPipeline(side))
				pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
				g.drawMeshSpansGPU(pass, fd, d, b.count, 0)
			}
		}
		g.drawCrease(pass, f, d)
	}
	if fd.blendedPoints() && geom.PointStyle.Blend == AdditiveBlend {
		if d.set.gpuPoints != nil {
			g.drawGPUPoints(pass, f, d, true)
			return
		}
		if d.geom.batches[slotPoint].count > 0 {
			if geom.PointStyle.Texture != nil {
				g.drawSprite(pass, f, d)
				return
			}
			g.setScenePipeline(pass, g.pointBlendPipeline(1, int(geom.PointStyle.Shape)))
			pass.SetBindGroup(0, d.set.binds[slotPoint], noRunOffset)
			pass.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: d.geom.batches[slotPoint].count})
		}
	}
}

// sortedRun is an alpha point geometry's draw resolved for the slice loop:
// its pipeline and, for sprites, texture bind group. A run with no pipeline
// has no points.
type sortedRun struct {
	d        gpuDraw
	pipeline *wgpu.RenderPipeline
	texture  *wgpu.BindGroup
	bind     *wgpu.BindGroup // the points' bind group: the draw's own, or the shared slot's resolved splats
}

// resolveSortedRuns resolves each of the plan's alpha slots once, and the
// dynamic offset of each of its runs. The offsets live in a table, one
// element per draw, since some backends hold the slice a draw is given
// until the pass is encoded.
func (g *gpuRenderer) resolveSortedRuns(f Frame) {
	g.sortedRuns = g.sortedRuns[:0]
	for _, index := range g.plan.slots {
		d := g.draws[g.blendDraw[index]]
		run := sortedRun{d: d, bind: d.set.binds[slotPoint]}
		if slot := len(g.sortedRuns); g.plan.sharing(slot) {
			// The clouds of the shared slot are drawn as one, from their
			// resolved splats, by the slot they share; the rest have no run.
			if slot == g.plan.shared && g.sort.splatBind != nil {
				run.pipeline, run.bind = g.pointBlendPipeline(0, resolvedSplats), g.sort.splatBind
			}
		} else if d.geom.batches[slotPoint].count > 0 {
			style := f.Draws[d.index].Geometry.PointStyle
			if style.Texture != nil {
				run.pipeline = g.spriteScenePipeline(int(style.Blend))
				run.texture = g.spriteBind(textureKey{src: style.Texture, aniso: f.anisotropy()})
			} else {
				run.pipeline = g.pointBlendPipeline(0, int(style.Shape))
			}
		}
		g.sortedRuns = append(g.sortedRuns, run)
	}
	g.runOffsets = g.runOffsets[:0]
	for slice := range blendSlices {
		for slot := range g.sortedRuns {
			g.runOffsets = append(g.runOffsets, g.sort.runOffset(slice, slot))
		}
	}
}

// drawSortedRun draws a slot's run of the sorted points in a slice, as many
// as the sort counted there. It sets the pipeline only when it is not last,
// the pipeline of the draw before, and returns the pipeline now set.
func (g *gpuRenderer) drawSortedRun(pass *wgpu.RenderPassEncoder, run sortedRun, slice, slot int, last *wgpu.RenderPipeline) *wgpu.RenderPipeline {
	if run.pipeline == nil {
		return last
	}
	if run.pipeline != last {
		g.setScenePipeline(pass, run.pipeline)
	}
	i := slice*len(g.sortedRuns) + slot
	pass.SetBindGroup(0, run.bind, g.runOffsets[i:i+1:i+1])
	if run.texture != nil {
		pass.SetBindGroup(2, run.texture, nil)
	}
	pass.DrawIndirect(g.sort.args, g.sort.argsOffset(slice, slot))
	return run.pipeline
}

func (g *gpuRenderer) multisample() gputypes.MultisampleState {
	if g.sampleIdx > 0 {
		return multisampleState(4)
	}
	return gputypes.DefaultMultisampleState()
}

func (g *gpuRenderer) currentPipelineSet() scenePipelineSet {
	return scenePipelineSet{
		pipelines:                  g.pipelines,
		meshDoublePipeline:         g.meshDoublePipeline,
		holdoutPipeline:            g.holdoutPipeline,
		holdoutDoublePipeline:      g.holdoutDoublePipeline,
		blendPipelines:             g.blendPipelines,
		pointBlends:                g.pointBlends,
		dropPipeline:               g.dropPipeline,
		outlinePipelines:           g.outlinePipelines,
		texturePipeline:            g.texturePipeline,
		textureDoublePipeline:      g.textureDoublePipeline,
		cutoutPipeline:             g.cutoutPipeline,
		cutoutDoublePipeline:       g.cutoutDoublePipeline,
		textureBlends:              g.textureBlends,
		arrayTexturePipeline:       g.arrayTexturePipeline,
		arrayTextureDoublePipeline: g.arrayTextureDoublePipeline,
		arrayCutoutPipeline:        g.arrayCutoutPipeline,
		arrayCutoutDoublePipeline:  g.arrayCutoutDoublePipeline,
		arrayTextureBlends:         g.arrayTextureBlends,
		spritePipelines:            g.spritePipelines,
		gpuPointIndexedPipeline:    g.gpuPointIndexedPipe,
		gpuPointAddIndexed:         g.gpuPointAddIndexed,
		environmentPipeline:        g.environmentPipeline,
	}
}

func (g *gpuRenderer) applyPipelineSet(ps scenePipelineSet) {
	g.pipelines = ps.pipelines
	g.meshDoublePipeline = ps.meshDoublePipeline
	g.holdoutPipeline = ps.holdoutPipeline
	g.holdoutDoublePipeline = ps.holdoutDoublePipeline
	g.blendPipelines = ps.blendPipelines
	g.pointBlends = ps.pointBlends
	g.dropPipeline = ps.dropPipeline
	g.outlinePipelines = ps.outlinePipelines
	g.texturePipeline = ps.texturePipeline
	g.textureDoublePipeline = ps.textureDoublePipeline
	g.cutoutPipeline = ps.cutoutPipeline
	g.cutoutDoublePipeline = ps.cutoutDoublePipeline
	g.textureBlends = ps.textureBlends
	g.arrayTexturePipeline = ps.arrayTexturePipeline
	g.arrayTextureDoublePipeline = ps.arrayTextureDoublePipeline
	g.arrayCutoutPipeline = ps.arrayCutoutPipeline
	g.arrayCutoutDoublePipeline = ps.arrayCutoutDoublePipeline
	g.arrayTextureBlends = ps.arrayTextureBlends
	g.spritePipelines = ps.spritePipelines
	g.gpuPointIndexedPipe = ps.gpuPointIndexedPipeline
	g.gpuPointAddIndexed = ps.gpuPointAddIndexed
	g.environmentPipeline = ps.environmentPipeline
}

func (g *gpuRenderer) activateSampleCount(msaa bool) {
	g.msaaSets[g.sampleIdx] = g.currentPipelineSet()
	idx := 0
	if msaa {
		idx = 1
	}
	g.shared.mu.Lock()
	g.msaaSets[idx] = g.shared.msaaSets[idx]
	g.shared.mu.Unlock()
	g.sampleIdx = idx
	g.applyPipelineSet(g.msaaSets[idx])
}

// holdoutPipelineMS draws a depth-only occluder with zero-alpha blending so
// browsers that drop zero color write masks still leave color untouched.
func holdoutPipelineMS(dev *wgpu.Device, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, cull gputypes.CullMode, ms gputypes.MultisampleState) (*wgpu.RenderPipeline, error) {
	blend := gputypes.BlendStateAlpha()
	label := "holdout mesh"
	if cull == gputypes.CullModeNone {
		label = "double-sided holdout mesh"
	}
	return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label: label, Layout: layout,
		Vertex:       wgpu.VertexState{Module: shader, EntryPoint: "vs_holdout"},
		Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull},
		DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
		Multisample:  ms,
		Fragment:     &wgpu.FragmentState{Module: shader, EntryPoint: "fs_holdout", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, Blend: &blend, WriteMask: gputypes.ColorWriteMaskAll}}},
	})
}

// blendPipelineMS draws a transparent mesh's back faces (side 0) or front faces
// (side 1), blending by alpha, depth tested without writing depth.
func blendPipelineMS(dev *wgpu.Device, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string, side int, ms gputypes.MultisampleState) (*wgpu.RenderPipeline, error) {
	cull := gputypes.CullModeFront
	switch side {
	case 1:
		cull = gputypes.CullModeBack
	case 2:
		cull = gputypes.CullModeNone
	}
	blend := gputypes.BlendStateAlpha()
	return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: "transparent " + vertex, Layout: layout, Vertex: wgpu.VertexState{Module: shader, EntryPoint: vertex}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: false, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, Blend: &blend, WriteMask: gputypes.ColorWriteMaskAll}}}})
}

// pointPipelineMS draws blended points, depth tested without writing depth:
// over what is behind by alpha, or added to it.
func pointPipelineMS(dev *wgpu.Device, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string, additive bool, ms gputypes.MultisampleState) (*wgpu.RenderPipeline, error) {
	blend := gputypes.BlendStateAlpha()
	if additive {
		blend.Color = gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorSrcAlpha, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd}
		blend.Alpha = gputypes.BlendComponent{SrcFactor: gputypes.BlendFactorZero, DstFactor: gputypes.BlendFactorOne, Operation: gputypes.BlendOperationAdd}
	}
	return dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Label: fragment, Layout: layout, Vertex: wgpu.VertexState{Module: shader, EntryPoint: vertex}, Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone}, DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: false, DepthCompare: gputypes.CompareFunctionLessEqual}, Multisample: ms, Fragment: &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, Blend: &blend, WriteMask: gputypes.ColorWriteMaskAll}}}})
}

func (g *gpuRenderer) beginRenderPass(enc *wgpu.CommandEncoder, desc *wgpu.RenderPassDescriptor, stage gpuTimingStage) (*wgpu.RenderPassEncoder, error) {
	return g.gpuTimer.beginRenderPass(enc, desc, stage)
}

func (g *gpuRenderer) beginComputePass(enc *wgpu.CommandEncoder, desc *wgpu.ComputePassDescriptor, stage gpuTimingStage) (*wgpu.ComputePassEncoder, error) {
	return g.gpuTimer.beginComputePass(enc, desc, stage)
}

func (g *gpuRenderer) releaseUploadedCPU(f Frame, activeDraws []int) {
	if g.shared == nil || !g.shared.releaseCPU.Load() {
		return
	}
	aniso := f.anisotropy()
	var keyBuf [7]textureKey
	releaseItem := func(node *gpuGeometry, geom *Geometry, st *geometryState) {
		var flowMap *Texture
		if geom.Material != nil && geom.Material.Normal.Flow.Map != nil {
			flowMap = geom.Material.Normal.Flow.Map.texture
		}
		keys, _, _, _ := drawTextureKeys(&keyBuf, geom, st, aniso)
		for _, tk := range keys {
			if tk.src != nil && tk.src != flowMap {
				tk.src.releaseCPU(g.shared)
			}
		}
		// A crease rebuild rereads the vertices of a displaced mesh. GPU
		// displacement that is not creased does not, and a posed mesh is
		// kept by the test above. Static creased meshes keep their CPU copy
		// until their static crease edges have been uploaded.
		if st.posed == nil && st.cpu != nil && geom.Displacement == nil {
			if geom.hasOutline() && geom.Outline.Crease > 0 && st.indexCount(geom) >= 3 {
				if node == nil || node.lookupCrease(g.shared, staticCreaseKey(geom, st)) == nil {
					return
				}
			}
			st.cpu.release(g.shared)
		}
	}
	for _, di := range activeDraws {
		d := &f.Draws[di]
		var node *gpuGeometry
		if di < len(g.nodes) {
			node = g.nodes[di]
		}
		releaseItem(node, &d.Geometry, &d.state)
	}
	if g.warming {
		for idx := range f.extraUploads {
			ex := &f.extraUploads[idx]
			releaseItem(g.geometries[ex.key], &ex.geom, &ex.state)
		}
	}
}

func (g *gpuRenderer) releaseResources() {
	for i, t := range g.probeTextures {
		if t != nil {
			t.release()
			g.probeTextures[i] = nil
		}
	}
	g.reflection.release()
	if g.environmentTexture != nil {
		g.environmentTexture.release()
		g.environmentTexture = nil
	}
	g.environmentSource = nil
	for bk, b := range g.hookBinds {
		b.Release()
		delete(g.hookBinds, bk)
	}
	for uk, ubuf := range g.hookUniforms {
		ubuf.Release()
		delete(g.hookUniforms, uk)
	}
	for mk, b := range g.materialBinds {
		b.Release()
		delete(g.materialBinds, mk)
	}
	for id, buf := range g.layerBuffers {
		buf.Release()
		delete(g.layerBuffers, id)
	}
	for src, t := range g.procedural {
		g.releaseProcedural(t)
		delete(g.procedural, src)
	}
	for src, t := range g.textures {
		t.release()
		delete(g.textures, src)
	}
	g.gpuMipScratch.release()
	g.releaseExternals()
	g.releaseGPUPointClamp()
	g.releaseGPUBoxClamp()
	if g.environmentBind != nil {
		g.environmentBind.Release()
		g.environmentBind = nil
	}
	for key, node := range g.geometries {
		node.release(g.shared)
		delete(g.geometries, key)
	}
	g.nodes, g.activeGeomNodes, g.prevGeomNodes = nil, nil, nil
	g.texRetireSeq, g.geomRetireSeq, g.sceneLiveSeen = nil, nil, nil
	g.uploadSeenGroups, g.uploadWantSets, g.uploadCountedTex, g.uploadCountGeom = nil, nil, nil, nil
	// The last frame's draws and runs point at the sets just released.
	g.draws, g.blendDraw, g.sortedRuns = nil, nil, nil
	for i, b := range g.batches {
		if b.bind != nil {
			b.bind.Release()
		}
		if b.buffer != nil {
			b.buffer.Release()
		}
		g.batches[i] = gpuBatch{}
	}
	if g.transforms != nil {
		g.transforms.Release()
		g.transforms = nil
	}
	if g.uniform != nil {
		g.uniform.Release()
		g.uniform = nil
	}
	g.noShadow.release()
	g.shadowTarget.release()
	g.releaseVolumes()
	g.screen.release()
	g.oit.release()
	g.lightingAO = nil
	g.releaseAOPrepassBinds()
	g.post.release()
	g.depthPick.release()
	if g.shared == nil {
		return // Never set up, or released already: nothing of the device's is held.
	}
	g.sort.releaseBuffers()
	g.target.releaseView()
	g.msaaSets = [2]scenePipelineSet{}
	g.sampleIdx = 0
	g.applyPipelineSet(scenePipelineSet{})
	g.environmentUniform = nil
	g.skinPipeline = nil
	g.skinLayout = nil
	g.spriteLayout = nil
	g.textureLayout = nil
	g.arrayTextureLayout = nil
	g.arrayMaterialBindLayout = nil
	g.arrayShader = nil
	g.arrayHookLayout = nil
	g.hookLayout = nil
	g.hookBindLayout = nil
	g.spriteBindLayout = nil
	g.materialBindLayout = nil
	g.procDownPipes = [2]*wgpu.RenderPipeline{}
	g.procDownGroup = nil
	g.zeros = nil
	g.zeroRun = nil
	g.pointLayout = nil
	g.pointBindLayout = nil
	g.layout = nil
	g.bindLayout = nil
	g.shadowPipelines = [18]*wgpu.RenderPipeline{}
	g.shadowLayout = nil
	g.shader = nil
	g.shared.release()
	g.shared = nil
}

// Close releases all WebGPU pipelines, buffers, and textures owned by g.
func (g *gpuRenderer) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	if g.r == nil {
		return nil
	}
	_ = g.r.Do(func(*wgpu.Device) error {
		g.releaseResources()
		return nil
	})
	err := g.r.Close()
	g.r = nil
	return err
}

// Dynamic world-space decorations always use an identity transform.
func (g *gpuRenderer) uploadIdentity(dev *wgpu.Device) error {
	if g.transforms != nil {
		return nil
	}
	var err error
	g.transforms, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: instanceRecordSize, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if err = writeTransform(dev, g.transforms, nt3dmath.Identity(), true, nil); err != nil {
		g.transforms.Release()
		g.transforms = nil
	}
	return err
}

func (g *gpuRenderer) drawMeshSpansGPU(pass *wgpu.RenderPassEncoder, fd *Draw, d gpuDraw, totalCount, firstOffset uint32) {
	if !fd.state.hasVisSpans {
		pass.Draw(gputypes.DrawArgs{VertexCount: totalCount, InstanceCount: d.count, FirstVertex: firstOffset})
		return
	}
	for _, sp := range fd.state.visSpans {
		pass.Draw(gputypes.DrawArgs{
			VertexCount:   sp.triCount * 3,
			InstanceCount: d.count,
			FirstVertex:   firstOffset + sp.firstTri*3,
		})
	}
}

// drawTextured draws a run's textured triangles with the pipeline set.
func (g *gpuRenderer) drawTextured(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	pass.SetBindGroup(0, d.set.binds[slotTextured], nil)
	matBind := d.matBind
	if matBind == nil {
		matBind = g.materialBinds[g.materialKey(geom.Material, f.anisotropy())]
	}
	pass.SetBindGroup(2, matBind, nil)
	if hasShaderHook(*geom) {
		if bind := g.hookBindFor(geom, f.anisotropy()); bind != nil {
			pass.SetBindGroup(3, bind, nil)
		}
	}
	g.drawMeshSpansGPU(pass, fd, d, d.geom.batches[slotTextured].count, 0)
}

// The high four vertex bits select a shadow face. Ordinary draws use zero.
// Shadow passes deliberately draw the full mesh (ignoring fd.state.visSpans) so
// camera-hidden clusters inside a partly occluded merged draw still cast shadows
// onto visible receivers, matching software buildShadowFace.
func (g *gpuRenderer) drawTexturedOffset(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw, first uint32) {
	geom := &f.Draws[d.index].Geometry
	pass.SetBindGroup(0, d.set.binds[slotTextured], nil)
	matBind := d.matBind
	if matBind == nil {
		matBind = g.materialBinds[g.materialKey(geom.Material, f.anisotropy())]
	}
	pass.SetBindGroup(2, matBind, nil)
	if hasShaderHook(*geom) {
		if bind := g.hookBindFor(geom, f.anisotropy()); bind != nil {
			pass.SetBindGroup(3, bind, nil)
		}
	}
	pass.Draw(gputypes.DrawArgs{VertexCount: d.geom.batches[slotTextured].count, InstanceCount: d.count, FirstVertex: first})
}

func (g *gpuRenderer) drawBatch(pass *wgpu.RenderPassEncoder, kind int, b gpuBatch, bind *wgpu.BindGroup) {
	if b.count == 0 {
		return
	}
	g.setScenePipeline(pass, g.slotPipeline(kind))
	if kind == slotPoint {
		pass.SetBindGroup(0, bind, noRunOffset) // Opaque points: the empty run.
	} else {
		pass.SetBindGroup(0, bind, nil)
	}
	v, n := b.count, uint32(1)
	switch kind {
	case 0:
		v, n = 6, b.count
	case 2:
		v, n = 36, b.count
	case 3, 5:
		v, n = 6, b.count/2
	case 6:
		v, n = 9, b.count
	}
	pass.Draw(gputypes.DrawArgs{VertexCount: v, InstanceCount: n})
}
