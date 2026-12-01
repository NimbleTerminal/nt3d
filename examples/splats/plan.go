// Copyright (c) 2026 Neomantra Corp.

package main

import (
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

// step is one thing to measure: a synthetic cloud of so many splats at a
// render scale.
type step struct {
	splats int
	scale  float64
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
	Splats  int     `json:"splats"`
	Scale   float64 `json:"scale"`
	Frames  int     `json:"frames"`
	Seconds float64 `json:"seconds"`
	FPS     float64 `json:"fps"`

	// The step's own frame times, from the frames it counted.
	MedianMs float64 `json:"medianMs"`
	P95Ms    float64 `json:"p95Ms"`
	WorstMs  float64 `json:"worstMs"`

	Drawn  int     `json:"drawn"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	MadeMs float64 `json:"madeMs"`
	HeapMB float64 `json:"heapMB"`
}

// run walks a plan, a frame at a time.
type run struct {
	plan    *plan
	cur     step
	elapsed time.Duration // Since the step began.
	counted time.Duration // Of that, measured.
	frames  int
	times   []time.Duration // Each counted frame's time, kept between steps so a frame allocates nothing.
}

func newRun(p *plan) *run { return &run{plan: p} }

// begin moves to the plan's next step, which the caller then sets up; false
// when the plan is done.
func (r *run) begin() (step, bool) {
	s, ok := r.plan.next()
	r.cur, r.elapsed, r.counted, r.frames, r.times = s, 0, 0, 0, r.times[:0]
	return s, ok
}

// frame counts a frame that came dt after the one before, and returns the
// step's result with the frame that completes it. The frames of the settling
// time, and the one that ends it, are not counted.
func (r *run) frame(dt time.Duration) *result {
	settled := r.elapsed >= settle
	r.elapsed += dt
	if !settled {
		return nil
	}
	r.frames++
	r.counted += dt
	r.times = append(r.times, dt)
	if r.counted < measure {
		return nil
	}
	slices.Sort(r.times)
	at := func(q float64) float64 {
		return float64(r.times[min(len(r.times)-1, int(q*float64(len(r.times))))].Microseconds()) / 1000
	}
	return &result{
		Splats: r.cur.splats, Scale: r.cur.scale, Frames: r.frames, Seconds: r.counted.Seconds(), FPS: float64(r.frames) / r.counted.Seconds(),
		MedianMs: at(0.5), P95Ms: at(0.95), WorstMs: at(1),
	}
}
