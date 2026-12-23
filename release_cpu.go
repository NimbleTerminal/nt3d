// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	nt3dsh "nimbleterminal.dev/nt3d/sh"
)

// ErrCPUReleased is returned when an operation requires CPU geometry or texture
// data that a GPUSession with SetReleaseCPU(true) already released after GPU
// upload (such as rendering on an unrelated GPUSession or NewGPURenderer,
// software or wireframe rendering, Scene.TryPick, or re-uploading after a lost
// device).
var ErrCPUReleased = errors.New("nt3d: CPU data released after GPU upload")

// CPUReleasedError describes an operation that required CPU geometry or
// texture data already released after GPU upload by SetReleaseCPU(true).
// It unwraps to ErrCPUReleased so both errors.Is(err, ErrCPUReleased) and
// errors.As(err, &target) succeed.
type CPUReleasedError struct {
	Node     NodeID
	Name     string
	Resource string // "geometry", "texture", or "crease"
	Texture  *Texture
	Shared   *SharedGeometry
}

func (e *CPUReleasedError) Error() string {
	if e == nil {
		return ErrCPUReleased.Error()
	}
	res := e.Resource
	if res == "" {
		res = "geometry"
	}
	switch {
	case e.Name != "" && e.Node != 0:
		return fmt.Sprintf("%s (%s): node %q (%d)", ErrCPUReleased.Error(), res, e.Name, e.Node)
	case e.Name != "":
		return fmt.Sprintf("%s (%s): node %q", ErrCPUReleased.Error(), res, e.Name)
	case e.Node != 0:
		return fmt.Sprintf("%s (%s): node %d", ErrCPUReleased.Error(), res, e.Node)
	default:
		return fmt.Sprintf("%s (%s): manual draw", ErrCPUReleased.Error(), res)
	}
}

func (e *CPUReleasedError) Unwrap() error { return ErrCPUReleased }

func cpuReleasedResourceError(id NodeID, name, resource string, tex *Texture, sg *SharedGeometry) error {
	return &CPUReleasedError{
		Node:     id,
		Name:     name,
		Resource: resource,
		Texture:  tex,
		Shared:   sg,
	}
}

func cpuReleasedNodeError(id NodeID, name string) error {
	return cpuReleasedResourceError(id, name, "geometry", nil, nil)
}

func cpuReleasedNodeSharedError(id NodeID, name string, sg *SharedGeometry) error {
	return cpuReleasedResourceError(id, name, "geometry", nil, sg)
}

func cpuReleasedTextureError(id NodeID, name string, tex *Texture) error {
	return cpuReleasedResourceError(id, name, "texture", tex, nil)
}

func cpuReleasedDrawError(d *Draw) error {
	if d == nil {
		return ErrCPUReleased
	}
	return cpuReleasedResourceError(d.Node, d.Name, "geometry", nil, d.state.shared)
}

type sharedCleanupState struct {
	id     uint64
	mu     sync.Mutex
	owners []*gpuShared
}

func runSharedGeometryCleanup(st *sharedCleanupState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	owners := st.owners
	st.owners = nil
	st.mu.Unlock()
	for _, sh := range owners {
		sh.enqueueReleasedGeomCleanup(st.id)
	}
}

type releasedTexKey struct {
	texID            uint64
	cutout, fullSize bool
}

type releasedTexCleanup struct {
	shared *gpuShared
	texID  uint64
}

func runReleasedTextureCleanup(c releasedTexCleanup) {
	if c.shared != nil && c.texID != 0 {
		c.shared.enqueueReleasedTexCleanup(c.texID)
	}
}

// cpuGeometryStore is what a scene's geometry and every copy of it (a restyled
// node, a level of detail, the draws of a frame) have in common: whether a
// GPUSession with SetReleaseCPU(true) has uploaded it and released its CPU
// slices, and the counts and flags that GPU rendering, culling, and stats read
// once the slices are gone.
//
// A renderer releases on its own goroutine, while the scene, a pick index
// being built, or a frame may be reading the slices on others. So a release
// only says so here, and changes no sceneGeometry: each scene lets go of its
// slices itself (Scene.dropReleasedCPU), and they are freed once the last
// frame that shows them is.
type cpuGeometryStore struct {
	mu            sync.Mutex
	keepCPU       atomic.Bool
	released      atomic.Bool
	owner         atomic.Pointer[gpuShared]
	shared        *atomic.Pointer[sceneGeometry] // The SharedGeometry's own, until released.
	sharedCleanup *sharedCleanupState
	meshCut       *meshCut
	bytes         int64
	retained      int64 // Of bytes, what a release leaves: see dropSlices.

	nVertices     int
	nIndices      int
	nPoints       int
	nBoxes        int
	nLines        int
	nArrows       int
	maxArrowPad   float32
	hasUV         bool
	hasNormalUV   bool
	hasLightMapUV bool
	hasTangents   bool
	hasLayer      bool
	maxLayer      uint16
}

// cpuReleases counts the geometries released by any renderer, so that a scene
// need only look for its own when there has been one.
var cpuReleases atomic.Uint64

// newCPUGeometryStore gives sg a store of its own: its slices are new, and a
// renderer has yet to upload them.
func newCPUGeometryStore(sg *sceneGeometry) *cpuGeometryStore {
	g := &sg.Geometry
	var maxArrow float32
	for _, a := range g.Arrows {
		maxArrow = max(maxArrow, lineWidth(a.Width), a.HeadSize)
	}
	bytes := int64(len(g.Vertices))*int64(unsafe.Sizeof(Vertex{})) +
		int64(len(g.Indices))*int64(unsafe.Sizeof(uint32(0))) +
		int64(len(g.UV)+len(g.NormalUV)+len(g.LightMapUV))*int64(unsafe.Sizeof(UV{})) +
		int64(len(g.Tangents))*int64(unsafe.Sizeof(Tangent{})) +
		int64(len(g.Layer))*int64(unsafe.Sizeof(uint16(0))) +
		int64(len(g.Points))*int64(unsafe.Sizeof(Point{})) +
		int64(len(g.GaussianSH))*int64(unsafe.Sizeof(nt3dsh.RGB{})) +
		int64(len(g.GaussianSHLabels))*int64(unsafe.Sizeof(uint16(0))) +
		int64(len(g.Boxes))*int64(unsafe.Sizeof(Box{})) +
		int64(len(g.Lines))*int64(unsafe.Sizeof(Vertex{})) +
		int64(len(g.Arrows))*int64(unsafe.Sizeof(Arrow{})) +
		int64(len(g.Occluders))*int64(unsafe.Sizeof(Occluder{}))
	for _, occ := range g.Occluders {
		bytes += int64(len(occ.Footprint)) * int64(unsafe.Sizeof([2]float32{}))
	}
	maxLayer := sg.meshCert.maxLayer
	if len(g.Layer) > 0 && !sg.meshCert.certifies(g) {
		maxLayer = maxVertexLayer(g.Layer)
	}
	store := &cpuGeometryStore{
		meshCut:       sg.meshCut,
		bytes:         bytes,
		retained:      retainedCPUBytes(sg),
		nVertices:     len(g.Vertices),
		nIndices:      len(g.Indices),
		nPoints:       len(g.Points),
		nBoxes:        len(g.Boxes),
		nLines:        len(g.Lines),
		nArrows:       len(g.Arrows),
		maxArrowPad:   maxArrow,
		hasUV:         len(g.UV) == len(g.Vertices) && len(g.Vertices) > 0,
		hasNormalUV:   len(g.NormalUV) > 0,
		hasLightMapUV: len(g.LightMapUV) == len(g.Vertices) && len(g.Vertices) > 0,
		hasTangents:   len(g.Tangents) > 0,
		hasLayer:      len(g.Layer) > 0,
		maxLayer:      maxLayer,
	}
	store.keepCPU.Store(g.KeepCPU)
	sg.cpu = store
	return store
}

// cloneSceneGeometry is a node's own copy of src, to be restyled. It shares
// src's slices and its store.
func cloneSceneGeometry(src *sceneGeometry) *sceneGeometry {
	cp := *src
	cp.cpuShared = false
	cp.matPrivate = false
	cp.matSnapEpoch = 0
	return &cp
}

// cpuReleased reports whether the scene has let go of sg's slices. A renderer
// may have released them since, which the scene learns at its next frame: an
// edit in between sees geometry that is all there, from start to end.
func (sg *sceneGeometry) cpuReleased() bool { return sg != nil && sg.cpuDropped }

// withoutReleasedCPU is sg, or, once a renderer has released its slices, a
// copy without them. sg itself is left as it is: a pick index may be building
// from it, and another scene may show it.
func (sg *sceneGeometry) withoutReleasedCPU() *sceneGeometry {
	if sg == nil || sg.cpuDropped || !sg.geometryState.cpuReleased() {
		return sg
	}
	cp := *sg
	cp.dropSlices()
	return &cp
}

// dropReleasedCPU lets go of the slices of every geometry in the scene that a
// renderer has released since the last call.
func (s *Scene) dropReleasedCPU() {
	releases := cpuReleases.Load()
	if s.cpuReleases == releases {
		return
	}
	s.cpuReleases = releases
	for _, n := range s.nodes {
		if len(n.lod) == 0 {
			n.geometry = n.geometry.withoutReleasedCPU()
			continue
		}
		for i := range n.lod {
			l := &n.lod[i]
			first := n.geometry == l.geometry
			l.geometry = l.geometry.withoutReleasedCPU()
			if first {
				n.geometry = l.geometry
			}
		}
	}
}

// retainedCPUBytes is the size of what dropSlices leaves of sg.
func retainedCPUBytes(sg *sceneGeometry) int64 {
	if sg.meshUpdate == nil {
		return 0
	}
	return int64(len(sg.Indices))*int64(unsafe.Sizeof(uint32(0))) +
		int64(len(sg.UV)+len(sg.NormalUV)+len(sg.LightMapUV))*int64(unsafe.Sizeof(UV{})) +
		int64(len(sg.Layer))*int64(unsafe.Sizeof(uint16(0)))
}

// dropSlices lets go of sg's CPU slices, which only a copy no one else has yet
// seen may do.
func (sg *sceneGeometry) dropSlices() {
	sg.cpuDropped = true
	sg.Vertices = nil
	sg.Tangents = nil
	// Dynamically vertex-updated meshes retain their fixed topology and UVs,
	// so subsequent SetNodeVertices / SetNodeVerticesWithTangents calls keep
	// working after GPU upload frees Vertices and Tangents.
	if sg.meshUpdate == nil {
		sg.Indices = nil
		sg.UV = nil
		sg.NormalUV = nil
		sg.LightMapUV = nil
		sg.Layer = nil
	}
	sg.Points = nil
	sg.GaussianSH = nil
	sg.GaussianSHLabels = nil
	sg.Boxes = nil
	sg.Lines = nil
	sg.Arrows = nil
	sg.Occluders = nil
	sg.meshCert = meshCertificate{
		certifiedSplit: sg.meshCert.certifiedSplit,
		splitOutlines:  sg.meshCert.splitOutlines,
	}
	sg.stored = nil
	if sg.pointUpdate != nil {
		sg.pointUpdate = &pointUpdate{revision: sg.pointUpdate.revision}
	}
}

// release says that shared has uploaded the geometry and its CPU slices are
// needed no longer. It may be called on any goroutine.
func (store *cpuGeometryStore) release(shared *gpuShared) {
	if store == nil || shared == nil || store.keepCPU.Load() || store.bytes == 0 || store.released.Load() {
		return
	}
	store.meshCut.clusters() // While there are slices to cut, which it then lets go.
	store.mu.Lock()
	if store.released.Load() || store.keepCPU.Load() {
		store.mu.Unlock()
		return
	}
	store.owner.Store(shared)
	store.released.Store(true)
	if store.shared != nil {
		store.shared.Store(store.shared.Load().withoutReleasedCPU())
		store.shared = nil // Or a frame would keep the SharedGeometry alive.
	}
	sc := store.sharedCleanup
	store.mu.Unlock()
	cpuReleases.Add(1)
	if sc != nil {
		shared.retainReleasedGeometry(sc.id)
		sc.mu.Lock()
		sc.owners = append(sc.owners, shared)
		sc.mu.Unlock()
	}
	if freed := store.bytes - store.retained; freed > 0 {
		shared.releasedCPUBytes.Add(freed)
	}
}

func (store *cpuGeometryStore) heldBytes() int64 {
	if store == nil {
		return 0
	}
	if store.released.Load() {
		return store.retained
	}
	return store.bytes
}

func (st *geometryState) cpuReleased() bool {
	return st != nil && st.cpu != nil && st.cpu.released.Load()
}

func (st *geometryState) indexCount(g *Geometry) int {
	if n := len(g.Indices); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nIndices
}

func (st *geometryState) vertexCount(g *Geometry) int {
	if n := len(g.Vertices); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nVertices
}

func (st *geometryState) pointCount(g *Geometry) int {
	if n := len(g.Points); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nPoints
}

func (st *geometryState) boxCount(g *Geometry) int {
	if n := len(g.Boxes); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nBoxes
}

func (st *geometryState) lineCount(g *Geometry) int {
	if n := len(g.Lines); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nLines
}

func (st *geometryState) arrowCount(g *Geometry) int {
	if n := len(g.Arrows); n > 0 || !st.cpuReleased() {
		return n
	}
	return st.cpu.nArrows
}

func (st *geometryState) isExtended(g *Geometry) bool {
	if !st.cpuReleased() || len(g.Indices) > 0 {
		return extended(*g)
	}
	m := g.Material
	return m != nil && (m.LightMap != nil || m.Normal.Map != nil && (st.cpu.hasNormalUV || st.cpu.hasTangents || m.Normal.Flow.Map != nil))
}

func (d *Draw) indexCount() int  { return d.state.indexCount(&d.Geometry) }
func (d *Draw) vertexCount() int { return d.state.vertexCount(&d.Geometry) }
func (d *Draw) pointCount() int  { return d.state.pointCount(&d.Geometry) }
func (d *Draw) boxCount() int    { return d.state.boxCount(&d.Geometry) }
func (d *Draw) lineCount() int   { return d.state.lineCount(&d.Geometry) }
func (d *Draw) arrowCount() int  { return d.state.arrowCount(&d.Geometry) }
func (d *Draw) isExtended() bool { return d.state.isExtended(&d.Geometry) }
func (d *Draw) transparent() bool {
	return d.Geometry.Material != nil && d.Geometry.Material.blended() && d.indexCount() > 0
}
func (d *Draw) holdout() bool {
	return d.Geometry.Material != nil && d.Geometry.Material.holdout() && d.indexCount() > 0
}
func (d *Draw) transmitting() bool {
	return d.Geometry.Material != nil && d.Geometry.Material.Transmission.Amount > 0 && d.indexCount() > 0
}
func (d *Draw) blendedPoints() bool {
	return (d.pointCount() > 0 || d.Geometry.GPUPoints != nil) && d.Geometry.PointStyle.Blend != OpaqueBlend
}
func (d *Draw) creased() bool {
	return d.Geometry.hasOutline() && d.Geometry.Outline.Crease > 0 && d.indexCount() >= 3
}
func (d *Draw) hasPrimitives() bool {
	return d.vertexCount() > 0 || d.boxCount() > 0 || d.lineCount() > 0 || d.arrowCount() > 0 || d.pointCount() > 0 || d.Geometry.GPUBoxes != nil || d.Geometry.GPUPoints != nil || d.Geometry.Volume != nil
}

// volume reports whether the draw shows a volume.
func (d *Draw) volume() bool { return d.Geometry.Volume != nil }
func (d *Draw) triangles() int {
	tris := d.boxCount() * 12
	if d.state.hasVisSpans {
		return tris + d.state.visTriangles
	}
	if idx := d.indexCount(); idx > 0 {
		tris += idx / 3
	} else {
		tris += d.vertexCount() / 3
	}
	return tris
}

// SetKeepCPU controls whether sg retains its CPU vertex, index, UV, and
// tangent slices even when uploaded by a GPUSession with SetReleaseCPU(true).
// Call it on shared meshes created by decoders such as nt3dmesh.Decode when a
// node sharing sg is picked on the CPU (Scene.Pick / Scene.TryPick), cloned via
// Geometry(), deformed from CPU base vertices, or rendered in software.
func (sg *SharedGeometry) SetKeepCPU(keep bool) {
	if sg == nil {
		return
	}
	if store := sg.stored().cpu; store != nil {
		store.keepCPU.Store(keep)
	}
}

// KeepCPU reports whether sg opts out of GPUSession CPU copy release.
func (sg *SharedGeometry) KeepCPU() bool {
	if sg == nil {
		return false
	}
	store := sg.stored().cpu
	return store != nil && store.keepCPU.Load()
}

// HasCPU reports whether sg currently holds its CPU triangle mesh slices
// (false for nil shared geometries or after a GPUSession with
// SetReleaseCPU(true) has released them).
func (sg *SharedGeometry) HasCPU() bool {
	if sg == nil {
		return false
	}
	g := sg.stored()
	return len(g.Vertices) > 0 && len(g.Indices) > 0
}

// SetKeepCPU controls whether t retains its CPU pixel and mipmap buffers even
// when uploaded by a GPUSession with SetReleaseCPU(true). Opt out on textures
// sampled by CPU picking (cutout or sprite alpha) or software rendering.
func (t *Texture) SetKeepCPU(keep bool) {
	if t != nil {
		t.keepCPU.Store(keep)
	}
}

// KeepCPU reports whether t opts out of GPUSession CPU copy release.
func (t *Texture) KeepCPU() bool {
	return t != nil && t.keepCPU.Load()
}

func (t *Texture) isCPUReleased() bool {
	return t != nil && t.cpuReleased.Load()
}

func (t *Texture) releaseCPU(shared *gpuShared) {
	if t == nil || shared == nil || isStandInTexture(t) || t.shader != "" || t.external.Load() != nil || t.keepCPU.Load() || t.cpuReleased.Load() {
		return
	}
	t.cpuMu.Lock()
	if t.cpuReleased.Load() || t.keepCPU.Load() {
		t.cpuMu.Unlock()
		return
	}
	var bytes int64
	bytes += int64(len(t.pixels))
	for i := 1; i < len(t.mips); i++ {
		bytes += int64(len(t.mips[i].Pix))
	}
	if len(t.cutMips) > 1 && (len(t.mips) == 0 || unsafe.SliceData(t.cutMips) != unsafe.SliceData(t.mips)) {
		for i := 1; i < len(t.cutMips); i++ {
			bytes += int64(len(t.cutMips[i].Pix))
		}
	}
	for _, lv := range t.hdr {
		bytes += int64(len(lv.pix)) * 4
	}
	bytes += t.extraLayerMipBytesLocked()
	t.cpuOwner.Store(shared)
	t.cpuReleased.Store(true)
	t.pixels = nil
	t.mips = nil
	t.cutMips = nil
	t.layerMips = nil
	t.layerCutMips = nil
	t.hdr = nil
	t.cpuMu.Unlock()
	id := t.ensureID()
	shared.retainReleasedTexture(t, id)
	registerCleanup(t, runReleasedTextureCleanup, releasedTexCleanup{shared: shared, texID: id})
	if bytes > 0 {
		shared.releasedCPUBytes.Add(bytes)
	}
}

func (t *Texture) heldCPUBytes() int64 {
	if t == nil || isStandInTexture(t) || t.cpuReleased.Load() {
		return 0
	}
	t.cpuMu.RLock()
	defer t.cpuMu.RUnlock()
	var bytes int64
	bytes += int64(len(t.pixels))
	for i := 1; i < len(t.mips); i++ {
		bytes += int64(len(t.mips[i].Pix))
	}
	if len(t.cutMips) > 1 && (len(t.mips) == 0 || unsafe.SliceData(t.cutMips) != unsafe.SliceData(t.mips)) {
		for i := 1; i < len(t.cutMips); i++ {
			bytes += int64(len(t.cutMips[i].Pix))
		}
	}
	for _, lv := range t.hdr {
		bytes += int64(len(lv.pix)) * 4
	}
	bytes += t.extraLayerMipBytesLocked()
	return bytes
}

// HeldCPUBytes returns the unique CPU geometry and texture byte count currently
// retained across all nodes in s (complementing GPUSession.ReleasedCPUBytes).
// Call it on the goroutine that edits the scene.
func (s *Scene) HeldCPUBytes() int64 {
	if s == nil {
		return 0
	}
	s.dropReleasedCPU()
	var total int64
	seenStores := make(map[*cpuGeometryStore]bool, len(s.nodes))
	seenTex := make(map[*Texture]bool, len(s.nodes))
	visitTex := func(t *Texture) {
		if t == nil || seenTex[t] || isStandInTexture(t) {
			return
		}
		seenTex[t] = true
		total += t.heldCPUBytes()
	}
	visitGeom := func(sg *sceneGeometry) {
		if sg == nil {
			return
		}
		if sg.cpu != nil && !seenStores[sg.cpu] {
			seenStores[sg.cpu] = true
			total += sg.cpu.heldBytes()
		}
		if m := sg.Material; m != nil {
			visitTex(m.Texture)
			visitTex(m.Normal.Map)
			if m.Normal.Flow.Map != nil {
				visitTex(m.Normal.Flow.Map.texture)
			}
			visitTex(m.PBR.ORMMap)
			visitTex(m.Emission.Map)
			visitTex(lightMapTexture(m))
			visitTex(hookMap(m))
		}
		visitTex(sg.PointStyle.Texture)
	}
	for _, n := range s.nodes {
		if n == nil || n.geometry == nil {
			continue
		}
		if len(n.lod) > 0 {
			for i := range n.lod {
				visitGeom(n.lod[i].geometry)
			}
		} else {
			visitGeom(n.geometry)
		}
	}
	return total
}

func validateReleasedFrameGeometry(g Geometry, st *geometryState) error {
	if g.Volume != nil {
		if err := validateVolumeGeometry(&g); err != nil {
			return err
		}
	}
	if g.GPUBoxes != nil {
		if err := validateGPUBoxGeometry(&g); err != nil {
			return err
		}
	}
	if g.GPUPoints != nil {
		if err := validateGPUPointGeometry(&g); err != nil {
			return err
		}
	}
	if g.Displacement != nil && !g.Displacement.valid() {
		return fmt.Errorf("nt3d: invalid vertex displacement")
	}
	if err := g.Outline.validate(); err != nil {
		return err
	}
	if !validFloat(g.DropShadow.Strength, g.DropShadow.Radius, g.DropShadow.FloorZ) || g.DropShadow.Strength < 0 || g.DropShadow.Strength > 1 || g.DropShadow.Radius < 0 {
		return fmt.Errorf("nt3d: invalid drop shadow")
	}
	if !validWidth(g.LineWidth) {
		return fmt.Errorf("nt3d: invalid line width")
	}
	if g.Material != nil && g.Material.LightMap != nil && (!g.Material.LightMap.valid() || !st.cpu.hasLightMapUV) {
		return fmt.Errorf("nt3d: lightmap requires NewLightMap or NewHDRLightMap and independent vertex UVs")
	}
	if st.isExtended(&g) && st.indexCount(&g) > MeshIndexLimit()/2 {
		return fmt.Errorf("nt3d: mesh with extended UV or tangent data exceeds GPU binding limit")
	}
	if err := checkMaterial(g.Material, st.cpu.hasUV); err != nil {
		return err
	}
	if st.cpu.hasLayer && int(st.cpu.maxLayer) >= g.Material.layerCount() {
		return fmt.Errorf("nt3d: vertex layer %d out of range for %d material layers", st.cpu.maxLayer, g.Material.layerCount())
	}
	if err := validPointStyle(g.PointStyle); err != nil {
		return err
	}
	if g.Bounds.IsValid() && (!validFloat(g.Bounds.Min.X, g.Bounds.Min.Y, g.Bounds.Min.Z, g.Bounds.Max.X, g.Bounds.Max.Y, g.Bounds.Max.Z) || g.Bounds.Max.X < g.Bounds.Min.X || g.Bounds.Max.Y < g.Bounds.Min.Y || g.Bounds.Max.Z < g.Bounds.Min.Z) {
		return fmt.Errorf("nt3d: invalid bounds")
	}
	return nil
}

func checkDrawTexturesCPU(d *Draw) error {
	g := &d.Geometry
	if mapped(*g) && d.indexCount() > 0 {
		m := materialOrZero(g.Material)
		for _, tex := range []*Texture{
			m.Texture,
			m.Normal.Map,
			m.PBR.ORMMap,
			m.Emission.Map,
			lightMapTexture(&m),
			hookMap(&m),
		} {
			if tex.isCPUReleased() {
				return cpuReleasedTextureError(d.Node, d.Name, tex)
			}
		}
	}
	if g.PointStyle.Texture.isCPUReleased() && d.pointCount() > 0 {
		return cpuReleasedTextureError(d.Node, d.Name, g.PointStyle.Texture)
	}
	return nil
}

func checkSoftwareFrameCPU(f Frame) error {
	for i := range f.Draws {
		d := &f.Draws[i]
		if d.Hidden {
			continue
		}
		if d.state.cpuReleased() && len(d.Geometry.Vertices) == 0 && len(d.Geometry.Points) == 0 && len(d.Geometry.Boxes) == 0 && len(d.Geometry.Lines) == 0 && len(d.Geometry.Arrows) == 0 {
			return cpuReleasedDrawError(d)
		}
		if err := checkDrawTexturesCPU(d); err != nil {
			return err
		}
	}
	return nil
}

func checkWireframeFrameCPU(f Frame) error {
	for i := range f.Draws {
		d := &f.Draws[i]
		if d.Hidden {
			continue
		}
		if d.state.cpuReleased() && len(d.Geometry.Vertices) == 0 && len(d.Geometry.Points) == 0 && len(d.Geometry.Boxes) == 0 && len(d.Geometry.Lines) == 0 && len(d.Geometry.Arrows) == 0 {
			return cpuReleasedDrawError(d)
		}
	}
	return nil
}
