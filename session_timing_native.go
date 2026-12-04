// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !tinygo

package nt3d

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

const (
	gpuTimerMaxPasses = 64
	gpuTimerSlots     = 3
	gpuTimerWindow    = 60
)

type gpuTimerSlotState uint8

const (
	gpuSlotFree gpuTimerSlotState = iota
	gpuSlotResolved
	gpuSlotMapping
)

type gpuTimerSlot struct {
	buf     *wgpu.Buffer
	state   gpuTimerSlotState
	pending *wgpu.MapPending
	passes  int
	stages  [gpuTimerMaxPasses]gpuTimingStage
	written [gpuTimerMaxPasses]bool
}

type sessionGPUTimer struct {
	enabled    bool
	periodNs   float32
	querySet   *wgpu.QuerySet
	resolveBuf *wgpu.Buffer
	slots      [gpuTimerSlots]gpuTimerSlot
	indices    [2 * gpuTimerMaxPasses]uint32
	renderW    [gpuTimerMaxPasses]wgpu.RenderPassTimestampWrites
	computeW   [gpuTimerMaxPasses]wgpu.ComputePassTimestampWrites
	stages     [gpuTimerMaxPasses]gpuTimingStage
	written    [gpuTimerMaxPasses]bool
	usedPasses int
	rawTicks   [2 * gpuTimerMaxPasses]uint64

	ring        [5][gpuTimerWindow]time.Duration
	ringScratch [gpuTimerWindow]time.Duration
	ringHead    int
	ringCount   int
}

func deviceSupportsGPUTiming(dev *wgpu.Device) bool {
	return dev != nil && dev.Features().Contains(gputypes.FeatureTimestampQuery)
}

func (t *sessionGPUTimer) active() bool {
	return t != nil && t.enabled && t.querySet != nil
}

func (t *sessionGPUTimer) enable(dev *wgpu.Device) error {
	if t.enabled {
		return nil
	}
	if !deviceSupportsGPUTiming(dev) {
		return nil
	}
	qs, err := dev.CreateQuerySet(&wgpu.QuerySetDescriptor{
		Label: "nt3d session timestamps",
		Type:  wgpu.QueryTypeTimestamp,
		Count: 2 * gpuTimerMaxPasses,
	})
	if err != nil {
		return nil
	}
	const byteSize = uint64(16 * gpuTimerMaxPasses)
	resolveBuf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "nt3d session timestamps resolve",
		Size:  byteSize,
		Usage: gputypes.BufferUsageQueryResolve | gputypes.BufferUsageCopySrc,
	})
	if err != nil {
		qs.Release()
		return err
	}
	for i := range t.slots {
		buf, bErr := dev.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "nt3d session timestamps readback",
			Size:  byteSize,
			Usage: gputypes.BufferUsageMapRead | gputypes.BufferUsageCopyDst,
		})
		if bErr != nil {
			resolveBuf.Release()
			qs.Release()
			for j := range i {
				t.slots[j].buf.Release()
				t.slots[j].buf = nil
			}
			return bErr
		}
		t.slots[i] = gpuTimerSlot{buf: buf}
	}
	t.querySet = qs
	t.resolveBuf = resolveBuf
	t.periodNs = dev.Queue().GetTimestampPeriod()
	if !(t.periodNs > 0) {
		t.periodNs = 1
	}
	for i := range gpuTimerMaxPasses {
		t.indices[2*i] = uint32(2 * i)
		t.indices[2*i+1] = uint32(2*i + 1)
		t.renderW[i] = wgpu.RenderPassTimestampWrites{
			QuerySet:                  qs,
			BeginningOfPassWriteIndex: &t.indices[2*i],
			EndOfPassWriteIndex:       &t.indices[2*i+1],
		}
		t.computeW[i] = wgpu.ComputePassTimestampWrites{
			QuerySet:                  qs,
			BeginningOfPassWriteIndex: &t.indices[2*i],
			EndOfPassWriteIndex:       &t.indices[2*i+1],
		}
	}
	t.enabled = true
	return nil
}

func (t *sessionGPUTimer) close() {
	if t == nil {
		return
	}
	t.enabled = false
	t.usedPasses = 0
	t.ringHead = 0
	t.ringCount = 0
	for i := range t.slots {
		s := &t.slots[i]
		if s.pending != nil {
			s.pending.Release()
			s.pending = nil
		}
		if s.buf != nil {
			if s.state == gpuSlotMapping {
				_ = s.buf.Unmap()
			}
			s.buf.Release()
			s.buf = nil
		}
		s.state = gpuSlotFree
	}
	if t.resolveBuf != nil {
		t.resolveBuf.Release()
		t.resolveBuf = nil
	}
	if t.querySet != nil {
		t.querySet.Release()
		t.querySet = nil
	}
}

func (t *sessionGPUTimer) retake() {
	if !t.active() {
		return
	}
	t.usedPasses = 0
	clear(t.written[:])
	for i := range t.slots {
		if t.slots[i].state == gpuSlotResolved {
			t.slots[i].state = gpuSlotFree
		}
	}
}

func (t *sessionGPUTimer) beginRenderPass(enc *wgpu.CommandEncoder, desc *wgpu.RenderPassDescriptor, stage gpuTimingStage) (*wgpu.RenderPassEncoder, error) {
	if !t.active() || desc == nil || t.usedPasses >= gpuTimerMaxPasses {
		return enc.BeginRenderPass(desc)
	}
	slot := t.usedPasses
	t.usedPasses++
	t.stages[slot] = stage
	t.written[slot] = true
	cp := *desc
	cp.TimestampWrites = &t.renderW[slot]
	return enc.BeginRenderPass(&cp)
}

func (t *sessionGPUTimer) beginComputePass(enc *wgpu.CommandEncoder, desc *wgpu.ComputePassDescriptor, stage gpuTimingStage) (*wgpu.ComputePassEncoder, error) {
	if !t.active() || t.usedPasses >= gpuTimerMaxPasses {
		return enc.BeginComputePass(desc)
	}
	slot := t.usedPasses
	t.usedPasses++
	t.stages[slot] = stage
	t.written[slot] = true
	var cp wgpu.ComputePassDescriptor
	if desc != nil {
		cp = *desc
	}
	cp.TimestampWrites = &t.computeW[slot]
	return enc.BeginComputePass(&cp)
}

func (t *sessionGPUTimer) resolve(dev *wgpu.Device, enc *wgpu.CommandEncoder) {
	if !t.active() {
		return
	}
	used := t.usedPasses
	t.usedPasses = 0
	if enc == nil || used == 0 {
		clear(t.written[:])
		return
	}
	t.poll(dev)
	slotIdx := -1
	for i := range t.slots {
		if t.slots[i].state == gpuSlotFree {
			slotIdx = i
			break
		}
	}
	if slotIdx >= 0 {
		s := &t.slots[slotIdx]
		s.passes = used
		copy(s.stages[:used], t.stages[:used])
		copy(s.written[:used], t.written[:used])
		bytes := uint64(16 * used)
		enc.ResolveQuerySet(t.querySet, 0, uint32(2*used), t.resolveBuf, 0)
		enc.CopyBufferToBuffer(t.resolveBuf, 0, s.buf, 0, bytes)
		s.state = gpuSlotResolved
	}
	clear(t.written[:])
}

func (t *sessionGPUTimer) markSubmitted() {
	if !t.active() {
		return
	}
	for i := range t.slots {
		s := &t.slots[i]
		if s.state != gpuSlotResolved {
			continue
		}
		pending, err := s.buf.MapAsync(wgpu.MapModeRead, 0, uint64(16*s.passes))
		if err != nil {
			s.state = gpuSlotFree
			continue
		}
		s.state = gpuSlotMapping
		s.pending = pending
	}
}

func (t *sessionGPUTimer) poll(dev *wgpu.Device) {
	if !t.active() || dev == nil {
		return
	}
	anyMapping := false
	for i := range t.slots {
		if t.slots[i].state == gpuSlotMapping {
			anyMapping = true
			break
		}
	}
	if !anyMapping {
		return
	}
	dev.Poll(wgpu.PollPoll)
	for i := range t.slots {
		s := &t.slots[i]
		if s.state != gpuSlotMapping {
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
					t.rawTicks[k] = binary.LittleEndian.Uint64(b[8*k:])
				}
				t.recordSample(s.passes, s.stages[:s.passes], s.written[:s.passes])
				rng.Release()
			}
			_ = s.buf.Unmap()
		}
		s.state = gpuSlotFree
	}
}

func (t *sessionGPUTimer) recordSample(nPasses int, stages []gpuTimingStage, written []bool) {
	var stageDur [4]time.Duration
	anyValid := false
	for p := range nPasses {
		if !written[p] {
			continue
		}
		t0, t1 := t.rawTicks[2*p], t.rawTicks[2*p+1]
		if t1 < t0 {
			continue
		}
		ns := time.Duration(float64(t1-t0) * float64(t.periodNs))
		if int(stages[p]) < len(stageDur) {
			stageDur[stages[p]] += ns
			anyValid = true
		}
	}
	if !anyValid {
		return
	}
	total := stageDur[0] + stageDur[1] + stageDur[2] + stageDur[3]
	idx := t.ringHead
	for k := range 4 {
		t.ring[k][idx] = stageDur[k]
	}
	t.ring[4][idx] = total
	t.ringHead = (t.ringHead + 1) % gpuTimerWindow
	if t.ringCount < gpuTimerWindow {
		t.ringCount++
	}
}

func (t *sessionGPUTimer) median(k int) time.Duration {
	if t.ringCount == 0 {
		return 0
	}
	buf := t.ringScratch[:t.ringCount]
	copy(buf, t.ring[k][:t.ringCount])
	slices.Sort(buf)
	return buf[t.ringCount/2]
}

func (t *sessionGPUTimer) times(dev *wgpu.Device) GPUPassTimes {
	if !t.active() {
		return GPUPassTimes{}
	}
	t.poll(dev)
	return GPUPassTimes{
		Compute: t.median(int(gpuStageCompute)),
		Shadow:  t.median(int(gpuStageShadow)),
		Scene:   t.median(int(gpuStageScene)),
		Post:    t.median(int(gpuStagePost)),
		Total:   t.median(4),
	}
}
