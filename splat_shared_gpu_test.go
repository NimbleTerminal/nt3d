// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

// The Gaussian clouds of a frame are keyed as one and drawn by one draw from
// splats the GPU resolved for the frame, whatever each cloud is: harmonics
// of any degree under a transform, precise records with toon bands, a
// clustered cloud thinned by the budget, plain colors with a soft distance.
// The picture is the software renderer's, which draws each splat from its
// own cloud in the same order. When the selected splats do not fit the
// resolve buffer the clouds take a slot each, and still match.
func TestGPUSharedSplatSlotMatchesSoftware(t *testing.T) {
	build := func(t *testing.T, perspective bool) Frame {
		s := NewScene()
		harmonics := shGaussianGeometry(3)
		id, err := s.SetGeometry("harmonics", harmonics)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.RotationZ(.8).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1.7, Y: .8, Z: 1}))))
		precise := shGaussianGeometry(1)
		precise.PointStyle.Precise, precise.PointStyle.ToonBands = true, 3
		id, err = s.SetGeometry("precise", precise)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: .3, Y: -.2, Z: .2}).Mul(nt3dmath.RotationX(.5))))
		clustered := lodCloud(t, 600, 16)
		id, err = s.SetGeometry("clustered", clustered)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: -.2, Z: -.1}).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: .6, Y: .6, Z: .6}))))
		plain := gaussianGeometry()
		p := plain.Points[0]
		p.Position, p.Color = nt3dmath.Vec3{X: .1, Y: .1, Z: .5}, blue
		plain.Points = append(plain.Points, p)
		plain.PointStyle.SoftDistance = .2
		_, err = s.SetGeometry("plain", plain)
		check(t, err)
		camera := DefaultCamera()
		if perspective {
			camera.Projection = Perspective
		}
		f, err := s.Frame(camera, 96, 80)
		check(t, err)
		f.SplatBudget = 300 // The clustered cloud is thinned.
		return f
	}
	compare := func(t *testing.T, r *gpuRenderer, f Frame, what string) {
		f.Revision = nextRevision.Add(1)
		gpu, err := r.Render(f)
		check(t, err)
		sw := softwareRender(f)
		off := 0
		for y := range f.Height {
			for x := range f.Width {
				if !closeRGB(at(gpu, x, y), at(sw, x, y), 4) {
					if off < 3 {
						t.Logf("%s: at %d,%d GPU %v SW %v", what, x, y, at(gpu, x, y), at(sw, x, y))
					}
					off++
				}
			}
		}
		if off > 12 {
			t.Errorf("%s: %d pixels differ", what, off)
		}
	}
	r := &gpuRenderer{}
	defer r.Close()
	for _, perspective := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			f := build(t, perspective)
			f.Linear = linear
			drawn := f.drawn(1)
			plan, err := f.planBlend(drawn)
			check(t, err)
			f.planLOD(&plan)
			sharing := 0
			for slot := range plan.slots {
				if plan.sharing(slot) {
					sharing++
				}
			}
			if sharing != 4 {
				t.Fatalf("%d of the frame's four clouds share a slot", sharing)
			}
			compare(t, r, f, "shared")
			f.Supersample = 2
			compare(t, r, f, "shared, supersampled")
		}
	}
	// Past the resolve buffer's size the clouds take a slot each. The frame
	// is made first: the limit also bounds what a geometry may hold.
	f := build(t, true)
	f.SplatBudget = -1 // Every splat is selected: more than the buffer then holds.
	defer setBindingLimit(DefaultBindingLimit)
	setBindingLimit(600 * 24) // The clustered cloud's axis records: 450 resolved splats.
	plan, err := f.planBlend(f.drawn(1))
	check(t, err)
	f.planLOD(&plan)
	if plan.shared >= 0 {
		t.Fatal("the clouds still share a slot past the resolve buffer's size")
	}
	compare(t, r, f, "a slot each")
}
