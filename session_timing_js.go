// Copyright (c) 2026 Neomantra Corp.

//go:build (js && wasm) || tinygo

package nt3d

import "github.com/gogpu/wgpu"

type sessionGPUTimer struct{}

func deviceSupportsGPUTiming(_ *wgpu.Device) bool { return false }

func (t *sessionGPUTimer) active() bool                                   { return false }
func (t *sessionGPUTimer) enable(_ *wgpu.Device) error                    { return nil }
func (t *sessionGPUTimer) close()                                         {}
func (t *sessionGPUTimer) retake()                                        {}
func (t *sessionGPUTimer) resolve(_ *wgpu.Device, _ *wgpu.CommandEncoder) {}
func (t *sessionGPUTimer) markSubmitted()                                 {}
func (t *sessionGPUTimer) times(_ *wgpu.Device) GPUPassTimes              { return GPUPassTimes{} }

func (t *sessionGPUTimer) beginRenderPass(enc *wgpu.CommandEncoder, desc *wgpu.RenderPassDescriptor, _ gpuTimingStage) (*wgpu.RenderPassEncoder, error) {
	return enc.BeginRenderPass(desc)
}

func (t *sessionGPUTimer) beginComputePass(enc *wgpu.CommandEncoder, desc *wgpu.ComputePassDescriptor, _ gpuTimingStage) (*wgpu.ComputePassEncoder, error) {
	return enc.BeginComputePass(desc)
}
