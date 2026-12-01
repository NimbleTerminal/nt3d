# Gaussian splats in iPhone Safari: frame rate and memory

Measured on 2026-11-30 with `examples/splats` at `9980a1e`, built for
`js/wasm` with Go 1.26.8 and served by `task serve-tls`. Every figure comes
from the reports its page posts back (see
[Measuring a device](../hugo/content/guide/development.md#measuring-a-device));
six of them are in [`phone-splats/reports.jsonl`](phone-splats/reports.jsonl),
with the serving machine's address removed.

- Device: an iPhone 17 Pro Max on iOS 27.2.1, in a Safari 27.2 tab unless
  said otherwise. Screen 440×956 at pixel ratio 3; the tab's canvas is
  1320×2226 px at render scale 1. The device has every limit its adapter
  offers (a 16384 texture, 1 GB buffers).
- The cloud is the example's synthetic one: half-transparent splats with no
  spherical harmonics, smaller as they grow in number, drawn with no splat
  budget, by a camera flying around them.
- One run of each kind unless said otherwise. The phone was not known to be
  cool, and the second run of a kind was faster than one made straight after
  a bench, so read the frame rates as within a third.

Not measured here: Low Power Mode, and a captured cloud with spherical
harmonics. The iPad's bench and the flight of minutes are below.

## Frame rate

`?bench`: each cloud at each render scale, two seconds to settle and six
measured. Frames a second:

| Splats | Scale 1 (1320×2226) | Scale 0.75 (990×1669) | Scale 0.5 (660×1113) |
| --- | --- | --- | --- |
| 100 thousand | 60 | 60 | 60 |
| 500 thousand | 34 | 46 | 55 |
| 1 million | 18 | 24 | 29 |
| 2 million | 10.7 | 13.2 | 14.7 |

- It leaves 60 between 100 and 500 thousand splats at full resolution. A
  second partial run agreed: 60 at 100 thousand, 34 at 500 thousand.
- Drawing fewer pixels helps less as the cloud grows: at 2 million splats a
  quarter of the pixels adds four frames a second, so the cost there is by
  the splat, not by the pixel.
- The app's own work, building the frame and encoding it in Go, was 3.3 ms
  a frame at 3 million splats.
- The per-step median, 95th percentile and worst frame times in this run's
  reports are not the steps' own: they came from the host's running window
  of 240 frames, which reached back into earlier steps and the pause while
  a cloud was made. The frame rates are counted by the step and are not
  affected. Later builds keep each step's own frame times.

## Minutes of flight

500 thousand splats at full resolution on the iPhone, untouched, three
minutes in the foreground (2026-12-01). Frames a second, averaged over each
half minute:

| 0–30 s | 30–60 s | 60–90 s | 90–120 s | 120–150 s |
| --- | --- | --- | --- | --- |
| 41.5 | 37.9 | 35.9 | 35.6 | 35.7 |

It loses about a seventh in the first minute and then holds; within each
half minute it swings between 29 and 44 as the camera nears the cloud and
leaves it. After the first two seconds there was no wait of 100 ms or more
between frames. WebAssembly memory stayed at 122 MB. The page was then
hidden for fifteen minutes and drew again on return, with the same device
and no error.

## The iPad

An iPad Pro 11-inch, model MTXQ2LL/A, in a Safari 26.6.3 tab, landscape,
2388×1404 px at render scale 1 (2026-12-01, at `68dc8f8`; one run of
`?bench`, with each step's own frame times):

| Splats | Scale 1 (2388×1404) | Scale 0.75 (1791×1053) | Scale 0.5 (1194×702) | Median frame at scale 1 |
| --- | --- | --- | --- | --- |
| 100 thousand | 30 | 44 | 64 | 33 ms |
| 500 thousand | 9.1 | 11.2 | 12.7 | 93 ms |
| 1 million | 5.3 | 3.9 | 8.2 | 188 ms |
| 2 million | 3.0 | 3.0 | 3.1 | 335 ms |

- It is several times slower than the iPhone, and never holds its
  display's 120 frames a second: 100 thousand splats reach 64 at half
  scale.
- At 100 thousand splats the pixels are the cost, and half scale doubles
  the rate. At 2 million the splats are, and the scale changes nothing.
- It held 2 million splats at 528 MB of WebAssembly memory; how many more
  was not tried. Making the clouds took about twice as long as on the
  iPhone (5.8 s for 2 million).

## How much it holds

`?grow`: a cloud of 500 thousand splats, then 500 thousand more every ten
seconds, two runs.

| Splats | Frames a second (two runs) | WebAssembly memory | Go heap | Time to make the cloud |
| --- | --- | --- | --- | --- |
| 500 thousand | 25, 39 | 93 MB | 66 MB | 0.6 s |
| 1 million | 16, 23 | 255 MB | 104 MB | 1.3 s |
| 1.5 million | 13, 17 | 461 MB | 119 MB | 2.1 s |
| 2 million | 10, 12 | 601–644 MB | 157 MB | 3.0 s |
| 2.5 million | 9, 10 | 773–816 MB | 195 MB | 3.7–4.3 s |
| 3 million | 8, 9 | 979–1022 MB | 233 MB | 4.6–5.2 s |

- Both runs held 3 million splats and failed on the way to 3.5 million.
  In one the GPU device was lost, with no reason given, and the host wrote
  that over the page. In the other the page started again from its
  beginning, which is what Safari does when it ends a page for its memory.
- The last good step is 3 million splats at about 1.0 GB of WebAssembly
  memory.
- WebAssembly memory is several times the Go heap because it never shrinks:
  it keeps the most that making a cloud ever needed, and each new cloud is
  made while the one before is still held.

## Loading

| | |
| --- | --- |
| WebAssembly | 9.96 MB (2.71 MB gzip, 1.97 MB Brotli) |
| Fetch over Wi-Fi | 0.5–1.9 s |
| Compile | 25–50 ms |
| First frame, bundled cloud | 3.9 s on the first load ever, 0.8 s later |
| First frame, 100 thousand synthetic splats | 1.0–1.6 s |
| First frame, 500 thousand synthetic splats | 1.4–2.5 s |

The splat pipelines cost a first visit: 7 shader modules and 12 pipelines
are asked for, and no shader drew a compiler message.

## From the home screen

Added to the home screen and opened from there, the page runs standalone,
without Safari's toolbars: the viewport is 440×894 CSS pixels against 742
in a tab, the canvas 1320×2681, and the bundled cloud draws at 60 frames a
second. Its first frame came at 2.7 s.

## Touch

Drag, pinch, tap and the long-press panel all worked in the tab. Changing
the cloud's size, the splat budget and the render scale from the panel took
effect while running.

One page, the one that came up after Safari ended its predecessor, reported
a single `Script error.` with no detail; it went on drawing. Unexplained.

## What the binary is made of

`examples/splats` built for `js/wasm` with Go 1.26.8, at `eee042b`, measured
on the build machine. Of its 9.97 MB, 6.35 MB is code, 3.40 MB is data
(Go's function tables, type information and constants, the shaders' text
among them; not divided by package here), and 0.19 MB is function names.

The code, by package, from the binary's own function names:

| Package | Code | Share of code |
| --- | --- | --- |
| Go's `runtime` | 1.18 MB | 18.6% |
| `nt3d` (the engine) | 1.14 MB | 18.0% |
| `nt3d/mesh` (PLY, OBJ, STL, 3MF) | 0.36 MB | 5.6% |
| `regexp` and `regexp/syntax` (the engine imports it) | 0.26 MB | 4.2% |
| zstd, for SPZ (`klauspost/compress`) | 0.25 MB | 3.9% |
| `encoding/json` | 0.23 MB | 3.6% |
| `slices` | 0.20 MB | 3.2% |
| `reflect` | 0.16 MB | 2.5% |
| `time` | 0.15 MB | 2.4% |
| WebP, for SOG (`x/image/vp8`, `vp8l`) | 0.14 MB | 2.2% |
| `encoding/xml` (3MF) | 0.12 MB | 1.9% |
| `fmt` | 0.11 MB | 1.8% |
| `gogpu/wgpu`, browser backend | 0.16 MB | 2.6% |
| `nt3d/host` | 0.05 MB | 0.8% |
| the example itself | 0.06 MB | 0.9% |

No one package dominates: Go's runtime and the engine are each under a
fifth of the code, and the rest is a long tail of the standard library.

What each change makes of it:

| Build | Raw | gzip | Brotli |
| --- | --- | --- | --- |
| As `task build-splats-web` builds it | 9.97 MB | 2.71 MB | 1.96 MB |
| `-ldflags="-s -w"` | 9.77 MB | 2.66 MB | 1.94 MB |
| `-ldflags="-s -w" -trimpath` | 9.74 MB | 2.66 MB | 1.94 MB |
| `-s -w`, then `wasm-opt -Oz` | 8.99 MB | 2.64 MB | 1.96 MB |
| `-s -w`, without the SPZ decoder | 9.15 MB | 2.49 MB | 1.82 MB |
| `-s -w`, without the SPZ and SOG decoders | 8.79 MB | 2.40 MB | 1.75 MB |
| `-s -w`, without `nt3d/mesh` at all (synthetic clouds only, not clustered) | 7.04 MB | 1.92 MB | 1.41 MB |
| TinyGo 0.44, `-gc=boehm -no-debug` (`task build-splats-tinygo`) | 3.41 MB | 1.27 MB | 0.91 MB |
| For comparison: `examples/canvas`, `-s -w` | 6.77 MB | 1.84 MB | 1.35 MB |
| For comparison: a Go program that prints one line, `-s -w` | 2.59 MB | 0.74 MB | 0.56 MB |

- The linker flags and `wasm-opt` are not worth having: about 1% once
  compressed, and `wasm-opt` makes the Brotli size no smaller.
- Decoders are the cheap reduction. An app that reads one splat format
  should link only that one: SPZ costs 0.12 MB of Brotli for zstd, SOG 0.07
  MB for WebP and zip, and the mesh package with its 3MF, OBJ and image
  readers 0.34 MB more. A splat app with one decoder and no mesh formats
  would be near 1.5 MB of Brotli.
- The engine and host with nothing else are the floor for the Go compiler:
  1.35 MB of Brotli (`examples/canvas`), of which a bare Go program is 0.56.
- TinyGo halves it again. Its build of this app draws the bundled SOG
  cloud and a synthetic cloud of 300 thousand splats in desktop Chrome at
  the rate the Go build does; it has not been run on a phone, for minutes,
  or with a large file.
- The engine's use of `regexp` cost every app 0.26 MB of code, more than
  the host and the example together. It has since been removed: this app
  is then 9.49 MB (2.59 MB gzip, 1.88 MB Brotli) and `examples/canvas` 6.41
  MB (1.75 MB gzip, 1.28 MB Brotli), built as the tasks build them.
