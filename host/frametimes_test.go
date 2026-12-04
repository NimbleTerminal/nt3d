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
	if f.Worst != 48*ms || f.Median != 16*ms || f.Period != 16*ms || f.MissedSlots != 2 || f.Missed != 2 {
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

// HostMeter keeps separate running medians for drawable acquire, submit, and
// present over the last MeterFrames frames, ignores negative durations, ages
// old frames out of the window, and allocates nothing.
func TestHostTimesMediansAndWindow(t *testing.T) {
	var hm HostMeter
	if got := hm.Figures(); got != (HostTimes{}) {
		t.Fatalf("empty HostMeter = %+v, want zero", got)
	}
	for range 100 {
		hm.Record(2*ms, 500*time.Microsecond, 300*time.Microsecond)
	}
	for range 5 {
		hm.Record(25*ms, 9*ms, 8*ms)
	}
	got := hm.Figures()
	if got.Frames != 105 || got.Acquire != 2*ms || got.Submit != 500*time.Microsecond || got.Present != 300*time.Microsecond {
		t.Fatalf("HostMeter figures = %+v, want 105 frames with 2ms / 500µs / 300µs medians", got)
	}

	for range MeterFrames {
		hm.Record(4*ms, 1*ms, 0)
	}
	got = hm.Figures()
	if got.Frames != MeterFrames || got.Acquire != 4*ms || got.Submit != 1*ms || got.Present != 0 {
		t.Fatalf("after window rollover = %+v, want %d frames with 4ms / 1ms / 0", got, MeterFrames)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		hm.Record(3*ms, 700*time.Microsecond, 200*time.Microsecond)
		_ = hm.Figures()
	}); allocs != 0 {
		t.Fatalf("HostMeter allocated %v times", allocs)
	}

	hm.Reset()
	if got := hm.Figures(); got != (HostTimes{}) {
		t.Fatalf("after Reset = %+v, want zero", got)
	}
}

// PassTimer converts GPU timestamp tick pairs using the queue's nanosecond
// period into running medians per pass, and is a safe zero-allocation no-op on
// adapters without FeatureTimestampQuery.
func TestPassTimerUnsupportedNoOpAndTickMath(t *testing.T) {
	h := newHost(App{}, Options{})
	if h.HasTimestamps() {
		t.Fatal("nil-device host reported HasTimestamps")
	}
	pt, err := h.NewPassTimer(3)
	if err != nil {
		t.Fatalf("NewPassTimer on unsupported host returned error: %v", err)
	}
	if pt.Supported() {
		t.Fatal("PassTimer reported Supported without device")
	}
	pt.Resolve(nil)
	pt.MarkSubmitted()
	if d := pt.Median(0); d != 0 {
		t.Fatalf("unsupported Median(0) = %v, want 0", d)
	}
	pt.Close()

	acc := newPassDurationTracker(2)
	for range 50 {
		acc.recordTicks([]uint64{100, 1_000_100, 2_000_000, 4_500_000}, 1.0)
	}
	acc.recordTicks([]uint64{0, 50_000_000, 500, 400}, 1.0)
	if got := acc.median(0); got != 1*ms {
		t.Fatalf("pass 0 median = %v, want 1ms", got)
	}
	if got := acc.median(1); got != 2500*time.Microsecond {
		t.Fatalf("pass 1 median = %v, want 2.5ms", got)
	}

	if AvailableMemory() < 0 {
		t.Fatalf("AvailableMemory() = %d, want >= 0", AvailableMemory())
	}
}
