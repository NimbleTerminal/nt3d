// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// ball is a sphere about a center, its faces pointing out, or in for the
// wall of a cavity.
func ball(t testing.TB, radius float32, center nt3dmath.Vec3, inward bool) Geometry {
	t.Helper()
	g, err := BuildSphere(Sphere{Radius: radius, Color: color.RGBA{200, 200, 200, 255}, Segments: 48, Rings: 24})
	if err != nil {
		t.Fatal(err)
	}
	g, err = TransformGeometry(g, nt3dmath.Translation(center))
	if err != nil {
		t.Fatal(err)
	}
	if inward {
		for i := 0; i+2 < len(g.Indices); i += 3 {
			g.Indices[i+1], g.Indices[i+2] = g.Indices[i+2], g.Indices[i+1]
		}
	}
	return g
}

// capArea is the area of a cap's triangles, and checks that each lies on
// the plane and faces the side the plane cuts away.
func capArea(t *testing.T, name string, cap Geometry, plane ClipPlane) float64 {
	t.Helper()
	n := plane.Normal.Normalize()
	area := float64(0)
	for i := 0; i+2 < len(cap.Indices); i += 3 {
		a, b, c := cap.Vertices[cap.Indices[i]], cap.Vertices[cap.Indices[i+1]], cap.Vertices[cap.Indices[i+2]]
		for _, v := range []Vertex{a, b, c} {
			if d := plane.Normal.Dot(v.Position) - plane.Offset; abs(d) > 1e-3 {
				t.Fatalf("%s: a corner of the cap is %v off the plane", name, d)
			}
			if v.Normal.Dot(n) > -.999 {
				t.Fatalf("%s: a cap normal is %v; want the plane's, reversed", name, v.Normal)
			}
		}
		face := b.Position.Sub(a.Position).Cross(c.Position.Sub(a.Position))
		if face.Dot(n) > 1e-6 {
			t.Fatalf("%s: a cap triangle faces the kept side", name)
		}
		area += float64(-face.Dot(n)) / 2
	}
	return area
}

// A plane cuts a closed surface in closed loops, and the cap fills them:
// a ball's disc, a box's rectangle, a shell's ring with its cavity left
// open, and a ball inside the cavity filled again. The contour's segments
// lie on the plane and on the surface.
func TestSectionContourAndCap(t *testing.T) {
	gray := color.RGBA{128, 128, 128, 255}
	plane := ClipPlane{Normal: nt3dmath.Vec3{X: .2, Y: -.1, Z: 2}, Offset: .6}
	height := float64(plane.Offset) / math.Sqrt(float64(plane.Normal.Dot(plane.Normal)))
	disc := func(r float64) float64 { return math.Pi * (r*r - height*height) }
	merge := func(parts ...Geometry) Geometry {
		g, err := MergeGeometry(parts...)
		check(t, err)
		return g
	}
	box, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 2, Y: 3, Z: 4}})
	check(t, err)
	for name, c := range map[string]struct {
		g     Geometry
		plane ClipPlane
		area  float64
	}{
		"a ball":                 {ball(t, 2, nt3dmath.Vec3{}, false), plane, disc(2)},
		"a shell":                {merge(ball(t, 2, nt3dmath.Vec3{}, false), ball(t, 1.2, nt3dmath.Vec3{}, true)), plane, disc(2) - disc(1.2)},
		"a ball in a shell":      {merge(ball(t, 2, nt3dmath.Vec3{}, false), ball(t, 1.2, nt3dmath.Vec3{}, true), ball(t, .7, nt3dmath.Vec3{}, false)), plane, disc(2) - disc(1.2) + disc(.7)},
		"two cavities":           {merge(ball(t, 2, nt3dmath.Vec3{}, false), ball(t, .5, nt3dmath.Vec3{X: -1}, true), ball(t, .6, nt3dmath.Vec3{X: .9, Y: .3}, true)), ClipPlane{Normal: nt3dmath.Vec3{Z: 1}}, math.Pi * (4 - .25 - .36)},
		"two balls apart":        {merge(ball(t, 1, nt3dmath.Vec3{X: -2}, false), ball(t, 1.5, nt3dmath.Vec3{X: 2}, false)), ClipPlane{Normal: nt3dmath.Vec3{Z: 1}}, math.Pi * (1 + 2.25)},
		"a box, across":          {box, ClipPlane{Normal: nt3dmath.Vec3{X: 1}, Offset: .25}, 3 * 4},
		"a box, on the diagonal": {box, ClipPlane{Normal: nt3dmath.Vec3{X: 1, Y: 1}, Offset: 0}, 4 * 2 * math.Sqrt2},
		"a plane that misses":    {box, ClipPlane{Normal: nt3dmath.Vec3{X: 1}, Offset: 50}, 0},
	} {
		lines := SectionContour(c.g, c.plane, gray)
		if (len(lines) == 0) != (c.area == 0) || len(lines)%2 != 0 {
			t.Errorf("%s: %d contour vertices", name, len(lines))
		}
		for _, v := range lines {
			if d := c.plane.Normal.Dot(v.Position) - c.plane.Offset; abs(d) > 1e-3 || v.Color != gray {
				t.Fatalf("%s: a contour vertex is %v off the plane, colored %v", name, d, v.Color)
			}
		}
		top, err := SectionCap(c.g, c.plane, gray)
		check(t, err)
		// A faceted ball's section is a polygon inside the circle.
		if got := capArea(t, name, top, c.plane); math.Abs(got-c.area) > .012*c.area+1e-4 || got > c.area+1e-4 {
			t.Errorf("%s: the cap's area is %.4f; want %.4f", name, got, c.area)
		}
		if err := top.Validate(); err != nil {
			t.Errorf("%s: the cap is not valid geometry: %v", name, err)
		}
	}
}

// A surface that is not closed is cut in lines that do not close: they are
// its contour, and nothing is capped. Geometry without triangles, a Facing
// plane and a plane without a normal give nothing, and a section too large
// to cap is an error.
func TestSectionOfOpenAndOddGeometry(t *testing.T) {
	sheet := quad(2, 0, color.RGBA{255, 255, 255, 255}, nil, false)
	plane := ClipPlane{Normal: nt3dmath.Vec3{X: 1}, Offset: .5}
	if lines := SectionContour(sheet, plane, color.RGBA{}); len(lines) != 4 {
		t.Errorf("a sheet of two triangles is cut in %d contour vertices; want 4", len(lines))
	}
	if top, err := SectionCap(sheet, plane, color.RGBA{}); err != nil || len(top.Indices) != 0 {
		t.Errorf("an open sheet was capped with %d indices, %v", len(top.Indices), err)
	}
	for name, p := range map[string]ClipPlane{"facing": {Facing: true}, "no normal": {}, "not a number": {Normal: nt3dmath.Vec3{X: float32(math.NaN())}}} {
		if lines := SectionContour(sheet, p, color.RGBA{}); len(lines) != 0 {
			t.Errorf("%s: %d contour vertices", name, len(lines))
		}
		if top, err := SectionCap(sheet, p, color.RGBA{}); err != nil || len(top.Indices) != 0 {
			t.Errorf("%s: a cap of %d indices, %v", name, len(top.Indices), err)
		}
	}
	if lines := SectionContour(Geometry{Points: []Point{{}}}, plane, color.RGBA{}); len(lines) != 0 {
		t.Errorf("points were cut in %d contour vertices", len(lines))
	}
	bad := Geometry{Vertices: sheet.Vertices, Indices: []uint32{0, 1, 99, 0, 2}}
	if lines := SectionContour(bad, plane, color.RGBA{}); len(lines) != 0 {
		t.Errorf("indices out of range were cut in %d contour vertices", len(lines))
	}
	// Many small triangles across the plane, each its own segment.
	var many Geometry
	for i := range sectionCapLimit + 1 {
		y := float32(i)
		base := uint32(len(many.Vertices))
		many.Vertices = append(many.Vertices, Vertex{Position: nt3dmath.Vec3{X: 0, Y: y}}, Vertex{Position: nt3dmath.Vec3{X: 1, Y: y}}, Vertex{Position: nt3dmath.Vec3{X: 0, Y: y, Z: 1}})
		many.Indices = append(many.Indices, base, base+1, base+2)
	}
	if _, err := SectionCap(many, plane, color.RGBA{}); !errors.Is(err, ErrClip) {
		t.Errorf("a section of %d segments: %v, want ErrClip", sectionCapLimit+1, err)
	}
}
