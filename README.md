# nt3d — 3D scenes for Bubble Tea and the browser

<p>
    <a href="https://nimbleterminal.github.io/nt3d/"><img src="https://img.shields.io/badge/Live%20Demos-E24F36" alt="Live Demos"></a>
    <a href="https://nimbleterminal.github.io/nt3d/docs/"><img src="https://img.shields.io/badge/User%20Guide-6B2DAD" alt="User Guide"></a>
    <a href="https://github.com/NimbleTerminal/nt3d/tags"><img src="https://img.shields.io/github/tag/NimbleTerminal/nt3d.svg" alt="Latest Release"></a>
    <a href="https://pkg.go.dev/nimbleterminal.dev/nt3d"><img src="https://pkg.go.dev/badge/nimbleterminal.dev/nt3d.svg" alt="Go Reference"></a>
    <a href="https://github.com/NimbleTerminal/nt3d/actions/workflows/go.yml"><img src="https://github.com/NimbleTerminal/nt3d/actions/workflows/go.yml/badge.svg" alt="CI"></a>
    <a href="./LICENSE.txt"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
    <a href="./CODE_OF_CONDUCT.md"><img src="https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa.svg" alt="Code Of Conduct"></a>
</p>

A small 3D scene engine for Go programs that draw in the terminal, the browser, an iPad or iPhone, or a native GPU window.

Build a scene of meshes, points, lines, Gaussians, and textures, point a camera at it, and `nt3d` renders it: on the GPU with WebGPU, in software when there is no GPU, or as wireframe text when there are no graphics at all. A [Bubble Tea](https://github.com/charmbracelet/bubbletea) widget puts it in your terminal app with mouse orbiting, picking, Kitty graphics, and half-block fallback—or `GPUSession` and [`nt3d/host`](./host) draw straight into a browser canvas, an iOS/iPadOS `CAMetalLayer`, or a desktop WebGPU window from one Go source.

**[Try the live browser demos →](https://nimbleterminal.github.io/nt3d/)** · **[Read the user guide →](https://nimbleterminal.github.io/nt3d/docs/)** · **[Getting started](https://nimbleterminal.github.io/nt3d/docs/guide/getting-started/)** · **[Go reference](https://pkg.go.dev/nimbleterminal.dev/nt3d)**

<p>
  <a href="https://nimbleterminal.github.io/nt3d/"><img src="web/assets/fur.png" alt="Spot the cow covered in black-and-white fur — click to open the live demo gallery" width="480"></a>
</p>

## Quickstart

```sh
go get nimbleterminal.dev/nt3d@latest
```

Requires Go 1.26.8 or later.

```go
scene := nt3d.NewScene()
ball, _ := nt3d.BuildSphere(nt3d.Sphere{Radius: .6, Color: orange})
scene.SetGeometry("ball", ball)

view := nt3dwidget.New(scene, 80, 24) // a Bubble Tea model you can drag to orbit
```

See [Getting started](https://nimbleterminal.github.io/nt3d/docs/guide/getting-started/) for a complete runnable Bubble Tea program, or [Rendering](https://nimbleterminal.github.io/nt3d/docs/guide/rendering/) and [`examples/gogpu`](./examples/gogpu) to render offscreen frames or drive a native WebGPU swapchain.

[`examples/gpuboxes`](./examples/gpuboxes) (`task gpuboxes`) draws boxes and a texture that compute shaders write each frame, and picks them on the GPU without stalling; see [Host GPU data](https://nimbleterminal.github.io/nt3d/docs/guide/host-gpu/). [`examples/canvas`](./examples/canvas), [`examples/globe`](./examples/globe), [`examples/splats`](./examples/splats), [`examples/shaders`](./examples/shaders), and [`examples/video`](./examples/video) run full screen in a browser (built with standard Go or TinyGo `-gc=boehm`), natively on iOS/iPadOS, and in a desktop window through [`nt3d/host`](./host); see [A window or a page](https://nimbleterminal.github.io/nt3d/docs/guide/host/).

## What's inside

- **Scene graph, dynamic meshes & level of detail** — Named nodes with parent transforms, zero-allocation hierarchy and `float64` world-pose queries (`NodeParent`, `NodeName`, `NodeTransform`, `NodeWorldTransform`, `TopologyRevision`), `float64` camera-relative world origins (`Scene.SetNodeOrigin` / `Camera.Origin`) for jitter-free geographic-scale scenes, visibility and `Scene.Bounds` exclusion (`SetNodeBoundsExcluded`), instanced shared geometry, pruned draw-reusing frames (`Scene.FrameInto` / `StillFrameInto`, `Frame.DrawOrder`) and zero-allocation frame stats (`Frame.StatsInto`), ahead-of-time budgeted GPU staging (`Scene.UploadFrame` / `GPUSession.Upload`) and CPU-copy reclamation (`GPUSession.SetReleaseCPU`), zero-reallocation in-place vertex updates (`Scene.SetNodeVertices` / `UpdateNodeVertices`), per-instance `SetNodeUV` / `SetNodeBaseColor` and subtree `ApplyMaterial` / `SetMaterialVariant`, and distance-tiered `Scene.SetLOD` (plus multi-LOD `.glb` / multi-file `SceneAsset.WithLOD`, `Model.LODAsset`, and `CombineLOD` helpers) with `O(1)` frame-budget `SetLODBias` and `SetLODHysteresis`.
- **Declarative camera paths** — Pure `float64`, zero-allocation camera trajectories (`nt3d/cam`, `nt3d/cam/scene`, and JSON `nt3d/cam/spec`) with arc-length-parameterized Catmull-Rom, Bézier, and B-spline curves, Bishop parallel-transport tangent steering with an optional level horizon, `C¹` SQUAD orientation, multi-scale `NearKeys`/`FarKeys` clip-plane scheduling and altitude-proportional `HeightTiming`, geodetic/ECEF/ENU waypoint helpers, causal look crossfades, camera switching, and 3D frustum/spline debug overlays (`AppendCameraPathOverlay`).
- **One scene, three renderers & a cross-platform GPU host** — WebGPU, software, and wireframe renderers that draw the same picture; `GPUSession` / `GPUTarget` to render directly into a host swapchain or sub-viewport without CPU readback, warm pipelines ahead of time (`GPUSession.Warm`), sample a host's own textures (`NewExternalTexture`), draw boxes (`Geometry.GPUBoxes`) and indexed/clod points (`Geometry.GPUPoints`) straight from compute buffers, and pick on the GPU without stalling (`RequestPick` / `PollPick`, [Host GPU data](https://nimbleterminal.github.io/nt3d/docs/guide/host-gpu/)); and [`nt3d/host`](./host) (`nt3d/host/gesture`) to run one app across browser WebGPU, native iOS/iPadOS (`CAMetalLayer`), and desktop windows ([A window or a page](https://nimbleterminal.github.io/nt3d/docs/guide/host/)).
- **Materials, lighting & effects** — Unified `Material` with Cook-Torrance GGX metallic/roughness PBR (`PBR.Metallic`, `PBR.Roughness`, `PBR.IOR`, `PBR.Specular.Color` / `PBR.Specular.Intensity`, `PBR.Clearcoat.Amount` / `PBR.Clearcoat.Roughness`, Charlie cloth `PBR.Sheen.Color` / `PBR.Sheen.Roughness`, packed linear `PBR.ORMMap`, and HDR `Emission.Color` / `Emission.Map`) alongside classic Blinn-Phong, two-sided `Material.DoubleSided`, per-instance `Material.UV` scrolling/tiling and `BaseColor` tint/fade, mipmapped, in-place updatable (`Texture.Update`), and anisotropic textures, normal maps, transparency with optional Weighted Blended Order-Independent Transparency (`Frame.OIT`), cutouts and holdouts, scene transmission/refraction, directional, point, and `SpotLight` lighting and shadow maps, Radiance `.hdr` (`NewHDREnvironment`) and LDR panoramas with roughness-filtered specular IBL, authored box-projected local reflection probes, external HDR irradiance lightmaps, spherical-harmonics sky (`nt3d/sh`), fog, 4× WebGPU MSAA and supersampling, GPU post-processing (`Frame.PostProcess`: SSAO, HDR bloom, exposure, Reinhard/ACES tone mapping, and vignette, with tiered CPU software fallbacks), shader textures, data-driven `VertexDisplacement` and `MaterialShader` (`WithTexture`) WGSL/Go hooks, shell fur (`nt3d/fur`), cel/toon shading with inked silhouettes and creases, and shared Gerstner waves (`nt3d/water`) with wakes, foam, and `float64` planetary-coordinate hull buoyancy.
- **Meshes, glTF animation & 3D Gaussian splatting** — Bounded decoders for STL, OBJ, 3MF, PLY, glTF/GLB (PBR materials, uncopied `doubleSided` primitives, ORM/emissive maps, pure-Go `KHR_texture_basisu` KTX2 BasisLZ/UASTC, `KHR_mesh_quantization`, `EXT_meshopt_compression`, `EXT_texture_webp`, `EXT_mesh_gpu_instancing`, `KHR_materials_variants`, `EXT_mesh_features` and `EXT_structural_metadata` per-feature picking and binary property tables, automatic `SharedGeometry` asset deduplication, `KHR_lights_punctual`, `KHR_materials_specular` / `clearcoat` / `sheen` / `emissive_strength` / `ior` / `transmission` / `volume`, joints, morph targets, cameras, transform tracks), and 3DGS splats (`.ply`, `.spz`, `.sog`) with degree-3 spherical harmonics, splat-by-splat blending across overlapping clouds, and cluster-preserving `GaussianCloud` patches.
- **Volume rendering** — `Volume` is a dense 3D scalar field (a scan, a simulation's density) of 8-bit, 16-bit or float samples kept as stored, with spacing, axes and origin; a geometry shows it, ray marched in software and on the GPU as a maximum intensity projection or through a transfer function (`VolumeStyle`), from one 3D texture or, for a volume too large for one or supplied lazily by a `VolumeSource`, from bricks loaded within a memory budget. Sections and slabs on fixed or camera-facing planes with antialiased outlines, gradient lighting, sunlight scattered through clouds and smoke, label fields, marks, CPU picking, and clip planes shared with meshes (`Scene.SetNodeClip`); rays stop at opaque meshes, and camera, node and style changes upload nothing.
- **Georeferenced 3D Tiles & WGS84 globe** — `nt3d/tiles3d/scene` streams an OGC 3D Tiles 1.1 tileset into a scene: tiles chosen by screen-space error, fetched with transient-failure retries and decoded in the background over files or HTTP, placed to the millimeter in a local east-north-up frame (`nt3d/geo`), pickable down to per-feature `EXT_structural_metadata` entities (`Tile.FeaturesAt` / `GPUFeaturesAt`), and evicted past byte and splat budgets across explicit/implicit tilesets, nested tilesets, b3dm, meshes, and `KHR_gaussian_splatting` (plain or SPZ); `nt3d/globe` (`task globe`) renders an adaptive WGS84 Earth ellipsoid from Web Mercator raster pyramids and equirectangular overviews with twilight/night city lights, a 3D horizon atmosphere rim, and orbit-to-ground transitions.
- **Clustering & spatial indexing** — `nt3d/clod` clusters large point clouds, instances, and labels once and selects visible clusters per frame on CPU or WebGPU compute; `nt3d/aabbtree` provides a standalone generic dynamic AABB tree (`Tree[T]`) with overlap and ray-cast queries.
- **Bubble Tea widget** — `nt3d/widget` handles orbit/pan/zoom input, configurable `KeyMap` bindings and programmatic camera/display actions, background-indexed picking, world-anchored labels, Kitty graphics via [`ntpicture`](https://github.com/NimbleTerminal/ntpicture), and graceful fallback when the GPU or terminal can't keep up.

### Packages

| Import path | Package | Purpose |
| :--- | :--- | :--- |
| [`nimbleterminal.dev/nt3d`](https://pkg.go.dev/nimbleterminal.dev/nt3d) | `nt3d` | Core scene graph, camera, shapes, materials, lighting, animation, and GPU/software/wireframe renderers |
| [`nimbleterminal.dev/nt3d/host`](https://pkg.go.dev/nimbleterminal.dev/nt3d/host) | `nt3dhost` | Standalone WebGPU app host across browser pages, iOS/iPadOS (`CAMetalLayer`), and desktop windows (`host/gesture` recognizes taps, long-presses, drags, and pinches) |
| [`nimbleterminal.dev/nt3d/widget`](https://pkg.go.dev/nimbleterminal.dev/nt3d/widget) | `nt3dwidget` | Interactive Bubble Tea v2 viewport with configurable keymaps, mouse controls, picking, labels, and automatic renderer fallback |
| [`nimbleterminal.dev/nt3d/cam`](https://pkg.go.dev/nimbleterminal.dev/nt3d/cam) | `nt3dcam` | Pure `float64`, zero-allocation declarative camera paths, clip-plane/altitude schedules, switchers, and scene bridges (`cam/scene`, `cam/spec`, `cam/curve`, `cam/frames`, `cam/ease`) |
| [`nimbleterminal.dev/nt3d/mesh`](https://pkg.go.dev/nimbleterminal.dev/nt3d/mesh) | `nt3dmesh` | Bounded STL, OBJ, 3MF, and PLY decoders (`mesh/gltf`, `mesh/spz`, `mesh/sog`, and `mesh/formats` add glTF/GLB, feature metadata, and compressed Gaussian splats) |
| [`nimbleterminal.dev/nt3d/geo`](https://pkg.go.dev/nimbleterminal.dev/nt3d/geo) | `nt3dgeo` | WGS84 positions, Earth-centered meters, local east-north-up frames, and 3D Tiles bounding regions, in `float64` |
| [`nimbleterminal.dev/nt3d/globe`](https://pkg.go.dev/nimbleterminal.dev/nt3d/globe) | `nt3dglobe` | Adaptive tiled WGS84 Earth ellipsoid with Web Mercator raster draping, overview fallback, city lights, atmosphere rim, and ground fade-out |
| [`nimbleterminal.dev/nt3d/tiles3d`](https://pkg.go.dev/nimbleterminal.dev/nt3d/tiles3d) | `nt3dtiles3d` | OGC 3D Tiles 1.1 reader: tilesets, implicit trees and subtrees, b3dm, binary property tables, and file or HTTP fetching (`tiles3d/scene` streams a tileset into a scene) |
| [`nimbleterminal.dev/nt3d/water`](https://pkg.go.dev/nimbleterminal.dev/nt3d/water) | `nt3dwater` | Analytic Gerstner wave surfaces, wake impulses, tiled water meshes, and `float64`-origin Archimedes hull buoyancy/drag/planing forces |
| [`nimbleterminal.dev/nt3d/fur`](https://pkg.go.dev/nimbleterminal.dev/nt3d/fur) | `nt3dfur` | Shell-fur layers, wind/gravity sway transforms, and edge-on silhouette fins for triangle meshes |
| [`nimbleterminal.dev/nt3d/clod`](https://pkg.go.dev/nimbleterminal.dev/nt3d/clod) | `nt3dclod` | Clustered level of detail for large point clouds, instances, and label sets (CPU & WebGPU compute) |
| [`nimbleterminal.dev/nt3d/aabbtree`](https://pkg.go.dev/nimbleterminal.dev/nt3d/aabbtree) | `nt3daabbtree` | Generic dynamic AABB spatial index (`Tree[T]`) for moving boxes, overlap queries, and ray casts |
| [`nimbleterminal.dev/nt3d/collide`](https://pkg.go.dev/nimbleterminal.dev/nt3d/collide) | `nt3dcollide` | Leaf kinematic capsule collide-and-slide and ray casts against a static triangle mesh, Z-up and `float64` (`collide/scene` converts `nt3d.Geometry`) |
| [`nimbleterminal.dev/nt3d/mask`](https://pkg.go.dev/nimbleterminal.dev/nt3d/mask) | `mask` | Label fields aligned to a volume: a label's surface, and a slice tinted where the label lies (experimental, as volumes are) |
| [`nimbleterminal.dev/nt3d/webxr`](https://pkg.go.dev/nimbleterminal.dev/nt3d/webxr) | `nt3dwebxr` | Browser adapter presenting stereo `Camera.WebXREye` frames through an immersive WebXR session |
| [`nimbleterminal.dev/nt3d/sh`](https://pkg.go.dev/nimbleterminal.dev/nt3d/sh) | `nt3dsh` | Shared Go/WGSL spherical harmonics math for degree-2 diffuse skies and degree-3 Gaussian splats |
| [`nimbleterminal.dev/nt3d/math`](https://pkg.go.dev/nimbleterminal.dev/nt3d/math) | `nt3dmath` | Vectors, matrices, quaternions, rays, frustums, and bounding boxes, in `float32` and `float64` |

## Demos

Every demo in the **[live browser gallery](https://nimbleterminal.github.io/nt3d/)** is the exact same Go Bubble Tea program you can run natively in your terminal, compiled to WebAssembly with [Booba](https://github.com/NimbleTerminal/booba). Press `1` for WebGPU, `2` for software, or `3` for wireframe in any demo.

| Browser demo | Terminal | What it shows |
| :--- | :--- | :--- |
| **[Terrain explorer ↗](https://nimbleterminal.github.io/nt3d/terrain/)** | `task terrain` | Annotated heightfield, world-anchored labels, picking, parent transforms, and shader hooks |
| **[Procedural plasma ↗](https://nimbleterminal.github.io/nt3d/procedural/)** | `task procedural` | GPU shader textures plus `VertexDisplacement` and `MaterialShader` wave hooks with Go fallbacks |
| **[Dynamic scene ↗](https://nimbleterminal.github.io/nt3d/dynamic/)** | `task dynamic` | Independently moving nodes surrounding a live-deforming wave mesh |
| **[Shape builders ↗](https://nimbleterminal.github.io/nt3d/shapes/)** | `task shapes` | Built-in primitives, flat/smooth normals, and intersecting-glass `Frame.OIT` vs sorted blending |
| **[Mesh files ↗](https://nimbleterminal.github.io/nt3d/models/)** | `task models` | Embedded STL, OBJ, and 3MF assets with components, vertex colors, and textures |
| **[Dense mesh ↗](https://nimbleterminal.github.io/nt3d/large/)** | `task large` | 735,000-triangle asteroid with background-indexed ray picking |
| **[Fur ↗](https://nimbleterminal.github.io/nt3d/fur/)** | `task fur` | Spot the cow in swaying shell fur with MSAA, post-processing, and toon ink |
| **[Mipmaps ↗](https://nimbleterminal.github.io/nt3d/mipmaps/)** | `task mipmaps` | Horizon checkerboard comparing mipmaps, anisotropic filtering, and MSAA on GPU and CPU |
| **[Forest ↗](https://nimbleterminal.github.io/nt3d/forest/)** | `task forest` | Thousands of instanced swaying trees with `Scene.SetLOD` tiers and `Frame.Stats` |
| **[Lights ↗](https://nimbleterminal.github.io/nt3d/lights/)** | `task lights` | PBR, Clearcoat & Sheen, `.hdr` IBL, spotlights, shadow maps, MSAA, and HDR post-processing |
| **[Particles ↗](https://nimbleterminal.github.io/nt3d/particles/)** | `task particles` | Up to 100,000 fire, smoke, and dust points blended additively or in depth order |
| **[glTF animation ↗](https://nimbleterminal.github.io/nt3d/animation/)** | `task animation` | Generated glTF ribbon with joints, morph targets, and transform tracks |
| **[glTF animation lab ↗](https://nimbleterminal.github.io/nt3d/animate/)** | `task animate` | Authored cameras, animated `KHR_lights_punctual` spotlights, and Khronos morph/skin/rotation samples |
| **[Gobkit characters ↗](https://nimbleterminal.github.io/nt3d/characters/)** | `task characters` | Embedded CC0 minion, corgi, and duck switching between idle, walk, and attack clips |
| **[Gaussian splatting ↗](https://nimbleterminal.github.io/nt3d/gaussians/)** | `task gaussians` | Embedded 3DGS PLY rendered as sorted, alpha-blended anisotropic ellipses |
| **[Point cloud ↗](https://nimbleterminal.github.io/nt3d/cloud/)** | `task cloud` | Million-point spiral galaxy culled and thinned per frame with `nt3d/clod` |
| **[AABB tree ↗](https://nimbleterminal.github.io/nt3d/aabb/)** | `task aabb` | Interactive `nt3d/aabbtree` spatial index showing clicked ancestor bounds |
| **[Water ↗](https://nimbleterminal.github.io/nt3d/water/)** | `task water` | Craft riding Gerstner waves with boat wakes, crest jumps, foam, spray, and reflections |
| **[Toon city ↗](https://nimbleterminal.github.io/nt3d/toon/)** | `task toon` | Cel-shaded Spot, robot, glass shelter, and cloth pennant in Manhattan with soft shadows and crease ink |
| **[Camera paths ↗](https://nimbleterminal.github.io/nt3d/campath/)** | `task campath` | Declarative JSON camera paths: banked flythrough, focal-length pull orbit, switcher, and 3D frustum rig |
| **[3D Tiles ↗](https://nimbleterminal.github.io/nt3d/tiles/)** | `task tiles` | A generated town streamed as a 3D Tiles tileset: three levels of detail and a park of Gaussian splats, or a tileset of your own by URL or path |
| **[Volume ↗](https://nimbleterminal.github.io/nt3d/volume/)** | `task volume` | A dense scalar field ray marched as a maximum intensity projection or through a transfer function, around an opaque bar every ray stops at |
| **[Sky ↗](https://nimbleterminal.github.io/nt3d/sky/)** | `task sky` | A cumulus that shades itself and glows at its rim, lit by the sun of a place and a time |
| **[Lighting room ↗](https://nimbleterminal.github.io/nt3d/room/)** | `task room` | Toggle box-projected local probes and HDR irradiance lightmaps in a cutaway room |

To run demos, inspect your own 3D files, or launch the native desktop window and browser host examples from a local checkout (using [Go Task](https://taskfile.dev)):

```sh
task fur                         # run any gallery demo in your terminal
task meshes -- path/to/model.glb # inspect STL, OBJ, 3MF, PLY, glTF/GLB, SPZ, or SOG files
task gogpu                       # native desktop WebGPU window viewer (examples/gogpu)
task globe                       # tiled WGS84 Earth orbit-to-ground flight on nt3d/host
task build-web && task serve     # serve the full browser gallery at http://localhost:8768
task build-tinygo                # build gallery + all browser host apps with TinyGo (-gc=boehm)
```

## User Guide

The **[nt3d User Guide](https://nimbleterminal.github.io/nt3d/docs/)** walks through every part of the engine with runnable patterns and renderer notes:

- **Start here**: [Getting started](https://nimbleterminal.github.io/nt3d/docs/guide/getting-started/) · [Scenes & LOD](https://nimbleterminal.github.io/nt3d/docs/guide/scenes/) · [Shapes](https://nimbleterminal.github.io/nt3d/docs/guide/shapes/) · [Bubble Tea widget](https://nimbleterminal.github.io/nt3d/docs/guide/widget/) · [Rendering & `GPUSession`](https://nimbleterminal.github.io/nt3d/docs/guide/rendering/) · [Host GPU data](https://nimbleterminal.github.io/nt3d/docs/guide/host-gpu/) · [A window or a page (`host`)](https://nimbleterminal.github.io/nt3d/docs/guide/host/)
- **Shading & effects**: [Materials & toon shading](https://nimbleterminal.github.io/nt3d/docs/guide/materials/) · [Normal maps](https://nimbleterminal.github.io/nt3d/docs/guide/normal-maps/) · [Environment & SH lighting](https://nimbleterminal.github.io/nt3d/docs/guide/environment/) · [Shell fur](https://nimbleterminal.github.io/nt3d/docs/guide/fur/) · [Water & waves](https://nimbleterminal.github.io/nt3d/docs/guide/water/)
- **Assets & motion**: [Meshes, glTF & Gaussian splats](https://nimbleterminal.github.io/nt3d/docs/guide/meshes/) · [Animation](https://nimbleterminal.github.io/nt3d/docs/guide/animation/) · [Particles](https://nimbleterminal.github.io/nt3d/docs/guide/particles/)
- **Scale & interaction**: [Clustered LOD (`clod`)](https://nimbleterminal.github.io/nt3d/docs/guide/clustering/) · [Spatial index (`aabbtree`)](https://nimbleterminal.github.io/nt3d/docs/guide/spatial-index/) · [Labels](https://nimbleterminal.github.io/nt3d/docs/guide/labels/) · [Picking](https://nimbleterminal.github.io/nt3d/docs/guide/picking/) · [Collision (`collide`)](https://nimbleterminal.github.io/nt3d/docs/guide/collision/) · [Geographic scenes (`geo`)](https://nimbleterminal.github.io/nt3d/docs/guide/geo/) · [3D Tiles (`tiles3d`)](https://nimbleterminal.github.io/nt3d/docs/guide/tiles3d/) · [The globe (`globe`)](https://nimbleterminal.github.io/nt3d/docs/guide/globe/)
- **Demos & project docs**: [Demos guide](https://nimbleterminal.github.io/nt3d/docs/guide/demos/) · [Architecture](https://nimbleterminal.github.io/nt3d/docs/guide/architecture/) · [Development](https://nimbleterminal.github.io/nt3d/docs/guide/development/) · [CHANGELOG.md](./CHANGELOG.md) · [MIGRATION.md](./MIGRATION.md) · [ROADMAP.md](./ROADMAP.md)

The guide's Markdown source lives in [`docs/hugo/content/guide/`](./docs/hugo/content/guide/). To preview it locally, initialize the theme submodule (`git submodule update --init`) and run `task docs:hugo:serve` (requires [Hugo](https://gohugo.io/) extended).

## Open Collaboration

Run `task ci` before submitting changes. [AGENTS.md](./AGENTS.md) states the repository's rules, the [Architecture](./docs/hugo/content/guide/architecture.md) page maps the packages and files, the [Development guide](./docs/hugo/content/guide/development.md) covers GPU and fuzz testing, and [ROADMAP.md](./ROADMAP.md) lists planned work.

Contributions and feedback are welcome. Please adhere to our [Code of Conduct](./CODE_OF_CONDUCT.md).

- [Report an issue](https://github.com/NimbleTerminal/nt3d/issues)
- [Submit a pull request](https://github.com/NimbleTerminal/nt3d/pulls)

## Acknowledgements

`nt3d` was extracted from [ntcharts3d](https://github.com/NimbleMarkets/ntcharts3d) and builds on [ntpicture](https://github.com/NimbleTerminal/ntpicture), [ntgpuimage](https://github.com/NimbleTerminal/ntgpuimage), [ntcanvas](https://github.com/NimbleTerminal/ntcanvas), and [Booba](https://github.com/NimbleTerminal/booba) for the browser demos.

Thanks to [Charm](https://charm.land) for [Bubble Tea](https://github.com/charmbracelet/bubbletea), [Ultraviolet](https://github.com/charmbracelet/ultraviolet), and Lip Gloss, the [GoGPU organization](https://gogpu.io) for [`gogpu/wgpu`](https://github.com/gogpu/wgpu), [qmuntal/gltf](https://github.com/qmuntal/gltf), and the [Kitty](https://sw.kovidgoyal.net/kitty/) and [Ghostty](https://ghostty.org) terminal projects.

Sample assets include **Spot** the cow by [Keenan Crane](https://www.cs.cmu.edu/~kmcrane/Projects/ModelRepository/) (public domain; see [spot_README.txt](./examples/demos/internal/demo/models/spot_README.txt)), CC0 characters from [Gobkit](https://gobkit.com/) ([SOURCES.md](./examples/demos/internal/demo/gobkit/SOURCES.md)), Khronos glTF samples in `animate`, and OpenStreetMap building data (© OpenStreetMap contributors) in `toon`. Other sample models are generated by `nt3d` itself.

The user guide uses the [hugo-book](https://github.com/alex-shpak/hugo-book) theme (MIT) and [Open Sans](https://fonts.google.com/specimen/Open+Sans) fonts ([SIL Open Font License](./docs/hugo/static/fonts/OFL.txt)).

## License

Released under the [MIT License](./LICENSE.txt).

Copyright (c) 2026 [Neomantra Corp](https://www.neomantra.com).

----
Made with :heart: and :fire: by the team behind [Nimble Terminal](https://nimbleterminal.dev).
