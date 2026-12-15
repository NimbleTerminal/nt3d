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
