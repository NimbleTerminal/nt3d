// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"errors"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// App is what a host runs: the app's side of the conversation. Every
// function is optional, and all are called on one goroutine, the one that
// called Run in a native window and the page's own in a browser.
type App struct {
	// Setup is called once, when the device exists and before any frame:
	// make what lasts here, a renderer's session on h.Device() among it.
	// An error stops the host before it draws.
	Setup func(h *Host) error
	// Frame is called once for each frame the display offers while the app
	// is visible: record the frame's passes into f.Encoder, drawing into
	// f.Target. The host submits the encoder when Frame returns. The Frame
	// is the host's, and good only until Frame returns. An error stops the
	// host.
	Frame func(f *Frame) error
	// Submitted is called after the host has submitted a frame's encoder:
	// the moment for what must follow a submit. A native window submits
	// after its draw returns and says nothing when it has, so there
	// Submitted is called as the next frame begins.
	Submitted func()
	// Gesture is called for each gesture recognized, between frames.
	Gesture func(g Gesture)
	// Key is called for each key pressed or released, where there is a
	// keyboard, between frames.
	Key func(k Key)
	// Event is called when something about the host changes.
	Event func(e Event)
}

// Options are what the app asks of the host. The zero Options fill the
// display at its full resolution.
type Options struct {
	// RenderScale and PixelBudget are the Viewport's, and can be changed
	// while running (Host.SetRenderScale, Host.SetPixelBudget). A page's
	// browser scales the smaller canvas up; a native window's host does.
	RenderScale float64
	PixelBudget int
	// MaxStep is the longest time step a frame is handed; zero means 100 ms.
	MaxStep time.Duration
	// Gestures holds the recognizer's thresholds; zero fields mean their
	// defaults.
	Gestures nt3dgesture.Config
	// DefaultLimits asks for a device with WebGPU's default limits. Unset,
	// the host asks for every limit the adapter offers, which on a phone is
	// several times the defaults. A native window's device is the window
	// library's, with the default limits, whatever this says.
	DefaultLimits bool
	// Title names the window or the page; empty leaves the page's alone.
	Title string
	// Width and Height are a native window's size when it opens, in points;
	// zero means 1024 by 720. A page's canvas fills its viewport.
	Width, Height int
	// Canvas is a CSS selector for the canvas to draw into, in a browser.
	// Empty means the page's first canvas, or one the host adds. The host
	// makes it fill the viewport.
	Canvas string
}

// Frame is one frame to draw.
type Frame struct {
	// Step is the time to move by: since the frame before, never more than
	// Options.MaxStep, and zero for the first frame and the first after the
	// app was hidden.
	Step time.Duration
	// Time is when the frame was offered, on the clock gestures use.
	Time time.Duration
	// Target is the view to draw into, in Format, Size.Width by Size.Height
	// pixels.
	Target *wgpu.TextureView
	Format gputypes.TextureFormat
	Size   Size
	// Insets are how far the display's edges are obstructed, in CSS pixels.
	Insets Insets
	// Encoder is the frame's command encoder: the app's own passes and its
	// renderer's go into it, in the order recorded.
	Encoder *wgpu.CommandEncoder

	skipPresent bool
}

// SkipPresent discards whatever was recorded into f.Encoder for this tick
// without submitting GPU work or stopping the host. On iOS and iPadOS it also
// discards the CAMetalLayer drawable without presenting, leaving the previous
// frame on screen; in a browser or native desktop window the swapchain texture
// has already been acquired before Frame is called and is still presented by
// the platform.
func (f *Frame) SkipPresent() {
	if f != nil {
		f.skipPresent = true
	}
}

// SkippedPresent reports whether SkipPresent was called on f.
func (f *Frame) SkippedPresent() bool {
	return f != nil && f.skipPresent
}

// Insets are the parts of the display's edges something else covers (a
// notch, a home indicator, rounded corners), in CSS pixels: keep what must
// be seen or touched inside them.
type Insets struct{ Top, Right, Bottom, Left float64 }

// Gesture is a recognized gesture with its position in both the units an
// app wants: CSS pixels, for anything laid out on the page or window, and
// the target pixel under it, for a pick.
type Gesture struct {
	nt3dgesture.Gesture
	PX, PY int
}

// EventType is what changed.
type EventType uint8

const (
	// Resized: the target's size, the scale from CSS pixels, or the insets
	// changed; the event carries the new ones. Sent before the first frame
	// and before the first frame at each new size.
	Resized EventType = iota + 1
	// Hidden: the app is no longer shown and frames have stopped. Gestures
	// under way were ended as canceled.
	Hidden
	// Shown: the app is shown again; the next frame's Step is zero.
	Shown
	// DeviceLost: the device is gone, and with it everything made on it.
	// The host stops and Run returns the event's Err, which is
	// ErrDeviceLost: to carry on, release what was made and run again.
	DeviceLost
	// Deactivated: the scene resigned active foreground focus (such as
	// UIScene.willDeactivateNotification when the app switcher, Control Center,
	// or a system overlay appears on iOS/iPadOS, or window blur in a browser)
	// while remaining visible. Active touches are canceled, and frames keep
	// drawing until Hidden arrives so an app that shows a privacy cover on
	// Deactivated presents it before the OS captures its app-switcher snapshot.
	Deactivated
	// Activated: the scene regained active foreground focus after Deactivated.
	Activated
)

// Event is a change in the host.
type Event struct {
	Type   EventType
	Size   Size   // Resized.
	Insets Insets // Resized.
	Err    error  // DeviceLost.
}

// What stops a host before or while it runs. Each is also shown where the
// user can read it, on the page in a browser: a phone has no console.
var (
	// ErrNoWebGPU: the browser or system offers no WebGPU at all. A phone
	// offers it only to a page served over HTTPS.
	ErrNoWebGPU = errors.New("nt3dhost: WebGPU is not available here")
	// ErrNoAdapter: WebGPU is there and gave no adapter.
	ErrNoAdapter = errors.New("nt3dhost: no GPU adapter was offered")
	// ErrNoDevice: the adapter gave no device.
	ErrNoDevice = errors.New("nt3dhost: the GPU adapter gave no device")
	// ErrDeviceLost: the device was lost while running.
	ErrDeviceLost = errors.New("nt3dhost: the GPU device was lost")
	// ErrGPU: the device reported an error nothing caught, a shader or
	// pipeline it rejected among them.
	ErrGPU = errors.New("nt3dhost: the GPU reported an error")
)
