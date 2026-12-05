// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"testing"
	"time"
)

// The bench plan measures each cloud size at each render scale, largest
// picture first, and ends.
func TestBenchPlanCoversEverySizeAtEveryScale(t *testing.T) {
	p := benchPlan()
	seen := map[step]bool{}
	for {
		s, ok := p.next()
		if !ok {
			break
		}
		if seen[s] {
			t.Fatalf("step %+v twice", s)
		}
		seen[s] = true
	}
	if len(seen) != len(benchSizes)*len(scales) {
		t.Fatalf("%d steps, want %d", len(seen), len(benchSizes)*len(scales))
	}
	for _, n := range benchSizes {
		for _, sc := range scales {
			if !seen[step{splats: n, scale: sc}] {
				t.Fatalf("no step for %d splats at scale %v", n, sc)
			}
		}
	}
}

// The grow plan never ends by itself: it adds splats until the page dies.
func TestGrowPlanKeepsGrowing(t *testing.T) {
	p := growPlan(500_000, 250_000)
	last := 0
	for i := 0; i < 100; i++ {
		s, ok := p.next()
		if !ok || s.splats <= last || s.scale != 1 {
			t.Fatalf("step %d: %+v, %v after %d splats", i, s, ok, last)
		}
		last = s.splats
	}
	if last != 500_000+99*250_000 {
		t.Fatalf("the hundredth step holds %d splats", last)
	}
}

// A run measures a step only once the picture has settled, and reports
// the frames it counted and the time they took.
func TestRunSettlesThenMeasures(t *testing.T) {
	r := newRun(benchPlan())
	first, _ := r.begin()
	if first.splats != benchSizes[0] {
		t.Fatalf("the first step is %+v", first)
	}
	var done *result
	frames := 0
	for done == nil {
		frames++
		done = r.frame(10 * time.Millisecond)
		if frames > 10000 {
			t.Fatal("the step never ended")
		}
	}
	want := int(measure / (10 * time.Millisecond))
	if done.Frames != want || done.Seconds != measure.Seconds() {
		t.Fatalf("measured %d frames in %v s, want %d in %v", done.Frames, done.Seconds, want, measure.Seconds())
	}
	if got := int((settle + measure) / (10 * time.Millisecond)); frames != got {
		t.Fatalf("the step took %d frames, want %d", frames, got)
	}
	if done.FPS < 99 || done.FPS > 101 {
		t.Fatalf("%v frames a second, want 100", done.FPS)
	}
	if done.MedianMs != 10 || done.P95Ms != 10 || done.WorstMs != 10 {
		t.Fatalf("frame times %v, %v, %v ms, want 10 each", done.MedianMs, done.P95Ms, done.WorstMs)
	}
}

// A step's frame times are its own: a long wait while the picture settles
// (a cloud being made) is in none of them, and a slow frame while measuring
// is the worst.
func TestRunFrameTimesAreTheStepsOwn(t *testing.T) {
	r := newRun(benchPlan())
	r.begin()
	if r.frame(3*time.Second) != nil { // The cloud was made.
		t.Fatal("the step ended while settling")
	}
	r.frame(20 * time.Millisecond)
	r.frame(90 * time.Millisecond)
	var done *result
	for done == nil {
		done = r.frame(20 * time.Millisecond)
	}
	if done.MedianMs != 20 || done.WorstMs != 90 {
		t.Fatalf("median %v and worst %v ms, want 20 and 90", done.MedianMs, done.WorstMs)
	}
	// The next step starts clean.
	r.begin()
	done = nil
	for done == nil {
		done = r.frame(10 * time.Millisecond)
	}
	if done.WorstMs != 10 {
		t.Fatalf("the next step's worst frame is %v ms: it kept the last step's", done.WorstMs)
	}
}

// A timed flight records 30-second buckets, ignores startup pauses in its first
// two seconds when counting >=100 ms waits, and ends when total duration is met.
func TestFlightRecorderBucketsEveryThirtySeconds(t *testing.T) {
	rec := newFlightRecorder(60 * time.Second)
	// First frame within 2s warmup has a 150ms stall -> must not count as post-warmup wait.
	if b, done := rec.record(150*time.Millisecond, time.Millisecond, time.Millisecond); b != nil || done {
		t.Fatalf("early bucket/done: %+v, %v", b, done)
	}
	var buckets []flightBucket
	for {
		b, done := rec.record(25*time.Millisecond, 0.2*1e6, 0.8*1e6)
		if b != nil {
			buckets = append(buckets, *b)
		}
		if done {
			break
		}
		// Inject one 120ms wait at ~35s (after warmup).
		if len(buckets) == 1 && rec.bucketElapsed > 5*time.Second && rec.bucketElapsed < 5*time.Second+30*time.Millisecond {
			if b2, d2 := rec.record(120*time.Millisecond, time.Millisecond, time.Millisecond); b2 != nil {
				buckets = append(buckets, *b2)
				if d2 {
					break
				}
			}
		}
	}
	if len(buckets) != 2 {
		t.Fatalf("got %d buckets, want 2: %+v", len(buckets), buckets)
	}
	if buckets[0].Window != "0-30s" || buckets[0].WaitsOver100Ms != 0 {
		t.Fatalf("bucket 0 = %+v, want 0-30s with 0 post-warmup waits", buckets[0])
	}
	if buckets[1].Window != "30-60s" || buckets[1].WaitsOver100Ms != 1 {
		t.Fatalf("bucket 1 = %+v, want 30-60s with 1 wait >=100ms", buckets[1])
	}
}
