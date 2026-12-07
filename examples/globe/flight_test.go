// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"
	"testing"
	"time"
)

// The looping orbit-fall flight starts in high orbit, descends with
// height-proportional timing to street height near the focus point, dwells
// briefly over the local scene, and rises back to orbit cleanly while
// accepting drag look offsets and pinch speed changes.
func TestOrbitFallLoopReachesOrbitAndGroundSmoothly(t *testing.T) {
	fl, err := newFlight(40.7570, -73.9862)
	if err != nil {
		t.Fatalf("newFlight: %v", err)
	}

	// Start at t=0: high orbit (> 9,000 km), valid camera and clip planes.
	c0 := fl.camera()
	if err := c0.Validate(); err != nil {
		t.Fatalf("initial camera invalid: %v", err)
	}
	if h0 := fl.altitudeM(); h0 < 9_000_000 {
		t.Fatalf("initial altitude = %.0f m, want >= 9,000,000 m", h0)
	}

	// Step through one full loop at 60 Hz, tracking minimum altitude and
	// verifying every evaluated camera validates cleanly.
	minH := math.Inf(1)
	maxAfterBottom := 0.0
	reachedBottom := false
	totalSteps := int(fl.cycleDuration.Seconds()*60) + 10
	for range totalSteps {
		fl.advance(time.Second / 60)
		cam := fl.camera()
		if err := cam.Validate(); err != nil {
			t.Fatalf("camera invalid at t=%v: %v", fl.elapsed, err)
		}
		h := fl.altitudeM()
		if h < minH {
			minH = h
		}
		if h < 10.0 {
			reachedBottom = true
		}
		if reachedBottom && h > maxAfterBottom {
			maxAfterBottom = h
		}
	}
	if !reachedBottom || minH > 10.0 {
		t.Fatalf("minimum altitude reached = %.2f m, want <= 10 m at street level", minH)
	}
	if maxAfterBottom < 9_000_000 {
		t.Fatalf("ascent peak altitude = %.0f m, want >= 9,000,000 m", maxAfterBottom)
	}

	// Drag look-around and pinch speed scaling keep camera valid and bounded.
	fl.look(45, -25)
	if err := fl.camera().Validate(); err != nil {
		t.Fatalf("camera invalid after drag look: %v", err)
	}
	beforeSpeed := fl.speed
	fl.scaleSpeed(2.0)
	if math.Abs(fl.speed-beforeSpeed*2.0) > 1e-6 {
		t.Fatalf("speed after 2x pinch = %g, want %g", fl.speed, beforeSpeed*2.0)
	}
}
