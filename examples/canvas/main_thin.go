// Copyright (c) 2026 Neomantra Corp.

//go:build thin && js && wasm

// With the thin tag the browser build leaves the window library out: it
// asks for the device itself, configures the page's canvas as a surface, and
// draws one frame for each one the browser offers. It is here to be measured
// against the window library's build, in size and on a phone.
//
// In the page's address, ?scale=0.5 draws half the pixels each way and lets
// the browser scale the canvas up, and ?limits asks the device for
// everything the adapter offers.
package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"syscall/js"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
)

func main() {
	if err := run(); err != nil {
		fail(err)
	}
}

func run() error {
	scene, camera, err := newScene()
	if err != nil {
		return err
	}
	query := js.Global().Get("URLSearchParams").New(js.Global().Get("location").Get("search"))
	scale := 1.0
	if s := query.Call("get", "scale"); s.Truthy() {
		if v, err := strconv.ParseFloat(s.String(), 64); err == nil && v > 0.05 && v <= 1 {
			scale = v
		}
	}

	inst, err := wgpu.CreateInstance(nil)
	if err != nil {
		return fmt.Errorf("instance: %w", err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		return fmt.Errorf("adapter: %w", err)
	}
	var desc *wgpu.DeviceDescriptor
	if query.Call("has", "limits").Bool() {
		desc = &wgpu.DeviceDescriptor{RequiredLimits: adapter.Limits()}
	}
	dev, err := adapter.RequestDevice(desc)
	if err != nil {
		return fmt.Errorf("device: %w", err)
	}
	if limits, err := json.Marshal(dev.Limits()); err == nil {
		note("deviceLimits", string(limits))
	}
	canvas := js.Global().Get("document").Call("querySelector", "canvas")
	surface, err := inst.CreateSurfaceFromCanvas(canvas)
	if err != nil {
		return fmt.Errorf("surface: %w", err)
	}
	format := adapter.GetSurfaceCapabilities(surface).Formats[0] // The browser's preferred format.
	t := time.Now()
	session, err := nt3d.NewGPUSession(dev)
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	note("sessionMs", ms(t))
	note("startedAt", time.Now().UnixMilli())

	var (
		frame         js.Func
		width, height int
		frames        int
		last          float64
		failed        bool
	)
	draw := func(now float64) error {
		dt := 0.0
		if last > 0 {
			dt = min((now-last)/1000, 0.1)
		}
		last = now
		camera.Azimuth += dt * 30
		ratio := js.Global().Get("devicePixelRatio").Float() * scale
		w, h := int(canvas.Get("clientWidth").Float()*ratio), int(canvas.Get("clientHeight").Float()*ratio)
		if w < 1 || h < 1 {
			return nil
		}
		if w != width || h != height {
			canvas.Set("width", w)
			canvas.Set("height", h)
			if err := surface.Configure(dev, &wgpu.SurfaceConfiguration{Width: uint32(w), Height: uint32(h), Format: format, Usage: gputypes.TextureUsageRenderAttachment, AlphaMode: gputypes.CompositeAlphaModeOpaque}); err != nil {
				return fmt.Errorf("configure: %w", err)
			}
			width, height = w, h
			note("surface", fmt.Sprintf("%dx%d %v, scale %g (thin)", w, h, format, ratio))
		}
		tex, _, err := surface.GetCurrentTexture()
		if err != nil {
			return fmt.Errorf("surface texture: %w", err)
		}
		view, err := tex.CreateView(nil)
		if err != nil {
			return fmt.Errorf("surface view: %w", err)
		}
		defer view.Release()
		f, err := scene.Frame(camera, w, h)
		if err != nil {
			return fmt.Errorf("frame: %w", err)
		}
		t := time.Now()
		if err := session.Render(f, nt3d.GPUTarget{Color: view, Format: format, Width: w, Height: h}); err != nil {
			return fmt.Errorf("render: %w", err)
		}
		if frames == 0 {
			note("firstEncodeMs", ms(t))
		}
		frames++
		note("frames", frames)
		return nil
	}
	frame = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if failed {
			return nil
		}
		js.Global().Call("requestAnimationFrame", frame)
		if err := draw(args[0].Float()); err != nil {
			failed = true
			fail(err)
		}
		return nil
	})
	js.Global().Call("requestAnimationFrame", frame)
	select {}
}
