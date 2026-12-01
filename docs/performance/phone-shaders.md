# Every gallery shader through Safari's compiler

Measured on 2026-12-01 with `examples/shaders`, built for `js/wasm` with Go
1.26.8 and served by `task serve-tls`. It draws each of the gallery's 22
demos plain, with 4x MSAA, supersampled and post-processed, and its page
reports what the browser said of every shader module and pipeline (see
[Every shader through a browser's compiler](../hugo/content/guide/development.md#every-shader-through-a-browsers-compiler)).
Two of its reports are in
[`phone-shaders/reports.jsonl`](phone-shaders/reports.jsonl), with the
serving machine's address removed.

- Device: an iPhone 17 Pro Max on iOS 27.2.1, in a Safari 27.2 tab.
- A second device: an iPad Pro 11-inch, model MTXQ2LL/A, in a Safari 26.6.3
  tab, on 2026-12-01; iPadOS version not recorded.
- Comparison: Chrome 158 headless on an Apple M5 Max, and the native
  compiler in a window on the same machine.

## Result

Safari's compiler accepted everything: a complete walk drew all 22 demos in
all four variants with no compiler message of any kind, no pipeline refused
and no device error. The iPad's older Safari, whose adapter offers only
WebGPU's default limits, accepted everything too. Chrome and the native compiler accept everything too.

| | Demos drawn clean | Time for the walk |
| --- | --- | --- |
| iPhone Safari, first load ever | 17, then the app exited (below) | 151 s to that point |
| iPhone Safari, second load | 22 of 22 | 70 s |
| iPhone Safari, the water demo alone, six loads | 6 of 6 | about 1 s each |
| iPad Safari 26.6.3, two walks | 22 of 22 each | 53 s, then 31 s |
| Desktop Chrome | 22 of 22 | about 20 s |
| Native window | 22 of 22 | about 20 s |

The most any demo asks for is the water demo's 17 shader modules and 48
pipelines; most ask for 6 modules and 11 to 29 pipelines.

## What a first visit costs

Safari compiles a demo's pipelines before it offers another frame, and keeps
what it compiled for later loads. The same demos, first load and second:

| Demo | First load | Second load |
| --- | --- | --- |
| terrain | 26.0 s | 0.7 s |
| dynamic | 14.8 s | 0.7 s |
| fur | 10.3 s | 1.7 s |
| procedural | 8.2 s | 0.7 s |
| particles | 7.2 s | 1.3 s |
| aabb | 4.5 s | 0.6 s |
| gaussians | 3.6 s | 0.6 s |

Each demo here asks for every variant's pipelines within a second or so,
which an app that draws one way does not.

## One exit, unexplained

On the first load ever the app exited while drawing the water demo with 4x
MSAA, 151 seconds in. The page recorded no compiler message, no device
error and no failure from the host, and at the time it could not see what
the Go program printed, so a panic would have gone unrecorded. The page was
loaded again and the whole walk, water included, was clean, as were six
further loads of the water demo alone; all of those were warm. Not
reproduced. The page now reports the program's last printed lines.

The 24.7 MB WebAssembly binary, which links the whole gallery, fetched in
2.3 s over Wi-Fi and compiled in 59 ms; WebAssembly memory reached 264 MB.
