// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

// Built for Go WebAssembly and loaded in a headless Chrome with WebGPU,
// examples/globe compiles the globe and ground shaders cleanly through Tint,
// streams tiles from a PMTiles v3 archive, and draws a non-blank orbit frame
// within the pipeline budget.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
	testBrowserDraws(t, (*nt3dbrowsertest.Page).Build)
}

// Built with TinyGo (-gc=boehm -no-debug) when tinygo is installed,
// examples/globe loads in a headless Chrome and draws a non-blank frame
// without error.
func TestBrowserTinyGoDrawsAFrameThatIsNotBlank(t *testing.T) {
	testBrowserDraws(t, (*nt3dbrowsertest.Page).BuildTinyGo)
}

func testBrowserDraws(t *testing.T, build func(*nt3dbrowsertest.Page)) {
	page := nt3dbrowsertest.New(t)
	build(page)
	page.Copy("web/index.html", "web/globe.js", "web/manifest.webmanifest", "web/icon.png")

	// Write synthetic surface and lights PMTiles v3 archives into the served
	// site directory to exercise PMTiles streaming in the browser too.
	surfTile := tinySolidPNG(t, color.RGBA{R: 56, G: 132, B: 196, A: 255})
	lightTile := tinySolidPNG(t, color.RGBA{R: 255, G: 210, B: 120, A: 255})
	surfPM := buildTestPMTilesV3(t, true, false, map[[3]int][]byte{
		{2, 1, 1}: surfTile,
	})
	lightPM := buildTestPMTilesV3(t, false, false, map[[3]int][]byte{
		{2, 1, 1}: lightTile,
	})
	page.Write("surface.pmtiles", surfPM)
	page.Write("lights.pmtiles", lightPM)

	type report struct {
		Frames         int
		Pipelines      int
		Pixels         *struct{ Colors int }
		GPU            nt3dbrowsertest.GPU
		ShaderMessages []string
		Errors         []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/?cold&surface=surface.pmtiles&lights=lights.pmtiles", "a picture", 90*time.Second) {
		page.CheckGPU(rep.GPU, rep.Errors)
		if len(rep.Errors) > 0 {
			t.Logf("the browser says of the shaders: %v", rep.ShaderMessages)
		}
		page.CheckErrors(rep.Errors, rep.Frames)
		if rep.Pixels == nil {
			continue
		}
		if rep.Frames < 30 || rep.Pixels.Colors < 4 {
			t.Fatalf("after %d frames the picture has %d colors: expected colorful globe picture", rep.Frames, rep.Pixels.Colors)
		}
		if rep.Pipelines <= 0 || rep.Pipelines > 8 {
			t.Fatalf("browser compiled %d GPU pipelines; expected small warmed budget (<= 8)", rep.Pipelines)
		}
		return
	}
}

func tinySolidPNG(t *testing.T, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
