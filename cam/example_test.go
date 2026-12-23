// Copyright (c) 2026 Neomantra Corp.

package nt3dcam_test

import (
	"fmt"
	"log"
	"math"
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

// Looking along a path that climbs and turns, a camera tilts its horizon
// unless the look is a level one.
func ExampleLookSegment_level() {
	for _, level := range []bool{false, true} {
		path, err := nt3dcam.NewPath(nt3dcam.PathConfig{
			Duration: 20 * time.Second,
			Position: nt3dcam.PositionTrack{Points: []nt3dcam.Vec3d{{X: 90}, {Y: 90, Z: 60}, {X: -90, Z: 120}, {Y: -90, Z: 180}}},
			Look:     []nt3dcam.LookSegment{{Mode: nt3dcam.LookTangent, Level: level}},
		})
		if err != nil {
			log.Fatal(err)
		}
		right := path.Eval(15 * time.Second).Right()
		fmt.Printf("level %v: the horizon tilts by %.0f degrees\n", level, math.Abs(math.Asin(right.Z))*180/math.Pi)
	}
	// Output:
	// level false: the horizon tilts by 63 degrees
	// level true: the horizon tilts by 0 degrees
}
