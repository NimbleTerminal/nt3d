// Copyright (c) 2026 Neomantra Corp.

package nt3dwebxr

import (
	"math"
	"testing"

	"nimbleterminal.dev/nt3d"
)

// A GPU compositor may request more pixels for one eye than Scene.Frame
// permits. Render the whole field of view at a proportional size.
func TestViewportFitsFrameArea(t *testing.T) {
	for _, size := range [][2]int{{4096, 2160}, {240, 180}, {4096, 4096}, {4338, 3478}, {3478, 4338}, {2147483647, 2147483647}} {
		w, h := size[0], size[1]
		gotW, gotH := fitViewport(w, h, 8192)
		if gotW < 1 || gotH < 1 || gotW > w || gotH > h || gotW > nt3d.MaxFramePixels/gotH {
			t.Errorf("%dx%d viewport produced %dx%d, outside the frame budget", w, h, gotW, gotH)
			continue
		}
		if w <= nt3d.MaxFramePixels/h && (gotW != w || gotH != h) {
			t.Errorf("changed fitting viewport %v", size)
		}
		scale := math.Sqrt(float64(nt3d.MaxFramePixels) / (float64(w) * float64(h)))
		if scale < 1 && (math.Abs(float64(gotW)-float64(w)*scale) > 1 || math.Abs(float64(gotH)-float64(h)*scale) > 1) {
			t.Errorf("lost aspect or undersized %v: %dx%d", size, gotW, gotH)
		}
	}
}

// Narrow and wide views can hit the device texture limit before the area
// limit. The software renderer uses the same operation with its 256px cap.
func TestViewportFitsSideLimitAndSkipsEmptyViews(t *testing.T) {
	for _, tc := range []struct{ w, h, limit, wantW, wantH int }{
		{9000, 90, 8192, 8192, 81}, {1000, 2000, 256, 128, 256},
		{1, 2147483647, 4096, 1, 4096}, {0, 3200, 8192, 0, 0}, {3200, 0, 8192, 0, 0},
	} {
		w, h := fitViewport(tc.w, tc.h, tc.limit)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("%+v produced %dx%d", tc, w, h)
		}
	}
}
