// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"testing"
	"time"

	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

// The example, built for the browser and loaded in a headless Chrome, draws
// a video element's frames: the page plays a stream it animates, the app
// copies each frame into a texture on the GPU (wgpu's
// Queue.CopyExternalImageToTexture) and nt3d samples it. The picture's middle
// changes color as the video does, no copy is refused once the video plays,
// and nothing fails. This is the one test that runs that copy for real.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAVideosFrames(t *testing.T) {
	// Straight from the video element, and by way of a 2D canvas, as a
	// camera's frames go.
	for _, address := range []string{"/", "/?canvas"} {
		t.Run(address, func(t *testing.T) { drawsAVideosFrames(t, address) })
	}
}

func drawsAVideosFrames(t *testing.T, address string) {
	page := nt3dbrowsertest.New(t)
	page.Build()
	page.Copy("web/index.html", "web/video.js")

	type report struct {
		Video struct{ Width, Height int }
		App   struct {
			Frames, Refused int
			Texture         []int
		}
		ColorsAtTheMiddle int
		Errors            []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, address, "90 frames", 90*time.Second) {
		page.CheckErrors(rep.Errors, rep.App.Frames)
		if rep.App.Frames < 90 {
			continue
		}
		if rep.Video.Width != 320 || rep.Video.Height != 240 || len(rep.App.Texture) != 2 || rep.App.Texture[0] != 320 || rep.App.Texture[1] != 240 {
			t.Fatalf("a %dx%d video was copied into a texture of %v, want 320x240 for both", rep.Video.Width, rep.Video.Height, rep.App.Texture)
		}
		if rep.App.Refused > 5 {
			if page.Software() && rep.App.Refused == rep.App.Frames {
				page.Unavailable("software fallback WebGPU adapter refused CopyExternalImageToTexture")
			}
			t.Fatalf("%d of %d copies were refused", rep.App.Refused, rep.App.Frames)
		}
		if rep.ColorsAtTheMiddle < 3 {
			t.Fatalf("after %d frames the middle of the picture has been %d colors: it does not follow the video", rep.App.Frames, rep.ColorsAtTheMiddle)
		}
		return
	}
}
