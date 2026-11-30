// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package demo

import (
	"testing"

	"github.com/gogpu/gputypes"
	gpuimage "nimbleterminal.dev/ntgpuimage"
)

// Every demo draws, on the GPU, the picture it drew when its reference was
// recorded. The software references cannot see a fault that is the GPU's
// alone, such as the order it draws in or a pass that never runs.
//
// Metal provides the shared references. On GB10 Vulkan the fur cutout and
// anisotropic checker floor have their own references at the same tolerance.
//
//	go -C examples/demos test -tags webgpu ./internal/demo -run TestGPUDemosMatchReference -update-reference
func TestGPUDemosMatchReference(t *testing.T) {
	// Use the renderer's adapter preference when selecting the reference set.
	probe, err := gpuimage.New(t.Context(), gpuimage.Options{PowerPreference: gputypes.PowerPreferenceHighPerformance})
	if err != nil {
		t.Fatal(err)
	}
	info := probe.AdapterInfo()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	if info.DeviceType == gputypes.DeviceTypeCPU {
		t.Fatalf("GPU reference test selected CPU adapter %q", info.Name)
	}
	var overrides map[string]string
	if info.Backend == gputypes.BackendVulkan && info.Name == "NVIDIA GB10" {
		overrides = map[string]string{"fur": "reference-gpu-gb10", "mipmaps": "reference-gpu-gb10"}
	}
	t.Logf("GPU reference adapter: %s (%v)", info.Name, info.Backend)
	matchReference(t, "gpu", "reference-gpu", overrides)
}
