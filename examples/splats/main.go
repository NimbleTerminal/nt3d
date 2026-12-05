// Copyright (c) 2026 Neomantra Corp.

// Command splats flies a camera around a cloud of Gaussian splats (or a grid
// of textured mesh batches) and shows what that costs, on the host module
// (nimbleterminal.dev/nt3d/host): in a native window, on an iPad or iPhone,
// and, built for the browser (GOOS=js GOARCH=wasm), on a page's canvas. It
// exists to measure a device, a phone or tablet above all.
//
// The cloud is the small one bundled with it, a file (a Gaussian PLY, a
// compressed PLY, an SPZ or a SOG), or a synthetic cloud of any size. With
// -batches (or ?batches) it draws hundreds of distinct textured mesh batches
// instead, splitting per-frame CPU cost between Scene.Frame and
// GPUSession.Encode; -bgload streams new mesh batches on a background
// goroutine while drawing, and -memcheck records memory before, during, and
// after a two-million-splat cloud. A drag turns the camera, a pinch or the
// wheel moves it nearer or farther, a tap picks the splat under it, and a
// long press opens a panel with the render scale, the splat budget and the
// cloud's size (in a window, where there is no panel, it steps the splat
// budget).
//
// A page takes its settings from its address: ?splat=URL (and &up=y for a
// Y-up file), ?n=500000 for a synthetic cloud, &scale=0.5, &budget=250000,
// ?batches for 450 textured mesh batches, ?bench to measure every size at
// every render scale, and ?grow to add splats until the page dies. A window
// or iOS app takes the same as flags. The page (web/) shows what the app
// measures over the canvas and posts it to the server that served it
// (cmd/nt3d-serve).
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
	splat    string        // A cloud file: a URL in a page, a path in a window.
	up       string        // "y" when that file's up axis is Y.
	n        int           // A synthetic cloud of this many splats instead.
	sh       int           // Spherical-harmonic degree 1..3 for synthetic clouds.
	palette  bool          // Build a shared SH palette for synthetic -sh clouds.
	scale    float64       // The render scale; zero means 1.
	budget   int           // The most splats to draw; zero means all.
	batches  int           // Distinct textured mesh batches instead of splats.
	city     bool          // 4,081-node normal-mapped + textured city scene with background sky.
	bgload   bool          // Stream mesh batches on a background goroutine while drawing.
	memcheck bool          // Measure memory before, during, and after 2M splats.
	bench    bool          // Measure every size at every render scale.
	grow     bool          // Add splats until the device gives up.
	exit     bool          // Stop the host when bench, memcheck, or duration finishes.
	frames   int           // Exit after this many frames; zero runs until closed.
	duration time.Duration // Fly for this wall-clock duration and log 30s buckets.
}

// budgets are the splat budgets the panel offers; zero draws every splat.
var budgets = []int{0, 2_000_000, 1_000_000, 500_000, 250_000, 100_000}

// stats is the readout: what the app measured over its last frames.
type stats struct {
	Frames                             int
	FPS                                float64 // From the median frame time.
	MedianMs, P95Ms, WorstMs, PeriodMs float64
	MissedSlots, Window                int
	Width, Height                      int
	PixelsPerCSS, RenderScale          float64
	Loaded, Drawn, Budget              int
	Batches, Triangles                 int
	Cloud                              string
	CostMs                             float64 // The app's own work a frame: building the frame and encoding it.
	FrameMs                            float64 // Of CostMs, Scene.Frame.
	EncodeMs                           float64 // Of CostMs, GPUSession.Encode.
	AcquireMs, SubmitMs, PresentMs     float64 // Median CPU durations in the host around App.Frame.
	HeapMB                             float64
	FootprintMB                        float64
}

type memSample struct {
	Stage       string  `json:"stage"`
	Frames      int     `json:"frames"`
	HeapAllocMB float64 `json:"heapAllocMB"`
	HeapSysMB   float64 `json:"heapSysMB"`
	FootprintMB float64 `json:"footprintMB"`
	AvailableMB float64 `json:"availableMB,omitempty"`
}

type app struct {
	p       params
	world   *world
	host    *nt3dhost.Host
	session *nt3d.GPUSession
	loader  *bgLoader

	frames      int
	held        bool // A finger is dragging: the flight waits.
	scale       float64
	budget      int
	cost        time.Duration // Spent in Frame since the last readout.
	frameCost   time.Duration // Of cost, Scene.Frame.
	encodeCost  time.Duration // Of cost, GPUSession.Encode.
	last        time.Duration // When the frame before was offered.
	camera      nt3d.Camera   // What the last frame was drawn with, for a tap to pick in.
	frame       nt3d.Frame
	cityDraws   []nt3d.Draw
	cityUpload  nt3d.Frame
	cityPending bool
	drawn       bool
	pending     int // A cloud size asked for from the panel, made after the frame.
	bgCursor    int

	run        *run
	flightRec  *flightRecorder
	results    []result
	memSamples []memSample
}

func main() {
	a := &app{p: readParams(), world: newWorld(), scale: 1}
	if a.p.scale > 0 {
		a.scale = a.p.scale
	}
	if a.p.duration > 0 {
		a.flightRec = newFlightRecorder(a.p.duration)
	}
	if a.p.bgload && a.p.batches == 0 && a.p.n == 0 && a.p.splat == "" {
		a.p.batches = defaultBatches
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
			switch e.Type {
			case nt3dhost.Resized:
				note("surface", fmt.Sprintf("%dx%d, %.2f pixels a css pixel, insets %.0f %.0f %.0f %.0f, avail %.0f MB",
					e.Size.Width, e.Size.Height, e.Size.ScaleX,
					e.Insets.Top, e.Insets.Right, e.Insets.Bottom, e.Insets.Left,
					float64(nt3dhost.AvailableMemory())/(1<<20)))
			case nt3dhost.Shown:
				a.last = 0 // The time away is no frame time.
			}
		},
	}, nt3dhost.Options{Title: "nt3d splats", Width: 960, Height: 640, RenderScale: a.scale})
	a.loader.close()
	if a.session != nil {
		_ = a.session.Close()
	}
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}

// load makes the first cloud or mesh grid: a memcheck baseline, a batch grid,
// the first step of a bench, a synthetic cloud, a file, or the bundled one.
func (a *app) load() error {
	switch {
	case a.p.memcheck:
		return a.world.clear()
	case a.p.city:
		if a.p.bench || a.p.exit {
			a.run = newRun(singleBatchPlan(cityTotalNodes, a.scale))
			s, _ := a.run.begin()
			a.scale = s.scale
		}
		status(fmt.Sprintf("Making %d-node city scene…", cityTotalNodes))
		err := a.world.setCity()
		note("cityMadeMs", a.world.madeMs)
		return err
	case a.p.batches > 0:
		if a.p.bench {
			a.run = newRun(batchBenchPlan(a.p.batches))
		} else if a.p.bgload || a.p.exit {
			a.run = newRun(singleBatchPlan(a.p.batches, a.scale))
		}
		if a.run != nil {
			s, _ := a.run.begin()
			a.scale = s.scale
		}
		status(fmt.Sprintf("Making %d textured mesh batches…", a.p.batches))
		err := a.world.setBatches(a.p.batches)
		note("batchesMadeMs", a.world.madeMs)
		return err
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
		if a.p.exit && a.p.duration == 0 && a.p.frames == 0 {
			a.run = newRun(singleSplatPlan(a.p.n, a.scale))
			a.run.begin()
		}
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
		if err == nil && a.p.exit && a.p.duration == 0 && a.p.frames == 0 {
			a.run = newRun(singleSplatPlan(a.world.loaded, a.scale))
			a.run.begin()
		}
		return err
	}
	err := a.world.setFile("ring.sog", ring, "")
	note("cloudMadeMs", a.world.madeMs)
	if err == nil && a.p.exit && a.p.duration == 0 && a.p.frames == 0 {
		a.run = newRun(singleSplatPlan(a.world.loaded, a.scale))
		a.run.begin()
	}
	return err
}

// synthetic replaces the cloud with a synthetic one, saying so first: on a
// phone a large cloud takes seconds to make, and may be the last thing the
// page does.
func (a *app) synthetic(n int) error {
	status(fmt.Sprintf("Making a cloud of %d splats…", n))
	err := a.world.setSyntheticSH(n, a.p.sh, a.p.palette)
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
	if err != nil {
		return err
	}
	if a.world.cityMode {
		a.session.SetReleaseCPU(true)
		if a.world.cityPreload != 0 {
			if uf, err := a.world.scene.UploadFrame(nil, a.world.cityPreload); err == nil {
				a.cityUpload = uf
				a.cityPending = true
			}
		}
	}
	if a.p.bgload {
		a.loader = startBgLoader(4)
	}
	return nil
}

func (a *app) draw(f *nt3dhost.Frame) error {
	began := time.Now()
	if !a.held {
		a.world.flight.advance(f.Step)
	}
	camera := a.world.flight.camera()

	if a.world.cityMode && a.cityPending && a.frames > 0 && a.frames < 45 {
		_, rem, err := a.session.Upload(a.cityUpload, 2<<20)
		if err != nil {
			return err
		}
		if rem == 0 {
			a.cityUpload = nt3d.Frame{}
			a.cityPending = false
			reclaimMemory()
		}
	}
	if a.world.cityMode && a.frames == 45 && a.world.cityPreload != 0 {
		_ = a.world.scene.SetVisible(a.world.cityPreload, true)
	}
	tFrame := time.Now()
	var frame nt3d.Frame
	var err error
	if a.world.cityMode {
		frame, err = a.world.scene.FrameInto(a.cityDraws, camera, f.Size.Width, f.Size.Height, nt3d.FrameOptions{SkipHidden: true, SkipCulled: true})
		a.cityDraws = frame.Draws
	} else {
		frame, err = a.world.scene.Frame(camera, f.Size.Width, f.Size.Height)
	}
	frameDur := time.Since(tFrame)
	if err != nil {
		return err
	}

	tEnc := time.Now()
	err = a.session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height})
	encodeDur := time.Since(tEnc)
	if err != nil {
		return err
	}
	if a.frames == 0 {
		note("firstFrameMs", ms64(frameDur+encodeDur))
		if a.world.cityMode {
			reclaimMemory()
		}
	}
	if a.world.cityMode && a.frames == 45 {
		note("firstShownMs", ms64(frameDur+encodeDur))
		note("releasedCPUMB", float64(a.session.ReleasedCPUBytes())/(1<<20))
	}

	a.camera, a.frame, a.drawn = camera, frame, true
	a.frames++
	note("frames", a.frames)
	a.cost += time.Since(began)
	a.frameCost += frameDur
	a.encodeCost += encodeDur
	if a.frames%30 == 0 {
		a.readout(frame, f.Size)
	}
	if a.p.frames > 0 && a.frames >= a.p.frames {
		a.host.Stop()
	}

	if a.loader != nil {
		select {
		case chunk := <-a.loader.ch:
			if err := a.world.replaceBatchSlice(a.bgCursor, chunk.tiles); err != nil {
				return err
			}
			a.bgCursor += len(chunk.tiles)
		default:
		}
	}

	if a.p.memcheck {
		return a.stepMemcheck()
	}

	// What follows may replace the cloud, which takes long: it comes after
	// the frame is recorded, and the time it takes is no frame time.
	var dt time.Duration
	if a.last > 0 {
		dt = f.Time - a.last
	}
	a.last = f.Time
	if a.flightRec != nil {
		if b, done := a.flightRec.record(dt, frameDur, encodeDur); b != nil {
			b.HeapMB = heapMB()
			b.FootprintMB = physFootprintMB()
			b.AvailableMB = float64(nt3dhost.AvailableMemory()) / (1 << 20)
			if text, err := json.Marshal(b); err == nil {
				note("flightBucket", string(text))
			}
			if done {
				if text, err := json.Marshal(a.flightRec.buckets); err == nil {
					note("flightSummary", string(text))
				}
				a.flightRec = nil
				if a.p.exit {
					a.host.Stop()
				}
			}
		}
	}
	if a.run != nil {
		a.run.recordWork(frameDur, encodeDur)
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

func (a *app) sampleMem(stage string) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	s := memSample{
		Stage:       stage,
		Frames:      a.frames,
		HeapAllocMB: float64(mem.HeapAlloc) / (1 << 20),
		HeapSysMB:   float64(mem.HeapSys) / (1 << 20),
		FootprintMB: physFootprintMB(),
		AvailableMB: float64(nt3dhost.AvailableMemory()) / (1 << 20),
	}
	a.memSamples = append(a.memSamples, s)
	if text, err := json.Marshal(s); err == nil {
		note("memStage", string(text))
	}
}

func (a *app) stepMemcheck() error {
	switch a.frames {
	case 60:
		reclaimMemory()
		a.sampleMem("empty")
		return a.synthetic(2_000_000)
	case 240:
		a.sampleMem("loaded2M")
		if err := a.world.clear(); err != nil {
			return err
		}
		a.frame = nt3d.Frame{}
		a.drawn = false
		reclaimMemory()
	case 360:
		reclaimMemory()
		a.sampleMem("releasedScene")
		if a.session != nil {
			_ = a.session.Close()
		}
		var err error
		a.session, err = nt3d.NewGPUSession(a.host.Device())
		if err != nil {
			return err
		}
		reclaimMemory()
	case 420:
		reclaimMemory()
		a.sampleMem("resetSession")
		if text, err := json.Marshal(a.memSamples); err == nil {
			note("memcheck", string(text))
		}
		note("memcheckDone", true)
		send("memcheck done")
		if a.p.exit {
			a.host.Stop()
		}
	}
	return nil
}

// readout tells the page, or the window's title, what the last frames cost.
func (a *app) readout(frame nt3d.Frame, size nt3dhost.Size) {
	ft := a.host.FrameTimes()
	ht := a.host.HostTimes()
	drawn, _ := frame.SplatSelection()
	label := a.world.name
	if a.world.loaded > 0 {
		budget := "all"
		if a.budget > 0 {
			budget = fmt.Sprint(a.budget)
		}
		label = fmt.Sprintf("%d of %d splats (budget %s)", drawn, a.world.loaded, budget)
	}
	s := stats{
		Frames: a.frames, MedianMs: ms64(ft.Median), P95Ms: ms64(ft.P95), WorstMs: ms64(ft.Worst), PeriodMs: ms64(ft.Period),
		MissedSlots: ft.MissedSlots, Window: ft.Frames,
		Width: size.Width, Height: size.Height, PixelsPerCSS: size.ScaleX, RenderScale: a.scale,
		Loaded: a.world.loaded, Drawn: drawn, Budget: a.budget,
		Batches: a.world.batches, Triangles: a.world.triangles, Cloud: label,
		CostMs: ms64(a.cost) / 30, FrameMs: ms64(a.frameCost) / 30, EncodeMs: ms64(a.encodeCost) / 30,
		AcquireMs: ms64(ht.Acquire), SubmitMs: ms64(ht.Submit), PresentMs: ms64(ht.Present),
		HeapMB: heapMB(), FootprintMB: physFootprintMB(),
	}
	if ft.Median > 0 {
		s.FPS = float64(time.Second) / float64(ft.Median)
	}
	a.cost, a.frameCost, a.encodeCost = 0, 0, 0
	show(a.host, s)
}

// finish records a measured step and sets up the next.
func (a *app) finish(res *result, frame nt3d.Frame, size nt3dhost.Size) error {
	res.Drawn, _ = frame.SplatSelection()
	res.Triangles = a.world.triangles
	res.Width, res.Height = size.Width, size.Height
	res.MadeMs, res.HeapMB, res.FootprintMB = a.world.madeMs, heapMB(), physFootprintMB()
	res.BgLoads, res.BgWorkMs = a.loader.stats()
	a.results = append(a.results, *res)
	if text, err := json.Marshal(a.results); err == nil {
		note("bench", string(text))
	}
	next, ok := a.run.begin()
	if !ok {
		a.run = nil
		note("benchDone", true)
		send("bench done")
		if a.p.exit {
			a.host.Stop()
		}
		return nil
	}
	// Said before the step is set up: if the device cannot hold the next
	// cloud, this is the last the server hears.
	if next.batches > 0 {
		send(fmt.Sprintf("measured %d batches at scale %v; next %d at %v", res.Batches, res.Scale, next.batches, next.scale))
	} else {
		send(fmt.Sprintf("measured %d splats at scale %v; next %d at %v", res.Splats, res.Scale, next.splats, next.scale))
	}
	if next.scale != a.scale {
		a.scale = next.scale
		if err := a.host.SetRenderScale(a.scale); err != nil {
			return err
		}
	}
	if next.batches > 0 && next.batches != a.world.batches {
		a.drawn = false
		a.frame = nt3d.Frame{}
		a.last = 0
		return a.world.setBatches(next.batches)
	}
	if next.splats > 0 && next.splats != a.world.loaded {
		return a.synthetic(next.splats)
	}
	a.last = 0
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
	if !a.drawn || a.world.loaded == 0 {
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
