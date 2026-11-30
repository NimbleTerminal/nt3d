// Copyright (c) 2026 Neomantra Corp.

//go:build !thin

// Command canvas is the smallest windowed nt3d app: a torus and a ball, drawn by a
// GPUSession straight into a GoGPU window's surface while the camera turns
// around it. It exists to be built for the browser (GOOS=js GOARCH=wasm) and
// loaded on a device, a phone above all, to learn whether nt3d starts and
// draws there: its page (web/) fills the viewport with the canvas, shows what
// it observes, and posts it to the server that served it (cmd/nt3d-serve).
//
// It has no input. Natively it opens a window and does the same.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"time"

	"github.com/gogpu/gogpu"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
)

func main() {
	maxFrames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()

	scene, camera, err := newScene()
	if err != nil {
		fail(err)
		return
	}

	app := gogpu.NewApp(gogpu.DefaultConfig().WithTitle("nt3d canvas").WithSize(960, 640).WithContinuousRender(true))
	var (
		session *nt3d.GPUSession
		frames  int
		failed  bool
		surface string // The surface as last told to the page.
	)
	// stop reports a failure once and draws no more: a frame that failed
	// would fail again sixty times a second.
	stop := func(what string, err error) {
		failed = true
		fail(fmt.Errorf("%s: %w", what, err))
	}
	app.OnUpdate(func(dt float64) { camera.Azimuth += dt * 30 })
	app.OnDraw(func(dc *gogpu.Context) {
		if failed {
			return
		}
		if session == nil {
			provider := app.GPUContextProvider()
			if provider == nil {
				return
			}
			var err error
			t := time.Now()
			if session, err = nt3d.NewGPUSessionFromProvider(provider); err != nil {
				stop("session", err)
				return
			}
			note("sessionMs", ms(t))
			if limits, err := json.Marshal(wgpu.DeviceFromHandle(provider.Device()).Limits()); err == nil {
				note("deviceLimits", string(limits))
			}
		}
		w, h := dc.SurfaceSize()
		enc := dc.CommandEncoder()
		if w == 0 || h == 0 || enc == nil {
			return
		}
		t := time.Now()
		f, err := scene.Frame(camera, int(w), int(h))
		if err != nil {
			stop("frame", err)
			return
		}
		if frames == 0 {
			note("firstFrameMs", ms(t))
			t = time.Now()
			defer func() { note("firstEncodeMs", ms(t)) }()
		}
		if err := session.Encode(f, enc, nt3d.GPUTarget{Color: dc.SurfaceView(), Format: dc.Format(), Width: int(w), Height: int(h)}); err != nil {
			stop("encode", err)
			return
		}
		dc.MarkPreserveContent()
		frames++
		if s := fmt.Sprintf("%dx%d %v, scale %g", w, h, dc.Format(), dc.ScaleFactor()); s != surface {
			surface = s
			note("surface", s)
		}
		note("frames", frames)
		if *maxFrames > 0 && frames >= *maxFrames {
			app.Quit()
		}
	})

	note("startedAt", time.Now().UnixMilli())
	err = app.Run()
	if session != nil {
		_ = session.Close()
	}
	if err != nil {
		fail(fmt.Errorf("run: %w", err))
	}
}
