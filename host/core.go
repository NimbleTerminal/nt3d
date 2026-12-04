// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"fmt"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// Host is the running host, as the app sees it: what it was given, and
// what it may ask for while running. Its methods are for the goroutine the
// app's functions are called on.
type Host struct {
	app App
	opt Options

	device *wgpu.Device
	format gputypes.TextureFormat
	limits gputypes.Limits

	size      Size
	insets    Insets
	sized     bool // A Resized event has been sent.
	clock     Clock
	meter     Meter
	hostMeter HostMeter
	timers    []*PassTimer
	last      time.Duration // When the frame before arrived; zero when there is none to measure from.
	timed     bool

	recognizer *nt3dgesture.Recognizer
	gestures   []nt3dgesture.Gesture // Reused for each batch recognized.

	done     bool  // The host is stopping.
	inactive bool  // Deactivated was sent without a matching Activated yet.
	err      error // Why, when it failed: what Run returns.

	platform // What the browser or the window adds.
}

func newHost(app App, opt Options) *Host {
	return &Host{
		app:        app,
		opt:        opt,
		clock:      Clock{MaxStep: opt.MaxStep},
		recognizer: nt3dgesture.New(opt.Gestures),
		gestures:   make([]nt3dgesture.Gesture, 0, 16),
	}
}

// Device is the device everything is drawn with.
func (h *Host) Device() *wgpu.Device { return h.device }

// Format is the format of every frame's target.
func (h *Host) Format() gputypes.TextureFormat { return h.format }

// Limits are the device's limits.
func (h *Host) Limits() gputypes.Limits { return h.limits }

// Size is the target's size as of the last frame begun.
func (h *Host) Size() Size { return h.size }

// Insets are the display's obstructed edges as of the last frame begun.
func (h *Host) Insets() Insets { return h.insets }

// FrameTimes are the running frame-time figures.
func (h *Host) FrameTimes() FrameTimes { return h.meter.Figures() }

// HostTimes are the running medians of the host's own per-frame work: waiting
// for the drawable (Acquire), finishing and submitting the encoder (Submit),
// and presenting the drawable (Present).
func (h *Host) HostTimes() HostTimes { return h.hostMeter.Figures() }

func (h *Host) markTimersSubmitted() {
	for _, pt := range h.timers {
		pt.MarkSubmitted()
	}
}

func (h *Host) closeTimers() {
	for _, pt := range h.timers {
		pt.Close()
	}
	h.timers = nil
}

// SetRenderScale changes the fraction of the display's pixels drawn each
// way, from the next frame: the lever for a scene too heavy for a display.
// Zero means 1.
func (h *Host) SetRenderScale(scale float64) error {
	if _, err := Fit(Viewport{Width: 1, Height: 1, RenderScale: scale}); err != nil {
		return err
	}
	h.opt.RenderScale = scale
	return nil
}

// SetPixelBudget changes the most pixels a target may have, from the next
// frame. Zero is no limit.
func (h *Host) SetPixelBudget(pixels int) error {
	if _, err := Fit(Viewport{Width: 1, Height: 1, PixelBudget: pixels}); err != nil {
		return err
	}
	h.opt.PixelBudget = pixels
	return nil
}

// Stop ends the host after the frame under way; Run returns nil.
func (h *Host) Stop() { h.done = true }

// Fail ends the host with an error, shown where the user can read it; Run
// returns it. The first failure is the one kept.
func (h *Host) Fail(err error) {
	if err == nil || h.err != nil {
		return
	}
	h.err, h.done = err, true
	h.showBanner(err.Error(), err.Error())
}

// FailBanner ends the host with err (returned by Run and written in full to the
// developer log/console) while displaying banner on the user-facing failure
// banner (or err.Error() when banner is empty). The first failure is kept.
func (h *Host) FailBanner(err error, banner string) {
	if err == nil || h.err != nil {
		return
	}
	h.err, h.done = err, true
	if banner == "" {
		banner = err.Error()
	}
	h.showBanner(err.Error(), banner)
}

// SimulateDeviceLost triggers the host's device-loss path with reason so an
// application can exercise its Event{Type: DeviceLost} handler and second-Run
// recovery without needing a hardware GPU reset.
func (h *Host) SimulateDeviceLost(reason string) {
	if h == nil {
		return
	}
	if reason == "" {
		reason = "simulated device loss"
	}
	h.simulateDeviceLost(reason)
}

// ShowFailure puts text where the user can read it — in the banner at the
// bottom of the view on iOS/iPadOS and in a page, and to the standard logger
// in a native window — without needing a running Host. Call it when a program
// cannot start before or instead of Run, or from inside a running frame; empty
// text does nothing. To end a running Host with an error, call Host.Fail or
// return the error from Setup or Frame.
func ShowFailure(text string) {
	if text == "" {
		return
	}
	showFailure(text)
}

// ResourceDir returns the directory holding files bundled with the app: the
// .app bundle's resource directory on iOS/iPadOS (populated by
// host/ios/build.sh --resources), and "." elsewhere so filepath.Join reads
// relative to the working directory during desktop development.
func ResourceDir() string { return resourceDir() }

// AvailableMemory returns the bytes of dirty memory remaining before the
// operating system's per-process limit (os_proc_available_memory on a physical
// iOS or iPadOS device), or 0 where no per-process budget is imposed or
// reported (the iOS Simulator, a desktop window, or a browser). Because Metal
// allocations on iOS unified memory count against the same dirty-memory limit
// as the Go heap, an iOS app can read AvailableMemory to size
// debug.SetMemoryLimit and asset caches proportionally on devices.
func AvailableMemory() int64 { return availableMemory() }

// begin starts the frame arriving at now over a display, sizing the target
// to it within the render scale, the pixel budget and the device's largest
// texture: it reports the time to move by, and whether the target's size
// changed. With no area to draw into the size is empty and there is no
// frame to draw.
func (h *Host) begin(now time.Duration, v Viewport, insets Insets) (step time.Duration, resized bool, err error) {
	v.RenderScale, v.PixelBudget = h.opt.RenderScale, h.opt.PixelBudget
	if side := int(h.limits.MaxTextureDimension2D); side > 0 {
		v.MaxSide = side
	}
	size, err := Fit(v)
	if err != nil {
		return 0, false, err
	}
	step, resized = h.beginSized(now, size, insets)
	return step, resized, nil
}

// beginSized starts the frame arriving at now into a target of a size
// already decided, as a native window's surface is.
func (h *Host) beginSized(now time.Duration, size Size, insets Insets) (step time.Duration, resized bool) {
	if h.timed {
		h.meter.Record(now - h.last)
	}
	h.last, h.timed = now, true
	step = h.clock.Step(now)
	h.dispatch(h.recognizer.Advance(now, h.gestures[:0]))

	resized = size != h.size
	if resized || insets != h.insets || !h.sized {
		h.size, h.insets = size, insets
		if !size.Empty() {
			h.sized = true
			if h.app.Event != nil {
				h.app.Event(Event{Type: Resized, Size: size, Insets: insets})
			}
		}
	}
	return step, resized
}

// pointer takes one pointer event, positions in CSS pixels.
func (h *Host) pointer(p nt3dgesture.Pointer) {
	h.dispatch(h.recognizer.Pointer(p, h.gestures[:0]))
}

// wheel takes one wheel step.
func (h *Host) wheel(x, y, delta float64, t time.Duration) {
	h.dispatch(h.recognizer.Wheel(x, y, delta, t, h.gestures[:0]))
}

func (h *Host) dispatch(gs []nt3dgesture.Gesture) {
	h.gestures = gs[:0]
	if h.app.Gesture == nil {
		return
	}
	for _, g := range gs {
		px, py := h.size.TargetPixel(g.X, g.Y)
		h.app.Gesture(Gesture{Gesture: g, PX: px, PY: py})
	}
}

// hidden marks that the app is no longer shown: frames stop, and pointers
// can no longer be trusted to report their lift.
func (h *Host) hidden(now time.Duration) {
	h.dispatch(h.recognizer.Reset(now, h.gestures[:0]))
	h.clock.Pause()
	h.timed = false
	if h.app.Event != nil {
		h.app.Event(Event{Type: Hidden})
	}
}

// shown marks that the app is shown again.
func (h *Host) shown() {
	if h.app.Event != nil {
		h.app.Event(Event{Type: Shown})
	}
}

func (h *Host) deactivated(now time.Duration) {
	if h.inactive {
		return
	}
	h.inactive = true
	h.dispatch(h.recognizer.Reset(now, h.gestures[:0]))
	if h.app.Event != nil {
		h.app.Event(Event{Type: Deactivated})
	}
}

func (h *Host) activated() {
	if !h.inactive {
		return
	}
	h.inactive = false
	if h.app.Event != nil {
		h.app.Event(Event{Type: Activated})
	}
}

// lost takes the device's loss: the app is told, and the host stops.
func (h *Host) lost(why string) {
	if h.err != nil {
		return
	}
	err := fmt.Errorf("%w: %s", ErrDeviceLost, why)
	if h.app.Event != nil {
		h.app.Event(Event{Type: DeviceLost, Err: err})
	}
	h.Fail(err)
}
