// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

const (
	maxPassTimerPasses = 1024
	passTimerSlots     = 4
)

type passRing struct {
	samples [MeterFrames]time.Duration
	n       int
	next    int
}

func (r *passRing) record(d time.Duration) {
	if d < 0 {
		return
	}
	r.samples[r.next] = d
	r.next = (r.next + 1) % MeterFrames
	r.n = min(r.n+1, MeterFrames)
}

func (r *passRing) median() time.Duration {
	if r.n == 0 {
		return 0
	}
	sorted := r.samples
	s := sorted[:r.n]
	slices.Sort(s)
	return s[r.n/2]
}

type passDurationTracker struct {
	rings []passRing
}

func newPassDurationTracker(passes int) *passDurationTracker {
	return &passDurationTracker{rings: make([]passRing, passes)}
}

func (t *passDurationTracker) recordTicks(ticks []uint64, periodNs float32) {
	if !(periodNs > 0) || math.IsNaN(float64(periodNs)) || math.IsInf(float64(periodNs), 0) {
		periodNs = 1
	}
	for i := range len(t.rings) {
		if 2*i+1 >= len(ticks) {
			break
		}
		start, end := ticks[2*i], ticks[2*i+1]
		if end < start {
			continue
		}
		ns := float64(end-start) * float64(periodNs)
		if ns >= 0 && ns < float64(math.MaxInt64) {
			t.rings[i].record(time.Duration(math.Round(ns)))
		}
	}
}

func (t *passDurationTracker) recordMaskedTicks(ticks []uint64, written []bool, periodNs float32) {
	if !(periodNs > 0) || math.IsNaN(float64(periodNs)) || math.IsInf(float64(periodNs), 0) {
		periodNs = 1
	}
	limit := min(len(t.rings), len(written))
	for i := range limit {
		if !written[i] || 2*i+1 >= len(ticks) {
			continue
		}
		start, end := ticks[2*i], ticks[2*i+1]
		if end < start {
			continue
		}
		ns := float64(end-start) * float64(periodNs)
		if ns >= 0 && ns < float64(math.MaxInt64) {
			t.rings[i].record(time.Duration(math.Round(ns)))
		}
	}
}

func (t *passDurationTracker) median(pass int) time.Duration {
	if pass < 0 || pass >= len(t.rings) {
		return 0
	}
	return t.rings[pass].median()
}

func requestHostDevice(adapter *wgpu.Adapter, defaultLimits bool) (*wgpu.Device, error) {
	var features gputypes.Features
	if adapter.Features().Contains(gputypes.FeatureTimestampQuery) {
		features.Insert(gputypes.FeatureTimestampQuery)
	}
	makeDesc := func(f gputypes.Features) *wgpu.DeviceDescriptor {
		if defaultLimits && f.IsEmpty() {
			return nil
		}
		d := &wgpu.DeviceDescriptor{RequiredFeatures: f}
		if !defaultLimits {
			d.RequiredLimits = adapter.Limits()
		}
		return d
	}
	dev, err := adapter.RequestDevice(makeDesc(features))
	if err != nil && !features.IsEmpty() {
		dev, err = adapter.RequestDevice(makeDesc(0))
	}
	return dev, err
}

func validateMaxPasses(maxPasses int) error {
	if maxPasses <= 0 || maxPasses > maxPassTimerPasses {
		return errors.New("nt3dhost: NewPassTimer maxPasses must be between 1 and 1024")
	}
	return nil
}
