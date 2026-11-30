// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"errors"
	"testing"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// recorded is an app that writes down what the host tells it.
type recorded struct {
	events   []Event
	gestures []Gesture
}

func (r *recorded) app() App {
	return App{
		Event:   func(e Event) { r.events = append(r.events, e) },
		Gesture: func(g Gesture) { r.gestures = append(r.gestures, g) },
	}
}

var phone = Viewport{Width: 440, Height: 742, PixelRatio: 3}

// The first frame, and the first at each new size, scale or inset, is
// preceded by a Resized event carrying them; a frame that changes nothing
// sends none.
func TestHostReportsEachNewSize(t *testing.T) {
	var r recorded
	h := newHost(r.app(), Options{})
	insets := Insets{Top: 59, Bottom: 34}
	step, changed, err := h.begin(0, phone, insets)
	if err != nil || !changed || step != 0 {
		t.Fatalf("first frame: step %v, changed %v, err %v", step, changed, err)
	}
	if len(r.events) != 1 || r.events[0].Type != Resized || r.events[0].Size.Width != 1320 || r.events[0].Insets != insets {
		t.Fatalf("events %+v, want one Resized to 1320 wide with the insets", r.events)
	}
	if _, changed, _ := h.begin(16*ms, phone, insets); changed || len(r.events) != 1 {
		t.Fatalf("an unchanged frame reported a resize: %+v", r.events)
	}
	turned := Viewport{Width: 956, Height: 380, PixelRatio: 3}
	if _, changed, _ := h.begin(32*ms, turned, Insets{Left: 59}); !changed || len(r.events) != 2 || r.events[1].Size.Width != 2868 {
		t.Fatalf("turning the phone: changed %v, events %+v", changed, r.events)
	}
	// New insets alone are a change of what the app lays out, not of the
	// surface.
	if _, changed, _ := h.begin(48*ms, turned, Insets{Left: 20}); changed || len(r.events) != 3 || r.events[2].Insets.Left != 20 {
		t.Fatalf("new insets: surface changed %v, events %+v", changed, r.events)
	}
}

// A render scale or pixel budget set while running takes hold at the next
// frame, and one that is not a scale or budget is refused and changes
// nothing.
func TestHostRenderScaleWhileRunning(t *testing.T) {
	var r recorded
	h := newHost(r.app(), Options{})
	h.begin(0, phone, Insets{})
	if err := h.SetRenderScale(0.5); err != nil {
		t.Fatal(err)
	}
	if h.Size().Width != 1320 {
		t.Fatal("the size changed before the next frame")
	}
	if _, changed, _ := h.begin(16*ms, phone, Insets{}); !changed || h.Size().Width != 660 || h.Size().Height != 1113 {
		t.Fatalf("after scale 0.5: changed %v, size %+v", changed, h.Size())
	}
	if err := h.SetPixelBudget(100_000); err != nil {
		t.Fatal(err)
	}
	h.begin(32*ms, phone, Insets{})
	if s := h.Size(); s.Width*s.Height > 100_000 {
		t.Fatalf("after a budget of 100000: %+v", s)
	}
	for _, bad := range []float64{-1, 0.0 / zero(), 1 / zero()} {
		if err := h.SetRenderScale(bad); err == nil {
			t.Errorf("SetRenderScale(%v) was accepted", bad)
		}
	}
	if err := h.SetPixelBudget(-5); err == nil {
		t.Error("SetPixelBudget(-5) was accepted")
	}
	before := h.Size()
	if h.begin(48*ms, phone, Insets{}); h.Size() != before {
		t.Fatalf("a refused setting changed the size to %+v", h.Size())
	}
}

func zero() float64 { return 0 }

// A viewport with no area gives no frame to draw and is not an error: a
// page laid out later, a minimized window.
func TestHostSkipsFramesWithNoArea(t *testing.T) {
	h := newHost(App{}, Options{})
	if _, _, err := h.begin(0, Viewport{}, Insets{}); err != nil || !h.Size().Empty() {
		t.Fatalf("err %v, size %+v", err, h.Size())
	}
	if _, changed, _ := h.begin(16*ms, phone, Insets{}); !changed || h.Size().Empty() {
		t.Fatal("the first frame with an area was not sized")
	}
}

// Frames get the time since the frame before; hiding ends gestures under
// way as canceled, tells the app, and takes the time away from its clock
// and its frame-time figures.
func TestHostHidingAndShowing(t *testing.T) {
	var r recorded
	h := newHost(r.app(), Options{})
	h.begin(0, phone, Insets{})
	if step, _, _ := h.begin(16*ms, phone, Insets{}); step != 16*ms {
		t.Fatalf("step %v, want 16ms", step)
	}
	h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Down, X: 100, Y: 100, Time: 20 * ms})
	h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Move, X: 200, Y: 100, Time: 30 * ms})
	h.hidden(40 * ms)
	last := r.gestures[len(r.gestures)-1]
	if last.Type != nt3dgesture.DragEnd || !last.Canceled {
		t.Fatalf("hiding left the drag as %+v, want it ended as canceled", last)
	}
	if e := r.events[len(r.events)-1]; e.Type != Hidden {
		t.Fatalf("last event %+v, want Hidden", e)
	}
	h.shown()
	if e := r.events[len(r.events)-1]; e.Type != Shown {
		t.Fatalf("last event %+v, want Shown", e)
	}
	if step, _, _ := h.begin(10*time.Minute, phone, Insets{}); step != 0 {
		t.Fatalf("step after ten minutes hidden %v, want 0", step)
	}
	if f := h.FrameTimes(); f.Worst > time.Second {
		t.Fatalf("the time hidden is in the frame times: %+v", f)
	}
	if step, _, _ := h.begin(10*time.Minute+8*ms, phone, Insets{}); step != 8*ms {
		t.Fatalf("step %v, want 8ms", step)
	}
}

// A gesture reaches the app with its position in CSS pixels and as the
// target pixel under it, at the current render scale.
func TestHostGesturesCarryTargetPixels(t *testing.T) {
	var r recorded
	h := newHost(r.app(), Options{RenderScale: 0.5})
	h.begin(0, phone, Insets{})
	h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Down, X: 220, Y: 371, Time: 10 * ms})
	h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Up, X: 220, Y: 371, Time: 60 * ms})
	if len(r.gestures) != 1 {
		t.Fatalf("gestures %+v, want one tap", r.gestures)
	}
	if g := r.gestures[0]; g.Type != nt3dgesture.Tap || g.X != 220 || g.Y != 371 || g.PX != 330 || g.PY != 556 {
		t.Fatalf("tap %+v, want CSS 220,371 and target pixel 330,556", g)
	}
	h.wheel(100, 50, -100, 70*ms)
	if g := r.gestures[1]; g.Type != nt3dgesture.Pinch || g.PX != 150 || g.PY != 75 {
		t.Fatalf("wheel %+v, want a pinch at target pixel 150,75", g)
	}
	// A long press comes from the frame's tick, with no pointer event.
	h.pointer(nt3dgesture.Pointer{ID: 2, Phase: nt3dgesture.Down, X: 10, Y: 10, Time: 100 * ms})
	h.begin(800*ms, phone, Insets{})
	if g := r.gestures[len(r.gestures)-1]; g.Type != nt3dgesture.LongPress {
		t.Fatalf("last gesture %+v, want a long press", g)
	}
}

// A lost device reaches the app as an event whose error is ErrDeviceLost,
// and is what Run returns; a failure is recorded once, the first.
func TestHostFailures(t *testing.T) {
	var r recorded
	h := newHost(r.app(), Options{})
	h.lost("the tab was discarded")
	if e := r.events[len(r.events)-1]; e.Type != DeviceLost || !errors.Is(e.Err, ErrDeviceLost) {
		t.Fatalf("event %+v, want DeviceLost with ErrDeviceLost", e)
	}
	if !errors.Is(h.err, ErrDeviceLost) || !h.done {
		t.Fatalf("after a loss: err %v, done %v", h.err, h.done)
	}
	h.Fail(errors.New("later"))
	if !errors.Is(h.err, ErrDeviceLost) {
		t.Fatalf("a later failure replaced the first: %v", h.err)
	}

	h = newHost(App{}, Options{})
	h.Stop()
	if !h.done || h.err != nil {
		t.Fatalf("after Stop: done %v, err %v", h.done, h.err)
	}
}

// The host's own work each frame allocates nothing.
func TestHostFrameDoesNotAllocate(t *testing.T) {
	var n int
	h := newHost(App{Gesture: func(Gesture) { n++ }}, Options{})
	now := time.Duration(0)
	h.begin(now, phone, Insets{})
	if allocs := testing.AllocsPerRun(200, func() {
		now += 16 * ms
		h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Down, X: 100, Y: 100, Time: now})
		h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Move, X: 100 + float64(now/ms%50), Y: 120, Time: now})
		h.pointer(nt3dgesture.Pointer{ID: 1, Phase: nt3dgesture.Up, X: 150, Y: 120, Time: now})
		h.begin(now, phone, Insets{})
		_ = h.FrameTimes()
	}); allocs != 0 {
		t.Fatalf("a frame allocated %v times", allocs)
	}
}
