// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"math"
	"slices"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Occluders as the scene keeps them: checked, copied, moved with their
// geometry, and compiled to what the rasterizer draws.

func materialForbidsOccluders(m *Material) bool {
	if m == nil {
		return false
	}
	return m.cutout() || m.edgeOn() || m.blended() || m.holdout() || m.Transmission.Amount > 0
}

func validateOccludersMaterial(hasOccluders bool, m *Material) error {
	if hasOccluders && materialForbidsOccluders(m) {
		return errors.New("nt3d: cutout, transparent, transmissive, and holdout geometries cannot carry occluders")
	}
	return nil
}

func occluderHasBox(o Occluder) bool {
	return o.Box.IsValid() || o.Box.Min != (nt3dmath.Vec3{}) || o.Box.Max != (nt3dmath.Vec3{})
}

func validateOccluders(occs []Occluder, m *Material) error {
	if len(occs) == 0 {
		return nil
	}
	if err := validateOccludersMaterial(true, m); err != nil {
		return err
	}
	for _, o := range occs {
		hasBox := occluderHasBox(o)
		hasFP := len(o.Footprint) > 0
		if hasBox && hasFP {
			return errors.New("nt3d: occluder cannot set both Box and Footprint")
		}
		if !hasBox && !hasFP {
			return errors.New("nt3d: empty occluder")
		}
		if hasBox {
			if o.MinZ != 0 || o.MaxZ != 0 {
				return errors.New("nt3d: box occluder cannot set MinZ or MaxZ")
			}
			b := o.Box
			if !validFloat(b.Min.X, b.Min.Y, b.Min.Z, b.Max.X, b.Max.Y, b.Max.Z) ||
				b.Max.X < b.Min.X || b.Max.Y < b.Min.Y || b.Max.Z < b.Min.Z ||
				(b.Max.X-b.Min.X <= 1e-6 && b.Max.Y-b.Min.Y <= 1e-6) {
				return errors.New("nt3d: invalid occluder box")
			}
			continue
		}
		if len(o.Footprint) < 3 || len(o.Footprint) > 256 {
			return errors.New("nt3d: occluder footprint requires 3..256 vertices")
		}
		if !validFloat(o.MinZ, o.MaxZ) || o.MaxZ < o.MinZ {
			return errors.New("nt3d: invalid occluder prism Z range")
		}
		for _, p := range o.Footprint {
			if !validFloat(p[0], p[1]) {
				return errors.New("nt3d: non-finite occluder footprint vertex")
			}
		}
		if _, ok := cleanConvexFootprintCCW(o.Footprint); !ok {
			return errors.New("nt3d: occluder footprint must be a non-degenerate simple convex polygon")
		}
	}
	return nil
}

// cleanConvexFootprintCCW removes adjacent duplicate vertices, verifies that fp
// encloses positive area and has monotonic turning with winding number ±1
// (rejecting collinear, concave, and self-intersecting star polygons), and
// returns the vertices in CCW order.
func cleanConvexFootprintCCW(fp [][2]float32) ([][2]float32, bool) {
	if len(fp) < 3 {
		return nil, false
	}
	cleaned := make([][2]float32, 0, len(fp))
	for _, p := range fp {
		if len(cleaned) > 0 {
			prev := cleaned[len(cleaned)-1]
			dx, dy := float64(p[0])-float64(prev[0]), float64(p[1])-float64(prev[1])
			if dx*dx+dy*dy <= 1e-12 {
				continue
			}
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) >= 2 {
		first, last := cleaned[0], cleaned[len(cleaned)-1]
		dx, dy := float64(first[0])-float64(last[0]), float64(first[1])-float64(last[1])
		if dx*dx+dy*dy <= 1e-12 {
			cleaned = cleaned[:len(cleaned)-1]
		}
	}
	n := len(cleaned)
	if n < 3 {
		return nil, false
	}
	ox, oy := float64(cleaned[0][0]), float64(cleaned[0][1])
	var area2 float64
	for i := range n {
		ax, ay := float64(cleaned[i][0])-ox, float64(cleaned[i][1])-oy
		bx, by := float64(cleaned[(i+1)%n][0])-ox, float64(cleaned[(i+1)%n][1])-oy
		area2 += ax*by - bx*ay
	}
	if !(math.Abs(area2) > 1e-7) {
		return nil, false
	}
	orient := 1.0
	if area2 < 0 {
		orient = -1.0
	}
	var turnSum float64
	for i := range n {
		a := cleaned[i]
		b := cleaned[(i+1)%n]
		c := cleaned[(i+2)%n]
		e1x, e1y := float64(b[0])-float64(a[0]), float64(b[1])-float64(a[1])
		e2x, e2y := float64(c[0])-float64(b[0]), float64(c[1])-float64(b[1])
		l1 := math.Hypot(e1x, e1y)
		l2 := math.Hypot(e2x, e2y)
		if l1 <= 1e-6 || l2 <= 1e-6 {
			return nil, false
		}
		cross := (e1x*e2y - e1y*e2x) * orient
		dot := e1x*e2x + e1y*e2y
		if cross < -1e-5*l1*l2 {
			return nil, false
		}
		theta := math.Atan2(cross, dot)
		if theta > math.Pi-1e-4 {
			return nil, false // 180-degree fold-back spike.
		}
		turnSum += theta
	}
	if math.Abs(turnSum-2*math.Pi) > 1e-2 {
		return nil, false // Rejects self-intersecting star polygons (winding > 1).
	}
	if area2 < 0 {
		slices.Reverse(cleaned)
	}
	return cleaned, true
}

func cloneOccluders(in []Occluder) []Occluder {
	if in == nil {
		return nil
	}
	out := make([]Occluder, len(in))
	for i, o := range in {
		o.Footprint = slices.Clone(o.Footprint)
		out[i] = o
	}
	return out
}

// transformOccluders transforms local occluders by affine matrix m.
// Axis-aligned scales/translations preserve Box occluders; Z-axis rotations
// (yaw, reflection, XY shear/scale + Z scale/translation) convert Box occluders
// into exact 4-corner convex Footprint prisms and transform Footprint prisms
// directly; transforms that tilt local Z off the vertical axis conservatively
// drop occluders (returning nil).
func transformOccluders(in []Occluder, m nt3dmath.Mat4) []Occluder {
	if len(in) == 0 {
		return nil
	}
	// Local Z stays parallel to world Z iff m maps (0,0,1) to (0,0,mz) and
	// maps (1,0,0), (0,1,0) into the XY plane (m[2]==0, m[6]==0, m[8]==0, m[9]==0).
	if m[2] != 0 || m[6] != 0 || m[8] != 0 || m[9] != 0 {
		return nil
	}
	pureScaleTrans := m[1] == 0 && m[4] == 0
	out := make([]Occluder, 0, len(in))
	for _, o := range in {
		if occluderHasBox(o) {
			b := o.Box
			if pureScaleTrans {
				var tb nt3dmath.AABB
				tb.Include(m.Point(b.Min))
				tb.Include(m.Point(b.Max))
				out = append(out, Occluder{Box: tb})
				continue
			}
			z0 := m[10]*b.Min.Z + m[14]
			z1 := m[10]*b.Max.Z + m[14]
			if z0 > z1 {
				z0, z1 = z1, z0
			}
			raw := [4][2]float32{
				{b.Min.X, b.Min.Y},
				{b.Max.X, b.Min.Y},
				{b.Max.X, b.Max.Y},
				{b.Min.X, b.Max.Y},
			}
			fp := make([][2]float32, 4)
			for k, p := range raw {
				tp := m.Point(nt3dmath.Vec3{X: p[0], Y: p[1], Z: 0})
				fp[k] = [2]float32{tp.X, tp.Y}
			}
			if ccw, ok := cleanConvexFootprintCCW(fp); ok {
				out = append(out, Occluder{Footprint: ccw, MinZ: z0, MaxZ: z1})
			}
			continue
		}
		z0 := m[10]*o.MinZ + m[14]
		z1 := m[10]*o.MaxZ + m[14]
		if z0 > z1 {
			z0, z1 = z1, z0
		}
		fp := make([][2]float32, len(o.Footprint))
		for k, p := range o.Footprint {
			tp := m.Point(nt3dmath.Vec3{X: p[0], Y: p[1], Z: 0})
			fp[k] = [2]float32{tp.X, tp.Y}
		}
		if ccw, ok := cleanConvexFootprintCCW(fp); ok {
			out = append(out, Occluder{Footprint: ccw, MinZ: z0, MaxZ: z1})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func compileOccluders(in []Occluder) []storedOccluder {
	if len(in) == 0 {
		return nil
	}
	out := make([]storedOccluder, 0, len(in))
	for _, o := range in {
		if occluderHasBox(o) {
			var b nt3dmath.AABB
			b.Include(o.Box.Min)
			b.Include(o.Box.Max)
			out = append(out, storedOccluder{
				bounds: b,
				minZ:   b.Min.Z,
				maxZ:   b.Max.Z,
				isBox:  true,
			})
			continue
		}
		ccw, ok := cleanConvexFootprintCCW(o.Footprint)
		if !ok {
			continue
		}
		var b nt3dmath.AABB
		for _, p := range ccw {
			b.Include(nt3dmath.Vec3{X: p[0], Y: p[1], Z: o.MinZ})
			b.Include(nt3dmath.Vec3{X: p[0], Y: p[1], Z: o.MaxZ})
		}
		out = append(out, storedOccluder{
			bounds:    b,
			footprint: ccw,
			minZ:      o.MinZ,
			maxZ:      o.MaxZ,
			isBox:     false,
		})
	}
	return out
}
