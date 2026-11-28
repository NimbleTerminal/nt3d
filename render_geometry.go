// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"slices"
	"unsafe"

	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d/math"
)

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
	gpuBoxes    GPUBoxes
	hasGPUBoxes bool
}

func manualSig(geom Geometry) manualSignature {
	sig := manualSignature{
		lightMapUV: unsafe.SliceData(geom.LightMapUV), nLightMapUV: len(geom.LightMapUV),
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
	shared        *sharedGeometry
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
}

func (n *gpuGeometry) clearCreases() {
	for _, c := range n.creases {
		releaseBatch(c.batch)
	}
	n.creases = nil
	for _, s := range n.sets {
		for _, b := range s.creaseBinds {
			b.Release()
		}
		s.creaseBinds = nil
	}
}

func (n *gpuGeometry) release(shared *gpuShared) {
	for _, s := range n.sets {
		s.release()
	}
	n.sets = nil
	for _, c := range n.creases {
		releaseBatch(c.batch)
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
		sg.skin.release()
		releaseBatch(sg.sprite)
		releaseBatch(sg.sh)
		releaseBatch(sg.axes)
		releaseBatch(sg.shBytes)
		releaseBatch(sg.order)
		for _, b := range sg.batches {
			releaseBatch(b)
		}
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
	// The order and run table binds[0] holds: the sort's, of the
	// generation it was made in, or the stand-ins.
	order, runs *wgpu.Buffer
	generation  uint64
	// gpuBoxes is the set's GPU box draw, for a geometry with GPUBoxes.
	gpuBoxes *gpuBoxDraw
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
}

// Two matrices, outline color/width, two optical parameter vectors, two toon
// vectors (shade tint + rim, bands + softness), PBR parameters, emissive +
// dielectric specular color, clearcoat + base-color multiplier, and sheen.
const instanceRecordSize = 272

// transformState is what an instance's transform record holds.
type transformState struct {
	optics                            [8]float32
	pbr                               [4]float32
	coat                              [4]float32
	sheen                             [4]float32
	emissive                          [4]float32
	outline                           OutlineStyle
	toon                              ToonStyle // Zero unless a lit mesh's material is toon.
	pointToon                         int
	unlit                             bool
	world                             nt3dmath.Mat4
	specular, shininess, reflectivity float32
	procedural                        bool   // Its texture is drawn each frame: wrapped by hand.
	extension                         uint32 // Where its mesh's extension records start: its index count, or 0.
	tag                               uint32 // Its frame geometry index plus one, as GPU picking reads it (pickTag).
}

// gpuDraw draws a run of a geometry's instances.
type gpuDraw struct {
	geom    *gpuGeometry
	set     *instanceSet
	count   uint32
	index   int   // The frame geometry of its first instance: material and texture.
	blended bool  // One instance with transparent triangles or blended points, drawn in blending order.
	members []int // Its instances' frame geometries, by instance (GPU picking culls by them).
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

// prepareGeometry uploads geometry the cache lacks and groups the frame's
// drawn instances into draws: each geometry's opaque instances together,
// split only by texture, and each transparent instance alone, as blending
// order needs.
func (g *gpuRenderer) prepareGeometry(dev *wgpu.Device, f Frame, drawn []bool) error {
	if g.geometries == nil {
		g.geometries = make(map[geometryKey]*gpuGeometry)
	}
	keys := make([]geometryKey, len(f.Draws))
	used := make(map[geometryKey]bool, len(f.Draws))
	// A frame that names its geometry, by node or as shared, keeps the other
	// levels of detail of what it draws uploaded.
	retainLOD := slices.ContainsFunc(f.Draws, func(d Draw) bool { return d.Revision != 0 || d.Shared != 0 })
	for i := range f.Draws {
		keys[i] = frameGeometryKey(f, i)
		used[keys[i]] = true
		if retainLOD {
			for _, k := range f.Draws[i].state.retainKeys {
				used[k] = true
			}
		}
	}
	for key, node := range g.geometries {
		if !used[key] {
			node.release(g.shared)
			delete(g.geometries, key)
		}
		node.used = 0
	}
	type groupKey struct {
		outline      OutlineStyle
		geometry     geometryKey
		base         textureKey
		normal       textureKey
		orm          textureKey
		emissive     textureKey
		lightMap     textureKey
		displacement *VertexDisplacement
		shader       *MaterialShader
		cutoff       float32
		transmitting bool
		holdout      bool
	}
	type group struct {
		key     geometryKey
		members []int
		blended bool
		// What has been drawn since the group began, for deciding whether a
		// later draw may still join it; see joins.
		seen   int   // Draws up to here have been looked at.
		others []int // Opaque draws since the first member that are not members.
		closed bool  // Too much has been drawn since for it to take more.
	}
	var groups []*group
	byKey := map[groupKey]*group{}
	groupOf := make([]*group, len(f.Draws))
	bounds := make([]nt3dmath.AABB, len(f.Draws))
	bounded := make([]int8, len(f.Draws)) // 0 unknown, 1 bounded, -1 not.
	// worldBounds is where a draw's geometry lies, when its bounds can be
	// trusted to hold it: a shader or a pose may move vertices past them.
	worldBounds := func(i int) (nt3dmath.AABB, bool) {
		if bounded[i] == 0 {
			bounded[i] = -1
			d := &f.Draws[i]
			if b := d.Geometry.Bounds; b.IsValid() && d.Geometry.Displacement == nil && d.state.posed == nil {
				bounds[i], bounded[i] = b.Transformed(f.Draws[i].world()), 1
			}
		}
		return bounds[i], bounded[i] > 0
	}
	// joins reports whether draw i may be drawn with grp, where grp is drawn,
	// which is ahead of every draw since grp's first that is not a member.
	// That is the frame's picture only if none of those could share a depth
	// with it anywhere, and the frame's order is what decides between
	// surfaces at one depth: so i joins only when its bounds overlap none of
	// theirs. A run of instances with nothing between them always joins; a
	// group that instanceReach other draws have followed takes no more, which
	// bounds the search.
	joins := func(grp *group, i int) bool {
		if grp.closed {
			return false
		}
		for k := grp.seen + 1; k < i; k++ {
			if o := groupOf[k]; o != nil && o != grp && !o.blended {
				if grp.others = append(grp.others, k); len(grp.others) > instanceReach {
					grp.closed = true
					return false
				}
			}
		}
		grp.seen = i
		if len(grp.others) == 0 {
			return true
		}
		b, ok := worldBounds(i)
		if !ok {
			return false
		}
		for _, k := range grp.others {
			if o, ok := worldBounds(k); !ok || b.Min.X <= o.Max.X && o.Min.X <= b.Max.X && b.Min.Y <= o.Max.Y && o.Min.Y <= b.Max.Y && b.Min.Z <= o.Max.Z && o.Min.Z <= b.Max.Z {
				return false
			}
		}
		return true
	}
	g.nodes = make([]*gpuGeometry, len(f.Draws))
	for i := range f.Draws {
		geom, st := f.Draws[i].Geometry, &f.Draws[i].state
		node := g.geometries[keys[i]]
		if node == nil {
			g.shared.mu.Lock()
			if sg := g.shared.geometries[keys[i]]; sg != nil && (!keys[i].manual || sg.manual == manualSig(geom)) {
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
				g.geometries[keys[i]] = node
			}
			g.shared.mu.Unlock()
		}
		if node == nil {
			node = &gpuGeometry{}
			for kind, data := range geometryData(geom, st) {
				record := 48
				if kind == slotPoint {
					record = pointRecord
				}
				if err := g.uploadData(dev, &node.batches[kind], data, record); err != nil {
					node.release(nil)
					return err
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
				return err
			}
			if err := g.uploadData(dev, &node.sprite, spriteData(geom.PointStyle, geom.Points), 48); err != nil {
				node.release(nil)
				return err
			}
			if compactGaussians(geom.PointStyle) {
				if err := g.uploadData(dev, &node.axes, compactAxisData(geom.Points), 4); err != nil {
					node.release(nil)
					return err
				}
			}
			if compactGaussians(geom.PointStyle) || geom.GaussianSHPalette != nil {
				if err := g.uploadData(dev, &node.shBytes, compactSHData(&geom), 4); err != nil {
					node.release(nil)
					return err
				}
			}
			if geom.Clusters != nil && geom.PointStyle.Blend == AlphaBlend {
				if err := g.uploadData(dev, &node.order, orderData(geom.Clusters.Order), 4); err != nil {
					node.release(nil)
					return err
				}
			}
			sg := &sharedGeometry{
				key:           keys[i],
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
			if keys[i].manual {
				sg.manual = manualSig(geom)
			}
			node.shared = sg
			g.shared.mu.Lock()
			g.shared.geometries[keys[i]] = sg
			g.shared.mu.Unlock()
			g.geometries[keys[i]] = node
			g.uploads++
		}
		if node.shared != nil {
			node.order = node.shared.order
			node.pointRevision = node.shared.pointRevision
			node.meshRevision = node.shared.meshRevision
			node.skin = node.shared.skin
		}
		if len(geom.Indices) > 0 {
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
				data, _ := appendMeshRecords(nil, nil, geom, st)
				if err := g.uploadData(dev, &node.batches[slot], data, 48); err != nil {
					return err
				}
				if slot == slotTextured && extended(geom) {
					node.batches[slotTextured].count = uint32(len(geom.Indices))
				}
				if node.shared != nil {
					g.shared.mu.Lock()
					if node.shared.batches[slot].buffer == nil {
						node.shared.batches[slot] = node.batches[slot]
					} else {
						releaseBatch(node.batches[slot])
						node.batches[slot] = node.shared.batches[slot]
					}
					g.shared.mu.Unlock()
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
				return err
			}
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
				return err
			}
			if geom.DropShadow.Strength > 0 {
				data := geometryData(Geometry{Bounds: geom.Bounds, DropShadow: geom.DropShadow}, &noState)[8]
				if err := dev.Queue().WriteBuffer(node.batches[slotDrop].buffer, 0, data); err != nil {
					return err
				}
			}
			if node.sprite.buffer != nil {
				if err := dev.Queue().WriteBuffer(node.sprite.buffer, uint64(first*48), spriteData(geom.PointStyle, geom.Points[first:end])); err != nil {
					return err
				}
			}
			if node.axes.buffer != nil {
				if err := dev.Queue().WriteBuffer(node.axes.buffer, uint64(first*24), compactAxisData(geom.Points[first:end])); err != nil {
					return err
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
			node.clearCreases()
			node.creasesRev = meshRev
		}
		if node.meshRevision != meshRev && len(geom.Indices) > 0 {
			slot := slotMesh
			if mapped(geom) {
				slot = slotTextured
			}
			g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, geom, st)
			if err := dev.Queue().WriteBuffer(node.batches[slot].buffer, 0, g.meshScratch); err != nil {
				return err
			}
			if slot == slotTextured && node.batches[slotMesh].buffer != nil {
				unmapped := geom
				unmapped.Material = nil
				unmapped.Displacement = nil
				g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, unmapped, st)
				if err := dev.Queue().WriteBuffer(node.batches[slotMesh].buffer, 0, g.meshScratch); err != nil {
					return err
				}
			} else if slot == slotMesh && node.batches[slotTextured].buffer != nil && !extended(geom) {
				mappedGeom := geom
				mappedGeom.Displacement = &VertexDisplacement{}
				g.meshScratch, g.flowScratch = appendMeshRecords(g.meshScratch[:0], g.flowScratch, mappedGeom, st)
				if err := dev.Queue().WriteBuffer(node.batches[slotTextured].buffer, 0, g.meshScratch); err != nil {
					return err
				}
			}
			if geom.DropShadow.Strength > 0 && geom.Bounds.IsValid() && node.batches[slotDrop].buffer != nil {
				if err := dev.Queue().WriteBuffer(node.batches[slotDrop].buffer, 0, dropShadowData(&geom, st)); err != nil {
					return err
				}
			}
			node.meshRevision = meshRev
		}
		if node.shared != nil {
			node.shared.order = node.order
			node.shared.pointRevision = node.pointRevision
			node.shared.meshRevision = node.meshRevision
		}
		g.nodes[i] = node
		// Only a session, on the device of the caller's buffers, draws GPU
		// boxes; a renderer with a device of its own skips them.
		if !drawn[i] || geom.GPUBoxes != nil && !g.session {
			continue
		}
		if transparent(&f.Draws[i].Geometry) || blendedPoints(&f.Draws[i].Geometry) {
			groupOf[i] = &group{key: keys[i], members: []int{i}, blended: true}
			groups = append(groups, groupOf[i])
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
		k := groupKey{
			geometry:     keys[i],
			outline:      geom.Outline,
			displacement: geom.Displacement,
			shader:       matShader,
			cutoff:       cutoff,
			transmitting: transmitting(&geom),
			holdout:      holdout(&geom),
		}
		if mapped(geom) {
			m := materialOrZero(geom.Material)
			aniso := f.anisotropy()
			k.lightMap = textureKey{src: lightMapTexture(&m), aniso: aniso}
			k.base = baseKey(geom.Material, aniso)
			k.normal = textureKey{src: normalMap(&m), repeat: m.Normal.Repeat, aniso: aniso}
			k.orm = textureKey{src: ormMap(&m), repeat: m.PBR.ORMRepeat, aniso: aniso}
			k.emissive = textureKey{src: emissiveMap(&m), repeat: m.Emission.Repeat, aniso: aniso}
		}
		if grp := byKey[k]; grp != nil && joins(grp, i) {
			grp.members = append(grp.members, i)
		} else {
			byKey[k] = &group{key: keys[i], members: []int{i}, seen: i}
			groups = append(groups, byKey[k])
		}
		groupOf[i] = byKey[k]
	}
	g.draws, g.blendDraw = g.draws[:0], map[int]int{}
	for _, grp := range groups {
		node := g.geometries[grp.key]
		set, err := g.instanceSet(dev, node, len(grp.members))
		if err != nil {
			return err
		}
		// Alpha points draw from the frame's sort when it runs.
		geom := &f.Draws[grp.members[0]].Geometry
		sorted := grp.blended && g.plan.points > 0 && blendedPoints(geom) && geom.PointStyle.Blend == AlphaBlend
		if err := g.bindPoints(dev, node, set, sorted); err != nil {
			return err
		}
		if geom.GPUBoxes != nil {
			if err := g.bindGPUBoxes(dev, set, geom.GPUBoxes); err != nil {
				return err
			}
		} else if set.gpuBoxes != nil {
			// The set outlived its boxes: let go of the caller's buffers,
			// which this frame no longer names.
			set.gpuBoxes.release()
			set.gpuBoxes = nil
		}
		if err := writeTransforms(dev, set, f, grp.members); err != nil {
			return err
		}
		if grp.blended {
			g.blendDraw[grp.members[0]] = len(g.draws)
		}
		g.draws = append(g.draws, gpuDraw{node, set, uint32(len(grp.members)), grp.members[0], grp.blended, grp.members})
	}
	// Sets no draw used this frame are freed.
	for _, node := range g.geometries {
		for _, s := range node.sets[node.used:] {
			s.release()
		}
		node.sets = node.sets[:node.used]
	}
	return nil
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
func writeTransforms(dev *wgpu.Device, s *instanceSet, f Frame, members []int) error {
	states := make([]transformState, len(members))
	for k, i := range members {
		m := f.Draws[i].Geometry.Material
		states[k].world = f.Draws[i].world()
		states[k].tag = pickTag(i)
		states[k].optics = opticalParams(m, f.Draws[i].Geometry.PointStyle)
		var specPacked float32
		states[k].pbr, specPacked = pbrParams(m, f.Linear)
		states[k].coat = coatParams(m)
		states[k].sheen = sheenParams(m, f.Linear)
		em := emissiveFactor(m, f.Linear)
		states[k].emissive = [4]float32{em[0], em[1], em[2], specPacked}
		states[k].outline = f.Draws[i].Geometry.Outline
		states[k].unlit = m != nil && m.unlit()
		states[k].toon = toonParams(m)
		states[k].pointToon = f.Draws[i].Geometry.PointStyle.ToonBands
		if m != nil && m.Phong.Specular > 0 && !m.unlit() {
			states[k].specular, states[k].shininess = m.Phong.Specular, m.shininess()
		}
		if m != nil && !m.unlit() {
			states[k].reflectivity = m.Phong.Reflectivity
		}
		if mapped(f.Draws[i].Geometry) {
			states[k].procedural = baseMap(m).shader != ""
		}
		if extended(f.Draws[i].Geometry) {
			states[k].extension = uint32(len(f.Draws[i].Geometry.Indices))
		}
	}
	if slices.Equal(states, s.last) {
		return nil
	}
	data := make([]byte, 0, instanceRecordSize*len(states))
	for _, st := range states {
		data = append(data, transformRecord(st.world, st.specular, st.shininess, st.reflectivity, st.procedural, st.tag, st.outline, st.unlit, st.extension, st.optics, st.toon, st.pointToon, st.pbr, st.emissive, st.coat, st.sheen)...)
	}
	s.last = states
	return dev.Queue().WriteBuffer(s.transform, 0, data)
}

// transformRecord is an instance's world and normal matrices. The normal
// matrix only turns directions, so its last column is free: it carries the
// material's specular strength and exponent, whether its texture is
// procedural, and whether the node shows: tag, zero when it does not, else
// its frame geometry index plus one, which the GPU pick reports (pickTag;
// the scene shader tests only for zero). Its last row is free too: the
// unlit flag, reflection F0, and where the mesh's extension records start (its index
// count; the shader cannot trust arrayLength, which Metal reports from
// the allocation, not the binding).
func transformRecord(world nt3dmath.Mat4, specular, shininess, reflectivity float32, procedural bool, tag uint32, outline OutlineStyle, unlit bool, extension uint32, optics [8]float32, toon ToonStyle, pointToon int, pbr [4]float32, emissive [4]float32, coat [4]float32, sheen [4]float32) []byte {
	inv, _ := world.InverseAffine()
	normal := inv.Transpose()
	normal[12], normal[13], normal[14], normal[15] = specular, shininess, 0, 0
	if procedural {
		normal[14] = 1
	}
	normal[15] = float32(tag)
	// The normal matrix's unused last row carries the unlit flag.
	normal[3], normal[7], normal[11] = 0, float32(extension), reflectivity
	if unlit {
		normal[3] = 1
	}
	data := append(floats(world[:]...), floats(normal[:]...)...)
	c := outline.Color
	outlineW := outline.Width
	if outline.Units == WorldUnits {
		outlineW = -outlineW
	}
	data = appendFloats(data, float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, outlineW)
	data = appendFloats(data, optics[:]...)
	shade := toon.shade()
	// toonStyle.z carries PointStyle.ToonBands for point and Gaussian draws.
	data = appendFloats(data, shade[0], shade[1], shade[2], toon.Rim, float32(toon.Bands), toon.Softness, float32(pointToon), toon.ShadowSoftness)
	return appendFloats(data, pbr[0], pbr[1], pbr[2], pbr[3], emissive[0], emissive[1], emissive[2], emissive[3], coat[0], coat[1], coat[2], coat[3], sheen[0], sheen[1], sheen[2], sheen[3])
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
	return dev.Queue().WriteBuffer(buffer, 0, transformRecord(world, specular, shininess, reflectivity, false, tag, OutlineStyle{}, m != nil && m.unlit(), 0, [8]float32{}, toonParams(m), 0, pbr, [4]float32{em[0], em[1], em[2], specPacked}, coatParams(m), sheenParams(m, false)))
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
		outlineCodes = outlineNormals(geom.Vertices)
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
			strength := m.normalStrength()
			var uv UV
			if int(index) < len(geom.UV) {
				uv = geom.UV[index]
			}
			dst = appendFloats(dst, v.Position.X, v.Position.Y, v.Position.Z, uv.U, v.Normal.X, v.Normal.Y, v.Normal.Z, uv.V, cut, float32(flags), rgb, strength)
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
			if len(geom.NormalUV) > 0 {
				uv = geom.NormalUV[i]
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
			dst = appendFloats(dst, uv.U, uv.V, flow.U, flow.V, t.Direction.X, t.Direction.Y, t.Direction.Z, t.W, lm.U, lm.V, 0, 0)
		}
	}
	return dst, flowScratch
}

func geometryData(geom Geometry, st *geometryState) (data [slotCount][]byte) {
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
	if len(geom.Indices) > 0 {
		slot := slotMesh
		if mapped(geom) {
			slot = slotTextured
		}
		data[slot], _ = appendMeshRecords(nil, nil, geom, st)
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
	return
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
