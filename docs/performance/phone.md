# nt3d on a phone: what was asked and what was found

An index to the records of nt3d in iPhone and iPad Safari, through the host
module (`nimbleterminal.dev/nt3d/host`), measured from 2026-11-30 to
2026-12-01. Each answer points to the record that holds its numbers.

- iPhone 17 Pro Max, iOS 27.2.1, Safari 27.2, in a tab and from the home
  screen.
- iPad Pro 11-inch, model MTXQ2LL/A, Safari 26.6.3, in a tab; iPadOS version
  not recorded.
- iPad Pro 13-inch (M5), model `iPad17,3`, iPadOS 27.2.1, native iPadOS app on
  `nt3d/host` beside Safari 27.2 ([ipad-native.md](ipad-native.md)).

| Question | Answer | Record |
| --- | --- | --- |
| Does it start and draw? Does Safari's compiler reject a shader? | Yes on both. Every gallery demo's shaders and pipelines are accepted on both, in four variants each. | [phone-shaders.md](phone-shaders.md) |
| The adapter's limits and features | iPhone: a 16384 texture, 1 GB buffers and storage bindings, 44 storage buffers a stage, 21 features with `float16-renderable` and `float32-renderable`. iPad: only WebGPU's defaults (8192, 256 MB, 8 storage buffers a stage), 15 features. | [phone-canvas.md](phone-canvas.md) |
| Frame rate from 100 thousand to 2 million splats, at render scales 1, 0.75 and 0.5 | iPhone: 60 at 100 thousand, 34 at 500 thousand, 18 at 1 million, 11 at 2 million, at full resolution; it leaves 60 between 100 and 500 thousand. iPad: 30 at 100 thousand and 3 at 2 million. | [phone-splats.md](phone-splats.md) |
| How much memory before Safari ends the page? | iPhone: 3 million splats at about 1.0 GB of WebAssembly memory is the last good step; 3.5 million loses the device or the page. iPad: held 2 million at 528 MB, no more tried. | [phone-splats.md](phone-splats.md) |
| Do pinch and long press arrive clean? | Yes on both, once each touch is refused where it starts: no page zoom, magnifier, selection, pull to refresh or swipe back. | [phone-canvas.md](phone-canvas.md) |
| Backgrounding and coming back | The device survives and the loop resumes, after 3 and after 15 minutes hidden. Locking the phone was not told apart from hiding the page. | [phone-canvas.md](phone-canvas.md), [phone-splats.md](phone-splats.md) |
| Minutes of flight | Three minutes measured, not five: the rate falls a seventh in the first minute and then holds. | [phone-splats.md](phone-splats.md) |
| Low Power Mode | Not measured with it known to be on. A display that offers fewer frames cannot be told from a slow app by frame times alone; the host reports the period it sees, and motion follows the time step either way. | [phone-canvas.md](phone-canvas.md) |
| A camera's video as a texture | Works on the iPhone with `examples/video`: frames are copied on the GPU with none refused. Copied straight from the video element they arrive without the camera's rotation when the phone is upright; by way of a 2D canvas they are upright. | the guide's Host GPU data page |
| Size and load time | 9.5 MB of WebAssembly for the splat app (1.9 MB with Brotli), 6.4 MB for the smallest app; fetch 0.3 to 1.9 s, compile 25 to 50 ms, first frame about 1 s warm. TinyGo builds a third of the size. | [phone-splats.md](phone-splats.md) |
| A first visit | Safari compiles each pipeline before it offers another frame, about half a second apiece on the iPhone, and keeps them afterwards. | [phone-canvas.md](phone-canvas.md), [phone-shaders.md](phone-shaders.md) |
| Native iPadOS app vs Safari (M5 iPad Pro) | Native reaches 120 fps (`examples/canvas`, 100k splats, and 450 textured mesh batches / 630k triangles at `4.25 ms` CPU vs `26 ms` in Safari), runs `115 ms` background loads with zero missed 120 Hz frames (`8.37 ms` worst vs `130–210 ms` pauses), starts in `33 ms` warm, and reclaims `649–740 MiB` when a 2M-splat cloud is released. | [ipad-native.md](ipad-native.md) |

## Still unknown

- Waits of 100 to 190 ms between frames, recorded only with
  `examples/canvas`; not Go's collector, not Chrome's.
- One exit of the shaders app on its first load ever on the iPhone, not
  reproduced.
- Low Power Mode, five full minutes of flight, and a captured cloud with
  spherical harmonics.
- The TinyGo builds on a phone for minutes, or with a large file.
