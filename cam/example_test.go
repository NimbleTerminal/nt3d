// Copyright (c) 2026 Neomantra Corp.

package nt3dcam_test

import (
	"fmt"
	"log"
	"time"

	nt3dcam "nimbleterminal.dev/nt3d/cam"
)

// Timing is in fractions of the path's length. To arrive at a control point at
// a given moment, build the path, ask how far along the point is, and build it
// again with timing that ends there.
func ExamplePath_ControlPointFractions() {
	cfg := nt3dcam.PathConfig{
		Duration: 10 * time.Second,
		Position: nt3dcam.PositionTrack{Points: []nt3dcam.Vec3d{{}, {X: 30}, {X: 30, Y: 90}}},
	}
	path, err := nt3dcam.NewPath(cfg)
	if err != nil {
		log.Fatal(err)
	}
	corner := path.ControlPointFractions()[1]

	cfg.Timing.Segments = []nt3dcam.TimingSegment{
		{To: corner, Over: 8 * time.Second}, // Slowly to the corner,
		{To: 1, Over: 2 * time.Second},      // and on at speed.
	}
	if path, err = nt3dcam.NewPath(cfg); err != nil {
		log.Fatal(err)
	}
	off := path.Position(8 * time.Second).Sub(cfg.Position.Points[1])
	fmt.Printf("%.1f m from the corner after 8 s\n", off.Len())
	// Output: 0.0 m from the corner after 8 s
}
