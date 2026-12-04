// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"testing"
	"time"
)

func record(m *Meter, n int, interval time.Duration) {
	for range n {
		m.Record(interval)
	}
}

// Frames that all arrive on time: every figure is the display's period and
// none is missed, whatever the display's rate.
func TestFrameTimesSteady(t *testing.T) {
	for _, period := range []time.Duration{16667 * time.Microsecond, 8333 * time.Microsecond} {
		var m Meter
		record(&m, 200, period)
		f := m.Figures()
		if f.Frames != 200 || f.Median != period || f.P95 != period || f.Worst != period || f.Period != period || f.MissedSlots != 0 {
			t.Fatalf("period %v: got %+v", period, f)
		}
	}
}

// A frame that takes three slots is the worst, and missed two; a stall of
// many periods can miss more display slots than there are frames in the
// window; the median and the period are unmoved by it.
func TestFrameTimesCountMissedSlots(t *testing.T) {
	var m Meter
	record(&m, 100, 16*ms)
	m.Record(48 * ms)
	record(&m, 99, 16*ms)
	f := m.Figures()
	if f.Worst != 48*ms || f.Median != 16*ms || f.Period != 16*ms || f.MissedSlots != 2 {
		t.Fatalf("got %+v, want worst 48ms, median and period 16ms, 2 missed slots", f)
	}
	if f.P95 != 16*ms {
		t.Fatalf("95th percentile %v, want 16ms: one frame in 200 is late", f.P95)
	}
	// One late frame in ten shows in the 95th percentile.
	m.Reset()
	for i := range 200 {
		if i%10 == 0 {
			m.Record(33 * ms)
		} else {
			m.Record(16 * ms)
		}
	}
	if f := m.Figures(); f.P95 != 33*ms || f.MissedSlots != 20 {
		t.Fatalf("got %+v, want a 95th percentile of 33ms and 20 missed slots", f)
	}
	// A multi-second hitch misses more display slots than the frame count.
	m.Reset()
	record(&m, 19, 16*ms)
	m.Record(800 * ms) // 50 slots -> 49 missed slots across 20 frames.
	if f := m.Figures(); f.Frames != 20 || f.MissedSlots != 49 {
		t.Fatalf("got %+v, want 20 frames and 49 missed slots", f)
	}
}

// Jitter around the period is not a missed frame.
func TestFrameTimesJitterIsNotMissing(t *testing.T) {
	var m Meter
	for i := range 200 {
		m.Record(16*ms + time.Duration(i%5-2)*ms) // 14 to 18 ms.
	}
	if f := m.Figures(); f.MissedSlots != 0 {
		t.Fatalf("got %+v, want none missed", f)
	}
}

// Frames arriving at a steady half rate read as a display of that rate:
// from frame times alone a display that offers half as many frames (Low
// Power Mode) cannot be told from an app that takes two slots every frame.
func TestFrameTimesHalfRateIsItsOwnPeriod(t *testing.T) {
	var m Meter
	record(&m, 200, 33*ms)
	if f := m.Figures(); f.Period != 33*ms || f.MissedSlots != 0 {
		t.Fatalf("got %+v, want a period of 33ms and none missed", f)
	}
}

// The figures are of the last frames only: old ones leave the window.
func TestFrameTimesWindow(t *testing.T) {
	var m Meter
	record(&m, 50, 100*ms)
	record(&m, MeterFrames, 16*ms)
	if f := m.Figures(); f.Frames != MeterFrames || f.Worst != 16*ms {
		t.Fatalf("got %+v, want only the last %d frames", f, MeterFrames)
	}
	if m.Total() != 50+MeterFrames {
		t.Fatalf("total %d, want every frame recorded", m.Total())
	}
}

// With nothing recorded there are no figures, and what is not a frame time
// is not recorded.
func TestFrameTimesEmptyAndNonsense(t *testing.T) {
	var m Meter
	if f := m.Figures(); f != (FrameTimes{}) {
		t.Fatalf("got %+v from an empty meter", f)
	}
	m.Record(0)
	m.Record(-5 * ms)
	if f := m.Figures(); f.Frames != 0 {
		t.Fatalf("got %+v after recording nonsense", f)
	}
	record(&m, 10, 16*ms)
	m.Reset()
	if f := m.Figures(); f != (FrameTimes{}) || m.Total() != 0 {
		t.Fatalf("got %+v, total %d after a reset", f, m.Total())
	}
}

// Recording and reading allocate nothing: both happen in the frame, and in
// a browser the garbage collector runs on the frame's own thread.
func TestFrameTimesDoNotAllocate(t *testing.T) {
	var m Meter
	record(&m, MeterFrames, 16*ms)
	var f FrameTimes
	if allocs := testing.AllocsPerRun(100, func() {
		m.Record(17 * ms)
		f = m.Figures()
	}); allocs != 0 {
		t.Fatalf("allocated %v times a frame", allocs)
	}
	_ = f
}
