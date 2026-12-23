// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"testing"
	"time"

	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

// The example, built for the browser and loaded in a headless Chrome,
// draws through the host: the page reports frames, a picture of more than
// one color, and no error. This is the one test that runs the browser half
// of the host, the canvas, the surface and the frame loop, for real.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
	testBrowserDraws(t, (*nt3dbrowsertest.Page).Build)
}

// Built with TinyGo (-gc=boehm -no-debug) when tinygo is installed, the same
// example loads in a headless Chrome and draws a non-blank frame without error.
func TestBrowserTinyGoDrawsAFrameThatIsNotBlank(t *testing.T) {
	testBrowserDraws(t, (*nt3dbrowsertest.Page).BuildTinyGo)
}

func testBrowserDraws(t *testing.T, build func(*nt3dbrowsertest.Page)) {
	page := nt3dbrowsertest.New(t)
	build(page)
	page.Copy("web/index.html", "web/canvas.js")

	type report struct {
		Frames int
		Pixels *struct{ Colors int }
		GPU    nt3dbrowsertest.GPU
		Errors []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/", "a picture", 90*time.Second) {
		page.CheckGPU(rep.GPU, rep.Errors)
		page.CheckErrors(rep.Errors, rep.Frames)
		if rep.Pixels == nil {
			continue // The first frame's report: the picture is sampled later.
		}
		if rep.Frames < 30 || rep.Pixels.Colors < 2 {
			t.Fatalf("after %d frames the picture has %d colors: it is blank", rep.Frames, rep.Pixels.Colors)
		}
		return
	}
}
