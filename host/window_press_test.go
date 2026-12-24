// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"testing"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// pressedWindow is a host in a window of 1024 by 720 points that has drawn a
// frame, and the gestures it has made.
func pressedWindow() (*Host, *[]Gesture) {
	var gestures []Gesture
	h := newHost(App{Gesture: func(g Gesture) { gestures = append(gestures, g) }}, Options{})
	h.setUp = true
	h.windowSized(1024, 720, 0)
	h.beginSized(0, Size{Width: 2048, Height: 1440, ScaleX: 2, ScaleY: 2}, Insets{})
	return h, &gestures
}

func (h *Host) mouse(phase nt3dgesture.Phase, x, y float64, t time.Duration) {
	h.windowPointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: phase, X: x, Y: y, Time: t})
}

// lastOf is the last gesture made, or a zero one.
func lastOf(gestures *[]Gesture) Gesture {
	if n := len(*gestures); n > 0 {
		return (*gestures)[n-1]
	}
	return Gesture{}
}

// A press on the window's frame, its title bar or the edges it is resized by, is
// the window's and not the app's: the system never reports its release, so what
// the mouse does next, or how long it takes, makes no gesture.
func TestWindowPressOutsideItsContentMakesNoGesture(t *testing.T) {
	for name, at := range map[string][2]float64{
		"title bar": {300, -10}, "left edge": {-2, 300}, "right edge": {1026, 300}, "bottom edge": {300, 723},
	} {
		h, gestures := pressedWindow()
		h.mouse(nt3dgesture.Down, at[0], at[1], 10*ms)
		h.mouse(nt3dgesture.Move, 500, 400, 20*ms)
		h.mouse(nt3dgesture.Move, 600, 400, 30*ms)
		h.beginSized(2*time.Second, h.size, Insets{})
		if len(*gestures) != 0 {
			t.Errorf("a press on the %s made %+v", name, *gestures)
		}
	}
}

// A press may reach the host after frames were drawn at a new size, and is still
// outside the window it was made in, though inside the one there is now.
func TestWindowPressIsJudgedByTheSizeItWasMadeAt(t *testing.T) {
	h, gestures := pressedWindow()
	h.beginSized(500*ms, Size{Width: 2600, Height: 1440, ScaleX: 2, ScaleY: 2}, Insets{})
	h.mouse(nt3dgesture.Down, 1026, 300, 900*ms)
	h.mouse(nt3dgesture.Move, 700, 400, 910*ms)
	h.windowSized(1300, 720, 920*ms)
	h.mouse(nt3dgesture.Move, 600, 400, 930*ms)
	if len(*gestures) != 0 {
		t.Fatalf("a press on the edge of the window as it was made %+v", *gestures)
	}
	// The part the window has grown by is the app's from now on.
	h.mouse(nt3dgesture.Down, 1200, 300, 950*ms)
	h.mouse(nt3dgesture.Up, 1200, 300, 960*ms)
	if len(*gestures) != 1 || (*gestures)[0].Type != nt3dgesture.Tap {
		t.Fatalf("a click in the part the window grew by made %+v, want a tap", *gestures)
	}
}

// The press that begins a resize makes no gesture, wherever the edge is and even
// if the window ends at the size it had. On macOS it comes before the frames
// drawn during the resize, or after them when the mouse is quick, and either way
// a stray move follows those frames. The next press is the app's.
func TestThePressThatBeginsAResizeMakesNoGesture(t *testing.T) {
	press := func(h *Host) { h.mouse(nt3dgesture.Down, 1023, 300, 10*ms) }
	frames := func(h *Host) { h.windowResizing(500 * ms); h.windowResizing(510 * ms) }
	for name, order := range map[string][]func(*Host){
		"press, then frames": {press, frames}, "frames, then press": {frames, press},
	} {
		h, gestures := pressedWindow()
		for _, step := range order {
			step(h)
		}
		h.mouse(nt3dgesture.Move, 1050, 300, 910*ms)
		h.windowSized(1024, 720, 920*ms)
		h.mouse(nt3dgesture.Move, 600, 400, 930*ms)
		if len(*gestures) != 0 {
			t.Fatalf("%s: the press that began a resize made %+v", name, *gestures)
		}
		h.mouse(nt3dgesture.Down, 1023, 300, 950*ms)
		h.mouse(nt3dgesture.Up, 1023, 300, 960*ms)
		if lastOf(gestures).Type != nt3dgesture.Tap {
			t.Fatalf("%s: a click after the resize made %+v, want a tap", name, *gestures)
		}
	}
}

// A window can be resized by an edge that lies within its content. The press is
// then the app's until the size changes, which ends it: no drag, no tap and no
// long press comes of it. A drag under way ends as canceled.
func TestResizingTheWindowEndsAHeldPress(t *testing.T) {
	h, gestures := pressedWindow()
	h.mouse(nt3dgesture.Down, 1022, 300, 10*ms)
	h.windowSized(1200, 720, 20*ms)
	h.mouse(nt3dgesture.Move, 600, 400, 30*ms)
	h.beginSized(2*time.Second, h.size, Insets{})
	h.mouse(nt3dgesture.Up, 600, 400, 2100*ms)
	if len(*gestures) != 0 {
		t.Fatalf("a press held through a resize made %+v", *gestures)
	}

	h, gestures = pressedWindow()
	h.mouse(nt3dgesture.Down, 500, 300, 10*ms)
	h.mouse(nt3dgesture.Move, 600, 300, 20*ms)
	h.windowSized(1200, 720, 30*ms)
	h.mouse(nt3dgesture.Move, 700, 300, 40*ms)
	if last := lastOf(gestures); last.Type != nt3dgesture.DragEnd || !last.Canceled {
		t.Fatalf("a drag held through a resize ended with %+v, want a canceled DragEnd", last)
	}
}

// Drawing fewer pixels sends Resized and leaves the window the size it is, as
// does every update between resizes: an app may do the one, and the window does
// the other, in the middle of a drag.
func TestADragOutlastsAChangeOfRenderScale(t *testing.T) {
	h, gestures := pressedWindow()
	h.mouse(nt3dgesture.Down, 500, 300, 10*ms)
	h.mouse(nt3dgesture.Move, 600, 300, 20*ms)
	h.beginSized(30*ms, Size{Width: 1024, Height: 720, ScaleX: 1, ScaleY: 1}, Insets{})
	h.windowSized(1024, 720, 35*ms)
	h.mouse(nt3dgesture.Move, 700, 300, 40*ms)
	if last := lastOf(gestures); last.Type != nt3dgesture.Drag || last.DX != 100 {
		t.Fatalf("after a change of render scale the drag's last step is %+v, want 100 points on", last)
	}
}

// A drag begun in the window goes on outside it, and ends where it is let go.
func TestADragMayLeaveTheWindow(t *testing.T) {
	h, gestures := pressedWindow()
	h.mouse(nt3dgesture.Down, 500, 300, 10*ms)
	h.mouse(nt3dgesture.Move, 500, -40, 20*ms)
	h.mouse(nt3dgesture.Up, 1400, -40, 30*ms)
	if last := lastOf(gestures); last.Type != nt3dgesture.DragEnd || last.Canceled || last.X != 1400 || last.Y != -40 {
		t.Fatalf("a drag let go outside the window ended with %+v, want a DragEnd at 1400, -40", last)
	}
}

// A window that loses its focus with the button down may never hear of the
// release: the press is over.
func TestLosingFocusEndsAHeldPress(t *testing.T) {
	h, gestures := pressedWindow()
	h.mouse(nt3dgesture.Down, 500, 300, 10*ms)
	h.windowFocus(false, nil, 20*ms)
	h.mouse(nt3dgesture.Move, 700, 300, 30*ms)
	h.beginSized(2*time.Second, h.size, Insets{})
	if len(*gestures) != 0 {
		t.Fatalf("a press held as the focus went made %+v", *gestures)
	}
}
