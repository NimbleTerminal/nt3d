// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"math"
	"testing"
)

func fit(t *testing.T, v Viewport) Size {
	t.Helper()
	s, err := Fit(v)
	if err != nil {
		t.Fatalf("Fit(%+v): %v", v, err)
	}
	return s
}

// With nothing else asked, the target has every pixel the display has: the
// CSS size times the pixel ratio.
func TestFitFillsTheDisplay(t *testing.T) {
	s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3})
	if s.Width != 1320 || s.Height != 2226 || s.ScaleX != 3 || s.ScaleY != 3 {
		t.Fatalf("got %+v, want 1320x2226 at 3 pixels a CSS pixel", s)
	}
	// A zero pixel ratio and render scale mean 1.
	if s := fit(t, Viewport{Width: 800, Height: 600}); s.Width != 800 || s.Height != 600 {
		t.Fatalf("got %+v, want 800x600", s)
	}
}

// A render scale draws that fraction of the pixels each way, for the
// display to scale up.
func TestFitRenderScale(t *testing.T) {
	s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3, RenderScale: 0.5})
	if s.Width != 660 || s.Height != 1113 || s.ScaleX != 1.5 || s.ScaleY != 1.5 {
		t.Fatalf("got %+v, want 660x1113 at 1.5 pixels a CSS pixel", s)
	}
}

// A pixel budget is never exceeded, is nearly used, and keeps the shape.
func TestFitPixelBudget(t *testing.T) {
	for _, budget := range []int{1_000_000, 250_000, 5000, 7} {
		s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3, PixelBudget: budget})
		pixels := s.Width * s.Height
		if pixels > budget {
			t.Errorf("budget %d: %dx%d is %d pixels", budget, s.Width, s.Height, pixels)
		}
		if budget >= 5000 && float64(pixels) < 0.97*float64(budget) {
			t.Errorf("budget %d: %dx%d uses only %d pixels", budget, s.Width, s.Height, pixels)
		}
		if budget >= 5000 {
			if got, want := float64(s.Width)/float64(s.Height), 440.0/742; math.Abs(got/want-1) > 0.02 {
				t.Errorf("budget %d: %dx%d has shape %.3f, want %.3f", budget, s.Width, s.Height, got, want)
			}
		}
		if s.Width < 1 || s.Height < 1 {
			t.Errorf("budget %d: %dx%d", budget, s.Width, s.Height)
		}
	}
	// A budget larger than the display changes nothing.
	if s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3, PixelBudget: 50_000_000}); s.Width != 1320 || s.Height != 2226 {
		t.Fatalf("got %+v, want the full display under a budget it fits", s)
	}
}

// No side is longer than the device's largest texture, and the shape is
// kept.
func TestFitTextureLimit(t *testing.T) {
	s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3, MaxSide: 2048})
	if s.Height != 2048 || s.Width != 1214 {
		t.Fatalf("got %+v, want 1214x2048", s)
	}
	s = fit(t, Viewport{Width: 3000, Height: 100, PixelRatio: 2, MaxSide: 4096, PixelBudget: 300_000})
	if s.Width > 4096 || s.Width*s.Height > 300_000 {
		t.Fatalf("got %+v, over a limit", s)
	}
}

// A display with no area has nothing to draw into; one with any area has
// at least a pixel.
func TestFitEmptyAndTiny(t *testing.T) {
	for _, v := range []Viewport{{}, {Width: 400}, {Height: 300, PixelRatio: 2}} {
		if s := fit(t, v); s.Width != 0 || s.Height != 0 || !s.Empty() {
			t.Errorf("%+v: got %+v, want nothing", v, s)
		}
	}
	if s := fit(t, Viewport{Width: 0.2, Height: 900, PixelRatio: 1}); s.Width != 1 || s.Height != 900 || s.Empty() {
		t.Fatalf("got %+v, want 1x900", s)
	}
}

// What is not a size is an error, not something to correct.
func TestFitRefusesWhatIsNotASize(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	for _, v := range []Viewport{
		{Width: -1, Height: 10}, {Width: 10, Height: nan}, {Width: inf, Height: 10},
		{Width: 10, Height: 10, PixelRatio: -2}, {Width: 10, Height: 10, PixelRatio: nan},
		{Width: 10, Height: 10, RenderScale: -0.5}, {Width: 10, Height: 10, RenderScale: inf},
		{Width: 10, Height: 10, PixelBudget: -1}, {Width: 10, Height: 10, MaxSide: -1},
	} {
		if s, err := Fit(v); err == nil {
			t.Errorf("Fit(%+v) = %+v, want an error", v, s)
		}
	}
}

// A position in CSS pixels names the target pixel under it, held inside
// the target, so a gesture can go straight into a pick.
func TestSizeTargetPixel(t *testing.T) {
	s := fit(t, Viewport{Width: 440, Height: 742, PixelRatio: 3, RenderScale: 0.5})
	for _, c := range []struct {
		x, y   float64
		px, py int
	}{
		{0, 0, 0, 0}, {220, 371, 330, 556}, {439.9, 741.9, 659, 1112},
		{-5, 900, 0, 1112}, {1e9, -1e9, 659, 0}, {math.NaN(), math.Inf(1), 0, 1112},
	} {
		if px, py := s.TargetPixel(c.x, c.y); px != c.px || py != c.py {
			t.Errorf("TargetPixel(%v, %v) = %d, %d, want %d, %d", c.x, c.y, px, py, c.px, c.py)
		}
	}
	if px, py := (Size{}).TargetPixel(10, 10); px != 0 || py != 0 {
		t.Fatalf("an empty size's pixel is %d, %d", px, py)
	}
}

// FuzzFit holds what every fit must: an error or a size within every limit
// given, never a panic.
func FuzzFit(f *testing.F) {
	f.Add(440.0, 742.0, 3.0, 0.5, 1_000_000, 8192)
	f.Add(0.0, 0.0, 0.0, 0.0, 0, 0)
	f.Fuzz(func(t *testing.T, w, h, ratio, scale float64, budget, side int) {
		v := Viewport{Width: w, Height: h, PixelRatio: ratio, RenderScale: scale, PixelBudget: budget, MaxSide: side}
		s, err := Fit(v)
		if err != nil {
			return
		}
		if s.Width < 0 || s.Height < 0 || (s.Width == 0) != (s.Height == 0) {
			t.Fatalf("Fit(%+v) = %+v", v, s)
		}
		if side > 0 && (s.Width > side || s.Height > side) {
			t.Fatalf("Fit(%+v) = %+v, over the side limit", v, s)
		}
		if budget > 0 && s.Width > 0 && s.Width > budget/s.Height {
			t.Fatalf("Fit(%+v) = %+v, over the pixel budget", v, s)
		}
		if px, py := s.TargetPixel(w/2, h/2); px < 0 || py < 0 || (s.Width > 0 && (px >= s.Width || py >= s.Height)) {
			t.Fatalf("Fit(%+v) = %+v: its middle is pixel %d, %d", v, s, px, py)
		}
	})
}

// mergeOcclusionInsets assigns each active occlusion rectangle to the nearest
// edge by penetration depth and caps every inset below half the viewport side,
// so a full-height vertical side strip sets Left or Right rather than inflating
// Bottom to the full viewport height.
func TestMergeOcclusionInsetsClassifiesNearestEdge(t *testing.T) {
	const viewW, viewH = 1376.0, 1032.0

	// 1. Full-height left edge strip (x: 0..24, y: 0..1032): midY == bounds.midY!
	// Previously became bottom = 1032; must set Left = 24 and leave Bottom = 0.
	ins := mergeOcclusionRect(Insets{}, 0, 0, viewW, viewH, 0, 0, 24, viewH)
	if ins != (Insets{Left: 24}) {
		t.Fatalf("left strip insets = %+v, want Left=24", ins)
	}

	// 2. Full-height right edge strip (x: 1350..1376, y: 0..1032): must set Right = 26.
	ins = mergeOcclusionRect(ins, 0, 0, viewW, viewH, 1350, 0, 26, viewH)
	if ins != (Insets{Left: 24, Right: 26}) {
		t.Fatalf("right strip insets = %+v, want Left=24 Right=26", ins)
	}

	// 3. Top-left iPadOS window-controls pill (x: 12..80, y: 12..53): dTop=53 < dLeft=80.
	ins = mergeOcclusionRect(ins, 0, 0, viewW, viewH, 12, 12, 68, 41)
	if ins != (Insets{Top: 53, Left: 24, Right: 26}) {
		t.Fatalf("window-controls pill insets = %+v, want Top=53 Left=24 Right=26", ins)
	}

	// 4. Bottom home-indicator bar (x: 488..888, y: 1012..1027): dBottom=20.
	ins = mergeOcclusionRect(ins, 0, 0, viewW, viewH, 488, 1012, 400, 15)
	if ins != (Insets{Top: 53, Right: 26, Bottom: 20, Left: 24}) {
		t.Fatalf("home-bar insets = %+v, want Top=53 Right=26 Bottom=20 Left=24", ins)
	}

	// 5. Pathological full-screen rect covering the whole view must be ignored (< 0.5 * side).
	ins = mergeOcclusionRect(ins, 0, 0, viewW, viewH, 0, 0, viewW, viewH)
	if ins != (Insets{Top: 53, Right: 26, Bottom: 20, Left: 24}) {
		t.Fatalf("full-screen rect inflated insets = %+v", ins)
	}
}
