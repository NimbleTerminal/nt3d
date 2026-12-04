// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package nt3dhost

import (
	"time"

	"github.com/gogpu/wgpu"
)

// PassTimer measures per-pass GPU execution time where query sets are exposed.
// In gogpu/wgpu's browser build QuerySet is not yet exposed, so PassTimer acts
// as a zero-allocation pass-through.
type PassTimer struct {
	maxPasses int
	tracker   *passDurationTracker
}

// HasTimestamps reports whether GPU pass timestamp queries are exposed on this
// host's device.
func (h *Host) HasTimestamps() bool { return false }

// NewPassTimer creates a pass-through PassTimer on js/wasm.
func (h *Host) NewPassTimer(maxPasses int) (*PassTimer, error) {
	if err := validateMaxPasses(maxPasses); err != nil {
		return nil, err
	}
	return &PassTimer{maxPasses: maxPasses, tracker: newPassDurationTracker(maxPasses)}, nil
}

// Supported reports whether GPU timestamp queries are active on this timer.
func (pt *PassTimer) Supported() bool { return false }

// BeginRenderPass opens a render pass on enc.
func (pt *PassTimer) BeginRenderPass(enc *wgpu.CommandEncoder, desc *wgpu.RenderPassDescriptor, _ int) (*wgpu.RenderPassEncoder, error) {
	return enc.BeginRenderPass(desc)
}

// BeginComputePass opens a compute pass on enc.
func (pt *PassTimer) BeginComputePass(enc *wgpu.CommandEncoder, desc *wgpu.ComputePassDescriptor, _ int) (*wgpu.ComputePassEncoder, error) {
	return enc.BeginComputePass(desc)
}

// Resolve is a no-op when timestamp queries are unavailable.
func (pt *PassTimer) Resolve(*wgpu.CommandEncoder) {}

// MarkSubmitted is a no-op when timestamp queries are unavailable.
func (pt *PassTimer) MarkSubmitted() {}

// Median returns 0 when timestamp queries are unavailable.
func (pt *PassTimer) Median(int) time.Duration { return 0 }

// Close is a no-op when timestamp queries are unavailable.
func (pt *PassTimer) Close() {}
