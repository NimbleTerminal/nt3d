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

Not measured here: five minutes of continuous flight, Low Power Mode, an
iPad, a captured cloud with spherical harmonics, and what the WebAssembly
binary is made of.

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
