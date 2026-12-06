// Copyright (c) 2026 Neomantra Corp.

package nt3dgesture

import (
	"math"
	"testing"
	"time"
)

const ms = time.Millisecond

// A stream is a recorded run of input: pointer events, wheel steps, and the
// clock ticks a host sends each frame.
type step struct {
	p     Pointer
	wheel bool    // A wheel step at p.X, p.Y of delta.
	delta float64 // The wheel's delta.
	tick  bool    // Advance to p.Time.
}

func down(id int, x, y float64, t time.Duration) step {
	return step{p: Pointer{ID: id, Kind: Touch, Phase: Down, X: x, Y: y, Time: t}}
}
func move(id int, x, y float64, t time.Duration) step {
	return step{p: Pointer{ID: id, Kind: Touch, Phase: Move, X: x, Y: y, Time: t}}
}
func up(id int, x, y float64, t time.Duration) step {
	return step{p: Pointer{ID: id, Kind: Touch, Phase: Up, X: x, Y: y, Time: t}}
}
func cancel(id int, t time.Duration) step {
	return step{p: Pointer{ID: id, Kind: Touch, Phase: Cancel, Time: t}}
}
func tick(t time.Duration) step { return step{tick: true, p: Pointer{Time: t}} }
func mouse(s step) step         { s.p.Kind = Mouse; return s }

// play feeds a stream to a recognizer with the default thresholds and
// returns everything it recognized.
func play(steps ...step) []Gesture {
	return playWith(New(Config{}), steps...)
}

func playWith(r *Recognizer, steps ...step) []Gesture {
	var out []Gesture
	for _, s := range steps {
		switch {
		case s.tick:
			out = r.Advance(s.p.Time, out)
		case s.wheel:
			out = r.Wheel(s.p.X, s.p.Y, s.delta, s.p.Time, out)
		default:
			out = r.Pointer(s.p, out)
		}
	}
	return out
}

func types(gs []Gesture) []Type {
	out := make([]Type, len(gs))
	for i, g := range gs {
		out[i] = g.Type
	}
	return out
}

func wantTypes(t *testing.T, gs []Gesture, want ...Type) {
	t.Helper()
	got := types(gs)
	if len(got) != len(want) {
		t.Fatalf("recognized %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("recognized %v, want %v", got, want)
		}
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// A finger that comes down and lifts without moving far is one tap, where
// it came down.
func TestTap(t *testing.T) {
	gs := play(down(1, 100, 200, 0), move(1, 103, 202, 40*ms), up(1, 104, 203, 90*ms))
	wantTypes(t, gs, Tap)
	if g := gs[0]; g.X != 100 || g.Y != 200 || g.Kind != Touch || g.Fingers != 1 || g.Time != 90*ms {
		t.Fatalf("tap %+v, want 1-finger tap at the down position, when the finger lifted", g)
	}
}

// A finger held still is a long press when the hold time passes, reported
// by the frame's tick, and its lift is then not a tap.
func TestLongPress(t *testing.T) {
	gs := play(down(1, 50, 60, 0), tick(300*ms), tick(520*ms), tick(900*ms), up(1, 50, 60, 1000*ms))
	wantTypes(t, gs, LongPress)
	if g := gs[0]; g.X != 50 || g.Y != 60 || g.Time != 520*ms {
		t.Fatalf("long press %+v", g)
	}
}

// A hold that outlasts the hold time is a long press even if no tick came
// in between: what is recognized does not depend on the frame rate.
func TestLongPressWithoutTicks(t *testing.T) {
	gs := play(down(1, 50, 60, 0), up(1, 50, 60, 800*ms))
	wantTypes(t, gs, LongPress)
}

// One finger moving past the slop is a drag: it starts where the finger
// came down, and its steps add up to how far the finger went.
func TestDrag(t *testing.T) {
	gs := play(down(1, 100, 100, 0), move(1, 120, 100, 16*ms), move(1, 150, 130, 32*ms), up(1, 150, 130, 48*ms))
	wantTypes(t, gs, DragStart, Drag, Drag, DragEnd)
	if g := gs[0]; g.X != 100 || g.Y != 100 {
		t.Fatalf("drag starts at %v,%v, want the down position", g.X, g.Y)
	}
	var dx, dy float64
	for _, g := range gs {
		dx, dy = dx+g.DX, dy+g.DY
	}
	if !near(dx, 50) || !near(dy, 30) {
		t.Fatalf("drag steps add up to %v,%v, want 50,30", dx, dy)
	}
	if end := gs[3]; end.X != 150 || end.Y != 130 || end.Canceled {
		t.Fatalf("drag end %+v", end)
	}
}

// A press that looked like a tap and then moves is a drag and no tap, and
// a drag is never a long press however long it lasts.
func TestTapTurnsIntoDrag(t *testing.T) {
	gs := play(down(1, 10, 10, 0), move(1, 13, 12, 30*ms), move(1, 40, 10, 60*ms), tick(900*ms), up(1, 40, 10, 950*ms))
	wantTypes(t, gs, DragStart, Drag, DragEnd)
}

// Two fingers are a pinch: its center is midway between them, and its
// scale is how far apart they are against the step before.
func TestPinch(t *testing.T) {
	gs := play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms),
		move(1, 50, 100, 20*ms),  // 100 apart becomes 150
		move(2, 350, 100, 30*ms), // 150 becomes 300
		up(1, 50, 100, 40*ms), up(2, 350, 100, 50*ms),
	)
	wantTypes(t, gs, PinchStart, Pinch, Pinch, PinchEnd)
	if g := gs[0]; g.X != 150 || g.Y != 100 || g.Scale != 1 {
		t.Fatalf("pinch starts %+v, want center 150,100 and scale 1", g)
	}
	if g := gs[1]; !near(g.Scale, 1.5) || !near(g.X, 125) || !near(g.DX, -25) {
		t.Fatalf("first pinch step %+v", g)
	}
	if g := gs[2]; !near(g.Scale, 2) || !near(g.X, 200) || !near(g.DX, 75) {
		t.Fatalf("second pinch step %+v", g)
	}
}

// A pinch says which way its fingers lie: the line from the first to the
// second, at its start and at each step. A wheel step has none.
func TestPinchLine(t *testing.T) {
	gs := play(
		down(1, 100, 100, 0), down(2, 110, 300, 10*ms), // nearly upright
		move(2, 300, 300, 20*ms),
		up(1, 100, 100, 30*ms), up(2, 300, 300, 40*ms),
	)
	wantTypes(t, gs, PinchStart, Pinch, PinchEnd)
	if g := gs[0]; g.AX != 10 || g.AY != 200 {
		t.Fatalf("pinch starts with line %v,%v, want 10,200", g.AX, g.AY)
	}
	if g := gs[1]; g.AX != 200 || g.AY != 200 {
		t.Fatalf("pinch step has line %v,%v, want 200,200", g.AX, g.AY)
	}
	if g := gs[2]; g.AX != 0 || g.AY != 0 {
		t.Fatalf("pinch end has line %v,%v, want none", g.AX, g.AY)
	}
	if g := New(Config{}).Wheel(5, 5, -100, 0, nil)[0]; g.AX != 0 || g.AY != 0 {
		t.Fatalf("a wheel step has line %v,%v, want none", g.AX, g.AY)
	}
}

// A second finger that arrives after the hold, with no tick in between, is a
// long press and not yet a pinch. The pinch starts once a finger moves past
// the slop.
func TestLongPressThenSecondFingerWithoutTicks(t *testing.T) {
	gs := play(down(1, 50, 60, 0), down(2, 80, 60, 800*ms))
	wantTypes(t, gs, LongPress)
	gs = play(down(1, 50, 60, 0), down(2, 80, 60, 800*ms), move(2, 80, 80, 820*ms))
	wantTypes(t, gs, LongPress, PinchStart, Pinch)
}

// A long press already reported by a tick does not become a pinch until the
// finger that joins it moves past the slop.
func TestSecondFingerAfterLongPressWaitsForSlop(t *testing.T) {
	gs := play(down(1, 50, 60, 0), tick(520*ms), down(2, 80, 60, 540*ms))
	wantTypes(t, gs, LongPress)
	gs = play(down(1, 50, 60, 0), tick(520*ms), down(2, 80, 60, 540*ms), move(2, 80, 80, 560*ms))
	wantTypes(t, gs, LongPress, PinchStart, Pinch)
}

// A second finger arriving in the middle of a drag ends the drag and
// starts a pinch; neither finger's lift is a tap.
func TestSecondFingerMidDrag(t *testing.T) {
	gs := play(
		down(1, 100, 100, 0), move(1, 150, 100, 16*ms),
		down(2, 250, 100, 32*ms), move(2, 350, 100, 48*ms),
		up(2, 350, 100, 64*ms), up(1, 150, 100, 80*ms),
	)
	wantTypes(t, gs, DragStart, Drag, DragEnd, PinchStart, Pinch, PinchEnd)
	if gs[2].Canceled {
		t.Fatal("the drag a second finger ended was reported canceled")
	}
}

// Two, three, or four fingers touching down and lifting within the slop and
// hold time produce a single Tap carrying the finger count and the centroid of
// where the fingers came down, regardless of the order in which they lift.
func TestMultiFingerTapEveryLiftOrder(t *testing.T) {
	var perms func(ids []int, fn func([]int))
	perms = func(ids []int, fn func([]int)) {
		var gen func(k int)
		gen = func(k int) {
			if k == len(ids) {
				cp := make([]int, len(ids))
				copy(cp, ids)
				fn(cp)
				return
			}
			for i := k; i < len(ids); i++ {
				ids[k], ids[i] = ids[i], ids[k]
				gen(k + 1)
				ids[k], ids[i] = ids[i], ids[k]
			}
		}
		gen(0)
	}

	for _, n := range []int{2, 3, 4} {
		ids := make([]int, n)
		var wantX, wantY float64
		for i := range n {
			ids[i] = i + 1
			wantX += float64(100 + i*100)
			wantY += float64(100 + (i%2)*60)
		}
		wantX /= float64(n)
		wantY /= float64(n)

		orders := 0
		perms(ids, func(liftOrder []int) {
			orders++
			var steps []step
			now := time.Duration(0)
			for i := range n {
				x := float64(100 + i*100)
				y := float64(100 + (i%2)*60)
				steps = append(steps, down(i+1, x, y, now))
				now += 6 * ms
			}
			// Small skin roll within TapSlop on every finger.
			for i := range n {
				x := float64(100+i*100) + 3
				y := float64(100+(i%2)*60) - 2
				steps = append(steps, move(i+1, x, y, now))
				now += 4 * ms
			}
			for _, id := range liftOrder {
				idx := id - 1
				x := float64(100+idx*100) + 3
				y := float64(100+(idx%2)*60) - 2
				steps = append(steps, up(id, x, y, now))
				now += 8 * ms
			}

			gs := play(steps...)
			if len(gs) != 1 || gs[0].Type != Tap || gs[0].Fingers != n {
				t.Fatalf("%d-finger tap lift order %v recognized %+v, want one Tap with Fingers=%d", n, liftOrder, gs, n)
			}
			if !near(gs[0].X, wantX) || !near(gs[0].Y, wantY) {
				t.Fatalf("%d-finger tap lift order %v position = %v,%v, want centroid %v,%v", n, liftOrder, gs[0].X, gs[0].Y, wantX, wantY)
			}
		})
		wantOrders := 1
		for k := 2; k <= n; k++ {
			wantOrders *= k
		}
		if orders != wantOrders {
			t.Fatalf("tested %d lift orders for %d fingers, want %d", orders, n, wantOrders)
		}
	}

	// Moving past TapSlop turns a 2-finger chord into a pinch, never a tap.
	wantTypes(t, play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms),
		move(2, 230, 100, 20*ms),
		up(1, 100, 100, 30*ms), up(2, 230, 100, 40*ms),
	), PinchStart, Pinch, PinchEnd)

	// Holding a multi-finger chord past LongPress suppresses the tap; moving
	// afterward still starts a pinch.
	wantTypes(t, play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms), down(3, 300, 100, 15*ms),
		tick(600*ms),
		up(3, 300, 100, 620*ms), up(2, 200, 100, 630*ms), up(1, 100, 100, 640*ms),
	))

	// If one finger of a 2-finger chord lifts and the remaining finger drags
	// past TapSlop, it becomes a drag and not a tap.
	wantTypes(t, play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms),
		up(2, 200, 100, 20*ms),
		move(1, 160, 100, 35*ms), up(1, 160, 100, 50*ms),
	), DragStart, Drag, DragEnd)

	// Canceling any finger in a multi-finger chord cancels the tap.
	wantTypes(t, play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms), down(3, 300, 100, 15*ms),
		cancel(2, 25*ms),
		up(1, 100, 100, 35*ms), up(3, 300, 100, 45*ms),
	))

	// Tapping a second finger repeatedly while holding the first does not
	// invent a multi-finger tap.
	wantTypes(t, play(
		down(1, 100, 100, 0),
		down(2, 200, 100, 10*ms), up(2, 200, 100, 20*ms),
		down(2, 200, 100, 30*ms), up(2, 200, 100, 40*ms),
		up(1, 100, 100, 50*ms),
	))
}

// After a pinch, the finger left on the screen can drag but its lift is
// not a tap.
func TestFingerLeftAfterPinch(t *testing.T) {
	gs := play(
		down(1, 100, 100, 0), down(2, 200, 100, 10*ms), move(2, 250, 100, 15*ms), up(2, 250, 100, 20*ms),
		move(1, 160, 100, 40*ms), up(1, 160, 100, 60*ms),
	)
	wantTypes(t, gs, PinchStart, Pinch, PinchEnd, DragStart, Drag, DragEnd)

	gs = play(down(1, 100, 100, 0), down(2, 200, 100, 10*ms), move(2, 250, 100, 15*ms), up(2, 250, 100, 20*ms), up(1, 100, 100, 30*ms))
	wantTypes(t, gs, PinchStart, Pinch, PinchEnd)
}

// A canceled touch ends what it was part of, marked canceled, and is never
// a tap or a long press.
func TestCancelAtEachStage(t *testing.T) {
	t.Run("before moving", func(t *testing.T) {
		wantTypes(t, play(down(1, 10, 10, 0), cancel(1, 50*ms), tick(900*ms)))
	})
	t.Run("dragging", func(t *testing.T) {
		gs := play(down(1, 10, 10, 0), move(1, 60, 10, 16*ms), cancel(1, 32*ms))
		wantTypes(t, gs, DragStart, Drag, DragEnd)
		if !gs[2].Canceled {
			t.Fatal("a canceled drag's end is not marked canceled")
		}
	})
	t.Run("pinching", func(t *testing.T) {
		gs := play(down(1, 100, 100, 0), down(2, 200, 100, 10*ms), move(2, 300, 100, 20*ms), cancel(2, 30*ms), up(1, 100, 100, 40*ms))
		wantTypes(t, gs, PinchStart, Pinch, PinchEnd)
		if !gs[2].Canceled {
			t.Fatal("a canceled pinch's end is not marked canceled")
		}
	})
	t.Run("after a long press", func(t *testing.T) {
		wantTypes(t, play(down(1, 10, 10, 0), tick(600*ms), cancel(1, 700*ms)), LongPress)
	})
	t.Run("everything at once", func(t *testing.T) {
		r := New(Config{})
		out := playWith(r, down(1, 100, 100, 0), down(2, 200, 100, 10*ms), move(2, 250, 100, 15*ms))
		out = r.Reset(20*ms, out) // The page was hidden.
		out = append(out, playWith(r, up(1, 100, 100, 30*ms), up(2, 250, 100, 40*ms))...)
		wantTypes(t, out, PinchStart, Pinch, PinchEnd)
		if !out[2].Canceled {
			t.Fatal("a reset pinch's end is not marked canceled")
		}

		// Reset while two fingers are still within TapSlop emits nothing and
		// forgets both fingers cleanly.
		r2 := New(Config{})
		out2 := playWith(r2, down(1, 100, 100, 0), down(2, 200, 100, 10*ms))
		out2 = r2.Reset(20*ms, out2)
		out2 = append(out2, playWith(r2, up(1, 100, 100, 30*ms), up(2, 200, 100, 40*ms))...)
		wantTypes(t, out2)
	})
}

// The mouse makes the same gestures: a click is a tap, a held click a long
// press, a press and move a drag, and a wheel step a pinch about the
// cursor, so an app has one input path on a desk and on a phone.
func TestMouse(t *testing.T) {
	gs := play(mouse(down(0, 30, 40, 0)), mouse(up(0, 30, 40, 80*ms)))
	wantTypes(t, gs, Tap)
	if gs[0].Kind != Mouse {
		t.Fatalf("a click's tap has kind %v", gs[0].Kind)
	}
	wantTypes(t, play(mouse(down(0, 30, 40, 0)), tick(600*ms), mouse(up(0, 30, 40, 700*ms))), LongPress)
	wantTypes(t, play(mouse(down(0, 30, 40, 0)), mouse(move(0, 90, 40, 16*ms)), mouse(up(0, 90, 40, 32*ms))), DragStart, Drag, DragEnd)

	// Hovering, with no button down, is nothing.
	wantTypes(t, play(mouse(move(0, 30, 40, 0)), mouse(move(0, 90, 40, 16*ms))))

	in := play(step{wheel: true, delta: -100, p: Pointer{X: 300, Y: 200, Time: 5 * ms}})
	wantTypes(t, in, Pinch)
	if g := in[0]; g.X != 300 || g.Y != 200 || g.Kind != Mouse || !(g.Scale > 1) {
		t.Fatalf("wheel toward the screen %+v, want a pinch about the cursor that grows", g)
	}
	out := play(step{wheel: true, delta: 100, p: Pointer{X: 300, Y: 200}})
	if !near(in[0].Scale*out[0].Scale, 1) {
		t.Fatalf("wheel steps there and back scale by %v and %v, want inverses", in[0].Scale, out[0].Scale)
	}
}

// The thresholds are the caller's, in CSS pixels and time; zero means the
// default.
func TestThresholds(t *testing.T) {
	wide := New(Config{TapSlop: 40, LongPress: 2 * time.Second})
	wantTypes(t, playWith(wide, down(1, 0, 0, 0), move(1, 30, 0, 100*ms), up(1, 30, 0, 900*ms)), Tap)

	tight := New(Config{TapSlop: 2, LongPress: 100 * ms})
	wantTypes(t, playWith(tight, down(1, 0, 0, 0), move(1, 5, 0, 10*ms), up(1, 5, 0, 20*ms)), DragStart, Drag, DragEnd)
	wantTypes(t, playWith(tight, down(1, 0, 0, 100*ms), tick(250*ms), up(1, 0, 0, 300*ms)), LongPress)

	def := New(Config{}).Config()
	if def.TapSlop != 10 || def.LongPress != 500*ms || def.WheelStep != 100 || def.WheelScale != 1.1 {
		t.Fatalf("defaults %+v", def)
	}
}

// Input that makes no sense is ignored and never panics: a move or lift of
// a pointer that never came down, a pointer that comes down twice, more
// fingers than are tracked, and positions that are not numbers.
func TestNonsenseIsIgnored(t *testing.T) {
	wantTypes(t, play(move(7, 1, 1, 0), up(7, 1, 1, 10*ms), cancel(9, 20*ms)))

	nan := math.NaN()
	wantTypes(t, play(down(1, nan, 0, 0), up(1, 0, 0, 10*ms)))
	wantTypes(t, play(down(1, 0, 0, 0), move(1, math.Inf(1), 0, 10*ms), up(1, 0, 0, 20*ms)), Tap)
	wantTypes(t, play(step{wheel: true, delta: nan}, step{wheel: true, delta: 0}))

	// A third finger joins a pinch without disturbing it.
	gs := play(down(1, 100, 100, 0), down(2, 200, 100, 10*ms), down(3, 500, 500, 20*ms), move(3, 600, 600, 30*ms), up(3, 600, 600, 40*ms), move(2, 300, 100, 50*ms))
	wantTypes(t, gs, PinchStart, Pinch)
	if !near(gs[1].Scale, 2) {
		t.Fatalf("pinch with a third finger passing through scaled by %v, want 2", gs[1].Scale)
	}

	var steps []step
	for id := range 40 {
		steps = append(steps, down(id, float64(id), 0, 0))
	}
	for id := range 40 {
		steps = append(steps, up(id, float64(id), 0, 10*ms))
	}
	play(steps...)
}

// Recognizing allocates nothing when the caller reuses its slice: in a
// browser the garbage collector runs on the frame's own thread.
func TestRecognizingDoesNotAllocate(t *testing.T) {
	r := New(Config{})
	out := make([]Gesture, 0, 16)
	stream := []step{
		down(1, 100, 100, 0), move(1, 150, 100, 16*ms), down(2, 250, 100, 32*ms),
		move(2, 350, 100, 48*ms), up(2, 350, 100, 64*ms), up(1, 150, 100, 80*ms),
		down(1, 10, 10, 100*ms), tick(700 * ms), up(1, 10, 10, 800*ms),
	}
	allocs := testing.AllocsPerRun(100, func() {
		out = out[:0]
		for _, s := range stream {
			if s.tick {
				out = r.Advance(s.p.Time, out)
			} else {
				out = r.Pointer(s.p, out)
			}
		}
		out = r.Wheel(1, 2, 100, 0, out)
	})
	if allocs != 0 {
		t.Fatalf("recognizing allocated %v times a run", allocs)
	}
}
