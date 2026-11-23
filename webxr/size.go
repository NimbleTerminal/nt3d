// Copyright (c) 2026 Neomantra Corp.

package nt3dwebxr

import (
	"math"

	"nimbleterminal.dev/nt3d"
)

// fitViewport leaves fitting rectangles alone. Multiplying the dimensions
// in float64 avoids an integer overflow for large compositor viewports.
func fitViewport(w, h, maxSide int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	area := float64(w) * float64(h)
	scale := min(1.0, math.Sqrt(float64(nt3d.MaxFramePixels)/area),
		float64(maxSide)/float64(max(w, h)))
	return max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
}
