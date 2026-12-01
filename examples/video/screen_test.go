// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"
	"testing"
)

// The screen has the picture's shape, whichever way the picture is turned,
// is one unit along its longer side, and is a geometry the engine accepts.
func TestScreenHasThePicturesShape(t *testing.T) {
	for _, c := range []struct {
		w, h         int
		wantW, wantH float32
	}{{640, 480, 2, 1.5}, {480, 640, 1.5, 2}, {512, 512, 2, 2}} {
		g := screen(c.w, c.h, nil)
		if err := g.Validate(); err != nil {
			t.Fatal(err)
		}
		b := g.Bounds
		if w, h := b.Max.X-b.Min.X, b.Max.Z-b.Min.Z; math.Abs(float64(w-c.wantW)) > 1e-5 || math.Abs(float64(h-c.wantH)) > 1e-5 {
			t.Errorf("a %dx%d picture has a %vx%v screen, want %vx%v", c.w, c.h, w, h, c.wantW, c.wantH)
		}
	}
}

// The picture is upright and not mirrored for a viewer in front of the
// screen (toward -Y, with Z up): its first row is at the top, its first
// column at the viewer's left.
func TestScreenShowsThePictureUpright(t *testing.T) {
	g := screen(640, 480, nil)
	for i, v := range g.Vertices {
		uv := g.UV[i]
		if top := v.Position.Z > 0; top != (uv.V == 0) {
			t.Errorf("vertex %d at height %v has V %v", i, v.Position.Z, uv.V)
		}
		// From -Y looking toward +Y with Z up, +X is on the right.
		if right := v.Position.X > 0; right != (uv.U == 1) {
			t.Errorf("vertex %d at x %v has U %v", i, v.Position.X, uv.U)
		}
		if v.Normal.Y >= 0 {
			t.Errorf("vertex %d faces %+v, away from the viewer", i, v.Normal)
		}
	}
}

// The stand-in picture a window shows is full, opaque, and moves: no two
// moments are the same picture.
func TestPatternMoves(t *testing.T) {
	a, b := make([]byte, 64*48*4), make([]byte, 64*48*4)
	pattern(a, 64, 48, 0)
	pattern(b, 64, 48, 0.5)
	same, colors := 0, map[[3]byte]bool{}
	for i := 0; i < len(a); i += 4 {
		if a[i+3] != 255 {
			t.Fatalf("pixel %d is not opaque", i/4)
		}
		if a[i] == b[i] && a[i+1] == b[i+1] && a[i+2] == b[i+2] {
			same++
		}
		colors[[3]byte{a[i], a[i+1], a[i+2]}] = true
	}
	if same > 64*48/2 {
		t.Fatalf("%d of %d pixels are the same half a second later", same, 64*48)
	}
	if len(colors) < 8 {
		t.Fatalf("the picture has %d colors", len(colors))
	}
}
