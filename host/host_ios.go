// Copyright (c) 2026 Neomantra Corp.

//go:build ios && cgo

package nt3dhost

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework QuartzCore
#include <stdint.h>
#include <stdlib.h>
#include <os/log.h>
#include <os/proc.h>
#import <Foundation/Foundation.h>
#import <QuartzCore/QuartzCore.h>

static uint64_t nt3d_ios_available_memory(void) {
	return (uint64_t)os_proc_available_memory();
}

static void nt3d_ios_layer_set_resize_gravity(uintptr_t layer_ptr) {
	if (layer_ptr == 0) {
		return;
	}
	CALayer *layer = (__bridge CALayer *)(void *)layer_ptr;
	layer.contentsGravity = kCAGravityResize;
}

static char *nt3d_ios_copy_resource_dir(void) {
	@autoreleasepool {
		NSString *path = [[NSBundle mainBundle] resourcePath];
		if (path == nil || [path length] == 0) {
			return NULL;
		}
		const char *utf8 = [path UTF8String];
		return utf8 ? strdup(utf8) : NULL;
	}
}

static os_log_t nt3d_ios_go_logger(void) {
	static os_log_t logger = nil;
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		@autoreleasepool {
			const char *sub = "dev.nimbleterminal.nt3d.host";
			NSString *bid = [[NSBundle mainBundle] bundleIdentifier];
			if (bid != nil && [bid length] > 0) {
				const char *utf8 = [bid UTF8String];
				if (utf8 != NULL) {
					sub = utf8;
				}
			}
			logger = os_log_create(sub, "go");
		}
	});
	return logger;
}

static void nt3d_ios_os_log(const char *msg) {
	if (msg == NULL) {
		return;
	}
	os_log_with_type(nt3d_ios_go_logger(), OS_LOG_TYPE_DEFAULT, "%{public}s", msg);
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
	"time"
	"unsafe"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:linkname appMain main.main
func appMain()

var iosBridge = newIOSBridge()

// NT3DHostStart initializes os.Args from the iOS process arguments and starts
// the Go program's main() on a dedicated goroutine. UIKit keeps the OS main
// thread; main() calls Run, so Setup, Frame, Submitted, Gesture, Key, and
// Event all run on that one Go goroutine.
//
//export NT3DHostStart
func NT3DHostStart(argc C.int, argv **C.char) {
	if !iosBridge.claimStart() {
		return
	}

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

	osLog := newIOSLineLogWriter(func(line string) {
		cstr := C.CString(line)
		C.nt3d_ios_os_log(cstr)
		C.free(unsafe.Pointer(cstr))
	})
	writers := []io.Writer{os.Stderr, osLog}
	var logFile *os.File
	if name := os.Getenv("NT3D_IOS_LOG"); name != "" {
		if f, err := os.OpenFile(filepath.Join(os.TempDir(), filepath.Base(name)), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			logFile = f
			writers = append(writers, f)
		}
	}
	log.SetOutput(io.MultiWriter(writers...))

	go func() {
		appMain()
		osLog.Flush()
		if logFile != nil {
			_ = logFile.Sync()
			_ = logFile.Close()
		}
		if os.Getenv("NT3D_IOS_EXIT_ON_STOP") == "1" {
			if iosBridge.currentFailure() == "" {
				os.Exit(0)
			}
			os.Exit(1)
		}
	}()
}

//export NT3DHostAttachLayer
func NT3DHostAttachLayer(layer C.uintptr_t, cssW, cssH, ratio, top, right, bottom, left C.double) {
	iosBridge.attachLayer(uintptr(layer), float64(cssW), float64(cssH), float64(ratio), float64(top), float64(right), float64(bottom), float64(left))
}

//export NT3DHostLayout
func NT3DHostLayout(cssW, cssH, ratio, top, right, bottom, left C.double) {
	iosBridge.updateLayout(float64(cssW), float64(cssH), float64(ratio), float64(top), float64(right), float64(bottom), float64(left))
}

//export NT3DHostTouch
func NT3DHostTouch(touchID C.uint64_t, kind, phase, primary C.int32_t, x, y, timestampSeconds C.double) {
	iosBridge.enqueueInput(iosEvent{
		kind:    iosEvTouch,
		rawID:   uint64(touchID),
		rawKind: int32(kind),
		phase:   int32(phase),
		primary: primary != 0,
		x:       float64(x),
		y:       float64(y),
		at:      iosSeconds(float64(timestampSeconds)),
	})
}

//export NT3DHostWheel
func NT3DHostWheel(x, y, deltaY, timestampSeconds C.double) {
	iosBridge.enqueueInput(iosEvent{
		kind:  iosEvWheel,
		x:     float64(x),
		y:     float64(y),
		delta: float64(deltaY),
		at:    iosSeconds(float64(timestampSeconds)),
	})
}

//export NT3DHostKey
func NT3DHostKey(hidUsage, modifiers C.uint32_t, down, repeat C.int32_t) {
	iosBridge.enqueueInput(iosEvent{
		kind:   iosEvKey,
		usage:  uint32(hidUsage),
		mods:   uint32(modifiers),
		down:   down != 0,
		repeat: repeat != 0,
	})
}

// NT3DHostLifecycle reports scene backgrounding (hidden != 0) and foreground
// return (hidden == 0). On background entry it waits until the host goroutine
// has canceled active gestures and drained in-flight GPU work, preventing iOS
// from terminating the process for background Metal execution.
//
//export NT3DHostLifecycle
func NT3DHostLifecycle(hidden C.int32_t, timestampSeconds C.double) {
	iosBridge.lifecycle(hidden != 0, float64(timestampSeconds))
}

// NT3DHostActive reports scene foreground focus resignation (active == 0) and
// return (active != 0). On resignation while visible it delivers Deactivated
// and runs one immediate frame synchronously before returning so a privacy
// cover can be presented before UIKit captures its app-switcher snapshot.
//
//export NT3DHostActive
func NT3DHostActive(active C.int32_t, timestampSeconds C.double) {
	iosBridge.setActive(active != 0, float64(timestampSeconds))
}

// NT3DHostFrame runs one display-link tick on the host goroutine. It returns:
//
//	 0 while no active Run is ready yet,
//	 1 after a normal tick,
//	-1 when a Run ended during the tick or a failure is waiting without Run.
//
//export NT3DHostFrame
func NT3DHostFrame(timestampSeconds C.double) C.int32_t {
	return C.int32_t(iosBridge.tick(float64(timestampSeconds)))
}

// NT3DHostFailureSeq returns a sequence number that advances whenever the
// banner message is set or cleared.
//
//export NT3DHostFailureSeq
func NT3DHostFailureSeq() C.uint64_t {
	return C.uint64_t(iosBridge.currentFailureSeq())
}

// NT3DHostCopyFailure returns a newly allocated C string holding the current
// banner failure text, or NULL if none is active. The caller frees it with
// free().
//
//export NT3DHostCopyFailure
func NT3DHostCopyFailure() *C.char {
	msg := iosBridge.currentFailure()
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
	runID        uint64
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
// Failure and device loss: missing GPU support, adapter/device failure, an
// uncaptured GPU error, or a lost device stops the host, returns ErrNoWebGPU /
// ErrNoAdapter / ErrNoDevice / ErrGPU / ErrDeviceLost, and displays the
// message over the view. Call ShowFailure when startup fails before or instead
// of Run. When the device is lost mid-run, the app receives Event{Type:
// DeviceLost, Err: err} and Run returns ErrDeviceLost: release everything made
// on the lost device (such as GPUSession) and either call Run again to open a
// fresh device on the existing layer and clear the banner, or return from main
// to leave the failure message on screen.
func Run(app App, opt Options) error {
	h := newHost(app, opt)

	runID := iosBridge.beginRun(opt.Title)
	h.runID = runID
	layer := iosBridge.waitForLayer(&h.done)

	defer func() {
		h.close()
		iosBridge.endRun()
	}()

	if err := h.open(layer, runID); err != nil {
		h.Fail(err)
		return h.err
	}
	if app.Setup != nil {
		if err := app.Setup(h); err != nil {
			h.Fail(err)
			return h.err
		}
	}

	h.hiddenBefore = iosBridge.markReady()

	local := make([]iosEvent, 0, 64)
	for {
		var (
			doFrame bool
			frameAt time.Duration
			vp      Viewport
			ins     Insets
			ok      bool
		)
		local, doFrame, frameAt, vp, ins, ok = iosBridge.nextBatch(local[:0], &h.done)
		if !ok {
			break
		}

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
			case iosEvDeactivated:
				if !h.hiddenBefore {
					h.touches.reset()
					h.deactivated(ev.at)
				}
			case iosEvActivated:
				h.activated()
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
			iosBridge.markHiddenDone()
		}

		if doFrame {
			drew := false
			if !h.done && !h.hiddenBefore {
				if err := h.draw(frameAt, vp, ins); err != nil {
					h.Fail(err)
				} else {
					drew = true
				}
			}
			iosBridge.finishFrame(drew)
		}

		if h.done {
			break
		}
	}
	return h.err
}

func (h *Host) open(layer uintptr, runID uint64) error {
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
	if h.device, err = requestHostDevice(h.adapter, h.opt.DefaultLimits); err != nil {
		return fmt.Errorf("%w: %w", ErrNoDevice, err)
	}
	h.limits = h.device.Limits()
	h.device.SetLostCallback(func(info wgpu.DeviceLostInfo) {
		iosBridge.enqueueDeviceEvent(runID, iosEvLost, info.Message)
	})
	h.device.SetUncapturedErrorCallback(func(e *wgpu.GPUError) {
		iosBridge.enqueueDeviceEvent(runID, iosEvGPUError, e.Error())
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
	tAcquire := time.Now()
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
		return nil
	}

	tSubmit := time.Now()
	commands, err := encoder.Finish()
	if err != nil {
		return h.gpuError("the frame's commands were refused", err)
	}
	subIndex, err := h.device.Queue().Submit(commands)
	if err != nil {
		commands.Release()
		return h.gpuError("the frame was not submitted", err)
	}
	submitDur := time.Since(tSubmit)
	h.inFlight = append(h.inFlight, iosSubmitted{index: subIndex, cmd: commands})
	h.markTimersSubmitted()

	tPresent := time.Now()
	if err := h.surface.Present(texture); err != nil {
		return h.gpuError("presenting the frame", err)
	}
	presentDur := time.Since(tPresent)
	presented = true
	h.hostMeter.Record(acquireDur, submitDur, presentDur)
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
	h.closeTimers()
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
	iosBridge.setTitle(title)
}

// showBanner logs logText and records bannerText for the Swift shell's
// on-screen alert banner, since an iPad or iPhone has no terminal.
func (h *Host) showBanner(logText, bannerText string) {
	log.Print(logText)
	iosBridge.recordFailure(bannerText, true)
}

func (h *Host) simulateDeviceLost(reason string) {
	if h.runID != 0 && iosBridge.isReady() {
		iosBridge.enqueueDeviceEvent(h.runID, iosEvLost, reason)
		return
	}
	h.lost(reason)
}

func showFailure(text string) {
	log.Print(text)
	iosBridge.recordFailure(text, false)
}

func resourceDir() string {
	cstr := C.nt3d_ios_copy_resource_dir()
	if cstr == nil {
		return "."
	}
	defer C.free(unsafe.Pointer(cstr))
	if dir := C.GoString(cstr); dir != "" {
		return dir
	}
	return "."
}

func availableMemory() int64 {
	n := uint64(C.nt3d_ios_available_memory())
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}
