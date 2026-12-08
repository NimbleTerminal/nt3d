// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"testing"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// A desktop window that is minimized or completely covered flushes any
// pending Submitted callback, cancels gestures under way, emits Hidden once,
// ignores input and stops offering frames while hidden, and on returning
// emits Shown before Activated and hands the next frame a zero Step.
func TestWindowVisibilityDeliversHiddenAndShownAndSuppressesFrames(t *testing.T) {
	var trace []string
	var gestures []Gesture
	h := newHost(App{
		Submitted: func() { trace = append(trace, "submitted") },
		Event: func(e Event) {
			switch e.Type {
			case Resized:
				trace = append(trace, "resized")
			case Hidden:
				trace = append(trace, "hidden")
			case Shown:
				trace = append(trace, "shown")
			case Deactivated:
				trace = append(trace, "deactivated")
			case Activated:
				trace = append(trace, "activated")
			}
		},
		Gesture: func(g Gesture) { gestures = append(gestures, g) },
		Key:     func(Key) { trace = append(trace, "key") },
	}, Options{})

	// Before Setup has run, visibility transitions do nothing.
	h.setWindowHidden(true, 5*ms)
	if len(trace) != 0 || h.windowCanDraw() {
		t.Fatalf("before setUp: trace=%v canDraw=%v, want empty and false", trace, h.windowCanDraw())
	}

	h.setUp = true
	if !h.windowCanDraw() {
		t.Fatal("windowCanDraw() = false when setUp and visible, want true")
	}

	// Simulate first two frames and an in-flight mouse drag plus unreported submit.
	h.beginSized(0, Size{Width: 1024, Height: 720, ScaleX: 1, ScaleY: 1}, Insets{})
	if step, _ := h.beginSized(16*ms, Size{Width: 1024, Height: 720, ScaleX: 1, ScaleY: 1}, Insets{}); step != 16*ms {
		t.Fatalf("second frame step = %v, want 16ms", step)
	}
	h.unreported = true
	h.windowPointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: nt3dgesture.Down, X: 100, Y: 100, Time: 20 * ms})
	h.windowPointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: nt3dgesture.Move, X: 180, Y: 100, Time: 28 * ms})

	// Window loses focus, then becomes minimized or covered.
	h.windowFocus(false, nil, 30*ms)
	h.setWindowHidden(true, 32*ms)
	// Repeated hidden ticks are idempotent.
	h.setWindowHidden(true, 48*ms)

	if h.windowCanDraw() {
		t.Fatal("windowCanDraw() = true while hidden, want false")
	}
	if h.unreported {
		t.Fatal("unreported remained true across Hidden transition")
	}
	lastGesture := gestures[len(gestures)-1]
	if lastGesture.Type != nt3dgesture.DragEnd || !lastGesture.Canceled {
		t.Fatalf("last gesture on Hidden = %+v, want canceled DragEnd", lastGesture)
	}

	// Input and spurious focus-loss while hidden do nothing.
	gesturesBefore := len(gestures)
	traceBefore := len(trace)
	h.windowPointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: nt3dgesture.Down, X: 50, Y: 50, Time: 60 * ms})
	h.windowWheel(50, 50, -100, 65*ms)
	h.windowKey(Key{Code: "KeyA", Down: true})
	h.windowFocus(false, nil, 70*ms)
	if len(gestures) != gesturesBefore || len(trace) != traceBefore {
		t.Fatalf("events fired while hidden: gestures %d->%d, trace %v", gesturesBefore, len(gestures), trace)
	}

	// Restoring focus from the Dock/Taskbar checks visibility first so Shown
	// precedes Activated, and the resumed frame gets Step == 0.
	h.windowFocus(true, func() bool { return false }, 5*time.Minute)
	// Subsequent visible ticks are idempotent.
	h.setWindowHidden(false, 5*time.Minute+16*ms)

	wantTrace := []string{"resized", "deactivated", "submitted", "hidden", "shown", "activated"}
	if len(trace) != len(wantTrace) {
		t.Fatalf("trace = %v, want %v", trace, wantTrace)
	}
	for i := range wantTrace {
		if trace[i] != wantTrace[i] {
			t.Fatalf("trace[%d] = %q, want %q (full trace %v)", i, trace[i], wantTrace[i], trace)
		}
	}
	if !h.windowCanDraw() {
		t.Fatal("windowCanDraw() = false after Shown, want true")
	}
	if step, _ := h.beginSized(5*time.Minute+16*ms, Size{Width: 1024, Height: 720, ScaleX: 1, ScaleY: 1}, Insets{}); step != 0 {
		t.Fatalf("step on first frame after Shown = %v, want 0", step)
	}
	if f := h.FrameTimes(); f.Worst > time.Second {
		t.Fatalf("hidden duration leaked into FrameTimes: %+v", f)
	}
}

// Surface-level visibility treats explicitly hidden windows, OS-reported
// occlusion/minimization, and post-first-frame zero-area surfaces as hidden,
// while allowing a not-yet-sized startup surface to render its first frame.
func TestWindowHiddenFromSurfaceState(t *testing.T) {
	if windowSurfaceHidden(true, false, 0, 0, false) {
		t.Fatal("unsized visible startup surface treated as hidden before first layout")
	}
	if !windowSurfaceHidden(false, false, 1024, 720, false) {
		t.Fatal("explicitly hidden window treated as visible")
	}
	if !windowSurfaceHidden(true, true, 0, 720, false) || !windowSurfaceHidden(true, true, 1024, 0, false) {
		t.Fatal("zero-area surface after initial sizing not treated as hidden")
	}
	if !windowSurfaceHidden(true, true, 1024, 720, true) {
		t.Fatal("OS-occluded window not treated as hidden")
	}
	if windowSurfaceHidden(true, true, 1024, 720, false) {
		t.Fatal("normal visible sized window treated as hidden")
	}
}
