// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unsafe"

	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d/math"
)

type uploadSetGroup struct {
	key         geometryKey
	base        *Texture
	norm        *Texture
	layers      *LayerTable
	doubleSided bool
}

// Manual frames retain their frame-wide revision/index contract. Scene frames
// use stable node identities and independent geometry revisions, and shared
// geometry (Draw.Shared) its own identity, whatever nodes show it.
type geometryKey struct {
	node     NodeID
	revision uint64
	index    int
	manual   bool
	shared   uint64
}

type manualSignature struct {
	lightMapUV  *UV
	nLightMapUV int
	layer       *uint16
	nLayer      int
	vertices    *Vertex
	nVerts      int
	indices     *uint32
	nIndices    int
	points      *Point
	nPoints     int
	boxes       *Box
	nBoxes      int
	lines       *Vertex
	nLines      int
	arrows      *Arrow
	nArrows     int
	material    Material
	hasMat      bool
	hasHook     bool
	style       PointStyle
	drop        DropShadow
	// The caller's buffers, capacity and bounds, by value: a caller may
	// make the GPUBoxes anew each frame over the same buffers.
	gpuBoxes     GPUBoxes
	hasGPUBoxes  bool
	gpuPoints    GPUPoints
	hasGPUPoints bool
}

func manualSig(geom Geometry) manualSignature {
	sig := manualSignature{
		lightMapUV: unsafe.SliceData(geom.LightMapUV), nLightMapUV: len(geom.LightMapUV),
		layer:    unsafe.SliceData(geom.Layer),
		nLayer:   len(geom.Layer),
		vertices: unsafe.SliceData(geom.Vertices),
		nVerts:   len(geom.Vertices),
		indices:  unsafe.SliceData(geom.Indices),
		nIndices: len(geom.Indices),
		points:   unsafe.SliceData(geom.Points),
		nPoints:  len(geom.Points),
		boxes:    unsafe.SliceData(geom.Boxes),
		nBoxes:   len(geom.Boxes),
		lines:    unsafe.SliceData(geom.Lines),
		nLines:   len(geom.Lines),
		arrows:   unsafe.SliceData(geom.Arrows),
		nArrows:  len(geom.Arrows),
		hasHook:  hasShaderHook(geom),
		style:    geom.PointStyle,
		drop:     geom.DropShadow,
	}
	if geom.Material != nil {
		sig.material = *geom.Material
		sig.material.Shader = nil
		sig.hasMat = true
	}
	if geom.GPUBoxes != nil {
		sig.gpuBoxes, sig.hasGPUBoxes = *geom.GPUBoxes, true
	}
	if geom.GPUPoints != nil {
		sig.gpuPoints, sig.hasGPUPoints = *geom.GPUPoints, true
	}
	return sig
}

type sharedGeometry struct {
	key           geometryKey
	manual        manualSignature
	refs          int
	sh            gpuBatch
	sprite        gpuBatch
	axes, shBytes gpuBatch
	order         gpuBatch
	pointRevision uint64
	meshRevision  uint64
	skin          *gpuSkin
	batches       [slotCount]gpuBatch
	creases       map[creaseUploadKey]*sharedCrease
}

type sharedCrease struct {
	batch   gpuBatch
	refs    int
	meshRev uint64
}

func (sg *sharedGeometry) byteSize() int64 {
	var total uint64
	for _, b := range sg.batches {
		total += b.size
	}
	total += sg.sh.size + sg.sprite.size + sg.axes.size + sg.shBytes.size + sg.order.size
	return int64(total)
}

// gpuGeometry is a geometry's uploaded primitives and the instance sets that
// draw them: one set for each draw of the frame, reused across frames.
type gpuGeometry struct {
	sh            gpuBatch // Gaussians' SH header, and their float coefficients when Precise.
	sprite        gpuBatch // Sprite rects, or Precise Gaussians' float axes.
	axes, shBytes gpuBatch // Compact Gaussians' half axes and SH bytes.
	order         gpuBatch // Clustered Gaussians' Clusters.Order, which the sort keys ranges of.
	pointRevision uint64
	meshRevision  uint64
	creasesRev    uint64
	skin          *gpuSkin
	batches       [slotCount]gpuBatch // Same primitive slots as gpuRenderer; slot 7 is textured triangles, slot 8 drop discs.
	sets          []*instanceSet
	used          int // Sets drawn from this frame.
	warmSets      int // Sets pre-allocated by GPUSession.Upload.
	shared        *sharedGeometry
	owner         assetOwner
	inActiveList  bool
	evicted       bool
	// creases are the mesh's crease edges, by angle, cutout/opacity mode, and
	// shader flags: nodes that share the mesh may differ. They live as long as
	// the uploaded mesh; ApplyOutline does not replace it.
	creases map[creaseUploadKey]*gpuCrease
}

type creaseUploadKey struct {
	angleBits uint32
	cutBits   uint32
	flags     uint32
}

type creaseDisplaceState struct {
	active bool
	ptr    *VertexDisplacement
	world  nt3dmath.Mat4
}

// gpuCrease is a mesh's crease edges for one creaseUploadKey: two endpoint
// records a segment, updated in place when posed or CPU-displaced vertices move.
type gpuCrease struct {
	batch        gpuBatch
	capacity     uint64
	used         uint64 // The crease frame a draw last used it in.
	poseRevision uint64
	displace     creaseDisplaceState
	shared       *sharedCrease
}

// hasCrease reports whether lookupCrease would find the crease edges for key,
// without taking them for this view as lookupCrease does.
func (n *gpuGeometry) hasCrease(shared *gpuShared, key creaseUploadKey) bool {
	if n.creases[key] != nil {
		return true
	}
	if n.shared == nil || shared == nil {
		return false
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	sc := n.shared.creases[key]
	return sc != nil && sc.meshRev == n.creasesRev
}

func (n *gpuGeometry) lookupCrease(shared *gpuShared, key creaseUploadKey) *gpuCrease {
	if c := n.creases[key]; c != nil {
		return c
	}
	if n.shared != nil && shared != nil {
		shared.mu.Lock()
		sc := n.shared.creases[key]
		if sc != nil && sc.meshRev == n.creasesRev {
			sc.refs++
		} else {
			sc = nil
		}
		shared.mu.Unlock()
		if sc != nil {
			c := &gpuCrease{batch: sc.batch, capacity: sc.batch.size, shared: sc}
			if n.creases == nil {
				n.creases = make(map[creaseUploadKey]*gpuCrease)
			}
			n.creases[key] = c
			return c
		}
	}
	return nil
}

func (n *gpuGeometry) storeStaticCrease(shared *gpuShared, key creaseUploadKey, c *gpuCrease) {
	if n.shared != nil && shared != nil {
		var freeBatch gpuBatch
		shared.mu.Lock()
		if n.shared.creases == nil {
			n.shared.creases = make(map[creaseUploadKey]*sharedCrease)
		}
		if existing := n.shared.creases[key]; existing != nil && existing.meshRev == n.creasesRev {
			existing.refs++
			freeBatch = c.batch
			c.batch = existing.batch
			c.capacity = existing.batch.size
			c.shared = existing
		} else {
			if existing != nil && existing.refs <= 0 {
				freeBatch = existing.batch
				existing.batch = gpuBatch{}
			}
			sc := &sharedCrease{batch: c.batch, refs: 1, meshRev: n.creasesRev}
			n.shared.creases[key] = sc
			c.shared = sc
		}
		shared.mu.Unlock()
		releaseBatch(freeBatch)
	}
	if n.creases == nil {
		n.creases = make(map[creaseUploadKey]*gpuCrease)
	}
	n.creases[key] = c
}

func (n *gpuGeometry) releaseCreaseEntry(shared *gpuShared, key creaseUploadKey, c *gpuCrease) {
	if c == nil {
		return
	}
	if c.shared != nil && n.shared != nil && shared != nil {
		var freeBatch gpuBatch
		shared.mu.Lock()
		c.shared.refs--
		stillCurrent := n.shared.creases[key] == c.shared
		_, pinned := shared.releasedGeoms[n.shared.key.shared]
		if c.shared.refs <= 0 && (!pinned || !stillCurrent) {
			if stillCurrent {
				delete(n.shared.creases, key)
			}
			freeBatch = c.shared.batch
			c.shared.batch = gpuBatch{}
		}
		shared.mu.Unlock()
		releaseBatch(freeBatch)
		return
	}
	releaseBatch(c.batch)
}

func (n *gpuGeometry) clearCreases(shared *gpuShared) {
	for k, c := range n.creases {
		n.releaseCreaseEntry(shared, k, c)
	}
	n.creases = nil
	if n.shared != nil && shared != nil {
		var oldBatches []gpuBatch
		shared.mu.Lock()
		for k, sc := range n.shared.creases {
			if sc.refs <= 0 {
				oldBatches = append(oldBatches, sc.batch)
				delete(n.shared.creases, k)
			}
		}
		shared.mu.Unlock()
		for _, b := range oldBatches {
			releaseBatch(b)
		}
	}
	for _, s := range n.sets {
		for _, b := range s.creaseBinds {
			b.Release()
		}
		s.creaseBinds = nil
	}
}

func (n *gpuGeometry) release(shared *gpuShared) {
	n.evicted = true
	for _, s := range n.sets {
		s.release()
	}
	n.sets = nil
	for k, c := range n.creases {
		n.releaseCreaseEntry(shared, k, c)
	}
	n.creases = nil
	if n.shared != nil && shared != nil {
		shared.mu.Lock()
		n.shared.refs--
		if n.shared.refs > 0 {
			shared.mu.Unlock()
			return
		}
		if shared.geometries[n.shared.key] == n.shared {
			delete(shared.geometries, n.shared.key)
		}
		sg := n.shared
		shared.mu.Unlock()
		releaseSharedGeometryResources(sg)
		return
	}
	n.skin.release()
	releaseBatch(n.sprite)
	releaseBatch(n.sh)
	releaseBatch(n.axes)
	releaseBatch(n.shBytes)
	releaseBatch(n.order)
	for _, b := range n.batches {
		releaseBatch(b)
	}
}

// instanceSet is one draw's instances of a geometry: their transforms, an
// array the mesh shaders index by instance, and bind groups pairing it with
// each of the geometry's batches. Draws cannot start mid-array (a nonzero
// first instance needs an optional feature), so each draw has its own.
type instanceSet struct {
	transform *wgpu.Buffer
	capacity  int
	binds     [slotCount]*wgpu.BindGroup
	// creaseBinds pair the transforms with the geometry's crease edges.
	creaseBinds map[*gpuCrease]*wgpu.BindGroup
	last        []transformState // What the buffer holds.
	clipped     bool             // Some instance of it is cut by clip planes.
	// The order and run table binds[0] holds: the sort's, of the
	// generation it was made in, or the stand-ins.
	order, runs *wgpu.Buffer
	generation  uint64
	// gpuBoxes and gpuPoints hold the set's GPU indirect draws.
	gpuBoxes  *gpuBoxDraw
	gpuPoints *gpuPointDraw
}

func (s *instanceSet) release() {
	for _, b := range s.binds {
		if b != nil {
			b.Release()
		}
	}
	for _, b := range s.creaseBinds {
		b.Release()
	}
	s.creaseBinds = nil
	if s.transform != nil {
		s.transform.Release()
	}
	s.gpuBoxes.release()
	s.gpuPoints.release()
}

// Two matrices, outline color/width, two optical parameter vectors, two toon
// vectors (shade tint + rim, bands + softness), PBR parameters, emissive +
// dielectric specular color, clearcoat + base-color multiplier, sheen, and UV
// scale/offset.
const instanceRecordSize = 288

// instanceClipOffset is where an instance record holds its normal[3].z.
const instanceClipOffset = 64 + 14*4

// transformState is what an instance's transform record holds.
type transformState struct {
	optics                            [8]float32
	pbr                               [4]float32
	coat                              [4]float32
	sheen                             [4]float32
	emissive                          [4]float32
	uv                                [4]float32
	outline                           OutlineStyle
	toon                              ToonStyle // Zero unless a lit mesh's material is toon.
	pointToon                         int
	unlit                             bool
	normalStrength                    float32
	world                             nt3dmath.Mat4
	specular, shininess, reflectivity float32
	procedural                        bool   // Its texture is drawn each frame: wrapped by hand.
	clipSet                           uint32 // The frame's set of clip planes that cuts it, from 1, or 0.
	onTop                             bool   // Its lines and points are drawn over everything.
	extension                         uint32 // Where its mesh's extension records start: its index count, or 0.
	tag                               uint32 // Its frame geometry index plus one, as GPU picking reads it (pickTag).
}

// gpuDraw draws a run of a geometry's instances.
type gpuDraw struct {
	geom    *gpuGeometry
	set     *instanceSet
	matBind *wgpu.BindGroup
	count   uint32
	index   int   // The frame geometry of its first instance: material and texture.
	blended bool  // One instance with transparent triangles or blended points, drawn in blending order.
	members []int // Its instances' frame geometries, by instance (GPU picking culls by them).
}

// geomGroupKey stays <= 128 bytes so Go's map stores keys inline without
// heap-allocating indirect key pointers on every group insertion.
type geomGroupKey struct {
	geometry     geometryKey
	outline      OutlineStyle
	base         *Texture
	normal       *Texture
	orm          *Texture
	emissive     *Texture
	lightMap     *Texture
	layers       *LayerTable
	displacement *VertexDisplacement
	shader       *MaterialShader
	cutoff       float32
	flags        uint16
}

var _ [128 - unsafe.Sizeof(geomGroupKey{})]byte

type geomGroup struct {
	key     geometryKey
	members []int
	blended bool
	// What has been drawn since the group began, for deciding whether a
	// later draw may still join it; see joins.
	seen   int   // Active draw slots up to here have been looked at.
	others []int // Opaque active draw slots since the first member that are not members.
	closed bool  // Too much has been drawn since for it to take more.
}

func frameGeometryKey(f Frame, i int) geometryKey {
	d := &f.Draws[i]
	if p := d.state.posed; p != nil {
		return geometryKey{shared: p.identity}
	}
	if d.Shared != 0 {
		return geometryKey{shared: d.Shared}
	}
	if d.Revision != 0 {
		return geometryKey{node: d.Node, revision: d.Revision}
	}
	return geometryKey{revision: f.Revision, index: i, manual: true}
}

func (g *gpuRenderer) evictRetiredGeometries(live *sceneLiveSet, manualUsed map[geometryKey]bool) {
	if live != nil {
		g.recordSceneLive(live)
		if g.geomRetireSeq == nil {
			g.geomRetireSeq = make(map[uint64]uint64, 2)
		}
		if live.seq <= g.geomRetireSeq[live.sceneID] {
			return
		}
		g.geomRetireSeq[live.sceneID] = live.seq
		for key, node := range g.geometries {
			if !node.owner.hasScene(live.sceneID) {
				continue
			}
			if _, ok := live.geoms[key]; ok {
				continue
			}
			node.owner.removeScene(live.sceneID)
			if node.owner.empty() {
				node.release(g.shared)
				delete(g.geometries, key)
			}
		}
		return
	}
	for key, node := range g.geometries {
		if !node.owner.manual || manualUsed[key] {
			continue
		}
		node.owner.manual = false
		if node.owner.empty() {
			node.release(g.shared)
			delete(g.geometries, key)
		}
	}
}

func (g *gpuRenderer) ensureGeometryNode(dev *wgpu.Device, key geometryKey, geom Geometry, st *geometryState, sceneID uint64, manual bool) (node *gpuGeometry, uploadedBytes int64, err error) {
	node = g.geometries[key]
	if node == nil {
		g.shared.mu.Lock()
		sg := g.shared.geometries[key]
		if sg == nil && key.shared != 0 && g.shared.releasedGeoms[key.shared] != nil {
			sg = g.shared.releasedGeoms[key.shared]
			g.shared.geometries[key] = sg
		}
		if sg != nil && (!key.manual || sg.manual == manualSig(geom)) {
			sg.refs++
			node = &gpuGeometry{
				sh:            sg.sh,
				sprite:        sg.sprite,
				axes:          sg.axes,
				shBytes:       sg.shBytes,
				order:         sg.order,
				pointRevision: sg.pointRevision,
				meshRevision:  sg.meshRevision,
				creasesRev:    sg.meshRevision,
				skin:          sg.skin,
				batches:       sg.batches,
				shared:        sg,
			}
			g.geometries[key] = node
		}
		g.shared.mu.Unlock()
	}
	if node == nil {
		if st.cpuReleased() {
			return nil, 0, ErrCPUReleased
		}
		node = &gpuGeometry{}
		var batches [slotCount][]byte
		batches, g.meshScratch, g.flowScratch = geometryDataWithScratch(geom, st, g.meshScratch[:0], g.flowScratch)
		for kind, data := range batches {
			record := 48
			if kind == slotPoint {
				record = pointRecord
			}
			if err := g.uploadData(dev, &node.batches[kind], data, record); err != nil {
				node.release(nil)
				return nil, 0, err
			}
		}
		if extended(geom) {
			node.batches[slotTextured].count = uint32(len(geom.Indices))
		}
		if st.pointUpdate != nil {
			node.pointRevision = st.pointUpdate.revision
		}
		if st.meshUpdate != nil {
			node.meshRevision = st.meshUpdate.revision
			node.creasesRev = st.meshUpdate.revision
		}
		if err := g.uploadData(dev, &node.sh, gaussianSHData(&geom), 4); err != nil {
			node.release(nil)
			return nil, 0, err
		}
		if err := g.uploadData(dev, &node.sprite, spriteData(geom.PointStyle, geom.Points), 48); err != nil {
			node.release(nil)
			return nil, 0, err
		}
		if compactGaussians(geom.PointStyle) {
			if err := g.uploadData(dev, &node.axes, compactAxisData(geom.Points), 4); err != nil {
				node.release(nil)
				return nil, 0, err
			}
		}
		if compactGaussians(geom.PointStyle) || geom.GaussianSHPalette != nil {
			if err := g.uploadData(dev, &node.shBytes, compactSHData(&geom), 4); err != nil {
				node.release(nil)
				return nil, 0, err
			}
		}
		if geom.Clusters != nil && geom.PointStyle.Blend == AlphaBlend {
			if err := g.uploadData(dev, &node.order, orderData(geom.Clusters.Order), 4); err != nil {
				node.release(nil)
				return nil, 0, err
			}
		}
		sg := &sharedGeometry{
			key:           key,
			refs:          1,
			sh:            node.sh,
			sprite:        node.sprite,
			axes:          node.axes,
			shBytes:       node.shBytes,
			order:         node.order,
			pointRevision: node.pointRevision,
			meshRevision:  node.meshRevision,
			batches:       node.batches,
		}
		if key.manual {
			sg.manual = manualSig(geom)
		}
		uploadedBytes = sg.byteSize()
		node.shared = sg
		g.shared.mu.Lock()
		g.shared.geometries[key] = sg
		g.shared.mu.Unlock()
		g.geometries[key] = node
		g.uploads++
		g.shared.recordGeometryUpload(g.stagingUpload, uploadedBytes, true)
	}
	if sceneID != 0 {
		node.owner.addScene(sceneID)
	} else if manual {
		node.owner.manual = true
	}
	if node.shared != nil {
		node.order = node.shared.order
		node.pointRevision = node.shared.pointRevision
		node.meshRevision = node.shared.meshRevision
		node.skin = node.shared.skin
	}
	if st.indexCount(&geom) > 0 {
		slot := slotMesh
		if mapped(geom) {
			slot = slotTextured
		}
		if node.batches[slot].buffer == nil && node.shared != nil {
			g.shared.mu.Lock()
			node.batches[slot] = node.shared.batches[slot]
			g.shared.mu.Unlock()
		}
		if node.batches[slot].buffer == nil {
			if st.cpuReleased() && len(geom.Indices) == 0 {
				return nil, uploadedBytes, ErrCPUReleased
			}
			g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, geom, st)
			if err := g.uploadData(dev, &node.batches[slot], g.meshScratch, 48); err != nil {
				return nil, uploadedBytes, err
			}
			slotBytes := int64(node.batches[slot].size)
			if slot == slotTextured && st.isExtended(&geom) {
				node.batches[slotTextured].count = uint32(st.indexCount(&geom))
			}
			keptSlot := true
			if node.shared != nil {
				g.shared.mu.Lock()
				if node.shared.batches[slot].buffer == nil {
					node.shared.batches[slot] = node.batches[slot]
				} else {
					keptSlot = false
					releaseBatch(node.batches[slot])
					node.batches[slot] = node.shared.batches[slot]
				}
				g.shared.mu.Unlock()
			}
			if keptSlot {
				uploadedBytes += slotBytes
				g.shared.recordGeometryUpload(g.stagingUpload, slotBytes, false)
			}
		}
	}
	if geom.Clusters == nil && node.order.buffer != nil {
		// A point update dropped the clusters the order was uploaded for.
		releaseBatch(node.order)
		node.order = gpuBatch{}
	} else if geom.Clusters != nil && geom.PointStyle.Blend == AlphaBlend && node.order.buffer == nil {
		// An older snapshot, from before that update, still has them.
		if err := g.uploadData(dev, &node.order, orderData(geom.Clusters.Order), 4); err != nil {
			return nil, uploadedBytes, err
		}
		orderBytes := int64(node.order.size)
		uploadedBytes += orderBytes
		g.shared.recordGeometryUpload(g.stagingUpload, orderBytes, false)
	}
	u := st.pointUpdate
	revision := uint64(0)
	if u != nil {
		revision = u.revision
	}
	if node.pointRevision != revision {
		first, end := 0, len(geom.Points)
		if u != nil && node.pointRevision == u.previous {
			first, end = u.first, u.end
		}
		data := geometryData(Geometry{Points: geom.Points[first:end], PointStyle: geom.PointStyle}, &noState)[0]
		if err := dev.Queue().WriteBuffer(node.batches[slotPoint].buffer, uint64(first*pointRecord), data); err != nil {
			return nil, uploadedBytes, err
		}
		if geom.DropShadow.Strength > 0 {
			data := geometryData(Geometry{Bounds: geom.Bounds, DropShadow: geom.DropShadow}, &noState)[8]
			if err := dev.Queue().WriteBuffer(node.batches[slotDrop].buffer, 0, data); err != nil {
				return nil, uploadedBytes, err
			}
		}
		if node.sprite.buffer != nil {
			if err := dev.Queue().WriteBuffer(node.sprite.buffer, uint64(first*48), spriteData(geom.PointStyle, geom.Points[first:end])); err != nil {
				return nil, uploadedBytes, err
			}
		}
		if node.axes.buffer != nil {
			if err := dev.Queue().WriteBuffer(node.axes.buffer, uint64(first*24), compactAxisData(geom.Points[first:end])); err != nil {
				return nil, uploadedBytes, err
			}
		}
		node.pointRevision = revision
	}
	mu := st.meshUpdate
	meshRev := uint64(0)
	if mu != nil {
		meshRev = mu.revision
	}
	if node.creasesRev != meshRev {
		node.clearCreases(g.shared)
		node.creasesRev = meshRev
	}
	if node.meshRevision != meshRev && len(geom.Indices) > 0 {
		slot := slotMesh
		if mapped(geom) {
			slot = slotTextured
		}
		g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, geom, st)
		if err := dev.Queue().WriteBuffer(node.batches[slot].buffer, 0, g.meshScratch); err != nil {
			return nil, uploadedBytes, err
		}
		if slot == slotTextured && node.batches[slotMesh].buffer != nil {
			unmapped := geom
			unmapped.Material = nil
			unmapped.Displacement = nil
			g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, unmapped, st)
			if err := dev.Queue().WriteBuffer(node.batches[slotMesh].buffer, 0, g.meshScratch); err != nil {
				return nil, uploadedBytes, err
			}
		} else if slot == slotMesh && node.batches[slotTextured].buffer != nil && !extended(geom) {
			mappedGeom := geom
			mappedGeom.Displacement = &VertexDisplacement{}
			g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, mappedGeom, st)
			if err := dev.Queue().WriteBuffer(node.batches[slotTextured].buffer, 0, g.meshScratch); err != nil {
				return nil, uploadedBytes, err
			}
		}
		if geom.DropShadow.Strength > 0 && geom.Bounds.IsValid() && node.batches[slotDrop].buffer != nil {
			if err := dev.Queue().WriteBuffer(node.batches[slotDrop].buffer, 0, dropShadowData(&geom, st)); err != nil {
				return nil, uploadedBytes, err
			}
		}
		node.meshRevision = meshRev
	}
	if node.shared != nil {
		node.shared.order = node.order
		node.shared.pointRevision = node.pointRevision
		node.shared.meshRevision = node.meshRevision
	}
	return node, uploadedBytes, nil
}

// prepareGeometry uploads geometry the cache lacks on active draws and groups
// the frame's drawn instances into draws: each geometry's opaque instances
// together, split only by texture, and each transparent instance alone, as
// blending order needs.
func (g *gpuRenderer) prepareGeometry(dev *wgpu.Device, f Frame, activeDraws []int, drawn []bool) error {
	if g.shared != nil {
		g.shared.drainDeferredReleases()
	}
	if g.geometries == nil {
		g.geometries = make(map[geometryKey]*gpuGeometry)
	}
	var sceneID uint64
	manual := f.sceneLive == nil
	var manualUsed map[geometryKey]bool
	if f.sceneLive != nil {
		sceneID = f.sceneLive.sceneID
		g.evictRetiredGeometries(f.sceneLive, nil)
	} else {
		manualUsed = make(map[geometryKey]bool, len(f.Draws))
		for i := range f.Draws {
			k := frameGeometryKey(f, i)
			manualUsed[k] = true
			for _, rk := range f.Draws[i].state.retainKeys {
				manualUsed[rk] = true
			}
		}
	}

	// Reset per-frame instance-set counters on nodes used by the previous frame.
	g.prevGeomNodes, g.activeGeomNodes = g.activeGeomNodes, g.prevGeomNodes[:0]
	for _, node := range g.prevGeomNodes {
		node.used = 0
		node.inActiveList = false
	}

	if cap(g.nodes) < len(f.Draws) {
		g.nodes = make([]*gpuGeometry, len(f.Draws))
	} else {
		g.nodes = g.nodes[:len(f.Draws)]
		clear(g.nodes)
	}

	nActive := len(activeDraws)
	if cap(g.groupOfScratch) < nActive {
		g.groupOfScratch = make([]*geomGroup, nActive)
	} else {
		g.groupOfScratch = g.groupOfScratch[:nActive]
		clear(g.groupOfScratch)
	}
	if cap(g.groupBounds) < len(f.Draws) {
		g.groupBounds = make([]nt3dmath.AABB, len(f.Draws))
		g.groupBounded = make([]int8, len(f.Draws))
	} else {
		g.groupBounds = g.groupBounds[:len(f.Draws)]
		g.groupBounded = g.groupBounded[:len(f.Draws)]
		clear(g.groupBounded)
	}
	if g.byGroupKey == nil {
		g.byGroupKey = make(map[geomGroupKey]*geomGroup, 64)
	} else {
		clear(g.byGroupKey)
	}
	g.groupPool = g.groupPool[:0]
	g.groupsScratch = g.groupsScratch[:0]

	worldBounds := func(i int) (nt3dmath.AABB, bool) {
		if g.groupBounded[i] == 0 {
			g.groupBounded[i] = -1
			d := &f.Draws[i]
			if b := d.Geometry.Bounds; b.IsValid() && d.Geometry.Displacement == nil && d.state.posed == nil {
				g.groupBounds[i], g.groupBounded[i] = b.Transformed(d.world()), 1
			}
		}
		return g.groupBounds[i], g.groupBounded[i] > 0
	}
	joins := func(grp *geomGroup, slot int) bool {
		if grp.closed {
			return false
		}
		for k := grp.seen + 1; k < slot; k++ {
			if o := g.groupOfScratch[k]; o != nil && o != grp && !o.blended {
				if grp.others = append(grp.others, activeDraws[k]); len(grp.others) > instanceReach {
					grp.closed = true
					return false
				}
			}
		}
		grp.seen = slot
		if len(grp.others) == 0 {
			return true
		}
		b, ok := worldBounds(activeDraws[slot])
		if !ok {
			return false
		}
		for _, di := range grp.others {
			if o, ok := worldBounds(di); !ok || b.Min.X <= o.Max.X && o.Min.X <= b.Max.X && b.Min.Y <= o.Max.Y && o.Min.Y <= b.Max.Y && b.Min.Z <= o.Max.Z && o.Min.Z <= b.Max.Z {
				return false
			}
		}
		return true
	}
	allocGroup := func(key geometryKey, firstIdx, slot int, blended bool) *geomGroup {
		if len(g.groupPool) < cap(g.groupPool) {
			g.groupPool = g.groupPool[:len(g.groupPool)+1]
		} else {
			g.groupPool = append(g.groupPool, geomGroup{})
		}
		grp := &g.groupPool[len(g.groupPool)-1]
		grp.key = key
		grp.members = append(grp.members[:0], firstIdx)
		grp.blended = blended
		grp.seen = slot
		grp.others = grp.others[:0]
		grp.closed = false
		return grp
	}

	aniso := f.anisotropy()
	skipReleased := g.shared != nil && g.shared.skipReleasedCPU.Load()
	for slot, i := range activeDraws {
		d := &f.Draws[i]
		geom, st := d.Geometry, &d.state
		if (geom.GPUBoxes != nil || geom.GPUPoints != nil) && !g.session {
			continue
		}
		key := frameGeometryKey(f, i)
		node, _, err := g.ensureGeometryNode(dev, key, geom, st, sceneID, manual)
		if err != nil {
			if errors.Is(err, ErrCPUReleased) {
				if skipReleased {
					if i < len(drawn) {
						drawn[i] = false
					}
					g.shared.skippedReleasedCPU.Add(1)
					continue
				}
				return cpuReleasedDrawError(d)
			}
			return err
		}
		g.nodes[i] = node
		if !node.inActiveList {
			node.inActiveList = true
			g.activeGeomNodes = append(g.activeGeomNodes, node)
		}
		if d.transparent() || d.blendedPoints() {
			grp := allocGroup(key, i, slot, true)
			g.groupOfScratch[slot] = grp
			g.groupsScratch = append(g.groupsScratch, grp)
			continue
		}
		if st.hasVisSpans {
			grp := allocGroup(key, i, slot, false)
			grp.closed = true
			g.groupOfScratch[slot] = grp
			g.groupsScratch = append(g.groupsScratch, grp)
			continue
		}
		var matShader *MaterialShader
		var cutoff float32
		if geom.Material != nil {
			matShader = geom.Material.Shader
			if geom.Material.cutout() {
				cutoff = geom.Material.threshold()
			}
		}
		var flags uint16
		if d.transmitting() {
			flags |= 1 << 0
		}
		if d.holdout() {
			flags |= 1 << 1
		}
		if geom.Material.doubleSided() {
			flags |= 1 << 8
		}
		if d.capped() {
			flags |= 1 << 9 // drawCap draws a group's caps, or none of them.
		}
		if st.cameraOccluded {
			flags |= 1 << 10 // Shadow-only draws never batch with camera-drawn instances.
		}
		k := geomGroupKey{
			geometry:     key,
			outline:      geom.Outline,
			displacement: geom.Displacement,
			shader:       matShader,
			cutoff:       cutoff,
			flags:        flags,
		}
		if mapped(geom) {
			m := materialOrZero(geom.Material)
			bk := baseKey(geom.Material, aniso)
			k.base = bk.src
			k.normal = normalMap(&m)
			k.orm = ormMap(&m)
			k.emissive = emissiveMap(&m)
			k.lightMap = lightMapTexture(&m)
			k.layers = m.Layers
			if bk.repeat {
				flags |= 1 << 2
			}
			if bk.cutout {
				flags |= 1 << 3
			}
			if bk.fullSize {
				flags |= 1 << 4
			}
			if m.Normal.Repeat {
				flags |= 1 << 5
			}
			if m.PBR.ORMRepeat {
				flags |= 1 << 6
			}
			if m.Emission.Repeat {
				flags |= 1 << 7
			}
			k.flags = flags
		}
		if grp := g.byGroupKey[k]; grp != nil && joins(grp, slot) {
			grp.members = append(grp.members, i)
		} else {
			grp = allocGroup(key, i, slot, false)
			g.byGroupKey[k] = grp
			g.groupsScratch = append(g.groupsScratch, grp)
		}
		g.groupOfScratch[slot] = g.byGroupKey[k]
	}

	if g.warming && len(f.extraUploads) > 0 {
		for _, ex := range f.extraUploads {
			st := ex.state
			if _, _, err := g.ensureGeometryNode(dev, ex.key, ex.geom, &st, sceneID, manual); err != nil {
				if errors.Is(err, ErrCPUReleased) {
					if skipReleased {
						g.shared.skippedReleasedCPU.Add(1)
						continue
					}
					return cpuReleasedNodeSharedError(ex.node, ex.name, ex.state.shared)
				}
				return err
			}
		}
	}
	if manual {
		g.evictRetiredGeometries(nil, manualUsed)
	}

	g.draws = g.draws[:0]
	if g.blendDraw == nil {
		g.blendDraw = make(map[int]int)
	} else {
		clear(g.blendDraw)
	}
	for _, grp := range g.groupsScratch {
		node := g.geometries[grp.key]
		set, err := g.instanceSet(dev, node, len(grp.members))
		if err != nil {
			return err
		}
		d0 := &f.Draws[grp.members[0]]
		geom := &d0.Geometry
		sorted := grp.blended && g.plan.points > 0 && d0.blendedPoints() && geom.PointStyle.Blend == AlphaBlend
		if err := g.bindPoints(dev, node, set, sorted); err != nil {
			return err
		}
		if geom.GPUBoxes != nil {
			if err := g.bindGPUBoxes(dev, set, geom.GPUBoxes); err != nil {
				return err
			}
		} else if set.gpuBoxes != nil {
			set.gpuBoxes.release()
			set.gpuBoxes = nil
		}
		if geom.GPUPoints != nil {
			if err := g.bindGPUPoints(dev, set, geom.GPUPoints); err != nil {
				return err
			}
		} else if set.gpuPoints != nil {
			set.gpuPoints.release()
			set.gpuPoints = nil
		}
		if err := g.writeTransforms(dev, set, f, grp.members); err != nil {
			return err
		}
		if grp.blended {
			g.blendDraw[grp.members[0]] = len(g.draws)
		}
		var matBind *wgpu.BindGroup
		if mapped(*geom) && d0.indexCount() > 0 {
			matBind = g.materialBinds[g.materialKey(geom.Material, aniso)]
		}
		g.draws = append(g.draws, gpuDraw{
			geom:    node,
			set:     set,
			matBind: matBind,
			count:   uint32(len(grp.members)),
			index:   grp.members[0],
			blended: grp.blended,
			members: grp.members,
		})
	}

	// Trim excess instance sets while keeping one normal set (plus any sets
	// pre-warmed by GPUSession.Upload) cached on resident nodes so camera pans
	// and unhiding preloaded subtrees do not recreate transform buffers/binds.
	for _, node := range g.activeGeomNodes {
		keep := max(node.used, node.warmSets)
		if keep > len(node.sets) {
			keep = len(node.sets)
		}
		for _, s := range node.sets[keep:] {
			s.release()
		}
		node.sets = node.sets[:keep]
	}
	for _, node := range g.prevGeomNodes {
		if node.inActiveList || node.evicted || len(node.sets) == 0 {
			continue
		}
		keep := max(1, node.warmSets)
		if node.sets[0].gpuBoxes != nil || node.sets[0].gpuPoints != nil {
			keep = 0
		}
		if keep > len(node.sets) {
			keep = len(node.sets)
		}
		for _, s := range node.sets[keep:] {
			s.release()
		}
		node.sets = node.sets[:keep]
	}
	return nil
}

// uploadFrame uploads GPU textures, geometry buffers, and material bind groups
// for f.Draws and f.extraUploads without encoding a render pass. When
// budgetBytes > 0, it stops once uploadedBytes >= budgetBytes and returns the
// count of items in f that still need uploading.
func (g *gpuRenderer) uploadFrame(dev *wgpu.Device, f Frame, budgetBytes int64) (uploadedBytes int64, remaining int, err error) {
	t0 := time.Now()
	prevStaging := g.stagingUpload
	g.stagingUpload = true
	defer func() {
		g.stagingUpload = prevStaging
		if uploadedBytes > 0 && g.shared != nil {
			g.shared.stageUploadNanos.Add(max(1, time.Since(t0).Nanoseconds()))
		}
	}()

	if g.shared != nil {
		g.shared.drainDeferredReleases()
	}
	if g.textures == nil {
		g.textures = make(map[textureKey]*gpuTexture)
	}
	if g.materialBinds == nil {
		g.materialBinds = make(map[materialBindKey]*wgpu.BindGroup)
	}
	if g.geometries == nil {
		g.geometries = make(map[geometryKey]*gpuGeometry)
	}
	var sceneID uint64
	var newestLive *sceneLiveSet
	manual := f.sceneLive == nil
	if f.sceneLive != nil {
		sceneID = f.sceneLive.sceneID
		g.evictRetiredTextures(f.sceneLive, nil)
		g.evictVolumes(f.sceneLive, nil)
		g.evictRetiredGeometries(f.sceneLive, nil)
		newestLive = g.sceneLiveSeen[sceneID]
	}
	if g.shared != nil {
		g.shared.mu.Lock()
		g.shared.volume.clock++
		g.shared.mu.Unlock()
		retryVolumeSources(&f)
	}
	staleSnapshot := newestLive != nil && f.sceneLive != nil && newestLive.seq > f.sceneLive.seq
	geomStillLive := func(key geometryKey) bool {
		if !staleSnapshot {
			return true
		}
		_, ok := newestLive.geoms[key]
		return ok
	}
	texStillLive := func(src *Texture) bool {
		if src == nil {
			return false
		}
		if !staleSnapshot || isStandInTexture(src) {
			return true
		}
		_, ok := newestLive.texs[src]
		return ok
	}
	aniso := f.anisotropy()
	var keyBuf [7]textureKey
	var usedExternal map[externalKey]bool

	if g.uploadSeenGroups == nil {
		g.uploadSeenGroups = make(map[uploadSetGroup]bool, max(16, len(f.Draws)))
	} else {
		clear(g.uploadSeenGroups)
	}
	if g.uploadWantSets == nil {
		g.uploadWantSets = make(map[geometryKey]int, max(16, len(f.Draws)/2+1))
	} else {
		clear(g.uploadWantSets)
	}
	seenSetGroups := g.uploadSeenGroups
	wantSetsPerKey := g.uploadWantSets
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		d := &f.Draws[i]
		if d.Geometry.GPUBoxes != nil || d.Geometry.GPUPoints != nil || d.Geometry.Volume != nil {
			continue
		}
		k := frameGeometryKey(f, i)
		if !geomStillLive(k) {
			continue
		}
		if d.transparent() || d.blendedPoints() {
			wantSetsPerKey[k]++
			continue
		}
		sg := uploadSetGroup{key: k}
		if d.Geometry.Material != nil {
			sg.base = baseMap(d.Geometry.Material)
			sg.norm = normalMap(d.Geometry.Material)
			sg.layers = d.Geometry.Material.Layers
			sg.doubleSided = d.Geometry.Material.DoubleSided
		}
		if !seenSetGroups[sg] {
			seenSetGroups[sg] = true
			wantSetsPerKey[k]++
		}
	}
	for idx := range f.extraUploads {
		ex := &f.extraUploads[idx]
		if !geomStillLive(ex.key) {
			continue
		}
		if wantSetsPerKey[ex.key] < 1 {
			wantSetsPerKey[ex.key] = 1
		}
	}

	itemNeedsUpload := func(key geometryKey, geom *Geometry, st *geometryState) bool {
		if !geomStillLive(key) {
			return false
		}
		keys, _, _, _ := drawTextureKeys(&keyBuf, geom, st, aniso)
		allMatTexLive := true
		for _, tk := range keys {
			if tk.src == nil || tk.src.shader != "" || tk.src.external.Load() != nil {
				continue
			}
			if !texStillLive(tk.src) {
				allMatTexLive = false
				continue
			}
			if g.textures[tk] == nil {
				return true
			}
			if td := g.textures[tk].data; td != nil && td.revision.Load() != tk.src.revision.Load() {
				return true
			}
		}
		node := g.geometries[key]
		if node == nil {
			return true
		}
		if st.indexCount(geom) > 0 {
			slot := slotMesh
			if mapped(*geom) {
				slot = slotTextured
			}
			if node.batches[slot].buffer == nil {
				return true
			}
		}
		if allMatTexLive && mapped(*geom) && st.indexCount(geom) > 0 {
			if g.materialBindLayout == nil || (geom.Material.layered() && g.arrayMaterialBindLayout == nil) {
				return true
			}
			if mk := g.materialKey(geom.Material, aniso); !mk.complete() || g.materialBinds[mk] == nil {
				return true
			}
		}
		wantSets := max(1, len(node.sets)+wantSetsPerKey[key]-node.warmSets)
		if geom.GPUBoxes == nil && geom.GPUPoints == nil && len(node.sets) < wantSets {
			return true
		}
		if geom.hasOutline() && geom.Outline.Crease > 0 && st.indexCount(geom) >= 3 && st.posed == nil && geom.Displacement == nil {
			if node.lookupCrease(g.shared, staticCreaseKey(geom, st)) == nil {
				return true
			}
		}
		return false
	}

	releaseCPU := g.shared != nil && g.shared.releaseCPU.Load()
	skipReleased := g.shared != nil && g.shared.skipReleasedCPU.Load()
	uploadOne := func(key geometryKey, geom Geometry, st *geometryState, nodeID NodeID, nodeName string) (int64, error) {
		var itemBytes int64
		keys, sk, hasSprite, texNeeded := drawTextureKeys(&keyBuf, &geom, st, aniso)
		if texNeeded && (g.materialBindLayout == nil || g.spriteBindLayout == nil || g.textureLayout == nil || g.spriteLayout == nil) {
			if err := g.ensureTexturePipelines(dev); err != nil {
				return 0, err
			}
		}
		allMatTexLive := true
		for _, tk := range keys {
			if tk.src == nil {
				continue
			}
			if tk.src.shader != "" || tk.src.external.Load() != nil {
				if g.shared != nil {
					g.shared.deferredGPUTextures.Add(1)
				}
				continue
			}
			if !texStillLive(tk.src) {
				allMatTexLive = false
				continue
			}
			tb, err := g.ensureUploadedTexture(dev, nil, tk, sceneID, manual, &usedExternal)
			if err != nil {
				if errors.Is(err, ErrCPUReleased) {
					return itemBytes, cpuReleasedTextureError(nodeID, nodeName, tk.src)
				}
				return itemBytes, err
			}
			itemBytes += tb
		}
		if hasSprite && sk.src != nil && sk.src.shader == "" && sk.src.external.Load() == nil && texStillLive(sk.src) {
			if t := g.textures[sk]; t != nil {
				if err := t.ensureSpriteBind(dev, g.spriteBindLayout); err != nil {
					return itemBytes, err
				}
			}
		}
		node, gb, err := g.ensureGeometryNode(dev, key, geom, st, sceneID, manual)
		itemBytes += gb
		if err != nil {
			if errors.Is(err, ErrCPUReleased) {
				return itemBytes, cpuReleasedNodeSharedError(nodeID, nodeName, st.shared)
			}
			return itemBytes, err
		}
		if geom.GPUBoxes == nil && geom.GPUPoints == nil {
			wantTotal := max(1, node.used+wantSetsPerKey[key])
			if wantTotal > node.warmSets {
				savedUsed := node.used
				node.used = len(node.sets)
				for len(node.sets) < wantTotal {
					set, err := g.instanceSet(dev, node, 1)
					if err != nil {
						node.used = savedUsed
						return itemBytes, err
					}
					if err := g.bindPoints(dev, node, set, false); err != nil {
						node.used = savedUsed
						return itemBytes, err
					}
					itemBytes += instanceRecordSize
					if g.shared != nil {
						g.shared.stageUploadBytes.Add(instanceRecordSize)
					}
				}
				node.used = savedUsed
				node.warmSets = len(node.sets)
			}
		}
		if geom.hasOutline() && geom.Outline.Crease > 0 && st.indexCount(&geom) >= 3 && st.posed == nil && geom.Displacement == nil {
			cb, cErr := g.ensureStaticCrease(dev, node, &geom, st)
			itemBytes += cb
			if cErr != nil {
				if errors.Is(cErr, ErrCPUReleased) {
					return itemBytes, cpuReleasedResourceError(nodeID, nodeName, "crease", nil, st.shared)
				}
				return itemBytes, cErr
			}
		}
		if allMatTexLive && mapped(geom) && st.indexCount(&geom) > 0 {
			if geom.Material.layered() {
				if err := g.ensureArrayTexturePipelines(dev); err != nil {
					return itemBytes, err
				}
				if _, err := g.ensureLayerBuffer(dev, geom.Material); err != nil {
					return itemBytes, err
				}
			}
			if mk := g.materialKey(geom.Material, aniso); mk.complete() {
				if _, err := g.ensureMaterialBind(dev, geom.Material, aniso); err != nil {
					return itemBytes, err
				}
			}
		}
		if releaseCPU {
			var flowMap *Texture
			if geom.Material != nil && geom.Material.Normal.Flow.Map != nil {
				flowMap = geom.Material.Normal.Flow.Map.texture
			}
			for _, tk := range keys {
				if tk.src != nil && tk.src != flowMap && texStillLive(tk.src) {
					tk.src.releaseCPU(g.shared)
				}
			}
			if st.posed == nil && geom.Displacement == nil && st.cpu != nil {
				st.cpu.release(g.shared)
			}
		}
		return itemBytes, nil
	}

	// What the call may read of volumes' sources: as much as it may upload,
	// for all its draws together.
	volumeReads := budgetBytes
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		d := &f.Draws[i]
		if d.Geometry.GPUBoxes != nil || d.Geometry.GPUPoints != nil {
			continue
		}
		if v := d.Geometry.Volume; v != nil {
			// A volume's upload is its texture, held by its own identity.
			if v.id == 0 {
				continue
			}
			if g.volumes.held[v] == nil && budgetBytes > 0 && uploadedBytes >= budgetBytes {
				remaining++
				continue
			}
			h, added, err := g.holdVolume(dev, v)
			uploadedBytes += added
			if err != nil {
				return uploadedBytes, remaining, err
			}
			if next := d.Geometry.VolumeNext; v.blendsToward(next) {
				if g.volumes.held[next] == nil && budgetBytes > 0 && uploadedBytes >= budgetBytes {
					remaining++
				} else {
					n, added, err := g.holdVolume(dev, next)
					uploadedBytes += added
					if err != nil {
						return uploadedBytes, remaining, err
					}
					if sceneID != 0 {
						n.owner.addScene(sceneID)
					} else {
						n.owner.manual = true
					}
				}
			}
			if h.shared.bricks != nil {
				// The bricks the frame's camera can show, if it has one, and
				// every brick otherwise, as far as the budget of bytes goes.
				allowance := int64(math.MaxInt64)
				if budgetBytes > 0 {
					allowance = max(0, budgetBytes-uploadedBytes)
				}
				c, ok := newVolumeCaster(&f, d, f.Width, f.Height)
				loaded, err := g.loadBricks(dev, v, h, &c, ok, &f, d, true, &allowance, &volumeReads)
				uploadedBytes += loaded.uploaded
				if err == nil {
					err = loaded.err
				}
				if err != nil {
					return uploadedBytes, remaining, err
				}
				if loaded.remaining > 0 {
					remaining++
				}
			}
			if l := d.Geometry.VolumeLabels; l != nil && l.size == v.size {
				left := int64(math.MaxInt64)
				if budgetBytes > 0 {
					left = budgetBytes - uploadedBytes
				}
				_, added, ready, err := g.holdLabels(dev, v, l, left)
				uploadedBytes += added
				if err != nil {
					return uploadedBytes, remaining, err
				}
				if !ready {
					remaining++
				}
			}
			if sceneID != 0 {
				h.owner.addScene(sceneID)
			} else {
				h.owner.manual = true
			}
			continue
		}
		key := frameGeometryKey(f, i)
		if !geomStillLive(key) {
			continue
		}
		if !itemNeedsUpload(key, &d.Geometry, &d.state) {
			// Ensure scene ownership is recorded even when shared cache already held it.
			if sceneID != 0 {
				if node := g.geometries[key]; node != nil {
					node.owner.addScene(sceneID)
				}
			}
			continue
		}
		if budgetBytes > 0 && uploadedBytes >= budgetBytes {
			remaining++
			continue
		}
		added, err := uploadOne(key, d.Geometry, &d.state, d.Node, d.Name)
		uploadedBytes += added
		if err != nil {
			if errors.Is(err, ErrCPUReleased) && skipReleased {
				g.shared.skippedReleasedCPU.Add(1)
				continue
			}
			return uploadedBytes, remaining, err
		}
	}

	for idx := range f.extraUploads {
		ex := &f.extraUploads[idx]
		if !geomStillLive(ex.key) {
			continue
		}
		if !itemNeedsUpload(ex.key, &ex.geom, &ex.state) {
			if sceneID != 0 {
				if node := g.geometries[ex.key]; node != nil {
					node.owner.addScene(sceneID)
				}
			}
			continue
		}
		if budgetBytes > 0 && uploadedBytes >= budgetBytes {
			remaining++
			continue
		}
		added, err := uploadOne(ex.key, ex.geom, &ex.state, ex.node, ex.name)
		uploadedBytes += added
		if err != nil {
			if errors.Is(err, ErrCPUReleased) && skipReleased {
				g.shared.skippedReleasedCPU.Add(1)
				continue
			}
			return uploadedBytes, remaining, err
		}
	}

	g.settleLabels(&f, true)
	return uploadedBytes, remaining, nil
}

func estimatedTextureUploadBytes(tk textureKey) int64 {
	src := tk.src
	if src == nil || src.shader != "" || src.external.Load() != nil {
		return 0
	}
	if len(src.hdr) > 0 {
		var total int64
		for _, lv := range src.hdr {
			total += int64(lv.width * lv.height * 8)
		}
		return total
	}
	if tk.fullSize || src.noMipmaps || (src.gpuMipmaps && !tk.cutout) {
		return int64(src.width * src.height * 4)
	}
	var total int64
	for mw, mh := max(1, src.width), max(1, src.height); ; {
		total += int64(mw * mh * 4)
		if mw == 1 && mh == 1 {
			return total
		}
		mw = max(1, mw>>1)
		mh = max(1, mh>>1)
	}
}

func estimatedGeometryBaseBytes(geom *Geometry, st *geometryState) int64 {
	var total int64
	nPoints := st.pointCount(geom)
	total += int64(nPoints) * pointRecord
	total += int64(st.boxCount(geom)) * 48
	total += int64(st.lineCount(geom)) * 48
	total += int64(st.arrowCount(geom)) * 48
	if geom.DropShadow.Strength > 0 && geom.Bounds.IsValid() {
		total += 48
	}
	if nIdx := st.indexCount(geom); nIdx > 0 {
		meshBytes := int64(nIdx) * 48
		if mapped(*geom) && st.isExtended(geom) {
			meshBytes *= 2
		}
		total += meshBytes
	}
	if geom.PointStyle.Shape == GaussianPoint && nPoints > 0 {
		compact, p := compactGaussians(geom.PointStyle), geom.GaussianSHPalette
		shBytes := int64(4 * shHeaderFloats)
		if !compact {
			shBytes += int64(len(geom.GaussianSH)) * 12
			if p != nil {
				shBytes += int64(len(p.Coefficients)) * 12
			}
		}
		total += shBytes
	}
	if !(geom.PointStyle.Shape == GaussianPoint && !geom.PointStyle.Precise || geom.PointStyle.Texture == nil && geom.PointStyle.Shape != GaussianPoint) {
		total += int64(nPoints) * 48
	}
	if compactGaussians(geom.PointStyle) {
		total += int64(nPoints) * 24
	}
	if (compactGaussians(geom.PointStyle) || geom.GaussianSHPalette != nil) && len(geom.GaussianSH) > 0 {
		compact, p := compactGaussians(geom.PointStyle), geom.GaussianSHPalette
		labelsAt, paletteAt := shLayout(geom)
		var size int
		if p == nil {
			size = (3*len(geom.GaussianSH) + 3) &^ 3
		} else {
			size = (2*nPoints+3)&^3 + labelsAt
			if compact {
				size = (paletteAt + 3*len(p.Coefficients) + 3) &^ 3
			}
		}
		total += int64(size)
	}
	if geom.Clusters != nil && geom.PointStyle.Blend == AlphaBlend {
		total += int64(len(geom.Clusters.Order)) * 4
	}
	return total
}

func (g *gpuRenderer) uploadRemaining(f Frame) (remainingBytes int64, remainingItems int, err error) {
	var newestLive *sceneLiveSet
	if f.sceneLive != nil && g.sceneLiveSeen != nil {
		newestLive = g.sceneLiveSeen[f.sceneLive.sceneID]
	}
	staleSnapshot := newestLive != nil && f.sceneLive != nil && newestLive.seq > f.sceneLive.seq
	geomStillLive := func(key geometryKey) bool {
		if !staleSnapshot {
			return true
		}
		_, ok := newestLive.geoms[key]
		return ok
	}
	texStillLive := func(src *Texture) bool {
		if src == nil {
			return false
		}
		if !staleSnapshot || isStandInTexture(src) {
			return true
		}
		_, ok := newestLive.texs[src]
		return ok
	}

	if g.uploadSeenGroups == nil {
		g.uploadSeenGroups = make(map[uploadSetGroup]bool, max(16, len(f.Draws)))
	} else {
		clear(g.uploadSeenGroups)
	}
	if g.uploadWantSets == nil {
		g.uploadWantSets = make(map[geometryKey]int, max(16, len(f.Draws)/2+1))
	} else {
		clear(g.uploadWantSets)
	}
	if g.uploadCountedTex == nil {
		g.uploadCountedTex = make(map[sharedTexDataKey]bool, 32)
	} else {
		clear(g.uploadCountedTex)
	}
	if g.uploadCountGeom == nil {
		g.uploadCountGeom = make(map[geometryKey]uint8, max(16, len(f.Draws)/2+1))
	} else {
		clear(g.uploadCountGeom)
	}

	aniso := f.anisotropy()
	var keyBuf [7]textureKey

	for pos := range f.Draws {
		i := f.drawIndex(pos)
		d := &f.Draws[i]
		if d.Geometry.GPUBoxes != nil || d.Geometry.GPUPoints != nil || d.Geometry.Volume != nil {
			continue
		}
		k := frameGeometryKey(f, i)
		if !geomStillLive(k) {
			continue
		}
		if d.transparent() || d.blendedPoints() {
			g.uploadWantSets[k]++
			continue
		}
		sg := uploadSetGroup{key: k}
		if d.Geometry.Material != nil {
			sg.base = baseMap(d.Geometry.Material)
			sg.norm = normalMap(d.Geometry.Material)
			sg.layers = d.Geometry.Material.Layers
			sg.doubleSided = d.Geometry.Material.DoubleSided
		}
		if !g.uploadSeenGroups[sg] {
			g.uploadSeenGroups[sg] = true
			g.uploadWantSets[k]++
		}
	}
	for idx := range f.extraUploads {
		ex := &f.extraUploads[idx]
		if !geomStillLive(ex.key) {
			continue
		}
		if g.uploadWantSets[ex.key] < 1 {
			g.uploadWantSets[ex.key] = 1
		}
	}

	const (
		geomFlagBase uint8 = 1 << 0
		geomFlagMesh uint8 = 1 << 1
		geomFlagTex  uint8 = 1 << 2
		geomFlagSets uint8 = 1 << 3
	)

	inspectItem := func(key geometryKey, geom *Geometry, st *geometryState) {
		if !geomStillLive(key) {
			return
		}
		keys, _, _, _ := drawTextureKeys(&keyBuf, geom, st, aniso)
		allMatTexLive := true
		needs := false
		for _, tk := range keys {
			if tk.src == nil || tk.src.shader != "" || tk.src.external.Load() != nil {
				continue
			}
			if !texStillLive(tk.src) {
				allMatTexLive = false
				continue
			}
			curRev := tk.src.revision.Load()
			if g.textures != nil {
				if gt := g.textures[tk]; gt != nil && (gt.data == nil || gt.data.revision.Load() == curRev) {
					continue
				}
			}
			needs = true
			dk := sharedTexDataKey{src: tk.src, cutout: tk.cutout, fullSize: tk.fullSize}
			if !g.uploadCountedTex[dk] {
				g.uploadCountedTex[dk] = true
				upToDate := false
				if g.shared != nil {
					g.shared.mu.Lock()
					if td := g.shared.texData[dk]; td != nil && td.revision.Load() == curRev {
						upToDate = true
					}
					g.shared.mu.Unlock()
				}
				if !upToDate {
					remainingBytes += estimatedTextureUploadBytes(tk)
				}
			}
		}

		var node *gpuGeometry
		if g.geometries != nil {
			node = g.geometries[key]
		}
		var sharedNode *sharedGeometry
		if node != nil {
			sharedNode = node.shared
		} else if g.shared != nil {
			g.shared.mu.Lock()
			if sg := g.shared.geometries[key]; sg != nil && (!key.manual || sg.manual == manualSig(*geom)) {
				sharedNode = sg
			}
			g.shared.mu.Unlock()
		}

		flags := g.uploadCountGeom[key]
		if node == nil {
			needs = true
			if sharedNode == nil && flags&geomFlagBase == 0 {
				flags |= geomFlagBase
				if st.indexCount(geom) > 0 {
					if mapped(*geom) {
						flags |= geomFlagTex
					} else {
						flags |= geomFlagMesh
					}
				}
				remainingBytes += estimatedGeometryBaseBytes(geom, st)
			}
		}
		if nIdx := st.indexCount(geom); nIdx > 0 {
			slot := slotMesh
			slotFlag := geomFlagMesh
			if mapped(*geom) {
				slot = slotTextured
				slotFlag = geomFlagTex
			}
			hasSlot := (node != nil && node.batches[slot].buffer != nil) || (sharedNode != nil && sharedNode.batches[slot].buffer != nil)
			if !hasSlot {
				needs = true
				if flags&slotFlag == 0 {
					flags |= slotFlag
					slotBytes := int64(nIdx) * 48
					if slot == slotTextured && st.isExtended(geom) {
						slotBytes *= 2
					}
					remainingBytes += slotBytes
				}
			}
		}
		if allMatTexLive && mapped(*geom) && st.indexCount(geom) > 0 {
			if g.materialBindLayout == nil || geom.Material.layered() && g.arrayMaterialBindLayout == nil {
				needs = true
			} else if mk := g.materialKey(geom.Material, aniso); mk.complete() && (g.materialBinds == nil || g.materialBinds[mk] == nil) {
				needs = true
			}
		}
		if geom.GPUBoxes == nil && geom.GPUPoints == nil {
			curSets, warmSets, curUsed := 0, 0, 0
			if node != nil {
				curSets, warmSets, curUsed = len(node.sets), node.warmSets, node.used
			}
			wantSets := max(1, curSets+g.uploadWantSets[key]-warmSets)
			if curSets < wantSets {
				needs = true
			}
			if flags&geomFlagSets == 0 {
				flags |= geomFlagSets
				wantTotal := max(1, curUsed+g.uploadWantSets[key])
				if wantTotal > warmSets && curSets < wantTotal {
					remainingBytes += int64(wantTotal-curSets) * instanceRecordSize
				}
			}
		}
		// Crease edges are found when they are uploaded, so how many bytes
		// they take is not known here: they make the item one that remains,
		// and add nothing to the estimate.
		if geom.hasOutline() && geom.Outline.Crease > 0 && st.indexCount(geom) >= 3 && st.posed == nil && geom.Displacement == nil {
			if node == nil || !node.hasCrease(g.shared, staticCreaseKey(geom, st)) {
				needs = true
			}
		}
		g.uploadCountGeom[key] = flags
		if needs {
			remainingItems++
		}
	}

	var countedVolumes map[*Volume]bool
	var countedLabels map[*VolumeLabels]bool
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		d := &f.Draws[i]
		if d.Geometry.GPUBoxes != nil || d.Geometry.GPUPoints != nil {
			continue
		}
		if v := d.Geometry.Volume; v != nil {
			for _, v := range [2]*Volume{v, d.Geometry.VolumeNext} {
				if v == nil || v.id == 0 || countedVolumes[v] {
					continue
				}
				if countedVolumes == nil {
					countedVolumes = make(map[*Volume]bool)
				}
				countedVolumes[v] = true
				bytes, items := g.volumeRemaining(v)
				remainingBytes += bytes
				remainingItems += items
			}
			if l := d.Geometry.VolumeLabels; l != nil && l.size == v.size && !countedLabels[l] {
				if countedLabels == nil {
					countedLabels = make(map[*VolumeLabels]bool)
				}
				countedLabels[l] = true
				if bytes := g.labelsRemaining(l); bytes > 0 {
					remainingBytes += bytes
					remainingItems++
				}
			}
			continue
		}
		inspectItem(frameGeometryKey(f, i), &d.Geometry, &d.state)
	}
	for idx := range f.extraUploads {
		ex := &f.extraUploads[idx]
		inspectItem(ex.key, &ex.geom, &ex.state)
	}
	return remainingBytes, remainingItems, nil
}

func (g *gpuRenderer) uploadPinnedTexture(dev *wgpu.Device, tex *Texture) (int64, error) {
	if tex == nil || !tex.valid() {
		return 0, fmt.Errorf("nt3d: invalid texture")
	}
	if tex.shader != "" || tex.external.Load() != nil {
		return 0, fmt.Errorf("nt3d: UploadTexture requires an image texture, not a procedural or external texture")
	}
	t0 := time.Now()
	prevStaging := g.stagingUpload
	g.stagingUpload = true
	var uploaded int64
	defer func() {
		g.stagingUpload = prevStaging
		if uploaded > 0 && g.shared != nil {
			g.shared.stageUploadNanos.Add(max(1, time.Since(t0).Nanoseconds()))
		}
	}()
	if g.shared != nil {
		g.shared.drainDeferredReleases()
	}
	if g.textures == nil {
		g.textures = make(map[textureKey]*gpuTexture)
	}
	var usedExternal map[externalKey]bool
	key := textureKey{src: tex, aniso: MaxAnisotropy}
	tb, err := g.ensureUploadedTexture(dev, nil, key, 0, false, &usedExternal)
	if err != nil {
		return 0, err
	}
	uploaded = tb
	if t := g.textures[key]; t != nil {
		t.owner.userPin = true
	}
	if g.shared != nil && g.shared.releaseCPU.Load() {
		tex.releaseCPU(g.shared)
	}
	return uploaded, nil
}

func (g *gpuRenderer) releasePinnedTexture(tex *Texture) {
	allEmpty := true
	for key, t := range g.textures {
		if key.src != tex {
			continue
		}
		if t.owner.userPin {
			t.owner.userPin = false
		}
		if t.owner.empty() {
			g.releaseBindsUsingTexture(t)
			t.release()
			delete(g.textures, key)
		} else {
			allEmpty = false
		}
	}
	if allEmpty && g.shared != nil {
		g.shared.enqueueReleasedTexCleanup(tex.ensureID())
		g.shared.drainDeferredReleases()
	}
}

func (g *gpuRenderer) uploadPinnedSharedGeometry(dev *wgpu.Device, sg *SharedGeometry) (int64, error) {
	if sg == nil {
		return 0, errors.New("nt3d: nil shared geometry")
	}
	t0 := time.Now()
	prevStaging := g.stagingUpload
	g.stagingUpload = true
	var uploaded int64
	defer func() {
		g.stagingUpload = prevStaging
		if uploaded > 0 && g.shared != nil {
			g.shared.stageUploadNanos.Add(max(1, time.Since(t0).Nanoseconds()))
		}
	}()
	if g.geometries == nil {
		g.geometries = make(map[geometryKey]*gpuGeometry)
	}
	if g.shared != nil {
		g.shared.drainDeferredReleases()
	}
	if g.textures == nil {
		g.textures = make(map[textureKey]*gpuTexture)
	}
	if g.materialBinds == nil {
		g.materialBinds = make(map[materialBindKey]*wgpu.BindGroup)
	}
	stored := sg.stored()
	geom, st := stored.Geometry, stored.geometryState
	var keyBuf [7]textureKey
	var usedExternal map[externalKey]bool
	keys, _, _, texNeeded := drawTextureKeys(&keyBuf, &geom, &st, MaxAnisotropy)
	if texNeeded && (g.materialBindLayout == nil || g.spriteBindLayout == nil || g.textureLayout == nil || g.spriteLayout == nil) {
		if err := g.ensureTexturePipelines(dev); err != nil {
			return 0, err
		}
	}
	for _, tk := range keys {
		if tk.src == nil || tk.src.shader != "" || tk.src.external.Load() != nil {
			continue
		}
		tb, err := g.ensureUploadedTexture(dev, nil, tk, 0, false, &usedExternal)
		if err != nil {
			return uploaded, err
		}
		uploaded += tb
		if !isStandInTexture(tk.src) {
			if t := g.textures[tk]; t != nil {
				t.owner.userPin = true
			}
		}
	}
	key := geometryKey{shared: sg.id}
	node, gb, err := g.ensureGeometryNode(dev, key, geom, &st, 0, false)
	uploaded += gb
	if err != nil {
		if errors.Is(err, ErrCPUReleased) {
			return uploaded, cpuReleasedNodeSharedError(0, "", sg)
		}
		return uploaded, err
	}
	node.owner.userPin = true
	if node.warmSets < 1 {
		savedUsed := node.used
		node.used = len(node.sets)
		if len(node.sets) < 1 {
			set, err := g.instanceSet(dev, node, 1)
			if err != nil {
				node.used = savedUsed
				return uploaded, err
			}
			if err := g.bindPoints(dev, node, set, false); err != nil {
				node.used = savedUsed
				return uploaded, err
			}
			uploaded += instanceRecordSize
			if g.shared != nil {
				g.shared.stageUploadBytes.Add(instanceRecordSize)
			}
		}
		node.used = savedUsed
		node.warmSets = len(node.sets)
	}
	if geom.hasOutline() && geom.Outline.Crease > 0 && st.indexCount(&geom) >= 3 && geom.Displacement == nil {
		cb, cErr := g.ensureStaticCrease(dev, node, &geom, &st)
		uploaded += cb
		if cErr != nil {
			if errors.Is(cErr, ErrCPUReleased) {
				return uploaded, cpuReleasedResourceError(0, "", "crease", nil, sg)
			}
			return uploaded, cErr
		}
	}
	if g.shared != nil && g.shared.releaseCPU.Load() {
		var flowMap *Texture
		if geom.Material != nil && geom.Material.Normal.Flow.Map != nil {
			flowMap = geom.Material.Normal.Flow.Map.texture
		}
		for _, tk := range keys {
			if tk.src != nil && tk.src != flowMap {
				tk.src.releaseCPU(g.shared)
			}
		}
		if st.cpu != nil && geom.Displacement == nil {
			st.cpu.release(g.shared)
		}
	}
	return uploaded, nil
}

func (g *gpuRenderer) releasePinnedSharedGeometry(sg *SharedGeometry) {
	if g.geometries == nil {
		return
	}
	key := geometryKey{shared: sg.id}
	node := g.geometries[key]
	if node == nil || !node.owner.userPin {
		return
	}
	node.owner.userPin = false
	if node.owner.empty() {
		node.release(g.shared)
		delete(g.geometries, key)
		if g.shared != nil {
			g.shared.enqueueReleasedGeomCleanup(sg.id)
			g.shared.drainDeferredReleases()
		}
	}
}

// instanceReach is how many other draws may follow an instanced group before
// it stops taking instances drawn after them; see joins in prepare.
const instanceReach = 64

// instanceSet takes a geometry's next set for this frame, sized for n
// instances.
func (g *gpuRenderer) instanceSet(dev *wgpu.Device, node *gpuGeometry, n int) (*instanceSet, error) {
	if node.used == len(node.sets) {
		node.sets = append(node.sets, &instanceSet{})
	}
	s := node.sets[node.used]
	node.used++
	if s.capacity >= n {
		size := uint64(s.capacity) * instanceRecordSize
		for kind, b := range node.batches {
			if b.buffer == nil || kind == slotPoint || s.binds[kind] != nil {
				continue
			}
			entries := []wgpu.BindGroupEntry{{Binding: 0, Buffer: g.uniform, Size: uniformSize}, {Binding: 1, Buffer: b.buffer, Size: b.size}, {Binding: 2, Buffer: s.transform, Size: size}}
			bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.bindLayout, Entries: entries})
			if err != nil {
				return nil, err
			}
			s.binds[kind] = bind
		}
		return s, nil
	}
	// The set is empty until its buffer and every bind group exist: one
	// that fails is tried again next frame, not drawn from half made.
	capacity := max(n, 2*s.capacity)
	s.release()
	*s = instanceSet{}
	next := instanceSet{}
	size := uint64(capacity) * instanceRecordSize
	var err error
	if next.transform, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: size, Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst}); err != nil {
		return nil, err
	}
	for kind, b := range node.batches {
		if b.buffer == nil {
			continue
		}
		if kind == slotPoint {
			continue // Points bind by the frame's sort: bindPoints.
		}
		entries := []wgpu.BindGroupEntry{{Binding: 0, Buffer: g.uniform, Size: uniformSize}, {Binding: 1, Buffer: b.buffer, Size: b.size}, {Binding: 2, Buffer: next.transform, Size: size}}
		if next.binds[kind], err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.bindLayout, Entries: entries}); err != nil {
			next.release()
			return nil, err
		}
	}
	next.capacity = capacity
	*s = next
	return s, nil
}

// bindPoints makes a set's point bind group, unless the one it has binds
// the order and run table it should: the sort's for a sorted draw, the
// stand-ins otherwise. The sort's buffers are made again when they grow,
// so a group of an older generation, or over another run table, is too.
func (g *gpuRenderer) bindPoints(dev *wgpu.Device, node *gpuGeometry, s *instanceSet, sorted bool) error {
	b := node.batches[slotPoint]
	if b.buffer == nil {
		return nil
	}
	order, orderSize, runs := g.zeros, uint64(4), g.zeroRun
	if sorted {
		order, runs = g.sort.payload[g.sort.final], g.sort.runs
		orderSize = order.Size()
	}
	if s.binds[slotPoint] != nil && s.order == order && s.runs == runs && s.generation == g.sort.generation {
		return nil
	}
	if s.binds[slotPoint] != nil {
		s.binds[slotPoint].Release()
		s.binds[slotPoint] = nil
	}
	entries := []wgpu.BindGroupEntry{{Binding: 0, Buffer: g.uniform, Size: uniformSize}, {Binding: 1, Buffer: g.zeros, Size: 48}, {Binding: 2, Buffer: s.transform, Size: uint64(s.capacity) * instanceRecordSize}, {Binding: 3, Buffer: b.buffer, Size: b.size}, {Binding: 4, Buffer: order, Size: orderSize}}
	sh, shSize := g.zeros, uint64(4*shHeaderFloats)
	if node.sh.buffer != nil {
		sh, shSize = node.sh.buffer, node.sh.size
	}
	entries = append(entries, wgpu.BindGroupEntry{Binding: 5, Buffer: sh, Size: shSize}, wgpu.BindGroupEntry{Binding: 6, Buffer: runs, Size: 16})
	// Compact Gaussians' half axes and SH bytes; zeros for other points.
	for i, b := range []gpuBatch{node.axes, node.shBytes} {
		entry := wgpu.BindGroupEntry{Binding: uint32(7 + i), Buffer: g.zeros, Size: 48}
		if b.buffer != nil {
			entry.Buffer, entry.Size = b.buffer, b.size
		}
		entries = append(entries, entry)
	}
	if node.sprite.buffer != nil {
		entries[1] = wgpu.BindGroupEntry{Binding: 1, Buffer: node.sprite.buffer, Size: node.sprite.size}
	}
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.pointBindLayout, Entries: entries})
	if err != nil {
		return err
	}
	s.binds[slotPoint], s.order, s.runs, s.generation = bind, order, runs, g.sort.generation
	return nil
}

func pbrParams(m *Material, linear bool) ([4]float32, float32) {
	if !pbrActive(m) {
		return [4]float32{}, 0
	}
	_, factor, packed := dielectricSpecular(m, linear)
	f0OrFactor := dielectricF0(m) + 1
	if packed > 0 {
		f0OrFactor = factor + 1
	}
	return [4]float32{m.PBR.Metallic, m.PBR.Roughness, f0OrFactor, occlusionStrength(m)}, packed
}

// writeTransforms writes a draw's instance transforms, when they changed.
func (g *gpuRenderer) writeTransforms(dev *wgpu.Device, s *instanceSet, f Frame, members []int) error {
	if cap(g.transformScratch) < len(members) {
		g.transformScratch = make([]transformState, len(members))
	}
	states := g.transformScratch[:len(members)]
	clipped := false
	for k, i := range members {
		d := &f.Draws[i]
		m := d.Geometry.Material
		var st transformState
		st.world = d.world()
		st.tag = pickTag(i)
		st.optics = opticalParams(m, d.Geometry.PointStyle)
		var specPacked float32
		st.pbr, specPacked = pbrParams(m, f.Linear)
		st.coat = coatParams(m)
		st.sheen = sheenParams(m, f.Linear)
		em := emissiveFactor(m, f.Linear)
		st.emissive = [4]float32{em[0], em[1], em[2], specPacked}
		st.uv = uvParams(m)
		st.outline = d.Geometry.Outline
		st.unlit = m != nil && m.unlit()
		st.normalStrength = m.normalStrength()
		st.toon = toonParams(m)
		st.pointToon = d.Geometry.PointStyle.ToonBands
		if m != nil && m.Phong.Specular > 0 && !m.unlit() {
			st.specular, st.shininess = m.Phong.Specular, m.shininess()
		}
		if m != nil && !m.unlit() {
			st.reflectivity = m.Phong.Reflectivity
		}
		if mapped(d.Geometry) {
			st.procedural = baseMap(m).shader != ""
		}
		if d.isExtended() {
			st.extension = uint32(d.indexCount())
		}
		if set, ok := g.clipSets.index(d.Clip, d.ClipCap); ok {
			st.clipSet = uint32(set)
		}
		st.onTop = d.OnTop
		clipped = clipped || st.clipSet != 0
		states[k] = st
	}
	s.clipped = clipped
	if slices.Equal(states, s.last) {
		return nil
	}
	need := instanceRecordSize * len(states)
	if cap(g.transformBytes) < need {
		g.transformBytes = make([]byte, 0, need)
	}
	data := g.transformBytes[:0]
	for i := range states {
		st := &states[i]
		data = appendTransformRecordWithNormal(data, st.world, st.specular, st.shininess, st.reflectivity, st.normalStrength, st.procedural, st.tag, st.outline, st.unlit, st.extension, st.optics, st.toon, st.pointToon, st.pbr, st.emissive, st.coat, st.sheen, st.uv)
		if st.clipSet != 0 || st.onTop {
			// The record's normal[3].z: the procedural flag, twice the clip
			// set, 32 for on top, and 64 for unlit.
			at := len(data) - instanceRecordSize + instanceClipOffset
			flags := math.Float32frombits(binary.LittleEndian.Uint32(data[at:])) + 2*float32(st.clipSet)
			if st.onTop {
				flags += 32
			}
			binary.LittleEndian.PutUint32(data[at:], math.Float32bits(flags))
		}
	}
	g.transformBytes = data
	if cap(s.last) < len(states) {
		s.last = slices.Clone(states)
	} else {
		s.last = s.last[:len(states)]
		copy(s.last, states)
	}
	return dev.Queue().WriteBuffer(s.transform, 0, data)
}

func appendTransformRecord(data []byte, world nt3dmath.Mat4, specular, shininess, reflectivity float32, procedural bool, tag uint32, outline OutlineStyle, unlit bool, extension uint32, optics [8]float32, toon ToonStyle, pointToon int, pbr [4]float32, emissive [4]float32, coat [4]float32, sheen [4]float32, uv [4]float32) []byte {
	return appendTransformRecordWithNormal(data, world, specular, shininess, reflectivity, 0, procedural, tag, outline, unlit, extension, optics, toon, pointToon, pbr, emissive, coat, sheen, uv)
}

func appendTransformRecordWithNormal(data []byte, world nt3dmath.Mat4, specular, shininess, reflectivity, normalStrength float32, procedural bool, tag uint32, outline OutlineStyle, unlit bool, extension uint32, optics [8]float32, toon ToonStyle, pointToon int, pbr [4]float32, emissive [4]float32, coat [4]float32, sheen [4]float32, uv [4]float32) []byte {
	inv, _ := world.InverseAffine()
	normal := inv.Transpose()
	normal[12], normal[13], normal[14], normal[15] = specular, shininess, 0, 0
	if procedural {
		normal[14] = 1
	}
	if unlit {
		normal[14] += 64
	}
	if outline.Units == WorldUnits {
		normal[14] += 128
	}
	normal[15] = float32(tag)
	normal[3], normal[7], normal[11] = normalStrength, float32(extension), reflectivity
	data = appendFloats(data, world[:]...)
	data = appendFloats(data, normal[:]...)
	c := outline.Color
	outlineW := outline.Width
	if outline.Units == WorldUnits {
		outlineW = -outlineW
	}
	data = appendFloats(data, float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, outlineW)
	data = appendFloats(data, optics[:]...)
	shade := toon.shade()
	data = appendFloats(data, shade[0], shade[1], shade[2], toon.Rim, float32(toon.Bands), toon.Softness, float32(pointToon), toon.ShadowSoftness)
	return appendFloats(data, pbr[0], pbr[1], pbr[2], pbr[3], emissive[0], emissive[1], emissive[2], emissive[3], coat[0], coat[1], coat[2], coat[3], sheen[0], sheen[1], sheen[2], sheen[3], uv[0], uv[1], uv[2], uv[3])
}

func transformRecord(world nt3dmath.Mat4, specular, shininess, reflectivity float32, procedural bool, tag uint32, outline OutlineStyle, unlit bool, extension uint32, optics [8]float32, toon ToonStyle, pointToon int, pbr [4]float32, emissive [4]float32, coat [4]float32, sheen [4]float32, uv [4]float32) []byte {
	return appendTransformRecord(make([]byte, 0, instanceRecordSize), world, specular, shininess, reflectivity, procedural, tag, outline, unlit, extension, optics, toon, pointToon, pbr, emissive, coat, sheen, uv)
}

func writeTransform(dev *wgpu.Device, buffer *wgpu.Buffer, world nt3dmath.Mat4, visible bool, m *Material) error {
	var specular, shininess, reflectivity float32
	if m != nil && m.Phong.Specular > 0 && !m.unlit() {
		specular, shininess = m.Phong.Specular, m.shininess()
	}
	if m != nil && !m.unlit() {
		reflectivity = m.Phong.Reflectivity
	}
	tag := uint32(0)
	if visible {
		tag = 1
	}
	pbr, specPacked := pbrParams(m, false)
	em := emissiveFactor(m, false)
	return dev.Queue().WriteBuffer(buffer, 0, transformRecord(world, specular, shininess, reflectivity, false, tag, OutlineStyle{}, m != nil && m.unlit(), 0, [8]float32{}, toonParams(m), 0, pbr, [4]float32{em[0], em[1], em[2], specPacked}, coatParams(m), sheenParams(m, false), uvParams(m)))
}

// uploadData uploads a geometry batch's records, to be bound per instance set.
func (g *gpuRenderer) uploadData(dev *wgpu.Device, b *gpuBatch, data []byte, record int) error {
	if len(data) == 0 {
		return nil
	}
	if err := g.checkUpload(len(data)); err != nil {
		return err
	}
	var err error
	b.buffer, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(data)), Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if err = dev.Queue().WriteBuffer(b.buffer, 0, data); err != nil {
		return err
	}
	b.count, b.size = uint32(len(data)/record), uint64(len(data))
	return nil
}

func (g *gpuRenderer) uploadBatch(dev *wgpu.Device, b *gpuBatch, data []byte, transform *wgpu.Buffer) error {
	if len(data) == 0 {
		return nil
	}
	if err := g.checkUpload(len(data)); err != nil {
		return err
	}
	var err error
	b.buffer, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(data)), Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if err = dev.Queue().WriteBuffer(b.buffer, 0, data); err != nil {
		return err
	}
	b.bind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.bindLayout, Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: g.uniform, Size: uniformSize}, {Binding: 1, Buffer: b.buffer, Size: uint64(len(data))}, {Binding: 2, Buffer: transform, Size: instanceRecordSize}}})
	if err != nil {
		return err
	}
	b.count, b.size = uint32(len(data)/48), uint64(len(data))
	return nil
}

func appendMeshRecords(dst []byte, flowScratch []UV, geom Geometry, st *geometryState) ([]byte, []UV) {
	if len(geom.Indices) == 0 {
		return dst, flowScratch
	}
	needed := len(geom.Indices) * 48
	if extended(geom) {
		needed *= 2
	}
	if cap(dst)-len(dst) < needed {
		next := make([]byte, len(dst), len(dst)+needed)
		copy(next, dst)
		dst = next
	}
	blended := transparent(&geom)
	var outlineCodes []uint32
	if st.posed == nil && st.splitOutlines(&geom) {
		outlineCodes = outlineNormalsWithLayers(geom.Vertices, geom.Layer)
	}
	isMapped := mapped(geom)
	isExt := isMapped && extended(geom)
	for _, index := range geom.Indices {
		v := geom.Vertices[index]
		var outlineCode uint32
		if outlineCodes != nil {
			outlineCode = outlineCodes[index]
		}
		// Opaque triangles are wholly opaque; transparent ones carry their
		// vertices' alpha, where a mesh's radius or a texture's cutout
		// threshold would be.
		opacity := float32(1)
		if blended {
			opacity = float32(v.Color.A) / 255
		}
		if isMapped {
			// The texture gives color, so the color slot carries the cutout
			// threshold (or a transparent vertex's opacity), flags (1 repeat,
			// 2 edge-on, 4 tint, 8 extension records follow, 16 they carry
			// tangent frames, and bits 6..23 carry any smooth outline normal),
			// and, for a tint, the vertex color as a 24-bit integer, which a
			// float holds exactly.
			m, flags, cut := materialOrZero(geom.Material), int(outlineCode)<<6, geom.Material.threshold()
			if m.Normal.Repeat {
				flags |= 32
			}
			if isExt {
				flags |= 8
				if len(geom.Tangents) > 0 {
					flags |= 16
				}
			}
			if blended {
				cut = opacity
			}
			if m.Repeat {
				flags |= 1
			}
			if m.edgeOn() && m.Texture != nil {
				flags |= 2
			}
			if m.Tint || m.Texture == nil {
				flags |= 4
			}
			rgb := float32(int(v.Color.R)<<16 | int(v.Color.G)<<8 | int(v.Color.B))
			layer := float32(vertexLayer(geom.Layer, index))
			var uv UV
			if int(index) < len(geom.UV) {
				uv = geom.UV[index]
			}
			dst = appendFloats(dst, v.Position.X, v.Position.Y, v.Position.Z, uv.U, v.Normal.X, v.Normal.Y, v.Normal.Z, uv.V, cut, float32(flags), rgb, layer)
		} else {
			dst = appendFloats(dst, v.Position.X, v.Position.Y, v.Position.Z, opacity, v.Normal.X, v.Normal.Y, v.Normal.Z, 0, float32(v.Color.R)/255, float32(v.Color.G)/255, float32(v.Color.B)/255, float32(outlineCode))
		}
	}
	// Extended meshes append one record per index: normal/flow UVs in a,
	// tangent frame in b, and independent lightmap UVs in color.xy.
	if isExt {
		// Flow is fixed in the rest UV field. Resolve it once per vertex, not once
		// per repeated triangle index, when streaming a large animated grid.
		var flows []UV
		if geom.Material.Normal.Flow.Map != nil {
			if cap(flowScratch) < len(geom.Vertices) {
				flowScratch = make([]UV, len(geom.Vertices))
			}
			flows = flowScratch[:len(geom.Vertices)]
			for i := range flows {
				flows[i] = materialFlow(geom.Material, geom.UV[i])
			}
		}
		for _, i := range geom.Indices {
			uv := UV{}
			if len(geom.UV) > 0 {
				uv = geom.UV[i]
			}
			hasNormalUV := float32(0)
			if len(geom.NormalUV) > 0 {
				uv = geom.NormalUV[i]
				hasNormalUV = 1
			}
			var t Tangent
			if len(geom.Tangents) > 0 {
				t = geom.Tangents[i]
			}
			flow := UV{}
			if flows != nil {
				flow = flows[i]
			}
			lm := UV{}
			if len(geom.LightMapUV) > 0 {
				lm = geom.LightMapUV[i]
			}
			dst = appendFloats(dst, uv.U, uv.V, flow.U, flow.V, t.Direction.X, t.Direction.Y, t.Direction.Z, t.W, lm.U, lm.V, hasNormalUV, 0)
		}
	}
	return dst, flowScratch
}

func geometryData(geom Geometry, st *geometryState) (data [slotCount][]byte) {
	data, _, _ = geometryDataWithScratch(geom, st, nil, nil)
	return data
}

func geometryDataWithScratch(geom Geometry, st *geometryState, meshScratch []byte, flowScratch []UV) (data [slotCount][]byte, meshOut []byte, flowOut []UV) {
	// Each record is twelve floats; each kind is sized once, so encoding
	// allocates per kind rather than per record.
	const record = 12 * 4
	var records [slotCount]int
	records[slotPoint], records[slotBox], records[slotLine], records[slotArrow] = len(geom.Points), len(geom.Boxes), len(geom.Lines), len(geom.Arrows)
	for kind, n := range records {
		if n > 0 {
			size := record
			if kind == slotPoint {
				size = pointRecord
			}
			data[kind] = make([]byte, 0, n*size)
		}
	}
	if geom.DropShadow.Strength > 0 && geom.Bounds.IsValid() {
		data[slotDrop] = dropShadowData(&geom, st)
	}
	// Each node binds one transform; records always reference its slot zero.
	vertex := func(kind int, v Vertex, radius float32) {
		data[kind] = appendFloats(data[kind], v.Position.X, v.Position.Y, v.Position.Z, radius, v.Normal.X, v.Normal.Y, v.Normal.Z, 0, float32(v.Color.R)/255, float32(v.Color.G)/255, float32(v.Color.B)/255, 0)
	}
	// Points' radii are negative in world units.
	sign := float32(1)
	if geom.PointStyle.Units == WorldUnits {
		sign = -1
	}
	for _, p := range geom.Points {
		data[slotPoint] = appendFloats(data[slotPoint], p.Position.X, p.Position.Y, p.Position.Z, sign*p.Radius)
		data[slotPoint] = binary.LittleEndian.AppendUint32(data[slotPoint], uint32(p.Color.R)|uint32(p.Color.G)<<8|uint32(p.Color.B)<<16|uint32(p.Color.A)<<24)
	}
	meshOut, flowOut = meshScratch, flowScratch
	if len(geom.Indices) > 0 {
		slot := slotMesh
		if mapped(geom) {
			slot = slotTextured
		}
		meshOut, flowOut = appendMeshRecords(meshScratch[:0], flowScratch, geom, st)
		data[slot] = meshOut
	}
	for _, b := range geom.Boxes {
		vertex(slotBox, Vertex{b.Min, b.Size, b.Color}, 1)
	}
	for _, v := range geom.Lines {
		vertex(slotLine, v, lineWidth(geom.LineWidth))
	}
	for _, a := range geom.Arrows {
		data[slotArrow] = appendFloats(data[slotArrow], a.Start.X, a.Start.Y, a.Start.Z, lineWidth(a.Width), a.End.X, a.End.Y, a.End.Z, a.HeadSize, float32(a.Color.R)/255, float32(a.Color.G)/255, float32(a.Color.B)/255, 0)
	}
	return data, meshOut, flowOut
}

// pointRecord is the bytes of a point's record: position and radius, four
// floats, and its color as RGBA8. Other records are twelve floats.
const pointRecord = 20

// spriteData is a sprite's atlas rect, or a Precise Gaussian's float axes,
// 48 bytes a point; compact Gaussians have none (compactAxisData).
func spriteData(style PointStyle, points []Point) []byte {
	if style.Shape == GaussianPoint && !style.Precise || style.Texture == nil && style.Shape != GaussianPoint {
		return nil
	}
	data := make([]byte, 0, len(points)*48)
	for _, p := range points {
		if style.Shape == GaussianPoint {
			for _, a := range p.GaussianAxes {
				data = appendFloats(data, a.X, a.Y, a.Z, 0)
			}
			continue
		}
		r := style.spriteRect(p)
		data = appendFloats(data, r[0], r[1], r[2], r[3], 0, 0, 0, 0, 0, 0, 0, 0)
	}
	return data
}

// compactGaussians reports whether a style's Gaussians upload compact
// records: half axes and SH bytes in place of floats.
func compactGaussians(style PointStyle) bool {
	return style.Shape == GaussianPoint && !style.Precise
}

// compactAxisData is the compact Gaussians' axes, 24 bytes a splat: the
// twelve halves of packGaussianAxes, little-endian, which vs_gaussian reads
// as six words, two halves each, the low half first.
func compactAxisData(points []Point) []byte {
	data := make([]byte, 0, len(points)*24)
	for _, p := range points {
		for _, h := range packGaussianAxes(p.GaussianAxes) {
			data = binary.LittleEndian.AppendUint16(data, h)
		}
	}
	return data
}

// orderData is a cluster set's point order as little-endian words, which
// keysClustered reads ranges of.
func orderData(order []uint32) []byte {
	data := make([]byte, 0, len(order)*4)
	for _, i := range order {
		data = binary.LittleEndian.AppendUint32(data, i)
	}
	return data
}

// compactSHData is binding 8's SH bytes. Compact Gaussians store a byte a
// channel as SPZ does (packSHDC for each splat's first coefficient,
// packSHBand for the rest), in the float coefficients' order and padded to
// whole words. A palette adds each splat's 16-bit label, little-endian and
// padded to whole words, at shLayout's labelsAt; compact palettes follow
// them as packSHBand bytes, centroid-major, at paletteAt. A Precise palette
// keeps only the labels here, at byte 0, and its floats in gaussianSHData.
func compactSHData(g *Geometry) []byte {
	compact, p := compactGaussians(g.PointStyle), g.GaussianSHPalette
	if len(g.GaussianSH) == 0 || !compact && p == nil {
		return nil
	}
	labelsAt, paletteAt := shLayout(g)
	size := labelsAt
	if p != nil {
		size = (2*len(g.Points)+3)&^3 + labelsAt
		if compact {
			size = (paletteAt + 3*len(p.Coefficients) + 3) &^ 3
		}
	}
	data := make([]byte, 0, size)
	if compact {
		count := gaussianSHCount(g)
		for i, c := range g.GaussianSH {
			for _, v := range c {
				if i%count == 0 {
					data = append(data, packSHDC(v))
				} else {
					data = append(data, packSHBand(v))
				}
			}
		}
		data = padWords(data)
	}
	if p == nil {
		return data
	}
	for _, l := range g.GaussianSHLabels {
		data = binary.LittleEndian.AppendUint16(data, l)
	}
	data = padWords(data)
	if compact {
		for _, c := range p.Coefficients {
			for _, v := range c {
				data = append(data, packSHBand(v))
			}
		}
		data = padWords(data)
	}
	return data
}

// padWords pads data with zeros to whole 4-byte words.
func padWords(data []byte) []byte {
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	return data
}

// shLayout is where a palette's labels and centroids sit: labelsAt is a
// byte offset in compactSHData; paletteAt is a byte offset there too for
// compact Gaussians, or a float index in gaussianSHData with Precise. Both
// are 0 without a palette.
func shLayout(g *Geometry) (labelsAt, paletteAt int) {
	if g.GaussianSHPalette == nil {
		return 0, 0
	}
	if !compactGaussians(g.PointStyle) {
		return 0, shHeaderFloats + 3*len(g.GaussianSH)
	}
	labelsAt = (3*len(g.GaussianSH) + 3) &^ 3
	return labelsAt, labelsAt + (2*len(g.Points)+3)&^3
}

func dropShadowData(g *Geometry, st *geometryState) []byte {
	bounds := dropShadowBounds(g, st)
	a, b := bounds.Min, bounds.Max
	fixed := float32(0)
	if g.DropShadow.FixedFloor {
		fixed = 1
	}
	return appendFloats(nil, a.X, a.Y, a.Z, g.DropShadow.Strength, b.X, b.Y, b.Z, g.DropShadow.Radius, g.DropShadow.FloorZ, fixed, 0, 0)
}

// shHeaderFloats is the SH header's length: 16 floats, 64 bytes.
const shHeaderFloats = 16

// SH storage is separate from point/axis records so ordinary points pay no
// extra GPU memory and 500k degree-three splats stay below 128 MiB per buffer.
// Every Gaussian geometry has the 64-byte header, with or without SH:
// [0..8] the SH-from-local 3×3; [9] RGB entries a point in GaussianSH (1
// with a palette); [10] coefficients evaluated (gaussianSHTotal, or 1 under
// SHDCOnly); [11] 1 for the compact records, 0 for the float ones; [12] the
// palette's centroid count (0 without one); [13] and [14] shLayout's
// labelsAt and paletteAt (exact as floats: compact offsets are whole words
// under 2²⁶ bytes, and a Precise float index stays under 2²⁴); [15] 0. Only
// Precise geometries' float coefficients follow it, and then a Precise
// palette's.
func gaussianSHData(g *Geometry) []byte {
	if g.PointStyle.Shape != GaussianPoint || len(g.Points) == 0 {
		return nil
	}
	compact, p := compactGaussians(g.PointStyle), g.GaussianSHPalette
	size := 4 * shHeaderFloats
	if !compact {
		size += len(g.GaussianSH) * 12
		if p != nil {
			size += len(p.Coefficients) * 12
		}
	}
	data := make([]byte, 0, size)
	m := gaussianSHMatrix(g)
	data = appendFloats(data, m[0], m[1], m[2], m[4], m[5], m[6], m[8], m[9], m[10])
	active := gaussianSHTotal(g)
	if g.PointStyle.SHDCOnly {
		active = 1
	}
	flag := float32(0)
	if compact {
		flag = 1
	}
	labelsAt, paletteAt := shLayout(g)
	data = appendFloats(data, float32(gaussianSHCount(g)), float32(active), flag, float32(p.Count()), float32(labelsAt), float32(paletteAt), 0)
	if compact {
		return data
	}
	for _, c := range g.GaussianSH {
		data = appendFloats(data, c[:]...)
	}
	if p != nil {
		for _, c := range p.Coefficients {
			data = appendFloats(data, c[:]...)
		}
	}
	return data
}
