// Copyright (c) 2026 Neomantra Corp.

//go:build thin && js && wasm

// With the thin tag the browser build runs through the host module
// (nimbleterminal.dev/nt3d/host) and leaves the window library out: the
// host asks for the device, sizes the page's canvas, runs the frame loop,
// and turns touches into gestures. A drag turns the camera, a pinch moves
// it nearer or farther, a tap is counted, and a long press switches between
// drawing every pixel and half of them each way.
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

func main() {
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
			if frames%60 == 0 {
				ft := host.FrameTimes()
				// When the garbage collector last ran, to set against the
				// waits between frames the page records: in a browser it
				// runs on the frame's own thread.
				var mem runtime.MemStats
				runtime.ReadMemStats(&mem)
				ends := ""
				for i := uint32(0); i < min(mem.NumGC, 12); i++ {
					ends += fmt.Sprintf("%d ", mem.PauseEnd[(mem.NumGC-1-i)%256]/1e6)
				}
				note("gc", fmt.Sprintf("%d collections, %.1f ms paused in all, heap %.1f MB, allocated %.1f MB in all; ended at %s", mem.NumGC, float64(mem.PauseTotalNs)/1e6, float64(mem.HeapAlloc)/(1<<20), float64(mem.TotalAlloc)/(1<<20), ends))
				note("frameTimes", fmt.Sprintf("median %v, p95 %v, worst %v, period %v, missed %d of %d", ft.Median.Round(100*time.Microsecond), ft.P95.Round(100*time.Microsecond), ft.Worst.Round(100*time.Microsecond), ft.Period.Round(100*time.Microsecond), ft.Missed, ft.Frames))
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
	}, nt3dhost.Options{})
	if session != nil {
		_ = session.Close()
	}
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}
