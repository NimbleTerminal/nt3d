// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"testing"
)

// A zero Viewport is the whole target, wherever a target is read: a pick
// requested with one matches an Encode whose target spells the full
// rectangle out, and the reverse. A viewport that is a part of the target
// matches only itself.
func TestPickRequestMatchesTheWholeTargetHoweverSpelled(t *testing.T) {
	const w, h = 320, 200
	zero := GPUTarget{Width: w, Height: h}
	full := GPUTarget{Width: w, Height: h, Viewport: image.Rect(0, 0, w, h)}
	part := GPUTarget{Width: w, Height: h, Viewport: image.Rect(16, 16, 96, 64)}
	for _, c := range []struct {
		name            string
		request, encode GPUTarget
		want            bool
	}{
		{"zero, then zero", zero, zero, true},
		{"zero, then the full rectangle", zero, full, true},
		{"the full rectangle, then zero", full, zero, true},
		{"the full rectangle twice", full, full, true},
		{"a part, then itself", part, part, true},
		{"a part, then the whole", part, zero, false},
		{"the whole, then a part", full, part, false},
	} {
		if got := newPickRequest(1, c.request, 0, 0, 0).matches(c.encode); got != c.want {
			t.Errorf("%s: matches = %v, want %v", c.name, got, c.want)
		}
	}
}
