// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"math"
	"sync"
	"time"
)

type iosEventKind uint8

const (
	iosEvTouch iosEventKind = iota + 1
	iosEvWheel
	iosEvKey
	iosEvHidden
	iosEvShown
	iosEvDeactivated
	iosEvActivated
	iosEvLost
	iosEvGPUError
)

type iosEvent struct {
	kind    iosEventKind
	rawID   uint64
	rawKind int32
	phase   int32
	primary bool
	usage   uint32
	mods    uint32
	down    bool
	repeat  bool
	x, y    float64
	delta   float64
	at      time.Duration
	text    string
}

// iosBridgeState coordinates UIKit's main thread (CAMetalLayer attachment,
// layout, input, scene lifecycle, display-link ticks, and failure banner
// polling) with the Go goroutine running main() and Run.
type iosBridgeState struct {
	mu      sync.Mutex
	cond    *sync.Cond
	started bool

	layerAttached bool
	layer         uintptr
	viewport      Viewport
	insets        Insets
	backgrounded  bool

	runID         uint64
	hostActive    bool
	hostReady     bool
	framePending  bool
	lastFrameDrew bool
	frameAt       time.Duration
	hiddenDone    bool

	events          []iosEvent
	title           string
	failure         string
	failureSeq      uint64
	failureFromHost bool
}

func newIOSBridge() *iosBridgeState {
	b := &iosBridgeState{events: make([]iosEvent, 0, 64)}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func iosSeconds(sec float64) time.Duration {
	if math.IsNaN(sec) || sec < 0 || sec > 1e9 {
		return 0
	}
	return time.Duration(sec * float64(time.Second))
}

func (b *iosBridgeState) claimStart() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.started {
		return false
	}
	b.started = true
	return true
}

func (b *iosBridgeState) attachLayer(layer uintptr, cssW, cssH, ratio, top, right, bottom, left float64) {
	b.mu.Lock()
	b.layer = layer
	b.viewport = Viewport{Width: cssW, Height: cssH, PixelRatio: ratio}
	b.insets = Insets{Top: top, Right: right, Bottom: bottom, Left: left}
	b.layerAttached = layer != 0
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) updateLayout(cssW, cssH, ratio, top, right, bottom, left float64) {
	b.mu.Lock()
	b.viewport = Viewport{Width: cssW, Height: cssH, PixelRatio: ratio}
	b.insets = Insets{Top: top, Right: right, Bottom: bottom, Left: left}
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) enqueueInput(ev iosEvent) {
	b.mu.Lock()
	if b.hostReady {
		b.events = append(b.events, ev)
		b.cond.Broadcast()
	}
	b.mu.Unlock()
}

func (b *iosBridgeState) enqueueDeviceEvent(runID uint64, kind iosEventKind, text string) {
	b.mu.Lock()
	if b.hostActive && b.runID == runID {
		b.events = append(b.events, iosEvent{kind: kind, text: text})
		b.cond.Broadcast()
	}
	b.mu.Unlock()
}

func (b *iosBridgeState) lifecycle(hidden bool, timestampSeconds float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.backgrounded = hidden
	if !b.hostReady {
		return
	}
	if hidden {
		b.hiddenDone = false
		b.events = append(b.events, iosEvent{
			kind: iosEvHidden,
			at:   iosSeconds(timestampSeconds),
		})
		b.cond.Broadcast()
		for b.hostReady && !b.hiddenDone {
			b.cond.Wait()
		}
		return
	}
	b.events = append(b.events, iosEvent{kind: iosEvShown})
	b.cond.Broadcast()
}

func (b *iosBridgeState) setActive(active bool, timestampSeconds float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hostReady {
		return
	}
	if !active {
		for b.framePending && b.hostReady {
			b.cond.Wait()
		}
		if !b.hostReady {
			return
		}
		b.events = append(b.events, iosEvent{
			kind: iosEvDeactivated,
			at:   iosSeconds(timestampSeconds),
		})
		if !b.backgrounded {
			b.framePending = true
			b.lastFrameDrew = false
			b.frameAt = iosSeconds(timestampSeconds)
		}
		b.cond.Broadcast()
		for b.framePending && b.hostReady {
			b.cond.Wait()
		}
		return
	}
	b.events = append(b.events, iosEvent{kind: iosEvActivated})
	b.cond.Broadcast()
}

func (b *iosBridgeState) tick(timestampSeconds float64) int32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hostReady {
		if !b.hostActive && b.failure != "" {
			return -1
		}
		return 0
	}
	b.framePending = true
	b.lastFrameDrew = false
	b.frameAt = iosSeconds(timestampSeconds)
	b.cond.Broadcast()
	for b.framePending && b.hostReady {
		b.cond.Wait()
	}
	if b.lastFrameDrew {
		return 1
	}
	if !b.hostReady {
		return -1
	}
	return 1
}

func (b *iosBridgeState) beginRun(title string) uint64 {
	b.mu.Lock()
	b.runID++
	id := b.runID
	b.hostActive = true
	b.hostReady = false
	b.framePending = false
	b.events = b.events[:0]
	if title != "" {
		b.title = title
	}
	b.mu.Unlock()
	return id
}

func (b *iosBridgeState) waitForLayer(stop *bool) uintptr {
	b.mu.Lock()
	defer b.mu.Unlock()
	for !b.layerAttached && (stop == nil || !*stop) {
		b.cond.Wait()
	}
	return b.layer
}

func (b *iosBridgeState) markReady() (backgrounded bool) {
	b.mu.Lock()
	b.hostReady = true
	if b.failureFromHost && b.failure != "" {
		b.failure = ""
		b.failureFromHost = false
		b.failureSeq++
	}
	bg := b.backgrounded
	b.cond.Broadcast()
	b.mu.Unlock()
	return bg
}

func (b *iosBridgeState) isReady() bool {
	b.mu.Lock()
	ready := b.hostReady
	b.mu.Unlock()
	return ready
}

func (b *iosBridgeState) nextBatch(dst []iosEvent, stop *bool) (events []iosEvent, doFrame bool, frameAt time.Duration, vp Viewport, ins Insets, ok bool) {
	b.mu.Lock()
	for (stop == nil || !*stop) && len(b.events) == 0 && !b.framePending {
		b.cond.Wait()
	}
	if stop != nil && *stop {
		b.mu.Unlock()
		return dst[:0], false, 0, Viewport{}, Insets{}, false
	}
	events = append(dst[:0], b.events...)
	b.events = b.events[:0]
	doFrame = b.framePending
	frameAt = b.frameAt
	vp = b.viewport
	ins = b.insets
	b.mu.Unlock()
	return events, doFrame, frameAt, vp, ins, true
}

func (b *iosBridgeState) finishFrame(drew bool) {
	b.mu.Lock()
	b.framePending = false
	b.lastFrameDrew = drew
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) markHiddenDone() {
	b.mu.Lock()
	b.hiddenDone = true
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) endRun() {
	b.mu.Lock()
	b.hostActive = false
	b.hostReady = false
	b.framePending = false
	b.hiddenDone = true
	b.events = b.events[:0]
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) recordFailure(text string, fromHost bool) {
	if text == "" {
		return
	}
	b.mu.Lock()
	b.failure = text
	b.failureFromHost = fromHost
	b.failureSeq++
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *iosBridgeState) currentFailureSeq() uint64 {
	b.mu.Lock()
	seq := b.failureSeq
	b.mu.Unlock()
	return seq
}

func (b *iosBridgeState) currentFailure() string {
	b.mu.Lock()
	msg := b.failure
	b.mu.Unlock()
	return msg
}

func (b *iosBridgeState) setTitle(title string) {
	b.mu.Lock()
	b.title = title
	b.mu.Unlock()
}
