// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

func gpuSessionBufferBytes(s *GPUSession) uint64 {
	var total uint64
	sh := s.g.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	for _, sg := range sh.geometries {
		for _, b := range sg.batches {
			total += b.size
		}
		total += sg.sh.size + sg.sprite.size + sg.axes.size + sg.shBytes.size + sg.order.size
	}
	return total
}

// TestGPUCityFrameCostBaseline measures the 4,081-node city scene on a real GPU
// session so before-and-after numbers for first-frame environment upload,
// Scene.Frame, GPUSession.Encode, per-frame allocations, 90%-hidden subtrees,
// first-shown preloaded district, GPU buffer bytes, and Go heap are reproducible.
func TestGPUCityFrameCostBaseline(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	s, err := NewGPUSession(dev)
	check(t, err)
	defer s.Close()
	s.g.measureTimings = true

	const w, h = 1280, 720
	const format = gputypes.TextureFormatRGBA8Unorm
	_, colorView := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: colorView, Format: format, Width: w, Height: h}

	runtime.GC()
	cm := buildCityMeasureScene(t, true)
	// Start with preloadDist (204 nodes, moved in front of camera) hidden so we
	// can measure first-shown frame time after steady state.
	check(t, cm.scene.SetTransform(cm.preloadDist, cm.districtsTransformInView()))
	check(t, cm.scene.SetVisible(cm.preloadDist, false))

	runtime.GC()
	var memBeforeUpload runtime.MemStats
	runtime.ReadMemStats(&memBeforeUpload)

	// 1. First frame (includes 2048×1024 EnvironmentBackgroundOnly upload + initial meshes):
	tFirst := time.Now()
	f0, err := cm.scene.Frame(cm.camera, w, h)
	check(t, err)
	check(t, s.Render(f0, target))
	firstFrameMs := float64(time.Since(tFirst).Microseconds()) / 1000.0

	// Settle for 5 frames, then measure 25 steady frames:
	for range 5 {
		f, err := cm.scene.Frame(cm.camera, w, h)
		check(t, err)
		check(t, s.Render(f, target))
	}

	const sampleFrames = 25
	frameTimes := make([]float64, sampleFrames)
	encodeTimes := make([]float64, sampleFrames)
	texTimes := make([]float64, sampleFrames)
	planTimes := make([]float64, sampleFrames)
	geomTimes := make([]float64, sampleFrames)
	passTimes := make([]float64, sampleFrames)
	var memStart, memEnd runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memStart)
	for i := range sampleFrames {
		tf := time.Now()
		f, err := cm.scene.Frame(cm.camera, w, h)
		check(t, err)
		frameTimes[i] = float64(time.Since(tf).Microseconds()) / 1000.0

		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		te := time.Now()
		check(t, s.Encode(f, enc, target))
		encodeTimes[i] = float64(time.Since(te).Microseconds()) / 1000.0
		texTimes[i] = float64(s.g.lastTimings.textures.Microseconds()) / 1000.0
		planTimes[i] = float64(s.g.lastTimings.plan.Microseconds()) / 1000.0
		geomTimes[i] = float64(s.g.lastTimings.geometry.Microseconds()) / 1000.0
		passTimes[i] = float64(s.g.lastTimings.passes.Microseconds()) / 1000.0
		cb, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cb)
		check(t, err)
		s.MarkSubmitted()
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cb)
	}
	runtime.ReadMemStats(&memEnd)
	slices.Sort(frameTimes)
	slices.Sort(encodeTimes)
	slices.Sort(texTimes)
	slices.Sort(planTimes)
	slices.Sort(geomTimes)
	slices.Sort(passTimes)
	allocBytesPerFrame := float64(memEnd.TotalAlloc-memStart.TotalAlloc) / sampleFrames
	allocsPerFrame := float64(memEnd.Mallocs-memStart.Mallocs) / sampleFrames

	// 2. First-shown frame time when unhiding preloadDist (204 nodes) mid-flight:
	check(t, cm.scene.SetVisible(cm.preloadDist, true))
	tShown := time.Now()
	fShown, err := cm.scene.Frame(cm.camera, w, h)
	check(t, err)
	encShown, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	tEncShown := time.Now()
	check(t, s.Encode(fShown, encShown, target))
	encShownMs := float64(time.Since(tEncShown).Microseconds()) / 1000.0
	firstShownTotalMs := float64(time.Since(tShown).Microseconds()) / 1000.0
	cbShown, err := encShown.Finish()
	check(t, err)
	_, err = dev.Queue().Submit(cbShown)
	check(t, err)
	s.MarkSubmitted()
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cbShown)

	gpuBufMB := float64(gpuSessionBufferBytes(s)) / (1 << 20)
	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)

	// 3. Measure Scene.Frame + Encode with 90% of districts hidden (districts 2..19):
	for i := 2; i < len(cm.districts); i++ {
		check(t, cm.scene.SetVisible(cm.districts[i], false))
	}
	hiddenFrameTimes := make([]float64, sampleFrames)
	hiddenEncodeTimes := make([]float64, sampleFrames)
	for i := range sampleFrames {
		tf := time.Now()
		f, err := cm.scene.Frame(cm.camera, w, h)
		check(t, err)
		hiddenFrameTimes[i] = float64(time.Since(tf).Microseconds()) / 1000.0

		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		te := time.Now()
		check(t, s.Encode(f, enc, target))
		hiddenEncodeTimes[i] = float64(time.Since(te).Microseconds()) / 1000.0
		cb, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cb)
		check(t, err)
		s.MarkSubmitted()
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cb)
	}
	slices.Sort(hiddenFrameTimes)
	slices.Sort(hiddenEncodeTimes)

	t.Logf("BASELINE (4,081 nodes): firstFrame=%.1f ms | steady Frame=%.2f ms, Encode=%.2f ms (textures=%.2f, geom=%.2f, plan=%.2f, passes=%.2f), alloc=%.2f MB/frame (%.0f allocs/frame) | 90%%-hidden Frame=%.2f ms, Encode=%.2f ms | firstShown=%.2f ms (Encode=%.2f ms) | gpuBuffers=%.1f MB, liveHeap=%.1f MB (peakSys=%.1f MB)",
		firstFrameMs,
		frameTimes[sampleFrames/2], encodeTimes[sampleFrames/2],
		texTimes[sampleFrames/2], geomTimes[sampleFrames/2], planTimes[sampleFrames/2], passTimes[sampleFrames/2],
		allocBytesPerFrame/(1<<20), allocsPerFrame,
		hiddenFrameTimes[sampleFrames/2], hiddenEncodeTimes[sampleFrames/2],
		firstShownTotalMs, encShownMs,
		gpuBufMB,
		float64(memAfter.HeapAlloc)/(1<<20), float64(memAfter.HeapSys)/(1<<20),
	)
}

// TestGPUCityFrameCostOptimized measures the same 4,081-node city scene using
// Scene.FrameInto (SkipHidden + SkipCulled), Scene.UploadFrame + GPUSession.Upload
// ahead of unhiding the preloaded district, lazy background-only environment
// upload, and GPUSession.SetReleaseCPU(true).
func TestGPUCityFrameCostOptimized(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	s, err := NewGPUSession(dev)
	check(t, err)
	defer s.Close()
	s.SetReleaseCPU(true)
	s.g.measureTimings = true

	const w, h = 1280, 720
	const format = gputypes.TextureFormatRGBA8Unorm
	_, colorView := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: colorView, Format: format, Width: w, Height: h}

	runtime.GC()
	cm := buildCityMeasureScene(t, true)
	check(t, cm.scene.SetTransform(cm.preloadDist, cm.districtsTransformInView()))
	check(t, cm.scene.SetVisible(cm.preloadDist, false))

	opts := FrameOptions{SkipHidden: true, SkipCulled: true}
	var draws []Draw

	// 1. First frame (with lazy EnvironmentBackgroundOnly + drawn-only uploads):
	tFirst := time.Now()
	f0, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
	check(t, err)
	draws = f0.Draws
	check(t, s.Render(f0, target))
	firstFrameMs := float64(time.Since(tFirst).Microseconds()) / 1000.0
	f0 = Frame{}

	// Upload the hidden preload district ahead of time in budgeted slices:
	uf, err := cm.scene.UploadFrame(nil, cm.preloadDist)
	check(t, err)
	for {
		_, rem, err := s.Upload(uf, 4<<20)
		check(t, err)
		if rem == 0 {
			break
		}
	}
	uf = Frame{}

	// Settle for 5 frames so reused buffers reach steady state:
	for range 5 {
		f, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
		check(t, err)
		draws = f.Draws
		check(t, s.Render(f, target))
	}

	const sampleFrames = 25
	frameTimes := make([]float64, sampleFrames)
	encodeTimes := make([]float64, sampleFrames)
	texTimes := make([]float64, sampleFrames)
	planTimes := make([]float64, sampleFrames)
	geomTimes := make([]float64, sampleFrames)
	passTimes := make([]float64, sampleFrames)
	var memStart, memEnd runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memStart)
	for i := range sampleFrames {
		tf := time.Now()
		f, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
		check(t, err)
		draws = f.Draws
		frameTimes[i] = float64(time.Since(tf).Microseconds()) / 1000.0

		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		te := time.Now()
		check(t, s.Encode(f, enc, target))
		encodeTimes[i] = float64(time.Since(te).Microseconds()) / 1000.0
		texTimes[i] = float64(s.g.lastTimings.textures.Microseconds()) / 1000.0
		planTimes[i] = float64(s.g.lastTimings.plan.Microseconds()) / 1000.0
		geomTimes[i] = float64(s.g.lastTimings.geometry.Microseconds()) / 1000.0
		passTimes[i] = float64(s.g.lastTimings.passes.Microseconds()) / 1000.0
		cb, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cb)
		check(t, err)
		s.MarkSubmitted()
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cb)
	}
	runtime.ReadMemStats(&memEnd)
	slices.Sort(frameTimes)
	slices.Sort(encodeTimes)
	slices.Sort(texTimes)
	slices.Sort(planTimes)
	slices.Sort(geomTimes)
	slices.Sort(passTimes)
	allocBytesPerFrame := float64(memEnd.TotalAlloc-memStart.TotalAlloc) / sampleFrames
	allocsPerFrame := float64(memEnd.Mallocs-memStart.Mallocs) / sampleFrames

	// 2. First-shown frame time when unhiding preloadDist (204 nodes, already uploaded ahead):
	check(t, cm.scene.SetVisible(cm.preloadDist, true))
	tShown := time.Now()
	fShown, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
	check(t, err)
	draws = fShown.Draws
	encShown, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	tEncShown := time.Now()
	check(t, s.Encode(fShown, encShown, target))
	encShownMs := float64(time.Since(tEncShown).Microseconds()) / 1000.0
	firstShownTotalMs := float64(time.Since(tShown).Microseconds()) / 1000.0
	cbShown, err := encShown.Finish()
	check(t, err)
	_, err = dev.Queue().Submit(cbShown)
	check(t, err)
	s.MarkSubmitted()
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cbShown)
	fShown = Frame{}

	// One more frame so draws holds post-release slice headers, then GC:
	fPost, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
	check(t, err)
	draws = fPost.Draws
	fPost = Frame{}

	gpuBufMB := float64(gpuSessionBufferBytes(s)) / (1 << 20)
	releasedCPUMB := float64(s.ReleasedCPUBytes()) / (1 << 20)
	runtime.GC()
	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)

	// 3. Measure FrameInto + Encode with 90% of districts hidden (districts 2..19):
	for i := 2; i < len(cm.districts); i++ {
		check(t, cm.scene.SetVisible(cm.districts[i], false))
	}
	hiddenFrameTimes := make([]float64, sampleFrames)
	hiddenEncodeTimes := make([]float64, sampleFrames)
	for i := range sampleFrames {
		tf := time.Now()
		f, err := cm.scene.FrameInto(draws, cm.camera, w, h, opts)
		check(t, err)
		draws = f.Draws
		hiddenFrameTimes[i] = float64(time.Since(tf).Microseconds()) / 1000.0

		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		te := time.Now()
		check(t, s.Encode(f, enc, target))
		hiddenEncodeTimes[i] = float64(time.Since(te).Microseconds()) / 1000.0
		cb, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cb)
		check(t, err)
		s.MarkSubmitted()
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cb)
	}
	slices.Sort(hiddenFrameTimes)
	slices.Sort(hiddenEncodeTimes)

	totalSteadyMs := frameTimes[sampleFrames/2] + encodeTimes[sampleFrames/2]
	t.Logf("OPTIMIZED (4,081 nodes): firstFrame=%.1f ms | steady FrameInto=%.3f ms + Encode=%.3f ms = %.3f ms (textures=%.3f, geom=%.3f, plan=%.3f, passes=%.3f), alloc=%.1f B/frame (%.1f allocs/frame) | 90%%-hidden FrameInto=%.3f ms, Encode=%.3f ms | firstShown=%.2f ms (Encode=%.2f ms) | gpuBuffers=%.1f MB, releasedCPU=%.1f MB, liveHeap=%.1f MB (peakSys=%.1f MB)",
		firstFrameMs,
		frameTimes[sampleFrames/2], encodeTimes[sampleFrames/2], totalSteadyMs,
		texTimes[sampleFrames/2], geomTimes[sampleFrames/2], planTimes[sampleFrames/2], passTimes[sampleFrames/2],
		allocBytesPerFrame, allocsPerFrame,
		hiddenFrameTimes[sampleFrames/2], hiddenEncodeTimes[sampleFrames/2],
		firstShownTotalMs, encShownMs,
		gpuBufMB, releasedCPUMB,
		float64(memAfter.HeapAlloc)/(1<<20), float64(memAfter.HeapSys)/(1<<20),
	)
	if os.Getenv("NT3D_GPU_BENCH") == "1" && totalSteadyMs >= 5.0 {
		t.Errorf("steady FrameInto + Encode = %.2f ms, want < 5.0 ms", totalSteadyMs)
	}
}
