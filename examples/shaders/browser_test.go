// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"nimbleterminal.dev/nt3d/examples/demos/gallery"
	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

// The example, built for the browser and loaded in a headless Chrome, draws
// every gallery demo in every variant, and the browser's WGSL compiler and
// its device accept every shader and pipeline they are asked for. Chrome's
// compiler rejects some WGSL the native one accepts, so this is where a
// shader change first meets a browser.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserCompilesEveryDemosShaders(t *testing.T) {
	page := nt3dbrowsertest.New(t)
	page.Build()
	page.Copy("web/index.html", "web/shaders.js")

	type report struct {
		Done  bool
		GPU   nt3dbrowsertest.GPU
		Demos []struct {
			Name      string
			Modules   int
			Pipelines int
			Problems  []string
		}
		Errors []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/", "the whole walk", 4*time.Minute) {
		page.CheckGPU(rep.GPU, rep.Errors)
		problems := slices.Clone(rep.Errors)
		for _, d := range rep.Demos {
			problems = append(problems, d.Problems...)
		}
		drawn := len(rep.Demos)
		if drawn == 1 && !rep.Done {
			drawn = 0
		}
		page.CheckDevice(problems, drawn)
		for _, d := range rep.Demos {
			if len(d.Problems) > 0 {
				t.Errorf("%s: %s", d.Name, strings.Join(d.Problems, "\n\t"))
			}
		}
		if len(rep.Errors) > 0 {
			t.Errorf("the page reported errors: %v", rep.Errors)
		}
		if t.Failed() {
			return
		}
		if !rep.Done {
			continue
		}
		if want := len(gallery.Names()); len(rep.Demos) != want {
			t.Fatalf("%d demos drawn, want %d", len(rep.Demos), want)
		}
		for _, d := range rep.Demos {
			if d.Modules == 0 || d.Pipelines == 0 {
				t.Errorf("%s asked for %d shaders and %d pipelines: it drew nothing", d.Name, d.Modules, d.Pipelines)
			}
		}
		return
	}
}
