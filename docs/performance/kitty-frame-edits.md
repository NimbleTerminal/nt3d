# Kitty partial-frame updates

Measured 2026-10-30, 960×640, WebGPU, zlib over the direct medium, at nt3d
`1452f773` (with the benchmark not yet committed) and ntpicture `6501a5b0`.

With `--kitty-frame-edits=on`, a demo sends the terminal only the part of a
frame that changed. This is what that saves in preparing and encoding a frame
and in bytes sent. It is not terminal frame rate or upload time: nothing was
painted.

| Scene | Bytes a frame, off → on | Pixels sent, off → on | Prepare and encode, off → on |
| --- | ---: | ---: | ---: |
| `animation` | 12,630 → 2,412 (−81%) | 614,400 → 38,763 | 1.44 → 0.60 ms (−58%) |
| `animation`, zoomed out (camera scale 2) | 7,792 → 766 (−90%) | 614,400 → 8,422 | 1.39 → 0.38 ms (−72%) |
| `water` | 856,020 → 835,469 (−2%) | 614,400 → 412,827 | 6.69 → 6.90 ms (+3%) |

It pays where little of the picture moves. `water`, which changes nearly
everywhere, sends almost as much and takes slightly longer.

Each row is the mean of three trials in turn, each of 10 frames to warm up and
120 measured. Both modes were given the same image, in alternating order. Every
trial's report is in the `v0.16.2` tag, under
`docs/performance/kitty-frame-edits/`.
