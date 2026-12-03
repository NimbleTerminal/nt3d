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

func cpuReleasedNodeError(id NodeID, name string) error {
	switch {
	case name != "" && id != 0:
		return fmt.Errorf("%w: node %q (%d)", ErrCPUReleased, name, id)
	case name != "":
		return fmt.Errorf("%w: node %q", ErrCPUReleased, name)
	case id != 0:
		return fmt.Errorf("%w: node %d", ErrCPUReleased, id)
	default:
		return fmt.Errorf("%w: manual draw", ErrCPUReleased)
	}
}

func cpuReleasedDrawError(d *Draw) error {
	if d == nil {
		return ErrCPUReleased
	}
	return cpuReleasedNodeError(d.Node, d.Name)
}

// cpuGeometryStore tracks scene-owned CPU geometry slices so a GPUSession with
// SetReleaseCPU(true) can free their backing arrays after GPU upload while
// preserving the counts and flags GPU rendering, culling, and stats inspect.
type cpuGeometryStore struct {
	mu       sync.Mutex
	targets  []*sceneGeometry
	keepCPU  bool
	released atomic.Bool
	owner    atomic.Pointer[gpuShared]
	bytes    int64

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
}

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
		int64(len(g.Points))*int64(unsafe.Sizeof(Point{})) +
		int64(len(g.GaussianSH))*int64(unsafe.Sizeof(nt3dsh.RGB{})) +
		int64(len(g.GaussianSHLabels))*int64(unsafe.Sizeof(uint16(0))) +
		int64(len(g.Boxes))*int64(unsafe.Sizeof(Box{})) +
		int64(len(g.Lines))*int64(unsafe.Sizeof(Vertex{})) +
		int64(len(g.Arrows))*int64(unsafe.Sizeof(Arrow{}))
	store := &cpuGeometryStore{
		targets:       []*sceneGeometry{sg},
		keepCPU:       g.KeepCPU,
		bytes:         bytes,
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
	}
	sg.cpu = store
	return store
}

// cloneSceneGeometry shallow-copies src and registers the copy with src.cpu so
// a subsequent CPU release zeroes the slice headers on every derived
// sceneGeometry as well.
func cloneSceneGeometry(src *sceneGeometry) *sceneGeometry {
	cp := *src
	if store := cp.cpu; store != nil && !store.keepCPU && !store.released.Load() {
		store.mu.Lock()
		if !store.released.Load() {
			store.targets = append(store.targets, &cp)
		} else {
			zeroGeometrySlices(&cp)
		}
		store.mu.Unlock()
	}
	return &cp
}

func registerSceneGeometryTarget(sg *sceneGeometry) {
	if sg == nil || sg.cpu == nil || sg.cpu.keepCPU {
		return
	}
	store := sg.cpu
	store.mu.Lock()
	if !store.released.Load() {
		store.targets = append(store.targets, sg)
	} else {
		zeroGeometrySlices(sg)
	}
	store.mu.Unlock()
}

func zeroGeometrySlices(sg *sceneGeometry) {
	sg.Vertices = nil
	sg.Indices = nil
	sg.UV = nil
	sg.NormalUV = nil
	sg.LightMapUV = nil
	sg.Tangents = nil
	sg.Points = nil
	sg.GaussianSH = nil
	sg.GaussianSHLabels = nil
	sg.Boxes = nil
	sg.Lines = nil
	sg.Arrows = nil
	sg.meshCert = meshCertificate{
		certifiedSplit: sg.meshCert.certifiedSplit,
		splitOutlines:  sg.meshCert.splitOutlines,
	}
	sg.stored = nil
	sg.pointUpdate = nil
}

func (store *cpuGeometryStore) release(shared *gpuShared) {
	if store == nil || shared == nil || store.keepCPU || store.bytes == 0 || store.released.Load() {
		return
	}
	store.mu.Lock()
	if store.released.Load() {
		store.mu.Unlock()
		return
	}
	store.owner.Store(shared)
	store.released.Store(true)
	targets := store.targets
	store.targets = nil
	for _, sg := range targets {
		zeroGeometrySlices(sg)
	}
	store.mu.Unlock()
	shared.releasedCPUBytes.Add(store.bytes)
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
	return d.pointCount() > 0 && d.Geometry.PointStyle.Blend != OpaqueBlend
}
func (d *Draw) creased() bool {
	return d.Geometry.Outline.Width > 0 && d.Geometry.Outline.Crease > 0 && d.indexCount() >= 3
}
func (d *Draw) hasPrimitives() bool {
	return d.vertexCount() > 0 || d.boxCount() > 0 || d.lineCount() > 0 || d.arrowCount() > 0 || d.pointCount() > 0 || d.Geometry.GPUBoxes != nil
}
func (d *Draw) triangles() int {
	tris := d.boxCount() * 12
	if idx := d.indexCount(); idx > 0 {
		tris += idx / 3
	} else {
		tris += d.vertexCount() / 3
	}
	return tris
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
	t.cpuOwner.Store(shared)
	t.cpuReleased.Store(true)
	t.pixels = nil
	t.mips = nil
	t.cutMips = nil
	t.hdr = nil
	t.cpuMu.Unlock()
	if bytes > 0 {
		shared.releasedCPUBytes.Add(bytes)
	}
}

func validateReleasedFrameGeometry(g Geometry, st *geometryState) error {
	if g.GPUBoxes != nil {
		if err := validateGPUBoxGeometry(&g); err != nil {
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
				return cpuReleasedDrawError(d)
			}
		}
	}
	if g.PointStyle.Texture.isCPUReleased() && d.pointCount() > 0 {
		return cpuReleasedDrawError(d)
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
