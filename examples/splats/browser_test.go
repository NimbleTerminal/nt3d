// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"testing"
	"time"

	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

// The example, built for the browser and loaded in a headless Chrome, draws
// a synthetic cloud through the host: the page reports frames, a picture of
// more than one color, the splats it loaded and drew, and no error. It runs
// the splat shaders through a browser's compiler, and the page's readout
// from the app's side to the report.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
	page := splatsPage(t)
	type report struct {
		App    struct{ Frames, Loaded, Drawn int }
		Pixels *struct{ Colors int }
		GPU    nt3dbrowsertest.GPU
		Errors []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/?n=20000", "a picture", 90*time.Second) {
		page.CheckGPU(rep.GPU, rep.Errors)
		page.CheckErrors(rep.Errors, rep.App.Frames)
		if rep.Pixels == nil {
			continue // The first frame's report: the picture is sampled later.
		}
		if rep.App.Frames < 30 || rep.Pixels.Colors < 2 {
			t.Fatalf("after %d frames the picture has %d colors: it is blank", rep.App.Frames, rep.Pixels.Colors)
		}
		if rep.App.Loaded != 20000 || rep.App.Drawn < 1 || rep.App.Drawn > 20000 {
			t.Fatalf("the page reports %d splats loaded and %d drawn, want 20000 loaded", rep.App.Loaded, rep.App.Drawn)
		}
		return
	}
}

// The city mode, built for the browser and loaded with ?city&bench in a
// headless Chrome, draws the 4,081-node normal-mapped city scene with its
// background sky and reports first-frame, first-shown, per-frame Scene.Frame
// and GPUSession.Encode CPU times, and Go heap megabytes.
func TestBrowserDrawsCitySceneAndReportsCosts(t *testing.T) {
	page := splatsPage(t)
	type report struct {
		App struct {
			Frames        int
			CityMadeMs    float64
			FirstFrameMs  float64
			FirstShownMs  float64
			ReleasedCPUMB float64
			Bench         []result
			BenchDone     bool
		}
		Pixels *struct{ Colors int }
		GPU    nt3dbrowsertest.GPU
		Wasm   struct{ MemoryBytes int64 }
		Errors []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/?city&bench", "a finished city bench", 90*time.Second) {
		page.CheckGPU(rep.GPU, rep.Errors)
		page.CheckErrors(rep.Errors, rep.App.Frames)
		if !rep.App.BenchDone {
			continue
		}
		if len(rep.App.Bench) == 0 {
			t.Fatalf("city bench reported done with empty results")
		}
		res := rep.App.Bench[0]
		if rep.Pixels != nil && rep.Pixels.Colors < 2 {
			t.Fatalf("city picture has %d colors: it is blank", rep.Pixels.Colors)
		}
		t.Logf("BROWSER CITY (4,081 nodes): cityMade=%.1f ms, firstFrame=%.1f ms, firstShown=%.2f ms, releasedCPU=%.1f MB | fps=%.1f, median=%.2f ms, p95=%.2f ms, worst=%.2f ms | Frame=%.2f ms, Encode=%.2f ms | heap=%.1f MB, wasmMem=%.1f MB",
			rep.App.CityMadeMs, rep.App.FirstFrameMs, rep.App.FirstShownMs, rep.App.ReleasedCPUMB,
			res.FPS, res.MedianMs, res.P95Ms, res.WorstMs,
			res.FrameMs, res.EncodeMs, res.HeapMB, float64(rep.Wasm.MemoryBytes)/(1<<20),
		)
		return
	}
}

func splatsPage(t *testing.T) *nt3dbrowsertest.Page {
	t.Helper()
	page := nt3dbrowsertest.New(t)
	page.Build()
	page.Copy("web/index.html", "web/splats.js", "web/manifest.webmanifest", "web/icon.png")
	return page
}
