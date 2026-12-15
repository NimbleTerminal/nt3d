// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Several volumes in one scene are each marched alone and laid over one
// another whole: the one whose bounds' center is nearer over the other,
// and, of two in the same place, the one drawn later over the earlier.
// Each has its own grid, transform, range, transfer function and
// visibility. Two aligned volumes under a node with a clip plane are cut
// by the one plane, and their sections on it blend by the later one's
// opacity: one field laid over another on a shared cutting plane.
func TestSeveralVolumesAreLaidOverOneAnother(t *testing.T) {
	coarse := zRamp(t, nt3dmath.Vec3{})
	// A finer grid over the same place: twice the samples, half as far apart.
	data := make([]uint8, 8*8*16)
	for i := range data {
		data[i] = 200
	}
	fine := newTestVolume(t, VolumeGrid{Size: [3]int{8, 8, 16}, Uint8: data, Spacing: nt3dmath.Vec3{X: .5, Y: .5, Z: .5}, Origin: nt3dmath.Vec3{X: -.25, Y: -.25, Z: -.25}})
	plane := ClipPlane{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	study, err := s.Add(Root, "study")
	check(t, err)
	check(t, s.SetNodeClip(study, []ClipPlane{plane}))
	under, err := s.SetGeometry("under", Geometry{Volume: coarse, VolumeStyle: VolumeStyle{
		Mode: VolumeComposite, Transfer: hazeOf(0), Sections: []VolumeSection{{Plane: plane}}}})
	check(t, err)
	over, err := s.SetGeometry("over", Geometry{Volume: fine, VolumeStyle: VolumeStyle{
		Mode: VolumeComposite, Transfer: hazeOf(0), Range: [2]float32{0, 200},
		Sections: []VolumeSection{{Plane: plane, Opacity: .25, Color: color.RGBA{255, 0, 0, 255}}}}})
	check(t, err)
	check(t, s.Reparent(under, study))
	check(t, s.Reparent(over, study))
	middle := func() color.RGBA {
		t.Helper()
		f, err := s.StillFrame(downZ(), 16, 16)
		check(t, err)
		f.Linear = false
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		return at(img, 8, 8)
	}
	// A quarter of red over three quarters of the half gray beneath.
	if got := middle(); gap(int(got.R)-(64+96)) > 1 || gap(int(got.G)-96) > 1 || gap(int(got.B)-96) > 1 {
		t.Errorf("a quarter-opaque red section over a half-gray one is %v; want (160, 96, 96)", got)
	}
	// Each is shown or hidden by itself.
	check(t, s.SetVisible(over, false))
	if got := middle(); gap(int(got.R)-128) > 1 || got.R != got.G {
		t.Errorf("with the upper volume hidden, the section is %v; want half gray", got)
	}
	check(t, s.SetVisible(over, true))
	check(t, s.SetVisible(under, false))
	if got := middle(); gap(int(got.R)-64) > 1 || got.G != 0 {
		t.Errorf("with the lower volume hidden, the section is %v; want a quarter of red over black", got)
	}
	check(t, s.SetVisible(under, true))
	// Drawn in the other order, the gray section, which is opaque, hides the red.
	check(t, s.SetNodeDrawOrder(over, DrawOrder{Key: -1}))
	if got := middle(); gap(int(got.R)-128) > 1 || got.R != got.G {
		t.Errorf("drawn first, the red section shows through an opaque one: %v", got)
	}
	check(t, s.SetNodeDrawOrder(over, DrawOrder{}))
	// The one plane cuts both: moved beyond them, nothing is left of either.
	check(t, s.SetNodeClip(study, []ClipPlane{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 50}}))
	if got := middle(); got != (color.RGBA{A: 255}) {
		t.Errorf("with the shared plane beyond both volumes, the picture is %v", got)
	}
}
