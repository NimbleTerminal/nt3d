// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"
	"testing"

	m "nimbleterminal.dev/nt3d/math"
)

// The two lenses see the same target at different pixels. Picking a pixel
// and sampling the sky there must agree with the geometry projection.
func TestEyeCameraProjectsPicksAndSamplesTheSameDirection(t *testing.T) {
	base := Camera{Projection: Perspective, Origin: [3]float64{6000000, 0, 0}, Pose: m.Identity()}
	for _, sign := range []float32{-1, 1} {
		eye := m.Identity()
		eye[12] = sign * .032
		proj := m.Mat4{0: 1.3, 5: 1.6, 8: sign * .12, 9: .05, 10: -1.02, 11: -1, 14: -.202}
		camera, err := base.WebXREye(eye, proj)
		if err != nil {
			t.Fatal(err)
		}
		f, err := NewScene().Frame(camera, 400, 300)
		if err != nil {
			t.Fatal(err)
		}
		if f.Origin != base.Origin || f.Eye.X != eye[12] {
			t.Fatal(f.Origin, f.Eye)
		}
		target := m.Vec3{X: .4, Y: .6, Z: -4}
		x, y, _, ok := f.Matrix.Project(target, 400, 300)
		if !ok {
			t.Fatal("target outside view")
		}
		wantX, wantY, _, _ := proj.Project(target.Sub(f.Eye), 400, 300)
		if math.Abs(float64(x-wantX))+math.Abs(float64(y-wantY)) > .001 {
			t.Fatal(x, y, wantX, wantY)
		}
		camera.Origin = [3]float64{}
		want := target.Sub(f.Eye).Normalize()
		ray := camera.RayFromPixel(x, y, 400, 300)
		right, up, center := f.skyBasis()
		sky := center.Add(right.Scale(2*x/400 - 1)).Add(up.Scale(1 - 2*y/300)).Normalize()
		if ray.Direction.Dot(want) < .999999 || sky.Dot(want) < .999999 {
			t.Fatal(ray.Direction, sky, want)
		}
	}
}

// Malformed tracking input must be refused before an eye frame reaches a renderer.
func TestWebXREyeRejectsInvalidTracking(t *testing.T) {
	anchor := DefaultCamera()
	valid := m.Mat4{0: 1, 5: 1, 10: -1, 11: -1, 14: -.2}
	for _, i := range []int{0, 5, 10, 11, 14, 1} {
		p := valid
		p[i] = float32(math.NaN())
		if _, err := anchor.WebXREye(m.Identity(), p); err == nil {
			t.Errorf("accepted invalid projection at %d", i)
		}
	}
	collapsed := valid
	collapsed[14] = 0
	for _, p := range []m.Mat4{{}, m.Identity(), collapsed} {
		if _, err := anchor.WebXREye(m.Identity(), p); err == nil {
			t.Errorf("accepted degenerate perspective matrix %v", p)
		}
	}
	if _, err := anchor.WebXREye(m.Mat4{}, valid); err == nil {
		t.Fatal("accepted a missing eye pose")
	}
}

// WebXR permits general projections. Keep shear, a tilted W plane, and
// offsets in every clip row for geometry, picking and the background.
func TestWebXREyeUsesFullProjection(t *testing.T) {
	anchor := Camera{Projection: Perspective, Pose: m.RotationX(.3).Mul(m.RotationZ(.2))}
	eye := m.Identity()
	eye[12] = .032
	p := m.Mat4{
		1.4, .08, .02, .03,
		-.05, 1.6, -.04, -.01,
		.12, -.03, -1.02, -1,
		.002, -.003, -.202, .001,
	}
	for _, reversed := range []bool{false, true} {
		if reversed {
			for i := 2; i < 16; i += 4 {
				p[i] = -p[i]
			}
		}
		camera, err := anchor.WebXREye(eye, p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := NewScene().Frame(camera, 400, 300)
		if err != nil {
			t.Fatal(err)
		}
		right, up, center := f.skyBasis()
		for _, point := range []m.Vec3{{X: .5, Y: .3, Z: -4}, {X: -.2, Y: -.1, Z: -1}} {
			x, y, z, w := p.Transform(point)
			nx, ny := x/w, y/w
			wantZ := (1 + z/w) / 2
			if reversed {
				wantZ = 1 - wantZ
			}
			world := anchor.Pose.Mul(eye).Point(point)
			sx, sy, depth, ok := f.Matrix.Project(world, 400, 300)
			if !ok || math.Abs(float64(sx-(1+nx)*200)) > .001 || math.Abs(float64(sy-(1-ny)*150)) > .001 || math.Abs(float64(depth-wantZ)) > 1e-5 {
				t.Fatalf("wrong projected point: %v %v %v (%v)", sx, sy, depth, ok)
			}
			ray := camera.RayFromPixel(sx, sy, 400, 300)
			want := world.Sub(ray.Origin).Normalize()
			sky := center.Add(right.Scale(nx)).Add(up.Scale(ny)).Normalize()
			if ray.Direction.Dot(want) < .999999 || sky.Dot(want) < .999999 {
				t.Fatalf("ray %v and sky %v want %v", ray, sky, want)
			}
		}
	}
}
