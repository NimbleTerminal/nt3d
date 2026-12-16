// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// clipScene is a red square of 4 units a side, facing up, over a larger
// blue floor, seen from straight above: 16 pixels to a unit, the square
// covering pixels 32 to 96 each way, with x growing to the right.
func clipScene(t *testing.T) (*Scene, NodeID, Camera) {
	t.Helper()
	s := NewScene()
	s.SetLook(Look{Lighting: even})
	_, err := s.SetGeometry("floor", quad(6, -1, color.RGBA{0, 0, 255, 255}, nil, false))
	check(t, err)
	id, err := s.SetGeometry("square", quad(2, 0, color.RGBA{255, 0, 0, 255}, nil, false))
	check(t, err)
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	return s, id, camera
}

func clipPicture(t *testing.T, s *Scene, camera Camera) *image.RGBA {
	t.Helper()
	f, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	img, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	return img.(*image.RGBA)
}

// A node's clip planes cut its triangles across: where a plane cuts, what
// is behind shows, and the rest is drawn exactly as it is on the whole
// surface. The planes are in the node's local coordinates, so they move
// with it; several cut together; nil takes them away.
func TestNodeClipCutsTrianglesAcross(t *testing.T) {
	s, id, camera := clipScene(t)
	whole := clipPicture(t, s, camera)
	red, blue := at(whole, 64, 64), at(whole, 8, 8)
	if red.R < 200 || blue.B < 200 {
		t.Fatalf("the scene's square is %v on a floor of %v", red, blue)
	}
	// Keep x ≥ 0.5: the square's right part, from pixel 72.
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 2}, Offset: 1}}))
	cut := clipPicture(t, s, camera)
	for y := 0; y < 128; y += 7 {
		for x := range 128 {
			want := at(whole, x, y)
			if x < 72 && x >= 32 && y >= 32 && y < 96 {
				want = blue
			}
			if got := at(cut, x, y); got != want {
				t.Fatalf("clipped to x ≥ 0.5, pixel (%d, %d) is %v; want %v", x, y, got, want)
			}
		}
	}
	// The plane moves with the node: a unit to the right, and a quarter turn.
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 1})))
	moved := clipPicture(t, s, camera)
	if a, b := at(moved, 86, 64), at(moved, 90, 64); a != blue || b != red {
		t.Errorf("moved a unit right, the cut is not at pixel 88: %v then %v", a, b)
	}
	check(t, s.SetTransform(id, nt3dmath.RotationZ(math.Pi/2)))
	turned := clipPicture(t, s, camera)
	// Local +x now points up the picture: the upper part is kept.
	if a, b := at(turned, 64, 52), at(turned, 64, 60); a != red || b != blue {
		t.Errorf("turned a quarter, the cut is not at row 56: %v above and %v below", a, b)
	}
	check(t, s.SetTransform(id, nt3dmath.Identity()))
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: -1}, {Normal: nt3dmath.Vec3{X: -1, Y: -1}, Offset: 0}}))
	wedge := clipPicture(t, s, camera)
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{{40, 64, blue}, {56, 80, red}, {56, 40, blue}, {80, 50, blue}, {80, 90, red}, {72, 100, blue}} {
		if got := at(wedge, c.x, c.y); got != c.want {
			t.Errorf("two planes: pixel (%d, %d) is %v; want %v", c.x, c.y, got, c.want)
		}
	}
	check(t, s.SetNodeClip(id, nil))
	if !bytes.Equal(clipPicture(t, s, camera).Pix, whole.Pix) {
		t.Error("with its planes taken away, the square is not drawn whole again")
	}
}

// A node's planes cut every node under it, in the first node's
// coordinates, unless a node below has planes of its own. Setting them
// changes no geometry, so nothing is uploaded again, and a frame made
// before keeps the planes it was made with.
func TestNodeClipReachesTheSubtree(t *testing.T) {
	s, id, camera := clipScene(t)
	group, err := s.Add(Root, "group")
	check(t, err)
	check(t, s.Reparent(id, group))
	child, err := s.SetGeometry("green", quad(1, .5, color.RGBA{0, 255, 0, 255}, nil, false))
	check(t, err)
	check(t, s.Reparent(child, id))
	check(t, s.SetTransform(child, nt3dmath.Translation(nt3dmath.Vec3{Y: 3})))
	before, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
	after, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	for i := range after.Draws {
		b, a := &before.Draws[i], &after.Draws[i]
		if a.Revision != b.Revision {
			t.Errorf("clipping changed the revision of %q's geometry", a.Name)
		}
		if len(b.Clip) != 0 {
			t.Errorf("a frame made before the planes were set has them: %v", b.Clip)
		}
		if want := a.Name != "floor"; (len(a.Clip) == 1) != want {
			t.Errorf("%q has %d planes; clipped %v", a.Name, len(a.Clip), want)
		}
	}
	img := clipPicture(t, s, camera)
	blue := at(img, 8, 8)
	// The child, 3 units up, is cut at the group's x = 0 as its parent is.
	if l, r := at(img, 56, 16), at(img, 72, 16); l != blue || r.G < 200 {
		t.Errorf("a child of the clipped group: %v left of the plane and %v right of it", l, r)
	}
	// Planes of its own replace the group's.
	check(t, s.SetNodeClip(child, []ClipPlane{{Normal: nt3dmath.Vec3{X: -1}}}))
	img = clipPicture(t, s, camera)
	if l, r := at(img, 56, 16), at(img, 72, 16); l.G < 200 || r != blue {
		t.Errorf("a child with planes of its own: %v left and %v right", l, r)
	}
	if got, err := s.NodeClip(child); err != nil || len(got) != 1 || got[0].Normal.X != -1 {
		t.Errorf("NodeClip = %v, %v", got, err)
	}
	if got, _ := s.NodeClip(id); got != nil {
		t.Errorf("a node cut by its parent's planes reports %v of its own", got)
	}
	check(t, s.Remove(child))
	check(t, s.SetNodeClip(group, nil))
	if s.clipped != 0 {
		t.Errorf("the scene counts %d clipped nodes with none left", s.clipped)
	}
}

// A pick goes through what the planes cut away to what is behind, and
// still finds what they leave.
func TestNodeClipIsNotPickedWhereItIsCut(t *testing.T) {
	s, id, camera := clipScene(t)
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
	for _, index := range []bool{false, true} {
		s.SetPickIndexing(index)
		f, err := s.StillFrame(camera, 128, 128)
		check(t, err)
		if hit := s.Pick(camera, f, 80, 64, 0); hit == nil || hit.Name != "square" {
			t.Errorf("indexed %v: a pick of the kept half found %+v", index, hit)
		}
		if hit := s.Pick(camera, f, 48, 64, 0); hit == nil || hit.Name != "floor" {
			t.Errorf("indexed %v: a pick of the cut half found %+v; want the floor behind", index, hit)
		}
	}
}

// A volume and the surfaces that belong with it are cut together by the
// planes of a node above them: the volume as by the same plane in its own
// style, the mesh along the same plane.
func TestNodeClipCutsAVolumeAndItsSurfacesTogether(t *testing.T) {
	v := testPhantom(t, VolumeUint8, [3]int{40, 30, 24}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	plane := ClipPlane{Normal: nt3dmath.Vec3{X: 1, Y: .3, Z: .2}, Offset: center.X + 3}
	camera := Camera{Projection: Perspective, Elevation: 25, Azimuth: 140}.Fit(v.Bounds(), 1)
	place := nt3dmath.RotationZ(.4).Mul(nt3dmath.Translation(nt3dmath.Vec3{X: 2, Y: -1}))
	build := func(style VolumeStyle, clip []ClipPlane) *image.RGBA {
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: even})
		group, err := s.Add(Root, "study")
		check(t, err)
		check(t, s.SetTransform(group, place))
		id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
		check(t, err)
		check(t, s.Reparent(id, group))
		check(t, s.SetNodeClip(group, clip))
		return clipPicture(t, s, camera)
	}
	style := VolumeStyle{Mode: VolumeComposite}
	byNode := build(style, []ClipPlane{plane})
	style.Clip = []VolumeClip{plane}
	byStyle := build(style, nil)
	if !bytes.Equal(byNode.Pix, byStyle.Pix) {
		t.Error("a volume cut by its node's plane is another picture than one cut by the same plane in its style")
	}
	if bytes.Equal(byNode.Pix, build(VolumeStyle{Mode: VolumeComposite}, nil).Pix) {
		t.Error("the plane cut nothing of the volume")
	}
}

// Clip planes are checked when they are set and when a frame is drawn; a
// plane taken through a transform cuts the points the transform takes its
// own to.
func TestClipPlanesAreValidated(t *testing.T) {
	s, id, camera := clipScene(t)
	x := ClipPlane{Normal: nt3dmath.Vec3{X: 1}}
	for name, planes := range map[string][]ClipPlane{
		"too many":       {x, x, x, x, x, x, x},
		"no normal":      {{}},
		"not a number":   {{Normal: nt3dmath.Vec3{X: float32(math.NaN())}}},
		"an offset":      {{Normal: nt3dmath.Vec3{X: 1}, Offset: float32(math.Inf(1))}},
		"a facing plane": {{Facing: true}},
	} {
		if err := s.SetNodeClip(id, planes); !errors.Is(err, ErrClip) {
			t.Errorf("%s: %v, want ErrClip", name, err)
		}
	}
	if err := s.SetNodeClip(9999, []ClipPlane{x}); err == nil {
		t.Error("planes were set on a node there is none of")
	}
	f, err := s.StillFrame(camera, 32, 32)
	check(t, err)
	base := f.Draws[1]
	f.Draws = nil
	for i := range MaxClipSets + 1 {
		d := base
		d.Revision, d.Node = 0, 0
		d.Clip = []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: float32(i)}}
		f.Draws = append(f.Draws, d)
	}
	if _, err := NewSoftwareRenderer().Render(f); !errors.Is(err, ErrClip) {
		t.Errorf("a frame with %d sets of planes: %v, want ErrClip", MaxClipSets+1, err)
	}
	// As many draws as you like share one set.
	for i := range f.Draws {
		f.Draws[i].Clip = []ClipPlane{x}
	}
	if _, err := NewSoftwareRenderer().Render(f); err != nil {
		t.Errorf("draws sharing a set of planes: %v", err)
	}

	m := nt3dmath.Translation(nt3dmath.Vec3{X: 5, Y: 1}).Mul(nt3dmath.RotationZ(.5)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 2, Y: 3, Z: 1}))
	plane := ClipPlane{Normal: nt3dmath.Vec3{X: 1, Y: 2, Z: -1}, Offset: .5}
	moved, ok := plane.Transformed(m)
	if !ok {
		t.Fatal("no transformed plane")
	}
	for _, p := range []nt3dmath.Vec3{{}, {X: 1}, {Y: -2, Z: 3}, {X: .5, Y: .25, Z: 1}} {
		a, b := plane.Normal.Dot(p)-plane.Offset, moved.Normal.Dot(m.Point(p))-moved.Offset
		if !near32(a, b, 1e-4) {
			t.Errorf("a point %v from the plane is %v from the moved plane once moved", a, b)
		}
	}
	if _, ok := plane.Transformed(nt3dmath.Scaling(nt3dmath.Vec3{})); ok {
		t.Error("a plane was taken through a transform that cannot be inverted")
	}
}

// A node's clip planes cut everything the node draws, each as it is drawn:
// boxes across like triangles, lines and arrows where the plane crosses
// them, and points whole by their centers. A pick goes through each where
// it is cut.
func TestNodeClipCutsEveryPrimitive(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	group, err := s.Add(Root, "group")
	check(t, err)
	white := color.RGBA{255, 255, 255, 255}
	// Rows of the picture, top to bottom: a box, a line, an arrow, a row of
	// points, and a strip of mesh; each spans x from -3 to 3.
	ring := quad(.45, 0, color.RGBA{255, 0, 0, 255}, nil, false)
	for i := range ring.Vertices {
		ring.Vertices[i].Position.X *= 6.4
		ring.Vertices[i].Position.Y -= 3
	}
	things := Geometry{
		Boxes:     []Box{{Min: nt3dmath.Vec3{X: -3, Y: 2.6, Z: -.2}, Size: nt3dmath.Vec3{X: 6, Y: .8, Z: .4}, Color: white}},
		Lines:     []Vertex{{Position: nt3dmath.Vec3{X: -3, Y: 1.5}, Color: white}, {Position: nt3dmath.Vec3{X: 3, Y: 1.5}, Color: white}},
		LineWidth: 4,
		Arrows:    []Arrow{{Start: nt3dmath.Vec3{X: -3}, End: nt3dmath.Vec3{X: 3}, Width: 4, HeadSize: 10, Color: white}},
	}
	dots := Geometry{PointStyle: PointStyle{Units: PixelUnits}}
	for x := float32(-2.75); x < 3; x += .5 {
		dots.Points = append(dots.Points, Point{Position: nt3dmath.Vec3{X: x, Y: -1.5}, Radius: 3, Color: white})
	}
	for name, g := range map[string]Geometry{"things": things, "dots": dots, "ring": ring} {
		id, err := s.SetGeometry(name, g)
		check(t, err)
		check(t, s.Reparent(id, group))
	}
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	// 16 pixels to a unit: x = 0.5 is pixel 72; rows at y = 3, 1.5, 0, -1.5, -3.
	rows := map[string]int{"the box": 16, "the line": 40, "the arrow": 64, "the points": 88, "the strip": 112}
	lit := func(c color.RGBA) bool { return c.R > 100 || c.G > 100 }
	whole := clipPicture(t, s, camera)
	for name, y := range rows {
		x := 44 // Left of the plane: on a point's center, for the points.
		if !lit(at(whole, x, y)) || !lit(at(whole, 100, y)) {
			t.Fatalf("%s is not drawn across the picture before it is cut: %v and %v", name, at(whole, x, y), at(whole, 100, y))
		}
	}
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: .5}}))
	cut := clipPicture(t, s, camera)
	for name, y := range rows {
		if got := at(cut, 44, y); lit(got) {
			t.Errorf("%s is still drawn where the plane cuts it: %v", name, got)
		}
		if got := at(cut, 100, y); !lit(got) {
			t.Errorf("%s is not drawn where the plane leaves it: %v", name, got)
		}
		// Right up to the plane, and not past it.
		if name != "the points" {
			if l, r := at(cut, 69, y), at(cut, 75, y); lit(l) || !lit(r) {
				t.Errorf("%s is cut at the wrong place: %v at pixel 69 and %v at 75", name, l, r)
			}
		}
	}
	f, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	for name, y := range rows {
		if hit := s.Pick(camera, f, 44.5, float32(y)+.5, 2); hit != nil {
			t.Errorf("a pick of %s where it is cut found %+v", name, hit.Name)
		}
		if hit := s.Pick(camera, f, 100.5, float32(y)+.5, 2); hit == nil {
			t.Errorf("a pick of %s where it is left found nothing", name)
		}
	}
}

// An arrow is picked, with no tolerance, exactly where it is drawn: along
// its head the pick narrows to the point as the picture does.
func TestPickNarrowsAlongAnArrowsHead(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	_, err := s.SetGeometry("arrow", Geometry{Arrows: []Arrow{{Start: nt3dmath.Vec3{X: -3}, End: nt3dmath.Vec3{X: 3}, Width: 4, HeadSize: 32, Color: color.RGBA{255, 255, 255, 255}}}})
	check(t, err)
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	picture := clipPicture(t, s, camera)
	f, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	for y := 44; y < 84; y++ {
		for x := range 128 {
			drawn := at(picture, x, y).R > 100
			if picked := s.Pick(camera, f, float32(x)+.5, float32(y)+.5, 0) != nil; picked != drawn {
				t.Errorf("pixel %d, %d: drawn %v, picked %v", x, y, drawn, picked)
			}
		}
	}
}

// A plane through an arrow's head cuts the head where it passes, and the
// part it leaves is drawn at the size it had and is picked; nothing is
// picked where nothing is drawn. Cutting an arrow's tail does not shrink its
// head either.
func TestNodeClipCutsAcrossAnArrowsHead(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	id, err := s.SetGeometry("arrow", Geometry{Arrows: []Arrow{{Start: nt3dmath.Vec3{X: -3}, End: nt3dmath.Vec3{X: 3}, Width: 4, HeadSize: 32, Color: color.RGBA{255, 255, 255, 255}}}})
	check(t, err)
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	lit := func(c color.RGBA) bool { return c.R > 100 }
	whole := clipPicture(t, s, camera)
	// 16 pixels to a unit: the head is pixels 80 to 112 along row 64, and 16
	// pixels to either side of it where it begins.
	for name, c := range map[string]struct {
		plane ClipPlane
		kept  func(x int) bool
	}{
		"its tip cut off":       {ClipPlane{Normal: nt3dmath.Vec3{X: -1}, Offset: -2}, func(x int) bool { return x < 96 }},
		"all but its head cut":  {ClipPlane{Normal: nt3dmath.Vec3{X: 1}, Offset: 1}, func(x int) bool { return x >= 80 }},
		"all but its point cut": {ClipPlane{Normal: nt3dmath.Vec3{X: 1}, Offset: 2}, func(x int) bool { return x >= 96 }},
	} {
		check(t, s.SetNodeClip(id, []ClipPlane{c.plane}))
		cut := clipPicture(t, s, camera)
		f, err := s.StillFrame(camera, 128, 128)
		check(t, err)
		var drawn, picked int
		for y := 44; y < 84; y++ {
			for x := range 128 {
				want := c.kept(x) && lit(at(whole, x, y))
				if lit(at(cut, x, y)) != want {
					drawn++
				}
				if (s.Pick(camera, f, float32(x)+.5, float32(y)+.5, 0) != nil) != want {
					picked++
				}
			}
		}
		if drawn > 0 || picked > 0 {
			t.Errorf("an arrow with %s: %d pixels drawn and %d picked that should not be, or the reverse", name, drawn, picked)
		}
	}
}

// What a node's clip planes cut away casts no shadow.
func TestNodeClipCutsShadows(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: Lighting{
		Ambient: Ambient{Sky: color.RGBA{255, 255, 255, 255}, Ground: color.RGBA{255, 255, 255, 255}, Intensity: .2},
		Lights:  []Light{{Direction: nt3dmath.Vec3{Z: 1}, Intensity: 1, Shadows: true}},
	}})
	_, err := s.SetGeometry("floor", quad(6, 0, color.RGBA{255, 255, 255, 255}, nil, false))
	check(t, err)
	// A slab high above the floor, lit from straight above: its shadow is
	// its own shape, x from -2 to 2.
	roof, err := s.SetGeometry("roof", Geometry{Boxes: []Box{{Min: nt3dmath.Vec3{X: -2, Y: -1, Z: 3}, Size: nt3dmath.Vec3{X: 4, Y: 2, Z: .2}, Color: color.RGBA{200, 60, 60, 255}}}})
	check(t, err)
	// From below the roof and to one side, so that the shadow shows clear of it.
	camera := Camera{Projection: Perspective, FOV: 50, Near: .1, Far: 100}.LookAt(nt3dmath.Vec3{Y: -9, Z: 2.2}, nt3dmath.Vec3{Z: .3})
	shade := func() (left, right uint8) {
		f, err := s.StillFrame(camera, 160, 120)
		check(t, err)
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		lx, ly, _, _ := f.Project(nt3dmath.Vec3{X: -1.2})
		rx, ry, _, _ := f.Project(nt3dmath.Vec3{X: 1.2})
		return at(img, int(lx), int(ly)).R, at(img, int(rx), int(ry)).R
	}
	left, right := shade()
	if left > 150 || right > 150 {
		t.Fatalf("the floor under the roof is %d and %d: not in shadow", left, right)
	}
	check(t, s.SetNodeClip(roof, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
	left, right = shade()
	if left < 200 || right > 150 {
		t.Errorf("with the roof's left half cut away, the floor is %d under it and %d under the rest; want lit, and shadowed", left, right)
	}
}

// A cap closes a cut through a closed mesh: where the cut shows the mesh's
// inside, the inside is drawn in the cap's color, lit as a flat surface
// facing out of the cut, where without a cap the cut shows through to what
// is behind. The cap covers the cut's cross-section and nothing beside it,
// moves with the plane, and is not picked.
func TestClipCapClosesACut(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	_, err := s.SetGeometry("floor", quad(6, -3, color.RGBA{0, 0, 255, 255}, nil, false))
	check(t, err)
	shell, err := BuildSphere(Sphere{Radius: 2, Color: color.RGBA{255, 0, 0, 255}, Segments: 64, Rings: 32})
	check(t, err)
	id, err := s.SetGeometry("ball", shell)
	check(t, err)
	// From straight above, 16 pixels to a unit: the ball's silhouette is 32
	// pixels in radius about (64, 64).
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	// Keep what is below z = 1.2: the cut is a disc of radius 1.6, 25.6 pixels.
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{Z: -1}, Offset: -1.2}}))
	open := clipPicture(t, s, camera)
	if got := at(open, 64, 64); got.B < 200 || got.R > 50 {
		t.Fatalf("through the cut of an uncapped ball the middle is %v; want the floor behind", got)
	}
	green := color.RGBA{0, 255, 0, 255}
	check(t, s.SetNodeClipCap(id, ClipCap{Color: green}))
	capped := clipPicture(t, s, camera)
	for _, p := range [][2]int{{64, 64}, {80, 64}, {64, 44}, {50, 76}} {
		if got := at(capped, p[0], p[1]); got.G < 200 || got.R > 50 || got.B > 50 {
			t.Errorf("inside the cut, pixel %v is %v; want the cap's green", p, got)
		}
	}
	// Beyond the cut's edge is the ball's own surface, and beyond the ball the floor.
	if got := at(capped, 64+29, 64); got.R < 100 || got.G > 100 {
		t.Errorf("between the cut and the silhouette the pixel is %v; want the ball's red", got)
	}
	if got := at(capped, 64+40, 64); got.B < 200 {
		t.Errorf("beside the ball the pixel is %v; want the floor", got)
	}
	// Moved down, the cut widens to the ball's whole silhouette.
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{Z: -1}, Offset: 0}}))
	if got := at(clipPicture(t, s, camera), 64+29, 64); got.G < 200 {
		t.Errorf("with the plane through the middle, the pixel is %v; want the cap", got)
	}
	f, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	if hit := s.Pick(camera, f, 64.5, 64.5, 0); hit == nil || hit.Name != "floor" {
		t.Errorf("a pick through the cap found %+v; want the floor", hit)
	}
	if got, err := s.NodeClipCap(id); err != nil || got.Color != green {
		t.Errorf("NodeClipCap = %v, %v", got, err)
	}
	check(t, s.SetNodeClipCap(id, ClipCap{}))
	if got := at(clipPicture(t, s, camera), 64, 64); got.B < 200 {
		t.Errorf("with the cap taken away the middle is %v", got)
	}
}
