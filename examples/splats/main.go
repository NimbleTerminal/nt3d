// Copyright (c) 2026 Neomantra Corp.

// Command splats flies a camera around a cloud of Gaussian splats and shows
// what that costs, on the host module (nimbleterminal.dev/nt3d/host): in a
// native window and, built for the browser (GOOS=js GOARCH=wasm), on a
// page's canvas. It exists to measure a device, a phone above all.
//
// The cloud is the small one bundled with it, a file (a Gaussian PLY, a
// compressed PLY, an SPZ or a SOG), or a synthetic cloud of any size. A
// drag turns the camera about the cloud, a pinch or the wheel moves it
// nearer or farther, a tap picks the splat under it, and a long press opens
// a panel with the render scale, the splat budget and the cloud's size (in
// a window, where there is no panel, it steps the splat budget).
//
// A page takes its settings from its address: ?splat=URL (and &up=y for a
// Y-up file), ?n=500000 for a synthetic cloud, &scale=0.5, &budget=250000,
// ?bench to measure every size at every render scale, and ?grow to add
// splats until the page dies. A window takes the same as flags. The page
// (web/) shows what the app measures over the canvas and posts it to the
// server that served it (cmd/nt3d-serve).
package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// params are what a run is asked for, in a page's address or as flags.
type params struct {
	splat  string  // A cloud file: a URL in a page, a path in a window.
	up     string  // "y" when that file's up axis is Y.
	n      int     // A synthetic cloud of this many splats instead.
	scale  float64 // The render scale; zero means 1.
	budget int     // The most splats to draw; zero means all.
	bench  bool    // Measure every size at every render scale.
	grow   bool    // Add splats until the device gives up.
	frames int     // Exit after this many frames; zero runs until closed.
}

// budgets are the splat budgets the panel offers; zero draws every splat.
var budgets = []int{0, 2_000_000, 1_000_000, 500_000, 250_000, 100_000}

// stats is the readout: what the app measured over its last frames.
type stats struct {
	Frames                             int
	FPS                                float64 // From the median frame time.
	MedianMs, P95Ms, WorstMs, PeriodMs float64
	Missed, Window                     int
	Width, Height                      int
	PixelsPerCSS, RenderScale          float64
	Loaded, Drawn, Budget              int
	Cloud                              string
	CostMs                             float64 // The app's own work a frame: building the frame and encoding it.
	HeapMB                             float64
}

type app struct {
	p       params
	world   *world
	host    *nt3dhost.Host
	session *nt3d.GPUSession

	frames  int
	held    bool // A finger is dragging: the flight waits.
	scale   float64
	budget  int
	cost    time.Duration // Spent in Frame since the last readout.
	last    time.Duration // When the frame before was offered.
	camera  nt3d.Camera   // What the last frame was drawn with, for a tap to pick in.
	frame   nt3d.Frame
	drawn   bool
	pending int // A cloud size asked for from the panel, made after the frame.

	run     *run
	results []result
}

func main() {
	a := &app{p: readParams(), world: newWorld(), scale: 1}
	if a.p.scale > 0 {
		a.scale = a.p.scale
	}
	a.budget = a.p.budget
	a.world.setBudget(a.budget)
	if err := a.load(); err != nil {
		fail(err)
		return
	}
	onControl(a.control)
	err := nt3dhost.Run(nt3dhost.App{
		Setup:   a.setup,
		Frame:   a.draw,
		Gesture: a.gesture,
		Event: func(e nt3dhost.Event) {
			if e.Type == nt3dhost.Shown {
				a.last = 0 // The time away is no frame time.
			}
		},
	}, nt3dhost.Options{Title: "nt3d splats", Width: 960, Height: 640, RenderScale: a.scale})
	if a.session != nil {
		_ = a.session.Close()
	}
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}

// load makes the first cloud: the first step of a bench, a synthetic cloud,
// a file, or the bundled one.
func (a *app) load() error {
	switch {
	case a.p.bench || a.p.grow:
		if a.p.bench {
			a.run = newRun(benchPlan())
		} else {
			a.run = newRun(growPlan(500_000, 500_000))
		}
		s, _ := a.run.begin()
		a.scale = s.scale
		return a.synthetic(s.splats)
	case a.p.n > 0:
		return a.synthetic(a.p.n)
	case a.p.splat != "":
		status("Fetching " + a.p.splat + "…")
		began := time.Now()
		data, err := fetch(a.p.splat)
		if err != nil {
			return err
		}
		note("cloudFetchMs", ms(began))
		note("cloudBytes", len(data))
		status(fmt.Sprintf("Decoding %.1f MB…", float64(len(data))/(1<<20)))
		err = a.world.setFile(a.p.splat, data, a.p.up)
		note("cloudMadeMs", a.world.madeMs)
		return err
	}
	return a.world.setFile("ring.sog", ring, "")
}

// synthetic replaces the cloud with a synthetic one, saying so first: on a
// phone a large cloud takes seconds to make, and may be the last thing the
// page does.
func (a *app) synthetic(n int) error {
	status(fmt.Sprintf("Making a cloud of %d splats…", n))
	err := a.world.setSynthetic(n)
	note("cloudMadeMs", a.world.madeMs)
	a.drawn = false // The frame held for picking was of the old cloud.
	a.frame = nt3d.Frame{}
	a.last = 0
	return err
}

func (a *app) setup(h *nt3dhost.Host) error {
	a.host = h
	if limits, err := json.Marshal(h.Limits()); err == nil {
		note("deviceLimits", string(limits))
	}
	var err error
	a.session, err = nt3d.NewGPUSession(h.Device())
	return err
}

func (a *app) draw(f *nt3dhost.Frame) error {
	began := time.Now()
	if !a.held {
		a.world.flight.advance(f.Step)
	}
	camera := a.world.flight.camera()
	frame, err := a.world.scene.Frame(camera, f.Size.Width, f.Size.Height)
	if err != nil {
		return err
	}
	if err := a.session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height}); err != nil {
		return err
	}
	a.camera, a.frame, a.drawn = camera, frame, true
	a.frames++
	note("frames", a.frames)
	a.cost += time.Since(began)
	if a.frames%30 == 0 {
		a.readout(frame, f.Size)
	}
	if a.p.frames > 0 && a.frames >= a.p.frames {
		a.host.Stop()
	}

	// What follows may replace the cloud, which takes long: it comes after
	// the frame is recorded, and the time it takes is no frame time.
	var dt time.Duration
	if a.last > 0 {
		dt = f.Time - a.last
	}
	a.last = f.Time
	if a.run != nil {
		if res := a.run.frame(dt); res != nil {
			return a.finish(res, frame, f.Size)
		}
	}
	if n := a.pending; n > 0 {
		a.pending = 0
		return a.synthetic(n)
	}
	return nil
}

// readout tells the page, or the window's title, what the last frames cost.
func (a *app) readout(frame nt3d.Frame, size nt3dhost.Size) {
	ft := a.host.FrameTimes()
	drawn, _ := frame.SplatSelection()
	s := stats{
		Frames: a.frames, MedianMs: ms64(ft.Median), P95Ms: ms64(ft.P95), WorstMs: ms64(ft.Worst), PeriodMs: ms64(ft.Period),
		Missed: ft.Missed, Window: ft.Frames,
		Width: size.Width, Height: size.Height, PixelsPerCSS: size.ScaleX, RenderScale: a.scale,
		Loaded: a.world.loaded, Drawn: drawn, Budget: a.budget, Cloud: a.world.name,
		CostMs: ms64(a.cost) / 30, HeapMB: heapMB(),
	}
	if ft.Median > 0 {
		s.FPS = float64(time.Second) / float64(ft.Median)
	}
	a.cost = 0
	show(a.host, s)
}

// finish records a measured step and sets up the next.
func (a *app) finish(res *result, frame nt3d.Frame, size nt3dhost.Size) error {
	res.Drawn, _ = frame.SplatSelection()
	res.Width, res.Height = size.Width, size.Height
	res.MadeMs, res.HeapMB = a.world.madeMs, heapMB()
	a.results = append(a.results, *res)
	if text, err := json.Marshal(a.results); err == nil {
		note("bench", string(text))
	}
	next, ok := a.run.begin()
	if !ok {
		a.run = nil
		note("benchDone", true)
		send("bench done")
		return nil
	}
	// Said before the step is set up: if the device cannot hold the next
	// cloud, this is the last the server hears.
	send(fmt.Sprintf("measured %d splats at scale %v; next %d at %v", res.Splats, res.Scale, next.splats, next.scale))
	if next.scale != a.scale {
		a.scale = next.scale
		if err := a.host.SetRenderScale(a.scale); err != nil {
			return err
		}
	}
	if next.splats != a.world.loaded {
		return a.synthetic(next.splats)
	}
	return nil
}

func (a *app) gesture(g nt3dhost.Gesture) {
	switch g.Type {
	case nt3dgesture.DragStart:
		a.held = true
	case nt3dgesture.Drag:
		a.world.flight.orbit(-g.DX*0.4, g.DY*0.4)
	case nt3dgesture.DragEnd:
		a.held = false
	case nt3dgesture.Pinch:
		a.world.flight.zoom(g.Scale)
	case nt3dgesture.Tap:
		a.pick(g)
	case nt3dgesture.LongPress:
		if !panel(a.scale, a.budget, a.world.loaded) {
			// No panel in a window: step the budget instead.
			i := 0
			for k, b := range budgets {
				if b == a.budget {
					i = k + 1
				}
			}
			a.control("budget", float64(budgets[i%len(budgets)]))
		}
	}
}

// pick finds the splat under a tap, in the frame last drawn.
func (a *app) pick(g nt3dhost.Gesture) {
	if !a.drawn {
		return
	}
	began := time.Now()
	hit := a.world.scene.Pick(a.camera, a.frame, float32(g.PX), float32(g.PY), 6)
	if hit == nil {
		note("pick", fmt.Sprintf("tap at pixel %d,%d: nothing (%.1f ms)", g.PX, g.PY, ms(began)))
		return
	}
	note("pick", fmt.Sprintf("tap at pixel %d,%d: splat %d at %.2f, %.2f, %.2f (%.1f ms)", g.PX, g.PY, hit.Datum, hit.Position.X, hit.Position.Y, hit.Position.Z, ms(began)))
}

// control applies a setting from the panel: "scale", "budget", or "cloud",
// a synthetic cloud of that many splats.
func (a *app) control(key string, value float64) {
	switch key {
	case "scale":
		if a.host == nil {
			return
		}
		if err := a.host.SetRenderScale(value); err != nil {
			fail(err)
			return
		}
		a.scale = value
	case "budget":
		a.budget = int(value)
		a.world.setBudget(a.budget)
	case "cloud":
		if value >= 1 {
			a.run = nil // A hand on the panel ends a bench.
			a.pending = int(value)
		}
	}
}

// ms is the time since t in milliseconds.
func ms(t time.Time) float64 { return ms64(time.Since(t)) }

func ms64(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// heapMB is what the Go heap holds, in megabytes. Reading it stops the
// program briefly, so it is read with the readout and no oftener.
func heapMB() float64 {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return float64(mem.HeapAlloc) / (1 << 20)
}
