// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"slices"
	"testing"

	"nimbleterminal.dev/nt3d/examples/demos/gallery"
)

// The walk draws every demo in every variant, a demo at a time and in the
// order given, and waits after each demo's last variant so that what the
// browser reports late is still reported against it.
func TestWalkDrawsEveryDemoInEveryVariant(t *testing.T) {
	demos := []string{"a", "b", "c"}
	steps := walk(demos)
	if want := len(demos) * (len(variants)*drawFrames + settleFrames); len(steps) != want {
		t.Fatalf("%d frames, want %d", len(steps), want)
	}
	seen := map[[2]int]int{}
	for i, s := range steps {
		seen[[2]int{s.demo, s.variant}]++
		if i > 0 {
			p := steps[i-1]
			if s.demo < p.demo || (s.demo == p.demo && s.variant < p.variant) {
				t.Fatalf("frame %d goes back from %+v to %+v", i, p, s)
			}
		}
		if first := i == 0 || steps[i-1].demo != s.demo; first != s.begins {
			t.Fatalf("frame %d: begins is %v", i, s.begins)
		}
	}
	for d := range demos {
		for v := range variants {
			want := drawFrames
			if v == len(variants)-1 {
				want += settleFrames
			}
			if seen[[2]int{d, v}] != want {
				t.Fatalf("demo %d variant %d is drawn %d frames, want %d", d, v, seen[[2]int{d, v}], want)
			}
		}
	}
}

// Skipping a demo that failed lands on the next demo's first frame, or past
// the end after the last.
func TestWalkSkipsToTheNextDemo(t *testing.T) {
	steps := walk([]string{"a", "b"})
	i := nextDemo(steps, 3)
	if !steps[i].begins || steps[i].demo != 1 {
		t.Fatalf("skipped to frame %d: %+v", i, steps[i])
	}
	if i := nextDemo(steps, i); i != len(steps) {
		t.Fatalf("skipping the last demo lands on %d of %d", i, len(steps))
	}
	if j := nextVariant(steps, 0); steps[j].demo != 0 || steps[j].variant != 1 {
		t.Fatalf("the next variant is %+v", steps[j])
	}
}

// A demo's controls name a demo of the gallery, and some variant presses
// them: otherwise the shaders they bring are never drawn.
func TestControlsAreOfGalleryDemosAndPressed(t *testing.T) {
	names := gallery.Names()
	for demo := range controls {
		if !slices.Contains(names, demo) {
			t.Errorf("controls name %q, which is no gallery demo", demo)
		}
	}
	for demo, keys := range controls {
		last := 0
		for _, s := range walk([]string{demo}) {
			if s.variant == len(variants)-1 {
				last++
			}
		}
		if last < len(keys)*drawFrames+settleFrames {
			t.Errorf("%s has %d controls, but its last variant is drawn for %d frames: too few to draw each and settle", demo, len(keys), last)
		}
	}
	pressed := false
	for _, v := range variants {
		pressed = pressed || v.controls
	}
	if !pressed {
		t.Error("no variant presses the demos' controls")
	}
}
