// Copyright (c) 2026 Neomantra Corp.

package main

import "nimbleterminal.dev/nt3d"

// variant is one way a demo is drawn. Each brings shaders and pipelines the
// plain picture does not use.
type variant struct {
	name        string
	msaa        bool
	supersample int
	post        nt3d.PostProcess
	controls    bool // Press the demo's controls first.
}

var variants = []variant{
	{name: "plain", supersample: 1},
	{name: "4x MSAA", msaa: true, supersample: 1},
	{name: "supersampled", supersample: 2},
	{name: "post-processed", supersample: 1, post: nt3d.PostProcess{
		Exposure: 0.25,
		SSAO:     nt3d.SSAO{Strength: 0.65, Radius: 0.35},
		Bloom:    nt3d.Bloom{Strength: 0.35, Threshold: 0.82, Radius: 1},
		ToneMap:  nt3d.ACESToneMap,
		Vignette: 0.32,
	}},
	{name: "other controls", supersample: 1, controls: true},
}

// controls are the keys that bring a demo shaders its opening picture does
// not use, pressed one after another as its last variant is drawn, each
// drawn for drawFrames before the next. A demo without any is drawn plain
// again.
var controls = map[string][]string{
	// The volume demo opens on 16-bit samples, which the shader reads and
	// mixes itself. Its second field's are bytes, which the sampler
	// filters, and its third's floats: a compilation of the shader each.
	// Then each again from a source, drawn in bricks: three more.
	"volume": {"f", "f", "b", "f", "f"},
}

// Each variant is drawn for a few frames, so that what a demo first draws a
// frame or two in is drawn too; after a demo's last variant it is drawn a
// while longer, since a browser reports a rejected shader or pipeline some
// frames after it was asked for.
const (
	drawFrames   = 6
	settleFrames = 12
)

// step is one frame of the walk: which demo, drawn which way.
type step struct {
	demo, variant int
	begins        bool // The demo's first frame.
}

// walk is every frame to draw, in order.
func walk(demos []string) []step {
	var steps []step
	for d := range demos {
		for v := range variants {
			n := drawFrames
			if v == len(variants)-1 {
				// Each of the demo's controls is drawn in turn first.
				n = drawFrames*max(1, len(controls[demos[d]])) + settleFrames
			}
			for f := 0; f < n; f++ {
				steps = append(steps, step{demo: d, variant: v, begins: v == 0 && f == 0})
			}
		}
	}
	return steps
}

// nextDemo is the first frame after i of another demo, or len(steps).
func nextDemo(steps []step, i int) int {
	d := steps[i].demo
	for i < len(steps) && steps[i].demo == d {
		i++
	}
	return i
}

// nextVariant is the first frame after i of another variant or demo, or
// len(steps).
func nextVariant(steps []step, i int) int {
	s := steps[i]
	for i < len(steps) && steps[i].demo == s.demo && steps[i].variant == s.variant {
		i++
	}
	return i
}
