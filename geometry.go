// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"

	"nimbleterminal.dev/nt3d/clod"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/sh"
)

// Point is a rendered point, sprite, or 3D Gaussian splat in local coordinates.
// Datum is an application-defined picking identifier.
type Point struct {
	// GaussianAxes are the three rotated one-sigma axes in local coordinates.
	// Used only by GaussianPoint; affine transforms scale and rotate these axes.
	GaussianAxes [3]nt3dmath.Vec3
	Frame        uint32 // Atlas frame offset, added to PointStyle.Frame (row-major, wrapping).
	Position     nt3dmath.Vec3
	Radius       float32
	Color        color.RGBA
	Datum        int
}

// Vertex is a mesh or line vertex in local coordinates. Zero normals are unlit.
type Vertex struct {
	Position, Normal nt3dmath.Vec3
	Color            color.RGBA
}

// Tangent is a vertex's tangent frame for normal mapping: the direction
// in which the normal map's U grows along the surface, and W, +1 or -1,
// its handedness: the bitangent is W × (normal × Direction), as glTF
// defines it. A zero Direction perturbs nothing at that vertex.
type Tangent struct {
	Direction nt3dmath.Vec3
	W         float32
}

// Box is an axis-aligned box primitive in local coordinates with nonnegative Size.
// Datum is an application-defined picking identifier.
type Box struct {
	Min, Size nt3dmath.Vec3
	Color     color.RGBA
	Datum     int
}

// DropShadow lays a soft dark disc under a geometry, on the plane at the
// bottom of its world bounds (or FixedFloor at FloorZ), centered under them: as if lit from
// straight above by nothing in particular. It needs no light. Strength is
// how dark the disc's center is, 0..1; zero means no drop shadow. Radius
// is the disc's radius in world units; zero means the bounds' larger
// horizontal half extent. Every instance of a shared geometry gets one.
// Wireframe and picking ignore it.
type DropShadow struct {
	Strength float32
	Radius   float32
	// FixedFloor places the disc at world-space FloorZ instead of the bounds bottom.
	// The plane is not transformed with the instance; geometry still supplies its XY center.
	FixedFloor bool
	FloorZ     float32
}

// geometryState is what a scene knows about a geometry it stores, beyond what
// the application wrote: that its arrays were checked when they were stored
// (the certificates), which part of them changed last (the updates), how its
// skin is posed, its bounds at rest, and where it sits among its node's
// levels of detail. A frame carries it beside each geometry (Draw), so that
// renderers can skip the checks and upload only what changed. Geometry in a
// frame built by hand has none, and is checked and uploaded whole.
type geometryState struct {
	pointUpdate    *pointUpdate
	meshUpdate     *meshUpdate
	meshCert       meshCertificate
	stored         *storedGeometry
	posed          *posedGeometry
	cpu            *cpuGeometryStore
	shared         *SharedGeometry
	retainKeys     []geometryKey
	lodTierPlusOne int
	restBounds     nt3dmath.AABB
	// maxPointRadius is the largest Radius among the points, or more: what a
	// pick bounds their reach on screen by without reading them all. Zero
	// when no scene has measured it.
	maxPointRadius    float32
	certifiedWorld    nt3dmath.Mat4
	hasCertifiedWorld bool
	meshClusters      *meshClusterSet
	occluders         []storedOccluder
	visSpans          []triSpan
	visTriangles      int
	hasVisSpans       bool
	cameraOccluded    bool
}

// noState is the state of geometry no scene vouches for.
var noState geometryState

// sceneGeometry is a geometry as a scene holds it: the application's data and
// what the scene knows about it.
type sceneGeometry struct {
	Geometry
	geometryState
	cpuShared    bool // It is a SharedGeometry's own, which nothing changes.
	cpuDropped   bool // The scene has let go of slices a renderer released.
	matPrivate   bool
	matSnapEpoch uint64
}

// Geometry contains points, indexed triangles, boxes, line pairs, and arrow instances.
// It is plain data, every field the application's to fill in: what a scene
// works out about a geometry it stores is kept beside it, not inside it.
// Scene setters copy geometry; frame consumers must treat snapshots as read-only.
type Geometry struct {
	Billboard    *Billboard          // Optional camera-facing transform, resolved by Scene.Frame.
	Displacement *VertexDisplacement // Optional vertex displacement shader + Go fallback for indexed triangles.

	// WireGrid optionally describes a row-major rectangular vertex lattice (NX, NY).
	// Wireframe draws viewport-adaptive rows/columns instead of triangle edges.
	// BuildHeightfield sets this automatically; clear it if changing mesh topology.
	WireGrid [2]int

	LightMapUV []UV // Independent baked irradiance coordinates, required by LightMap.
	NormalUV   []UV // Optional independent normal-map UVs; nil uses UV.
	// Tangents optionally gives each vertex its tangent frame for normal
	// mapping. Supplying precomputed Tangents (for example from glTF TANGENT
	// attributes or an offline GenerateTangents pass) skips scene-upload tangent
	// generation; nil generates them when a normal-mapped geometry is set on a
	// scene, or falls back to a per-triangle basis: see GenerateTangents.
	Tangents []Tangent
	// Layer optionally selects the 0-based texture-array layer (and Material.Layers
	// entry) for each vertex; nil uses layer 0 for every vertex.
	Layer    []uint16
	UV       []UV      // One per vertex when textured.
	Material *Material // Applies to indexed triangles only.
	Points   []Point
	// GaussianSH optionally holds 1, 4, 9, or 16 RGB coefficients per point,
	// point-major, in nt3dsh ordering. PLY coefficients include DC, but not the
	// 0.5 display offset. Nil uses Point.Color. Alpha remains Point.Color.A.
	GaussianSH []nt3dsh.RGB
	// GaussianSHPalette optionally shares the bands above DC among the
	// points. With it GaussianSH holds only the DC, one RGB per point, and
	// GaussianSHLabels names each point's centroid; the evaluated
	// coefficients are the DC, then that centroid's. Both are set or both nil,
	// and only for GaussianPoint. Like Clusters, the palette is shared by
	// pointer with scene copies and geometry operations: do not alter one
	// after use. ExpandSHPalette makes per-point coefficients again.
	GaussianSHPalette *SHPalette
	// GaussianSHLabels is each point's centroid in GaussianSHPalette.
	GaussianSHLabels []uint16
	// GaussianSHTransform maps local view rays to the SH coordinate frame.
	// Zero means identity. TransformGeometry preserves this frame exactly,
	// including under nonuniform scale, without reprojecting coefficients.
	GaussianSHTransform nt3dmath.Mat4
	// PointStyle is how Points are drawn: their shape, the units of their
	// radii, and how they blend.
	PointStyle PointStyle
	// Clusters groups the points for level of detail: the renderers draw a
	// budgeted prefix of each cluster's progressive order (see
	// Frame.SplatBudget). Decoders build it for Gaussian clouds;
	// nt3dclod.Build makes one. Point updates and geometry operations drop
	// it, since it describes the positions it was built from. Validate
	// checks the set on any geometry that carries one; the renderers use it
	// only for GaussianPoint. The set is shared by pointer with scene
	// copies, so a caller who Rebuilds or Refits it alters every geometry
	// that holds it.
	Clusters   *nt3dclod.Set
	Vertices   []Vertex
	Indices    []uint32
	Boxes      []Box
	Lines      []Vertex
	LineWidth  float32 // Render pixels for Lines; zero defaults to 1.
	Arrows     []Arrow
	Bounds     nt3dmath.AABB
	DropShadow DropShadow
	Outline    OutlineStyle
	// Occluders optionally supplies conservative solid convex volumes (axis-aligned
	// boxes or extruded convex XY footprint prisms) enclosed inside or on opaque
	// geometry, used when FrameOptions.Occlude is enabled. Cutout, transparent,
	// transmissive, and holdout geometries cannot carry occluders.
	Occluders []Occluder
	// GPUBoxes optionally draws boxes from caller-owned GPU buffers, through
	// a GPUSession only (see GPUBoxes). A geometry with them holds nothing
	// else, and its bounds include GPUBoxes.Bounds.
	GPUBoxes *GPUBoxes
	// GPUPoints optionally draws points straight from caller-owned GPU point,
	// item-index (such as nt3dclod.GPU.Items), and indirect buffers through a
	// GPUSession only (see GPUPoints).
	GPUPoints *GPUPoints
	// Volume optionally shows a dense 3D scalar field, ray marched by the
	// software and GPU renderers as VolumeStyle says (see Volume). A geometry
	// with one holds nothing else, and its bounds are Volume.Bounds. The
	// volume is shared by pointer with scene copies and frames.
	Volume *Volume
	// VolumeStyle is how Volume is drawn: its mode, scalar range, transfer
	// function, step and clip planes.
	VolumeStyle VolumeStyle
	// VolumeNext is a second volume that VolumeStyle.Blend goes toward: the
	// next moment of a field that changes, such as a simulation's next step
	// or a scan's next phase. It is of Volume's own size, format and place.
	// Every sample drawn is then the mean of the two's, by Blend, with their
	// light so mixed too. Both must be held whole: neither has a
	// VolumeSource, and a GPU that would draw either in bricks is ErrVolume.
	VolumeNext *Volume
	// VolumeLabels optionally lays a field of labels over Volume, of the
	// same size: a segmentation, drawn as VolumeStyle.Labels says each label
	// is. It is shared by pointer, as the volume is.
	VolumeLabels *VolumeLabels
	// KeepCPU opts out of CPU slice release when a GPUSession has
	// SetReleaseCPU(true), keeping CPU vertex, index, and primitive arrays for
	// nodes that are picked with Scene.Pick / Scene.TryPick or rendered in
	// software.
	KeepCPU bool
}

// MaxMeshIndices is the most indices one geometry's mesh may have, three to a
// triangle, on every device. The GPU renderer keeps a 48-byte record for each
// index, vertices shared or not, in a storage buffer; 128 MiB
// (DefaultBindingLimit) is the largest binding that WebGPU promises, and so
// the largest mesh that can be drawn wherever WebGPU can. MaxMeshTriangles is
// the same limit, counted in faces. MaxPoints is the same limit for points,
// whose records are 20 bytes; textured points keep a 48-byte record too.
// Gaussian splats keep an axis record and spherical harmonics as well,
// compact by default (24-byte axes, one byte a coefficient channel) and float
// with PointStyle.Precise (48-byte axes, 12 bytes a coefficient), so those
// geometries hold fewer: see MaxGaussians and MaxPreciseGaussians. A device
// that offers a larger binding holds more once SetBindingLimit raises the
// limit: MeshTriangleLimit, MeshIndexLimit, and PointLimit give the counts in
// force.
const (
	MaxMeshTriangles = DefaultBindingLimit / 48 / 3
	MaxMeshIndices   = 3 * MaxMeshTriangles
	MaxPoints        = DefaultBindingLimit / 20
)

// MaxGaussians is the most Gaussian splats one geometry holds with that many
// RGB spherical harmonic coefficients each (0 for none; else 1, 4, 9, or 16,
// degrees 0 to 3), in the default compact records at the binding limit in
// force: each buffer must fit the binding, the 24-byte axis records and the
// SH, three bytes a coefficient, and no geometry holds more than
// MaxPointIndex. Other counts give 0. PointStyle.Precise keeps float records
// and holds fewer: see MaxPreciseGaussians. A geometry with an SH palette
// holds more than this for its coefficient count: its per-splat SH is DC
// plus a two-byte label, so MaxGaussians(1) bounds it.
func MaxGaussians(coefficients int) int {
	limit := BindingLimit()
	most := min(PointLimit(), limit/24)
	switch coefficients {
	case 0:
		return most
	case 1, 4, 9, 16:
		return min(most, limit/(3*coefficients))
	}
	return 0
}

// MaxPreciseGaussians is MaxGaussians for a geometry with PointStyle.Precise:
// the 48-byte axis records and the SH, 64 bytes plus 12 a coefficient, must
// each fit the binding.
func MaxPreciseGaussians(coefficients int) int {
	limit := BindingLimit()
	most := min(PointLimit(), limit/48)
	switch coefficients {
	case 0:
		return most
	case 1, 4, 9, 16:
		return min(most, (limit-64)/(12*coefficients))
	}
	return 0
}

// validateClusters checks that a set describes n points: its Order holds each
// index once, and its clusters tile Order in sequence.
func validateClusters(s *nt3dclod.Set, n int) error {
	if err := validateClusterBounds(s, n); err != nil {
		return err
	}
	seen := make([]bool, n)
	for _, i := range s.Order {
		if seen[i] {
			return fmt.Errorf("nt3d: clusters order is not a permutation of the points")
		}
		seen[i] = true
	}
	return nil
}

// validateClusterBounds checks what the renderers need of a set to read
// only n points: an Order of n indices below n, which its clusters tile in
// sequence. Frames check only this; that Order holds each index once is
// SetGeometry's and Validate's to check.
func validateClusterBounds(s *nt3dclod.Set, n int) error {
	if len(s.Order) != n {
		return fmt.Errorf("nt3d: clusters order has %d items for %d points", len(s.Order), n)
	}
	for _, i := range s.Order {
		if int64(i) >= int64(n) {
			return fmt.Errorf("nt3d: clusters order indexes past the points")
		}
	}
	next := int64(0)
	for _, c := range s.Clusters {
		if c.Count == 0 || int64(c.First) != next {
			return fmt.Errorf("nt3d: clusters do not tile the order")
		}
		next += int64(c.Count)
	}
	if next != int64(n) {
		return fmt.Errorf("nt3d: clusters do not tile the order")
	}
	return nil
}

func validateGeometry(g Geometry) error { return validateGeometryCert(g, false) }

func validateGeometryCert(g Geometry, certifiedMesh bool) error {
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
	if g.Volume != nil {
		if err := validateVolumeGeometry(&g); err != nil {
			return err
		}
	} else if !g.VolumeStyle.zero() || g.VolumeLabels != nil || g.VolumeNext != nil {
		return fmt.Errorf("%w: a volume style, labels or a next volume without a volume", ErrVolume)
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
	if g.WireGrid != ([2]int{}) {
		nx, ny := g.WireGrid[0], g.WireGrid[1]
		if nx < 2 || ny < 2 || nx > len(g.Vertices) || ny > len(g.Vertices)/nx || nx*ny != len(g.Vertices) {
			return fmt.Errorf("nt3d: invalid wire grid dimensions")
		}
	}

	if !validWidth(g.LineWidth) {
		return fmt.Errorf("nt3d: invalid line width")
	}
	if len(g.Arrows) > MaxArrows {
		return fmt.Errorf("nt3d: arrow count exceeds cap")
	}
	for _, a := range g.Arrows {
		if !finiteVec(a.Start) || !finiteVec(a.End) || !validWidth(a.Width) || !validFloat(a.HeadSize) || a.HeadSize < 0 || a.HeadSize > 64 {
			return fmt.Errorf("nt3d: invalid arrow")
		}
	}

	if err := validateLightMap(g); err != nil {
		return err
	}
	if len(g.NormalUV) != 0 && len(g.NormalUV) != len(g.Vertices) {
		return fmt.Errorf("nt3d: normal UV length mismatch")
	}
	if len(g.Tangents) != 0 && len(g.Tangents) != len(g.Vertices) {
		return fmt.Errorf("nt3d: tangent length mismatch")
	}
	if !certifiedMesh {
		for _, t := range g.Tangents {
			if !finiteVec(t.Direction) || t.W != 1 && t.W != -1 {
				return fmt.Errorf("nt3d: invalid tangent")
			}
		}
	}
	if extended(g) && len(g.Indices) > MeshIndexLimit()/2 {
		return fmt.Errorf("nt3d: mesh with extended UV or tangent data exceeds GPU binding limit")
	}
	if !certifiedMesh {
		for _, uv := range g.LightMapUV {
			if !validFloat(uv.U, uv.V) {
				return fmt.Errorf("nt3d: non-finite lightmap UV")
			}
		}
		for _, uv := range g.NormalUV {
			if !validFloat(uv.U, uv.V) {
				return fmt.Errorf("nt3d: non-finite normal UV")
			}
		}
	}
	if len(g.UV) != 0 && len(g.UV) != len(g.Vertices) {
		return fmt.Errorf("nt3d: UV length mismatch")
	}
	if len(g.Layer) != 0 && len(g.Layer) != len(g.Vertices) {
		return fmt.Errorf("nt3d: vertex layer length mismatch")
	}
	if err := checkMaterial(g.Material, len(g.UV) == len(g.Vertices)); err != nil {
		return err
	}
	if err := validateLayerOutline(g.Outline, g.Material); err != nil {
		return err
	}
	if err := validateOccluders(g.Occluders, g.Material); err != nil {
		return err
	}
	if !certifiedMesh && len(g.Layer) > 0 {
		layerCount := g.Material.layerCount()
		for _, l := range g.Layer {
			if int(l) >= layerCount {
				return fmt.Errorf("nt3d: vertex layer %d out of range for %d material layers", l, layerCount)
			}
		}
	}
	if !certifiedMesh {
		for _, uv := range g.UV {
			if !validFloat(uv.U, uv.V) {
				return fmt.Errorf("nt3d: non-finite UV")
			}
		}
	}

	if err := validateGaussianSH(g, false); err != nil {
		return err
	}
	if err := validPointStyle(g.PointStyle); err != nil {
		return err
	}
	for _, p := range g.Points {
		if !validFloat(p.Position.X, p.Position.Y, p.Position.Z) || !validPointRadius(g.PointStyle.Units, p.Radius) || !validGaussian(g.PointStyle, p) {
			return fmt.Errorf("nt3d: invalid point geometry")
		}
	}
	if g.Clusters != nil {
		if err := validateClusters(g.Clusters, len(g.Points)); err != nil {
			return err
		}
	}
	if !certifiedMesh {
		for _, v := range g.Vertices {
			if !validFloat(v.Position.X, v.Position.Y, v.Position.Z, v.Normal.X, v.Normal.Y, v.Normal.Z) {
				return fmt.Errorf("nt3d: non-finite vertex")
			}
		}
	}
	for _, v := range g.Lines {
		if !validFloat(v.Position.X, v.Position.Y, v.Position.Z) {
			return fmt.Errorf("nt3d: non-finite line")
		}
	}
	for _, b := range g.Boxes {
		if !validFloat(b.Min.X, b.Min.Y, b.Min.Z, b.Size.X, b.Size.Y, b.Size.Z) || min(b.Size.X, b.Size.Y, b.Size.Z) < 0 || !finiteVec(b.Min.Add(b.Size)) {
			return fmt.Errorf("nt3d: invalid box")
		}
	}
	if g.Bounds.IsValid() && (!validFloat(g.Bounds.Min.X, g.Bounds.Min.Y, g.Bounds.Min.Z, g.Bounds.Max.X, g.Bounds.Max.Y, g.Bounds.Max.Z) || g.Bounds.Max.X < g.Bounds.Min.X || g.Bounds.Max.Y < g.Bounds.Min.Y || g.Bounds.Max.Z < g.Bounds.Min.Z) {
		return fmt.Errorf("nt3d: invalid bounds")
	}

	// A mesh may give each face vertices of its own, so it may have as many
	// vertices as indices.
	if len(g.Points) > PointLimit() || len(g.Vertices) > MeshIndexLimit() || len(g.Indices) > MeshIndexLimit() || len(g.Boxes) > 512*512 || len(g.Lines) > 2*512*512 {
		return fmt.Errorf("nt3d: geometry exceeds cap")
	}
	// Each per-point buffer is one storage binding: the 20-byte records;
	// the axis or sprite records, 24 bytes a Gaussian splat, or 48 bytes
	// for a Precise one or a textured sprite; and the SH, 3 bytes a
	// coefficient (rounded up to 4) beside a 64-byte header buffer in
	// the compact records, or 64 bytes and 12 a coefficient with Precise.
	// A palette adds its centroids' coefficients, and in the compact records
	// the 16-bit labels, 2 bytes a point (rounded up to 4); Precise labels
	// fill a buffer of their own that the point count already bounds.
	// The compact header is always small enough to need no check.
	axis := 48
	if g.PointStyle.Shape == GaussianPoint && !g.PointStyle.Precise {
		axis = 24
	}
	sprites := g.PointStyle.Shape == GaussianPoint || g.PointStyle.Texture != nil
	banded := g.GaussianSHPalette.Stride() * g.GaussianSHPalette.Count()
	sh := 64 + 12*(len(g.GaussianSH)+banded)
	if !g.PointStyle.Precise {
		sh = (3*len(g.GaussianSH)+3)&^3 + 3*banded
		if g.GaussianSHPalette != nil {
			sh += (2*len(g.Points) + 3) &^ 3
		}
	}
	if limit := BindingLimit(); len(g.Points)*20 > limit || sprites && len(g.Points)*axis > limit || (len(g.GaussianSH) > 0 || banded > 0) && sh > limit {
		return fmt.Errorf("nt3d: geometry exceeds the GPU binding limit")
	}
	if len(g.Indices)%3 != 0 || len(g.Lines)%2 != 0 {
		return fmt.Errorf("nt3d: incomplete triangle or line")
	}
	if !certifiedMesh {
		for _, i := range g.Indices {
			if int(i) >= len(g.Vertices) {
				return fmt.Errorf("nt3d: invalid vertex index")
			}
		}
	}
	return nil
}

// extended reports whether a geometry's mesh needs the GPU's extension
// record for each index, beside its primary one: a normal-mapped mesh
// with tangents, independent normal UVs, or a flow field. Such meshes hold at most half
// the triangles of others (MaxMeshTriangles/2).
func extended(g Geometry) bool {
	return g.Material != nil && (g.Material.LightMap != nil || g.Material.Normal.Map != nil && (len(g.NormalUV) > 0 || len(g.Tangents) > 0 || g.Material.Normal.Flow.Map != nil))
}

// boxVertices uses outward counterclockwise faces, matching the GPU box shader.
func boxVertices(b Box) []Vertex {
	corners := []nt3dmath.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 0, Y: 1, Z: 1}}
	faces := [][4]int{{0, 3, 2, 1}, {4, 5, 6, 7}, {0, 1, 5, 4}, {3, 7, 6, 2}, {0, 4, 7, 3}, {1, 2, 6, 5}}
	out := make([]Vertex, 0, 36)
	for _, f := range faces {
		n := corners[f[1]].Sub(corners[f[0]]).Cross(corners[f[2]].Sub(corners[f[0]])).Normalize()
		for _, j := range []int{0, 1, 2, 0, 2, 3} {
			p := corners[f[j]]
			p = b.Min.Add(nt3dmath.Vec3{X: p.X * b.Size.X, Y: p.Y * b.Size.Y, Z: p.Z * b.Size.Z})
			out = append(out, Vertex{p, n, b.Color})
		}
	}
	return out
}
