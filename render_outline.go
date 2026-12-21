// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// Crease pipeline slots follow the five hull kinds (0..4).
const (
	creasePipeline         = 5
	creaseCutoutPipeline   = 6
	creaseBlendPipeline    = 7
	creaseBlendMapPipeline = 8
	// The caps of cut meshes (ClipCap): their back faces, plain and mapped.
	capPipeline    = 9
	capMapPipeline = 10
)

func layeredOutlineSlot(kind int, m *Material) int {
	if !m.layered() {
		return kind
	}
	switch kind {
	case 2:
		return 11
	case 3:
		return 12
	case 4:
		return 13
	case creaseCutoutPipeline:
		return 14
	case creaseBlendMapPipeline:
		return 15
	case capMapPipeline:
		return 16
	case creasePipeline:
		return 17
	default:
		return kind
	}
}

func creasePipelineKindDraw(d *Draw) int {
	g := &d.Geometry
	if d.transparent() {
		if mapped(*g) {
			return creaseBlendMapPipeline
		}
		return creaseBlendPipeline
	}
	if mapped(*g) && g.Material != nil && g.Material.cutout() {
		return creaseCutoutPipeline
	}
	return creasePipeline
}

func creaseNeedsMaterialBindDraw(d *Draw) bool {
	g := &d.Geometry
	if hasShaderHook(*g) || g.Material.layered() {
		return true
	}
	if !mapped(*g) {
		return false
	}
	return d.transparent() || (g.Material != nil && g.Material.cutout())
}

// Lazily create only the hull and crease pipelines needed by this frame. All
// reuse the surface buffers, instance transforms, texture bindings, and skin
// compute pass.
func (g *gpuRenderer) prepareOutlines(dev *wgpu.Device, f Frame, activeDraws []int) error {
	for _, i := range activeDraws {
		d := &f.Draws[i]
		if !g.warming && d.state.cameraOccluded {
			continue
		}
		geom := &d.Geometry
		if d.capped() {
			kind := capPipeline
			if mapped(*geom) {
				kind = capMapPipeline
			}
			if err := g.prepareOutline(dev, geom, kind); err != nil {
				return err
			}
		}
		if !geom.hasOutline() || d.indexCount() == 0 {
			continue
		}
		if (f.OIT && d.transparent()) || hasShaderHook(*geom) {
			continue
		}
		if err := g.prepareOutline(dev, geom, outlinePipelineKindDraw(d)); err != nil {
			return err
		}
		if d.creased() {
			if err := g.prepareOutline(dev, geom, creasePipelineKindDraw(d)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *gpuRenderer) prepareOutline(dev *wgpu.Device, geom *Geometry, baseKind int) error {
	kind := layeredOutlineSlot(baseKind, geom.Material)
	if g.outlinePipelines[kind] != nil {
		return nil
	}
	needsTexLayout := baseKind == 2 || baseKind == 3 || baseKind == 4 || baseKind == creaseCutoutPipeline || baseKind == creaseBlendMapPipeline || baseKind == capMapPipeline
	isLayered := kind != baseKind
	if isLayered {
		if g.arrayTextureLayout == nil || g.arrayShader == nil {
			if err := g.ensureArrayTexturePipelines(dev); err != nil {
				return err
			}
		}
	} else if needsTexLayout && g.textureLayout == nil {
		if err := g.ensureTexturePipelines(dev); err != nil {
			return err
		}
	}
	idx := g.sampleIdx
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if p := g.shared.msaaSets[idx].outlinePipelines[kind]; p != nil {
		g.outlinePipelines[kind] = p
		g.msaaSets[idx].outlinePipelines[kind] = p
		return nil
	}
	texLayout, shader := g.textureLayout, g.shader
	if isLayered {
		texLayout, shader = g.arrayTextureLayout, g.arrayShader
	}
	layout, vertex, fragment := g.layout, "vs_outline", "fs_main"
	cull := gputypes.CullModeFront
	blendSide := 0
	switch baseKind {
	case 2:
		layout, vertex = texLayout, "vs_outline_map"
	case 3:
		layout, vertex, fragment = texLayout, "vs_outline_map", "fs_outline_cutout"
	case 4:
		layout, vertex, fragment = texLayout, "vs_outline_map", "fs_outline_blend"
	case creasePipeline:
		vertex, cull = "vs_crease", gputypes.CullModeNone
		if isLayered {
			layout = texLayout
		}
	case creaseCutoutPipeline:
		layout, vertex, fragment, cull = texLayout, "vs_crease", "fs_outline_cutout", gputypes.CullModeNone
	case creaseBlendPipeline:
		vertex, cull, blendSide = "vs_crease", gputypes.CullModeNone, 2
	case creaseBlendMapPipeline:
		layout, vertex, fragment, cull, blendSide = texLayout, "vs_crease", "fs_outline_blend", gputypes.CullModeNone, 2
	case capPipeline:
		vertex, fragment = "vs_mesh_back", "fs_cap"
	case capMapPipeline:
		layout, vertex, fragment = texLayout, "vs_texture_back", "fs_cap"
	}
	isBlended := baseKind == 1 || baseKind == 4 || baseKind == creaseBlendPipeline || baseKind == creaseBlendMapPipeline
	ms := g.multisample()
	var err error
	if isBlended {
		g.outlinePipelines[kind], err = blendPipelineMS(dev, layout, shader, vertex, fragment, blendSide, ms)
	} else {
		label := "outline hull"
		if baseKind >= creasePipeline {
			label = "crease lines"
		}
		if baseKind >= capPipeline {
			label = "clip cap"
		}
		g.outlinePipelines[kind], err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
			Label: label, Layout: layout, Vertex: wgpu.VertexState{Module: shader, EntryPoint: vertex},
			Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull},
			DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
			Multisample:  ms,
			Fragment:     &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
		})
	}
	if err != nil {
		return err
	}
	g.msaaSets[idx].outlinePipelines[kind] = g.outlinePipelines[kind]
	g.shared.msaaSets[idx].outlinePipelines[kind] = g.outlinePipelines[kind]
	return nil
}

// maxCreaseAngles is how many crease uploads a mesh keeps before those no draw
// has used lately are released.
const maxCreaseAngles = 4

func creaseKeyForDraw(f Frame, d gpuDraw) (creaseUploadKey, uint64, creaseDisplaceState) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	var flags uint32
	if geom.Material != nil && geom.Material.Repeat {
		flags |= 1
	}
	displaceOnGPU := geom.Displacement != nil && (d.count > 1 || d.geom.used > 1)
	if displaceOnGPU {
		flags |= 2
	}
	var cutBits uint32
	if fd.transparent() {
		cutBits = 0xFFFFFFFF
	} else if geom.Material != nil && geom.Material.cutout() {
		cutBits = math.Float32bits(geom.Material.threshold())
	}
	var poseRev uint64
	if posed := fd.state.posed; posed != nil {
		poseRev = posed.revision
	}
	var disp creaseDisplaceState
	if geom.Displacement != nil && !displaceOnGPU {
		disp = creaseDisplaceState{
			active: true,
			ptr:    geom.Displacement,
			world:  fd.world(),
		}
	}
	return creaseUploadKey{
		angleBits: math.Float32bits(geom.Outline.Crease),
		cutBits:   cutBits,
		flags:     flags,
	}, poseRev, disp
}

func staticCreaseKey(geom *Geometry, st *geometryState) creaseUploadKey {
	var flags uint32
	if geom.Material != nil && geom.Material.Repeat {
		flags |= 1
	}
	var cutBits uint32
	if geom.Material != nil && geom.Material.blended() && st.indexCount(geom) > 0 {
		cutBits = 0xFFFFFFFF
	} else if geom.Material != nil && geom.Material.cutout() {
		cutBits = math.Float32bits(geom.Material.threshold())
	}
	return creaseUploadKey{
		angleBits: math.Float32bits(geom.Outline.Crease),
		cutBits:   cutBits,
		flags:     flags,
	}
}

func encodeCreaseSegmentData(geom *Geometry, st *geometryState, verts []Vertex, flags uint32) []byte {
	segments := creaseSegmentsWithLayers(verts, geom.Indices, geom.UV, geom.Layer, geom.Outline.Crease)
	isTrans := geom.Material != nil && geom.Material.blended() && st.indexCount(geom) > 0
	cutVal := float32(1)
	if !isTrans && geom.Material != nil && geom.Material.cutout() {
		cutVal = geom.Material.threshold()
	}
	flagFloat := float32(flags)
	data := make([]byte, 0, len(segments)*48)
	for _, v := range segments {
		alpha := cutVal
		if isTrans {
			alpha = v.opacity
		}
		data = appendFloats(data, v.pos.X, v.pos.Y, v.pos.Z, v.uv.U, v.normal.X, v.normal.Y, v.normal.Z, v.uv.V, alpha, flagFloat, 0, float32(v.layer))
	}
	return data
}

func (g *gpuRenderer) ensureStaticCrease(dev *wgpu.Device, node *gpuGeometry, geom *Geometry, st *geometryState) (int64, error) {
	key := staticCreaseKey(geom, st)
	c := node.lookupCrease(g.shared, key)
	var uploaded int64
	if c == nil {
		if len(geom.Indices) == 0 && st.cpuReleased() {
			return 0, ErrCPUReleased
		}
		data := encodeCreaseSegmentData(geom, st, geom.Vertices, key.flags)
		c = &gpuCrease{}
		if err := g.uploadData(dev, &c.batch, data, 48); err != nil {
			return 0, err
		}
		c.capacity = c.batch.size
		uploaded = int64(c.batch.size)
		if g.shared != nil && g.stagingUpload && uploaded > 0 {
			g.shared.stageUploadBytes.Add(uploaded)
		}
		node.storeStaticCrease(g.shared, key, c)
	}
	if c.batch.buffer != nil {
		for _, set := range node.sets {
			if set.creaseBinds[c] != nil {
				continue
			}
			entries := []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: g.uniform, Size: uniformSize},
				{Binding: 1, Buffer: c.batch.buffer, Size: c.capacity},
				{Binding: 2, Buffer: set.transform, Size: uint64(set.capacity) * instanceRecordSize},
			}
			bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.bindLayout, Entries: entries})
			if err != nil {
				return uploaded, err
			}
			if set.creaseBinds == nil {
				set.creaseBinds = map[*gpuCrease]*wgpu.BindGroup{}
			}
			set.creaseBinds[c] = bind
		}
	}
	return uploaded, nil
}

// prepareCreases uploads the crease edges each draw of a creased mesh needs,
// updating posed or displaced meshes in place when capacity permits, and pairs
// them with the draw's transforms.
func (g *gpuRenderer) prepareCreases(dev *wgpu.Device, f Frame) error {
	g.creaseFrame++
	skipReleased := g.shared != nil && g.shared.skipReleasedCPU.Load()
	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		if !fd.creased() {
			continue
		}
		key, poseRev, disp := creaseKeyForDraw(f, d)
		staticCrease := poseRev == 0 && !disp.active
		// Build static creases even when cameraOccluded (e.g. shadow-only casters)
		// while CPU slices are still live, before releaseUploadedCPU frees them.
		if !g.warming && fd.state.cameraOccluded && !staticCrease {
			continue
		}
		var c *gpuCrease
		if staticCrease {
			c = d.geom.lookupCrease(g.shared, key)
		} else {
			c = d.geom.creases[key]
		}
		if c == nil || c.poseRevision != poseRev || c.displace != disp {
			if len(geom.Indices) == 0 && fd.state.cpuReleased() {
				if skipReleased {
					g.shared.skippedReleasedCPU.Add(1)
					continue
				}
				return cpuReleasedResourceError(fd.Node, fd.Name, "crease", nil, fd.state.shared)
			}
			verts := geom.Vertices
			if disp.active {
				verts = displacedVertices(geom, disp.world)
			}
			data := encodeCreaseSegmentData(geom, &fd.state, verts, key.flags)
			if c == nil {
				if len(d.geom.creases) >= maxCreaseAngles {
					for k, old := range d.geom.creases {
						if old.used+1 >= g.creaseFrame {
							continue
						}
						for _, set := range d.geom.sets {
							if bind := set.creaseBinds[old]; bind != nil {
								bind.Release()
								delete(set.creaseBinds, old)
							}
						}
						d.geom.releaseCreaseEntry(g.shared, k, old)
						delete(d.geom.creases, k)
					}
				}
				c = &gpuCrease{poseRevision: poseRev, displace: disp}
				if err := g.uploadData(dev, &c.batch, data, 48); err != nil {
					return err
				}
				c.capacity = c.batch.size
				if staticCrease {
					d.geom.storeStaticCrease(g.shared, key, c)
				} else {
					if d.geom.creases == nil {
						d.geom.creases = map[creaseUploadKey]*gpuCrease{}
					}
					d.geom.creases[key] = c
				}
			} else {
				c.poseRevision, c.displace = poseRev, disp
				if len(data) == 0 {
					c.batch.count = 0
				} else if c.batch.buffer != nil && uint64(len(data)) <= c.capacity {
					if err := dev.Queue().WriteBuffer(c.batch.buffer, 0, data); err != nil {
						return err
					}
					c.batch.count = uint32(len(data) / 48)
					c.batch.size = uint64(len(data))
				} else {
					for _, set := range d.geom.sets {
						if bind := set.creaseBinds[c]; bind != nil {
							bind.Release()
							delete(set.creaseBinds, c)
						}
					}
					releaseBatch(c.batch)
					c.batch = gpuBatch{}
					if err := g.uploadData(dev, &c.batch, data, 48); err != nil {
						return err
					}
					c.capacity = c.batch.size
				}
			}
		}
		c.used = g.creaseFrame
		if (!g.warming && fd.state.cameraOccluded) || c.batch.buffer == nil || d.set.creaseBinds[c] != nil {
			continue
		}
		entries := []wgpu.BindGroupEntry{{Binding: 0, Buffer: g.uniform, Size: uniformSize}, {Binding: 1, Buffer: c.batch.buffer, Size: c.capacity}, {Binding: 2, Buffer: d.set.transform, Size: uint64(d.set.capacity) * instanceRecordSize}}
		bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.bindLayout, Entries: entries})
		if err != nil {
			return err
		}
		if d.set.creaseBinds == nil {
			d.set.creaseBinds = map[*gpuCrease]*wgpu.BindGroup{}
		}
		d.set.creaseBinds[c] = bind
	}
	if g.warming {
		for idx := range f.extraUploads {
			ex := &f.extraUploads[idx]
			if ex.geom.hasOutline() && ex.geom.Outline.Crease > 0 && ex.state.indexCount(&ex.geom) >= 3 && ex.state.posed == nil && ex.geom.Displacement == nil {
				if node := g.geometries[ex.key]; node != nil {
					if _, err := g.ensureStaticCrease(dev, node, &ex.geom, &ex.state); err != nil {
						if errors.Is(err, ErrCPUReleased) && skipReleased {
							g.shared.skippedReleasedCPU.Add(1)
							continue
						}
						return err
					}
				}
			}
		}
	}
	return nil
}

// drawCrease draws a creased mesh's crease lines for a draw's instances, six
// vertices a segment.
func (g *gpuRenderer) drawCrease(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	if !fd.creased() {
		return
	}
	key, _, _ := creaseKeyForDraw(f, d)
	c := d.geom.creases[key]
	if c == nil || c.batch.count < 2 || d.set.creaseBinds[c] == nil {
		return
	}
	kind := creasePipelineKindDraw(fd)
	slot := layeredOutlineSlot(kind, geom.Material)
	if creaseNeedsMaterialBindDraw(fd) {
		g.setHookOrScenePipeline(pass, geom, g.outlinePipelines[slot], hookCreasePipeKind(kind))
		pass.SetBindGroup(0, d.set.creaseBinds[c], nil)
		mk := g.materialKey(geom.Material, f.anisotropy())
		pass.SetBindGroup(2, g.materialBinds[mk], nil)
		if bind := g.hookBindFor(geom, f.anisotropy()); bind != nil {
			pass.SetBindGroup(3, bind, nil)
		}
	} else {
		g.setScenePipeline(pass, g.outlinePipelines[slot])
		pass.SetBindGroup(0, d.set.creaseBinds[c], nil)
	}
	pass.Draw(gputypes.DrawArgs{VertexCount: c.batch.count / 2 * 6, InstanceCount: d.count})
}

func (g *gpuRenderer) drawCreaseOIT(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw, creasePipes [3]*wgpu.RenderPipeline) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	if !fd.creased() {
		return
	}
	key, _, _ := creaseKeyForDraw(f, d)
	c := d.geom.creases[key]
	if c == nil || c.batch.count < 2 || d.set.creaseBinds[c] == nil {
		return
	}
	if mapped(*geom) {
		pipe := creasePipes[1]
		if geom.Material.layered() {
			pipe = creasePipes[2]
		}
		g.setHookOrScenePipeline(pass, geom, pipe, hookPipeOITCrease)
		pass.SetBindGroup(0, d.set.creaseBinds[c], nil)
		mk := g.materialKey(geom.Material, f.anisotropy())
		pass.SetBindGroup(2, g.materialBinds[mk], nil)
		if bind := g.hookBindFor(geom, f.anisotropy()); bind != nil {
			pass.SetBindGroup(3, bind, nil)
		}
	} else {
		g.setScenePipeline(pass, creasePipes[0])
		pass.SetBindGroup(0, d.set.creaseBinds[c], nil)
	}
	pass.Draw(gputypes.DrawArgs{VertexCount: c.batch.count / 2 * 6, InstanceCount: d.count})
}

func outlinePipelineKindDraw(d *Draw) int {
	g := &d.Geometry
	if mapped(*g) {
		if d.transparent() {
			return 4
		}
		if g.Material != nil && g.Material.cutout() {
			return 3
		}
		return 2
	}
	if d.transparent() {
		return 1
	}
	return 0
}

// drawCap draws the cap of a mesh that clip planes cut: its back faces
// again, with the surface's own buffers.
func (g *gpuRenderer) drawCap(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	fd := &f.Draws[d.index]
	if !fd.capped() {
		return
	}
	if mapped(fd.Geometry) {
		slot := layeredOutlineSlot(capMapPipeline, fd.Geometry.Material)
		if d.geom.batches[slotTextured].count == 0 || g.outlinePipelines[slot] == nil {
			return
		}
		g.setScenePipeline(pass, g.outlinePipelines[slot])
		g.drawTextured(pass, f, d)
		return
	}
	if d.geom.batches[slotMesh].count == 0 || g.outlinePipelines[capPipeline] == nil {
		return
	}
	g.setScenePipeline(pass, g.outlinePipelines[capPipeline])
	pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
	g.drawMeshSpansGPU(pass, fd, d, d.geom.batches[slotMesh].count, 0)
}

func (g *gpuRenderer) drawOutline(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	fd := &f.Draws[d.index]
	geom := &fd.Geometry
	if !geom.hasOutline() || fd.indexCount() == 0 {
		return
	}
	kind := outlinePipelineKindDraw(fd)
	if mapped(*geom) {
		if d.geom.batches[slotTextured].count == 0 {
			return
		}
		slot := layeredOutlineSlot(kind, geom.Material)
		g.setHookOrScenePipeline(pass, geom, g.outlinePipelines[slot], hookOutlinePipeKind(kind))
		g.drawTextured(pass, f, d)
		return
	}
	if d.geom.batches[slotMesh].count == 0 {
		return
	}
	g.setScenePipeline(pass, g.outlinePipelines[kind])
	pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
	g.drawMeshSpansGPU(pass, fd, d, d.geom.batches[slotMesh].count, 0)
}
