// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"sync"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// ErrVolume reports an invalid volume: a grid whose sizes, samples, spacing
// or axes cannot mean anything, a style whose values cannot, a Geometry with
// a Volume and any other content, or a volume a GPU device cannot hold.
var ErrVolume = errors.New("nt3d: invalid volume")

// VolumeFormat is how a volume's samples are stored. They are kept, and
// uploaded, as they are given: nothing is converted to display bytes.
type VolumeFormat uint8

const (
	VolumeUint8   VolumeFormat = iota // One unsigned byte a sample.
	VolumeInt16                       // Two bytes a sample, signed.
	VolumeUint16                      // Two bytes a sample, unsigned.
	VolumeFloat32                     // Four bytes a sample: a finite float32.
)

// Bytes is the size of one sample.
func (f VolumeFormat) Bytes() int {
	switch f {
	case VolumeUint8:
		return 1
	case VolumeFloat32:
		return 4
	}
	return 2
}

func (f VolumeFormat) String() string {
	switch f {
	case VolumeUint8:
		return "uint8"
	case VolumeInt16:
		return "int16"
	case VolumeUint16:
		return "uint16"
	case VolumeFloat32:
		return "float32"
	}
	return fmt.Sprintf("VolumeFormat(%d)", uint8(f))
}

const (
	// MaxVolumeDimension is the most samples a volume has along one axis:
	// the largest 3D texture every WebGPU device holds. A device may hold
	// less of it than WebGPU promises; a GPU renderer then returns ErrVolume.
	MaxVolumeDimension = 2048
	// MaxVolumeBytes is the most sample bytes one volume holds.
	MaxVolumeBytes = 1 << 30
	// MaxVolumeStops is the most stops a transfer function has.
	MaxVolumeStops = 64
	// MaxVolumeClips is the most clip planes a volume style has.
	MaxVolumeClips = 6
	// MaxVolumeSections is the most sections a volume style has.
	MaxVolumeSections = 4
	// MaxVolumeLines is the most VolumeStyle.Lines a volume style has.
	MaxVolumeLines = 32
	// MaxVolumeOutlineEdges is the most line segments a volume's pass draws:
	// enough for the box, every section's slab and MaxVolumeLines lines.
	MaxVolumeOutlineEdges = 96
	// MaxVolumeSteps is the most samples one ray takes through a volume. A
	// ray whose stretch inside the volume would need more at the style's
	// Step takes this many longer steps instead, across the whole stretch.
	MaxVolumeSteps = 2048
)

// VolumeGrid describes a dense 3D scalar field for NewVolume: a box of
// samples and where they lie.
//
// Sample (i, j, k) is at index i + Size[0]·(j + Size[1]·k) of the one
// sample slice that is set: i runs fastest, then j, then k. Grid coordinates
// count samples, with each sample at its integer coordinates: sample
// (i, j, k) is a point at (i, j, k), the center of its voxel, and the field
// reaches half a voxel beyond the outermost samples, from -0.5 to Size-0.5
// on each axis.
//
// Origin, Axes and Spacing place the grid in the geometry's local
// coordinates: sample (i, j, k) is at
//
//	Origin + i·Spacing.X·Axes[0] + j·Spacing.Y·Axes[1] + k·Spacing.Z·Axes[2]
//
// Spacing is applied here and nowhere else. A node's transform then places
// the local coordinates in the world, as it does any geometry's, and should
// not repeat the spacing as a scale.
type VolumeGrid struct {
	// Size is the number of samples along i, j and k, each 1 to
	// MaxVolumeDimension, holding at most MaxVolumeBytes together.
	Size [3]int
	// Exactly one of Uint8, Int16, Uint16 and Float32 holds the samples,
	// Size[0]·Size[1]·Size[2] of them, unless Source supplies them.
	// NewVolume keeps the slice without copying it. Float32 samples must be
	// finite.
	Uint8   []uint8
	Int16   []int16
	Uint16  []uint16
	Float32 []float32
	// Source supplies the samples instead, a box at a time as they are
	// needed, in Format: for a volume too large to hold whole, or too slow
	// to read at once. Each axis may then have up to
	// MaxVolumeSourceDimension samples, and MaxVolumeBytes does not apply.
	// Range must then say what the samples span, since nothing has read
	// them: the scalar range a VolumeStyle maps when it names none.
	// CacheBytes is the most memory the volume keeps of what it has read;
	// zero means DefaultVolumeCacheBytes.
	Source     VolumeSource
	Format     VolumeFormat
	Range      [2]float32
	CacheBytes int64
	// Origin is the local position of sample (0, 0, 0): of its center.
	Origin nt3dmath.Vec3
	// Axes are the unit directions in which i, j and k grow, in local
	// coordinates. All zero means X, Y and Z. They must be independent but
	// need not be perpendicular (a tilted scan's are not), nor right-handed.
	Axes [3]nt3dmath.Vec3
	// Spacing is the distance between neighboring sample centers along each
	// axis, in local units. All zero means 1 along each.
	Spacing nt3dmath.Vec3
}

// Volume is a dense 3D scalar field: a box of samples, and where they lie in
// local coordinates. It never changes after NewVolume makes it, so scenes,
// frames and renderers share it by pointer: a frame snapshot costs a pointer,
// an old snapshot stays valid, and a GPU renderer uploads the samples once
// however often the camera, the node's transform or the VolumeStyle changes.
// Geometry.Volume shows one. To show other samples, make another Volume.
//
// Volumes are experimental: this type, VolumeGrid, VolumeSource,
// VolumeStyle, VolumeLabels, VolumeBudget, VolumePick and what goes with
// them may change in a later release.
type Volume struct {
	size                     [3]int
	format                   VolumeFormat
	u8                       []uint8
	i16                      []int16
	u16                      []uint16
	f32                      []float32
	spacing                  nt3dmath.Vec3
	gridToLocal, localToGrid nt3dmath.Mat4
	bounds                   nt3dmath.AABB
	lo, hi                   float32
	id                       uint64
	// The lattice of bricks the volume is drawn in when it is not drawn
	// whole (volume_brick.go): brick is a brick's edge, in cells.
	brick      int
	lattice    [3]int
	source     VolumeSource
	cache      *brickCache
	rangesOnce sync.Once
	ranges     []float32
	lights     volumeLights // What its scattered light was last (volume_scatter.go).
}

// NewVolume checks a grid and makes a volume of it. It keeps the grid's
// sample slice rather than copying it, as a volume may be large: do not
// alter the samples afterward. An invalid grid is ErrVolume.
func NewVolume(grid VolumeGrid) (*Volume, error) {
	v := &Volume{size: grid.Size, brick: volumeBrickEdge, source: grid.Source}
	most := MaxVolumeDimension
	if grid.Source != nil {
		most = MaxVolumeSourceDimension
	}
	count := int64(1)
	for k, n := range grid.Size {
		if n < 1 || n > most {
			return nil, fmt.Errorf("%w: size %d along axis %d, outside 1..%d", ErrVolume, n, k, most)
		}
		count *= int64(n) // At most 4096³ = 2³⁶: no overflow.
	}
	v.lattice = brickLattice(v.size, v.brick)
	set := 0
	var have int
	if grid.Uint8 != nil {
		set, have, v.format, v.u8 = set+1, len(grid.Uint8), VolumeUint8, grid.Uint8
	}
	if grid.Int16 != nil {
		set, have, v.format, v.i16 = set+1, len(grid.Int16), VolumeInt16, grid.Int16
	}
	if grid.Uint16 != nil {
		set, have, v.format, v.u16 = set+1, len(grid.Uint16), VolumeUint16, grid.Uint16
	}
	if grid.Float32 != nil {
		set, have, v.format, v.f32 = set+1, len(grid.Float32), VolumeFloat32, grid.Float32
	}
	if grid.Source != nil {
		if set != 0 {
			return nil, fmt.Errorf("%w: a grid with a Source holds no samples of its own", ErrVolume)
		}
		if grid.Format > VolumeFloat32 {
			return nil, fmt.Errorf("%w: unknown format %d", ErrVolume, grid.Format)
		}
		if !validFloat(grid.Range[0], grid.Range[1]) || !(grid.Range[0] < grid.Range[1]) {
			return nil, fmt.Errorf("%w: a grid with a Source names the Range of its samples, smallest first", ErrVolume)
		}
		if grid.CacheBytes < 0 {
			return nil, fmt.Errorf("%w: negative CacheBytes", ErrVolume)
		}
		v.format = grid.Format
	} else {
		if set != 1 {
			return nil, fmt.Errorf("%w: exactly one of Uint8, Int16, Uint16 and Float32 holds the samples", ErrVolume)
		}
		if grid.Format != 0 || grid.Range != ([2]float32{}) || grid.CacheBytes != 0 {
			return nil, fmt.Errorf("%w: Format, Range and CacheBytes go with a Source", ErrVolume)
		}
		if count*int64(v.format.Bytes()) > MaxVolumeBytes {
			return nil, fmt.Errorf("%w: %d×%d×%d %s samples exceed MaxVolumeBytes (%d)", ErrVolume, grid.Size[0], grid.Size[1], grid.Size[2], v.format, MaxVolumeBytes)
		}
		if int64(have) != count {
			return nil, fmt.Errorf("%w: %d samples for a %d×%d×%d grid, which holds %d", ErrVolume, have, grid.Size[0], grid.Size[1], grid.Size[2], count)
		}
	}

	spacing := grid.Spacing
	if spacing == (nt3dmath.Vec3{}) {
		spacing = nt3dmath.Vec3{X: 1, Y: 1, Z: 1}
	}
	if !finiteVec(spacing) || !(min(spacing.X, spacing.Y, spacing.Z) > 0) {
		return nil, fmt.Errorf("%w: spacing must be positive and finite along every axis, or all zero for 1", ErrVolume)
	}
	axes := grid.Axes
	if axes == ([3]nt3dmath.Vec3{}) {
		axes = [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {Z: 1}}
	}
	for k, a := range axes {
		if !finiteVec(a) || !(abs(a.Dot(a)-1) <= 2e-3) {
			return nil, fmt.Errorf("%w: axis %d is not a unit direction", ErrVolume, k)
		}
	}
	if !finiteVec(grid.Origin) {
		return nil, fmt.Errorf("%w: non-finite origin", ErrVolume)
	}
	if !(abs(axes[0].Cross(axes[1]).Dot(axes[2])) >= 1e-3) {
		return nil, fmt.Errorf("%w: axes are not independent", ErrVolume)
	}
	v.spacing = spacing
	s := [3]float32{spacing.X, spacing.Y, spacing.Z}
	v.gridToLocal = nt3dmath.Identity()
	for k, a := range axes {
		v.gridToLocal[4*k], v.gridToLocal[4*k+1], v.gridToLocal[4*k+2] = a.X*s[k], a.Y*s[k], a.Z*s[k]
	}
	v.gridToLocal[12], v.gridToLocal[13], v.gridToLocal[14] = grid.Origin.X, grid.Origin.Y, grid.Origin.Z
	var ok bool
	if v.localToGrid, ok = v.gridToLocal.InverseAffine(); !ok || !validFloat(v.localToGrid[:]...) {
		return nil, fmt.Errorf("%w: spacing and axes cannot be inverted", ErrVolume)
	}
	for c := range 8 {
		p := v.gridToLocal.Point(v.corner(c))
		if !finiteVec(p) {
			return nil, fmt.Errorf("%w: the grid's corners are not finite", ErrVolume)
		}
		v.bounds.Include(p)
	}
	switch {
	case v.source != nil:
		v.lo, v.hi = grid.Range[0], grid.Range[1]
		budget := grid.CacheBytes
		if budget == 0 {
			budget = DefaultVolumeCacheBytes
		}
		v.cache = newBrickCache(v, budget)
	case v.format == VolumeUint8:
		v.lo, v.hi = sampleRange(v.u8)
	case v.format == VolumeInt16:
		v.lo, v.hi = sampleRange(v.i16)
	case v.format == VolumeUint16:
		v.lo, v.hi = sampleRange(v.u16)
	default:
		v.lo, v.hi = sampleRange(v.f32)
		// A sample that is not a number fails every comparison, so the
		// range would not hold it: add them up to find one, or an infinity.
		sum := float32(0)
		for _, s := range v.f32 {
			sum += s - s // Zero for a finite sample, not a number otherwise.
		}
		if sum != 0 || !validFloat(v.lo, v.hi) {
			return nil, fmt.Errorf("%w: float32 samples must be finite", ErrVolume)
		}
	}
	v.id = nextRevision.Add(1)
	return v, nil
}

// volumeSample is a sample as a volume stores it.
type volumeSample interface {
	uint8 | int16 | uint16 | float32
}

func sampleRange[T volumeSample](data []T) (float32, float32) {
	lo, hi := data[0], data[0]
	for _, s := range data {
		lo, hi = min(lo, s), max(hi, s)
	}
	return float32(lo), float32(hi)
}

// corner is one of the eight corners of the field's box, in grid coordinates.
func (v *Volume) corner(c int) nt3dmath.Vec3 {
	p := nt3dmath.Vec3{X: -.5, Y: -.5, Z: -.5}
	if c&1 != 0 {
		p.X = float32(v.size[0]) - .5
	}
	if c&2 != 0 {
		p.Y = float32(v.size[1]) - .5
	}
	if c&4 != 0 {
		p.Z = float32(v.size[2]) - .5
	}
	return p
}

// Size is the number of samples along i, j and k.
func (v *Volume) Size() [3]int { return v.size }

// Format is how the samples are stored.
func (v *Volume) Format() VolumeFormat { return v.format }

// Bytes is the size of the samples: what a volume that holds them has in
// memory, and what a GPU renderer uploads of one it draws whole, once. See
// ByteSize for a volume a VolumeSource supplies.
func (v *Volume) Bytes() int { return int(min(v.ByteSize(), math.MaxInt)) }

// ByteSize is the size of all the samples, which for a volume a
// VolumeSource supplies may be more than memory holds.
func (v *Volume) ByteSize() int64 {
	return int64(v.size[0]) * int64(v.size[1]) * int64(v.size[2]) * int64(v.format.Bytes())
}

// Sourced reports whether a VolumeSource supplies the samples.
func (v *Volume) Sourced() bool { return v.source != nil }

// Spacing is the distance between neighboring sample centers along i, j and
// k, in local units.
func (v *Volume) Spacing() nt3dmath.Vec3 { return v.spacing }

// Range is the smallest and largest sample, or what the grid said a
// VolumeSource's are: the scalar range a VolumeStyle maps when it names
// none.
func (v *Volume) Range() (lo, hi float32) { return v.lo, v.hi }

// GridToLocal takes grid coordinates, which count samples, to the geometry's
// local coordinates: the grid's Origin, Axes and Spacing as one matrix.
func (v *Volume) GridToLocal() nt3dmath.Mat4 { return v.gridToLocal }

// LocalToGrid is the inverse of GridToLocal: it takes a local position to
// grid coordinates, where Sample reads the field.
func (v *Volume) LocalToGrid() nt3dmath.Mat4 { return v.localToGrid }

// Bounds is the local box that holds the whole field, the outer half voxels
// included: the Bounds of a Geometry that shows the volume.
func (v *Volume) Bounds() nt3dmath.AABB { return v.bounds }

// At is sample (i, j, k), as it is stored, and whether there is one. A
// volume with a VolumeSource reads the sample's brick if it does not hold
// it, and has no sample where the source fails.
func (v *Volume) At(i, j, k int) (float32, bool) {
	if v == nil || i < 0 || j < 0 || k < 0 || i >= v.size[0] || j >= v.size[1] || k >= v.size[2] {
		return 0, false
	}
	if v.source != nil {
		var m brickMemo
		return v.brickSample(&m, nil, float32(i), float32(j), float32(k))
	}
	at := i + v.size[0]*(j+v.size[1]*k)
	switch v.format {
	case VolumeUint8:
		return float32(v.u8[at]), true
	case VolumeInt16:
		return float32(v.i16[at]), true
	case VolumeUint16:
		return float32(v.u16[at]), true
	}
	return v.f32[at], true
}

// Sample reads the field at grid coordinates, as the renderers do: the
// eight samples around the position, mixed by how near each is (trilinear
// interpolation). Within half a voxel of the field's edge, beyond the
// outermost sample centers, the outermost samples continue unchanged.
// Outside the field (below -0.5 or above Size-0.5 on any axis) there is no
// value, and Sample reports false, as it does where a VolumeSource fails. A slice through the volume samples the
// points of its plane, taken through LocalToGrid.
func (v *Volume) Sample(grid nt3dmath.Vec3) (float32, bool) {
	if v == nil {
		return 0, false
	}
	hi := v.corner(7)
	if !(grid.X >= -.5 && grid.Y >= -.5 && grid.Z >= -.5 && grid.X <= hi.X && grid.Y <= hi.Y && grid.Z <= hi.Z) {
		return 0, false
	}
	if v.source != nil {
		var m brickMemo
		return v.brickSample(&m, nil, grid.X, grid.Y, grid.Z)
	}
	return v.sample(grid.X, grid.Y, grid.Z), true
}

// sample reads the field at grid coordinates, held to the sample centers.
func (v *Volume) sample(x, y, z float32) float32 {
	switch v.format {
	case VolumeUint8:
		return trilinear(v.u8, v.size, x, y, z)
	case VolumeInt16:
		return trilinear(v.i16, v.size, x, y, z)
	case VolumeUint16:
		return trilinear(v.u16, v.size, x, y, z)
	}
	return trilinear(v.f32, v.size, x, y, z)
}

// gridCell is the sample at or below a grid coordinate, the one above it,
// and how far the coordinate is from the first toward the second. The
// coordinate is held to the sample centers, 0..n-1, and one that is not a
// number reads the first sample.
func gridCell(x float32, n int) (int, int, float32) {
	last := float32(n - 1)
	if !(x > 0) {
		return 0, 0, 0
	}
	if x >= last {
		return n - 1, n - 1, 0
	}
	i := int(x)
	return i, i + 1, x - float32(i)
}

func trilinear[T volumeSample](data []T, size [3]int, x, y, z float32) float32 {
	i0, i1, fx := gridCell(x, size[0])
	j0, j1, fy := gridCell(y, size[1])
	k0, k1, fz := gridCell(z, size[2])
	row, slab := size[0], size[0]*size[1]
	a, b, c, d := j0*row+k0*slab, j1*row+k0*slab, j0*row+k1*slab, j1*row+k1*slab
	mix := func(p, q T) float32 { return float32(p) + (float32(q)-float32(p))*fx }
	lo := mix(data[a+i0], data[a+i1])
	lo += (mix(data[b+i0], data[b+i1]) - lo) * fy
	hi := mix(data[c+i0], data[c+i1])
	hi += (mix(data[d+i0], data[d+i1]) - hi) * fy
	return lo + (hi-lo)*fz
}

// VolumeMode is how the samples along a ray become a pixel.
type VolumeMode uint8

const (
	// VolumeMIP is a maximum intensity projection: the pixel shows the
	// largest sample its ray meets. The maximum is taken of the samples
	// themselves, interpolated, before any mapping; that one value is then
	// mapped through the style's Range and Transfer, and its opacity is how
	// much of the pixel it covers.
	VolumeMIP VolumeMode = iota
	// VolumeComposite accumulates along the ray, front to back: each sample,
	// mapped through Range and Transfer, emits its color and absorbs what is
	// behind it in proportion to its opacity.
	VolumeComposite
)

// VolumeStop is one point of a transfer function: at Value, 0..1 across the
// style's Range, the field has Color, whose alpha is its opacity (straight,
// not premultiplied).
type VolumeStop struct {
	Value float32
	Color color.RGBA
}

// VolumeOpacityStop is one point of an opacity function: at Value, 0..1
// across the style's Range, the field is this opaque.
type VolumeOpacityStop struct {
	Value, Opacity float32
}

// VolumeLighting shades a composited volume by the field's gradient, as if
// each place were a small piece of the surface the field is level along
// there: where the samples change, the volume takes light and shows its
// shape; where they do not, there is no surface to light and it is drawn
// as it is unlit. The zero value is no lighting, and costs nothing; with
// it, each sample that is not transparent reads six more to find its
// gradient. VolumeMIP is not lit.
//
// The gradient is taken by central differences a sample to either side,
// one-sided at the field's edge, in local units, so that spacing and the
// grid's axes are allowed for: a boundary is as steep, and faces the same
// way, however the grid samples it.
type VolumeLighting struct {
	// Ambient is the share of a sample's color that it shows whatever the
	// light; Diffuse the share it shows where it faces the light, either
	// way; Specular the brightness of a white highlight, as sharp as
	// Shininess, of which zero means 32. Lighting is on when Diffuse,
	// Specular or GradientOpacity is not zero.
	Ambient, Diffuse, Specular, Shininess float32
	// Direction points toward the light, in the scene's space, so that the
	// light stays put as the volume turns. Zero means the light is at the
	// camera, and turns with it.
	Direction nt3dmath.Vec3
	// Edge is how steep the field must be to be lit in full: the share of
	// the style's Range it changes by in one local unit. Shallower places
	// are lit in proportion. Zero means a quarter of the range across the
	// volume's smallest spacing.
	Edge float32
	// GradientOpacity thins the volume where the field is level, up to 1:
	// at 1 a sample is as opaque as its gradient is steep, by Edge, so that
	// boundaries show and what lies evenly between them does not.
	GradientOpacity float32
}

func (l *VolumeLighting) on() bool { return l.Diffuse > 0 || l.Specular > 0 || l.GradientOpacity > 0 }

func (l *VolumeLighting) validate() error {
	if !validFloat(l.Ambient, l.Diffuse, l.Specular, l.Shininess, l.Edge, l.GradientOpacity) || !finiteVec(l.Direction) ||
		l.Ambient < 0 || l.Diffuse < 0 || l.Specular < 0 || l.Shininess < 0 || l.Edge < 0 || l.GradientOpacity < 0 || l.GradientOpacity > 1 ||
		max(l.Ambient, l.Diffuse, l.Specular) > 16 || l.Shininess > 4096 {
		return fmt.Errorf("%w: lighting must be finite and not negative, its strengths at most 16 and its gradient opacity at most 1", ErrVolume)
	}
	return nil
}

// VolumeOutline is a line the volume's own pass draws over it: where a
// section's plane cuts the volume's box, or the box's edges. It is
// antialiased, as wide on the screen wherever it lies, drawn whichever way
// its plane is turned to the camera (edge-on it is one line), and over the
// volume itself. The zero value draws nothing.
type VolumeOutline struct {
	// Color is the line's color, and its alpha the line's opacity. A zero
	// alpha draws no line.
	Color color.RGBA
	// Width is the line's width in render pixels. Zero means 1.5.
	Width float32
	// Through shows the line through opaque geometry in front of it. It is
	// otherwise hidden where a surface is nearer than the line itself.
	Through bool
}

// VolumeSlab is how a section of some Thickness shows the samples across
// it.
type VolumeSlab uint8

const (
	VolumeSlabMean VolumeSlab = iota // Their average.
	VolumeSlabMax                    // The largest: a thin-slab maximum intensity projection.
	VolumeSlabMin                    // The smallest.
)

// VolumeSection draws the field itself on a plane through the volume: a
// flat picture of the samples the plane passes through, at the plane's own
// depth, among whatever of the volume is drawn in front of and behind it.
// The zero value but for its Plane is an opaque section in gray across the
// style's Range.
//
// A section does not cut the volume: VolumeStyle.Clip does, and a section
// on a clip plane's own Plane shows the cut face. Without that clip plane
// the volume is drawn on both sides of the section, in front of it and,
// through what the section leaves, behind.
type VolumeSection struct {
	// Plane is where the section lies. The side its Normal points to is the
	// side a Thickness extends to; otherwise only the plane matters, not
	// which way it faces.
	Plane VolumeClip
	// Opacity is how much of what is behind the section it hides, up to 1.
	// Zero means 1.
	Opacity float32
	// Color tints the section. Zero means white.
	Color color.RGBA
	// Transfer colors the section by the style's transfer function,
	// ignoring the function's opacity, instead of in gray.
	Transfer bool
	// Range is the scalar range the section spans, as VolumeStyle.Range is
	// for the volume: a window of its own. Both zero means the style's.
	Range [2]float32
	// Thickness makes the section a slab: it shows, by Slab, the samples
	// along each ray between the plane and one this far beyond it along
	// Normal, in local units. Zero shows the samples on the plane.
	Thickness float32
	Slab      VolumeSlab
	// Outline draws where the plane cuts the volume's box, the whole box
	// whatever the clip planes leave of the volume, and where the far face
	// of a slab does.
	Outline VolumeOutline
	// Hollow draws no section, only its Outline: a plane marked in the
	// volume without the field drawn on it.
	Hollow bool
}

// Section is where a plane cuts the volume's box: the corners of the
// polygon, in order around it, in local coordinates. A plane that misses
// the box has none. A Facing plane has no place without a view: Resolve it
// first.
func (v *Volume) Section(plane VolumeClip) []nt3dmath.Vec3 {
	if v == nil || plane.Facing || plane.validate() != nil {
		return nil
	}
	return nt3dmath.BoxSection(v.corner(0), v.corner(7), v.gridToLocal, plane.Normal, plane.Offset, nil)
}

// VolumeStyle is how a Geometry's Volume is drawn. It is display state
// alone: changing it, like moving the camera or the node, copies and uploads
// no samples. The zero value is a maximum intensity projection of the whole
// field in white, the smallest sample transparent and the largest opaque.
type VolumeStyle struct {
	Mode VolumeMode
	// Range is the scalar range the transfer function spans, in the units
	// the samples are stored in: a sample of Range[0] maps to 0 and one of
	// Range[1] to 1, and samples beyond either end are held to that end.
	// Range[0] may be the larger, which inverts the mapping. Both zero means
	// the volume's own Range, its smallest and largest sample.
	Range [2]float32
	// Transfer gives the mapped value its color and opacity: stops in
	// non-decreasing Value order, mixed linearly between neighbors (in
	// linear light when the frame works in it), the first and last holding
	// outside them. Two stops at one Value make a step. Nil means white,
	// with opacity equal to the mapped value. The renderers read it from a
	// table of 256 entries across 0..1, so a step is that fine.
	Transfer []VolumeStop
	// OpacityLength is the length of ray, in local units, across which a
	// sample of opacity a absorbs a of what is behind it; a ray step of
	// another length absorbs 1-(1-a)^(step/OpacityLength), so the picture
	// does not depend on Step. Zero means the smallest of the volume's
	// spacings: opacity is then per voxel. VolumeMIP ignores it.
	OpacityLength float32
	// Step is the distance between a ray's samples, in local units, and so
	// in the volume's own measure whatever the camera's zoom or the node's
	// scale. Zero means half the smallest of the volume's spacings. See
	// MaxVolumeSteps.
	Step float32
	// Blend is how far each sample is from Volume's toward the geometry's
	// VolumeNext's, 0 to 1. Where the samples are densities the one fades
	// into the other; where they are distances from a surface, the surface
	// moves.
	Blend float32
	// Clip cuts the volume by planes, at most MaxVolumeClips of them.
	Clip []VolumeClip
	// Opacity, when it is not nil, gives the mapped value its opacity apart
	// from its color: stops as Transfer's are, mixed linearly, and Transfer
	// then gives the color alone. One function can so be edited without
	// the other.
	Opacity []VolumeOpacityStop
	// Lighting shades a composited volume by the field's gradient.
	Lighting VolumeLighting
	// Scattering lights a composited volume from within, by a sun and a sky
	// whose light the volume itself shades: a cloud, smoke, fog.
	Scattering VolumeScattering
	// Sections draws the field on planes through the volume, at most
	// MaxVolumeSections of them.
	Sections []VolumeSection
	// SectionTransfer, when it is not nil, is the transfer function of the
	// sections whose Transfer is set, in place of Transfer: a color scale
	// for the planes apart from the volume's around them.
	SectionTransfer []VolumeStop
	// Box draws the edges of the volume's box.
	Box VolumeOutline
	// Lines are marks drawn over the volume by its own pass, at most
	// MaxVolumeLines: a crosshair, a region's outline, a ruler. See
	// VolumeLine, and CrosshairLines and the functions beside it.
	Lines []VolumeLine
	// Labels is how each label of the geometry's VolumeLabels is drawn:
	// Labels[i] is label i's. Label 0 is no label, so Labels[0] is not read,
	// and a label beyond the slice is not drawn.
	Labels []VolumeLabel
	// SectionOpacity is short for one more section: on the first clip
	// plane, in gray across Range, of this opacity. Zero is none.
	SectionOpacity float32
}

func (s *VolumeStyle) validate() error {
	if s.Mode > VolumeComposite {
		return fmt.Errorf("%w: unknown mode %d", ErrVolume, s.Mode)
	}
	if !validFloat(s.Range[0], s.Range[1]) || s.Range[0] == s.Range[1] && s.Range[0] != 0 {
		return fmt.Errorf("%w: range must be finite, and its ends differ (or both be zero for the volume's own)", ErrVolume)
	}
	if !validFloat(s.OpacityLength, s.Step) || s.OpacityLength < 0 || s.Step < 0 {
		return fmt.Errorf("%w: opacity length and step must be finite and not negative", ErrVolume)
	}
	if len(s.Transfer) > MaxVolumeStops {
		return fmt.Errorf("%w: %d transfer stops, more than MaxVolumeStops (%d)", ErrVolume, len(s.Transfer), MaxVolumeStops)
	}
	if len(s.SectionTransfer) > MaxVolumeStops || len(s.Opacity) > MaxVolumeStops {
		return fmt.Errorf("%w: more than MaxVolumeStops (%d) stops in a section transfer or opacity function", ErrVolume, MaxVolumeStops)
	}
	for _, stops := range [][]VolumeStop{s.Transfer, s.SectionTransfer} {
		for i, stop := range stops {
			if !(stop.Value >= 0 && stop.Value <= 1) || i > 0 && stop.Value < stops[i-1].Value {
				return fmt.Errorf("%w: transfer stop values must be 0..1 and not decrease", ErrVolume)
			}
		}
	}
	for i, stop := range s.Opacity {
		if !(stop.Value >= 0 && stop.Value <= 1) || i > 0 && stop.Value < s.Opacity[i-1].Value || !(stop.Opacity >= 0 && stop.Opacity <= 1) {
			return fmt.Errorf("%w: opacity stops must have values and opacities of 0..1, the values not decreasing", ErrVolume)
		}
	}
	if err := s.Lighting.validate(); err != nil {
		return err
	}
	if !(s.Blend >= 0 && s.Blend <= 1) {
		return fmt.Errorf("%w: a blend must be 0..1", ErrVolume)
	}
	if err := s.Scattering.validate(); err != nil {
		return err
	}
	if len(s.Lines) > MaxVolumeLines {
		return fmt.Errorf("%w: %d lines, more than MaxVolumeLines (%d)", ErrVolume, len(s.Lines), MaxVolumeLines)
	}
	for _, l := range s.Lines {
		if !finiteVec(l.A) || !finiteVec(l.B) || !validWidth(l.Width) {
			return fmt.Errorf("%w: a line needs finite ends and a width a line may have", ErrVolume)
		}
	}
	if len(s.Labels) > MaxVolumeLabels {
		return fmt.Errorf("%w: %d label styles, more than MaxVolumeLabels (%d)", ErrVolume, len(s.Labels), MaxVolumeLabels)
	}
	for _, l := range s.Labels {
		if !(l.Solid >= 0 && l.Solid <= 1) {
			return fmt.Errorf("%w: a label's Solid must be 0..1", ErrVolume)
		}
	}
	if !(s.SectionOpacity >= 0 && s.SectionOpacity <= 1) || s.SectionOpacity > 0 && len(s.Clip) == 0 {
		return fmt.Errorf("%w: section opacity must be in [0,1] and requires a clip plane when enabled", ErrVolume)
	}
	if len(s.Clip) > MaxVolumeClips {
		return fmt.Errorf("%w: %d clip planes, more than MaxVolumeClips (%d)", ErrVolume, len(s.Clip), MaxVolumeClips)
	}
	for _, c := range s.Clip {
		if err := c.validate(); err != nil {
			return err
		}
	}
	count := len(s.Sections)
	if s.SectionOpacity > 0 {
		count++
	}
	if count > MaxVolumeSections {
		return fmt.Errorf("%w: %d sections, more than MaxVolumeSections (%d)", ErrVolume, count, MaxVolumeSections)
	}
	for i := range s.Sections {
		sec := &s.Sections[i]
		if err := sec.Plane.validate(); err != nil {
			return err
		}
		if !(sec.Opacity >= 0 && sec.Opacity <= 1) || !(sec.Thickness >= 0) || !validFloat(sec.Thickness) || sec.Slab > VolumeSlabMin {
			return fmt.Errorf("%w: a section's opacity must be 0..1, its thickness finite and not negative, and its slab a known one", ErrVolume)
		}
		if !validFloat(sec.Range[0], sec.Range[1]) || sec.Range[0] == sec.Range[1] && sec.Range[0] != 0 {
			return fmt.Errorf("%w: a section's range must be finite, and its ends differ (or both be zero for the style's)", ErrVolume)
		}
		if err := sec.Outline.validate(); err != nil {
			return err
		}
	}
	return s.Box.validate()
}

func (o VolumeOutline) validate() error {
	if !validWidth(o.Width) {
		return fmt.Errorf("%w: an outline's width must be finite, not negative, and no wider than a line may be", ErrVolume)
	}
	return nil
}

// zero reports whether a style holds nothing.
func (s *VolumeStyle) zero() bool {
	return s.Mode == 0 && s.Range == ([2]float32{}) && s.Transfer == nil && s.OpacityLength == 0 && s.Step == 0 && s.Clip == nil && s.SectionOpacity == 0 && s.Sections == nil && s.Box == (VolumeOutline{}) &&
		s.Opacity == nil && s.SectionTransfer == nil && s.Lighting == (VolumeLighting{}) && s.Scattering == (VolumeScattering{}) && s.Blend == 0 && s.Labels == nil && s.Lines == nil
}

// validateVolumeGeometry checks a geometry's volume and style, and that it
// holds nothing else.
// blendsToward reports whether a volume's samples can be mixed with next's. A
// scene and a GPUSession refuse a pair that cannot; the software renderer, given
// a frame made by hand, draws the volume alone.
func (v *Volume) blendsToward(next *Volume) bool {
	return next != nil && next.id != 0 && v.source == nil && next.source == nil &&
		next.size == v.size && next.format == v.format && next.gridToLocal == v.gridToLocal
}

func validateVolumeGeometry(g *Geometry) error {
	if g.Volume.id == 0 {
		return fmt.Errorf("%w: a Volume is made by NewVolume", ErrVolume)
	}
	if len(g.Points)+len(g.Vertices)+len(g.Indices)+len(g.Boxes)+len(g.Lines)+len(g.Arrows)+len(g.UV)+len(g.NormalUV)+len(g.Tangents)+len(g.GaussianSH)+len(g.GaussianSHLabels) != 0 ||
		g.GaussianSHPalette != nil || g.Clusters != nil || g.Material != nil || g.DropShadow.Strength != 0 || g.Outline.Width != 0 ||
		g.Displacement != nil || g.Billboard != nil || len(g.LightMapUV) != 0 || g.WireGrid != ([2]int{}) || g.PointStyle != (PointStyle{}) || g.LineWidth != 0 ||
		g.GPUBoxes != nil || g.GPUPoints != nil {
		return fmt.Errorf("%w: a geometry with a volume holds nothing else", ErrVolume)
	}
	if l := g.VolumeLabels; l != nil && (l.id == 0 || l.size != g.Volume.size) {
		return fmt.Errorf("%w: a volume's labels are made by NewVolumeLabels, of the volume's own size", ErrVolume)
	}
	if n := g.VolumeNext; n != nil {
		v := g.Volume
		if n.id == 0 || v.source != nil || n.source != nil {
			return fmt.Errorf("%w: a volume blends toward one made by NewVolume, and neither from a VolumeSource", ErrVolume)
		}
		if n.size != v.size || n.format != v.format || n.gridToLocal != v.gridToLocal {
			return fmt.Errorf("%w: a volume blends toward one of its own size, format and place", ErrVolume)
		}
	} else if g.VolumeStyle.Blend != 0 {
		return fmt.Errorf("%w: a Blend without a VolumeNext to go toward", ErrVolume)
	}
	if g.Volume.Sourced() && g.VolumeStyle.Scattering.on() {
		return fmt.Errorf("%w: a volume from a VolumeSource cannot scatter light, which would need all its samples", ErrVolume)
	}
	return g.VolumeStyle.validate()
}

// volumeLUTSize is how many entries the transfer function's table has.
const volumeLUTSize = 256

// volumeOpaque is the transmittance below which a compositing ray stops:
// what is behind could change the pixel by less than this.
const volumeOpaque = 1.0 / 512

// lut is the style's transfer function as the renderers read it: color and
// opacity, straight, at volumeLUTSize values across 0..1, the colors in
// linear light when the frame works in it and as encoded otherwise.
func (s *VolumeStyle) lut(linear bool) (out [volumeLUTSize][4]float32) {
	out = transferTable(s.Transfer, linear)
	if s.Opacity == nil {
		return out
	}
	next := 0 // The first stop beyond x.
	for i := range out {
		x := float32(i) / (volumeLUTSize - 1)
		for next < len(s.Opacity) && s.Opacity[next].Value <= x {
			next++
		}
		switch {
		case len(s.Opacity) == 0:
			out[i][3] = 0
		case next == 0:
			out[i][3] = s.Opacity[0].Opacity
		case next == len(s.Opacity):
			out[i][3] = s.Opacity[next-1].Opacity
		default:
			a, b := s.Opacity[next-1], s.Opacity[next]
			out[i][3] = a.Opacity + (b.Opacity-a.Opacity)*(x-a.Value)/(b.Value-a.Value)
		}
	}
	return out
}

// Evaluate is the color and opacity the style gives a sample of a volume:
// the sample mapped through Range, then Transfer and Opacity, as the
// renderers map it, for a legend, a preview or a readout beside a pick.
// The color is as the stops give it, not premultiplied.
func (s VolumeStyle) Evaluate(v *Volume, sample float32) color.NRGBA {
	if v == nil || s.validate() != nil {
		return color.NRGBA{}
	}
	c := volumeCaster{lut: s.lut(false)}
	c.lo, c.scale = s.scalarRange(v)
	rgba := c.transfer(c.mapped(sample))
	return color.NRGBA{R: unit8(rgba[0]), G: unit8(rgba[1]), B: unit8(rgba[2]), A: unit8(rgba[3])}
}

func unit8(x float32) uint8 { return uint8(min(max(x, 0), 1)*255 + .5) }

// transferTable is a transfer function as the renderers read it: color and
// opacity, straight, at volumeLUTSize values across 0..1.
func transferTable(stops []VolumeStop, linear bool) (out [volumeLUTSize][4]float32) {
	s := struct{ Transfer []VolumeStop }{stops}
	stop := func(c color.RGBA) [4]float32 {
		if linear {
			return [4]float32{srgbDecode[c.R], srgbDecode[c.G], srgbDecode[c.B], float32(c.A) / 255}
		}
		return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255}
	}
	next := 0 // The first stop beyond x.
	for i := range out {
		x := float32(i) / (volumeLUTSize - 1)
		if len(s.Transfer) == 0 {
			out[i] = [4]float32{1, 1, 1, x}
			continue
		}
		for next < len(s.Transfer) && s.Transfer[next].Value <= x {
			next++
		}
		switch {
		case next == 0:
			out[i] = stop(s.Transfer[0].Color)
		case next == len(s.Transfer):
			out[i] = stop(s.Transfer[next-1].Color)
		default:
			a, b := s.Transfer[next-1], s.Transfer[next]
			t := (x - a.Value) / (b.Value - a.Value)
			ca, cb := stop(a.Color), stop(b.Color)
			for k := range out[i] {
				out[i][k] = ca[k] + (cb[k]-ca[k])*t
			}
		}
	}
	return out
}

// scalarRange is the range the style maps, and one over its width.
func (s *VolumeStyle) scalarRange(v *Volume) (lo, inverse float32) {
	lo, hi := s.Range[0], s.Range[1]
	if lo == hi {
		lo, hi = v.lo, v.hi
	}
	if lo == hi {
		// A constant field has no range of its own: its format's, then.
		switch v.format {
		case VolumeUint8:
			lo, hi = 0, math.MaxUint8
		case VolumeInt16:
			lo, hi = math.MinInt16, math.MaxInt16
		case VolumeUint16:
			lo, hi = 0, math.MaxUint16
		default:
			hi = lo + 1
		}
	}
	return lo, 1 / (hi - lo)
}

// lengths is the style's step and opacity length, their defaults filled in.
func (s *VolumeStyle) lengths(v *Volume) (step, opacityLength float32) {
	finest := min(v.spacing.X, v.spacing.Y, v.spacing.Z)
	step, opacityLength = s.Step, s.OpacityLength
	if step == 0 {
		step = finest / 2
	}
	if opacityLength == 0 {
		opacityLength = finest
	}
	return step, opacityLength
}
