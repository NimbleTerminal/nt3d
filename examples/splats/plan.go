// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"fmt"
	"slices"
	"time"
)

// scales are the render scales the panel offers and a bench measures.
var scales = []float64{1, 0.75, 0.5}

// benchSizes are the synthetic clouds a bench measures.
var benchSizes = []int{100_000, 500_000, 1_000_000, 2_000_000}

// Each step lets the picture settle (the cloud uploads, pipelines compile)
// and then counts frames.
const (
	settle  = 2 * time.Second
	measure = 6 * time.Second
)

// step is one thing to measure: a synthetic cloud of so many splats (or a
// grid of textured mesh batches) at a render scale.
type step struct {
	splats  int
	batches int
	scale   float64
}

// plan hands out steps until it has no more.
type plan struct {
	next func() (step, bool)
}

// benchPlan measures every size at every scale, small clouds first, each
// at the full picture first.
func benchPlan() *plan {
	i := 0
	return &plan{next: func() (step, bool) {
		if i >= len(benchSizes)*len(scales) {
			return step{}, false
		}
		s := step{splats: benchSizes[i/len(scales)], scale: scales[i%len(scales)]}
		i++
		return s, true
	}}
}

// batchBenchPlan measures a grid of n textured mesh batches across every
// render scale, full picture first.
func batchBenchPlan(n int) *plan {
	i := 0
	return &plan{next: func() (step, bool) {
		if i >= len(scales) {
			return step{}, false
		}
		s := step{batches: n, scale: scales[i]}
		i++
		return s, true
	}}
}

// singleBatchPlan measures one step of n textured mesh batches at scale.
func singleBatchPlan(n int, scale float64) *plan {
	done := false
	return &plan{next: func() (step, bool) {
		if done {
			return step{}, false
		}
		done = true
		return step{batches: n, scale: scale}, true
	}}
}

// singleSplatPlan measures one step of n splats at scale.
func singleSplatPlan(n int, scale float64) *plan {
	done := false
	return &plan{next: func() (step, bool) {
		if done {
			return step{}, false
		}
		done = true
		return step{splats: n, scale: scale}, true
	}}
}

// growPlan measures a cloud of start splats and then ever larger ones, by
// more each time, for as long as the device lasts: it finds what a device
// can hold.
func growPlan(start, more int) *plan {
	n := start - more
	return &plan{next: func() (step, bool) {
		n += more
		return step{splats: n, scale: 1}, true
	}}
}

// result is what one step measured. The app adds what only it knows.
type result struct {
	Splats    int     `json:"splats,omitempty"`
	Batches   int     `json:"batches,omitempty"`
	Triangles int     `json:"triangles,omitempty"`
	Scale     float64 `json:"scale"`
	Frames    int     `json:"frames"`
	Seconds   float64 `json:"seconds"`
	FPS       float64 `json:"fps"`

	// The step's own frame times, from the frames it counted.
	MedianMs float64 `json:"medianMs"`
	P95Ms    float64 `json:"p95Ms"`
	WorstMs  float64 `json:"worstMs"`

	// Per-frame CPU work in the app, split between Scene.Frame and GPUSession.Encode.
	FrameMs  float64 `json:"frameMs,omitempty"`
	EncodeMs float64 `json:"encodeMs,omitempty"`

	Drawn       int     `json:"drawn,omitempty"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	MadeMs      float64 `json:"madeMs"`
	HeapMB      float64 `json:"heapMB"`
	FootprintMB float64 `json:"footprintMB,omitempty"`
	BgLoads     int     `json:"bgLoads,omitempty"`
	BgWorkMs    float64 `json:"bgWorkMs,omitempty"`
}

// run walks a plan, a frame at a time.
type run struct {
	plan       *plan
	cur        step
	elapsed    time.Duration // Since the step began.
	counted    time.Duration // Of that, measured.
	frames     int
	times      []time.Duration // Each counted frame's time, kept between steps so a frame allocates nothing.
	pendingFrm time.Duration
	pendingEnc time.Duration
	frameWork  time.Duration
	encodeWork time.Duration
}

func newRun(p *plan) *run { return &run{plan: p} }

// begin moves to the plan's next step, which the caller then sets up; false
// when the plan is done.
func (r *run) begin() (step, bool) {
	s, ok := r.plan.next()
	r.cur, r.elapsed, r.counted, r.frames, r.times = s, 0, 0, 0, r.times[:0]
	r.pendingFrm, r.pendingEnc, r.frameWork, r.encodeWork = 0, 0, 0, 0
	return s, ok
}

// recordWork records the CPU time spent in Scene.Frame and GPUSession.Encode
// for the frame about to be passed to frame(dt).
func (r *run) recordWork(frameDur, encodeDur time.Duration) {
	r.pendingFrm = frameDur
	r.pendingEnc = encodeDur
}

// frame counts a frame that came dt after the one before, and returns the
// step's result with the frame that completes it. The frames of the settling
// time, and the one that ends it, are not counted.
func (r *run) frame(dt time.Duration) *result {
	frm, enc := r.pendingFrm, r.pendingEnc
	r.pendingFrm, r.pendingEnc = 0, 0
	settled := r.elapsed >= settle
	r.elapsed += dt
	if !settled {
		return nil
	}
	r.frames++
	r.counted += dt
	r.frameWork += frm
	r.encodeWork += enc
	r.times = append(r.times, dt)
	if r.counted < measure {
		return nil
	}
	slices.Sort(r.times)
	at := func(q float64) float64 {
		return float64(r.times[min(len(r.times)-1, int(q*float64(len(r.times))))].Microseconds()) / 1000
	}
	var frameMs, encodeMs float64
	if r.frames > 0 {
		frameMs = float64(r.frameWork.Microseconds()) / float64(r.frames) / 1000
		encodeMs = float64(r.encodeWork.Microseconds()) / float64(r.frames) / 1000
	}
	return &result{
		Splats: r.cur.splats, Batches: r.cur.batches, Scale: r.cur.scale,
		Frames: r.frames, Seconds: r.counted.Seconds(), FPS: float64(r.frames) / r.counted.Seconds(),
		MedianMs: at(0.5), P95Ms: at(0.95), WorstMs: at(1),
		FrameMs: frameMs, EncodeMs: encodeMs,
	}
}

const flightBucketWindow = 30 * time.Second

// flightBucket summarizes one 30-second interval of a timed flight (-duration).
type flightBucket struct {
	Window         string  `json:"window"`
	Frames         int     `json:"frames"`
	Seconds        float64 `json:"seconds"`
	FPS            float64 `json:"fps"`
	MedianMs       float64 `json:"medianMs"`
	P95Ms          float64 `json:"p95Ms"`
	WorstMs        float64 `json:"worstMs"`
	WaitsOver100Ms int     `json:"waitsOver100Ms"`
	FrameMs        float64 `json:"frameMs"`
	EncodeMs       float64 `json:"encodeMs"`
	HeapMB         float64 `json:"heapMB,omitempty"`
	FootprintMB    float64 `json:"footprintMB,omitempty"`
	AvailableMB    float64 `json:"availableMB,omitempty"`
}

type flightRecorder struct {
	total         time.Duration
	elapsed       time.Duration
	bucketIndex   int
	bucketElapsed time.Duration
	frames        int
	waitsOver100  int
	times         []time.Duration
	frameWork     time.Duration
	encodeWork    time.Duration
	buckets       []flightBucket
}

func newFlightRecorder(total time.Duration) *flightRecorder {
	return &flightRecorder{total: total}
}

func (f *flightRecorder) record(dt, frameDur, encodeDur time.Duration) (*flightBucket, bool) {
	if dt <= 0 {
		return nil, false
	}
	wasSettled := f.elapsed >= 2*time.Second
	f.elapsed += dt
	f.bucketElapsed += dt
	f.frames++
	f.frameWork += frameDur
	f.encodeWork += encodeDur
	f.times = append(f.times, dt)
	if wasSettled && dt >= 100*time.Millisecond {
		f.waitsOver100++
	}
	done := f.elapsed >= f.total
	if f.bucketElapsed < flightBucketWindow && !done {
		return nil, false
	}
	slices.Sort(f.times)
	at := func(q float64) float64 {
		return float64(f.times[min(len(f.times)-1, int(q*float64(len(f.times))))].Microseconds()) / 1000
	}
	startSec := int((time.Duration(f.bucketIndex) * flightBucketWindow).Seconds())
	endSec := startSec + int(f.bucketElapsed.Round(time.Second).Seconds())
	b := flightBucket{
		Window:         fmt.Sprintf("%d-%ds", startSec, endSec),
		Frames:         f.frames,
		Seconds:        f.bucketElapsed.Seconds(),
		FPS:            float64(f.frames) / f.bucketElapsed.Seconds(),
		MedianMs:       at(0.5),
		P95Ms:          at(0.95),
		WorstMs:        at(1),
		WaitsOver100Ms: f.waitsOver100,
		FrameMs:        float64(f.frameWork.Microseconds()) / float64(max(f.frames, 1)) / 1000,
		EncodeMs:       float64(f.encodeWork.Microseconds()) / float64(max(f.frames, 1)) / 1000,
	}
	f.buckets = append(f.buckets, b)
	f.bucketIndex++
	f.bucketElapsed, f.frames, f.waitsOver100 = 0, 0, 0
	f.frameWork, f.encodeWork = 0, 0
	f.times = f.times[:0]
	return &f.buckets[len(f.buckets)-1], done
}
