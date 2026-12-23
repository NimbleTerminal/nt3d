---
title: "nt3d"
type: docs
bookToC: false
---

# nt3d

A small 3D scene engine for Go programs that draw in the terminal, the browser, an iPad or iPhone, or a native GPU window. Build a scene of meshes, points, lines, Gaussians, and textures, point a camera at it, and nt3d renders it on the GPU with WebGPU, in software when there is no GPU, or as wireframe text when there are no graphics at all.

<img class="poster" src="posters/fur.png" alt="Spot the cow covered in black-and-white fur">

[**Try the demos in your browser →**](https://nimbleterminal.github.io/nt3d/) Every demo in the gallery is the same Go program you can run in a terminal, compiled to WebAssembly.

## A first look

```go
scene := nt3d.NewScene()
ball, _ := nt3d.BuildSphere(nt3d.Sphere{Radius: .6, Color: orange})
scene.SetGeometry("ball", ball)

view := nt3dwidget.New(scene, 80, 24) // a Bubble Tea model you can drag to orbit
```

[Getting started](guide/getting-started/) turns that into a complete program.

## What it does

- **A scene graph** of named nodes with transforms, zero-allocation hierarchy queries, `float64` camera-relative world origins (`Scene.SetNodeOrigin`), visibility and `Scene.Bounds` exclusion, instanced shared geometry, draw-reusing pruned frames (`Scene.FrameInto`), ahead-of-time GPU staging (`Scene.UploadFrame` / `GPUSession.Upload`), in-place vertex updates, per-instance UV and base-color controls, and distance-tiered level of detail (`Scene.SetLOD`), so a forest of thousands of trees costs one mesh per tier.
- **Declarative camera paths**: pure-`float64`, zero-allocation camera trajectories (`nt3d/cam`, `nt3d/cam/scene`, and JSON `nt3d/cam/spec`) with arc-length splines, Bishop parallel transport with an optional level horizon, `C¹` SQUAD orientation, multi-scale `NearKeys`/`FarKeys` clip-plane and `HeightTiming` schedules, causal look crossfades, camera switching, and 3D frustum debug overlays.
- **Clustered level of detail, spatial indexing & collision**: cluster million-point clouds, instances, and labels once (`nt3d/clod`) and cull/thin per frame on CPU or WebGPU compute, query moving boxes with a generic dynamic AABB tree (`nt3d/aabbtree`), or ray-cast and slide kinematic capsules against static triangles (`nt3d/collide`).
- **Three renderers & a cross-platform GPU host**: WebGPU (including direct swapchain rendering, external compute textures, GPU boxes/points, and non-blocking GPU picking via `GPUSession`), a software rasterizer that draws the same picture, wireframe for any terminal, and standalone `nt3d/host` (`nt3d/host/gesture`) to run one app across browser WebGPU, native iOS/iPadOS (`CAMetalLayer`), and desktop windows.
- **Materials, lighting & effects**: Cook-Torrance GGX PBR with Clearcoat, Sheen, packed ORM maps, two-sided `Material.DoubleSided`, and HDR emissive glow alongside Blinn-Phong; Radiance `.hdr` and LDR image-based lighting with local reflection probes and HDR lightmaps; directional, point, and `SpotLight` shadow maps; mipmapped, updatable (`Texture.Update`), and normal-mapped textures; Weighted Blended Order-Independent Transparency (`Frame.OIT`) and scene refraction; 4× WebGPU MSAA and HDR post-processing (SSAO, bloom, tone mapping, vignette); cel/toon shading with silhouette and crease ink; `VertexDisplacement` and `MaterialShader` (`WithTexture`) hooks; shell fur (`nt3d/fur`); and Gerstner water (`nt3d/water`) with `float64` planetary-coordinate buoyancy.
- **Meshes, glTF animation, Gaussian splats, 3D Tiles & globe**: STL, OBJ, 3MF, PLY, glTF/GLB (skins, morphs, cameras, KTX2/meshopt/WebP, `KHR_materials_variants`, `EXT_mesh_features` / `EXT_structural_metadata`, and `KHR_lights_punctual`), and 3DGS splats (`.ply`, `.spz`, `.sog`) blended splat by splat across clouds, plus streamed OGC 3D Tiles 1.1 (`nt3d/tiles3d`, `nt3d/tiles3d/scene`) and an adaptive tiled WGS84 Earth (`nt3d/globe`) in `float64` `nt3d/geo` frames.
- **A Bubble Tea widget** that handles camera controls, configurable `KeyMap` bindings, background-indexed picking, world-anchored labels, Kitty graphics, and falling back when the GPU or the terminal can't keep up.

## Where to look

- **[Guide](guide/)**: from a first program through scenes, materials, mesh files, and the widget.
- **[Demos](guide/demos/)**: what each gallery demo shows, and how to run it.
- **API reference**: every type and function is documented in the source; `go doc nimbleterminal.dev/nt3d` reads it.

## Source

nt3d is MIT-licensed, copyright Neomantra Corp. The source and issues are on [GitHub](https://github.com/NimbleTerminal/nt3d).
