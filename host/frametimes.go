// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"slices"
	"time"
)

// MeterFrames is how many frames a Meter's figures cover: the last four
// seconds at 60 frames a second.
const MeterFrames = 240

// FrameTimes are figures over the last frames: how long each took to
// arrive after the one before.
type FrameTimes struct {
	Frames             int // How many frames the figures cover, at most MeterFrames.
	Median, P95, Worst time.Duration
	// Period is the time between frames when none is late: the display's
	// period, 16.7 ms at 60 Hz and 8.3 ms at 120, taken as the time a
	// quarter of the frames arrived within. Frames arriving at a steady
	// half rate read as a display of half the rate: a display offering
	// fewer frames, as a phone in Low Power Mode does, cannot be told from
	// frames that each take two slots.
	Period time.Duration
	// MissedSlots is how many of the display's slots went by without a frame;
	// a multi-period stall misses several slots in one frame, so MissedSlots
	// can exceed Frames.
	MissedSlots int
}

// Meter keeps running frame-time figures. The zero Meter is ready; it
// belongs to one goroutine and allocates nothing.
type Meter struct {
	times [MeterFrames]time.Duration
	n     int // Frames held.
	next  int // Where the next frame goes.
	total uint64
}

// Record takes the time one frame arrived after the one before. What is
// not a time between frames (zero, negative) is not recorded.
func (m *Meter) Record(interval time.Duration) {
	if interval <= 0 {
		return
	}
	m.times[m.next] = interval
	m.next = (m.next + 1) % MeterFrames
	m.n = min(m.n+1, MeterFrames)
	m.total++
}

// Total is how many frames were recorded since the meter was made or reset.
func (m *Meter) Total() uint64 { return m.total }

// Reset forgets every frame, as after the page was hidden: the frames
// before say nothing about the ones to come.
func (m *Meter) Reset() { m.n, m.next, m.total = 0, 0, 0 }

// Figures are the figures over the frames held.
func (m *Meter) Figures() FrameTimes {
	n := m.n
	if n == 0 {
		return FrameTimes{}
	}
	sorted := m.times // A copy, on the stack.
	s := sorted[:n]
	slices.Sort(s)
	f := FrameTimes{Frames: n, Median: s[n/2], P95: s[min(n-1, n*95/100)], Worst: s[n-1], Period: s[n/4]}
	for _, t := range s {
		// A frame that took nearer two periods than one missed a slot.
		if slots := int((t + f.Period/2) / f.Period); slots > 1 {
			f.MissedSlots += slots - 1
		}
	}
	return f
}
