// Copyright (c) 2026 Neomantra Corp.

package nt3dgesture

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

// FuzzRecognizer feeds a recognizer whatever events the bytes spell and
// holds what any stream must: it never panics; a drag or pinch is started
// before it moves or ends, and only one is under way at a time; every
// position is a number and every scale a positive one; and time never runs
// backwards in what is reported.
//
// Each event is seven bytes: what it is, the pointer's ID, x and y as
// signed 16-bit numbers (one value of each is NaN, one infinity), and the
// time step.
func FuzzRecognizer(f *testing.F) {
	f.Add([]byte{0, 1, 0, 100, 0, 100, 5, 2, 1, 0, 104, 0, 100, 5})                              // A tap.
	f.Add([]byte{0, 1, 0, 100, 0, 100, 5, 1, 1, 0, 200, 0, 100, 5, 0, 2, 1, 0, 0, 100, 5, 3, 1}) // A drag, a second finger, a cancel.
	f.Add([]byte{0, 1, 0, 10, 0, 10, 5, 4, 0, 0, 0, 0, 0, 255, 5, 0, 0, 100, 0, 0, 9})           // A long press, a wheel step.
	f.Fuzz(func(t *testing.T, data []byte) {
		r := New(Config{TapSlop: float64(len(data) % 30), LongPress: time.Duration(len(data)%7) * 100 * time.Millisecond})
		var (
			now      time.Duration
			out      []Gesture
			drag     bool
			pinch    bool
			lastTime time.Duration
		)
		coord := func(b []byte) float64 {
			switch v := int16(binary.BigEndian.Uint16(b)); v {
			case math.MinInt16:
				return math.NaN()
			case math.MaxInt16:
				return math.Inf(1)
			default:
				return float64(v)
			}
		}
		for ; len(data) >= 7; data = data[7:] {
			now += time.Duration(data[6]) * 4 * time.Millisecond
			x, y := coord(data[2:]), coord(data[4:])
			out = out[:0]
			switch op := data[0] % 7; op {
			case 0, 1, 2, 3:
				out = r.Pointer(Pointer{ID: int(data[1] % 12), Kind: Kind(data[1] >> 6), Phase: Phase(op), X: x, Y: y, Time: now}, out)
			case 4:
				out = r.Advance(now, out)
			case 5:
				out = r.Wheel(x, y, y, now, out)
			case 6:
				out = r.Reset(now, out)
			}
			for _, g := range out {
				if math.IsNaN(g.X+g.Y+g.DX+g.DY) || math.IsInf(g.X+g.Y+g.DX+g.DY, 0) {
					t.Fatalf("%+v: a position is not a number", g)
				}
				if !(g.Scale > 0) || math.IsInf(g.Scale, 0) {
					t.Fatalf("%+v: scale is not a positive number", g)
				}
				if g.Time < lastTime {
					t.Fatalf("%+v: time ran backwards from %v", g, lastTime)
				}
				lastTime = g.Time
				switch g.Type {
				case Tap:
					if drag || pinch {
						t.Fatalf("%+v during a drag or pinch", g)
					}
					if g.Fingers < 1 || g.Fingers > maxPointers {
						t.Fatalf("%+v: invalid tap finger count", g)
					}
				case LongPress:
					if drag || pinch {
						t.Fatalf("%+v during a drag or pinch", g)
					}
					if g.Fingers != 1 {
						t.Fatalf("%+v: long press finger count != 1", g)
					}
				case DragStart:
					if drag || pinch {
						t.Fatalf("%+v: a drag started during a drag or pinch", g)
					}
					if g.Fingers != 1 {
						t.Fatalf("%+v: drag start finger count != 1", g)
					}
					drag = true
				case Drag, DragEnd:
					if !drag {
						t.Fatalf("%+v without a DragStart", g)
					}
					if g.Fingers != 1 {
						t.Fatalf("%+v: drag finger count != 1", g)
					}
					drag = g.Type == Drag
				case PinchStart:
					if drag || pinch {
						t.Fatalf("%+v: a pinch started during a drag or pinch", g)
					}
					if g.Fingers != 2 {
						t.Fatalf("%+v: pinch start finger count != 2", g)
					}
					pinch = true
				case Pinch:
					if !pinch && g.Kind != Mouse {
						t.Fatalf("%+v without a PinchStart", g)
					}
					if g.Fingers != 2 && !(g.Kind == Mouse && g.Fingers == 0) {
						t.Fatalf("%+v: invalid pinch finger count", g)
					}
				case PinchEnd:
					if !pinch {
						t.Fatalf("%+v without a PinchStart", g)
					}
					if g.Fingers != 2 {
						t.Fatalf("%+v: pinch end finger count != 2", g)
					}
					pinch = false
				default:
					t.Fatalf("%+v: no such gesture", g)
				}
			}
		}
	})
}
