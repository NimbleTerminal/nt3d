// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"fmt"
	"math"
)

// Viewport is a display to fit a target to, and what limits the target.
type Viewport struct {
	// Width and Height are the display's size in CSS pixels (points, on a
	// native window).
	Width, Height float64
	// PixelRatio is the display's pixels to a CSS pixel; zero means 1. A
	// phone's is 3.
	PixelRatio float64
	// RenderScale is the fraction of the display's pixels to draw each way,
	// the display scaling the picture up: 0.5 draws a quarter of them.
	// Zero means 1.
	RenderScale float64
	// PixelBudget is the most pixels the target may have; zero is no limit.
	PixelBudget int
	// MaxSide is the longest a side may be, the device's largest texture;
	// zero is no limit.
	MaxSide int
}

// Size is a target's size in pixels, and how its pixels lie over the
// display's CSS pixels.
type Size struct {
	Width, Height int
	// ScaleX and ScaleY are target pixels to a CSS pixel. They differ from
	// each other by rounding only.
	ScaleX, ScaleY float64
}

// Empty reports whether there is nothing to draw into.
func (s Size) Empty() bool { return s.Width <= 0 || s.Height <= 0 }

// TargetPixel is the target pixel under a position in CSS pixels, held
// inside the target: where a gesture's position picks.
func (s Size) TargetPixel(x, y float64) (px, py int) {
	return pixel(x*s.ScaleX, s.Width), pixel(y*s.ScaleY, s.Height)
}

func pixel(v float64, n int) int {
	if n <= 0 || !(v > 0) { // Not above zero, or not a number.
		return 0
	}
	if v >= float64(n) {
		return n - 1
	}
	return int(v)
}

// maxFitSide is the longest side Fit will report. No display has a million
// pixels a side; a viewport that needs more is a mistake.
const maxFitSide = 1 << 20

// Fit sizes a target to a viewport: every pixel the display has, times the
// render scale, then shrunk in proportion until it is within the pixel
// budget and no side is longer than MaxSide. A viewport with no area fits a
// target with none; one with any area fits at least a pixel. A viewport
// that is not a size (a negative or non-numeric field) is an error.
func Fit(v Viewport) (Size, error) {
	ratio, scale := v.PixelRatio, v.RenderScale
	if ratio == 0 {
		ratio = 1
	}
	if scale == 0 {
		scale = 1
	}
	switch {
	case !(v.Width >= 0) || !(v.Height >= 0) || math.IsInf(v.Width, 0) || math.IsInf(v.Height, 0):
		return Size{}, fmt.Errorf("nt3dhost: viewport of %v by %v CSS pixels", v.Width, v.Height)
	case !(ratio > 0) || math.IsInf(ratio, 0):
		return Size{}, fmt.Errorf("nt3dhost: pixel ratio %v", v.PixelRatio)
	case !(scale > 0) || math.IsInf(scale, 0):
		return Size{}, fmt.Errorf("nt3dhost: render scale %v", v.RenderScale)
	case v.PixelBudget < 0:
		return Size{}, fmt.Errorf("nt3dhost: pixel budget %d", v.PixelBudget)
	case v.MaxSide < 0:
		return Size{}, fmt.Errorf("nt3dhost: largest side %d", v.MaxSide)
	}
	if v.Width == 0 || v.Height == 0 {
		return Size{}, nil
	}
	w, h := v.Width*ratio*scale, v.Height*ratio*scale
	shrink := 1.0
	if v.PixelBudget > 0 {
		shrink = math.Min(shrink, math.Sqrt(float64(v.PixelBudget)/(w*h)))
	}
	if v.MaxSide > 0 {
		shrink = math.Min(shrink, float64(v.MaxSide)/math.Max(w, h))
	}
	w, h = w*shrink, h*shrink
	if !(w <= maxFitSide) || !(h <= maxFitSide) {
		return Size{}, fmt.Errorf("nt3dhost: a viewport of %v by %v CSS pixels at ratio %v needs a target over %d pixels a side", v.Width, v.Height, ratio*scale, maxFitSide)
	}
	// Whole pixels, rounding down so no limit is passed; the small addition
	// keeps a size that is a whole number from losing a pixel to arithmetic.
	const whole = 1e-6
	s := Size{Width: max(int(w+whole), 1), Height: max(int(h+whole), 1)}
	if v.MaxSide > 0 {
		s.Width, s.Height = min(s.Width, v.MaxSide), min(s.Height, v.MaxSide)
	}
	for v.PixelBudget > 0 && s.Width > v.PixelBudget/s.Height && (s.Width > 1 || s.Height > 1) {
		if s.Width >= s.Height {
			s.Width--
		} else {
			s.Height--
		}
	}
	s.ScaleX, s.ScaleY = float64(s.Width)/v.Width, float64(s.Height)/v.Height
	return s, nil
}

// mergeOcclusionRect incorporates an active display occlusion rectangle
// (rx, ry, rw, rh) inside bounds (bx, by, bw, bh) into ins by attributing it
// to the edge with minimum penetration depth, capped strictly below half that
// axis's span so a full-height side strip never inflates top or bottom.
func mergeOcclusionRect(ins Insets, bx, by, bw, bh, rx, ry, rw, rh float64) Insets {
	if bw <= 0 || bh <= 0 || rw <= 0 || rh <= 0 {
		return ins
	}
	x0 := math.Max(bx, rx)
	y0 := math.Max(by, ry)
	x1 := math.Min(bx+bw, rx+rw)
	y1 := math.Min(by+bh, ry+rh)
	if x1 <= x0 || y1 <= y0 {
		return ins
	}
	dTop := y1 - by
	dBottom := (by + bh) - y0
	dLeft := x1 - bx
	dRight := (bx + bw) - x0
	best := math.Min(math.Min(dTop, dBottom), math.Min(dLeft, dRight))
	switch {
	case best == dTop && dTop < bh*0.5:
		ins.Top = math.Max(ins.Top, dTop)
	case best == dBottom && dBottom < bh*0.5:
		ins.Bottom = math.Max(ins.Bottom, dBottom)
	case best == dLeft && dLeft < bw*0.5:
		ins.Left = math.Max(ins.Left, dLeft)
	case best == dRight && dRight < bw*0.5:
		ins.Right = math.Max(ins.Right, dRight)
	}
	return ins
}
