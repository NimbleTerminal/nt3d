// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import "testing"

// A window asked for nothing draws straight into its surface, at exactly
// the surface's size: no pixel is lost to rounding, and there is no second
// pass.
func TestWindowDrawsIntoItsSurfaceUnlessAskedForFewerPixels(t *testing.T) {
	for _, scale := range []float64{1, 1.5, 2} {
		v, scaled := windowViewport(1921, 1281, scale, Options{})
		if scaled {
			t.Fatalf("scale factor %v: a window asked for nothing draws through a second pass (%+v)", scale, v)
		}
	}
	if _, scaled := windowViewport(1920, 1280, 2, Options{RenderScale: 1}); scaled {
		t.Fatal("a render scale of 1 draws through a second pass")
	}
}

// A render scale or a pixel budget makes the target smaller than the
// surface, as it does in a page: the same arithmetic, on the window's size
// in points and its scale factor.
func TestWindowRenderScaleAndPixelBudgetShrinkTheTarget(t *testing.T) {
	v, scaled := windowViewport(1920, 1280, 2, Options{RenderScale: 0.5})
	if !scaled {
		t.Fatal("a render scale of 0.5 draws straight into the surface")
	}
	size, err := Fit(v)
	if err != nil {
		t.Fatal(err)
	}
	if size.Width != 960 || size.Height != 640 || size.ScaleX != 1 {
		t.Fatalf("half of 1920x1280 at factor 2 is %+v, want 960x640 at one pixel a point", size)
	}
	// A point on the window maps into the smaller target.
	if x, y := size.TargetPixel(480, 320); x != 480 || y != 320 {
		t.Fatalf("the window's middle is pixel %d,%d of the target, want 480,320", x, y)
	}

	v, scaled = windowViewport(1920, 1280, 2, Options{PixelBudget: 600_000})
	if !scaled {
		t.Fatal("a pixel budget below the surface's pixels draws straight into the surface")
	}
	if size, err = Fit(v); err != nil {
		t.Fatal(err)
	}
	if got := size.Width * size.Height; got > 600_000 || got < 500_000 {
		t.Fatalf("a budget of 600000 pixels gives %dx%d", size.Width, size.Height)
	}
	if _, scaled := windowViewport(1920, 1280, 2, Options{PixelBudget: 5_000_000}); scaled {
		t.Fatal("a pixel budget above the surface's pixels draws through a second pass")
	}
}
