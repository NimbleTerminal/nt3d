# Native iPadOS beside Safari on an M5 iPad Pro

Measured on 2026-12-01 with `examples/canvas` and `examples/splats` on the iOS
side of `nimbleterminal.dev/nt3d/host` (`GOOS=ios GOARCH=arm64`, Go 1.26.8,
`Release-iphoneos` via `host/ios/build.sh`), beside Safari WebGPU runs on the
same tablet.

- Device: an iPad Pro 13-inch (M5), model `iPad17,3`, on iPadOS 27.2.1,
  landscape. Screen `1376×1032` points at native scale `2` (`2752×2064` px
  full screen, safe-area insets `32 0 25 0` pt). In a Safari 27.2 tab the
  address bar leaves a `2752×1892` px canvas (~9% fewer pixels).
- Native GPU device: `Apple M5 GPU` through `gogpu/wgpu` v0.35.6's Metal
  backend (with two iOS fixes: `MTLStorageModePrivate` on depth/stencil
  textures, and `RespondsToSelector` guards around macOS-only `MTLDevice` and
  `CAMetalLayer` selectors). Requested with adapter limits: `16384` 2D
  textures, **8 GiB** max buffer and storage-buffer binding size, `128` sampled
  textures and `8` storage buffers per stage. Surface format `BGRA8Unorm`.
- Every benchmark step settles for 2 s and measures for 6 s, counting each
  step's own frame intervals (`plan.go`). Memory figures on iPadOS come from
  `runtime.ReadMemStats` alongside Mach `task_info(TASK_VM_INFO).phys_footprint`,
  the physical footprint Jetsam enforces across anonymous heap and Metal
  allocations alike.

## Summary: native vs Safari on the same M5 iPad Pro

| Question | Native iPadOS (`nt3d/host`) | Safari (`js/wasm` WebGPU) |
| --- | --- | --- |
| `examples/canvas` frame rate | **120.0 fps** of 120 offered (`2752×2064`, `0.56 ms` CPU/frame, 0 missed) | **60 fps** of 60 offered (`2752×1892`; Safari did not offer 120) |
| `examples/splats` at scale 1 (100k / 500k / 1M / 2M) | **120 / 64 / 39 / 15.6 fps** (0.56 s to build & cluster 2M) | **60 / 60 / 43 / 23 fps** (3–5.8 s to build & cluster 2M) |
| 450 textured mesh batches, 630k triangles | **119.7–120.0 fps**, **4.25 ms** CPU/frame (`0.08 ms` `Frame` + `4.17 ms` `Encode`) | **~38 fps**, **26 ms** CPU/frame at scale 1 and scale 0.5 alike |
| Background loading while drawing 450 batches | **120.0 fps**, **8.37 ms** worst frame during 69 × 115 ms CPU loads (0 missed) | **130–210 ms** frame pauses on the single WebAssembly thread |
| Memory at 2M splats, and after release | **1,262 MiB** footprint (`224 MiB` Go heap); falls to **614 MiB** (`1.5 MiB` heap) on `Scene.Remove`, **522 MiB** on session reset | WebAssembly linear memory (~528–644 MB at 2M) never shrinks once grown |
| Launch to first frame | **1.46 s** cold after install, **33 ms** warm (`examples/canvas`); **19–42 ms** warm (`examples/splats`) | ~0.8–1.0 s warm, ~3–4 s first visit over Wi-Fi |
| App size | **10.58 MB** `.app` / **3.78 MB** `.ipa` (`canvas`); **12.14 MB** `.app` / **4.42 MB** `.ipa` (`splats`) | **7.85 MB** raw / **2.12 MB** gzip (`canvas`); **10.60 MB** raw / **2.87 MB** gzip (`splats`) |

## 1. `examples/canvas`: 120 Hz

Unchanged `examples/canvas` (`-frames 600`), drawing at full native resolution
(`2752×2064`, `BGRA8Unorm`):

| Run | Time to first frame | Period | Median | 95th percentile | Worst | Missed (240-frame window) | App CPU / frame | Go heap |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| First launch after install | 1,464 ms | 8.3 ms | 8.3 ms | 8.3 ms | 8.3 ms (after frame 1) | 0 of 240 | 0.54–0.58 ms | 2.1–2.7 MB |
| Warm launch #1 | 33.2 ms | 8.3 ms | 8.3 ms | 8.3 ms | 16.7 ms | 1 of 240 | 0.54–0.59 ms | 1.8–2.9 MB |
| Warm launch #2 | 32.7 ms | 8.3 ms | 8.3 ms | 17.4 ms | 29.3 ms (startup window) | — | 0.55 ms | 1.9–2.1 MB |

`CADisplayLink` with `preferredFrameRateRange = (60, 120, 120)` and
`CADisableMinimumFrameDurationOnPhone` delivers steady `8.33 ms` ticks
(120 Hz), and the app spends half a millisecond per frame on CPU. On the cold
launch right after installation, `NewGPUSession` took `8.3 ms` and Metal spent
`1.39 s` compiling the scene's first pipelines; every subsequent launch hits
iPadOS's binary shader cache and presents its first frame in `33 ms`.

## 2. Gaussian splats (`examples/splats -bench`)

Synthetic clouds of 100 thousand, 500 thousand, 1 million and 2 million
half-transparent Gaussians with no splat budget, flying the 40-second camera
path:

| Splats | Native scale 1 (`2752×2064`) | Native scale 0.75 (`2064×1548`) | Native scale 0.5 (`1376×1032`) | Safari scale 1 (`2752×1892`) | Native median / p95 (scale 1) | Native CPU / frame | Cloud build + cluster |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 100 thousand | **120.0** | **120.0** | **120.0** | 60 | 8.3 / 8.3 ms | 0.64 ms | 26 ms |
| 500 thousand | **64.0** | **83.2** | **97.1** | 60 | 16.7 / 21.5 ms | 0.51 ms | 153 ms |
| 1 million | **39.1** | **33.7** | **39.6** | 43 | 25.0 / 29.6 ms | 0.52 ms | 254 ms |
| 2 million | **15.6** | **19.5** | **22.9** | 23 | 66.6 / 75.0 ms | 0.58 ms | 556 ms |

- **100k and 500k splats exceed Safari's 60 Hz cap:** 100 thousand splats hold
  a locked 120 fps at every render scale (`0` missed frames), and 500 thousand
  reach 64 fps at full resolution, 83 fps at `0.75`, and 97 fps at `0.5`.
- **Making and clustering clouds is 5–10× faster:** 2 million splats build and
  cluster in `0.56 s` natively against `3.0–5.8 s` in Safari WebAssembly.
- **At 1M and 2M unbudgeted splats, both builds are purely GPU-bound:** native
  CPU work is `0.52–0.58 ms` per frame (`0.002 ms` in `Scene.Frame`, the rest
  in `GPUSession.Encode`). Native draws 9% more pixels (`2752×2064` vs
  `2752×1892`), swings through the nearer half of the 40-second camera path on
  the `0.75` step at 1M, and compiles `sort.wgsl` and `splat_resolve.wgsl`
  through `gogpu/naga`'s bounds-checked MSL output rather than WebKit's Tint
  translator, which accounts for `39` vs `43` fps at 1M and `15.6` vs `23` fps
  at 2M.

## 3. Many batches: 450 textured meshes, 630,000 triangles

`examples/splats -batches 450 -bench` builds 450 unshared `26×29` heightfield
meshes (`1,400` triangles each, `630,000` in all), each with its own mipmapped
RGBA texture and material so `GPUSession` records 450 separate bind-group and
draw batches per frame while the camera flies around the grid:

| Build & scale | Target | FPS | Median / p95 / worst | `Scene.Frame` CPU | `GPUSession.Encode` CPU | Total app CPU / frame | Footprint |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **Native, scale 1** | `2752×2064` | **119.7** | 8.33 / 8.33 / 22.0 ms | **0.08 ms** | **4.17 ms** | **4.25 ms** | 630 MiB |
| **Native, scale 0.75** | `2064×1548` | **120.0** | 8.33 / 8.33 / 8.37 ms | **0.09 ms** | **4.23 ms** | **4.32 ms** | 572 MiB |
| **Native, scale 0.5** | `1376×1032` | **120.0** | 8.33 / 8.33 / 8.33 ms | **0.10 ms** | **4.39 ms** | **4.48 ms** | 532 MiB |
| **Safari (`js/wasm`), scale 1 & 0.5** | `2752×1892` / `1376×946` | **~38** | ~26 ms steady | — | — | **~26 ms** | — |

- In WebAssembly, recording 450 draw batches crosses `syscall/js` thousands of
  times per frame on a single thread and costs a steady **26 ms** regardless of
  pixel count.
- Natively on the M5, `Scene.Frame` walks all 450 nodes in **0.08–0.10 ms** and
  `GPUSession.Encode` records all 450 Metal draw batches in **4.17–4.39 ms**
  (**6.1× faster**), comfortably inside the `8.33 ms` 120 Hz budget at full
  `2752×2064` resolution. Building all 450 meshes and mipmapped textures at
  startup took `30.2 ms`.

## 4. Loading on another goroutine while frames draw

Because `GOOS=ios` runs on real OS threads across the M5's CPU cores while all
`host.App` callbacks stay on one goroutine, background goroutines can decode
files, build meshes, and cluster splats in parallel with 120 Hz rendering. Two
workloads were measured while flying over the 450-batch, 630,000-triangle scene
at full `2752×2064` resolution (`-batches 450 -bgload`):

| Background workload while drawing 450 batches | Loads completed (8 s) | Work per load (worker goroutine) | Render FPS | Median / p95 / worst frame | Missed slots |
| --- | --- | --- | --- | --- | --- |
| **Heavy CPU decode/cluster** (500k-splat `GaussianModel` clustering + 4 new `64×64`-textured tiles swapped into `Scene` per load) | 69 | **114.6 ms** CPU | **120.0** | **8.33 / 8.33 / 8.37 ms** | **0 of 720** |
| **Unthrottled GPU upload flood** (24 new `64×64`-textured tiles = 33,600 tris swapped into `Scene` every ~12 ms) | 634 (15,216 tiles) | 0.80 ms CPU (+ ~3.0 ms upload in `Encode`) | **80.1** | **8.80 / 17.19 / 17.54 ms** | — |
| **Safari (`js/wasm`) tile decode on its single thread** | — | 130–210 ms | stalls | **130–210 ms pauses** | 8–13 slots per tile |

- Under realistic heavy background decoding (`115 ms` of CPU and heap allocation
  per job running back-to-back on another core, swapping 4 new textured meshes
  into the scene ~8.6 times a second), **not a single 120 Hz frame was missed**
  (`720` frames in `6.000 s`, worst interval `8.37 ms`).
- Even when flooding `Scene` with 24 brand-new textured meshes on almost every
  rendered frame (`1,900` new meshes and mipmapped textures uploaded per
  second), the worst frame interval was `17.54 ms` (one extra 120 Hz slot while
  `Encode` uploaded `3.0 ms` of new buffers and textures).

## 5. Memory at 2 million splats, and whether it falls on release

`examples/splats -memcheck` measures Go heap and Mach `phys_footprint` across
four stages at `2752×2064`:

| Stage | Frame | Go `HeapAlloc` | Go `HeapSys` | Process `phys_footprint` |
| --- | --- | --- | --- | --- |
| 1. `empty` — `GPUSession` + `2752×2064` swapchain/MSAA targets | 60 | 1.32 MiB | 10.72 MiB | **234.3 MiB** |
| 2. `loaded2M` — 2,000,000 synthetic splats uploaded, sorted & drawn | 240 | 224.21 MiB | 574.72 MiB | **1,262.5 MiB** |
| 3. `releasedScene` — cloud removed (`Scene.Remove`), `GC` + `FreeOSMemory`, 120 empty frames drawn | 360 | 1.47 MiB | 574.72 MiB | **613.6 MiB** (−648.8 MiB) |
| 4. `resetSession` — `GPUSession` closed and reopened (frees radix-sort scratch buffers) | 420 | 1.39 MiB | 574.72 MiB | **522.2 MiB** (−740.3 MiB) |

- At 2 million splats, total physical footprint across Go and Metal is
  **1.23 GiB** (`1,262.5 MiB`), well below iPadOS's per-app Jetsam limit on M5
  iPad Pro, and native Metal grants **8 GiB** single-buffer and storage-binding
  limits.
- Removing the cloud from `Scene` and rendering subsequent frames (`Host`
  calling `Device.Poll(PollPoll)` each frame) immediately drops `HeapAlloc`
  from `224.2 MiB` to `1.5 MiB` and reclaims **648.8 MiB** of `phys_footprint`.
  Closing and reopening `GPUSession` releases the GPU radix sorter's reusable
  scratch buffers as well, reclaiming **740.3 MiB** in all (the remaining delta
  above cold startup is Metal/IOKit and allocator page caching). WebAssembly
  linear memory, by contrast, cannot shrink once grown.

## 6. Time from launch to first frame

Measured from Swift static initialization (`processStartTime = CACurrentMediaTime()`)
to completion of the first `NT3DHostFrame` submission and `Present`:

| App & scenario | Launch to first frame | Notes |
| --- | --- | --- |
| `examples/canvas`, first launch after install (cold) | **1,463.8 ms** | `8.3 ms` `NewGPUSession` + `1,392 ms` initial Metal pipeline compilation |
| `examples/canvas`, warm launches | **33.2 ms**, **32.7 ms** | Binary Metal pipeline cache warm |
| `examples/splats` (empty start, warm) | **19.2 ms** | Immediate first clear/resolve frame |
| `examples/splats` (100k synthetic splats built before `Run`, warm) | **41.7 ms** | Includes `26.2 ms` building and clustering 100k splats |
| `examples/splats` (450 textured meshes built before `Run`, cold install) | **4,333.0 ms** | First install; compiles textured mesh & resolve pipelines |
| `examples/splats` (450 textured meshes built before `Run`, warm) | **125.0 ms**, **132.1 ms** | Includes `30–32 ms` building 450 meshes + uploading 450 buffers & mipmapped textures on frame 1 |

## 7. App size

`Release-iphoneos` (`arm64`) `.app` bundles and Deflate-9 `.ipa` archives
beside `GOOS=js GOARCH=wasm` builds from the same source:

| App | `.app` bundle | `.ipa` (zipped) | Mach-O `__text` (code) | `js/wasm` raw | `js/wasm` gzip |
| --- | --- | --- | --- | --- | --- |
| `examples/canvas` | **10.58 MB** (10.09 MiB) | **3.78 MB** (3.61 MiB) | 4.03 MB | 7.85 MB | 2.12 MB |
| `examples/splats` | **12.14 MB** (11.58 MiB) | **4.42 MB** (4.22 MiB) | 4.71 MB | 10.60 MB | 2.87 MB |

Mach-O layout of `NT3DSplats` (`12.12 MB` executable; the Swift shell and
`Info.plist` add `22 KB`): `4.71 MB` `__text` (ARM64 code), `3.82 MB`
`__gopclntab`, `1.61 MB` `__LINKEDIT`, `1.23 MB` `__go_type`, and `0.58 MB`
read-only data (WGSL shader sources included). Stripping symbol/DWARF tables or
linking `-ldflags="-s -w"` trims `__LINKEDIT` further if distribution size
matters.

Code in `NT3DSplats` by package (`go tool nm -size`):

| Package | ARM64 code | Share of code |
| --- | --- | --- |
| `gogpu/naga` (WGSL → MSL compiler) | 1.27 MB | 26.8% |
| `gogpu/wgpu` (Metal HAL + core) | 0.85 MB | 17.9% |
| Go `runtime` | 0.50 MB | 10.6% |
| `nt3d` (the engine) | 0.46 MB | 9.7% |
| `nt3d/mesh` (PLY, OBJ, STL, 3MF, SOG, SPZ) | 0.16 MB | 3.3% |
| `encoding/json` | 0.20 MB | 4.2% |
| `slices` | 0.11 MB | 2.4% |
| `klauspost/compress` (SPZ zstd) | 0.09 MB | 2.0% |
| `reflect` | 0.09 MB | 2.0% |
| `x/image` (SOG WebP) | 0.05 MB | 1.1% |

Compared with `js/wasm` (where the browser supplies WebGPU and its shader
compiler), the native binary carries `gogpu/naga` and `gogpu/wgpu`'s Metal
backend (`2.12 MB` of ARM64 code together), while ARM64 machine code for Go's
runtime and `nt3d` itself is less than half the size of their WebAssembly
equivalents (`0.96 MB` vs `2.32 MB`).
