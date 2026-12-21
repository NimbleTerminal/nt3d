// Copyright (c) 2026 Neomantra Corp.

// Command shaders draws every demo of the gallery, each in every variant
// that brings shaders of its own (multisampled, supersampled,
// post-processed, and after pressing the demo's controls that bring more),
// on the host module (nimbleterminal.dev/nt3d/host), and
// reports which shaders and pipelines the device's compiler refused.
//
// It exists for browsers: each has a WGSL compiler of its own, and a shader
// one accepts another may reject. Built for the browser (GOOS=js
// GOARCH=wasm) its page (web/) lists what each demo asked for and what came
// back, and posts it to the server that served it (cmd/nt3d-serve).
// ?demo=fur,water in the address, or -demo natively, draws only those. In a
// window it prints the same and exits.
//
// The host ends an app whose device reports an error, so a demo with a
// refused shader ends the walk. The page then loads itself again to go on
// from the next demo, keeping what it has found; the failing demo's later
// variants are not drawn.
package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/examples/demos/gallery"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
)

type app struct {
	demos   []string
	steps   []step
	at      int // The frame of the walk to draw next.
	host    *nt3dhost.Host
	runner  *gallery.Runner
	session *nt3d.GPUSession
	extras  *hostGPUExtras
	current int // The demo the runner is of, or -1.
	variant int
	// variantFrame counts the frames drawn of the variant.
	variantFrame int
	began        time.Time
	failed       int
	done         bool
}

func main() {
	a := &app{current: -1}
	chosen := only()
	for _, name := range gallery.Names() {
		if len(chosen) == 0 || slices.Contains(chosen, name) {
			a.demos = append(a.demos, name)
		}
	}
	if len(a.demos) == 0 {
		fail(fmt.Errorf("no such demo; there are %s", strings.Join(gallery.Names(), ", ")))
		return
	}
	a.steps = walk(a.demos)
	// A page that a failing demo stopped starts again after it.
	for from := resume(); a.at < len(a.steps) && a.steps[a.at].demo < from; {
		a.at = nextDemo(a.steps, a.at)
	}
	err := nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			a.host = h
			return nil
		},
		Frame: a.draw,
	}, nt3dhost.Options{Title: "nt3d shaders", Width: 960, Height: 640, RenderScale: 0.5})
	a.close()
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}

// draw draws one frame of the walk. What a demo fails at is recorded
// against it and the walk goes on: the point is the whole list.
func (a *app) draw(f *nt3dhost.Frame) error {
	for !a.done {
		if a.at >= len(a.steps) {
			a.finish()
			break
		}
		s := a.steps[a.at]
		if s.begins {
			if err := a.begin(s.demo); err != nil {
				a.end(fmt.Sprintf("setting up: %v", err))
				a.at = nextDemo(a.steps, a.at)
				continue
			}
		}
		if s.variant != a.variant {
			a.variant = s.variant
			v := variants[s.variant]
			a.runner.SetMSAA(v.msaa)
			a.runner.SetSupersample(v.supersample)
			a.runner.SetEffects(v.post)
			a.variantFrame = 0
			variantBegins(v.name)
		}
		// A control every drawFrames, so each one's picture is drawn before
		// the next replaces it.
		if keys := controls[a.demos[s.demo]]; variants[s.variant].controls && a.variantFrame%drawFrames == 0 && a.variantFrame/drawFrames < len(keys) {
			a.runner.SendKey(keys[a.variantFrame/drawFrames])
		}
		a.variantFrame++
		if err := a.encode(f); err != nil {
			problem(a.demos[s.demo], fmt.Sprintf("%s: %v", variants[s.variant].name, err))
			a.failed++
			a.at = nextVariant(a.steps, a.at)
			if a.at < len(a.steps) && a.steps[a.at].demo == s.demo {
				continue
			}
			a.end("")
			continue
		}
		a.at++
		if a.at >= len(a.steps) || a.steps[a.at].demo != s.demo {
			a.end("")
		}
		return nil
	}
	// The walk is over: keep the last picture's demo on the canvas.
	if a.runner != nil {
		if err := a.encode(f); err != nil {
			a.close()
		}
	}
	return nil
}

// begin sets up a demo, with a session of its own so that what it asks of
// the device is its alone.
func (a *app) begin(demo int) error {
	a.close()
	name := a.demos[demo]
	demoBegins(name, demo, len(a.demos))
	a.began = time.Now()
	a.current, a.variant = demo, -1
	runner, err := gallery.NewRunner(name, nil, nt3dmesh.ZUp, false)
	if err != nil {
		return err
	}
	session, err := nt3d.NewGPUSession(a.host.Device())
	if err != nil {
		_ = runner.Close()
		return err
	}
	if name == "cloud" {
		ex, err := newHostGPUExtras(a.host.Device())
		if err != nil {
			_ = session.Close()
			_ = runner.Close()
			return err
		}
		a.extras = ex
	}
	a.runner, a.session = runner, session
	return nil
}

// encode draws the demo into the frame.
func (a *app) encode(f *nt3dhost.Frame) error {
	if a.extras != nil {
		if !a.extras.done() {
			return a.extras.encodeNext(a.session, f)
		}
		_ = a.session.MarkSubmitted()
		_ = a.session.PollPick()
	}
	a.runner.SetViewportSize(f.Size.Width, f.Size.Height)
	a.runner.Step(max(f.Step.Seconds(), 1.0/60))
	frame, err := a.runner.Frame(a.runner.Camera(), f.Size.Width, f.Size.Height)
	if err != nil {
		return err
	}
	return a.session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height})
}

// end closes the account of the demo being drawn; text is why it could not
// be drawn at all.
func (a *app) end(text string) {
	if a.current < 0 {
		return
	}
	if text != "" {
		problem(a.demos[a.current], text)
		a.failed++
	}
	demoEnds(a.demos[a.current], float64(time.Since(a.began).Microseconds())/1000)
	a.current = -1
}

// finish says the walk is over.
func (a *app) finish() {
	a.done = true
	finished(len(a.demos), a.failed)
	if exits() {
		a.host.Stop()
	}
}

// close lets go of the demo and its session. The encoder its last frame
// went into was submitted when that frame ended.
func (a *app) close() {
	if a.session != nil {
		_ = a.session.Close()
		a.session = nil
	}
	if a.extras != nil {
		a.extras.release()
		a.extras = nil
	}
	if a.runner != nil {
		_ = a.runner.Close()
		a.runner = nil
	}
}
