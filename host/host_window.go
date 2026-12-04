// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"log"
	"time"

	"github.com/gogpu/gogpu"
	"github.com/gogpu/gpucontext"
	"github.com/gogpu/wgpu"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// platform is what a native window adds to a Host.
type platform struct {
	window         *gogpu.App
	started        time.Time
	mouseX, mouseY float64 // Where the cursor last was, in points: a wheel step says nothing of it.
	setUp          bool
	unreported     bool   // A frame was drawn whose submit the app has not been told of.
	frameArg       Frame  // The Frame handed to the app, reused.
	scaler         scaler // The target of a frame drawn with fewer pixels than the surface has.
}

// Run runs app in a native window, on the GoGPU window library: the same
// app that runs in a page runs here, for development on a desk. It returns
// when the window is closed or the app stops the host (nil), or when
// something fails, which is also logged. Call it from the main goroutine.
//
// The mouse makes the gestures: a click is a tap, a held click a long
// press, a press and move a drag, the wheel a pinch about the cursor.
//
// A render scale or a pixel budget makes the target smaller than the
// window's surface, as in a page: the app draws into a texture of the
// host's, which the host scales up to the surface, filtered, in the same
// frame.
//
// Three things differ from a page or iOS. The device is the window library's,
// with WebGPU's default limits. The library submits a frame after its draw
// returns without saying so, so App.Submitted is called as the next frame
// begins. And the swapchain view is acquired before App.Frame runs, so
// Frame.SkipPresent skips submitting the host's scaler pass while the window
// library still presents the acquired surface.
func Run(app App, opt Options) error {
	h := newHost(app, opt)
	h.started = time.Now()
	width, height := opt.Width, opt.Height
	if width <= 0 || height <= 0 {
		width, height = 1024, 720
	}
	title := opt.Title
	if title == "" {
		title = "nt3d"
	}
	h.window = gogpu.NewApp(gogpu.DefaultConfig().WithTitle(title).WithSize(width, height).WithContinuousRender(true))
	now := func() time.Duration { return time.Since(h.started) }

	events := h.window.EventSource()
	button := func(phase nt3dgesture.Phase) func(gpucontext.MouseButton, float64, float64) {
		return func(b gpucontext.MouseButton, x, y float64) {
			h.mouseX, h.mouseY = x, y
			if b == gpucontext.MouseButtonLeft { // The primary button makes the gestures.
				h.pointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: phase, X: x, Y: y, Time: now()})
			}
		}
	}
	events.OnMousePress(button(nt3dgesture.Down))
	events.OnMouseRelease(button(nt3dgesture.Up))
	events.OnMouseMove(func(x, y float64) {
		h.mouseX, h.mouseY = x, y
		h.pointer(nt3dgesture.Pointer{Kind: nt3dgesture.Mouse, Phase: nt3dgesture.Move, X: x, Y: y, Time: now()})
	})
	events.OnScroll(func(_, dy float64) {
		// A notch away from the user is a step toward the screen.
		h.wheel(h.mouseX, h.mouseY, -dy*h.recognizer.Config().WheelStep, now())
	})
	events.OnKeyPress(func(k gpucontext.Key, mods gpucontext.Modifiers) { h.key(windowKey(k, mods, true)) })
	events.OnKeyRelease(func(k gpucontext.Key, mods gpucontext.Modifiers) { h.key(windowKey(k, mods, false)) })
	h.window.OnFocus(func(focused bool) {
		if focused {
			h.activated()
		} else {
			h.deactivated(now())
		}
	})
	h.window.OnSuspended(func() { h.hidden(now()) })
	h.window.OnResumed(h.shown)
	h.window.OnDeviceLost(func(err error) { h.lost(err.Error()) })
	h.window.OnDraw(h.draw)

	err := h.window.Run()
	h.closeTimers()
	h.scaler.release()
	if h.err != nil {
		return h.err
	}
	return err
}

// draw draws one frame of the window.
func (h *Host) draw(dc *gogpu.Context) {
	if h.done {
		h.window.Quit()
		return
	}
	if !h.setUp {
		provider := h.window.GPUContextProvider()
		if provider == nil || provider.Device().IsNil() {
			return // Not yet.
		}
		h.setUp = true
		h.device = wgpu.DeviceFromHandle(provider.Device())
		h.limits = h.device.Limits()
		h.format = dc.Format()
		if h.app.Setup != nil {
			if err := h.app.Setup(h); err != nil {
				h.Fail(err)
				h.window.Quit()
				return
			}
		}
	}
	if h.unreported {
		h.unreported = false
		h.markTimersSubmitted()
		if h.app.Submitted != nil {
			h.app.Submitted()
		}
	}
	w, height := dc.SurfaceSize()
	encoder := dc.CommandEncoder()
	if w == 0 || height == 0 || encoder == nil {
		return
	}
	scale := dc.ScaleFactor()
	if !(scale > 0) {
		scale = 1
	}
	now := time.Since(h.started)
	fail := func(err error) {
		h.Fail(err)
		h.window.Quit()
	}
	// Asked for fewer pixels than the surface has, the app draws into a
	// texture of the host's, which the host then scales up to the surface.
	target := dc.SurfaceView()
	var step time.Duration
	viewport, fewer := windowViewport(w, height, scale, h.opt)
	if fewer {
		var err error
		if step, _, err = h.begin(now, viewport, Insets{}); err != nil {
			fail(err)
			return
		}
		if fewer = !h.size.Empty(); fewer {
			if target, err = h.scaler.target(h.device, h.format, h.size.Width, h.size.Height); err != nil {
				fail(err)
				return
			}
		}
	} else {
		step, _ = h.beginSized(now, Size{Width: int(w), Height: int(height), ScaleX: scale, ScaleY: scale}, Insets{})
	}
	if h.app.Frame == nil || h.done {
		return
	}
	h.frameArg = Frame{Step: step, Time: now, Target: target, Format: h.format, Size: h.size, Encoder: encoder}
	if err := h.app.Frame(&h.frameArg); err != nil {
		fail(err)
		return
	}
	if h.frameArg.skipPresent {
		if h.done {
			h.window.Quit()
		}
		return
	}
	if fewer {
		if err := h.scaler.draw(encoder, dc.SurfaceView()); err != nil {
			fail(err)
			return
		}
	}
	dc.MarkPreserveContent() // What the app drew is the frame: do not clear it.
	h.unreported = true
	if h.done {
		h.window.Quit()
	}
}

// SetTitle names the window.
func (h *Host) SetTitle(title string) { h.window.SetTitle(title) }

// showBanner puts a failure where the user can read it: a desk has a terminal.
func (h *Host) showBanner(logText, _ string) { showFailure(logText) }

func (h *Host) simulateDeviceLost(reason string) {
	h.lost(reason)
	if h.window != nil {
		h.window.Quit()
	}
}

func showFailure(text string) { log.Print(text) }

func resourceDir() string { return "." }

func availableMemory() int64 { return 0 }
