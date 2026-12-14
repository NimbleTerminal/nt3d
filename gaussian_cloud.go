// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"slices"

	"nimbleterminal.dev/nt3d/clod"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/sh"
)

// GaussianPatchID identifies a batch of runtime-inserted Gaussians in a
// GaussianCloud.
type GaussianPatchID uint64

type gaussianPatch struct {
	id       GaussianPatchID
	points   []Point
	sh       []nt3dsh.RGB
	bounds   nt3dmath.AABB
	clusters *nt3dclod.Set
}

// GaussianCloud manages runtime insertion and removal of 3D Gaussian splats
// inside a single Gaussian Geometry so inserted patches share one depth-sort
// slot with the surrounding cloud and sort cleanly back-to-front per splat.
//
// If the base cloud uses spherical harmonics (per-point or SHPalette), newly
// inserted points automatically synthesize view-independent DC coefficients
// from Point.Color and bind to a zero higher-order band entry without mutating
// the caller's palette. When the base cloud carries Clusters, Geometry keeps
// those base clusters intact and appends each non-empty patch as clusters of
// its own so budgeted level of detail stays active.
//
// A cloud is not part of a scene. After a change, give its Geometry to the
// scene with SetGeometry or SetNodeGeometry.
type GaussianCloud struct {
	base         Geometry
	shStride     int // RGB entries per point in GaussianSH (0 when color-only)
	zeroLabel    uint16
	nextID       GaussianPatchID
	patches      []gaussianPatch
	patchPoints  int
	patchCluster int

	dirty    bool
	shrunk   bool
	appended int
	built    Geometry

	ptsBuf      []Point
	shBuf       []nt3dsh.RGB
	labelsBuf   []uint16
	orderBuf    []uint32
	clustersBuf []nt3dclod.Cluster
}

// NewGaussianCloud wraps base for runtime Gaussian insertion and removal.
// base may have zero points as long as its PointStyle is configured for
// GaussianPoint (WorldUnits, AlphaBlend, no texture).
func NewGaussianCloud(base Geometry) (*GaussianCloud, error) {
	if base.PointStyle.Shape != GaussianPoint {
		return nil, fmt.Errorf("nt3d: GaussianCloud requires PointStyle.Shape == GaussianPoint")
	}
	if err := validPointStyle(base.PointStyle); err != nil {
		return nil, err
	}
	if err := base.Validate(); err != nil {
		return nil, err
	}
	g := base.Clone()
	c := &GaussianCloud{
		nextID: 1,
	}
	if g.GaussianSHPalette != nil {
		origDegree := g.GaussianSHPalette.Degree
		label, pal, ok := ensureZeroSHCentroid(g.GaussianSHPalette)
		if ok {
			g.GaussianSHPalette = pal
			c.zeroLabel = label
			c.shStride = 1
		} else {
			ExpandSHPalette(&g)
			c.shStride = nt3dsh.Count(origDegree)
		}
	}
	if g.GaussianSHPalette == nil && len(g.GaussianSH) > 0 && len(g.Points) > 0 {
		c.shStride = len(g.GaussianSH) / len(g.Points)
	}
	g.Points = slices.Clip(g.Points)
	g.GaussianSH = slices.Clip(g.GaussianSH)
	g.GaussianSHLabels = slices.Clip(g.GaussianSHLabels)
	g.Bounds = GeometryBounds(g)
	c.base = g
	c.built = g
	return c, nil
}

func ensureZeroSHCentroid(p *SHPalette) (uint16, *SHPalette, bool) {
	stride := p.Stride()
	count := p.Count()
	if stride <= 0 || count <= 0 {
		return 0, nil, false
	}
	for i := range count {
		allZero := true
		for _, rgb := range p.Coefficients[i*stride : (i+1)*stride] {
			if rgb != (nt3dsh.RGB{}) {
				allZero = false
				break
			}
		}
		if allZero {
			return uint16(i), p, true
		}
	}
	if count >= 65536 {
		return 0, nil, false
	}
	coeffs := make([]nt3dsh.RGB, len(p.Coefficients)+stride)
	copy(coeffs, p.Coefficients)
	return uint16(count), &SHPalette{Degree: p.Degree, Coefficients: coeffs}, true
}

// Insert validates and adds points as a removable patch in the cloud. No
// points is an empty patch, which adds nothing and is removed as any other.
func (c *GaussianCloud) Insert(points []Point) (GaussianPatchID, error) {
	total := c.Count() + len(points)
	limit := c.maxPoints()
	if total > limit {
		return 0, fmt.Errorf("nt3d: GaussianCloud exceeds point limit (%d > %d)", total, limit)
	}
	var bounds nt3dmath.AABB
	var positions []nt3dmath.Vec3
	if len(points) > 0 && c.base.Clusters != nil {
		positions = make([]nt3dmath.Vec3, len(points))
	}
	for i, p := range points {
		if !finiteVec(p.Position) || !validPointRadius(WorldUnits, p.Radius) || !validGaussian(c.base.PointStyle, p) {
			return 0, fmt.Errorf("nt3d: invalid Gaussian at patch index %d", i)
		}
		bounds.Include(p.Position)
		if positions != nil {
			positions[i] = p.Position
		}
	}

	var patchClusters *nt3dclod.Set
	if positions != nil {
		var err error
		patchClusters, err = nt3dclod.Build(positions, nt3dclod.Options{})
		if err != nil {
			return 0, err
		}
		if len(c.base.Clusters.Clusters)+c.patchCluster+len(patchClusters.Clusters) > nt3dclod.MaxClusters {
			return 0, fmt.Errorf("nt3d: GaussianCloud exceeds cluster limit (%d)", nt3dclod.MaxClusters)
		}
	}

	var patchSH []nt3dsh.RGB
	if len(points) > 0 && c.shStride > 0 {
		patchSH = make([]nt3dsh.RGB, len(points)*c.shStride)
		for i, p := range points {
			patchSH[i*c.shStride] = nt3dsh.RGB{
				float32(SHDCFromColor(float64(p.Color.R) / 255)),
				float32(SHDCFromColor(float64(p.Color.G) / 255)),
				float32(SHDCFromColor(float64(p.Color.B) / 255)),
			}
		}
	}

	id := c.nextID
	c.nextID++
	c.patches = append(c.patches, gaussianPatch{
		id:       id,
		points:   slices.Clone(points),
		sh:       patchSH,
		bounds:   bounds,
		clusters: patchClusters,
	})
	if len(points) > 0 {
		c.patchPoints += len(points)
		if patchClusters != nil {
			c.patchCluster += len(patchClusters.Clusters)
		}
		c.dirty = true
	} else if !c.dirty {
		c.appended = len(c.patches)
	}
	return id, nil
}

// Remove deletes a previously inserted patch, reporting whether id was present.
func (c *GaussianCloud) Remove(id GaussianPatchID) bool {
	for i := range c.patches {
		if c.patches[i].id == id {
			p := c.patches[i]
			c.patches = slices.Delete(c.patches, i, i+1)
			if len(p.points) > 0 {
				c.patchPoints -= len(p.points)
				if p.clusters != nil {
					c.patchCluster -= len(p.clusters.Clusters)
				}
				c.dirty = true
				c.shrunk = true
				c.appended = 0
			} else if i < c.appended {
				// An empty patch still occupies a slot in the copied prefix.
				// Dropping it while a later patch is dirty must shrink that
				// prefix too, or the later patch is treated as already copied.
				c.appended--
			}
			return true
		}
	}
	return false
}

// ClearPatches removes every runtime-inserted patch while keeping the base cloud.
func (c *GaussianCloud) ClearPatches() {
	if len(c.patches) == 0 {
		return
	}
	hadPoints := c.patchPoints > 0
	c.patches = nil
	c.patchPoints = 0
	c.patchCluster = 0
	c.appended = 0
	if hadPoints {
		c.dirty = true
		c.shrunk = true
	}
}

// Count returns the total number of Gaussians (base plus inserted patches).
func (c *GaussianCloud) Count() int {
	return len(c.base.Points) + c.patchPoints
}

func (c *GaussianCloud) maxPoints() int {
	coeffs := c.shStride
	if c.base.GaussianSHPalette != nil {
		coeffs = 1
	}
	if c.base.PointStyle.Precise {
		return MaxPreciseGaussians(coeffs)
	}
	return MaxGaussians(coeffs)
}

// Geometry returns the base Gaussians and every patch now held as one
// Geometry. The cloud keeps it until its next change and returns the same one
// meanwhile, so treat it as read-only; a scene copies what it is given.
//
// When the base cloud has Clusters, the returned Geometry keeps them and adds
// each non-empty patch as clusters of its own, so budgeted level of detail
// remains active across patches.
func (c *GaussianCloud) Geometry() Geometry {
	if !c.dirty {
		return c.built
	}
	if c.patchPoints == 0 {
		c.built = c.base
		c.dirty = false
		c.shrunk = false
		c.appended = len(c.patches)
		c.ptsBuf = nil
		c.shBuf = nil
		c.labelsBuf = nil
		c.orderBuf = nil
		c.clustersBuf = nil
		return c.built
	}

	baseN := len(c.base.Points)
	total := baseN + c.patchPoints
	tailCap := min(c.maxPoints(), baseN+max(256, 2*c.patchPoints))

	if c.shrunk || cap(c.ptsBuf) < total {
		next := make([]Point, baseN, tailCap)
		copy(next, c.base.Points)
		c.ptsBuf = next
		if c.shStride > 0 {
			nextSH := make([]nt3dsh.RGB, baseN*c.shStride, tailCap*c.shStride)
			copy(nextSH, c.base.GaussianSH)
			c.shBuf = nextSH
		}
		if c.base.GaussianSHPalette != nil {
			nextLabels := make([]uint16, baseN, tailCap)
			copy(nextLabels, c.base.GaussianSHLabels)
			c.labelsBuf = nextLabels
		}
		c.appended = 0
	}

	if c.base.Clusters != nil {
		baseC := len(c.base.Clusters.Clusters)
		totalC := baseC + c.patchCluster
		if c.shrunk || cap(c.orderBuf) < total || cap(c.clustersBuf) < totalC {
			c.orderBuf = make([]uint32, baseN, tailCap)
			copy(c.orderBuf, c.base.Clusters.Order)
			c.clustersBuf = make([]nt3dclod.Cluster, baseC, min(nt3dclod.MaxClusters, baseC+max(16, 2*c.patchCluster)))
			copy(c.clustersBuf, c.base.Clusters.Clusters)
			c.appended = 0
		}
	}

	ptAt := baseN
	clAt := 0
	if c.base.Clusters != nil {
		clAt = len(c.base.Clusters.Clusters)
	}
	for _, p := range c.patches[:c.appended] {
		ptAt += len(p.points)
		if p.clusters != nil {
			clAt += len(p.clusters.Clusters)
		}
	}

	c.ptsBuf = c.ptsBuf[:ptAt]
	if c.shStride > 0 {
		c.shBuf = c.shBuf[:ptAt*c.shStride]
	}
	if c.base.GaussianSHPalette != nil {
		c.labelsBuf = c.labelsBuf[:ptAt]
	}
	if c.base.Clusters != nil {
		c.orderBuf = c.orderBuf[:ptAt]
		c.clustersBuf = c.clustersBuf[:clAt]
	}

	for _, patch := range c.patches[c.appended:] {
		if len(patch.points) == 0 {
			continue
		}
		pointOffset := uint32(len(c.ptsBuf))
		c.ptsBuf = append(c.ptsBuf, patch.points...)
		if c.shStride > 0 {
			c.shBuf = append(c.shBuf, patch.sh...)
		}
		if c.base.GaussianSHPalette != nil {
			for range patch.points {
				c.labelsBuf = append(c.labelsBuf, c.zeroLabel)
			}
		}
		if c.base.Clusters != nil {
			orderOffset := uint32(len(c.orderBuf))
			for _, idx := range patch.clusters.Order {
				c.orderBuf = append(c.orderBuf, pointOffset+idx)
			}
			for _, cl := range patch.clusters.Clusters {
				cl.First += orderOffset
				c.clustersBuf = append(c.clustersBuf, cl)
			}
		}
	}

	bounds := c.base.Bounds
	for _, patch := range c.patches {
		if len(patch.points) > 0 {
			bounds.Include(patch.bounds.Min)
			bounds.Include(patch.bounds.Max)
		}
	}

	g := c.base
	g.Points = c.ptsBuf[:total:total]
	if c.shStride > 0 {
		g.GaussianSH = c.shBuf[: total*c.shStride : total*c.shStride]
	}
	if g.GaussianSHPalette != nil {
		g.GaussianSHLabels = c.labelsBuf[:total:total]
	}
	if c.base.Clusters != nil {
		totalC := len(c.clustersBuf)
		g.Clusters = &nt3dclod.Set{
			Clusters: c.clustersBuf[:totalC:totalC],
			Order:    c.orderBuf[:total:total],
		}
	}
	g.Bounds = bounds

	c.built = g
	c.dirty = false
	c.shrunk = false
	c.appended = len(c.patches)
	return g
}

// FlatGaussians describes a planar grid of thin, surface-aligned Gaussian
// splats sampled from Image, suitable for inserting surface marks or decals
// directly into a 3DGS scene.
//
// It is placed as a Decal is: Normal points out of the surface, Up is the
// image's upward direction before it is made perpendicular to Normal, and
// neither need be unit length. Width and Height are the patch's size on the
// surface, and NormalOffset lifts it off the surface along Normal. Every
// length is in the scene's units; none is built in.
type FlatGaussians struct {
	Image        image.Image
	Center       nt3dmath.Vec3
	Normal       nt3dmath.Vec3
	Up           nt3dmath.Vec3
	Width        float32
	Height       float32
	NormalOffset float32
	// Thickness is each splat's sigma along Normal. Zero means an eighth of
	// the smaller grid cell, which keeps the patch thin beside its texels.
	Thickness float32
	// Columns and Rows cap the sampling grid resolution; zero defaults to the
	// image dimensions clamped to 64×64.
	Columns, Rows int
	// AlphaCutoff skips texels with alpha below this byte threshold (default 16).
	AlphaCutoff uint8
}

// BuildFlatGaussians converts non-transparent texels of f.Image into flat
// anisotropic Gaussian Points aligned to the plane at f.Center lifted by
// f.NormalOffset along the normal. An image with no texel at or above the
// alpha cutoff is not an error: it yields no points, and GaussianCloud.Insert
// takes them as an empty patch.
func BuildFlatGaussians(f FlatGaussians) ([]Point, error) {
	if f.Image == nil {
		return nil, fmt.Errorf("nt3d: FlatGaussians requires an image")
	}
	b := f.Image.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, fmt.Errorf("nt3d: FlatGaussians image must be non-empty")
	}
	frame, err := newSurfaceFrame("FlatGaussians", f.Center, f.Normal, f.Up, f.NormalOffset)
	if err != nil {
		return nil, err
	}
	if !positive(f.Width, f.Height) {
		return nil, fmt.Errorf("nt3d: FlatGaussians dimensions must be positive and finite")
	}
	if !validFloat(f.Thickness) || f.Thickness < 0 {
		return nil, fmt.Errorf("nt3d: FlatGaussians thickness must be finite and nonnegative")
	}
	n, right, up := frame.normal, frame.right, frame.up

	cols, rows := f.Columns, f.Rows
	if cols == 0 {
		cols = min(b.Dx(), 64)
	}
	if rows == 0 {
		rows = min(b.Dy(), 64)
	}
	if cols < 1 || cols > 512 || rows < 1 || rows > 512 {
		return nil, fmt.Errorf("nt3d: FlatGaussians grid must be 1..512 per side")
	}
	cutoff := f.AlphaCutoff
	if cutoff == 0 {
		cutoff = 16
	}

	cellW := f.Width / float32(cols)
	cellH := f.Height / float32(rows)
	// Neighboring Gaussians overlap a little (0.68 sigma a cell), so strokes
	// are solid, and the patch is thin beside its texels.
	sigmaX := cellW * 0.68
	sigmaY := cellH * 0.68
	sigmaZ := f.Thickness
	if sigmaZ == 0 {
		sigmaZ = min(cellW, cellH) / 8
	}
	axes := [3]nt3dmath.Vec3{
		right.Scale(sigmaX),
		up.Scale(sigmaY),
		n.Scale(sigmaZ),
	}
	radius := 3 * max(sigmaX, sigmaY, sigmaZ)
	origin := f.Center.Add(n.Scale(f.NormalOffset))

	var pts []Point
	for ry := range rows {
		vFrac := (float64(ry) + 0.5) / float64(rows)
		srcY := b.Min.Y + min(b.Dy()-1, int(vFrac*float64(b.Dy())))
		yOff := float32(0.5-vFrac) * f.Height
		for cx := range cols {
			uFrac := (float64(cx) + 0.5) / float64(cols)
			srcX := b.Min.X + min(b.Dx()-1, int(uFrac*float64(b.Dx())))
			nrgba := color.NRGBAModel.Convert(f.Image.At(srcX, srcY)).(color.NRGBA)
			if nrgba.A < cutoff {
				continue
			}
			xOff := float32(uFrac-0.5) * f.Width
			pos := origin.Add(right.Scale(xOff)).Add(up.Scale(yOff))
			pts = append(pts, Point{
				Position:     pos,
				Radius:       radius,
				Color:        color.RGBA(nrgba),
				GaussianAxes: axes,
			})
		}
	}
	return pts, nil
}
