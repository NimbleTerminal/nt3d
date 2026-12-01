// Copyright (c) 2026 Neomantra Corp.

//go:build ios && cgo

package nt3dhost

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework QuartzCore
#include <stdint.h>
#include <stdlib.h>
#import <QuartzCore/QuartzCore.h>

static void nt3d_ios_layer_set_resize_gravity(uintptr_t layer_ptr) {
	if (layer_ptr == 0) {
		return;
	}
	CALayer *layer = (__bridge CALayer *)(void *)layer_ptr;
	layer.contentsGravity = kCAGravityResize;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:linkname appMain main.main
func appMain()

type iosEventKind uint8

const (
	iosEvTouch iosEventKind = iota + 1
	iosEvWheel
	iosEvKey
	iosEvHidden
	iosEvShown
	iosEvLost
	iosEvGPUError
)

type iosEvent struct {
	kind    iosEventKind
	rawID   uint64
	rawKind int32
	phase   int32
	primary bool
	usage   uint32
	mods    uint32
	down    bool
	repeat  bool
	x, y    float64
	delta   float64
	at      time.Duration
	text    string
}

type iosBridgeState struct {
	mu      sync.Mutex
	cond    *sync.Cond
	started bool

	layerAttached bool
	layer         uintptr
	viewport      Viewport
	insets        Insets

	hostReady    bool
	hostDone     bool
	framePending bool
	frameAt      time.Duration
	hiddenDone   bool

	events  []iosEvent
	title   string
	failure string
}

var iosBridge = func() *iosBridgeState {
	b := &iosBridgeState{events: make([]iosEvent, 0, 64)}
	b.cond = sync.NewCond(&b.mu)
	return b
}()

func iosSeconds(sec float64) time.Duration {
	if math.IsNaN(sec) || sec < 0 || sec > 1e9 {
		return 0
	}
	return time.Duration(sec * float64(time.Second))
}

// NT3DHostStart initializes os.Args from the iOS process arguments and starts
// the Go program's main() on a dedicated goroutine. UIKit keeps the OS main
// thread; main() calls Run, so Setup, Frame, Submitted, Gesture, Key, and
// Event all run on that one Go goroutine.
//
//export NT3DHostStart
func NT3DHostStart(argc C.int, argv **C.char) {
	iosBridge.mu.Lock()
	if iosBridge.started {
		iosBridge.mu.Unlock()
		return
	}
	iosBridge.started = true
	iosBridge.mu.Unlock()

	if argc > 0 && argv != nil {
		ptrs := unsafe.Slice(argv, int(argc))
		raw := make([]string, 0, int(argc))
		for _, p := range ptrs {
			if p != nil {
				raw = append(raw, C.GoString(p))
			}
		}
		os.Args = filterIOSLaunchArgs(raw)
	}

	var logFile *os.File
	if name := os.Getenv("NT3D_IOS_LOG"); name != "" {
		if f, err := os.OpenFile(filepath.Join(os.TempDir(), filepath.Base(name)), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			logFile = f
			log.SetOutput(io.MultiWriter(os.Stderr, f))
		}
	}

	go func() {
		appMain()
		if logFile != nil {
			_ = logFile.Sync()
			_ = logFile.Close()
		}
		if os.Getenv("NT3D_IOS_EXIT_ON_STOP") == "1" {
			iosBridge.mu.Lock()
			failed := iosBridge.failure != ""
			iosBridge.mu.Unlock()
			if !failed {
				os.Exit(0)
			}
		}
	}()
}

//export NT3DHostAttachLayer
func NT3DHostAttachLayer(layer C.uintptr_t, cssW, cssH, ratio, top, right, bottom, left C.double) {
	iosBridge.mu.Lock()
	iosBridge.layer = uintptr(layer)
	iosBridge.viewport = Viewport{Width: float64(cssW), Height: float64(cssH), PixelRatio: float64(ratio)}
	iosBridge.insets = Insets{Top: float64(top), Right: float64(right), Bottom: float64(bottom), Left: float64(left)}
	iosBridge.layerAttached = layer != 0
	iosBridge.cond.Broadcast()
	iosBridge.mu.Unlock()
}

//export NT3DHostLayout
func NT3DHostLayout(cssW, cssH, ratio, top, right, bottom, left C.double) {
	iosBridge.mu.Lock()
	iosBridge.viewport = Viewport{Width: float64(cssW), Height: float64(cssH), PixelRatio: float64(ratio)}
	iosBridge.insets = Insets{Top: float64(top), Right: float64(right), Bottom: float64(bottom), Left: float64(left)}
	iosBridge.cond.Broadcast()
	iosBridge.mu.Unlock()
}

//export NT3DHostTouch
func NT3DHostTouch(touchID C.uint64_t, kind, phase, primary C.int32_t, x, y, timestampSeconds C.double) {
	iosBridge.mu.Lock()
	if !iosBridge.hostDone {
		iosBridge.events = append(iosBridge.events, iosEvent{
			kind:    iosEvTouch,
			rawID:   uint64(touchID),
			rawKind: int32(kind),
			phase:   int32(phase),
			primary: primary != 0,
			x:       float64(x),
			y:       float64(y),
			at:      iosSeconds(float64(timestampSeconds)),
		})
		iosBridge.cond.Broadcast()
	}
	iosBridge.mu.Unlock()
}

//export NT3DHostWheel
func NT3DHostWheel(x, y, deltaY, timestampSeconds C.double) {
	iosBridge.mu.Lock()
	if !iosBridge.hostDone {
		iosBridge.events = append(iosBridge.events, iosEvent{
			kind:  iosEvWheel,
			x:     float64(x),
			y:     float64(y),
			delta: float64(deltaY),
			at:    iosSeconds(float64(timestampSeconds)),
		})
		iosBridge.cond.Broadcast()
	}
	iosBridge.mu.Unlock()
}

//export NT3DHostKey
func NT3DHostKey(hidUsage, modifiers C.uint32_t, down, repeat C.int32_t) {
	iosBridge.mu.Lock()
	if !iosBridge.hostDone {
		iosBridge.events = append(iosBridge.events, iosEvent{
			kind:   iosEvKey,
			usage:  uint32(hidUsage),
			mods:   uint32(modifiers),
			down:   down != 0,
			repeat: repeat != 0,
		})
		iosBridge.cond.Broadcast()
	}
	iosBridge.mu.Unlock()
}

// NT3DHostLifecycle reports scene backgrounding (hidden != 0) and foreground
// return (hidden == 0). On background entry it waits until the host goroutine
// has canceled active gestures and drained in-flight GPU work, preventing iOS
// from terminating the process for background Metal execution.
//
//export NT3DHostLifecycle
func NT3DHostLifecycle(hidden C.int32_t, timestampSeconds C.double) {
	iosBridge.mu.Lock()
	defer iosBridge.mu.Unlock()
	if iosBridge.hostDone {
		return
	}
	if hidden != 0 {
		iosBridge.hiddenDone = false
		iosBridge.events = append(iosBridge.events, iosEvent{
			kind: iosEvHidden,
			at:   iosSeconds(float64(timestampSeconds)),
		})
		iosBridge.cond.Broadcast()
		for iosBridge.hostReady && !iosBridge.hostDone && !iosBridge.hiddenDone {
			iosBridge.cond.Wait()
		}
		return
	}
	iosBridge.events = append(iosBridge.events, iosEvent{kind: iosEvShown})
	iosBridge.cond.Broadcast()
}

// NT3DHostFrame runs one display-link tick on the host goroutine. It returns:
//
//	 0 while the Go app is still starting up before Setup finishes,
//	 1 after a normal tick,
//	-1 when the host has stopped or failed (inspect NT3DHostCopyFailure).
//
//export NT3DHostFrame
func NT3DHostFrame(timestampSeconds C.double) C.int32_t {
	iosBridge.mu.Lock()
	defer iosBridge.mu.Unlock()
	if iosBridge.hostDone {
		return -1
	}
	if !iosBridge.hostReady {
		return 0
	}
	iosBridge.framePending = true
	iosBridge.frameAt = iosSeconds(float64(timestampSeconds))
	iosBridge.cond.Broadcast()
	for iosBridge.framePending && !iosBridge.hostDone {
		iosBridge.cond.Wait()
	}
	if iosBridge.hostDone {
		return -1
	}
	return 1
}

// NT3DHostCopyFailure returns a newly allocated C string holding the first
// host failure, or NULL if none occurred. The caller frees it with free().
//
//export NT3DHostCopyFailure
func NT3DHostCopyFailure() *C.char {
	iosBridge.mu.Lock()
	msg := iosBridge.failure
	iosBridge.mu.Unlock()
	if msg == "" {
		return nil
	}
	return C.CString(msg)
}

type iosSubmitted struct {
	index uint64
	cmd   *wgpu.CommandBuffer
}

// platform is what iOS adds to a Host: the CAMetalLayer surface, the wgpu
// device, and the touch tracker.
type platform struct {
	layer        uintptr
	instance     *wgpu.Instance
	adapter      *wgpu.Adapter
	surface      *wgpu.Surface
	frameArg     Frame
	touches      iosTouchTable
	inFlight     []iosSubmitted
	configuredW  int
	configuredH  int
	hiddenBefore bool
}

// Run runs app in an iOS or iPadOS UIView backed by a CAMetalLayer.
//
// Threading: UIKit owns the OS main thread (views, CADisplayLink, touches).
// NT3DHostStart launches Go's main() on one dedicated goroutine, which calls
// Run; Setup, Frame, Submitted, Gesture, Key, and Event are all called
// sequentially on that one goroutine. Because Go runs on real OS threads here
// (unlike js/wasm), the app may freely decode files, fetch network data, build
// meshes or splat clouds, and call thread-safe wgpu Queue uploads on other
// goroutines while frames keep drawing at the display's refresh rate, handing
// finished values back to this goroutine to place in its Scene.
//
// Sizing: RenderScale and PixelBudget size the CAMetalLayer's drawable via
// Fit, and Core Animation scales a smaller drawable across the full view
// bounds in hardware with no extra render pass. Safe-area insets are reported
// in UIKit points, the same unit as CSS pixels in Safari.
//
// Failure: missing GPU support, adapter/device failure, an uncaptured GPU
// error, or a lost device stops the host, returns ErrNoWebGPU / ErrNoAdapter /
// ErrNoDevice / ErrGPU / ErrDeviceLost, and displays the message over the view.
func Run(app App, opt Options) error {
	h := newHost(app, opt)

	iosBridge.mu.Lock()
	iosBridge.hostDone = false
	iosBridge.hostReady = false
	iosBridge.failure = ""
	if opt.Title != "" {
		iosBridge.title = opt.Title
	}
	for !iosBridge.layerAttached && !h.done {
		iosBridge.cond.Wait()
	}
	layer := iosBridge.layer
	iosBridge.mu.Unlock()

	defer func() {
		h.close()
		iosBridge.mu.Lock()
		iosBridge.hostDone = true
		iosBridge.hostReady = false
		iosBridge.framePending = false
		iosBridge.hiddenDone = true
		iosBridge.cond.Broadcast()
		iosBridge.mu.Unlock()
	}()

	if err := h.open(layer); err != nil {
		h.Fail(err)
		return h.err
	}
	if app.Setup != nil {
		if err := app.Setup(h); err != nil {
			h.Fail(err)
			return h.err
		}
	}

	iosBridge.mu.Lock()
	iosBridge.hostReady = true
	iosBridge.cond.Broadcast()
	iosBridge.mu.Unlock()

	local := make([]iosEvent, 0, 64)
	for {
		iosBridge.mu.Lock()
		for !h.done && len(iosBridge.events) == 0 && !iosBridge.framePending {
			iosBridge.cond.Wait()
		}
		if h.done {
			iosBridge.mu.Unlock()
			break
		}
		local = append(local[:0], iosBridge.events...)
		iosBridge.events = iosBridge.events[:0]
		doFrame := iosBridge.framePending
		frameAt := iosBridge.frameAt
		vp := iosBridge.viewport
		ins := iosBridge.insets
		iosBridge.mu.Unlock()

		sawHidden := false
		for i := range local {
			ev := &local[i]
			switch ev.kind {
			case iosEvTouch:
				if !h.hiddenBefore {
					if p, ok := h.touches.event(ev.rawID, ev.rawKind, ev.phase, ev.primary, ev.x, ev.y, ev.at); ok {
						h.pointer(p)
					}
				}
			case iosEvWheel:
				if !h.hiddenBefore {
					h.wheel(ev.x, ev.y, ev.delta, ev.at)
				}
			case iosEvKey:
				if !h.hiddenBefore {
					k := iosKey(ev.usage, ev.mods, ev.down)
					k.Repeat = ev.repeat
					h.key(k)
				}
			case iosEvHidden:
				sawHidden = true
				if !h.hiddenBefore {
					h.hiddenBefore = true
					h.touches.reset()
					h.hidden(ev.at)
					h.reclaim(true)
				}
			case iosEvShown:
				if h.hiddenBefore {
					h.hiddenBefore = false
					h.shown()
				}
			case iosEvLost:
				h.lost(ev.text)
			case iosEvGPUError:
				h.Fail(fmt.Errorf("%w: %s", ErrGPU, ev.text))
			}
			if h.done {
				break
			}
		}

		if sawHidden {
			iosBridge.mu.Lock()
			iosBridge.hiddenDone = true
			iosBridge.cond.Broadcast()
			iosBridge.mu.Unlock()
		}

		if doFrame {
			if !h.done && !h.hiddenBefore {
				if err := h.draw(frameAt, vp, ins); err != nil {
					h.Fail(err)
				}
			}
			iosBridge.mu.Lock()
			iosBridge.framePending = false
			iosBridge.cond.Broadcast()
			iosBridge.mu.Unlock()
		}

		if h.done {
			break
		}
	}
	return h.err
}

func (h *Host) open(layer uintptr) error {
	if layer == 0 {
		return ErrNoWebGPU
	}
	h.layer = layer
	var err error
	if h.instance, err = wgpu.CreateInstance(nil); err != nil {
		return fmt.Errorf("%w: %w", ErrNoWebGPU, err)
	}
	if h.surface, err = h.instance.CreateSurfaceUnsafe(wgpu.SurfaceTargetFromMetalLayer(layer)); err != nil {
		return fmt.Errorf("%w: the Metal layer gave no surface: %w", ErrNoWebGPU, err)
	}
	if h.adapter, err = h.instance.RequestAdapter(&wgpu.RequestAdapterOptions{
		CompatibleSurface: h.surface,
		PowerPreference:   wgpu.PowerPreferenceHighPerformance,
	}); err != nil {
		return fmt.Errorf("%w: %w", ErrNoAdapter, err)
	}
	var desc *wgpu.DeviceDescriptor
	if !h.opt.DefaultLimits {
		desc = &wgpu.DeviceDescriptor{RequiredLimits: h.adapter.Limits()}
	}
	if h.device, err = h.adapter.RequestDevice(desc); err != nil {
		return fmt.Errorf("%w: %w", ErrNoDevice, err)
	}
	h.limits = h.device.Limits()
	h.device.SetLostCallback(func(info wgpu.DeviceLostInfo) {
		iosBridge.mu.Lock()
		if !iosBridge.hostDone {
			iosBridge.events = append(iosBridge.events, iosEvent{kind: iosEvLost, text: info.Message})
			iosBridge.cond.Broadcast()
		}
		iosBridge.mu.Unlock()
	})
	h.device.SetUncapturedErrorCallback(func(e *wgpu.GPUError) {
		iosBridge.mu.Lock()
		if !iosBridge.hostDone {
			iosBridge.events = append(iosBridge.events, iosEvent{kind: iosEvGPUError, text: e.Error()})
			iosBridge.cond.Broadcast()
		}
		iosBridge.mu.Unlock()
	})
	caps := h.adapter.GetSurfaceCapabilities(h.surface)
	if caps == nil || len(caps.Formats) == 0 {
		return fmt.Errorf("%w: surface reported no formats", ErrNoDevice)
	}
	h.format = caps.Formats[0]
	return nil
}

func (h *Host) draw(now time.Duration, vp Viewport, ins Insets) error {
	h.reclaim(false)
	step, _, err := h.begin(now, vp, ins)
	if err != nil {
		return err
	}
	size := h.size
	if size.Empty() || h.done {
		return nil
	}
	if size.Width != h.configuredW || size.Height != h.configuredH {
		if err := h.surface.Configure(h.device, &wgpu.SurfaceConfiguration{
			Width:       uint32(size.Width),
			Height:      uint32(size.Height),
			Format:      h.format,
			Usage:       gputypes.TextureUsageRenderAttachment,
			PresentMode: gputypes.PresentModeFifo,
			AlphaMode:   gputypes.CompositeAlphaModeOpaque,
		}); err != nil {
			return h.gpuError("configuring the Metal surface", err)
		}
		// wgpu's Metal Configure sets contentsGravity = "topLeft" for macOS
		// live window drag; restore kCAGravityResize so Core Animation scales
		// smaller RenderScale/PixelBudget drawables across the full view.
		C.nt3d_ios_layer_set_resize_gravity(C.uintptr_t(h.layer))
		h.configuredW, h.configuredH = size.Width, size.Height
	}
	if h.app.Frame == nil {
		return nil
	}
	texture, _, err := h.surface.GetCurrentTexture()
	if err != nil {
		return h.gpuError("the Metal surface gave no texture", err)
	}
	presented := false
	defer func() {
		if !presented {
			h.surface.DiscardTexture()
		}
	}()
	view, err := texture.CreateView(nil)
	if err != nil {
		return h.gpuError("the surface texture gave no view", err)
	}
	defer view.Release()
	encoder, err := h.device.CreateCommandEncoder(nil)
	if err != nil {
		return h.gpuError("no command encoder", err)
	}
	h.frameArg = Frame{Step: step, Time: now, Target: view, Format: h.format, Size: size, Insets: h.insets, Encoder: encoder}
	if err := h.app.Frame(&h.frameArg); err != nil {
		encoder.DiscardEncoding()
		return err
	}
	commands, err := encoder.Finish()
	if err != nil {
		return h.gpuError("the frame's commands were refused", err)
	}
	subIndex, err := h.device.Queue().Submit(commands)
	if err != nil {
		commands.Release()
		return h.gpuError("the frame was not submitted", err)
	}
	h.inFlight = append(h.inFlight, iosSubmitted{index: subIndex, cmd: commands})
	if err := h.surface.Present(texture); err != nil {
		return h.gpuError("presenting the frame", err)
	}
	presented = true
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

func (h *Host) reclaim(wait bool) {
	if h.device == nil {
		return
	}
	if wait {
		h.device.Poll(wgpu.PollWait)
	} else {
		h.device.Poll(wgpu.PollPoll)
	}
	completed := h.device.Queue().Poll()
	n := 0
	for _, s := range h.inFlight {
		if wait || s.index <= completed {
			h.device.FreeCommandBuffer(s.cmd)
		} else {
			h.inFlight[n] = s
			n++
		}
	}
	clear(h.inFlight[n:])
	h.inFlight = h.inFlight[:n]
}

func (h *Host) close() {
	h.done = true
	h.reclaim(true)
	if h.surface != nil {
		h.surface.Release()
		h.surface = nil
	}
	if h.device != nil {
		h.device.Release()
		h.device = nil
	}
	if h.adapter != nil {
		h.adapter.Release()
		h.adapter = nil
	}
	if h.instance != nil {
		h.instance.Release()
		h.instance = nil
	}
}

// SetTitle records the title on iOS (full-screen iOS apps have no title bar).
func (h *Host) SetTitle(title string) {
	iosBridge.mu.Lock()
	iosBridge.title = title
	iosBridge.mu.Unlock()
}

// show logs the failure and records it for the Swift shell's on-screen alert
// banner, since an iPad or iPhone has no terminal.
func (h *Host) show(text string) {
	log.Print(text)
	iosBridge.mu.Lock()
	if iosBridge.failure == "" {
		iosBridge.failure = text
	}
	iosBridge.mu.Unlock()
}
