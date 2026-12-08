// Copyright (c) 2026 Neomantra Corp.

// Command globe falls from high orbit to a street-level East-North-Up scene
// around a focus latitude and longitude, dwells briefly, rises back to orbit,
// and loops, running on nimbleterminal.dev/nt3d/host in a native window, on
// iOS/iPadOS, and in a browser canvas (Go WebAssembly and TinyGo WebAssembly).
//
// Drag looks around during the flight, pinch (or mouse wheel) changes speed,
// a two-finger tap (or R / 0) resets the look offset, Space pauses or resumes,
// L toggles day/night shading and city lights, and a long press opens a
// settings panel on a page (or toggles 0.5x render scale in a window).
//
// Tile pyramids are read from PMTiles v3 archives named by flags (-surface,
// -ortho, -lights) or URL query parameters (?surface=URL&ortho=URL&lights=URL),
// with -lat / -lon (?lat=&lon=) setting the focus point. When no custom
// overview image is supplied, it uses small bundled 1,024 x 512 whole-Earth
// overviews derived from Natural Earth public-domain data ("Made with Natural
// Earth", https://www.naturalearthdata.com, public domain, unrestricted
// redistribution; see earth/SOURCE.md).
//
// In a browser, web/ shows frame rate, frame-time percentiles, tiles held, GPU
// tile memory (current, peak, and overview), pipeline count, and WebAssembly
// and Go heap memory over the canvas, and posts JSON reports to /report
// (cmd/nt3d-serve).
package main

import (
	"encoding/json"
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dcamscene "nimbleterminal.dev/nt3d/cam/scene"
	nt3dglobe "nimbleterminal.dev/nt3d/globe"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

const (
	// Default focus latitude and longitude in degrees.
	defaultFocusLat = 40.7570
	defaultFocusLon = -73.9862

	// Altitude threshold below which the local street-level ground scene is
	// enabled, shortly above the globe's 2,400 m -> 750 m fade-out band.
	groundVisibleAltM = 3_500.0

	bundledAttribution = "Made with Natural Earth (naturalearthdata.com, public domain)"
)

// params are what a run is asked for, in a page's address or as CLI flags.
type params struct {
	lat            float64
	lon            float64
	surface        string        // Comma-separated surface PMTiles v3 paths or URLs.
	ortho          string        // Comma-separated high-res ortho PMTiles v3 paths or URLs (tried first).
	lights         string        // Comma-separated night-lights PMTiles v3 paths or URLs.
	overview       string        // Optional custom equirectangular surface overview image.
	lightsOverview string        // Optional custom equirectangular lights overview image.
	scale          float64       // Render scale (0 means 1).
	feather        float64       // Sparse tile outer-edge feather fraction in [0, 1].
	maxDecodes     int           // Tile decode + upload cap per frame (0 means 2).
	tileMB         int           // GPU tile cache cap in MiB (0 means 32).
	unlit          bool          // Disable day/night shading and city lights.
	frames         int           // Stop after N frames (0 runs until closed).
	duration       time.Duration // Record 30 s flight buckets over this duration.
	exit           bool          // Stop the host when duration completes.
}

// stats is the periodic readout shown over the canvas or in the window title.
type stats struct {
	Frames                             int
	FPS                                float64
	MedianMs, P95Ms, WorstMs, PeriodMs float64
	MissedSlots, Window                int
	Width, Height                      int
	PixelsPerCSS, RenderScale          float64
	Lat, Lon                           float64
	AltitudeM, Speed                   float64
	Paused, Unlit                      bool
	GlobeOpacity                       float64
	Patches, Triangles                 int
	TilesResident, PendingTiles        int
	TileMB, PeakTileMB, OverviewMB     float64
	GlobePipelines                     int
	Sources                            string
	Attribution                        string
	CostMs                             float64
	UpdateMs, FrameMs, EncodeMs        float64
	AcquireMs, SubmitMs, PresentMs     float64
	HeapMB, FootprintMB                float64
}

type flightBucket struct {
	Bucket        int     `json:"bucket"`
	Frames        int     `json:"frames"`
	FPS           float64 `json:"fps"`
	MedianMs      float64 `json:"medianMs"`
	P95Ms         float64 `json:"p95Ms"`
	WorstMs       float64 `json:"worstMs"`
	TilesResident int     `json:"tilesResident"`
	TileMB        float64 `json:"tileMB"`
	PeakTileMB    float64 `json:"peakTileMB"`
	HeapMB        float64 `json:"heapMB"`
	FootprintMB   float64 `json:"footprintMB,omitempty"`
}

type app struct {
	p           params
	host        *nt3dhost.Host
	session     *nt3d.GPUSession
	scene       *nt3d.Scene
	globe       *nt3dglobe.Globe
	archives    *multiArchiveSource
	flight      *flight
	groundRoot  nt3d.NodeID
	groundTris  int
	groundShown bool
	sourcesDesc string
	attribution string

	scale      float64
	unlit      bool
	paused     bool
	frames     int
	draws      []nt3d.Draw
	cost       time.Duration
	updateCost time.Duration
	frameCost  time.Duration
	encodeCost time.Duration
	lastTime   time.Duration

	bucketDur   time.Duration
	bucketIdx   int
	bucketTimes []float64
	buckets     []flightBucket
	runElapsed  time.Duration
}

func main() {
	p := readParams()
	if p.maxDecodes <= 0 {
		p.maxDecodes = 2
	}
	if p.tileMB <= 0 {
		p.tileMB = 32
	}
	a := &app{
		p:     p,
		scale: 1.0,
		unlit: p.unlit,
	}
	if p.scale > 0 && p.scale <= 1.0 {
		a.scale = p.scale
	}
	if err := a.load(); err != nil {
		fail(err)
		return
	}
	defer func() {
		if a.globe != nil {
			_ = a.globe.Close()
		}
		if a.archives != nil {
			_ = a.archives.Close()
		}
		if a.session != nil {
			_ = a.session.Close()
		}
	}()

	onControl(a.control)
	err := nt3dhost.Run(nt3dhost.App{
		Setup:   a.setup,
		Frame:   a.draw,
		Gesture: a.gesture,
		Key:     a.key,
		Event: func(e nt3dhost.Event) {
			switch e.Type {
			case nt3dhost.Resized:
				note("surface", fmt.Sprintf("%dx%d, %.2f pixels a css pixel, insets %.0f %.0f %.0f %.0f, avail %.0f MB",
					e.Size.Width, e.Size.Height, e.Size.ScaleX,
					e.Insets.Top, e.Insets.Right, e.Insets.Bottom, e.Insets.Left,
					float64(nt3dhost.AvailableMemory())/(1<<20)))
			case nt3dhost.Shown:
				a.lastTime = 0
			}
		},
	}, nt3dhost.Options{
		Title:       "nt3d globe",
		Width:       1024,
		Height:      720,
		RenderScale: a.scale,
	})
	if err != nil {
		note("stopped", err.Error())
	}
}

func (a *app) load() error {
	fl, err := newFlight(a.p.lat, a.p.lon)
	if err != nil {
		return fmt.Errorf("focus (%v, %v): %w", a.p.lat, a.p.lon, err)
	}
	a.flight = fl

	var surfaceImg, lightsImg image.Image
	usedBundled := false
	if a.p.overview != "" {
		status("Fetching overview " + a.p.overview + "…")
		raw, err := fetchBytes(a.p.overview)
		if err != nil {
			return err
		}
		surfaceImg, err = decodeOverviewImage(a.p.overview, raw)
		if err != nil {
			return err
		}
	} else {
		usedBundled = true
		surfaceImg, err = decodeOverviewImage("toon-dusk.png", bundledSurfacePNG)
		if err != nil {
			return err
		}
	}

	if a.p.lightsOverview != "" {
		status("Fetching lights overview " + a.p.lightsOverview + "…")
		raw, err := fetchBytes(a.p.lightsOverview)
		if err != nil {
			return err
		}
		lightsImg, err = decodeOverviewImage(a.p.lightsOverview, raw)
		if err != nil {
			return err
		}
	} else if a.p.overview == "" {
		usedBundled = true
		lightsImg, err = decodeOverviewImage("toon-lights.png", bundledLightsPNG)
		if err != nil {
			return err
		}
	}

	if usedBundled {
		a.attribution = bundledAttribution
		note("attribution", a.attribution)
	}

	src, desc, err := a.openSources()
	if err != nil {
		return err
	}
	a.archives = src
	a.sourcesDesc = desc
	note("sources", desc)
	note("focus", fmt.Sprintf("%.4f, %.4f", a.p.lat, a.p.lon))

	scene := nt3d.NewScene()
	groundRoot, groundTris, err := buildLocalGroundScene(scene)
	if err != nil {
		return err
	}
	a.scene = scene
	a.groundRoot = groundRoot
	a.groundTris = groundTris
	a.groundShown = true

	var globeSrc nt3dglobe.Source
	maxZoom := 8
	workers := 0
	if src != nil {
		globeSrc = src
		maxZoom = src.MaxZoom()
		if src.remote {
			workers = 2
		}
	}

	g, err := nt3dglobe.New(scene, nt3dglobe.Options{
		Name:               "earth",
		Frame:              fl.enu,
		Overview:           surfaceImg,
		LightsOverview:     lightsImg,
		Source:             globeSrc,
		MaxZoom:            maxZoom,
		EdgeFeather:        a.p.feather,
		MaxDecodesPerFrame: a.p.maxDecodes,
		MaxTileBytes:       int64(a.p.tileMB) << 20,
		Workers:            workers,
		Sun:                fl.sun,
		Unlit:              a.unlit,
		FadeStart:          2_400,
		FadeEnd:            750,
	})
	if err != nil {
		return err
	}
	a.globe = g
	return nil
}

func (a *app) openSources() (*multiArchiveSource, string, error) {
	openList := func(spec string) ([]*pmtilesArchive, []string, bool, error) {
		var arcs []*pmtilesArchive
		var names []string
		remote := false
		for _, part := range strings.Split(spec, ",") {
			ref := strings.TrimSpace(part)
			if ref == "" {
				continue
			}
			status("Opening " + ref + "…")
			arc, rem, err := openArchive(ref)
			if err != nil {
				for _, prev := range arcs {
					_ = prev.Close()
				}
				return nil, nil, false, err
			}
			arcs = append(arcs, arc)
			names = append(names, fmt.Sprintf("%s (z%d..%d)", shortRef(ref), arc.hdr.MinZoom, arc.hdr.MaxZoom))
			if rem {
				remote = true
			}
		}
		return arcs, names, remote, nil
	}

	orthoArcs, orthoNames, orthoRem, err := openList(a.p.ortho)
	if err != nil {
		return nil, "", err
	}
	surfArcs, surfNames, surfRem, err := openList(a.p.surface)
	if err != nil {
		for _, arc := range orthoArcs {
			_ = arc.Close()
		}
		return nil, "", err
	}
	lightArcs, lightNames, lightRem, err := openList(a.p.lights)
	if err != nil {
		for _, arc := range orthoArcs {
			_ = arc.Close()
		}
		for _, arc := range surfArcs {
			_ = arc.Close()
		}
		return nil, "", err
	}

	if len(orthoArcs) == 0 && len(surfArcs) == 0 && len(lightArcs) == 0 {
		return nil, "bundled overview (no tile archive)", nil
	}
	var labels []string
	labels = append(labels, orthoNames...)
	labels = append(labels, surfNames...)
	for _, ln := range lightNames {
		labels = append(labels, "lights:"+ln)
	}
	return &multiArchiveSource{
		ortho:   orthoArcs,
		surface: surfArcs,
		lights:  lightArcs,
		remote:  orthoRem || surfRem || lightRem,
	}, strings.Join(labels, " + "), nil
}

func shortRef(ref string) string {
	if i := strings.LastIndexByte(ref, '/'); i >= 0 && i+1 < len(ref) {
		return ref[i+1:]
	}
	return ref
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

	tWarm := time.Now()
	// Pre-compile all 3 globe pipelines and the local ground scene's lit box
	// pipeline before frame 1 so the fall never stalls on shader compilation.
	_ = a.scene.SetVisible(a.groundRoot, true)
	a.groundShown = true
	if err := a.globe.Warm(a.session, a.flight.camera(), h.Format()); err != nil {
		return err
	}
	streetCam := nt3dcamscene.CameraFromState(a.flight.descent.Eval(descentDuration))
	if f, err := a.scene.Frame(streetCam, 64, 64); err == nil {
		if err := a.session.Warm(f, h.Format()); err != nil {
			return err
		}
	}
	// Restore initial orbit state before frame 1.
	a.syncGroundVisibility(a.flight.altitudeM())
	if err := a.globe.Update(a.flight.camera(), 64, 64); err != nil {
		return err
	}
	note("warmMs", ms(tWarm))
	note("globePipelines", nt3dglobe.PipelineCount)
	return nil
}

func (a *app) syncGroundVisibility(altM float64) {
	want := altM <= groundVisibleAltM
	if want != a.groundShown {
		_ = a.scene.SetVisible(a.groundRoot, want)
		a.groundShown = want
	}
}

func (a *app) draw(f *nt3dhost.Frame) error {
	began := time.Now()
	if !a.paused {
		a.flight.advance(f.Step)
	}
	alt := a.flight.altitudeM()
	a.syncGroundVisibility(alt)
	cam := a.flight.camera()

	tUpdate := time.Now()
	if err := a.globe.Update(cam, f.Size.Width, f.Size.Height); err != nil {
		return err
	}
	updateDur := time.Since(tUpdate)

	tFrame := time.Now()
	frame, err := a.scene.FrameInto(a.draws, cam, f.Size.Width, f.Size.Height, nt3d.FrameOptions{SkipHidden: true})
	a.draws = frame.Draws
	frameDur := time.Since(tFrame)
	if err != nil {
		return err
	}

	tEnc := time.Now()
	err = a.session.Encode(frame, f.Encoder, nt3d.GPUTarget{
		Color:  f.Target,
		Format: f.Format,
		Width:  f.Size.Width,
		Height: f.Size.Height,
	})
	encodeDur := time.Since(tEnc)
	if err != nil {
		return err
	}

	if a.frames == 0 {
		note("firstFrameMs", ms64(updateDur+frameDur+encodeDur))
	}
	a.frames++
	note("frames", a.frames)
	a.cost += time.Since(began)
	a.updateCost += updateDur
	a.frameCost += frameDur
	a.encodeCost += encodeDur

	if a.frames%30 == 0 {
		a.readout(f.Size)
	}
	if a.p.frames > 0 && a.frames >= a.p.frames {
		a.host.Stop()
	}

	var dt time.Duration
	if a.lastTime > 0 {
		dt = f.Time - a.lastTime
	}
	a.lastTime = f.Time
	if a.p.duration > 0 && dt > 0 {
		a.recordBucket(dt)
	}
	return nil
}

func (a *app) recordBucket(dt time.Duration) {
	a.bucketDur += dt
	a.runElapsed += dt
	a.bucketTimes = append(a.bucketTimes, ms64(dt))
	if a.bucketDur < 30*time.Second && a.runElapsed < a.p.duration {
		return
	}
	n := len(a.bucketTimes)
	if n == 0 {
		return
	}
	slices.Sort(a.bucketTimes)
	med := a.bucketTimes[n/2]
	p95 := a.bucketTimes[min(n-1, int(float64(n)*0.95))]
	worst := a.bucketTimes[n-1]
	var fps float64
	if med > 0 {
		fps = 1000.0 / med
	}
	gs := a.globe.Stats()
	a.bucketIdx++
	b := flightBucket{
		Bucket:        a.bucketIdx,
		Frames:        n,
		FPS:           fps,
		MedianMs:      med,
		P95Ms:         p95,
		WorstMs:       worst,
		TilesResident: gs.TilesResident,
		TileMB:        float64(gs.TileGPUBytes) / (1 << 20),
		PeakTileMB:    float64(gs.PeakTileGPUBytes) / (1 << 20),
		HeapMB:        heapMB(),
		FootprintMB:   physFootprintMB(),
	}
	a.buckets = append(a.buckets, b)
	if text, err := json.Marshal(b); err == nil {
		note("flightBucket", string(text))
	}
	a.bucketDur = 0
	a.bucketTimes = a.bucketTimes[:0]
	if a.runElapsed >= a.p.duration {
		if text, err := json.Marshal(a.buckets); err == nil {
			note("flightSummary", string(text))
		}
		send("duration done")
		a.p.duration = 0
		if a.p.exit {
			a.host.Stop()
		}
	}
}

func (a *app) readout(size nt3dhost.Size) {
	ft := a.host.FrameTimes()
	ht := a.host.HostTimes()
	gs := a.globe.Stats()
	tris := gs.TrianglesDrawn
	if a.groundShown {
		tris += a.groundTris
	}
	s := stats{
		Frames:         a.frames,
		MedianMs:       ms64(ft.Median),
		P95Ms:          ms64(ft.P95),
		WorstMs:        ms64(ft.Worst),
		PeriodMs:       ms64(ft.Period),
		MissedSlots:    ft.MissedSlots,
		Window:         ft.Frames,
		Width:          size.Width,
		Height:         size.Height,
		PixelsPerCSS:   size.ScaleX,
		RenderScale:    a.scale,
		Lat:            a.p.lat,
		Lon:            a.p.lon,
		AltitudeM:      a.flight.altitudeM(),
		Speed:          a.flight.speed,
		Paused:         a.paused,
		Unlit:          a.unlit,
		GlobeOpacity:   gs.Opacity,
		Patches:        gs.PatchesDrawn,
		Triangles:      tris,
		TilesResident:  gs.TilesResident,
		PendingTiles:   gs.PendingRequests,
		TileMB:         float64(gs.TileGPUBytes) / (1 << 20),
		PeakTileMB:     float64(gs.PeakTileGPUBytes) / (1 << 20),
		OverviewMB:     float64(gs.OverviewGPUBytes) / (1 << 20),
		GlobePipelines: gs.Pipelines,
		Sources:        a.sourcesDesc,
		Attribution:    a.attribution,
		CostMs:         ms64(a.cost) / 30,
		UpdateMs:       ms64(a.updateCost) / 30,
		FrameMs:        ms64(a.frameCost) / 30,
		EncodeMs:       ms64(a.encodeCost) / 30,
		AcquireMs:      ms64(ht.Acquire),
		SubmitMs:       ms64(ht.Submit),
		PresentMs:      ms64(ht.Present),
		HeapMB:         heapMB(),
		FootprintMB:    physFootprintMB(),
	}
	if ft.Median > 0 {
		s.FPS = float64(time.Second) / float64(ft.Median)
	}
	a.cost, a.updateCost, a.frameCost, a.encodeCost = 0, 0, 0, 0
	show(a.host, s)
}

func (a *app) gesture(g nt3dhost.Gesture) {
	switch g.Type {
	case nt3dgesture.Drag:
		a.flight.look(-g.DX*0.22, -g.DY*0.22)
	case nt3dgesture.Pinch:
		a.flight.scaleSpeed(g.Scale)
	case nt3dgesture.Tap:
		if g.Fingers >= 2 {
			a.flight.resetLook()
		}
	case nt3dgesture.LongPress:
		if !panel(a.scale, a.flight.speed, a.unlit, a.paused) {
			next := 0.5
			if a.scale < 0.75 {
				next = 1.0
			}
			a.control("scale", next)
		}
	}
}

func (a *app) key(k nt3dhost.Key) {
	if !k.Down {
		return
	}
	switch k.Code {
	case "Space", "KeyP":
		if !k.Repeat {
			a.paused = !a.paused
		}
	case "KeyL":
		if !k.Repeat {
			a.unlit = !a.unlit
			a.globe.SetShading(!a.unlit)
		}
	case "KeyR", "Digit0":
		a.flight.resetLook()
		a.flight.setSpeed(1.0)
	case "ArrowLeft":
		a.flight.look(3.5, 0)
	case "ArrowRight":
		a.flight.look(-3.5, 0)
	case "ArrowUp":
		a.flight.look(0, 3.0)
	case "ArrowDown":
		a.flight.look(0, -3.0)
	case "Equal", "NumpadAdd":
		a.flight.scaleSpeed(1.25)
	case "Minus", "NumpadSubtract":
		a.flight.scaleSpeed(0.8)
	}
}

func (a *app) control(key string, value float64) {
	switch key {
	case "scale":
		if a.host == nil || value <= 0 || value > 1 {
			return
		}
		if err := a.host.SetRenderScale(value); err != nil {
			fail(err)
			return
		}
		a.scale = value
	case "speed":
		a.flight.setSpeed(value)
	case "shading":
		a.unlit = value == 0
		a.globe.SetShading(!a.unlit)
	case "pause":
		a.paused = value != 0
	case "reset":
		a.flight.resetLook()
	}
}

func ms(t time.Time) float64 { return ms64(time.Since(t)) }

func ms64(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func heapMB() float64 {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return float64(mem.HeapAlloc) / (1 << 20)
}
