# What a frame costs with thousands of scene nodes

Measured on 2026-12-03 across a streaming city workload of **4,081 scene nodes**
(`frame_cost_bench_test.go`, `frame_cost_gpu_test.go`, and `examples/splats
-city` / `?city&bench`), natively on an Apple M5 Max (`1280×720`, Metal via
`gogpu/wgpu` v0.35.6) and in headless Chrome WebGPU (`GOOS=js GOARCH=wasm`,
`960×640`, ANGLE Metal).

## Workload shape

- **4,081 geometry nodes** under 20 district parent groups (`20 × 204` building
  meshes of `1,922` indexed normal-mapped triangles each, plus 1 central ground
  slab; `7.84M` total scene triangles, `160` base-color textures + `160` normal
  maps, mixing `44%` per-node `SetNodeGeometry` meshes and `56%`
  `SharedGeometry` meshes with per-node `SetNodeTexture` overrides).
- **~5–10% of nodes in view at once:** ~205–409 nodes (~150–300 textured +
  normal-mapped GPU batches), with half of the surrounding districts hidden via
  `SetVisible(district, false)` and half outside the camera frustum.
- **Preloaded hidden district:** 204 nodes held hidden in front of the camera
  and revealed mid-flight with `SetVisible(preload, true)` to measure
  first-shown frame cost.
- **Sky:** `2048×1024` equirectangular `NewEnvironment` panorama with
  `EnvironmentBackgroundOnly: true`.
- **Tangent benchmark:** 4 indexed normal-mapped tiles totaling **1,002,496
  triangles** (`531,080` vertices per pair with UV seam splits every 16
  columns), calling `GenerateTangents`.

## Summary: before vs after

### 1. Browser WebGPU (`GOOS=js GOARCH=wasm`, headless Chrome, `?city&bench`)

| Metric | Before (`Scene.Frame` + eager `Encode`) | After (`FrameInto` + `Upload` + `SetReleaseCPU`) | Change |
| --- | --- | --- | --- |
| First frame (`firstFrameMs`, `2048×1024` sky + visible district) | `4,884.4 ms` | **`395.9 ms`** | **12.3× faster** |
| Steady `Scene.Frame` / `FrameInto` CPU | `2.25 ms` | **`0.65 ms`** | **3.5× faster** |
| Steady `GPUSession.Encode` CPU | `11.65 ms` | **`3.15 ms`** | **3.7× faster** |
| **Total engine CPU / frame (`Frame` + `Encode`)** | **`13.90 ms`** | **`3.80 ms`** | **3.7× faster (< 5 ms)** |
| First-shown frame (`SetVisible(true)` on 204-node district) | `20.60 ms` | **`5.80 ms`** | **3.6× faster (no upload stall)** |
| Worst frame interval during run | `49.90 ms` | **`33.50 ms`** (30 Hz headless rAF; `0.2 ms` over median) | **No hitch** |
| Live Go heap (`HeapAlloc`) | `394.9 MB` | **`136.5 MB`** (`53.4 MB` CPU copies released) | **2.9× smaller** |
| **WebAssembly linear memory (`wasm.MemoryBytes`)** | **`1,955.5 MB` (`~1.96 GB`)** | **`403.8 MB` (`~0.40 GB`)** | **4.8× smaller (−1.55 GB)** |

### 2. Native GPU (`Apple M5 Max`, `1280×720`, `TestGPUCityFrameCost*`)

| Metric | Before | After | Change |
| --- | --- | --- | --- |
| First frame (`2048×1024` `EnvironmentBackgroundOnly` + visible district) | `2,589.7 ms` | **`306.6 ms`** | **8.4× faster** |
| Steady `Frame` / `FrameInto` CPU | `1.02 ms` | **`0.535 ms`** | **1.9× faster** |
| Steady `GPUSession.Encode` CPU | `7.98 ms` (`tex=1.77`, `geom=1.03`, `plan=0.44`, `passes=3.68`, `val=1.06`) | **`3.409 ms`** (`tex=0.095`, `geom=0.216`, `plan=0.005`, `passes=3.017`) | **2.3× faster** |
| **Total engine CPU / frame** | **`9.00 ms`** | **`3.944 ms`** | **2.3× faster (< 5 ms)** |
| 90%-hidden scene `Frame` / `FrameInto` CPU | `0.95 ms` | **`0.088 ms`** | **10.8× faster** |
| 90%-hidden `GPUSession.Encode` CPU | `7.32 ms` | **`3.600 ms`** | **2.0× faster** |
| First-shown frame (`SetVisible(true)` on 204 preloaded nodes, doubling drawn batches) | `13.02 ms` (`Encode=11.56 ms`) | **`7.00 ms`** (`Encode=5.90 ms`) | **Zero upload stall** |
| GPU geometry buffers resident (`gpuBuffers`) | `1,009.3 MB` | **`180.5 MB`** | **5.6× smaller** |
| Live Go heap (`HeapAlloc` after GC) | `628.7 MB` (`HeapSys=1,283.0 MB`) | **`181.8 MB`** (`222.2 MB` CPU copies released; `HeapSys=775.0 MB`) | **3.5× smaller** |

*(Note on native `allocs/frame`: on macOS Metal, `gogpu/wgpu` v0.35.6's pure-Go Objective-C `objc_msgSend` FFI allocates argument descriptors per Metal command call inside `passes`; `nt3d`'s own frame-building and GPU preparation allocate 1 slice of 64 B per frame, as shown in the pure-Go benchmarks below and in the browser `js/wasm` heap stability above.)*

### 3. Pure-Go CPU & allocation benchmarks (`go test -bench`)

| Benchmark | Before | After | Change |
| --- | --- | --- | --- |
| `Scene.Frame` vs `Scene.FrameInto` (pruned, 4,081 nodes) | `0.90–1.04 ms/op`, `3,769,688 B/op`, `7 allocs/op` | **`0.425 ms/op`**, **`64 B/op`**, **`1 alloc/op`** | **2.4× faster, 58,901× less memory/frame** |
| 90%-hidden scene (`18 / 20` districts hidden) | `0.83–0.88 ms/op`, `3,769,664 B/op`, `7 allocs/op` | **`0.044 ms/op` (`44.1 µs`)**, **`64 B/op`**, **`1 alloc/op`** | **20× faster** |
| `GenerateTangents` across `1,002,496` triangles (with UV seams) | `989.1 ms/op`, `1,174,018,176 B/op` (`1,120 MiB`), `6,609,399 allocs/op` | **`187.2 ms/op`**, **`328,269,994 B/op` (`313 MiB`)**, **`77 allocs/op`** | **5.3× faster, 3.6× less RAM, 85,836× fewer allocs** |

## What changed

1. **Cached subtree transforms, hidden-subtree pruning, `Scene.FrameInto`, and `Frame.DrawOrder`:**
   - `Scene` caches world-space `Mat4` transforms per node (invalidated down a subtree only on `SetTransform`, `SetNodeOrigin`, or `Reparent`) and caches the ordered list of visible geometry nodes (skipping entire `SetVisible(id, false)` subtrees in one check).
   - `Scene.FrameInto(dst, camera, w, h, FrameOptions{SkipHidden, SkipCulled})` and `StillFrameInto` reuse the caller's `[]Draw` slice and selectively omit hidden subtrees and/or frustum-culled nodes without changing `Scene.Frame`.
   - `Frame.DrawOrder []int32` lets callers specify a custom draw permutation without moving 912-byte `Draw` structs.
2. **Drawn-only GPU preparation, scene-lifetime GPU residency, and `GPUSession.Upload`:**
   - `GPUSession.Encode` validates and prepares only active draws, reusing scratch slices and inline `<= 128 B` group keys instead of per-frame maps over all `f.Draws`.
   - Uploaded scene geometries and textures stay resident across `SetVisible(false)` and frustum culling, retiring only when removed or replaced on the `Scene`.
   - `Scene.UploadFrame` and `GPUSession.Upload(f, budgetBytes)` stage GPU buffers, textures, material bind groups, and per-group instance sets ahead of time—all at once or within a per-frame byte budget—eliminating first-shown upload stalls when hidden districts turn visible mid-flight.
3. **Lazy environment specular prefiltering (`EnvironmentBackgroundOnly` & `Environment.Prefilter`):**
   - `NewEnvironment` and `NewHDREnvironment` compute only the base panorama and 9-term diffuse SH up front, deferring the 6-level GGX specular convolution until a frame actually samples environment reflections (`!EnvironmentBackgroundOnly` or a `ReflectionProbe`), or when `env.Prefilter()` is called ahead of time.
4. **Flat open-addressed MikkTSpace tangent generation (`tangents.go`):**
   - Replaced float-keyed vertex welding maps, slice-valued edge maps, and per-group slice allocations with flat open-addressed hash tables, linked index chains, and in-place DFS group accumulation; `vertexTangents` welds `V` unique vertices rather than `3F` corners.
5. **Opt-in CPU copy release on `GPUSession` (`SetReleaseCPU` & `ReleasedCPUBytes`):**
   - `session.SetReleaseCPU(true)` frees scene-owned CPU vertex/index/attribute slices and texture pixel/mip chains once GPU upload succeeds, shared across `session.NewView()` views, with `Geometry.KeepCPU` and `Texture.SetKeepCPU` opt-outs and node-naming `*CPUReleasedError` (`errors.Is(err, ErrCPUReleased)`) errors whenever released CPU data is requested later.

## Streaming, dynamic updates, and platform runtime notes

Follow-up measurements on dynamic streaming workloads (repeated district swaps, live texture updates, HUD telemetry, and iOS/browser runs) added draw-reusing and zero-allocation paths and identified three runtime behaviors worth knowing when tuning an application:

1. **Draw-reusing `FrameInto` and zero-allocation `UploadFrameInto`, `StatsInto`, and `Texture.Update`:**
   - `Scene.FrameInto` reuses the caller's `[]Draw` slice and scene-owned iterative light-node traversal scratch while returning detached `Lighting.Lights` and `ReflectionProbes` slices so each `Frame` remains an isolated snapshot (`0 allocs/op` when unlit without reflection probes, and one small slice copy each when lights or probes are active — `64 B/op, 1 alloc/op` in the lit benchmark above), while `Scene.GeometryCount()` (`O(1)`) and `Frame.Omitted()` report total and pruned (`SkipHidden`, `SkipCulled`) node counts without scanning the scene.
   - `UploadScratch` (`Scene.UploadFrameInto`, `Scene.UploadFrameWith(scratch, UploadOptions{Roots, Cameras, Cull, Width, Height})`) reuses draw and LOD staging slices across streaming ticks and optionally restricts LOD staging to camera poses along a path, and `GPUSession.UploadRemaining(f)` + `GPUSession.UploadStats()` report remaining work and cumulative upload counts (`UploadBytes`, `UploadGeometries`, `UploadTextures`, `EncodeBytes`, `EncodeGeometries`, `EncodeTextures`, `DeferredGPUTextures`, `UploadDuration`, `SkippedReleasedCPU`).
   - `StatsScratch` (`Frame.StatsInto`, `Frame.SplatSelectionInto`) and `GPUSession.LastFrameStats()` compute drawn batch, triangle, and budgeted splat counts in `0 allocs/op`.
   - `NewTexture`, `NewNormalMap`, and `NewORMMap` build CPU mip chains transiently during GPU upload instead of retaining `1.33×` mip slices on `Texture` when software rendering never samples it. `TextureOptions{NoMipmaps, GPUMipmaps, KeepCPU}` (`NewTextureWithOptions`, `NewNormalMapWithOptions`, `NewORMMapWithOptions`) and `Texture.Update(img)` update GPU textures in place without recreating `*wgpu.Texture` handles or material bind groups (`0 allocs/op` for `*image.RGBA` and `*image.NRGBA` when `NoMipmaps` or `GPUMipmaps` is set).
   - Replacing per-node or shared geometries and textures repeatedly (`SetNodeGeometry`, `SetNodeShared`, `SetNodeTexture`, `Remove`) updates CPU-store slots in place and reuses per-session upload scratch buffers so Go heap usage stays flat across thousands of streaming swaps.

2. **First frames after `GPUSession.Upload` (pair `Upload` with `Warm`):**
   - `GPUSession.Upload` stages vertex/index buffers, textures, material bind groups, and per-group instance sets, but deliberately does **not** compile render pipelines (`render_pipelines.go` builds pipelines lazily on first draw so scenes never compile unused shader variants).
   - Without pipeline warmup, the first visible frame that introduces a new shading path (PBR, normal maps, cutouts, transparent meshes, outlines, post-processing) still pays `34–55 ms` natively (and longer in browsers) to compile those pipelines. Behind a loading screen, pair `GPUSession.Upload` with `GPUSession.Warm` on a small (`16×16`) frame carrying the target `Format`, `Look`, and representative material features so both GPU assets and render pipelines are ready before the first presented frame.

3. **Browser `Queue.WriteBuffer` JS wrapper churn (`gogpu/wgpu` `js/wasm`):**
   - In `GOOS=js GOARCH=wasm` builds on `gogpu/wgpu` v0.35.6, `internal/browser/queue.go` allocates a fresh JS `Uint8Array` and copies into it on every `Queue.WriteBuffer` call, holding each JS wrapper in `syscall/js`'s `go._values` table until Go's garbage collector runs finalizers. For workloads issuing hundreds of dynamic buffer writes per second (for example `90 KB × 220 writes/s ≈ 20 MB/s`), JS heap wrappers grow between Go GC cycles and Sawtooth back down on GC. Coalescing dynamic updates or skipping unchanged uploads keeps `WriteBuffer` frequency low until `wgpu` reuses a scratch `Uint8Array`.

4. **iOS / Metal `Queue.Present` command-buffer retain (`gogpu/wgpu` `hal/metal`):**
   - `nt3d/host` on iOS polls and frees every frame's `wgpu.CommandBuffer` in `reclaim` (`h.inFlight` stays bounded to 1–2 frames in flight). Profiling idle presentation showed `gogpu/wgpu`'s Metal `Queue.Present` (`internal/hal/metal/queue.go`) calling `newBudgetedCommandBuffer` (which retains an `MTLCommandBuffer`) and committing without a matching Objective-C `Release` (unlike `writeBufferStaged` and `WriteTexture`), retaining one lightweight `MTLCommandBuffer` shell per `Present` until fixed upstream. On iOS/iPadOS, calling `Frame.SkipPresent()` when the camera and scene are completely idle discards the `CAMetalLayer` drawable without calling `Submit` or `Present`.
