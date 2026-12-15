// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A pixel's ray through a volume is given in the volume's local
// coordinates, a local unit to each unit along it, entering and leaving
// the field's box where the frame draws it: spacing lengthens the stretch,
// a node's scale does not, a clip plane shortens it, and a ray that misses
// has none.
func TestVolumeRayIsInLocalUnits(t *testing.T) {
	for name, c := range map[string]struct {
		spacing   nt3dmath.Vec3
		transform nt3dmath.Mat4
		style     VolumeStyle
		enter     float32 // Local z where the ray enters.
		length    float32
	}{
		"unit spacing":          {nt3dmath.Vec3{}, nt3dmath.Identity(), VolumeStyle{}, -.5, 8},
		"slices 2.5 apart":      {nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}, nt3dmath.Identity(), VolumeStyle{}, -1.25, 20},
		"a clip plane":          {nt3dmath.Vec3{}, nt3dmath.Identity(), VolumeStyle{Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3}}}, 3, 4.5},
		"a slab":                {nt3dmath.Vec3{}, nt3dmath.Identity(), VolumeStyle{Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 2}, {Normal: nt3dmath.Vec3{Z: -1}, Offset: -4}}}, 2, 2},
		"a node twice as large": {nt3dmath.Vec3{}, nt3dmath.Translation(nt3dmath.Vec3{X: -1.5, Y: -1.5}).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 2, Y: 2, Z: 2})), VolumeStyle{}, -.5, 8},
	} {
		v := zRamp(t, c.spacing)
		s, id, _ := volumeFrame(t, v, c.style, downZ(), 32, 32)
		check(t, s.SetTransform(id, c.transform))
		f, err := s.StillFrame(downZ(), 32, 32)
		check(t, err)
		ray, ok := f.VolumeRay(id, 16, 16)
		if !ok {
			t.Errorf("%s: no ray through the middle of the picture", name)
			continue
		}
		if !near32(ray.Direction.Dot(ray.Direction), 1, 1e-4) || !near32(ray.Direction.Z, 1, 1e-4) {
			t.Errorf("%s: the ray's direction is %v; want a local unit along +z", name, ray.Direction)
		}
		if in, out := ray.At(ray.Enter), ray.At(ray.Exit); !near32(in.Z, c.enter, 1e-3) || !near32(out.Z-in.Z, c.length, 1e-3) {
			t.Errorf("%s: the ray is in the volume from z = %v for %v; want from %v for %v", name, in.Z, out.Z-in.Z, c.enter, c.length)
		}
		if _, ok := f.VolumeRay(id+99, 16, 16); ok {
			t.Errorf("%s: a ray through a node that shows no volume", name)
		}
	}
	v := zRamp(t, nt3dmath.Vec3{})
	_, id, f := volumeFrame(t, v, VolumeStyle{}, lookAlong(nt3dmath.Vec3{X: 40, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 2, 100), 32, 32)
	if _, ok := f.VolumeRay(id, 16, 16); ok {
		t.Error("a ray that misses the field has a stretch in it")
	}
}

// PickVolume finds where a ray enters and leaves the volume, its largest
// and smallest samples, the first place that is opaque enough, and a
// section's plane; each with its place in the frame, in local and grid
// coordinates, the nearest sample and its stored value, the field there,
// and what is in front of it.
func TestPickVolumeFindsPlacesAlongTheRay(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	const haze = 26
	a := float64(haze) / 255
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(haze), OpacityLength: 1,
		Sections: []VolumeSection{{Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 7}}}}
	_, id, f := volumeFrame(t, v, style, downZ(), 32, 32)
	pick := func(p VolumePick) VolumeHit {
		t.Helper()
		hit, ok := f.PickVolume(16, 16, p)
		if !ok {
			t.Fatalf("%+v found nothing", p)
		}
		if hit.Node != id || hit.Volume != v || hit.Name != "volume" {
			t.Fatalf("%+v: the hit is of node %d, %q", p, hit.Node, hit.Name)
		}
		// One place, four ways: in the frame, locally, in the grid, by depth.
		if local := v.GridToLocal().Point(hit.Grid); !near32(local.Z, hit.Local.Z, 1e-3) || !near32(hit.Position.Z, hit.Local.Z, 1e-3) {
			t.Fatalf("%+v: grid %v, local %v and position %v are not one place", p, hit.Grid, hit.Local, hit.Position)
		}
		if at, ok := f.Unproject(16, 16, hit.Depth); !ok || !near32(at.Z, hit.Position.Z, 2e-2) {
			t.Fatalf("%+v: its depth %v is at %v, not its position %v", p, hit.Depth, at, hit.Position)
		}
		return hit
	}
	// The field runs from local z = -1 to 15, two units a slice.
	enter := pick(VolumePick{})
	if !near32(enter.Local.Z, -1, 1e-3) || enter.Index != [3]int{2, 2, 0} || enter.Value != 0 || enter.Opacity != 0 || !near32(enter.Distance, 19, 1e-2) {
		t.Errorf("the entry is %+v; want local z = -1, slice 0, 19 from the near plane", enter)
	}
	exit := pick(VolumePick{Find: VolumeFindExit})
	if !near32(exit.Local.Z, 15, 1e-3) || exit.Index[2] != 7 || exit.Value != 7 || !near32(exit.Opacity, float32(1-math.Pow(1-a, 16)), 2e-3) {
		t.Errorf("the exit is %+v; want local z = 15, slice 7, behind 16 units of haze", exit)
	}
	most := pick(VolumePick{Find: VolumeFindMaximum})
	if most.Index[2] != 7 || most.Value != 7 || !near32(most.Sample, 7, 1e-3) {
		t.Errorf("the largest sample is %+v; want slice 7", most)
	}
	least := pick(VolumePick{Find: VolumeFindMinimum})
	if least.Index[2] != 0 || least.Value != 0 || least.Sample != 0 {
		t.Errorf("the smallest sample is %+v; want slice 0", least)
	}
	// Half is hidden after ln ½ / ln(1-a) units of this haze.
	half := pick(VolumePick{Find: VolumeFindOpacity})
	if want := float32(math.Log(.5) / math.Log(1-a)); !near32(half.Local.Z+1, want, 1.1) || half.Opacity < .5 || half.Opacity > .56 {
		t.Errorf("half opacity is reached %v into the haze at opacity %v; want about %v", half.Local.Z+1, half.Opacity, want)
	}
	quarter := pick(VolumePick{Find: VolumeFindOpacity, Threshold: .25})
	if !(quarter.Distance < half.Distance) || quarter.Opacity < .25 {
		t.Errorf("a quarter opacity is reached at %v, half at %v", quarter.Distance, half.Distance)
	}
	if _, ok := f.PickVolume(16, 16, VolumePick{Find: VolumeFindOpacity, Threshold: .999}); ok {
		t.Error("an opacity the ray never reaches was found")
	}
	section := pick(VolumePick{Find: VolumeFindSection})
	if !near32(section.Local.Z, 7, 1e-3) || !near32(section.Grid.Z, 3.5, 1e-3) || section.Index[2] != 4 || section.Value != 4 || !near32(section.Sample, 3.5, 1e-3) ||
		!near32(section.Opacity, float32(1-math.Pow(1-a, 8)), 2e-3) {
		t.Errorf("the section is %+v; want local z = 7 between slices 3 and 4, behind 8 units of haze", section)
	}
	if _, ok := f.PickVolume(16, 16, VolumePick{Find: VolumeFindSection, Section: 3}); ok {
		t.Error("a section the style has not was found")
	}
	// A surface nearer than the volume hides it; one inside it stops the ray.
	if _, ok := f.PickVolume(16, 16, VolumePick{Depth: enter.Depth / 2}); ok {
		t.Error("a volume behind a surface was picked")
	}
	if stopped := pick(VolumePick{Find: VolumeFindExit, Depth: section.Depth}); !near32(stopped.Local.Z, 7, 2e-2) {
		t.Errorf("stopped at the section's depth, the ray leaves at %v", stopped.Local.Z)
	}
	_, _, wide := volumeFrame(t, v, style, lookAlong(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 8, 100), 32, 32)
	if _, ok := wide.PickVolume(1, 1, VolumePick{}); ok {
		t.Error("a ray beside the volume picked it")
	}
}

// A pick lands where the pixel shows: on a turned, scaled node under a
// perspective camera, a bright sample's pick projects back to the pixel
// picked and names the sample; of two volumes the nearer is found, or the
// one asked for; and a volume from a source is picked as one held whole.
func TestPickVolumeUnderTransformsAndAmongVolumes(t *testing.T) {
	grid := VolumeGrid{Size: [3]int{9, 7, 5}, Spacing: nt3dmath.Vec3{X: 1, Y: 1.5, Z: 2}}
	v := brightVoxel(t, grid, [3]int{6, 2, 3})
	place := nt3dmath.Translation(nt3dmath.Vec3{X: 1, Y: -2}).Mul(nt3dmath.RotationZ(.7)).Mul(nt3dmath.RotationX(-.4)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1.3, Y: 1.3, Z: 1.3}))
	s, id, _ := volumeFrame(t, v, VolumeStyle{}, DefaultCamera(), 96, 96)
	check(t, s.SetTransform(id, place))
	camera := Camera{Projection: Perspective, Elevation: 25, Azimuth: 60}.Fit(s.Bounds(), 1)
	f, err := s.StillFrame(camera, 96, 96)
	check(t, err)
	x, y, _ := brightest(t, f)
	hit, ok := f.PickVolume(float32(x)+.5, float32(y)+.5, VolumePick{Find: VolumeFindMaximum})
	if bright, _ := v.At(6, 2, 3); !ok || hit.Index != [3]int{6, 2, 3} || hit.Value != bright || bright <= 0 {
		t.Fatalf("the brightest pixel's largest sample is %+v; want the bright one at (6, 2, 3)", hit)
	}
	px, py, _, _ := f.Matrix.Project(hit.Position, 96, 96)
	if gap(int(px)-x) > 0 || gap(int(py)-y) > 0 {
		t.Errorf("the hit projects to (%v, %v), not the pixel picked, (%d, %d)", px, py, x, y)
	}
	if local := place.Point(hit.Local); !near32(local.X, hit.Position.X, 1e-3) || !near32(local.Y, hit.Position.Y, 1e-3) || !near32(local.Z, hit.Position.Z, 1e-3) {
		t.Errorf("the hit's local place %v is not its position %v through the node's transform", hit.Local, hit.Position)
	}

	// A second volume in front of the first.
	front, err := s.SetGeometry("front", Geometry{Volume: zRamp(t, nt3dmath.Vec3{})})
	check(t, err)
	// Its middle a third of the way from the hit to the eye.
	check(t, s.SetTransform(front, nt3dmath.Translation(hit.Position.Add(f.Eye.Sub(hit.Position).Scale(.3)).Sub(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 3.5}))))
	f, err = s.StillFrame(camera, 96, 96)
	check(t, err)
	if first, ok := f.PickVolume(float32(x)+.5, float32(y)+.5, VolumePick{}); !ok || first.Node != front {
		t.Errorf("of two volumes on the ray, node %d was picked; want the nearer, %d", first.Node, front)
	}
	if asked, ok := f.PickVolume(float32(x)+.5, float32(y)+.5, VolumePick{Node: id, Find: VolumeFindMaximum}); !ok || asked.Node != id || asked.Index != [3]int{6, 2, 3} {
		t.Errorf("asked for the farther volume, the pick is %+v", asked)
	}

	held := testPhantom(t, VolumeInt16, [3]int{70, 40, 36}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	lazy, _ := sourced(t, held, 0)
	cam := Camera{Projection: Perspective, Elevation: 20, Azimuth: 130}.Fit(held.Bounds(), 1)
	style := VolumeStyle{Mode: VolumeComposite, OpacityLength: 6}
	_, _, fh := volumeFrame(t, held, style, cam, 64, 64)
	_, _, fl := volumeFrame(t, lazy, style, cam, 64, 64)
	for _, find := range []VolumeFind{VolumeFindEntry, VolumeFindOpacity, VolumeFindMaximum, VolumeFindExit} {
		a, okA := fh.PickVolume(30.5, 33.5, VolumePick{Find: find, Threshold: .3})
		b, okB := fl.PickVolume(30.5, 33.5, VolumePick{Find: find, Threshold: .3})
		if okA != okB || a.Grid != b.Grid || a.Value != b.Value || a.Sample != b.Sample || a.Opacity != b.Opacity {
			t.Errorf("find %d: a volume from a source picks %+v, held whole %+v", find, b, a)
		}
	}
}
