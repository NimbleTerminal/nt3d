// Copyright (c) 2026 Neomantra Corp.

package nt3dgesture_test

import (
	"fmt"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// A recognizer is fed every pointer event and, once a frame, the time; what
// it appends is what the app acts on. Here a finger comes down, a second
// joins it, and the two move apart.
func ExampleRecognizer() {
	r := nt3dgesture.New(nt3dgesture.Config{})
	var gestures []nt3dgesture.Gesture
	for _, p := range []nt3dgesture.Pointer{
		{ID: 1, Phase: nt3dgesture.Down, X: 100, Y: 300},
		{ID: 2, Phase: nt3dgesture.Down, X: 200, Y: 300, Time: 10 * time.Millisecond},
		{ID: 2, Phase: nt3dgesture.Move, X: 300, Y: 300, Time: 26 * time.Millisecond},
		{ID: 2, Phase: nt3dgesture.Up, X: 300, Y: 300, Time: 42 * time.Millisecond},
	} {
		gestures = r.Pointer(p, gestures)
	}
	gestures = r.Advance(58*time.Millisecond, gestures) // Once a frame.

	for _, g := range gestures {
		switch g.Type {
		case nt3dgesture.PinchStart:
			fmt.Println("pinch starts at", g.X, g.Y)
		case nt3dgesture.Pinch:
			fmt.Println("zoom by", g.Scale, "about", g.X, g.Y)
		case nt3dgesture.PinchEnd:
			fmt.Println("pinch ends")
		}
	}
	// Output:
	// pinch starts at 150 300
	// zoom by 2 about 200 300
	// pinch ends
}

// Multiple fingers touching down and lifting within the slop and hold time
// report a single Tap with Fingers set to how many touched, at their centroid,
// regardless of which finger lifts first.
func ExampleGesture_multiFingerTap() {
	r := nt3dgesture.New(nt3dgesture.Config{})
	var gestures []nt3dgesture.Gesture
	for _, p := range []nt3dgesture.Pointer{
		{ID: 1, Phase: nt3dgesture.Down, X: 100, Y: 200},
		{ID: 2, Phase: nt3dgesture.Down, X: 200, Y: 200, Time: 8 * time.Millisecond},
		{ID: 3, Phase: nt3dgesture.Down, X: 300, Y: 200, Time: 14 * time.Millisecond},
		{ID: 2, Phase: nt3dgesture.Up, X: 200, Y: 200, Time: 50 * time.Millisecond},
		{ID: 3, Phase: nt3dgesture.Up, X: 300, Y: 200, Time: 58 * time.Millisecond},
		{ID: 1, Phase: nt3dgesture.Up, X: 100, Y: 200, Time: 64 * time.Millisecond},
	} {
		gestures = r.Pointer(p, gestures)
	}
	for _, g := range gestures {
		fmt.Println(g.Fingers, "fingers at", g.X, g.Y)
	}
	// Output:
	// 3 fingers at 200 200
}
