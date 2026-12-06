// Copyright (c) 2026 Neomantra Corp.

// Package nt3dgesture recognizes gestures in pointer events: one- and
// multi-finger taps, a long press, a one-finger drag, and a two-finger pinch
// with its center and scale. It imports nothing of a browser or a window, so
// whatever delivers pointer events can drive it, and the mouse makes the same
// gestures as a finger: a click is a tap, a held click a long press, a wheel
// step a pinch.
//
// Feed a Recognizer every pointer event, every wheel step, and the time once
// a frame; each call appends what it recognized to the slice it is given.
// Positions and thresholds are in CSS pixels (points, on a native window).
//
//	r := nt3dgesture.New(nt3dgesture.Config{})
//	gestures = r.Pointer(event, gestures[:0])
//	gestures = r.Advance(now, gestures) // once a frame: long presses
//
// A Recognizer belongs to one goroutine and allocates nothing after New.
package nt3dgesture

import (
	"math"
	"time"
)

// Kind is what a pointer is.
type Kind uint8

const (
	Touch Kind = iota // A finger.
	Mouse             // A mouse or trackpad cursor.
	Pen               // A stylus.
)

// Phase is what a pointer did.
type Phase uint8

const (
	Down   Phase = iota // It touched, or its button went down.
	Move                // It moved while down.
	Up                  // It lifted.
	Cancel              // The system took it away: it is gone, and was not lifted on purpose.
)

// Pointer is one pointer event. ID tells pointers that are down together
// apart, and is the same from a pointer's Down to its Up or Cancel. Time is
// on any clock that does not run backwards, and is the clock of Advance.
type Pointer struct {
	ID    int
	Kind  Kind
	Phase Phase
	X, Y  float64
	Time  time.Duration
}

// Type is which gesture, and for a drag or pinch which part of it.
type Type uint8

const (
	// Tap is a press and lift of one or more pointers that stayed within the
	// slop and was shorter than a long press, reported when the last pointer
	// lifts, at the centroid of where the pointers came down, with Fingers
	// set to how many pointers took part.
	Tap Type = iota + 1
	// LongPress is a one-pointer press held within the slop for the hold
	// time. The lift that follows is not a tap.
	LongPress
	// DragStart, Drag, and DragEnd are one pointer moving past the slop:
	// the start is where it came down, each Drag carries the movement since
	// the event before, and the end is where it lifted.
	DragStart
	Drag
	DragEnd
	// PinchStart, Pinch, and PinchEnd are two pointers down together once a
	// pointer moves past the slop (or joins a drag under way). Each Pinch
	// carries the center between them, its movement, and Scale, how far apart
	// they are against the event before. A wheel step is a whole pinch in one
	// Pinch event, with no start or end and Fingers == 0.
	PinchStart
	Pinch
	PinchEnd
)

// Gesture is one recognized event.
type Gesture struct {
	Type Type
	Kind Kind // Of the pointer; of a multi-finger tap's or pinch's first pointer.
	// Fingers is how many pointers made the gesture: 1 for a single tap, long
	// press or drag, 2 or more for a multi-finger tap, 2 for a two-pointer
	// pinch, and 0 for a wheel step.
	Fingers int
	// X, Y is the position: a tap's centroid or long press's position, a
	// drag's pointer, a pinch's center.
	X, Y float64
	// DX, DY is how far the position moved since the gesture's event
	// before; zero for a tap, a long press, a start and an end.
	DX, DY float64
	// Scale is a Pinch's growth since the event before, above 1 as the
	// pointers part; 1 for everything else.
	Scale float64
	// AX, AY is the line from a pinch's first pointer to its second, in CSS
	// pixels, on a PinchStart and each Pinch of two pointers: which way the
	// fingers lie. Zero for everything else, a wheel step among them.
	AX, AY float64
	Time   time.Duration
	// Canceled marks a DragEnd or PinchEnd whose pointer was taken away
	// (Cancel, Reset), not lifted: undo what the gesture did, if it can be.
	Canceled bool
}

// Config holds the thresholds. A zero field means its default.
type Config struct {
	// TapSlop is how far, in CSS pixels, a pointer may move from where it
	// came down and still tap or long-press; past it, it drags. Default 10.
	TapSlop float64
	// LongPress is how long a pointer is held for a long press. Default
	// 500 ms.
	LongPress time.Duration
	// WheelStep is the wheel delta of one step, and WheelScale the scale of
	// one step toward the screen (a negative delta); a step away scales by
	// its inverse. Defaults 100 and 1.1.
	WheelStep, WheelScale float64
}

func (c Config) withDefaults() Config {
	if !(c.TapSlop > 0) || math.IsInf(c.TapSlop, 0) {
		c.TapSlop = 10
	}
	if c.LongPress <= 0 {
		c.LongPress = 500 * time.Millisecond
	}
	if !(c.WheelStep > 0) || math.IsInf(c.WheelStep, 0) {
		c.WheelStep = 100
	}
	if !(c.WheelScale > 0) || math.IsInf(c.WheelScale, 0) || c.WheelScale == 1 {
		c.WheelScale = 1.1
	}
	return c
}

// maxPointers is how many pointers are followed at once; more are ignored.
const maxPointers = 8

type pointer struct {
	down           bool
	id             int
	kind           Kind
	x, y           float64
	startX, startY float64
}

type mode uint8

const (
	idle     mode = iota // No pointer the recognizer is following a gesture of.
	pending              // One or more pointers down, within the slop: a tap, a long press, a drag, or a pinch to come.
	dragging             // One pointer, past the slop.
	pinching             // Two pointers, past the slop.
)

// Recognizer turns pointer events into gestures. Make one with New.
type Recognizer struct {
	cfg      Config
	pointers [maxPointers]pointer
	mode     mode
	now      time.Duration
	// Pending chord state: where pointers came down, when the chord started,
	// how many simultaneous pointers joined before any lifted, and whether a
	// tap or single-pointer long press is still eligible.
	primary        int
	startX, startY float64
	downTime       time.Duration
	tapOK, longOK  bool
	peakFingers    int
	sumStartX      float64
	sumStartY      float64
	firstKind      Kind
	liftedInChord  bool
	pinchJoinSaved bool
	joinA, joinB   int
	joinAX, joinAY float64
	joinBX, joinBY float64
	// The pinch's pointers, and its center and spread at the event before.
	a, b           int
	centerX        float64
	centerY        float64
	spread         float64
	lastX, lastY   float64 // The drag's position at the event before.
	lastKind       Kind
	wheelStepScale float64 // ln(WheelScale) / WheelStep.
}

// New makes a recognizer with cfg's thresholds.
func New(cfg Config) *Recognizer {
	cfg = cfg.withDefaults()
	return &Recognizer{cfg: cfg, wheelStepScale: math.Log(cfg.WheelScale) / cfg.WheelStep}
}

// Config reports the thresholds in use, defaults filled in.
func (r *Recognizer) Config() Config { return r.cfg }

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func (r *Recognizer) clock(t time.Duration) time.Duration {
	if t > r.now {
		r.now = t
	}
	return r.now
}

func (r *Recognizer) find(id int) int {
	for i := range r.pointers {
		if r.pointers[i].down && r.pointers[i].id == id {
			return i
		}
	}
	return -1
}

// Pointer takes one pointer event and appends what it recognized to out.
// An event that makes no sense (a pointer that never came down, a position
// that is not a number, a ninth finger) is ignored.
func (r *Recognizer) Pointer(p Pointer, out []Gesture) []Gesture {
	now := r.clock(p.Time)
	i := r.find(p.ID)
	switch p.Phase {
	case Down:
		if !finite(p.X, p.Y) {
			return out
		}
		if i >= 0 { // Down twice: its position is news, nothing more.
			return r.moved(i, p.X, p.Y, now, out)
		}
		for i = range r.pointers {
			if !r.pointers[i].down {
				r.pointers[i] = pointer{down: true, id: p.ID, kind: p.Kind, x: p.X, y: p.Y, startX: p.X, startY: p.Y}
				return r.added(i, now, out)
			}
		}
	case Move:
		if i >= 0 && finite(p.X, p.Y) {
			return r.moved(i, p.X, p.Y, now, out)
		}
	case Up:
		if i >= 0 {
			if finite(p.X, p.Y) {
				out = r.moved(i, p.X, p.Y, now, out)
			}
			return r.removed(i, false, now, out)
		}
	case Cancel:
		if i >= 0 {
			return r.removed(i, true, now, out)
		}
	}
	return out
}

func (r *Recognizer) activePointers() (first, second, count int) {
	first, second = -1, -1
	for i := range r.pointers {
		if r.pointers[i].down {
			count++
			if first < 0 {
				first = i
			} else if second < 0 {
				second = i
			}
		}
	}
	return first, second, count
}

// added follows a pointer that just came down.
func (r *Recognizer) added(i int, now time.Duration, out []Gesture) []Gesture {
	switch r.mode {
	case idle:
		r.follow(i, now, true)
	case pending:
		if !r.tapOK {
			// A long press was already reported. A finger that joins it
			// waits for the slop before a pinch, as one that arrives in the
			// same frame as the hold elapsing does.
			r.rememberPinchJoin(i)
			return out
		}
		if r.liftedInChord || now-r.downTime >= r.cfg.LongPress {
			// The hold already elapsed with one finger: that is a long press
			// even when the second finger is in this same batch of events.
			if !r.liftedInChord && r.longOK && r.peakFingers == 1 && now-r.downTime >= r.cfg.LongPress {
				out = append(out, Gesture{Type: LongPress, Kind: r.pointers[r.primary].kind, Fingers: 1, X: r.startX, Y: r.startY, Scale: 1, Time: now})
			}
			r.tapOK, r.longOK = false, false
		} else {
			r.longOK = false
			r.peakFingers++
			r.sumStartX += r.pointers[i].x
			r.sumStartY += r.pointers[i].y
		}
		r.rememberPinchJoin(i)
	case dragging:
		out = append(out, Gesture{Type: DragEnd, Kind: r.lastKind, Fingers: 1, X: r.lastX, Y: r.lastY, Scale: 1, Time: now})
		return r.startPinch(r.primary, i, now, out)
	}
	// While pinching, a third pointer is followed, and takes no part until
	// one of the two leaves.
	return out
}

// rememberPinchJoin notes where the two pointers were when the second
// arrived, so a later move past the slop can start the pinch from there.
func (r *Recognizer) rememberPinchJoin(i int) {
	if r.pinchJoinSaved {
		return
	}
	first, second, _ := r.activePointers()
	if second < 0 {
		return
	}
	a, b := first, second
	if r.pointers[r.primary].down && a != r.primary {
		a, b = r.primary, i
	} else if r.pointers[r.primary].down {
		b = i
	}
	r.pinchJoinSaved = true
	r.joinA, r.joinB = a, b
	r.joinAX, r.joinAY = r.pointers[a].x, r.pointers[a].y
	r.joinBX, r.joinBY = r.pointers[b].x, r.pointers[b].y
}

// follow makes pointer i the one a tap, long press or drag may come from.
// fresh is whether it just came down, and so may tap or long-press.
func (r *Recognizer) follow(i int, now time.Duration, fresh bool) {
	p := &r.pointers[i]
	p.startX, p.startY = p.x, p.y
	r.mode, r.primary = pending, i
	r.startX, r.startY, r.downTime = p.x, p.y, now
	r.tapOK, r.longOK = fresh, fresh
	r.peakFingers = 1
	r.sumStartX, r.sumStartY = p.x, p.y
	r.firstKind = p.kind
	r.liftedInChord = false
	r.pinchJoinSaved = false
}

func (r *Recognizer) startPinch(a, b int, now time.Duration, out []Gesture) []Gesture {
	r.mode, r.a, r.b = pinching, a, b
	r.centerX, r.centerY, r.spread = r.pinchShape()
	ax, ay := r.pinchLine()
	return append(out, Gesture{Type: PinchStart, Kind: r.pointers[a].kind, Fingers: 2, X: r.centerX, Y: r.centerY, Scale: 1, AX: ax, AY: ay, Time: now})
}

// pinchShape is the pinch's center and how far apart its pointers are,
// never less than a pixel, so a scale is always a positive number.
func (r *Recognizer) pinchShape() (cx, cy, spread float64) {
	a, b := &r.pointers[r.a], &r.pointers[r.b]
	return (a.x + b.x) / 2, (a.y + b.y) / 2, math.Max(math.Hypot(b.x-a.x, b.y-a.y), 1)
}

// pinchLine is the line from the pinch's first pointer to its second.
func (r *Recognizer) pinchLine() (ax, ay float64) {
	a, b := &r.pointers[r.a], &r.pointers[r.b]
	return b.x - a.x, b.y - a.y
}

func (r *Recognizer) emitPinchMove(i int, now time.Duration, out []Gesture) []Gesture {
	if i != r.a && i != r.b {
		return out
	}
	cx, cy, spread := r.pinchShape()
	if cx == r.centerX && cy == r.centerY && spread == r.spread {
		return out
	}
	ax, ay := r.pinchLine()
	out = append(out, Gesture{Type: Pinch, Kind: r.pointers[r.a].kind, Fingers: 2, X: cx, Y: cy, DX: cx - r.centerX, DY: cy - r.centerY, Scale: spread / r.spread, AX: ax, AY: ay, Time: now})
	r.centerX, r.centerY, r.spread = cx, cy, spread
	return out
}

// moved takes pointer i's new position.
func (r *Recognizer) moved(i int, x, y float64, now time.Duration, out []Gesture) []Gesture {
	p := &r.pointers[i]
	p.x, p.y = x, y
	switch r.mode {
	case pending:
		if math.Hypot(x-p.startX, y-p.startY) <= r.cfg.TapSlop {
			return out
		}
		r.tapOK, r.longOK = false, false
		first, second, count := r.activePointers()
		if count >= 2 {
			if r.pinchJoinSaved && r.pointers[r.joinA].down && r.pointers[r.joinB].down {
				a, b := r.joinA, r.joinB
				r.mode, r.a, r.b = pinching, a, b
				r.centerX = (r.joinAX + r.joinBX) / 2
				r.centerY = (r.joinAY + r.joinBY) / 2
				r.spread = math.Max(math.Hypot(r.joinBX-r.joinAX, r.joinBY-r.joinAY), 1)
				ax, ay := r.joinBX-r.joinAX, r.joinBY-r.joinAY
				out = append(out, Gesture{Type: PinchStart, Kind: r.pointers[a].kind, Fingers: 2, X: r.centerX, Y: r.centerY, Scale: 1, AX: ax, AY: ay, Time: now})
			} else {
				out = r.startPinch(first, second, now, out)
			}
			return r.emitPinchMove(i, now, out)
		}
		r.primary = i
		r.mode, r.lastKind = dragging, p.kind
		r.lastX, r.lastY = p.startX, p.startY
		out = append(out, Gesture{Type: DragStart, Kind: p.kind, Fingers: 1, X: p.startX, Y: p.startY, Scale: 1, Time: now})
		fallthrough
	case dragging:
		if i != r.primary || (x == r.lastX && y == r.lastY) {
			return out
		}
		out = append(out, Gesture{Type: Drag, Kind: p.kind, Fingers: 1, X: x, Y: y, DX: x - r.lastX, DY: y - r.lastY, Scale: 1, Time: now})
		r.lastX, r.lastY = x, y
	case pinching:
		return r.emitPinchMove(i, now, out)
	}
	return out
}

// removed takes pointer i away: lifted, or canceled.
func (r *Recognizer) removed(i int, canceled bool, now time.Duration, out []Gesture) []Gesture {
	p := r.pointers[i]
	r.pointers[i].down = false
	switch r.mode {
	case pending:
		first, _, count := r.activePointers()
		if canceled {
			r.tapOK, r.longOK = false, false
			if count == 0 {
				r.mode = idle
			} else if count == 1 {
				r.primary = first
			}
			return out
		}
		if count > 0 {
			r.liftedInChord = true
			if count == 1 {
				r.primary = first
			}
			return out
		}
		r.mode = idle
		if !r.tapOK {
			return out
		}
		if r.peakFingers == 1 {
			t := Tap
			if r.longOK && now-r.downTime >= r.cfg.LongPress {
				t = LongPress // Held long enough, and no tick said so first.
			}
			return append(out, Gesture{Type: t, Kind: r.firstKind, Fingers: 1, X: r.startX, Y: r.startY, Scale: 1, Time: now})
		}
		if now-r.downTime >= r.cfg.LongPress {
			return out
		}
		n := float64(r.peakFingers)
		return append(out, Gesture{Type: Tap, Kind: r.firstKind, Fingers: r.peakFingers, X: r.sumStartX / n, Y: r.sumStartY / n, Scale: 1, Time: now})
	case dragging:
		if i != r.primary {
			return out
		}
		r.mode = idle
		return append(out, Gesture{Type: DragEnd, Kind: p.kind, Fingers: 1, X: r.lastX, Y: r.lastY, Scale: 1, Time: now, Canceled: canceled})
	case pinching:
		if i != r.a && i != r.b {
			return out
		}
		out = append(out, Gesture{Type: PinchEnd, Kind: r.pointers[r.a].kind, Fingers: 2, X: r.centerX, Y: r.centerY, Scale: 1, Time: now, Canceled: canceled})
		r.mode = idle
		// Whoever is still down carries on: two as a new pinch, one as a
		// pointer that may drag but not tap.
		first, second, _ := r.activePointers()
		switch {
		case second >= 0:
			return r.startPinch(first, second, now, out)
		case first >= 0:
			r.follow(first, now, false)
		}
	}
	return out
}

// Advance tells the recognizer the time, once a frame: a pointer held past
// the hold time is a long press, which no pointer event would report.
func (r *Recognizer) Advance(now time.Duration, out []Gesture) []Gesture {
	now = r.clock(now)
	if r.mode == pending && now-r.downTime >= r.cfg.LongPress {
		if r.peakFingers == 1 && r.longOK {
			r.tapOK, r.longOK = false, false
			out = append(out, Gesture{Type: LongPress, Kind: r.pointers[r.primary].kind, Fingers: 1, X: r.startX, Y: r.startY, Scale: 1, Time: now})
		} else {
			r.tapOK, r.longOK = false, false
		}
	}
	return out
}

// Wheel takes one wheel step at x, y: a pinch about that point, growing for
// a negative delta (toward the screen) and shrinking for a positive one.
func (r *Recognizer) Wheel(x, y, delta float64, t time.Duration, out []Gesture) []Gesture {
	now := r.clock(t)
	if !finite(x, y, delta) || delta == 0 {
		return out
	}
	scale := math.Exp(-delta * r.wheelStepScale)
	if !(scale > 0) || math.IsInf(scale, 0) {
		return out
	}
	return append(out, Gesture{Type: Pinch, Kind: Mouse, X: x, Y: y, Scale: scale, Time: now})
}

// Reset forgets every pointer, ending a drag or pinch under way as
// canceled: for when pointers can no longer be trusted to report their
// lift, as when the page is hidden or the window loses focus.
func (r *Recognizer) Reset(t time.Duration, out []Gesture) []Gesture {
	now := r.clock(t)
	switch r.mode {
	case dragging:
		out = append(out, Gesture{Type: DragEnd, Kind: r.lastKind, Fingers: 1, X: r.lastX, Y: r.lastY, Scale: 1, Time: now, Canceled: true})
	case pinching:
		out = append(out, Gesture{Type: PinchEnd, Kind: r.pointers[r.a].kind, Fingers: 2, X: r.centerX, Y: r.centerY, Scale: 1, Time: now, Canceled: true})
	}
	r.mode = idle
	for i := range r.pointers {
		r.pointers[i].down = false
	}
	return out
}
