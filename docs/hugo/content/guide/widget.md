---
title: "The widget"
weight: 90
---

# The widget

`nt3dwidget` puts a scene in a [Bubble Tea](https://github.com/charmbracelet/bubbletea) program. It handles the camera and mouse, schedules renders so slow frames never pile up, falls back when the GPU can't help, and shows the result as Kitty graphics or colored glyphs through [ntpicture](https://github.com/NimbleTerminal/ntpicture).

```go
view := nt3dwidget.New(scene, 80, 24)
defer view.Close()
```

The widget draws only the 3D view. Headers, footers, and quitting belong to your program; [Getting started](../getting-started/#a-first-program) shows a complete one.

## Controls

| Input | Does |
| --- | --- |
| drag | orbit |
| shift-drag | pan |
| wheel, `+`, `-` | zoom |
| arrows, `h` `j` `k` `l` | orbit |
| `c` | fit the scene in view (`Fit()`) |
| `r` | turn automatic rotation on or off (`AutoRotate()`, `SetAutoRotate(bool)`) |
| `o` | switch between perspective and orthographic (`ToggleProjection()`) |
| `g` | switch between Kitty graphics and glyphs (`ForceGlyph()`, `SetForceGlyph(bool)`) |

Dragging and shift-dragging move the scene so it follows the cursor. `nt3dwidget.WithZoomRange(nearest, farthest)` keeps the wheel and the zoom keys between two distances from the camera's target; a camera your program sets is not held to them. `WithZoomStep(share)` is how much of that distance each notch takes, a tenth unless set. A click sends your program a `PickMsg` saying what was hit; see [Picking](../picking/).

Keyboard shortcuts come from `nt3dwidget.DefaultKeyMap()`, where each action (`OrbitLeft`, `OrbitRight`, `OrbitUp`, `OrbitDown`, `ZoomIn`, `ZoomOut`, `Fit`, `AutoRotate`, `Projection`, `Glyph`) holds a slice of key strings matching Bubble Tea's `KeyPressMsg.String()`. Pass `nt3dwidget.WithKeyMap(keys)` to `New` (or call `SetKeyMap(keys)` later; `KeyMap()` returns a copy) to unbind colliding letters or rebind actions, or pass `nt3dwidget.WithDefaultKeyBindings(false)` to turn off built-in keyboard shortcuts altogether while keeping mouse orbit, pan, zoom, and picking active. Host programs can also trigger camera fit, projection toggle, auto-rotate, and glyph forcing directly through `Fit()`, `ToggleProjection()`, `SetAutoRotate`, and `SetForceGlyph`.

## Working with it

- **Forward everything.** Pass terminal events, including size and cell-size changes, on to the widget, even while it shows wireframe, and run every command it returns.
- **After editing the scene**, call `Refresh()` and run its command, so the widget renders again. Setters (`SetCamera`, `SetLighting`, and the rest) work the same way. A command dropped by mistake doesn't stall the widget; it only delays the frame until the widget's next message.
- **Mouse zones.** When the widget is part of a larger view, share one zone manager with it (`WithZoneManager`) and have your program scan the complete view.
- **Status.** `FrameRate()` is how many frames the widget showed over the last second, and `RenderTime()` how long the last one took to render. `PictureStatus()` tells you about the image on screen.

## Options

- `WithRenderMode` chooses WebGPU, software, or wireframe; `SetRenderMode` changes it.
- `WithCamera` sets the view. The widget draws the scene in the scene's own [look](../rendering/#how-it-looks) (`Scene.SetLook`): background, lighting, fog, and effects. `WithBackground`, `SetBackground`, `SetLighting`, `SetFog`, `WithPostProcess`, and `SetPostProcess` give the widget a setting of its own, which then stands over the scene's for this widget only. Until `SetLighting` is called, any visible `SetNodeLight` / glTF `KHR_lights_punctual` lights on the scene are used automatically.
- `WithOIT(true)` and `SetOIT` enable Weighted Blended [order-independent transparency](../rendering/#how-it-looks) (`Frame.OIT`) on WebGPU and software (ignored in wireframe).
- `WithMSAA(true)` and `SetMSAA` enable 4× hardware multisampling on WebGPU (ignored in software and wireframe).
- `WithSupersample(n)` and `SetSupersample` render GPU frames at `1..4×` resolution and box-filter down. Software frames aren't supersampled during interactive updates, since they're already trading resolution for speed (`Snapshot` honors both `Supersample` and complete-frame effects).
- `WithPostProcess(nt3d.PostProcess{...})` and `SetPostProcess` run the built-in HDR [post-processing chain](../rendering/#how-it-looks) (`SSAO`, `Bloom`, `Exposure`, `ToneMap`, `Vignette`) on the GPU with tiered CPU software fallbacks.
- `WithImageFilter(fn)` and `SetImageFilter` run a function of your own, `fn(*image.RGBA)`, on every raster frame after rendering (and after post-processing): custom blurs, dithering, or readouts are ordinary Go on the render goroutine, one frame at a time. The [fur](../demos/#fur) and [lights](../demos/#lights) demos show AA and post-processing presets (`x`, `e`, `p`).
- `WithFrameDecorator(fn)` adds [decorations](../rendering/#decorations) to each frame.

## When rendering is slow or fails

Without a usable GPU, the widget renders in software. When software frames are slow, it lowers their resolution, and if that isn't enough, switches to wireframe.

When a working GPU fails on a frame, perhaps running out of memory on a huge model, the widget stops and shows the error rather than quietly switching to a much slower renderer. `Failed()` returns the error, and your program receives a `RenderFailedMsg`, so it can load less, show something else, or choose software. Rendering resumes when the scene changes or a mode is set. To switch to software for good instead, use `WithGPUFailure(nt3dwidget.FallBackOnGPUFailure)`.

## Leaving

There are two ways to quit:

- **Clean up.** Run `Dispose()`'s command before quitting, `tea.Sequence(view.Dispose(), tea.Quit)`, to remove the widget's images, then call `Close()` after the program returns to release the GPU.
- **Leave the picture.** For a viewer that quits leaving its last frame on screen, run `tea.Sequence(view.Keep(), tea.Quit)` instead, then `Close()`. `Keep` stops rotation and pending renders, so nothing newer appears. The alternate screen is cleared on exit, so a program on it uses `view.KeepOnMainScreen()` instead, with its View's `AltScreen` set to false: the frame is sent again after the switch.

Keep forwarding messages to a disposed widget while it's still in the event loop.

## Several widgets

Each widget opens its own terminal session. To show several on one terminal, create one session and pass it to each with `WithTerminalSession(session)`. Your program then owns the session, and closes it after disposing of the widgets.

Kitty images on one terminal are told apart by number. Widgets and other ntpicture images in a program already draw theirs from one source. To share numbers with something else that places images, give each widget `WithImageIDAllocator(next)`, where every call of `next` returns a positive 24-bit number not yet in use.

## Terminals and browsers

Kitty graphics are sent directly, or through shared memory where the terminal and program share a machine; ntpicture chooses, and paces the stream so the terminal keeps up. Kitty graphics work over SSH. Glyphs use one pixel column and two pixel rows per character cell, and work in any terminal with color.

The same programs run in a browser through [booba](https://github.com/NimbleTerminal/booba), as the [demo gallery](../demos/#in-a-browser) does.

Because Go ignores `replace` directives in imported modules, a Bubble Tea or `booba` program's own `go.mod` should carry the same temporary Ultraviolet replacement as `nt3d` pending upstream adoption—optimizing Kitty placeholder rendering, Unicode width checks, unchanged-row handling, cursor movement, color conversion, and TrueColor pen updates while preserving Kitty protocol colors under reduced color profiles:

```go
replace github.com/charmbracelet/ultraviolet => github.com/neomantra/ultraviolet v0.0.0-20261214174418-9b407e825b29
```
