// Copyright (c) 2026 Neomantra Corp.

// Command canvas is the smallest app on the host module
// (nimbleterminal.dev/nt3d/host): a torus and a ball, drawn by a GPUSession
// into the target the host hands it each frame, in a native window and, built
// for the browser (GOOS=js GOARCH=wasm), on a page's canvas. The host asks
// for the device, sizes the target, runs the frame loop, and turns touches
// and the mouse into gestures: a drag turns the camera, a pinch or the wheel
// moves it nearer or farther, a tap is counted, and a long press switches
// between drawing every pixel and half of them each way.
//
// It exists to be loaded on a device, a phone above all, to learn how nt3d
// runs there: its page (web/) shows what it observes over the canvas and
// posts it to the server that served it (cmd/nt3d-serve).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

func main() {
	maxFrames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()
	scene, camera, err := newScene()
	if err != nil {
		fail(err)
		return
	}
	var (
		host    *nt3dhost.Host
		session *nt3d.GPUSession
		frames  int
		held    bool // A finger is dragging: the camera stops turning by itself.
		half    bool
		cost    time.Duration // Spent in Frame since the last readout.
		counts  = map[nt3dgesture.Type]int{}
	)
	err = nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			host = h
			if limits, err := json.Marshal(h.Limits()); err == nil {
				note("deviceLimits", string(limits))
			}
			t := time.Now()
			var err error
			session, err = nt3d.NewGPUSession(h.Device())
			note("sessionMs", ms(t))
			note("startedAt", time.Now().UnixMilli())
			return err
		},
		Frame: func(f *nt3dhost.Frame) error {
			began := time.Now()
			defer func() { cost += time.Since(began) }()
			if !held {
				camera.Azimuth += f.Step.Seconds() * 30
			}
			frame, err := scene.Frame(camera, f.Size.Width, f.Size.Height)
			if err != nil {
				return err
			}
			if err := session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height}); err != nil {
				return err
			}
			frames++
			note("frames", frames)
			if *maxFrames > 0 && frames >= *maxFrames {
				host.Stop()
			}
			if frames%60 == 0 {
				// What the app's own work costs a frame, whatever rate the
				// display offers: building the frame and encoding it.
				note("frameCost", fmt.Sprintf("%.2f ms a frame in the app", float64(cost.Microseconds())/60/1000))
				cost = 0
				ft := host.FrameTimes()
				ht := host.HostTimes()
				note("gc", collections())
				note("frameTimes", fmt.Sprintf("median %v, p95 %v, worst %v, period %v, %d missed slots (%d frames)", ft.Median.Round(100*time.Microsecond), ft.P95.Round(100*time.Microsecond), ft.Worst.Round(100*time.Microsecond), ft.Period.Round(100*time.Microsecond), ft.MissedSlots, ft.Frames))
				if ht.Frames > 0 {
					note("hostTimes", fmt.Sprintf("host acquire %v, submit %v, present %v", ht.Acquire.Round(10*time.Microsecond), ht.Submit.Round(10*time.Microsecond), ht.Present.Round(10*time.Microsecond)))
				}
			}
			return nil
		},
		Gesture: func(g nt3dhost.Gesture) {
			counts[g.Type]++
			switch g.Type {
			case nt3dgesture.DragStart:
				held = true
			case nt3dgesture.Drag:
				camera.Azimuth -= g.DX * 0.4
				camera.Elevation = min(max(camera.Elevation+g.DY*0.4, -85), 85)
			case nt3dgesture.DragEnd:
				held = false
			case nt3dgesture.Pinch:
				camera.Distance = min(max(camera.Distance/g.Scale, 2), 40)
			case nt3dgesture.LongPress:
				half = !half
				scale := 1.0
				if half {
					scale = 0.5
				}
				if err := host.SetRenderScale(scale); err != nil {
					fail(err)
				}
			}
			note("gestures", fmt.Sprintf("%d taps, %d long presses, %d drags, %d pinches; last at css %.0f,%.0f pixel %d,%d",
				counts[nt3dgesture.Tap], counts[nt3dgesture.LongPress], counts[nt3dgesture.DragStart], counts[nt3dgesture.PinchStart], g.X, g.Y, g.PX, g.PY))
		},
		Event: func(e nt3dhost.Event) {
			switch e.Type {
			case nt3dhost.Resized:
				note("surface", fmt.Sprintf("%dx%d, %.2f pixels a css pixel, insets %.0f %.0f %.0f %.0f (host)", e.Size.Width, e.Size.Height, e.Size.ScaleX, e.Insets.Top, e.Insets.Right, e.Insets.Bottom, e.Insets.Left))
			case nt3dhost.Hidden:
				note("lifecycle", "hidden")
			case nt3dhost.Shown:
				note("lifecycle", "shown again")
			}
		},
	}, nt3dhost.Options{Title: "nt3d canvas", Width: 960, Height: 640})
	if session != nil {
		_ = session.Close()
	}
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}
