// Copyright (c) 2026 Neomantra Corp.

package main

import "testing"

// The city mode populates 4,081 normal-mapped, textured scene nodes with a
// background-only environment and keeps most surrounding districts culled or hidden.
func TestCitySceneHolds4081NodesAndBackgroundSky(t *testing.T) {
	w := newWorld()
	if err := w.setCity(); err != nil {
		t.Fatal(err)
	}
	if !w.cityMode || w.batches != cityTotalNodes {
		t.Fatalf("cityMode=%v batches=%d, want true and %d", w.cityMode, w.batches, cityTotalNodes)
	}
	frame, err := w.scene.Frame(w.flight.camera(), 640, 360)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) != cityTotalNodes {
		t.Fatalf("frame holds %d draws, want %d", len(frame.Draws), cityTotalNodes)
	}
	if frame.Environment == nil || !frame.EnvironmentBackgroundOnly {
		t.Fatalf("Environment=%v BackgroundOnly=%v, want non-nil and true", frame.Environment, frame.EnvironmentBackgroundOnly)
	}
	hidden := 0
	for _, d := range frame.Draws {
		if d.Hidden {
			hidden++
		}
	}
	if hidden < 2000 {
		t.Fatalf("hidden draws = %d, want >= 2000", hidden)
	}
}
