// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"math/rand"
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

// reachScene is clouds of points set apart on a grid, in pixel and world
// units, and a mesh, which has no points.
func reachScene(t *testing.T) (*Scene, Camera, Frame) {
	t.Helper()
	s := NewScene()
	rng := rand.New(rand.NewSource(7))
	for i := range 12 {
		g := Geometry{PointStyle: PointStyle{Shape: HardPoint}}
		if i%3 == 1 {
			g.PointStyle = PointStyle{Shape: SoftPoint, Units: WorldUnits, Blend: AlphaBlend}
		}
		for range 30 {
			p := Point{Position: nt3dmath.Vec3{X: rng.Float32() - .5, Y: rng.Float32() - .5, Z: rng.Float32() - .5}, Radius: 1 + 3*rng.Float32(), Color: color.RGBA{255, 255, 255, 255}, Datum: rng.Intn(1000)}
			if g.PointStyle.Units == WorldUnits {
				p.Radius = .02 + .05*rng.Float32()
			}
			g.Points = append(g.Points, p)
		}
		id, err := s.SetGeometry("cloud "+string(rune('a'+i)), g)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i%4-2) * 2, Y: float32(i/4-1) * 2})))
	}
	tri := Geometry{Vertices: []Vertex{{Position: nt3dmath.Vec3{Z: 3}}, {Position: nt3dmath.Vec3{X: 1, Z: 3}}, {Position: nt3dmath.Vec3{Y: 1, Z: 3}}}}
	_, err := s.SetGeometry("mesh", tri)
	check(t, err)
	c := DefaultCamera()
	c.Distance = 12
	f, err := s.Frame(c, 200, 150)
	check(t, err)
	return s, c, f
}

// Frame.PointsReach says whether a draw's points can be picked at a pixel,
// and never says no where Scene.Pick finds one: wherever a pick hits a
// point, its draw is in reach. It is what lets a picker of one's own skip
// most clouds: at any one pixel only a few of the clouds set apart here
// are in reach, and over the frame every cloud is in reach somewhere.
func TestPointsReachNeverMissesAPickedPoint(t *testing.T) {
	s, c, f := reachScene(t)
	draw := map[NodeID]int{}
	for i, d := range f.Draws {
		draw[d.Node] = i
	}
	clouds := 0
	for _, d := range f.Draws {
		if len(d.Geometry.Points) > 0 {
			clouds++
		}
	}
	hits, most, everReached := 0, 0, map[int]bool{}
	for _, tolerance := range []float32{0, 4} {
		for y := float32(1); y < 150; y += 5 {
			for x := float32(1); x < 200; x += 5 {
				reached := 0
				for i := range f.Draws {
					if f.PointsReach(i, x, y, tolerance) {
						reached++
						everReached[i] = true
					}
				}
				most = max(most, reached)
				hit := s.Pick(c, f, x, y, tolerance)
				if hit == nil || hit.Primitive != PointPrimitive {
					continue
				}
				hits++
				if !f.PointsReach(draw[hit.Node], x, y, tolerance) {
					t.Fatalf("tolerance %g at %g,%g: a point of %q was picked, and its draw is out of reach", tolerance, x, y, hit.Name)
				}
			}
		}
	}
	if hits < 20 {
		t.Fatalf("%d points picked; the test proves little", hits)
	}
	if most == 0 || most > clouds/2 {
		t.Errorf("as many as %d of %d clouds are in reach of one pixel", most, clouds)
	}
	if len(everReached) != clouds {
		t.Errorf("%d of %d clouds are in reach of some pixel", len(everReached), clouds)
	}
}

// A large point counts from as far as it reaches: a point 20 pixels in
// radius is in reach of a pixel 15 from its center with no tolerance, as it
// is picked there, and out of reach well past its edge.
func TestPointsReachGrowsWithThePoint(t *testing.T) {
	s := NewScene()
	_, err := s.SetGeometry("big", Geometry{Points: []Point{{Radius: 20, Color: color.RGBA{255, 0, 0, 255}}}, PointStyle: PointStyle{Shape: HardPoint}})
	check(t, err)
	c := DefaultCamera()
	c.Distance = 12
	f, err := s.Frame(c, 200, 150)
	check(t, err)
	if hit := s.Pick(c, f, 115, 75, 0); hit == nil {
		t.Fatal("the point is not picked 15 pixels from its center; the test proves nothing")
	}
	if !f.PointsReach(0, 115, 75, 0) {
		t.Error("a point 20 pixels in radius is out of reach 15 pixels from its center")
	}
	if f.PointsReach(0, 190, 75, 0) {
		t.Error("the point is in reach 90 pixels from its center")
	}
	if !f.PointsReach(0, 190, 75, 80) {
		t.Error("the point is out of reach 90 pixels away with a tolerance of 80")
	}
}

// A draw with no points, and a draw the frame does not have, are never in
// reach; a draw of points whose bounds are unknown always is, since nothing
// says where its points are.
func TestPointsReachWithoutPointsOrBounds(t *testing.T) {
	_, _, f := reachScene(t)
	mesh := -1
	for i, d := range f.Draws {
		if d.Name == "mesh" {
			mesh = i
		}
	}
	if mesh < 0 || f.PointsReach(mesh, 100, 75, 3) {
		t.Errorf("a mesh (draw %d) has points in reach", mesh)
	}
	for _, i := range []int{-1, len(f.Draws)} {
		if f.PointsReach(i, 100, 75, 3) {
			t.Errorf("draw %d, which the frame does not have, is in reach", i)
		}
	}
	hand := Frame{Width: 200, Height: 150, Matrix: f.Matrix, Draws: []Draw{{Geometry: Geometry{Points: []Point{{Position: nt3dmath.Vec3{X: 100}, Radius: 2}}}}}}
	if !hand.PointsReach(0, 3, 3, 0) {
		t.Error("points without bounds are out of reach")
	}
}
