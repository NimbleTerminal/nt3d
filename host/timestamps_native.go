// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package nt3dhost

import (
	"encoding/binary"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type tsSlotState uint8

const (
	tsFree tsSlotState = iota
	tsResolved
	tsMapping
)

type tsSlot struct {
	buf     *wgpu.Buffer
	state   tsSlotState
	pending *wgpu.MapPending
	passes  int
	written []bool
}

// PassTimer measures per-pass GPU execution time using WebGPU timestamp
// queries when the host's device offers FeatureTimestampQuery, keeping a
// running median over up to MeterFrames samples per pass. Where timestamp
// queries are unavailable, Supported reports false, BeginRenderPass and
// BeginComputePass forward desc unchanged, and Median returns 0.
type PassTimer struct {
	dev        *wgpu.Device
	supported  bool
	closed     bool
	maxPasses  int
	periodNs   float32
	querySet   *wgpu.QuerySet
	resolveBuf *wgpu.Buffer
	slots      [passTimerSlots]tsSlot
	indices    []uint32
	renderW    []wgpu.RenderPassTimestampWrites
	computeW   []wgpu.ComputePassTimestampWrites
	written    []bool
	usedPasses int
	rawTicks   []uint64
	tracker    *passDurationTracker
}

// HasTimestamps reports whether the host's device supports GPU pass timestamp
// queries (gputypes.FeatureTimestampQuery).
func (h *Host) HasTimestamps() bool {
	return h.device != nil && h.device.Features().Contains(gputypes.FeatureTimestampQuery)
}

// NewPassTimer creates a GPU pass timer with capacity for maxPasses render or
// compute passes per frame. When the device does not offer timestamp queries,
// it returns a non-nil PassTimer whose Supported method is false and whose
// methods are safe zero-allocation no-ops.
func (h *Host) NewPassTimer(maxPasses int) (*PassTimer, error) {
	if err := validateMaxPasses(maxPasses); err != nil {
		return nil, err
	}
	pt := &PassTimer{
		maxPasses: maxPasses,
		tracker:   newPassDurationTracker(maxPasses),
	}
	if !h.HasTimestamps() {
		return pt, nil
	}

	qs, err := h.device.CreateQuerySet(&wgpu.QuerySetDescriptor{
		Label: "nt3dhost pass timestamps",
		Type:  wgpu.QueryTypeTimestamp,
		Count: uint32(2 * maxPasses),
	})
	if err != nil {
		return pt, nil
	}
	byteSize := uint64(16 * maxPasses)
	resolveBuf, err := h.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "nt3dhost pass timestamps resolve",
		Size:  byteSize,
		Usage: gputypes.BufferUsageQueryResolve | gputypes.BufferUsageCopySrc,
	})
	if err != nil {
		qs.Release()
		return nil, err
	}

	pt.dev = h.device
	pt.querySet = qs
	pt.resolveBuf = resolveBuf
	pt.periodNs = h.device.Queue().GetTimestampPeriod()
	if !(pt.periodNs > 0) {
		pt.periodNs = 1
	}

	for i := range pt.slots {
		buf, err := h.device.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "nt3dhost pass timestamps readback",
			Size:  byteSize,
			Usage: gputypes.BufferUsageMapRead | gputypes.BufferUsageCopyDst,
		})
		if err != nil {
			pt.Close()
			return nil, err
		}
		pt.slots[i] = tsSlot{
			buf:     buf,
			written: make([]bool, maxPasses),
		}
	}

	pt.indices = make([]uint32, 2*maxPasses)
	pt.renderW = make([]wgpu.RenderPassTimestampWrites, maxPasses)
	pt.computeW = make([]wgpu.ComputePassTimestampWrites, maxPasses)
	for i := range maxPasses {
		pt.indices[2*i] = uint32(2 * i)
		pt.indices[2*i+1] = uint32(2*i + 1)
		pt.renderW[i] = wgpu.RenderPassTimestampWrites{
			QuerySet:                  qs,
			BeginningOfPassWriteIndex: &pt.indices[2*i],
			EndOfPassWriteIndex:       &pt.indices[2*i+1],
		}
		pt.computeW[i] = wgpu.ComputePassTimestampWrites{
			QuerySet:                  qs,
			BeginningOfPassWriteIndex: &pt.indices[2*i],
			EndOfPassWriteIndex:       &pt.indices[2*i+1],
		}
	}
	pt.written = make([]bool, maxPasses)
	pt.rawTicks = make([]uint64, 2*maxPasses)
	pt.supported = true

	h.timers = append(h.timers, pt)
	return pt, nil
}

// Supported reports whether GPU timestamp queries are active on this timer.
func (pt *PassTimer) Supported() bool {
	return pt != nil && pt.supported && !pt.closed
}

func (pt *PassTimer) renderPassWrites(pass int) *wgpu.RenderPassTimestampWrites {
	if !pt.Supported() || pass < 0 || pass >= pt.maxPasses {
		return nil
	}
	pt.written[pass] = true
	if pass+1 > pt.usedPasses {
		pt.usedPasses = pass + 1
	}
	return &pt.renderW[pass]
}

func (pt *PassTimer) computePassWrites(pass int) *wgpu.ComputePassTimestampWrites {
	if !pt.Supported() || pass < 0 || pass >= pt.maxPasses {
		return nil
	}
	pt.written[pass] = true
	if pass+1 > pt.usedPasses {
		pt.usedPasses = pass + 1
	}
	return &pt.computeW[pass]
}

// BeginRenderPass opens a render pass on enc, attaching GPU timestamp writes
// for pass (0 <= pass < maxPasses) when supported.
func (pt *PassTimer) BeginRenderPass(enc *wgpu.CommandEncoder, desc *wgpu.RenderPassDescriptor, pass int) (*wgpu.RenderPassEncoder, error) {
	if tw := pt.renderPassWrites(pass); tw != nil && desc != nil {
		cp := *desc
		cp.TimestampWrites = tw
		return enc.BeginRenderPass(&cp)
	}
	return enc.BeginRenderPass(desc)
}

// BeginComputePass opens a compute pass on enc, attaching GPU timestamp writes
// for pass (0 <= pass < maxPasses) when supported.
func (pt *PassTimer) BeginComputePass(enc *wgpu.CommandEncoder, desc *wgpu.ComputePassDescriptor, pass int) (*wgpu.ComputePassEncoder, error) {
	if tw := pt.computePassWrites(pass); tw != nil {
		var cp wgpu.ComputePassDescriptor
		if desc != nil {
			cp = *desc
		}
		cp.TimestampWrites = tw
		return enc.BeginComputePass(&cp)
	}
	return enc.BeginComputePass(desc)
}

// Resolve records query resolution and readback copy commands into enc after
// the frame's timed passes have ended. Call it before App.Frame returns.
func (pt *PassTimer) Resolve(enc *wgpu.CommandEncoder) {
	if !pt.Supported() {
		return
	}
	used := pt.usedPasses
	pt.usedPasses = 0
	if enc == nil || used == 0 {
		clear(pt.written)
		return
	}
	pt.poll()

	slotIdx := -1
	for i := range pt.slots {
		if pt.slots[i].state == tsFree {
			slotIdx = i
			break
		}
	}
	if slotIdx >= 0 {
		s := &pt.slots[slotIdx]
		s.passes = used
		clear(s.written)
		copy(s.written[:used], pt.written[:used])
		bytes := uint64(16 * used)
		enc.ResolveQuerySet(pt.querySet, 0, uint32(2*used), pt.resolveBuf, 0)
		enc.CopyBufferToBuffer(pt.resolveBuf, 0, s.buf, 0, bytes)
		s.state = tsResolved
	}
	clear(pt.written)
}

// MarkSubmitted starts asynchronous readback mapping for queries resolved in
// the frame just submitted. Host calls MarkSubmitted automatically on timers it
// created; calling it again is a no-op.
func (pt *PassTimer) MarkSubmitted() {
	if !pt.Supported() {
		return
	}
	for i := range pt.slots {
		s := &pt.slots[i]
		if s.state != tsResolved {
			continue
		}
		pending, err := s.buf.MapAsync(wgpu.MapModeRead, 0, uint64(16*s.passes))
		if err != nil {
			s.state = tsFree
			continue
		}
		s.state = tsMapping
		s.pending = pending
	}
}

func (pt *PassTimer) poll() {
	if !pt.Supported() || pt.dev == nil {
		return
	}
	anyMapping := false
	for i := range pt.slots {
		if pt.slots[i].state == tsMapping {
			anyMapping = true
			break
		}
	}
	if !anyMapping {
		return
	}
	pt.dev.Poll(wgpu.PollPoll)
	for i := range pt.slots {
		s := &pt.slots[i]
		if s.state != tsMapping {
			continue
		}
		ready, err := s.pending.Status()
		if !ready {
			continue
		}
		s.pending.Release()
		s.pending = nil
		if err == nil {
			byteLen := uint64(16 * s.passes)
			if rng, rerr := s.buf.MappedRange(0, byteLen); rerr == nil {
				b := rng.Bytes()
				nTicks := min(2*s.passes, len(b)/8)
				for k := range nTicks {
					pt.rawTicks[k] = binary.LittleEndian.Uint64(b[8*k:])
				}
				pt.tracker.recordMaskedTicks(pt.rawTicks[:nTicks], s.written[:s.passes], pt.periodNs)
				rng.Release()
			}
			_ = s.buf.Unmap()
		}
		s.state = tsFree
	}
}

// Median returns the median GPU execution duration of pass over the most recent
// completed frames (up to MeterFrames), or 0 when unsupported or before any
// sample has completed.
func (pt *PassTimer) Median(pass int) time.Duration {
	if pt == nil || pt.tracker == nil {
		return 0
	}
	if pt.Supported() {
		pt.poll()
	}
	return pt.tracker.median(pass)
}

// Close releases the GPU query set and readback buffers owned by pt.
func (pt *PassTimer) Close() {
	if pt == nil || pt.closed {
		return
	}
	pt.closed = true
	pt.supported = false
	for i := range pt.slots {
		s := &pt.slots[i]
		if s.pending != nil {
			s.pending.Release()
			s.pending = nil
		}
		if s.buf != nil {
			if s.state == tsMapping {
				_ = s.buf.Unmap()
			}
			s.buf.Release()
			s.buf = nil
		}
		s.state = tsFree
	}
	if pt.resolveBuf != nil {
		pt.resolveBuf.Release()
		pt.resolveBuf = nil
	}
	if pt.querySet != nil {
		pt.querySet.Release()
		pt.querySet = nil
	}
}
