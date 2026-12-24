---
title: "Development"
weight: 110
---

# Development

## Setting up

nt3d's dependencies, ntcanvas, ntgpuimage, and ntpicture among them, all come through Go modules:

```sh
git clone https://github.com/NimbleTerminal/nt3d
cd nt3d
task ci
```

The TinyGo builds, and the TinyGo half of `task ci` and `task bench`, need a TinyGo release of 0.45.0 or newer (`TINYGO_MIN` in `Taskfile.yml`). Without `tinygo` they are skipped; an older release or a development build fails them, as does `task tinygo-version`.

To change ntpicture alongside nt3d, clone it beside nt3d and run `task workspace`, which copies `go.work.example` to `go.work` (git ignores it) so the build uses your checkout instead of the published module.

The library (`nimbleterminal.dev/nt3d`) is one module, `host/` (`nimbleterminal.dev/nt3d/host`) is a standalone window/browser/iOS host module that does not import the engine, and `examples/demos` and the GPU host examples (`examples/canvas`, `examples/globe`, `examples/splats`, `examples/gpuboxes`, `examples/shaders`, `examples/video`, `examples/gogpu`) are separate modules so browser and windowing dependencies never become requirements of the library.

## Tasks

| Task | Does |
| --- | --- |
| `task ci` | format check, race tests (one of which touches a page of the gallery in a headless Chrome as a phone does, and five of which load `examples/canvas`, `examples/globe`, `examples/splats`, `examples/shaders`, and `examples/video` in one and hold that they draw—including TinyGo `-gc=boehm` builds for `canvas` and `globe` when `tinygo` is installed, every gallery demo's shaders in `shaders`, and a video element in `video`; they are skipped where there is no Chrome with WebGPU, and fail there with `NT3D_BROWSER_TEST=required`), vet (which also type-checks the GPU tests across native and `js/wasm`), native builds, the WebAssembly gallery build, `check-ios` (when Xcode is installed), and `check-tinygo` (when `tinygo` is installed) |
| `task ci-tinygo` | the TinyGo half of `task ci` alone, as CI runs it in a job of its own: `check-tinygo` and the TinyGo browser tests; fails without `tinygo` |
| `task test-gpu` | the GPU tests across `.`, `./clod`, `./globe`, `examples/demos`, and `examples/gpuboxes`, which need a real WebGPU adapter and fail without one |
| `task fuzz-smoke` | run all 50 fuzz targets across the library, `host`, and `examples/globe` briefly on one CPU |
| `task bench` | run the benchmarks under Go natively, Go's WebAssembly under Node and wasmtime, and TinyGo's under both, and compare them with `benchstat` (see [Benchmarks](#benchmarks)) |
| `task build-web`, `task serve` | build the browser gallery into `dist/web`, and serve it at http://localhost:8768 (`task build-web-tinygo` and `task serve DIR=dist/web-tiny` build and serve it with TinyGo `-gc=boehm`) |
| `task build-tinygo` | build the browser gallery (`dist/web-tiny`) and every browser host example (`dist/*-tiny`) for WebAssembly with TinyGo (`-target wasm -no-debug -gc=boehm`) |
| `task build-canvas-web`, `task serve-tls` | build the smallest windowed example for the browser (`task build-canvas-tinygo` with TinyGo), and serve it over HTTPS to a phone (see [On a phone](#on-a-phone)) |
| `task build-canvas-ios`, `task build-globe-ios`, `task build-splats-ios` | build `examples/canvas`, `examples/globe`, or `examples/splats` as an iOS/iPadOS `.app` bundle (`iphonesimulator`, `iphoneos`, or signed `device`; see [Native iOS and iPadOS](#native-ios-and-ipados)) |
| `task globe`, `task build-globe-web` | fly a continuous orbit-to-ground path over a tiled WGS84 Earth (`nt3d/globe`), in a window and built for a browser (see [The globe](../globe/)) |
| `task gpuboxes`, `task build-gpuboxes-web` | draw compute-animated GPU boxes and an external compute texture with non-blocking GPU picking, in a window and built for a browser (see [Host GPU data](../host-gpu/)) |
| `task splats`, `task build-splats-web` | fly around a cloud of Gaussian splats and show what it costs, in a window and built for the browser (see [Measuring a device](#measuring-a-device)) |
| `task shaders`, `task build-shaders-web` | draw every gallery demo in every variant and list the shaders and pipelines the compiler refused, in a window and built for a browser (see [Every shader through a browser's compiler](#every-shader-through-a-browsers-compiler)) |
| `task video`, `task build-video-web` | draw a moving picture on a screen in a scene: a video element's frames in a page, the camera's with `?camera` (see [A video](../host-gpu/#a-video)) |
| `task terrain`, `task fur`, … | run a [demo](../demos/) |
| `task gogpu` | run the native desktop WebGPU window viewer (`examples/gogpu`) |
| `task models-generate` | regenerate the sample models the models demo embeds |
| `task tapes` | record the demos' GIFs and the gallery's posters |
| `task docs:hugo:serve` | serve this guide while editing it |

GPU tests check, among other things, that changing one node uploads only that node, that buffers survive other nodes coming and going, and that old frames replay to identical pixels. The GPU path is tested on Metal, in Chrome WebGPU, and on NVIDIA Vulkan under the Khronos validation layer. CI compiles the WebAssembly build.

## On a phone

A phone offers a page WebGPU only over HTTPS, and has no console to read when something fails. `examples/canvas` is the smallest app on the host module (`nimbleterminal.dev/nt3d/host`): a torus and a ball drawn by a `GPUSession` into the target the host hands it each frame, where a drag turns the camera, a pinch moves it, and a long press switches between every pixel and half of them each way. Its page shows what it observes over the canvas and posts it back to the server:

```sh
task build-canvas-web                         # dist/canvas: app.wasm and its page
task serve-tls CERT=cert.pem KEY=key.pem      # https://<this machine>:8443/
```

`serve-tls` needs a certificate and key the phone trusts, for the name or address the phone will open; it prints the addresses it answers at. Open one on the phone. The page sends a report once the first frame is drawn, again after ten and sixty seconds, whenever something fails, and when **Send report** is pressed. Each report is appended to `dist/reports.jsonl` as one line of JSON: the adapter's limits and features, the limits of the device the app was given, the size and load time of the WebAssembly, the time to the first frame, frame rates and frame times, whether the picture is blank, the pointer events that reached the canvas, and every error, including shader messages and a lost device.

The page also records what the browser does of its own accord with touches (page zoom, its own pinch gestures, scrolling, menus, selections), and sends a last report as it is left, since a reload or a swipe back takes the page and its counts with it. It refuses each touch where it starts, which is what keeps Safari's magnifier and its swipe back away; the pointer events still arrive. Three switches in the address change a load:

| Address | Does |
| --- | --- |
| `?cold` | makes every shader new to the browser, so the load compiles its pipelines as a first visit does (a browser keeps what it compiled, and Safari keeps it through clearing history) |
| `?cold&trace` | also asks for each pipeline a second time, asynchronously, and records when it is ready; Chrome readies them one by one, Safari all at once, later |
| `?bare` | leaves touches to the browser, to see what it does with them |

`task build-canvas-tinygo` builds the same with TinyGo and its Boehm collector (`-target wasm -no-debug -gc=boehm`) into `dist/canvas-tiny`, a binary well under half the size; it needs `tinygo` installed. Serve it with `task serve-tls DIR=dist/canvas-tiny`. Every browser host example and the gallery have matching `-gc=boehm` TinyGo tasks (`build-globe-tinygo`, `build-splats-tinygo`, `build-gpuboxes-tinygo`, `build-shaders-tinygo`, `build-video-tinygo`, `build-wasm-tinygo` / `build-web-tinygo`, and `build-tinygo` for all of them). Where `tinygo` is installed, `task ci` builds every browser host example and a gallery demo with it (`task check-tinygo`), and the canvas and globe browser tests also load their TinyGo builds in a headless Chrome; both are skipped where there is no `tinygo`, as `check-ios` is without Xcode.

What the first runs on an iPhone and an iPad found is in `docs/performance/phone-canvas.md`.

### Measuring a device

`examples/splats` is the app to measure a device with: it flies a camera on a looping path (`nt3d/cam`) around a cloud of Gaussian splats, on the host, and shows what that costs. A drag turns the camera about the cloud, a pinch moves it nearer or farther, a tap picks the splat under it, and a long press opens a panel with the render scale, the splat budget and the size of a synthetic cloud.

```sh
task build-splats-web                         # dist/splats: app.wasm and its page
task serve-tls CERT=cert.pem KEY=key.pem DIR=dist/splats
```

Over the canvas the page shows frames a second, the host's frame times (median, 95th percentile, worst, and missed display slots), the canvas size and render scale, splats loaded and drawn, the WebAssembly memory size, and the time from the page starting to load to its first frame. It posts all of it with the adapter's limits as the canvas page does, and when **Send results** is pressed. The page's address chooses what it draws:

| Address | Does |
| --- | --- |
| (nothing) | draws the small cloud bundled with the app |
| `?splat=URL` | draws a cloud file: a Gaussian PLY, a compressed PLY, an SPZ or a SOG; `&up=y` for a file whose up axis is Y |
| `?n=500000` | draws a synthetic cloud of that many splats, the same cloud each time, with no file to fetch |
| `&scale=0.5`, `&budget=250000` | start at that render scale, and draw at most that many splats |
| `?bench` | measures synthetic clouds of 100 thousand, 500 thousand, 1 million and 2 million splats at render scales 1, 0.75 and 0.5, eight seconds each, reporting after every step |
| `?batches` (`-batches 450`) | draws 450 unshared textured mesh batches (630,000 triangles), splitting CPU cost between `Scene.Frame` and `GPUSession.Encode`; combine with `-bgload` to stream new batches on a background goroutine, or `-memcheck` to measure footprint before, during, and after 2 million splats |
| `?grow` | measures a cloud of 500 thousand splats and then ever larger ones, by 500 thousand, until the browser ends the page; the last report says what the device held |
| `&cold` | makes every shader new to the browser, as on the canvas page |
| `?duration=300` (`-duration 5m`) | flies for that long and reports frames a second, frame times, waits of 100 ms or more after the first two seconds, the app's own work, and memory for each half minute (`flightBucket`, then `flightSummary`); `-exit` stops the app at the end |
| `?sh=3`, `&palette` (`-sh 3 -palette`) | gives a synthetic cloud spherical harmonics of degree 1 to 3, and with `palette` shares them through a palette, as a captured cloud has them |

The page has a web app manifest and the tags that let it be added to a home screen, where it runs without the browser's toolbars; it has no service worker, so it is fetched each time. `task splats -- -n 500000` runs the same app in a window, taking the same settings as flags (`-splat file`, `-budget`, `-bench`); a window has no panel, so there a long press steps the splat budget, and the readout is the window's title. Natively on iOS, a relative `-splat` name is also looked for in the app's bundled resources (`build.sh --resources DIR`).

`task build-splats-tinygo` builds it with TinyGo into `dist/splats-tiny`, at about a third of the size (it needs `tinygo` installed; `task ci` builds it when it is).

What an iPhone made of it, frame rates from 100 thousand to 2 million splats and how many it holds, is in `docs/performance/phone-splats.md`, with what its binary is made of and what makes it smaller.

### Native iOS and iPadOS

Any Go `main` package written against `nimbleterminal.dev/nt3d/host` builds as a native iOS or iPadOS app without source changes through `host/ios/build.sh`, which compiles Go as a `c-archive` static library (`GOOS=ios GOARCH=arm64 CGO_ENABLED=1`) and wraps it in a minimal Swift `CAMetalLayer` shell:

```sh
# Simulator (needs Xcode; no signing team required)
task build-canvas-ios
python3 host/ios/sim.py --app bin/ios/canvas/iphonesimulator/NT3DCanvas.app

# Paired physical iPad or iPhone (Developer Mode enabled on the device)
# Put DEVELOPMENT_TEAM = <TEAM_ID> in git-ignored Signing.local.xcconfig
# (in the app package directory, <pkg>/ios/, host/ios/, or the working directory)
task build-canvas-ios -- device
python3 host/ios/device.py --app bin/ios/canvas/device/NT3DCanvas.app --console
```

`host/ios/build.sh` also accepts options for larger apps with bundled data, build tags, or native bridges — all applied before Xcode signs the `.app` so no second signing pass is needed:

| Flag | Repeatable | Does |
| --- | --- | --- |
| `--tags LIST` | yes | passes Go build tags (`-tags`) into `prepare.sh` |
| `--goflags FLAGS` | yes | passes extra `go build` flags into `prepare.sh` (quoted multi-token values preserved; `-trimpath` is enabled by default) |
| `--resources DIR` | yes | mirrors `DIR`'s contents into the `.app` bundle before signing (removing deleted resource files on rebuild); read them at runtime with `filepath.Join(nt3dhost.ResourceDir(), ...)` |
| `--plist-key KEY=VALUE` | yes | sets or overrides an `Info.plist` key (e.g. `NSCameraUsageDescription=...`; `true`/`false` become plist booleans) |
| `--link FILE` | yes | links an extra static archive (`.a`) into the executable |
| `--framework NAME` | yes | links an extra Apple system framework (e.g. `AVFoundation`) |
| `--xcconfig FILE` | yes | `#include`s an `.xcconfig` file after `App.xcconfig` and `Signing.local.xcconfig` |
| `--clean` | no | removes the previous `.app` bundle, `DerivedData`, and generated project before building |

Simulator and unsigned `iphoneos` builds ignore `Signing.local.xcconfig`; `device` builds look for it in `<pkg>/`, `<pkg>/ios/`, `host/ios/`, or the working directory (or `--signing FILE`) and explain where to put it when missing. `host/ios/sim.py` also accepts `--no-open` to launch in the background without bringing Simulator or DeviceHub to the foreground, and propagates non-zero app exit codes when run with `--console` and `--env NT3D_IOS_EXIT_ON_STOP=1`.

Passing flags after `--` (for instance `python3 host/ios/device.py --app bin/ios/splats/device/NT3DSplats.app --console -- -bench -exit`) forwards them into Go's `os.Args` after stripping UIKit's launch defaults. With more than one device paired, `device.py --device iPhone` picks a connected one by UDID, name, or model, and refuses a match whose tunnel is down. With no `--device`, a connected phone is chosen over a paired iPad whose tunnel is down; among connected devices an iPad is still preferred. A launch is refused while the device is locked; `--env NT3D_IOS_KEEP_AWAKE=1` keeps the screen from locking while the app runs, for a long measured flight. The iOS host also sends Go's standard `log` package output to Apple's unified log (`os_log`) under the app's bundle identifier (`category == "go"`), so lines from a running app can be followed without `--console`:

```sh
# Paired physical device (from the Mac)
log stream --device --predicate 'subsystem == "dev.nimbleterminal.nt3d.canvas"'

# Simulator (must run inside simctl spawn; `log show` on the Mac alone sees only macOS processes)
xcrun simctl spawn <udid> log stream --predicate 'subsystem == "dev.nimbleterminal.nt3d.canvas"'
```

If an app cannot start before `nt3dhost.Run` (such as missing bundled data), calling `nt3dhost.ShowFailure(msg)` displays `msg` in the on-screen failure banner without opening a Metal device, and if `Run` returns `nt3dhost.ErrDeviceLost` mid-run, releasing GPU state and calling `Run` again opens a new Metal device on the same view. Where Xcode's `iphoneos` SDK is installed, `task ci` also vets `nt3d/host` for `ios/arm64`, builds `examples/canvas` as an iOS `c-archive`, and compiles and links `host/ios/HostApp.swift` against it. Side-by-side native and Safari numbers on an M5 iPad Pro are in `docs/performance/ipad-native.md`.

### Every shader through a browser's compiler

Each browser compiles WGSL with a compiler of its own: Chrome's rejects some shaders the native one accepts, and Safari's is a third. `examples/shaders` draws every demo of the gallery in turn, each plain, multisampled, supersampled and post-processed, then once more after pressing the controls that bring it other shaders (`controls` in `walk.go`: the volume demo's other fields, whose samples take the volume shader's other compilations), on the host, and its page lists what each demo asked for and what the browser said of it: compiler messages with their line, pipelines it would not make, and device errors.

```sh
task build-shaders-web                        # dist/shaders: app.wasm (about 25 MB) and its page
task serve-tls CERT=cert.pem KEY=key.pem DIR=dist/shaders
```

The list is posted when the walk ends, about twenty seconds in desktop Chrome. `?demo=fur,water` draws only those. The host ends an app whose device reports an error, so a demo with a refused shader stops the walk; the page then loads itself again and goes on from the next demo, keeping what it found. A test in `task ci` runs the whole walk in a headless Chrome, so a shader Chrome refuses fails there; `task shaders` does the same in a window, against the native compiler.

What Safari on an iPhone made of them is in `docs/performance/phone-shaders.md`.

`DIR`, `ADDR` and `REPORT` change what is served, where, and the report file. Any page can use the channel: `POST` one JSON value of up to 1 MB to `/report`. The server behind the task is `cmd/nt3d-serve`, which binds `127.0.0.1:8443` and serves plain HTTP when given no `-addr` or certificate (`task serve-tls` passes `-addr :8443` so phones on the local network can reach it). `task canvas` runs the same app in a native window, where the mouse makes the gestures.

## Benchmarks

`task bench` runs the library's benchmarks under five toolchains and writes
what each measured to `dist/bench/TOOLCHAIN.txt`:

| Toolchain | Runs as |
| --- | --- |
| `gc` | `go test`, natively |
| `gc-js` | `GOOS=js GOARCH=wasm go test`, under Node |
| `gc-wasip1` | `GOOS=wasip1 GOARCH=wasm go test`, under wasmtime |
| `tinygo-js` | `tinygo test -target=wasm -gc=boehm`, under Node |
| `tinygo-wasip1` | `tinygo test -target=wasip1 -gc=boehm`, under wasmtime |

A toolchain whose runner is not installed is skipped, and a package one
cannot build or run is noted in `dist/bench/TOOLCHAIN.log` and passed over.
`dist/bench/toolchains.txt` is `benchstat`'s table of them side by side,
native Go the baseline.

What is measured:

- **Decoders**: PLY, STL, OBJ, Gaussian PLY, glTF, SOG and SPZ in
  `nt3d/mesh`, tilesets, subtrees and property tables in `nt3d/tiles3d`, and
  globe tiles. They set the time to a first frame, and are where compilers
  differ most.
- **Every gallery demo** (`BenchmarkDemos` in `examples/demos`): the still
  picture each draws with the software renderer, its scene built outside
  the timer.
- **Scenes at scale** in the root package: frames of a 4,081-node city
  (`BenchmarkCityScene…`), picks and software frames of 64 splat tiles and
  64 meshes, patching a `GaussianCloud`, and animating 1,000 panels' UVs and
  colors.
- **Kernels**: `nt3d/math`, `nt3d/sh`, `nt3d/collide`, `nt3d/aabbtree`,
  `nt3d/clod`, `nt3d/cam`, `MergeGeometry` and `GenerateTangents`.

Narrow a run with `BENCH` (a `-bench` pattern), `PKGS` (packages, or
`MODULE_DIR:package` for another module of the repository) and `TOOLCHAINS`;
`COUNT` (6) and `BENCHTIME` (`1s`) are passed to the test command. To see
what a change did, keep a run and compare a later one with it: `BASE` names
an earlier output directory, and `dist/bench/since-base-TOOLCHAIN.txt` is the
comparison for each toolchain.

```sh
task bench OUT=dist/bench-before
# … change something …
task bench BASE=dist/bench-before PKGS=./mesh TOOLCHAINS="gc tinygo-wasip1"
```

A run worth keeping is recorded in `docs/performance/`, naming the kind of
machine but nothing of the machine itself. A new benchmark keeps its result
in a package variable after its loop, as TinyGo removes work whose result is
unused, builds its input before the timer starts, and is small enough for a
WebAssembly runtime's memory.

## Recording the demos

The gallery's posters are frames of the terminal demos, Kitty graphics and all, recorded by [ntrecord](https://github.com/NimbleTerminal/ntrecord) from the tapes in `tapes/`. `task tapes` records every demo, or `task tapes -- fur forest` just some. Each tape records a GIF to share and a few poster candidates into `dist/tapes/`, and `tapes/finish.sh` copies the first that shows the scene to `web/assets/`, and trims and compresses the GIF. Only the posters are committed. Recording needs ntrecord, ffmpeg, gifsicle, and a GPU.

## This guide

The guide is a [Hugo](https://gohugo.io/) site in `docs/hugo`, using the [hugo-book](https://github.com/alex-shpak/hugo-book) theme as a git submodule. Fetch it once with `git submodule update --init`, then `task docs:hugo:serve` serves the guide with live reload (it needs Hugo extended). `task docs:hugo:build` builds it into `docs/hugo/public`, and `task build-site` builds the gallery with the guide at its `/docs/`, as GitHub Pages serves them (`.github/workflows/pages.yml` deploys every push to main). The demo posters come straight from `web/assets`.

## Where it came from

nt3d was extracted from [ntcharts3d](https://github.com/NimbleMarkets/ntcharts3d), keeping the engine and leaving the charts behind. Open work is in [ROADMAP.md](https://github.com/NimbleTerminal/nt3d/blob/main/ROADMAP.md).

## Indirect lighting internals

`indirect.go` and the matching helpers in `wgsl/scene_indirect.wgsl` separate incoming light from material response. Diffuse samples contain irradiance divided by pi; specular samples contain radiance filtered for the requested roughness. PBR applies albedo, Fresnel, sheen, and clearcoat after sampling. Toon diffuse deliberately keeps its direction-independent SH approximation.

Each `indirectSample` / `IndirectSample` contains radiance premultiplied by coverage in `[0,1]`. Composition is `front.radiance + (1-front.coverage)*fallback.radiance`, with the same over operation on coverage. A black hit still covers its fallback. The hemisphere and environment together form a complete final fallback, including when they are dark.

Apply AO to a cached source's radiance before composition, preserving its coverage. Future screen-space hits can then replace that source without receiving AO a second time. Compose only samples with matching units and filtering, in linear HDR light (`Frame.Linear`); the existing non-linear working-space mode is retained for compatibility. These helpers are internal, introduce no new render passes or buffers, and compose authored box-projected probes over the environment fallback. SSR and SSGI remain future sources.
