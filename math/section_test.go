// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3dmath

import (
	"math"
	"testing"
)

// A plane cuts a box in a convex polygon of three to six corners, each on
// the plane and on the box's surface, in order around it and wound
// counterclockwise seen from the normal's side: a square across an axis, a
// triangle at a corner, a hexagon across the long diagonal, and the same
// when the box is turned and stretched. A plane that misses gives nothing.
func TestBoxSectionIsThePlanesPolygon(t *testing.T) {
	lower, upper := Vec3{-1, -2, -3}, Vec3{1, 2, 3}
	turned := Translation(Vec3{5, -4, 2}).Mul(RotationZ(.7)).Mul(RotationX(-.5)).Mul(Scaling(Vec3{2, 1, .5}))
	for _, m := range []Mat4{Identity(), turned} {
		toBox, ok := m.InverseAffine()
		if !ok {
			t.Fatal("no inverse")
		}
		center := m.Point(Vec3{})
		// A plane of the box's own space, as m takes it: its normal goes
		// by the inverse's transpose.
		normals := toBox.Transpose()
		for name, c := range map[string]struct {
			normal  Vec3
			beyond  float32 // The plane's offset from the box's center along normal.
			corners int
		}{
			"across z":     {normals.Direction(Vec3{Z: 1}), 0, 4},
			"across x":     {normals.Direction(Vec3{X: -1}), .3, 4},
			"the diagonal": {normals.Direction(Vec3{X: 1 / 1., Y: 1 / 2., Z: 1 / 3.}), 0, 6},
			"oblique":      {Vec3{.3, -.8, .5}, .2, 0},
			"missing":      {Vec3{0, 0, 1}, 1000, -1},
		} {
			offset := c.normal.Dot(center) + c.beyond
			got := BoxSection(lower, upper, m, c.normal, offset, nil)
			switch {
			case c.corners < 0:
				if len(got) != 0 {
					t.Errorf("%s: a plane that misses the box cut %d corners", name, len(got))
				}
				continue
			case c.corners > 0 && len(got) != c.corners, len(got) < 3 || len(got) > 6:
				t.Errorf("%s: %d corners, want %d", name, len(got), c.corners)
				continue
			}
			turns := float64(0)
			for i, p := range got {
				if d := c.normal.Dot(p) - offset; math.Abs(float64(d)) > 1e-3 {
					t.Errorf("%s: corner %d is %v off the plane", name, i, d)
				}
				// On the box's surface: inside it, and on an edge, so on at
				// least two of its faces.
				b := toBox.Point(p)
				faces := 0
				for _, e := range [3][3]float32{{b.X, lower.X, upper.X}, {b.Y, lower.Y, upper.Y}, {b.Z, lower.Z, upper.Z}} {
					if e[0] < e[1]-1e-3 || e[0] > e[2]+1e-3 {
						t.Errorf("%s: corner %d is outside the box at %v", name, i, b)
					}
					if math.Abs(float64(e[0]-e[1])) < 1e-3 || math.Abs(float64(e[0]-e[2])) < 1e-3 {
						faces++
					}
				}
				if faces < 2 {
					t.Errorf("%s: corner %d at %v is not on an edge of the box", name, i, b)
				}
				a, b2 := got[(i+1)%len(got)].Sub(p), got[(i+2)%len(got)].Sub(got[(i+1)%len(got)])
				turn := float64(a.Cross(b2).Dot(c.normal))
				if turn < -1e-4 {
					t.Errorf("%s: the polygon turns clockwise at corner %d", name, i)
				}
				turns += turn
			}
			if turns <= 0 {
				t.Errorf("%s: the polygon does not wind counterclockwise about the normal", name)
			}
		}
	}
	// What is there already is kept, and a plane through a face only
	// touches.
	kept := BoxSection(lower, upper, Identity(), Vec3{Z: 1}, 0, []Vec3{{9, 9, 9}})
	if len(kept) != 5 || kept[0] != (Vec3{9, 9, 9}) {
		t.Errorf("appending to a slice gave %v", kept)
	}
	if got := BoxSection(lower, upper, Identity(), Vec3{Z: 1}, 3.0001, nil); len(got) != 0 {
		t.Errorf("a plane just beyond a face cut %d corners", len(got))
	}
	if got := BoxSection(lower, upper, Identity(), Vec3{Z: float32(math.NaN())}, 0, nil); len(got) != 0 {
		t.Errorf("a plane that is not a number cut %d corners", len(got))
	}
}
