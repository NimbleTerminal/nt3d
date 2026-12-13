// Copyright (c) 2026 Neomantra Corp.

package nt3dwater

import (
	"errors"
	"math"
	"testing"

	ntmath "nimbleterminal.dev/nt3d/math"
)

type testWater struct {
	velocity ntmath.Vec3
	fail     bool
}

func (s testWater) AtWorld(x, y, time float64) (WaveSample, error) {
	if s.fail {
		return WaveSample{}, errors.New("sample failed")
	}
	return WaveSample{Position: ntmath.Vec3{X: float32(x), Y: float32(y)}, Normal: ntmath.Vec3{Z: 1}, Velocity: s.velocity}, nil
}

func testHull(t *testing.T) *BuoyantHull {
	t.Helper()
	h, e := NewBuoyantHull(BuoyantHullConfig{Density: 1000, Gravity: 10, Points: []BuoyancyPoint{{Position: ntmath.Vec3{X: 1}, Volume: .2, Height: 1, PlaningArea: .5}}, DragArea: ntmath.Vec3{X: 1, Y: 1, Z: 1}, DragCoefficient: ntmath.Vec3{X: 1, Y: 1, Z: 1}, PlaningCoefficient: .2, PlaningSpeed: 2})
	if e != nil {
		t.Fatal(e)
	}
	return h
}

func waterIdentity() ntmath.Mat4 { return ntmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} }

func TestBuoyancyLoads(t *testing.T) {
	h := testHull(t)
	state := BodyState{Transform: waterIdentity()}
	f, e := h.Forces(testWater{}, state, 0)
	if e != nil {
		t.Fatal(e)
	}
	if math.Abs(float64(f.Force.Z-1000)) > 1e-3 || f.Torque.Y != -f.Force.Z || f.WetFraction != .5 {
		t.Fatal(f)
	}
	state.LinearVelocity = ntmath.Vec3{X: 4, Y: 1, Z: -.5}
	f, e = h.Forces(testWater{}, state, 0)
	if e != nil {
		t.Fatal(e)
	}
	if f.Drag.Dot(state.LinearVelocity) >= 0 || f.Planing.Z <= 0 || math.Abs(float64(f.Planing.Dot(state.LinearVelocity))) > .001 {
		t.Fatal("invalid drag/lift work", f)
	}
	f, e = h.Forces(testWater{velocity: state.LinearVelocity}, state, 0)
	if e != nil {
		t.Fatal(e)
	}
	if f.Drag != (ntmath.Vec3{}) || f.Planing != (ntmath.Vec3{}) {
		t.Fatal("not relative to water", f)
	}
	state.Transform[14] = 2
	f, e = h.Forces(testWater{}, state, 0)
	if e != nil || f != (Forces{}) {
		t.Fatal("dry hull has loads", f, e)
	}
}

func TestBuoyancyAngularDrag(t *testing.T) {
	h := testHull(t)
	state := BodyState{Transform: waterIdentity(), AngularVelocity: ntmath.Vec3{Z: 2}}
	f, e := h.Forces(testWater{}, state, 0)
	if e != nil {
		t.Fatal(e)
	}
	if f.Drag.Y >= 0 || f.Torque.Z >= 0 {
		t.Fatal("angular point velocity missing", f)
	}
	state.LinearVelocity = ntmath.Vec3{X: -6}
	f, e = h.Forces(testWater{}, state, 0)
	if e != nil || f.Planing != (ntmath.Vec3{}) {
		t.Fatal("reverse planing", f, e)
	}
}

func TestBuoyancyValidationAndOwnership(t *testing.T) {
	points := []BuoyancyPoint{{Volume: 1, Height: 1}}
	cfg := BuoyantHullConfig{Density: 1000, Gravity: 10, Points: points}
	h, e := NewBuoyantHull(cfg)
	if e != nil {
		t.Fatal(e)
	}
	points[0].Volume = 0
	state := BodyState{Transform: waterIdentity()}
	f, e := h.Forces(testWater{}, state, 0)
	if e != nil || f.Force.Z != 5000 {
		t.Fatal("caller mutated hull", f, e)
	}
	for _, scale := range []float32{2, -1, 0} {
		state.Transform[0] = scale
		if _, e = h.Forces(testWater{}, state, 0); e == nil {
			t.Fatal("accepted nonrigid pose")
		}
	}
	state.Transform = waterIdentity()
	f, e = h.Forces(testWater{fail: true}, state, 0)
	if e == nil || f != (Forces{}) {
		t.Fatal(f, e)
	}
	if _, e = NewBuoyantHull(cfg); e == nil {
		t.Fatal("accepted zero volume")
	}
}

// BodyState.Origin and BodyStateFromMat4d evaluate hull probe positions in
// float64 so differential wave pitch and roll torque at planetary coordinates
// (~25,000 km, where float32 ULP is 2 m) match an equivalent local hull pose.
func TestBuoyancyLargeWorldOriginPreservesWaveTorque(t *testing.T) {
	hull, err := NewBuoyantHull(BuoyantHullConfig{
		Density: 1025,
		Gravity: 9.81,
		Points: []BuoyancyPoint{
			{Position: ntmath.Vec3{X: 0.6, Y: 0.35, Z: -0.05}, Volume: 0.15, Height: 0.5, PlaningArea: 0.25},
			{Position: ntmath.Vec3{X: 0.6, Y: -0.35, Z: -0.05}, Volume: 0.15, Height: 0.5, PlaningArea: 0.25},
			{Position: ntmath.Vec3{X: -0.6, Y: 0.35, Z: -0.05}, Volume: 0.15, Height: 0.5, PlaningArea: 0.25},
			{Position: ntmath.Vec3{X: -0.6, Y: -0.35, Z: -0.05}, Volume: 0.15, Height: 0.5, PlaningArea: 0.25},
		},
		DragArea:           ntmath.Vec3{X: 0.8, Y: 1.4, Z: 2.0},
		DragCoefficient:    ntmath.Vec3{X: 0.4, Y: 0.9, Z: 1.1},
		PlaningCoefficient: 0.25,
		PlaningSpeed:       2.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Integer direction components (4, 3) normalize in float64 inside
	// NewWaveSurface to (0.8, 0.6) without float32 literal rounding.
	wave, err := NewWaveSurface([]GerstnerWave{
		{Direction: ntmath.Vec3{X: 4, Y: 3}, Wavelength: 4.0, Amplitude: 0.18},
	}, 9.81)
	if err != nil {
		t.Fatal(err)
	}

	yaw := 0.35
	rotLocal := ntmath.RotationZ(yaw)
	linVel := ntmath.Vec3{X: 3.2, Y: -0.6, Z: 0.1}
	angVel := ntmath.Vec3{X: 0.15, Y: -0.2, Z: 0.4}

	ref, err := hull.Forces(wave, BodyState{
		Transform:       rotLocal,
		LinearVelocity:  linVel,
		AngularVelocity: angVel,
	}, 1.25)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(ref.Torque.X)) < 50 || math.Abs(float64(ref.Torque.Y)) < 50 {
		t.Fatalf("expected non-trivial reference wave roll/pitch torque, got %+v", ref.Torque)
	}

	// Shift by (25,000,000, -18,000,000) m: 0.8*25e6 + 0.6*(-18e6) = 9,200,000 m,
	// an exact integer multiple (2,300,000) of the 4.0 m wavelength.
	const farX, farY = 25_000_000.0, -18_000_000.0
	farPose := ntmath.TRSd(
		ntmath.Vec3d{X: farX, Y: farY, Z: 0},
		ntmath.QuatdAxisAngle(ntmath.Vec3d{Z: 1}, yaw),
		ntmath.Vec3d{X: 1, Y: 1, Z: 1},
	)
	farForces, err := hull.Forces(wave, BodyStateFromMat4d(farPose, linVel, angVel), 1.25)
	if err != nil {
		t.Fatalf("large-world Forces failed: %v", err)
	}

	checkVecClose := func(label string, got, want ntmath.Vec3, tol float64) {
		if math.Abs(float64(got.X-want.X)) > tol || math.Abs(float64(got.Y-want.Y)) > tol || math.Abs(float64(got.Z-want.Z)) > tol {
			t.Fatalf("%s at 25,000 km = %+v, want %+v (tol %v)", label, got, want, tol)
		}
	}
	checkVecClose("Force", farForces.Force, ref.Force, 0.05)
	checkVecClose("Torque", farForces.Torque, ref.Torque, 0.05)
	checkVecClose("Buoyancy", farForces.Buoyancy, ref.Buoyancy, 0.05)
	checkVecClose("Drag", farForces.Drag, ref.Drag, 0.05)
	checkVecClose("Planing", farForces.Planing, ref.Planing, 0.05)

	// Non-finite Origin values are rejected cleanly.
	for _, bad := range [][3]float64{
		{math.NaN(), 0, 0},
		{0, math.Inf(1), 0},
		{0, 0, math.Inf(-1)},
	} {
		if _, err := hull.Forces(wave, BodyState{Origin: bad, Transform: waterIdentity()}, 0); err == nil {
			t.Fatalf("Forces accepted non-finite Origin %v", bad)
		}
	}
}
