// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func box() nt3dmath.AABB {
	var b nt3dmath.AABB
	b.Include(nt3dmath.Vec3{X: 1, Y: 2, Z: 3})
	b.Include(nt3dmath.Vec3{X: 5, Y: 6, Z: 5})
	return b
}

// The path loops: the end of a lap is where it began, with no jump, and
// the camera is in the same place a lap later.
func TestFlightLoops(t *testing.T) {
	f, err := newFlight(box())
	if err != nil {
		t.Fatal(err)
	}
	start := f.camera().Eye()
	f.advance(lap / 2)
	if far := f.camera().Eye().Sub(start).D().Len(); far < 1 {
		t.Fatalf("half a lap moved the camera %v", far)
	}
	f.advance(lap/2 - time.Millisecond)
	if d := f.camera().Eye().Sub(start).D().Len(); d > 0.01 {
		t.Fatalf("a millisecond before the lap ends the camera is %v from its start", d)
	}
	f.advance(3*lap + time.Second)
	a := f.camera().Eye()
	f.advance(lap)
	if d := f.camera().Eye().Sub(a).D().Len(); d > 1e-4 {
		t.Fatalf("a lap later the camera is %v away", d)
	}
}

// The camera always looks at the middle of the cloud, flying or turned by
// hand.
func TestFlightLooksAtTheCloud(t *testing.T) {
	f, err := newFlight(box())
	if err != nil {
		t.Fatal(err)
	}
	centre := nt3dmath.Vec3{X: 3, Y: 4, Z: 4}
	for i := 0; i < 20; i++ {
		f.advance(lap / 20)
		f.orbit(17, -9)
		c := f.camera()
		to := centre.Sub(c.Eye()).Normalize()
		if dot := to.Dot(c.Forward()); dot < 0.999 {
			t.Fatalf("step %d: the camera looks %v away from the cloud", i, math.Acos(float64(dot))*180/math.Pi)
		}
	}
}

// A drag turns the camera about the cloud without changing how far it is,
// a pinch changes only how far, and both are held to their limits.
func TestFlightOrbitAndZoom(t *testing.T) {
	f, err := newFlight(box())
	if err != nil {
		t.Fatal(err)
	}
	centre := nt3dmath.Vec3{X: 3, Y: 4, Z: 4}
	far := func() float64 { return f.camera().Eye().Sub(centre).D().Len() }
	d := far()
	f.orbit(90, 20)
	if got := far(); math.Abs(got-d) > 1e-3*d {
		t.Fatalf("turning moved the camera from %v to %v away", d, got)
	}
	f.zoom(2)
	if got := far(); math.Abs(got-d/2) > 1e-3*d {
		t.Fatalf("zooming by 2 put the camera %v away, want %v", got, d/2)
	}
	for i := 0; i < 50; i++ {
		f.zoom(4)
		f.orbit(0, 60)
	}
	if got := far(); got < d/maxZoom*0.99 {
		t.Fatalf("the camera zoomed to %v away, past its limit", got)
	}
	if err := f.camera().Validate(); err != nil {
		t.Fatal(err)
	}
}
