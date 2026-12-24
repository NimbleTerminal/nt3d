---
title: "A window or a page"
weight: 78
---

# A window or a page

`nimbleterminal.dev/nt3d/host` is what an app drawing with a [`GPUSession`](../rendering/#host-owned-gpu-targets-gpusession) needs around it: a target sized to the display, a frame loop with a steady clock, gestures, and failures a person can read. The same app runs full screen in a page, natively on an iPad or iPhone (`GOOS=ios`), and in a native window on a desk, without a line of difference between them.

It is a module of its own, so the engine links no window library, and it does not import the engine: the host hands the app a device, and the app makes its own session on it.

```go
var session *nt3d.GPUSession
err := nt3dhost.Run(nt3dhost.App{
	Setup: func(h *nt3dhost.Host) (err error) {
		session, err = nt3d.NewGPUSession(h.Device())
		return err
	},
	Frame: func(f *nt3dhost.Frame) error {
		camera.Azimuth += f.Step.Seconds() * 30
		frame, err := scene.Frame(camera, f.Size.Width, f.Size.Height)
		if err != nil {
			return err
		}
		return session.Encode(frame, f.Encoder, nt3d.GPUTarget{
			Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height,
		})
	},
	Gesture: func(g nt3dhost.Gesture) {
		if g.Type == nt3dgesture.Pinch {
			camera.Distance /= g.Scale
		}
	},
}, nt3dhost.Options{})
```

`examples/gpuboxes` goes further, in a window (`task gpuboxes`) and in a page (`task build-gpuboxes-web`): its own compute passes write boxes and a texture into the frame's encoder ahead of nt3d's passes, which draw and sample them in place, and a tap picks on the GPU with the gesture's target pixel. `examples/canvas` is the least there can be, complete: `task canvas` runs it in a window, `task build-canvas-web` builds it for a page, and [On a phone](../development/#on-a-phone) says how to get it onto one.

Because Go ignores `replace` directives in imported modules, an app's own `go.mod` should carry the same `wgpu` replacement as `nt3d` and `nt3d/host` until its Metal (`Present` command-buffer and autorelease cleanup, iOS selector guards), Vulkan (render-pass attachment synchronization), and browser (`Queue.CopyExternalImageToTexture`) fixes land in an upstream `gogpu/wgpu` release:

```go
replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261213223344-84bcc0aa131c
```

`nimbleterminal.dev/nt3d/host` itself stays untagged until `host/v0.1.0`, once `host/go.mod` no longer carries that replacement; require it at a commit pseudo-version until then.

## What the app is given

Every function of `App` is optional, and all are called on one goroutine.

| | When | For |
| --- | --- | --- |
| `Setup(h)` | once, when the device exists | making what lasts: the session, on `h.Device()` |
| `Frame(f)` | once for each frame the display offers while the app is shown | recording the frame into `f.Encoder`, drawing into `f.Target` |
| `Submitted()` | after the host has submitted that encoder | what must follow a submit, `GPUSession.MarkSubmitted` among it |
| `Gesture(g)` | for each gesture recognized | input |
| `Event(e)` | when the host changes | `Resized`, `Hidden`, `Shown`, `Deactivated`, `Activated`, `DeviceLost` |

A `Frame` carries the time to move by (`Step`), the target view with its format and size in pixels, the scale from CSS pixels to target pixels, the safe-area insets, and the frame's command encoder. The app's own compute and render passes go into that encoder beside nt3d's, in the order recorded, so a texture a compute pass writes can be [sampled in the same frame](../host-gpu/#external-textures). When a scene is completely idle, `f.SkipPresent()` (`f.SkippedPresent()`) discards whatever was recorded into `f.Encoder` for that tick without submitting GPU work; on iOS and iPadOS it also discards the `CAMetalLayer` drawable without presenting so the previous frame remains on screen, whereas in a browser or native desktop window the swapchain image has already been acquired before `Frame` runs and is still presented by the platform.

`Step` is the time since the frame before, never more than `Options.MaxStep` (100 ms unless set), and zero for the first frame and for the first after the app was hidden: a late frame slows motion for a moment, and time away is not handed to the app.

## Sizing

In a page the canvas fills the viewport, through Safari's toolbars showing and hiding and through rotation, and its target has every pixel the display has unless told otherwise. A phone has three pixels to a CSS pixel, some three million upright, which is more than a heavy scene can fill at 60 frames a second, so two settings draw fewer and let the browser scale the picture up:

- `Options.RenderScale`, or `Host.SetRenderScale` while running, draws that fraction of the pixels each way: 0.5 draws a quarter of them.
- `Options.PixelBudget`, or `Host.SetPixelBudget`, is the most pixels a target may have.

Either takes hold at the next frame, with a `Resized` event first. No side is ever longer than the device's largest texture. `Fit` is the arithmetic, for an app that wants it.

`Frame.Insets` are how far the display's edges are obstructed (a notch, a home indicator), in CSS pixels: keep what must be seen or touched inside them. The page needs `viewport-fit=cover` in its `viewport` meta tag for them to be anything but zero.

The device is asked for every limit its adapter offers. On an iPhone that is a 16384 pixel texture, 1 GB buffers and 44 storage buffers a shader stage, where WebGPU's defaults (which an older iPad offers and no more) are 8192, 256 MB and 8. `Options.DefaultLimits` asks for the defaults. The target's format is the browser's preferred one, `BGRA8Unorm` in Safari and Chrome on Apple hardware, which `GPUSession` draws into as it does `RGBA8Unorm`.

## Gestures

`nimbleterminal.dev/nt3d/host/gesture` recognizes one- and multi-finger taps (`Gesture.Fingers`), a long press, a one-finger drag, and a two-finger pinch with its center and scale, from pointer events. It imports nothing of a browser or a window, so anything that delivers pointer events can drive it. The mouse makes the same gestures (a click is a 1-finger tap, a held click a long press, a wheel step a pinch about the cursor), so an app has one input path on a desk and on a phone.

A drag and a pinch each come as a start, steps, and an end once a pointer moves past `Config.TapSlop` (10 CSS pixels unless set). Two, three, or more fingers that touch down together and lift within `TapSlop` and `Config.LongPress` (500 ms unless set) report a single `Tap` at their centroid with `Fingers` set to how many touched, regardless of which finger lifts first. A step carries the movement since the one before, and a pinch step its `Scale` since the one before, so an app multiplies and adds without keeping state. An end is marked `Canceled` when the system took the touch away.

The host's `Gesture` adds the target pixel under the position (`PX`, `PY`), at the current render scale, which goes straight into [`GPUSession.RequestPick`](../host-gpu/#gpu-picking).

Three things it decides that an app might otherwise have to:

- After a pinch, the finger still down can drag, but its lift is not a tap.
- After a long press, the same finger can drag, but its lift is not a tap.
- During a pinch, a third finger takes no part until one of the first two lifts.

In a native window a press on the title bar or an edge is the window's and makes no gesture, and a drag under way ends as `Canceled` when the window is resized or loses its focus.

In a page the host stops the browser answering touches for itself: the page does not scroll, zoom or select, and each touch on the canvas is refused where it starts, which is what keeps Safari's magnifier and its back swipe away. The pointer events still arrive. A control laid over the canvas should set `touch-action: manipulation` in CSS, or two quick taps on it zoom the page.

## Keys

Where there is a keyboard, `App.Key` is called for each key pressed or released, with the modifiers held. A key is named for where it is, not what it types, by the codes browsers use (`KeyboardEvent.code`): `"KeyW"`, `"Digit1"`, `"Space"`, `"Escape"`, `"ArrowLeft"`. A window names its keys the same way, so one switch serves both:

```go
Key: func(k nt3dhost.Key) {
    if k.Down && k.Code == "KeyR" {
        reset()
    }
},
```

In a page the keys still reach the browser, whose shortcuts are the user's. A page marks the presses that come from a held key (`Repeat`); a window does not tell them from a first press.

## Frame times

`Host.FrameTimes` reports, over the last 240 frames, the median, the 95th percentile and the worst time between frames, the display's period, and `MissedSlots` — how many of the display's slots went by without a frame (which can exceed `Frames` when a stall spans many slots). The period is measured, so the figures mean the same at 60 Hz and at 120.

A display that offers fewer frames, as a phone in Low Power Mode or one that has grown warm does, cannot be told from an app that takes two slots every frame: both show as a longer period with nothing missed. Time the app's own work to tell which it is.

To see where time outside `App.Frame` goes (such as waiting on a triple-buffered drawable when GPU work backs up), `Host.HostTimes` reports the 240-frame medians of waiting for the drawable (`Acquire`), finishing and submitting the encoder (`Submit`), and presenting (`Present`, zero in a browser where presentation follows the callback, and all three zero in a desktop GoGPU window). Where the adapter and `gogpu/wgpu` backend expose `FeatureTimestampQuery` and query sets (Vulkan and DX12 today; pure-Go Metal and `wgpu`'s browser layer withhold query sets until implemented there), the host requests the feature automatically and `Host.NewPassTimer(maxPasses)` (`BeginRenderPass`, `BeginComputePass`, `Resolve`, `Median`) measures per-pass GPU execution medians asynchronously with zero per-frame allocations, degrading to a pass-through no-op elsewhere.

## Failure

No WebGPU, an adapter or a device refused, a shader the browser rejects, a device lost: each ends `Run` with an error an app can test for (`ErrNoWebGPU`, `ErrNoAdapter`, `ErrNoDevice`, `ErrGPU`, `ErrDeviceLost`), writes the message to the developer log (`console.error` in a browser, the standard logger and `os_log` on iOS/iPadOS, and the standard logger in a desktop window), and in a page or on iOS/iPadOS displays it in a banner at the bottom of the screen, since nobody can open a console on a phone or tablet. `Host.Fail` (or returning an error from `Setup` or `Frame`) does the same with an error of the app's, while `Host.FailBanner(err, banner)` logs and returns the full underlying `err` for diagnostics while showing a concise `banner` string to the user. When a program cannot start at all — for instance when required files are missing before `Run` is called — `nt3dhost.ShowFailure(text)` logs `text` and puts it in that same banner without opening a GPU session; it may also be called from inside a running frame.

There is no fallback to a software renderer: whether one is acceptable is the app's to decide, with the error in hand.

A lost device is not recovered automatically. The app gets a `DeviceLost` event, `Run` returns `ErrDeviceLost`, and the banner says so; everything made on the device (`GPUSession`, external textures, custom pipelines) is gone with it. On iOS/iPadOS and in a native window, the program may release those GPU values and call `Run` again to open a fresh device on the existing view (which clears the device-lost banner once `Setup` succeeds), or return from `main` to leave the message on screen; in a browser, loading the page again starts over. Call `Host.SimulateDeviceLost(reason)` in tests or debug builds to exercise your `DeviceLost` handler and second-`Run` recovery without needing a hardware GPU reset.

## On an iPad or iPhone

Built for `GOOS=ios GOARCH=arm64` with `CGO_ENABLED=1`, the host drives a full-screen `CAMetalLayer` through `gogpu/wgpu`'s Metal backend on a `CADisplayLink` asking for the display's fastest refresh rate (120 Hz on ProMotion iPads and iPhones). `host/ios/build.sh` generates a small Xcode project and Swift shell (`HostApp.swift`, `HostBridge.h`, `Info.plist`) around any Go `main` package that calls `Run`, links Go's `-buildmode=c-archive` static library into it, and produces an `.app` bundle for the simulator or a signed device (see [Native iOS and iPadOS](../development/#native-ios-and-ipados)); the engine itself keeps building with `CGO_ENABLED=0`, and the cgo boundary stays inside `nt3d/host` on `ios`.

- **Threads.** UIKit owns the OS main thread (`HostAppDelegate`, the `CAMetalLayer` view, `CADisplayLink`, and touch/keyboard delivery). `NT3DHostStart` filters UIKit's launch defaults out of `os.Args` and launches Go's `main()` on one dedicated goroutine, which calls `Run`: `Setup`, `Frame`, `Submitted`, `Gesture`, `Key`, and `Event` all run sequentially on that single goroutine, just as in a page and a window. Unlike `js/wasm`, Go runs on real OS threads across all CPU cores, so the app may decode files, fetch over the network, build meshes or cluster splat clouds, and issue thread-safe `wgpu.Queue` uploads on other goroutines while frames keep drawing at 120 Hz, handing finished values back to the host goroutine to place in its `Scene`.
- **Sizing, insets, and rotation.** `Viewport` and `Insets` come from the view's bounds and `UIScreen.nativeScale` in UIKit points (the same unit as CSS pixels in Safari), updating on rotation and layout changes. On iOS/iPadOS, `Frame.Insets` widens UIKit's `safeAreaInsets` to clear actual system chrome — the status bar when `safeAreaInsets.top` reports less than `statusBarFrame`, rounded window/display corners, and active `UIView.reservedRegions(kind: .occlusion)` rectangles classified to their nearest edge (`Top`, `Bottom`, `Left`, or `Right`, capped below half that axis's span so a full-height side strip sets `Left` or `Right` instead of inflating `Bottom`) — while keeping unobstructed edges at zero rather than adding `UIView.layoutMargins`'s side padding. On an M4 or M5 iPad Pro, `Insets.Top` naturally reads `32` pt in portrait (the display's rounded-corner `effectiveRadius` of `32` pt exceeds the `24` pt status bar) and `53` pt in landscape on iPadOS 26+ (where the top-left window-controls occlusion region extends down to `53` pt). When `RenderScale` or `PixelBudget` makes the target smaller than the screen, the `CAMetalLayer`'s drawable is configured to that smaller size with `kCAGravityResize`, so Core Animation scales it across the full screen in display hardware with no extra upscale pass.
- **Touches, Pencil, pointer, and keys.** `UITouch` events keep stable identities across phases and cancellations, mapping direct finger touches to `Touch`, Apple Pencil to `Pen`, and indirect trackpad/mouse pointers to `Mouse`; two-finger trackpad scroll maps to wheel zoom and hardware keyboards deliver W3C `KeyboardEvent.code` names through `App.Key`.
- **Bundled resources, memory headroom, and native bridges.** `nt3dhost.ResourceDir()` returns the `.app` bundle's resource folder on iOS/iPadOS (mirrored before code signing by `host/ios/build.sh --resources DIR`, removing deleted source files on incremental rebuilds) and `"."` elsewhere, so `filepath.Join(nt3dhost.ResourceDir(), ...)` opens bundled files identically during desktop development and in a signed app. `nt3dhost.AvailableMemory()` wraps `os_proc_available_memory()` on physical iOS/iPadOS devices (returning the bytes of dirty memory remaining before jetsam, which covers both Go heap and unified-memory Metal buffers, and `0` in the simulator, desktop window, and browser) so an app can size `debug.SetMemoryLimit` proportionally on devices. Go's standard `log` output is also forwarded to Apple's unified log (`os_log`) under the bundle identifier. `build.sh` passes `-trimpath` and strips Release local symbol paths by default, cleans up partial `.app` bundles on build errors, and accepts `--clean`, `--tags`, `--goflags` (preserving quoted multi-token flags), `--plist-key`, `--link`, `--framework`, and `--xcconfig` (see [Native iOS and iPadOS](../development/#native-ios-and-ipados)).
- **Deactivation, backgrounding, and failure.** When a scene resigns active foreground focus (`UIScene.willDeactivateNotification` for the app switcher, Control Center, or system overlays; or window blur in a browser/window), the host cancels active touches, delivers `Deactivated`, and on iOS/iPadOS synchronously draws and presents one immediate frame before returning to UIKit so a privacy cover can be shown before the OS captures its app-switcher snapshot; regaining active focus delivers `Activated`. Entering the background pauses `CADisplayLink`, cancels active gestures (`Hidden`), and waits for in-flight Metal submissions to finish before returning to UIKit so iOS never kills the process for background GPU work; returning to the foreground emits `Shown` with a zero `Step`. Any startup or runtime GPU failure returns `ErrNoWebGPU`, `ErrNoAdapter`, `ErrNoDevice`, `ErrGPU`, or `ErrDeviceLost` and shows the text in a selectable, scrollable banner sized to its text (up to half the view's height), and `ShowFailure` or `Host.FailBanner` shows a banner before, instead of, or during `Run`. Because the shell keeps its display link alive across runs, an app that catches `ErrDeviceLost`, releases its GPU resources, and calls `Run` again resumes on a new Metal device and clears the previous failure banner.

## In a window

Natively the host runs on the GoGPU window library, for development. A render scale or a pixel budget works as in a page: the app draws into a smaller texture of the host's, and the host scales it up to the window. Minimizing, hiding, or completely covering the window with other windows on macOS and Windows cancels active gestures, stops frames, and delivers `Hidden`, then `Shown` (with a zero `Step`) when the window is revealed again; on Linux, Wayland compositors do not expose window occlusion to clients, so `Hidden` and `Shown` reflect explicit hiding or a zero-area surface only. Two other things differ, neither of them in the app's code:

- The device is the window library's, with the default limits.
- The library submits a frame after its draw returns without saying so, so `Submitted` is called as the next frame begins (or before `Hidden` arrives).

## Size

Built for the browser with Go 1.26.8, `examples/canvas` is 6.9 MB, 1.4 MB compressed with Brotli. [TinyGo](https://tinygo.org) builds the same source, with `-target wasm -no-debug -gc=boehm`, to 2.1 MB, in a quarter of the memory; `task build-canvas-tinygo` does it, and `task build-globe-tinygo`, `task build-splats-tinygo`, `task build-gpuboxes-tinygo`, `task build-shaders-tinygo`, `task build-video-tinygo`, `task build-web-tinygo` (the 22-demo gallery), and `task build-tinygo` (all of them) do the same across the browser builds. Where `tinygo` is installed, `task ci` builds every browser host example and a gallery demo with it (`task check-tinygo`) and draws the canvas and globe TinyGo builds in a headless Chrome; it has not yet been run on a phone for minutes, or with a large file.
