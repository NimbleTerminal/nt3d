# A windowed nt3d app in iPhone and iPad Safari: first run

Measured on 2026-11-30 with `examples/canvas` (a torus and a ball drawn by a
`GPUSession` into a GoGPU window's surface), built for `js/wasm` and served
by `task serve-tls`. Every figure comes from the reports its page posts back
(see [On a phone](../hugo/content/guide/development.md#on-a-phone)); six of
them are in [`phone-canvas/reports.jsonl`](phone-canvas/reports.jsonl), with
the serving machine's address removed.

- Device: an iPhone reporting a 440×956 screen at pixel ratio 3, in a Safari
  27.2 tab. Its user agent says iOS 18.7, which Safari may freeze; the model
  and iOS version were not recorded.
- A second device: an iPad Pro 11-inch, model MTXQ2LL/A, reporting an
  834×1194 screen at pixel ratio 2 and a 120 Hz display, in a Safari 26.6.3
  tab (it sends a desktop user agent); iPadOS version not recorded. One
  load, its first ever.
- nt3d: `9fb44f2` for the first cold start, `c122087` for the rest.
- GoGPU window library v0.56.0, `gogpu/wgpu` v0.35.6 with this repository's
  replacement.
- Desktop comparison: Chrome 158 headless on an Apple M5 Max, at a 390×844
  viewport and pixel ratio 3, with a new profile for each cold start.

Not measured here: a page run from the home screen, splats, memory
limits, Low Power Mode, and frame rate over minutes.

## It runs

| | iPhone Safari |
| --- | --- |
| Starts and draws | yes; 2 shader modules, no compiler messages, no errors |
| Frame rate | 60 drawn of 60 offered; frame time median 17 ms, 95th percentile 17–18 ms |
| Canvas | 1320×2226 px for a 440×742 CSS viewport (Safari's toolbars hold the other 214) |
| Surface format | `BGRA8Unorm`, which is also the browser's preferred canvas format |
| WebAssembly | 7.9 MB (2.1 MB gzip, 1.56 MB Brotli); fetched in about 200 ms over Wi-Fi, compiled in about 25 ms |
| WebAssembly memory | 11.5 MB at the first frame, 15.7 MB after ten seconds |

## The iPad

| | iPad Safari 26.6.3 |
| --- | --- |
| Starts and draws | yes; no compiler messages, no errors |
| Frame rate | 120 drawn of 120 offered; frame time median 8 ms, 95th percentile 9 ms |
| Canvas | 2388×1404 px for a 1194×702 CSS viewport, landscape |
| First visit, pipelines made when first drawn with | 4 asked for; no frame for 2.4 s; first frame the page sees at 3.0 s |
| WebAssembly | fetched in 340 ms, compiled in 47 ms |
| Touch | Safari counted 11 pinch gestures and the page zoom stayed at 1; 29 touches down, 29 up, none canceled |
| A held finger, a swipe from the left edge | no magnifier and no going back, with the touch refused where it starts |

Its adapter offers only WebGPU's default limits, so there a device cannot be
given more than the window library already asks for: an 8192 texture, 8
storage buffers per shader stage, a 256 MB buffer, and a 716 MB storage
binding. It lists 15 features: no `float32-filterable`, no BC textures, no
`clip-distances`; `float16-renderable` and `float32-renderable` are there.

## A first visit: compiling pipelines

A browser compiles every pipeline it has been asked for before it offers
another frame. No WebGPU call blocks: session setup takes 5 ms and the first
`Encode` 22 ms, and then no frame is offered until the compiling is done.

Safari keeps what it compiled somewhere that clearing history and website
data does not reach, so a second load is fast whatever the user clears. To
measure a first visit again, `?cold` in the page's address gives every entry
point a local no earlier load had.

| Cold start, iPhone Safari | Pipelines asked for | No frame for | First frame the page sees |
| --- | --- | --- | --- |
| All of the scene's pipelines made with the session (`9fb44f2`) | 22 | 11.6 s | 12.1 s |
| The same, each pipeline asked for twice (`?cold&trace`) | 44 | 30.8 s, 31.0 s | 31.1 s, 31.3 s |
| Pipelines made when first drawn with (`c122087`) | 4 | 1.4–1.5 s (eight loads) | 1.6–2.0 s |
| Warm, either revision | | none | 0.3–0.6 s |

| Cold start, Chrome on the desktop | Pipelines asked for | No frame for |
| --- | --- | --- |
| All of the scene's pipelines made with the session | 22 | 2.7–2.9 s |
| Pipelines made when first drawn with | 4 | 0.42–0.45 s |

The wait grows with the pipelines asked for, at roughly 0.4 to 0.5 s apiece
on the phone. Safari reports every pipeline ready in the same millisecond,
when the wait ends, so the cost of one pipeline cannot be read there; Chrome
readies them one at a time, 50 to 75 ms apart.

## Limits

The adapter offers far more than the device the window library gives the
app, which is a default device:

| Limit | Adapter | The app's device |
| --- | --- | --- |
| Largest 2D texture | 16384 | 8192 |
| Largest storage buffer binding | 1 GB | 128 MB |
| Largest buffer | 1 GB | 256 MB |
| Storage buffers per shader stage | 44 | 8 |
| Sampled textures per shader stage | 44 | 16 |
| Bind groups | 11 | 4 |
| Color attachment bytes per sample | 64 | 32 |

The adapter lists 21 features, among them `float16-renderable`,
`float32-renderable`, `float32-filterable`, `float32-blendable`, `shader-f16`,
`bgra8unorm-storage`, `timestamp-query`, and the ASTC, BC and ETC2
compressed texture sets. The full list and every limit are in the reports.

## Without the window library

The same example built without the window library in its browser build
(`-tags thin` at `aae2790`; since then the example runs on the host
module, which does the same): it asks for the device itself, configures the page's
canvas as a surface, and draws a frame for each one the browser offers.

| | Window library | Thin |
| --- | --- | --- |
| WebAssembly, Go 1.26.8 | 7.96 MB (2.14 MB gzip, 1.57 MB Brotli) | 6.70 MB (1.82 MB gzip, 1.34 MB Brotli) |
| iPhone, frames a second | 60 | 56–60 |
| iPad, frames a second | 120 | 113–120 |
| Drawing fewer pixels than the screen has | the canvas is reset to the full size every frame | `?scale=0.5` drew 660×1113 on the iPhone and 1194×702 on the iPad, scaled up by the browser |
| Device limits | the defaults | `?limits` asks for all the adapter offers: granted on the iPhone (16384 texture, 44 storage buffers per stage, 1 GB buffers), and accepted on the iPad, whose adapter offers the defaults |

Built with Go 1.27.4 the same two binaries are 9.37 MB and 8.11 MB.

Most loads on both devices, in both builds, and in desktop Chrome show one
wait of 100 to 125 ms between frames some three to eight seconds after
starting; what causes it was not found here.

## Touch, and what Safari does with it

The window library forwards pointer events from the canvas. With only
`touch-action: none` on the canvas and `user-scalable=no` in the viewport:

| Safari's behaviour | With the page as first built | What stopped it |
| --- | --- | --- |
| Pinch zooming the page | did not happen; Safari counted its own pinch gestures, the zoom stayed at 1 | the viewport setting |
| Scrolling, pull to refresh | did not happen | a fixed canvas, `overflow: hidden`, `overscroll-behavior: none` |
| The magnifier on a held finger | appeared | refusing the touch where it starts (`preventDefault` in a `touchstart` listener that is not passive) |
| Going back on a swipe from the left edge | went back | the same refusal |
| Zooming on a double tap | zoomed to 1.6× when the button over the canvas was tapped twice | `touch-action: none` on the page and `touch-action: manipulation` on the button |

With the touch refused where it starts, every touch still reached the
canvas as pointer events (46 down, 46 up in one run), and Safari sent no
`pointercancel` in any run. Two fingers arrive as separate pointer events;
the window library does not pass on which pointer is which, so a pinch
cannot be told from two drags through it.

## Rotating and leaving

- Rotating the phone refits the canvas each way.
- The page was hidden for 3 minutes 17 seconds and drew again on return, at
  60 frames a second, with the same device and no error.

## The waits between frames, looked at again

On 2026-12-01, at `f00948e`, with `examples/canvas` on the host in Chrome 158
headless on the same Mac (three loads, 12 to 20 seconds each, a 390×844
viewport at pixel ratio 3), using Chrome's sampling heap profiler with
collected objects counted, and its trace of garbage collections:

| | |
| --- | --- |
| What JavaScript allocates | 15 KB a frame (14.8 to 15.4) |
| Where | Go's own bridge: `syscall/js` calls, gets and sets and the table of values behind them (`wasm_exec.js`) make up nearly all of it; the page's own code under 0.5 KB |
| Collections in 20 s | 10 minor, 10 major |
| The longest collection | 3.7 ms across the three loads; most under 1 ms |
| Waits of 100 ms or more between frames | none in any of the three loads |

- In Chrome the page's collector is not the cause: it runs every two
  seconds or so and never takes a quarter of a frame.
- The waits were not reproduced in Chrome at this revision, so what caused
  those recorded above was not found there.
- On the iPhone, `examples/splats` flew 500 thousand splats for three
  minutes with no wait of 100 ms or more after its first two seconds (see
  [phone-splats.md](phone-splats.md)). The waits recorded on the phone all
  came from this example's page, which wraps every WebGPU call to time it
  and was being tapped and asked for reports while it ran; whether that
  page or Safari made them is not settled. Safari's own collector has not
  been measured: it offers a page no way to.
- The 15 KB a frame is what calling the browser from Go costs. Fewer calls
  a frame would lower it, which is the `gogpu/wgpu` browser backend's to
  do, not the host's.
