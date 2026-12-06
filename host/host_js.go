// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package nt3dhost

import (
	"errors"
	"fmt"
	"math"
	"syscall/js"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// platform is what the browser adds to a Host: the canvas and its surface,
// and the listeners that feed it.
type platform struct {
	canvas       js.Value
	probe        js.Value // An element padded by the safe-area insets, to read them from.
	instance     *wgpu.Instance
	adapter      *wgpu.Adapter
	surface      *wgpu.Surface
	listeners    []pageListener
	frame        js.Func
	frameID      int
	framePending bool
	finished     chan struct{}
	frameArg     Frame // The Frame handed to the app, reused.

	// The display, read again only when the page says it changed: each
	// read is a call into the page.
	stale        bool
	cssW, cssH   float64
	ratio        float64
	left, top    float64 // The canvas's corner, in the viewport's CSS pixels.
	insets       Insets
	configuredW  int
	configuredH  int
	hiddenBefore bool
}

// Run runs app in the page: it finds or adds a canvas and makes it fill
// the viewport, asks the browser for a device, and calls app.Frame once
// for each frame the browser offers while the page is shown. It returns
// when the app stops the host (nil) or something fails, and a failure is
// also written over the page, where it can be read on a phone.
//
// Call Run from the program's main goroutine; it waits on the browser for
// the adapter and the device.
//
// The host takes the whole page for the app: besides the canvas it stops
// the page scrolling, zooming and selecting, and refuses each touch on the
// canvas where it starts, which is what keeps a phone's browser from
// answering a held finger with a magnifier or an edge swipe with its back
// gesture. The pointer events still arrive. A control laid over the canvas
// should set the CSS touch-action: manipulation, or two quick taps on it
// zoom the page.
//
// A lost device is not recovered: the app gets a DeviceLost event, Run
// returns ErrDeviceLost, and the page says so. Loading the page again
// starts over.
func Run(app App, opt Options) error {
	h := newHost(app, opt)
	h.finished = make(chan struct{})
	h.stale = true
	if err := h.open(); err != nil {
		h.Fail(err)
		h.close()
		return h.err
	}
	if app.Setup != nil {
		if err := app.Setup(h); err != nil {
			h.Fail(err)
			h.close()
			return h.err
		}
	}
	h.listen()
	h.scheduleFrame()
	<-h.finished
	h.close()
	return h.err
}

func (h *Host) open() error {
	doc := js.Global().Get("document")
	gpu := js.Global().Get("navigator").Get("gpu")
	if !gpu.Truthy() {
		return ErrNoWebGPU
	}
	if h.opt.Title != "" {
		doc.Set("title", h.opt.Title)
	}
	if h.opt.Canvas != "" {
		h.canvas = doc.Call("querySelector", h.opt.Canvas)
		if !h.canvas.Truthy() {
			return fmt.Errorf("nt3dhost: the page has no canvas matching %q", h.opt.Canvas)
		}
	} else if h.canvas = doc.Call("querySelector", "canvas"); !h.canvas.Truthy() {
		h.canvas = doc.Call("createElement", "canvas")
		doc.Get("body").Call("appendChild", h.canvas)
	}
	for _, el := range []js.Value{doc.Get("documentElement"), doc.Get("body")} {
		el.Get("style").Set("cssText", el.Get("style").Get("cssText").String()+";margin:0;height:100%;overflow:hidden;overscroll-behavior:none;touch-action:none;-webkit-touch-callout:none;-webkit-user-select:none;user-select:none")
	}
	h.canvas.Get("style").Set("cssText", "position:fixed;inset:0;width:100vw;height:100vh;height:100dvh;display:block;touch-action:none;outline:none")
	h.probe = doc.Call("createElement", "div")
	h.probe.Get("style").Set("cssText", "position:fixed;visibility:hidden;pointer-events:none;padding:env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left)")
	doc.Get("body").Call("appendChild", h.probe)

	var err error
	if h.instance, err = wgpu.CreateInstance(nil); err != nil {
		return fmt.Errorf("%w: %w", ErrNoWebGPU, err)
	}
	if h.adapter, err = h.instance.RequestAdapter(nil); err != nil {
		return fmt.Errorf("%w: %w", ErrNoAdapter, err)
	}
	if h.device, err = requestHostDevice(h.adapter, h.opt.DefaultLimits); err != nil {
		return fmt.Errorf("%w: %w", ErrNoDevice, err)
	}
	h.limits = h.device.Limits()
	h.device.SetLostCallback(func(info wgpu.DeviceLostInfo) {
		if !h.done { // Not the host's own release of it.
			h.lost(info.Message)
			h.finish()
		}
	})
	h.device.SetUncapturedErrorCallback(func(e *wgpu.GPUError) {
		h.Fail(fmt.Errorf("%w: %s", ErrGPU, e.Error()))
		h.finish()
	})
	if h.surface, err = h.instance.CreateSurfaceFromCanvas(h.canvas); err != nil {
		return fmt.Errorf("nt3dhost: the canvas gave no surface: %w", err)
	}
	h.format = h.adapter.GetSurfaceCapabilities(h.surface).Formats[0] // The browser's preferred format first.
	return nil
}

// pageListener is one event listener the page host added, so close can
// remove it and then release the function.
type pageListener struct {
	target js.Value
	event  string
	fn     js.Func
}

// on listens for an event, remembering the listener to remove it at close.
func (h *Host) on(target js.Value, event string, passive bool, fn func(e js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !h.done {
			fn(args[0])
		}
		return nil
	})
	h.listeners = append(h.listeners, pageListener{target: target, event: event, fn: f})
	options := js.Global().Get("Object").New()
	options.Set("passive", passive)
	target.Call("addEventListener", event, f, options)
}

func (h *Host) listen() {
	doc, window := js.Global().Get("document"), js.Global()
	for phase, event := range map[nt3dgesture.Phase]string{nt3dgesture.Down: "pointerdown", nt3dgesture.Move: "pointermove", nt3dgesture.Up: "pointerup", nt3dgesture.Cancel: "pointercancel"} {
		h.on(h.canvas, event, true, func(e js.Value) {
			p := nt3dgesture.Pointer{
				ID:    e.Get("pointerId").Int(),
				Phase: phase,
				X:     e.Get("clientX").Float() - h.left,
				Y:     e.Get("clientY").Float() - h.top,
				Time:  milliseconds(e.Get("timeStamp").Float()),
			}
			switch e.Get("pointerType").String() {
			case "mouse":
				p.Kind = nt3dgesture.Mouse
			case "pen":
				p.Kind = nt3dgesture.Pen
			}
			if phase == nt3dgesture.Down {
				if p.Kind == nt3dgesture.Mouse && e.Get("button").Int() != 0 {
					return // The primary button makes the gestures.
				}
				// Keep the pointer's events coming to the canvas wherever it goes.
				h.canvas.Call("setPointerCapture", p.ID)
			}
			h.pointer(p)
		})
	}
	// Refusing a touch where it starts is what stops the browser acting on
	// it for itself: the magnifier, the back swipe, the double-tap zoom.
	refuse := func(e js.Value) { e.Call("preventDefault") }
	h.on(h.canvas, "touchstart", false, refuse)
	h.on(h.canvas, "contextmenu", false, refuse)
	h.on(h.canvas, "wheel", false, func(e js.Value) {
		e.Call("preventDefault")
		delta := e.Get("deltaY").Float()
		switch e.Get("deltaMode").Int() { // Lines and pages, as pixels.
		case 1:
			delta *= 33
		case 2:
			delta *= 100 * 8
		}
		h.wheel(e.Get("clientX").Float()-h.left, e.Get("clientY").Float()-h.top, delta, milliseconds(e.Get("timeStamp").Float()))
	})
	changed := func(js.Value) { h.stale = true }
	// Keys go to the app and still to the browser: its own shortcuts are
	// the user's.
	for _, event := range []string{"keydown", "keyup"} {
		down := event == "keydown"
		h.on(window, event, true, func(e js.Value) {
			code := e.Get("code")
			if code.Type() != js.TypeString {
				return
			}
			h.key(Key{
				Code: code.String(), Down: down, Repeat: down && e.Get("repeat").Truthy(),
				Shift: e.Get("shiftKey").Truthy(), Control: e.Get("ctrlKey").Truthy(), Alt: e.Get("altKey").Truthy(), Meta: e.Get("metaKey").Truthy(),
			})
		})
	}
	h.on(window, "resize", true, changed)
	h.on(window, "orientationchange", true, changed)
	h.on(window, "blur", true, func(js.Value) {
		if !h.hiddenBefore {
			h.deactivated(milliseconds(window.Get("performance").Call("now").Float()))
		}
	})
	h.on(window, "focus", true, func(js.Value) {
		h.activated()
	})
	if vv := window.Get("visualViewport"); vv.Truthy() {
		h.on(vv, "resize", true, changed)
	}
	h.on(doc, "visibilitychange", true, func(js.Value) {
		if doc.Get("hidden").Bool() {
			if !h.hiddenBefore {
				h.hiddenBefore = true
				h.hidden(milliseconds(window.Get("performance").Call("now").Float()))
			}
			return
		}
		if h.hiddenBefore {
			h.hiddenBefore = false
			h.stale = true
			h.shown()
		}
	})
	h.frame = js.FuncOf(func(_ js.Value, args []js.Value) any {
		h.framePending = false
		if h.done {
			h.finish()
			return nil
		}
		if !h.hiddenBefore {
			if err := h.draw(milliseconds(args[0].Float())); err != nil {
				h.Fail(err)
			}
		}
		if h.done {
			h.finish()
			return nil
		}
		h.scheduleFrame()
		return nil
	})
	// A page that starts hidden (a browser loading it ahead of showing it)
	// draws nothing until it is shown.
	h.hiddenBefore = doc.Get("hidden").Bool()
}

func milliseconds(ms float64) time.Duration {
	if math.IsNaN(ms) || ms < 0 || ms > 1e15 {
		return 0
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// measure reads the display from the page.
func (h *Host) measure() {
	h.stale = false
	rect := h.canvas.Call("getBoundingClientRect")
	h.left, h.top = rect.Get("left").Float(), rect.Get("top").Float()
	h.cssW, h.cssH = rect.Get("width").Float(), rect.Get("height").Float()
	h.ratio = js.Global().Get("devicePixelRatio").Float()
	style := js.Global().Call("getComputedStyle", h.probe)
	px := func(name string) float64 {
		v := js.Global().Call("parseFloat", style.Get(name)).Float()
		if math.IsNaN(v) {
			return 0
		}
		return v
	}
	h.insets = Insets{Top: px("paddingTop"), Right: px("paddingRight"), Bottom: px("paddingBottom"), Left: px("paddingLeft")}
}

// draw draws the frame offered at now.
func (h *Host) draw(now time.Duration) error {
	if h.stale {
		h.measure()
	}
	step, _, err := h.begin(now, Viewport{Width: h.cssW, Height: h.cssH, PixelRatio: h.ratio}, h.insets)
	if err != nil {
		return err
	}
	size := h.size
	if size.Empty() || h.done {
		return nil
	}
	if size.Width != h.configuredW || size.Height != h.configuredH {
		h.canvas.Set("width", size.Width)
		h.canvas.Set("height", size.Height)
		if err := h.surface.Configure(h.device, &wgpu.SurfaceConfiguration{Width: uint32(size.Width), Height: uint32(size.Height), Format: h.format, Usage: gputypes.TextureUsageRenderAttachment, AlphaMode: gputypes.CompositeAlphaModeOpaque}); err != nil {
			return fmt.Errorf("nt3dhost: configuring the canvas: %w", err)
		}
		h.configuredW, h.configuredH = size.Width, size.Height
	}
	if h.app.Frame == nil {
		return nil
	}
	tAcquire := time.Now()
	texture, _, err := h.surface.GetCurrentTexture()
	if err != nil {
		return h.gpuError("the canvas gave no texture", err)
	}
	view, err := texture.CreateView(nil)
	if err != nil {
		return h.gpuError("the canvas texture gave no view", err)
	}
	defer view.Release()
	acquireDur := time.Since(tAcquire)

	encoder, err := h.device.CreateCommandEncoder(nil)
	if err != nil {
		return h.gpuError("no command encoder", err)
	}
	h.frameArg = Frame{Step: step, Time: now, Target: view, Format: h.format, Size: size, Insets: h.insets, Encoder: encoder}
	if err := h.app.Frame(&h.frameArg); err != nil {
		encoder.DiscardEncoding()
		return err
	}
	if h.frameArg.skipPresent {
		encoder.DiscardEncoding()
		h.surface.DiscardTexture()
		return nil
	}
	tSubmit := time.Now()
	commands, err := encoder.Finish()
	if err != nil {
		return h.gpuError("the frame's commands were refused", err)
	}
	if _, err := h.device.Queue().Submit(commands); err != nil {
		return h.gpuError("the frame was not submitted", err)
	}
	submitDur := time.Since(tSubmit)
	h.markTimersSubmitted()
	h.hostMeter.Record(acquireDur, submitDur, 0)
	if h.app.Submitted != nil {
		h.app.Submitted()
	}
	return nil
}

func (h *Host) gpuError(what string, err error) error {
	if errors.Is(err, wgpu.ErrDeviceLost) {
		return fmt.Errorf("%w: %s: %w", ErrDeviceLost, what, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrGPU, what, err)
}

func (h *Host) finish() {
	select {
	case <-h.finished:
	default:
		close(h.finished)
	}
}

// scheduleFrame asks the page for another frame and remembers its id so
// close can cancel it. A frame is asked for only while the host is running.
func (h *Host) scheduleFrame() {
	h.frameID = js.Global().Call("requestAnimationFrame", h.frame).Int()
	h.framePending = true
}

// cancelFrame drops a frame that was asked for and has not run.
func (h *Host) cancelFrame() {
	if !h.framePending {
		return
	}
	js.Global().Call("cancelAnimationFrame", h.frameID)
	h.framePending = false
}

// close lets go of what the host holds in the page and on the GPU. The
// failure text, if any, stays on the page.
func (h *Host) close() {
	h.done = true
	h.closeTimers()
	h.cancelFrame()
	for _, l := range h.listeners {
		l.target.Call("removeEventListener", l.event, l.fn)
		l.fn.Release()
	}
	h.listeners = nil
	if h.frame.Truthy() {
		h.frame.Release()
	}
	if h.probe.Truthy() {
		h.probe.Call("remove")
	}
	if h.surface != nil {
		h.surface.Release()
	}
	if h.device != nil {
		h.device.Release()
	}
	if h.adapter != nil {
		h.adapter.Release()
	}
	if h.instance != nil {
		h.instance.Release()
	}
}

// SetTitle names the page.
func (h *Host) SetTitle(title string) { js.Global().Get("document").Set("title", title) }

// showBanner logs logText to the browser console and writes bannerText over the
// page, since on a phone nobody can open a console to find out why the canvas
// is blank.
func (h *Host) showBanner(logText, bannerText string) {
	js.Global().Get("console").Call("error", logText)
	renderFailureBanner(bannerText)
}

func (h *Host) simulateDeviceLost(reason string) {
	if !h.done {
		h.lost(reason)
		h.finish()
	}
}

func showFailure(text string) {
	js.Global().Get("console").Call("error", text)
	renderFailureBanner(text)
}

func renderFailureBanner(text string) {
	doc := js.Global().Get("document")
	body := doc.Get("body")
	if !body.Truthy() {
		return
	}
	el := doc.Call("getElementById", "nt3dhost-failure")
	if !el.Truthy() {
		el = doc.Call("createElement", "pre")
		el.Set("id", "nt3dhost-failure")
		el.Call("setAttribute", "role", "alert")
		el.Get("style").Set("cssText", "position:fixed;z-index:2147483647;left:0;right:0;bottom:0;margin:0;padding:12px max(12px,env(safe-area-inset-right)) max(12px,env(safe-area-inset-bottom)) max(12px,env(safe-area-inset-left));background:#7a1212;color:#fff;font:14px/1.4 ui-monospace,Menlo,monospace;white-space:pre-wrap;overflow-wrap:anywhere;-webkit-user-select:text;user-select:text")
		body.Call("appendChild", el)
	}
	el.Set("textContent", text)
}

func resourceDir() string { return "." }

func availableMemory() int64 { return 0 }
