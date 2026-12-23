---
title: "Rendering"
weight: 70
---

# Rendering

To draw a scene, take a `Frame` of it through a camera, then hand the frame to a renderer. The [widget](../widget/) does all of this for you; this page is for when you want to know what it's doing, or render without it.

```go
camera := nt3d.DefaultCamera()
frame, err := scene.Frame(camera, 960, 640)
if err != nil { panic(err) }
gpu := nt3d.NewGPURenderer()
defer gpu.Close()
img, mode, err := nt3d.Snapshot(frame, nt3d.WebGPU, gpu)
// mode reports whether WebGPU drew it or software stood in.
```

## Frames

A frame is a snapshot of the scene at the moment you took it: `Frame.Draws` holds one `Draw` for each node that has geometry, in the order they are drawn, and each `Draw` carries its `Geometry`, its `World` transform, whether it is `Hidden`, and the `Node`, `Name`, and `Data` it came from. It never changes afterwards. To update the picture, change the scene and take a new frame; old frames stay valid, and can even be rendered again. This is what lets rendering run on another goroutine while you keep editing.

Frames skip what the camera can't see. Every renderer, and picking, passes over a node whose bounds lie wholly outside the view. The picture is the same, but in a field of spheres seen from inside, software frames drew about 2.8× faster and wireframe 3.5×. The GPU keeps the skipped nodes' buffers for when they come back.

There are two ways to take one:

- `scene.Frame(camera, w, h)` is one of a run of frames, for interactive drawing. With `SetLODHysteresis` in force a node holds the [level of detail](../scenes/#level-of-detail) it drew last until the camera has moved far enough, and `Frame` remembers that in the scene.
- `scene.StillFrame(camera, w, h)` is a picture of its own: a screenshot, a thumbnail, a golden image, a render for a model to look at. It reads and writes nothing left by earlier frames, so the same scene and camera always give the same frame, and the interactive frames after it draw as if it had never been made. It also sets `Complete`, for full sampling.
- `scene.FrameInto(dst, camera, w, h, opts)` and `scene.StillFrameInto(dst, camera, w, h, opts)` reuse a caller-owned `[]Draw` slice (`dst = frame.Draws`) without allocating `Draws` each frame while preserving snapshot isolation for materials, lights, and reflection probes, and accept `FrameOptions`:
  - `SkipHidden: true` omits hidden `SetVisible(id, false)` subtrees and LOD/billboard out-of-range nodes (`Frame.Omitted()` reports `(hidden, culled)`).
  - `SkipCulled: true` omits visible nodes outside `camera`'s view frustum at `(w, h)` (omitted nodes have no `Draw` entry to inspect or flip in that frame; leave `SkipCulled: false` when encoding a second view with a different frustum from the same `Frame`).
  - `Occlude: true` (with an optional reusable `OcclusionScratch: &scratch` for zero steady-state allocations) runs conservative CPU hierarchical-Z (`128×72`) occlusion culling from `camera`'s current-frame matrix, hiding both whole draws and sub-mesh contiguous triangle clusters (~128 triangles, merged back into contiguous vertex spans so merged tiles keep low draw-call counts without splitting meshes). Callers can attach coarse solid convex volumes on opaque geometry via `Geometry.Occluders` (`Occluder{Box: aabb}` or `Occluder{Footprint: convexXY, MinZ: z0, MaxZ: z1}`, preserved by `Clone`, `TransformGeometry` for yaw/scale/translation, and `MergeGeometry`; rejected on cutout, transparent, transmissive, and holdout materials), and `nt3d` falls back automatically to opaque `Boxes` and near opaque mesh clusters when `Occluders` is empty (a mesh with a [deformation](../animation/), morphed or skinned, hides others only through its `Boxes` or `Occluders`, and is hidden whole). Camera-occluded shadow casters that can cast onto visible receivers remain in the shadow pass while skipping camera, outline, crease, blend, and pick passes, and omitted non-casting occluded draws still contribute their light-space bounds to `fitShadow` so directional, spot, and point shadow maps never shift or swim. `Frame.Occluded()` and `FrameStats.{DrawSpans, OcclusionTested, OccludedDraws, OccludedClusters, OccludedTriangles}` report mesh draw spans and what occlusion removed. Meshes are cut into clusters when `Occlude` is first asked for: the first frame that asks cuts those already set that it has in view, so ask from the first frame if a pause later would show; those set after it are cut as they are set.
- `Frame.DrawOrder` (`[]int32`, `nil` for `0..len(Draws)-1`) optionally supplies a validated index permutation so GPU, software, wireframe, and picking passes draw in a custom order without copying 912-byte `Draw` values.

A frame draws its nodes in the scene's [draw order](../scenes/#draw-order), and arrives lit and finished by the scene's [look](#how-it-looks).

## Cameras

`DefaultCamera()` suits a scene centered on the origin and about two units across. A camera's angles are in degrees: `Elevation` above the horizon, `Azimuth` around the Z axis, and `FOV`, the vertical field of view (zero means 45). Every angle you set on a camera or a light is in degrees; `nt3dmath`'s functions, such as `RotationZ`, take radians, as Go's `math` does. For anything else:

- `Camera.Fit(bounds, aspect)` frames the bounds, keeping the view direction.
- `LookAt(eye, target)` places the camera and sets Distance to the eye-to-target distance.
- `LookDirection(eye, forward)` places the camera while preserving Distance and automatic clipping scale, useful for first-person and chase cameras.
- `Eye()`, `Forward()`, and `Basis()` return the camera's world-space position and right, up, and forward unit vectors; `WorldEye()` returns the double-precision `[3]float64` eye position when `Camera.Origin` is set.
- Orbit, pan, and zoom move it as the widget's mouse controls do, and `Step(elapsed, idle)` turns it automatically.
- `AABB.Normalization` instead moves the scene to suit the camera.

A zero field means its default, and `Elevation`, `Azimuth`, and `Distance` are held to their limits so a drag can add to them freely. Any other value that cannot mean what it says (a `FOV` of 180 or more, a `Far` nearer than `Near`, only one of `Xmag` and `Ymag`, a mirrored `Pose`, a NaN) is an error: `Camera.Validate` reports it, and `Scene.Frame`, `StillFrame`, and `SetNodeCamera` return it rather than draw some other view. That includes numbers too large or small for the float32 view and projection, such as a `Target` millions of units out with a `Distance` of a few: put large coordinates in `Origin`, which is float64.
- **Declarative camera paths (`nt3d/cam` and `nt3d/cam/spec`).** Compile JSON `camera_path` v1 specs once via `nt3dcamspec.Compile` into an immutable `*nt3dcam.Path` (arc-length-parameterized Catmull-Rom, Bézier, or B-spline curves, Hanson & Ma Bishop parallel transport, `C¹` SQUAD orientation, causal `look` crossfades across `target` (`"node:<name>"`, `"path:<name>"`, or a point), `tangent`, and `keyframes` modes, banking `roll`, keyframed `fov` / `focal_length`, and `Switch` / `FitRect`). Timing is in fractions of the path's length; `path.ControlPointFractions()` gives the fraction to time to for each control point. A `tangent` look tilts the horizon on a path that climbs and turns; `"level": true` (`LookSegment.Level`) keeps it level, and rolls the camera only where the path goes nearly straight up or down. Evaluate any `time.Duration` in pure `float64` with zero allocations (`path.EvalWith(t, nt3dcamscene.SceneResolver(scene, paths))`), convert to an `nt3d.Camera` via `nt3dcamscene.CameraFromState(state)` (preserving `Camera.Origin` in `float64` for jitter-free geographic worlds, with `nt3dcamscene.StateFromCamera` as the inverse; package `nt3dcamscene`, `nt3d/cam/scene`, joins camera paths to a scene), and visualize the 3D spline, control points, target ray, and live frustum pyramid on any frame with `nt3dcamscene.AppendCameraPathOverlay(&frame, path, t, opts)`. The [specification](https://github.com/NimbleTerminal/nt3d/blob/main/cam/SPEC.md) describes every field of a document. See the [camera paths demo](../demos/#camera-paths).

Automatic clipping runs from `Distance * 0.05 / 3.4` to `Distance * 200 / 3.4`.
Positive `Near` and `Far` override their respective planes. A positive `Near`
with zero `Far` selects an infinite perspective far plane. A far-only override
on a perspective camera retains the automatic near plane unless it would reach
or exceed Far; in that case the near plane scales to Far at the default
4,000:1 ratio. Orthographic cameras with explicit Far continue to allow `Near == 0`.

Units are world units and nothing is rescaled for you. The near and far planes scale with the camera's distance (1e-4 to 1e7), so millimeter and kilometer scenes draw alike.

## The three renderers

**WebGPU** draws on the GPU, through [ntgpuimage](https://github.com/NimbleTerminal/ntgpuimage) when `NewGPURenderer` owns the device and reads back an `image.Image`, or straight into a host window's swapchain or texture view through `GPUSession` and `GPUTarget` without copying pixels back to the CPU: textured triangles, instanced points, boxes, and arrows, thick lines, and lighting. Meshes stay on the GPU between frames, so only what changed is uploaded.

### Host-owned GPU targets (`GPUSession`)

When a desktop window or GPU framework such as [GoGPU](https://github.com/gogpu/gogpu) already owns the WebGPU device, swapchain, and frame command encoder, open a `GPUSession` on its `*wgpu.Device` (or `gpucontext.DeviceProvider`) and resolve each `Frame` directly into a `GPUTarget`:

```go
session, err := nt3d.NewGPUSessionFromProvider(app.GPUContextProvider())
if err != nil { panic(err) }
defer session.Close()
_, _ = nt3d.AdoptBindingLimit(session)

// Inside the host's draw callback:
frame, err := scene.Frame(camera, width, height)
if err != nil { return }
err = session.Encode(frame, dc.CommandEncoder(), nt3d.GPUTarget{
    Color:  dc.SurfaceView(),
    Format: dc.Format(), // RGBA8Unorm, RGBA8UnormSrgb, BGRA8Unorm, BGRA8UnormSrgb, or RGBA16Float
    Width:  width,
    Height: height,
})
dc.MarkPreserveContent()
```

- `session.Encode(frame, enc, target)` records procedural-texture, compute, shadow, scene, and resolve passes onto `enc` and leaves `enc.Finish()` and queue submission to the host.
- `session.Render(frame, target)` creates an encoder, encodes `frame`, and submits to the device queue for standalone offscreen texture views.
- `session.NewView()` creates a secondary `GPUSession` on the same device that shares compiled pipelines, bind group layouts, shaders, and uploaded geometry, Gaussian splat, texture, and environment/reflection panorama caches with `session` (through a borrowed-device `ntgpuimage.NewFromDevice` texture renderer and shared `Texture.View()` / `Texture.Sampler()` handles) while owning its own per-view uniforms, instance transforms, depth sort buffers, and `sceneTarget`, so multi-viewport (`Encode` on the same `CommandEncoder`) and multi-window rendering incur zero duplicate uploads or pipeline compilations.
- `session.Pick(scene, camera, frame, x, y, tolerance)` and `session.ReadDepth(frame, x, y, tolerance)` read the session's hardware depth buffer at `(x, y)` (searching within `tolerance` pixels when the center is background) to unproject the nearest surface into world space and accelerate picking on unindexed, procedural, or skinned meshes while warming static mesh BVH indexes in the background. Repeated depth queries reuse the pipeline for the active sample count across views that share GPU resources.
- `session.RenderToImage(frame)` and `session.RenderToImageInto(frame, dst)` render `frame` into a lazy borrowed-device offscreen target on the session's device and read the resolved pixels back into an `*image.NRGBA`, reusing every geometry, splat, texture, and pipeline cache held by the session for screenshots or multi-frame turntable captures.
- `target.Viewport` (`image.Rectangle`) resolves `frame` into a sub-rectangle of `target.Color` (such as a split-screen pane or picture-in-picture inset) while preserving pixels outside the rectangle; `frame.Width` and `frame.Height` match `Viewport.Dx()` and `Viewport.Dy()`.
- `target.Load` preserves existing pixels inside the resolved region and alpha-composites the 3D scene over them (for example, with `frame.Background = color.RGBA{0, 0, 0, 0}` and `frame.Environment = nil`).
- `session.Close()` releases only nt3d's pipelines, buffers, and textures, leaving the caller's `*wgpu.Device` open.
- A session can also draw what the host's own shaders make on its device, with no copy: see [Host GPU data](../host-gpu/).

Run `task gogpu` (or `task gogpu -- -demo water` for any of the 22 gallery demos, or `task gogpu -- -file scene.sog` for any `.glb`, `.gltf`, `.sog`, `.spz`, `.ply`, `.stl`, `.obj`, or `.3mf` file) in `examples/gogpu` for a complete native desktop application:
- **22 gallery demos & file viewer**: switch between all 22 gallery demos with `[` / `]` or the interactive top-left HUD dropdown menu (`M`), or drag and drop 3D model and Gaussian splat files directly onto the window.
- **Interactive 3D gizmo & orientation triad**: click to pick with `session.Pick` (with 3D callout labels, `DynamicLines`, and selection outlines), press `G` to cycle the 3D transform gizmo (`Translate` → `Rotate` → `Scale` → `Off`) and drag axes or the uniform-scale center handle to manipulate picked nodes, and click the top-right 3D Camera Orientation Triad (`+X`, `-X`, `+Y`, `-Y`, `+Z`, `-Z`) to snap the camera to cardinal views.
- **Lighting, post-processing, variants/LOD, capture & multi-view**: switch lighting presets (`L`/`F7`), environment skies (`E`/`F6`), shadows (`K`/`F8`), 4× GPU MSAA (`M`/`4`), supersampling (`S`), and GPU post-processing presets (`X`/`F12`: Studio, Bloom+ACES, SSAO, Cinema Warm, Reinhard), cycle glTF `KHR_materials_variants` colorways (`V` / `Shift+V`), toggle auto-collapsed multi-LOD `.glb` inspection vs raw hierarchy (`D` / `Shift+L`, with `-` / `=` / `0` adjusting `SetLODBias` and live `LODTierInstances` in the HUD), capture PNG screenshots (`P`/`F9`) or animated GIF turntables (`T`/`F10`) via `RenderToImage` / `RenderToImageInto`, and toggle the 2D HUD (`I`/`F1`), animation clips (`C`), Gaussian SH and splat budget controls (`H`, `U`/`Y`/`Z`), picture-in-picture sub-viewport (`F2`, or `V` when no variants are present), `Load` compositing (`B`/`F3`), and a second window sharing the same GPU device (`2`/`F4`).

**Software** draws the same picture on the CPU, with the same primitives, textures, and lighting. It's the fallback when there's no GPU, and it's slower: in interactive frames it thins out points, lines, and arrows, and the widget lowers its resolution, then switches to wireframe if frames are still too slow. `Snapshot` always draws everything. `RenderSoftware(frame)` also returns the depth buffer, for outlines or compositing done afterwards. Both its image and depth are independently owned.

Retain `NewSoftwareRenderer()` between image-only frames to reuse private depth storage; every returned color image is still independently owned. The renderer retains at most 4 MiB of depth scratch. Larger renders (including enlarged supersampled rasters) use temporary depth storage, and a render below one quarter of the retained capacity shrinks it. `Render` and `Close` serialize internally, so they may overlap. `Close` waits for the active render, releases scratch, is idempotent, and rejects later renders. Keep frame data immutable until `Render` returns. One-shot `Snapshot` and `RenderSoftware` calls do not retain scratch.

**Wireframe** draws terminal text with [ntcanvas](https://github.com/NimbleTerminal/ntcanvas), so it works in any terminal. Surfaces hide what's behind them. A coarse mesh draws its edges; a dense one draws its silhouettes, sharp creases, and contours instead, so a 1.5-million-triangle mesh is still a clean drawing, in about 50 ms. Heightfields draw as a lattice whose density adapts to their size on screen.

## How it looks

A scene's **look** is everything a frame shows that is neither a node nor the camera: `Background`, `Lighting`, `Fog`, the `Environment` with its strength, and `PostProcess`. The scene holds it, and every frame made from the scene starts out dressed in it:

```go
look := scene.Look() // a new scene has nt3d.DefaultLook()
look.Background = color.RGBA{16, 14, 20, 255}
look.Fog = nt3d.Fog{Near: 40, Far: 180}
look.Lighting.Ambient.Intensity = 0.4
scene.SetLook(look)
```

Set it once, where you build the scene, rather than on each frame after it is made. The sections below describe the settings by their `Frame` fields, which is where the renderers read them; `Look` has a field of the same name for each. A frame's own fields can still be changed after it is made, which changes that one frame: right for an effect that follows the camera, such as fog scaled to its distance. Lights placed in the scene with `SetNodeLight` are the scene's lights when it has any, and take the place of the look's `Lighting.Lights`; its ambient light applies either way. Positions in a look are in world space, and frames convert them when `Camera.Origin` is set.

**Lighting.** `Frame.Lighting` (or the widget's `SetLighting`) holds an ambient light and up to eight lights (`MaxLights`), shaded per pixel on both the GPU and in software. The ambient light blends from `Ground`'s color on surfaces facing down to `Sky`'s facing up; equal colors give even light. Each `Light` is a `DirectionalLight` (from `Direction` pointing *toward* the light, like the sun), a `PointLight` (from `Position`, fading to nothing at `Range`, or as 1/(1+d²) without one), or a `SpotLight` (shining from `Position` along `Direction`, with full intensity inside the half-angle `InnerAngle` and smooth quadratic falloff to zero at `OuterAngle`, both in degrees, `OuterAngle` above 0 and below 90 and 45 when zero), with an sRGB `Color` (zero means white) and an `Intensity` (zero means 1). Lights can also be attached directly to scene-graph nodes via `scene.SetNodeLight(node, light)` (-Z local forward, matching glTF `KHR_lights_punctual` and `SetNodeCamera`): `scene.SceneLights(nt3d.Root)` resolves up to `MaxLights` visible light nodes with their current world transforms, and `Scene.Frame` populates `Frame.Lighting.Lights` automatically when any are present. `DefaultLighting()` is a gray ambient and one white key light from above, front, and right. Unlit materials, points, lines, and overlays are never lit.

**Turning a light off.** A zero `Intensity` or `Strength` means the default, 1, so it cannot ask for none, and a value faded down to exactly zero would come back at full strength. Say none with a flag instead: `Light.Off` (the light gives no light and casts no shadow, and keeps its place in the list and its settings), `Ambient.Off`, `ReflectionProbe.Off` (the probe is passed over, so the next one that holds a surface lights it), and `EnvironmentBackgroundOnly` for the sky. Likewise `Bloom.NoThreshold` lets every pixel glow, which a zero `Threshold` cannot ask for.

**Shadows.** Both WebGPU and software draw two kinds. `Geometry.DropShadow` lays a soft black disc centered under the geometry, on the horizontal plane at the bottom of its world bounds, without needing a light. `Strength` sets its center darkness from 0 to 1 (zero disables it); `Radius` is in world units, or zero for the bounds' larger horizontal half extent. `FixedFloor: true` places the disc at world-space `FloorZ` (including zero), keeping it on the ground when an instance moves vertically. It still follows the instance horizontally, and does not create a visible floor mesh. Shared geometry gets one disc per instance. Valid geometry bounds are required. Drop shadows darken surfaces beneath the disc, including unlit ones.

For shadows cast by a light, set `Light.Shadows`: the first light with the flag casts, whether directional, point, or spot. Directional maps fit the visible scene orthographically; `SpotLight` maps fit a single 2048² perspective frustum to `OuterAngle` and the visible scene (bounded by `Range` when set); point lights use six 90-degree views around `Position`, bounded by the visible scene and optionally `Range`. All three use a small 3×3 depth filter for soft edges. Opaque and textured meshes, cutouts with their gaps, and boxes cast; lit surfaces receive, including transparent ones. Transparent meshes, points, lines, arrows, and overlays don't cast, and unlit surfaces don't receive. Animated and skinned meshes use their current pose. Only one light casts mapped shadows at a time; other lights and ambient illumination remain unaffected.

```go
geometry.DropShadow = nt3d.DropShadow{Strength: 0.5, FixedFloor: true, FloorZ: 0}
// Radius follows the bounds; the disc stays on world Z=0.
lighting := nt3d.DefaultLighting()
lighting.Lights[0].Shadows = true
frame.Lighting = lighting
// Or select a point light:
frame.Lighting.Lights = []nt3d.Light{{
    Kind: nt3d.PointLight, Position: nt3dmath.Vec3{X: 2, Z: 3},
    Range: 10, Shadows: true,
}}
```

Both kinds follow the instances drawn by the camera: a culled object loses its shadow, even when a drop disc's `Radius` would reach into view. Wireframe ignores both. In the [lights and forest demos](../demos/), `s` cycles through no shadows, drop shadows, and shadow maps. In lights, use `l` to select a point-light preset and `b` to lift the shapes above the fixed drop-shadow floor.

Point maps use six 1024² depth faces on the GPU and for complete software frames (24 MiB depth storage); interactive software can use smaller faces. Directional maps remain 2048², with smaller interactive software maps. Point maps cost six geometry passes and can show small filtering seams at face boundaries. The near plane is 0.0001 of the fitted far distance; setting a useful `Range` helps precision in very large scenes. Wireframe does not render shadows.

**Points.** `Geometry.PointStyle` sets how a geometry's points are drawn. `Shape` is `HardPoint`, the default, or `SoftPoint`, whose alpha falls off smoothly to its edge. `Units` is `PixelUnits`, the default (a `Radius` of 1 to 32 pixels at any distance), or `WorldUnits` (any positive radius, smaller farther away, between half a pixel and `MaxPointPixels` on screen). `Blend` is `OpaqueBlend`, the default; `AlphaBlend`, over what's behind by the color's alpha, with the geometry's points sorted farthest first each frame, together with every other alpha point geometry's; or `AdditiveBlend`, added to what's behind times alpha, so overlapping points glow. Blended points are hidden by nearer opaque surfaces but hide nothing themselves, and fog fades additive points out rather than tinting them. Points are never lit, and wireframe draws them as dots whatever their style. For animated particles, [`SetNodePoints` and `UpdateNodePoints`](../particles/) reuse GPU buffers and accept fixed bounds. `PointStyle.Texture` draws textured squares with grid-atlas selection through `Point.Frame`. The [particles demo](../demos/#particles) moves up to 100,000 points; `t` toggles atlas sprites. For sets larger than the view needs, [clustering](../clustering/) selects which points to draw each frame; the [point cloud demo](../demos/#point-cloud) zooms through a million.

**Linear light.** Frames from `Scene.Frame` light, blend, and average colors in linear light, decoding sRGB first and encoding the result, so light adds as it does physically. Surfaces turning away from the light dim gradually, and blended and smoothed edges keep their brightness instead of darkening. Hand-built frames work in encoded color unless they set `Frame.Linear`.

**Order-independent transparency (`Frame.OIT`).** Setting `Frame.OIT = true` (or `nt3dwidget.WithOIT(true)` / `SetOIT(true)`) switches `AlphaTransparent` meshes from per-object depth-slice sorting to McGuire & Bavoil Weighted Blended Order-Independent Transparency: WebGPU accumulates depth- and opacity-weighted premultiplied radiance into `RGBA16Float` alongside `R8Unorm` revealage (compatible with both 1× and 4× `MSAA`, shared across `GPUSession.NewView`) and software uses matching float accumulators, eliminating mesh-order popping on intersecting glass and multi-layer transparent shells in a single unsorted pass while sorted alpha particles continue to draw cleanly afterward. Wireframe ignores `OIT`.

**Anti-aliasing (`MSAA` and `Supersample`).** `Frame.MSAA` enables 4× hardware multisample anti-aliasing on WebGPU (`Renderer` and `GPUSession`, shared across `NewView`), smoothing triangle silhouettes, outlines, lines, boxes, and points at low fragment cost while preserving `Transmission` captures and `GPUSession.Pick` depth reads. Software and wireframe renderers ignore `MSAA`. `Frame.Supersample` (1 to 4) renders at that multiple of the frame's size and averages each block down to one pixel, also smoothing interior shader aliasing, thin fur strands, and alpha cutouts (at higher cost, especially in software). The two compose when both are set; points, lines, and overlays keep their pixel sizes.

**Post-processing (`Frame.PostProcess`).** `Frame.PostProcess` configures SSAO during lighting and an HDR effect chain before 2D `Overlays`, so HUD borders and reticles stay crisp and ungraded:

```go
frame.MSAA = true
frame.PostProcess = nt3d.PostProcess{
    SSAO:     nt3d.SSAO{Strength: 0.65, Radius: 0.35},
    Bloom:    nt3d.Bloom{Strength: 0.35, Threshold: 0.85, Radius: 1},
    Exposure: 0.2,
    ToneMap:  nt3d.ACESToneMap, // or nt3d.ReinhardToneMap, nt3d.NoToneMap
    Vignette: 0.35,
}
```

SSAO attenuates indirect diffuse and environment reflections; direct lights, emission, unlit geometry, fog, and overlays are unaffected. Material AO and SSAO use the minimum visibility instead of multiplying. Enabling SSAO adds an opaque geometry pass before shading; alpha-tested and deformed surfaces use the same draw paths as the final pass. Transparent and transmissive geometry does not supply AO depth.

- **WebGPU (`Renderer` and `GPUSession`)** runs the full chain in shaders on `RGBA16Float`: depth-reconstructed hemisphere `SSAO` with a separable depth-aware bilateral blur, soft-knee HDR `Bloom` across a five-level downsample/tent-upsample mip pyramid, linear `Exposure` (in stops, `2^Exposure`), `ToneMap` (`NoToneMap`, `ReinhardToneMap`, or filmic `ACESToneMap`), and `Vignette`, respecting `GPUTarget.Viewport` and `GPUTarget.Load`.
- **Software** provides a tiered CPU fallback: unclamped float accumulation preserves HDR highlights above 1.0 for exact `Exposure`, `ToneMap`, and `Vignette` on every frame, `Bloom` uses a fast quarter-resolution two-level tent pyramid, and `SSAO` runs only on complete frames (`Frame.Complete`, such as `Snapshot`) so interactive software pacing stays responsive.
- **Wireframe** ignores `PostProcess`.

**Fog.** `Frame.Fog` fades everything drawn in the scene toward a color (the background, by default), from `Near` to `Far` world units from the camera. Overlays and wireframe aren't fogged. The demos' `d` key scales it with the camera's distance.

**Clipping.** Geometry reaching behind the camera is cut at the near plane, on every renderer, so it stays drawn up close.

**Culling and frame statistics.** `Scene.Frame` sets `Frame.Cull = true`, which skips any geometry whose `Bounds` (widened for pixel-sized outlines, lines, points, and arrows) fall wholly outside the six clip planes. `frame.Stats()` returns a `FrameStats` summary (`Instances`, `VisibleInstances`, `DrawnInstances`, `Batches`, `Triangles`, `Lines`, `Points`, and per-tier `LODTierInstances` for `Scene.SetLOD` nodes) computed with the exact visibility, frustum-culling, shared-batching, and splat-budget rules the renderers use.

## Limits

- One geometry holds at most `MaxMeshTriangles` (932,067) triangles, so its records fit the 128 MiB storage binding WebGPU guarantees on every device (`DefaultBindingLimit`). Larger meshes are split across nodes, as the [mesh readers](../meshes/) do. A frame has no total limit beyond the GPU's memory. A capable device holds more: `nt3d.SetBindingLimit(bytes)`, or `nt3d.AdoptBindingLimit(renderer)` with the GPU renderer or a `GPUSession`, raises the limit every geometry is measured against, up to `MaxBindingLimit` (1 GiB), and `MeshTriangleLimit()`, `MeshIndexLimit()`, and `PointLimit()` give the counts in force; a geometry never holds more than `MaxPointIndex` (16,777,216) points, whatever the limit. Raise it once at startup, before anything is stored or decoded. The GPU renderer refuses a geometry its own device cannot hold with a frame error naming both sizes, so a limit raised past the device fails cleanly. In the browser the device holds the baseline until ntgpuimage can request the adapter's limits.
- Frames are at most 4096 × 2160 pixels, and textures 8192 pixels a side.
- Errors wrapping `ErrGPUUnavailable` mean the device itself (no adapter, failed setup). Other errors concern the frame, such as running out of memory, and a smaller scene may still render.

## Decorations

`DynamicLines` (with optional pixel `DynamicLineWidth`), `Overlays` (pixel rectangles), and `CellText` (wireframe labels) let a layer built on nt3d, such as a chart or `nt3dcamscene.AppendCameraPathOverlay`, add decorations to a frame without nt3d knowing what they mean. The widget's `WithFrameDecorator` adds them to each frame.

## Building frames by hand

Most programs should use `Scene.Frame`. A frame built by hand is a list of draws, and a draw needs only its geometry:

```go
frame := nt3d.Frame{
    Width: 640, Height: 480, Matrix: camera.Matrix(640.0 / 480),
    Lighting: nt3d.DefaultLighting(),
    Draws: []nt3d.Draw{
        {Geometry: ground},                                  // where it lies
        {Geometry: marker, World: nt3dmath.Translation(at)}, // moved
    },
}
```

Keep the geometry immutable, and change `Revision` when geometry changes and `TextureRevision` when textures do. A zero `World` is the identity, and a draw is shown unless it is `Hidden`.

For the GPU to cache draw by draw, give each one a nonzero `Revision` and a `Node` that is nonzero and its alone; change a draw's revision when its geometry or material changes. Without them, any change re-uploads the whole frame. Revisions must not collide with other frames sent to the same renderer, which `Scene` takes care of across scenes.

A frame a scene made is yours to edit before it is rendered: hide or show a draw, move it, drop it, add your own. Each of the scene's draws also carries what the scene knows about its geometry (that it was checked when stored, which part changed last), so to draw *different* geometry in a draw's place, replace the whole `Draw` with one holding the new geometry, and change `Revision`, rather than assigning to its `Geometry`.

Hand-built frames don't cull unless you set `Frame.Cull`, and then each geometry's `Bounds` must contain it.

**Environment.** Add a [gradient sky or image panorama](../environment/) with `Scene.SetEnvironment`. GPU and software share diffuse image-based lighting; wireframe shows a terminal sky background.

## 3D Gaussian splatting

`nt3dmesh.DecodePLY` recognizes uncompressed 3DGS PLY files and SuperSplat's
compressed PLY by their headers; `nt3dmesh.DecodeGaussianPLY` and
`nt3dmesh.DecodeCompressedPLY` each require their own. Niantic's compressed
SPZ format, about ten times smaller, decodes through `nt3d/mesh/spz` (or the
`formats` package), which registers `.spz` with `ReadFile`; PlayCanvas's SOG
decodes through `nt3d/mesh/sog` (or `formats`) the same way. The result is
ordinary scene geometry, so orbit, pan, zoom, node transforms, visibility,
fog, and renderer switching work as usual:

```go
model, err := nt3dmesh.ReadFile("scene.sog", nil) // or scene.spz
// Handle err, then install the cloud: one object, or slabs of a big one.
for i, o := range model.Objects {
	id, err := scene.SetGeometry(fmt.Sprintf("splats %d", i), o.Geometry)
}
```

Try `task gaussians`, or the **Gaussian splatting** gallery demo. Its original,
CC0 576-splat ring is embedded from `examples/demos/internal/demo/models/gaussian-ring.ply`.
Drag to orbit, scroll to zoom, and press `1`, `2`, or `3` for GPU, software,
or wireframe. Press `h` to compare DC and full SH color. The same PLY can be opened with `task meshes -- path/to/scene.ply`.

### Supported PLY subset

ASCII, binary little-endian, and binary big-endian files are accepted. One
`vertex` element must contain scalar `x y z`, `scale_0..2`, `rot_0..3`,
`opacity`, and `f_dc_0..2` properties, in any order. Following the
[reference 3DGS format](https://github.com/graphdeco-inria/gaussian-splatting/blob/main/scene/gaussian_model.py),
scales are exponentiated, opacity uses a sigmoid, and the w,x,y,z quaternion
is normalized. SH degree 0 through 3 is supported: `f_dc_0..2` plus zero,
9, 24, or 45 contiguous `f_rest_*` properties. PLY's channel-major values
are converted to point-major RGB coefficients. The renderer evaluates them
in the local camera-to-splat direction and adds 0.5; negative colors are
clamped before the normal sRGB/linear conversion, and colors above 1 keep
their headroom while splats blend, in both renderers, clamping once per
pixel at the end. Orthographic cameras use
parallel rays. Coefficients remain float32; opacity is quantized to eight
bits. Wireframe uses clamped sRGB8 DC color. Normals and unrelated scalar
properties are ignored. Incomplete SH bands, nonfinite coefficients,
`.splat`, and exposure metadata are not supported. PlayCanvas's compressed
PLY is detected by its header and described [below](#sog-and-compressed-ply).
Invalid/nonfinite attributes, zero quaternions, missing
properties, and activated scales outside `[1e-20, 1e6]` are rejected.

### SPZ

`nt3dspz.Decode` reads SPZ versions 2 and 3 (one gzip stream) and 4 (zstd
streams), unpacking its 24-bit positions, byte opacities, colors, log scales,
and quaternions (three signed bytes, or the "smallest three" packing from
version 3) into the same points the PLY decoder makes, and its byte SH into
`GaussianSH` for degrees 0 to 3. SPZ stores right-up-back coordinates, so
the decoder turns them to Z-up itself and ignores `Options.Up`; the Y-down
PLY captures need `--up=-y` in the demos, an SPZ of the same scene needs
nothing. Degree-4 SH and version 1 are refused; the optional extensions
block (a named coordinate system, quantization notes) and the antialiased
flag are ignored. `Options.MaxBytes` bounds the decompressed size. Niantic's
samples, at 786k and 933k splats, open as one slab each.

### Gaussian splats in glTF

`nt3d/mesh/gltf` reads [`KHR_gaussian_splatting`](https://github.com/KhronosGroup/glTF/tree/main/extensions/2.0/Khronos/KHR_gaussian_splatting), the ratified glTF extension that makes a `POINTS` primitive a splat cloud. It is how a tile of a [3D Tiles](../tiles3d/) tileset carries splats, and a `.glb` of splats loads like any other model:

```go
model, err := nt3dgltf.Decode(data, nil)
root, err := model.AddTo(scene, nt3d.Root, "capture")
```

The extension stores what a 3DGS PLY does, in plainer units, and the decoder reads it as written:

| Attribute | Stored as | Component types |
| --- | --- | --- |
| `POSITION` | glTF's own, Y-up | as any primitive, quantized included |
| `KHR_gaussian_splatting:ROTATION` | a unit quaternion, x, y, z, w | float, or normalized signed bytes or shorts |
| `KHR_gaussian_splatting:SCALE` | linear, zero or more (a PLY stores logarithms) | float, or unsigned bytes or shorts, normalized or not |
| `KHR_gaussian_splatting:OPACITY` | linear, 0 to 1 (a PLY stores a logit) | float, or normalized unsigned bytes or shorts |
| `KHR_gaussian_splatting:SH_DEGREE_l_COEF_m` | RGB coefficients, `2l+1` for degree `l`, in order of `m` | float |

The color at rest is `0.5 + 0.2820948 ×` the degree-0 coefficient, as everywhere else in nt3d (`ColorFromSHDC`). Degrees must be whole and without gaps: degree 0 alone, or 0 and 1, and so on to 3.

The cloud is finished as the other Gaussian decoders finish theirs: `Options.SHPalette` is applied, a cloud too large for one geometry is split into pieces, and each piece is clustered for [budgeted level of detail](../clustering/#gaussian-clouds) unless `Options.NoClusters`. So a splat tile behaves under `Frame.SplatBudget` as a `.spz` file does.

glTF is Y-up and nt3d is Z-up. The cloud turns with the scene, once: positions, the splats' axes, and the frame the harmonics are evaluated in, so a view-dependent color seen from the north is the one the file gives toward its own -Z. A node's rotation turns all three the same way. A test holds that the same cloud written as a Y-up PLY and as a glTF primitive decodes to the same geometry.

What is refused, and what is passed over:

- A splat primitive that is not `POINTS`, lacks an attribute, has attributes of different counts, a negative scale, an opacity outside 0 to 1, or a degree with coefficients missing is an error that names the fault.
- A `kernel` other than `ellipse` is not drawn as splats. The primitive is shown as plain points, which the extension allows a renderer that does not know it, and `Model.Warnings` says so.
- `colorSpace` `lin_rec709_display` is drawn as display sRGB, with a warning: harmonics are a sum and cannot be converted exactly.
- A primitive whose attributes are left to a compression other than SPZ is an error that names it.

**Compressed with SPZ.** A splat primitive may keep all its data in one [SPZ](#spz) payload in a buffer view, about a tenth the size, with accessors that describe the result and hold nothing. The decoder reads the payload with the SPZ decoder's own `nt3dspz.Unpack` and places and finishes the cloud as above, so a compressed tile and an `.spz` file of the same bytes give the same cloud. All of SPZ versions 2 through 4 are read. Splats count against `Options.MaxBytes`, compressed or not, once for each place their mesh is shown.

The compression extension is still a draft at Khronos, so its name has moved. These are read, and accepted in `extensionsRequired`:

| Name | Where |
| --- | --- |
| `KHR_gaussian_splatting_compression_spz_2` | inside `KHR_gaussian_splatting`'s own `extensions`: the current draft |
| `KHR_gaussian_splatting_compression_spz` | the same place: the name the draft's examples use |
| `KHR_spz_gaussian_splats_compression` | on the primitive: the draft before the ratified extension |

One thing in the draft is disputed, and nt3d takes a side: **the payload's stored values are read as they are, as coordinates in glTF's frame, and nothing is flipped.** SPZ stores right-up-back, which is glTF's right-handed Y-up, and CesiumJS reads tiles this way (it unpacks with the coordinate system unspecified). The draft's text asks instead for SPZ's left-up-front conversion, which negates X and Z. A writer of tiles for nt3d packs without a coordinate conversion; one that packs "from left-up-front" stores X and Z negated, and nt3d shows such a tile turned half way round. If the ratified text settles on the conversion, the reading changes in one function.

### SOG and compressed PLY

SuperSplat writes PlayCanvas's compressed formats: SOG version 2 as a `.sog`
bundle (a zip of `meta.json` and lossless WebP images) or as a folder holding
an unbundled `meta.json` and its images, and a compressed PLY. Legacy SOG
version 1, which has no `version` field, decodes too. `nt3dsog.Decode` reads
a bundle, or a `meta.json` whose images come through `Options.Open`, which
`ReadFile` sets for you. `ReadFile` recognizes `.sog` by its extension and an
unbundled `meta.json` or a zip holding one by its content. `DecodePLY`
detects compressed PLY, and `DecodeCompressedPLY` requires it. Both store
the coordinates of the PLY they were made from, so `Options.Up` applies as
it does for PLY.

SOG's means are 16-bit values in a log domain; scales and DC color are
256-entry codebooks; quaternions use the "smallest three" packing; opacity is
sh0's alpha. Higher-order SH is a palette of up to 64k centroid sets, with a
16-bit label per splat, which the decoder keeps as a palette (see [SH
palettes](#sh-palettes)); that palette is lossy, so a SOG's higher-order SH is
approximate by construction. `Options.SHPalette` can expand it to per-splat
coefficients instead. Version 1 uses linear min/max ranges in place of the codebooks. Early
exports of either version omit the palette size and band count, which the
centroid image then supplies. A compressed PLY is chunks of 256 splats that bound their positions, scales, and
optionally colors; each splat packs an 11-10-11 bit position and scale, a
2-10-10-10 rotation, and 8-bit color and opacity, with optional 8-bit SH in an
`sh` element. All of it becomes the same points and `GaussianSH` as the PLY
decoder makes.

SOG's `model` tag (`antialiased`, `2dgs`) and the PLY `SplatRenderMode`
comment are ignored. `Options.MaxBytes` bounds a compressed PLY's input
bytes, and a SOG's files plus its decoded images (`width × height × 4` bytes
each). `.splat` and `.ksplat` remain unsupported.

### SH palettes

A splat's view-dependent color is up to 16 RGB spherical-harmonic coefficients, 48 bytes at degree 3 even when stored compactly, and most captures use far fewer distinct sets of the 15 bands above the first than they have splats. A palette shares them. `Geometry.GaussianSHPalette` (an `*SHPalette` holding a degree and `Count()` centroids of `Stride()` RGB coefficients each) and `Geometry.GaussianSHLabels` (a `uint16` centroid per splat) replace the per-splat bands: with a palette, `GaussianSH` holds just the first coefficient, the DC, one RGB per splat, and a splat's color is its DC plus its centroid's bands. A palette holds at most `MaxSHPaletteCentroids` (65,536) centroids. Both renderers draw it, `PointStyle.SHDCOnly` shows the DC alone, and `nt3d.ExpandSHPalette(&g)` turns a geometry back into per-splat coefficients, leaving the palette for other geometries to keep sharing.

`nt3dmesh.Options.SHPalette` chooses what the decoders hand back:

| Mode | Result |
| --- | --- |
| `SHPaletteKeep` (the default) | A SOG's palette stays a palette; PLY, compressed PLY, and SPZ give per-splat coefficients, and nothing is built. |
| `SHPaletteBuild` | Those three get a palette built at load, on the whole cloud before it is split, with `DefaultPaletteOptions()`. A SOG keeps its own. |
| `SHPaletteExpand` | Per-splat coefficients for every format, a SOG's included, as before palettes existed. |

Decoders apply the mode once the cloud is complete and before `PointPieces` splits it, so every piece shares one palette. `nt3dmesh.GaussianModel` does that for them, and for a decoder of your own; `nt3dmesh.ApplySHPalette(&g, &options)` is the step by itself. To build a palette yourself, call `BuildSHPalette(ctx, &g, nt3dmesh.DefaultPaletteOptions())`. It trains two-level k-means on a subsample of at most `DefaultSubsample` (262,144) splats, `DefaultCoarseCentroids` (256) coarse cells and then centroids within each, assigns every splat, and reports the centroids made and the RMS error per band coefficient. Set `Centroids`, `Iterations`, `Workers`, `MaxRMSError` (the report's `MetBudget` says whether it was met), or `Progress` in `PaletteOptions`; zero values mean the defaults. A cloud with no more distinct band sets than `Centroids` gets exactly those sets, with no error. On an Apple M5 Max, a million random degree-3 splats build 65,536 centroids in about 2.5 s with an RMS error of 0.227 against an input whose own RMS is 0.289; uniform random coefficients are the worst case, and real captures cluster far better.

`BuildSHPalette` never writes into the slices it is given, and it changes its geometry only on success, so it can run beside a scene that is drawing the original: copy the geometry, build on a goroutine, and swap the result in. To pay the build once, `nt3d-palette` writes the palette to a SOG bundle that later loads keep (see [Preprocessing splats](../meshes/#preprocessing-splats)).

```go
g2 := g // Shares g's slices; the build replaces g2's fields, not their contents.
go func() {
	report, err := nt3dmesh.BuildSHPalette(ctx, &g2, nt3dmesh.DefaultPaletteOptions())
	if err == nil {
		scene.SetNodeGeometry(id, g2) // From your update loop, not the goroutine, if it owns the scene.
	}
}()
```

A palette changes what the GPU holds. Compact SH goes from 48 bytes a degree-3 splat to 5 (3 for the DC and 2 for the label), plus a palette of 45 bytes a centroid, 2.9 MB at 65,536: a million splats' SH shrinks from 48 MB to 5 MB plus up to 2.9 MB. `Precise` goes from 192 bytes a splat to 14 (12 for the DC and 2 for the label), plus 180 bytes a centroid, 11.8 MB at 65,536. The palette is quantized as compact SH is, so a built palette is also approximate: the RMS error above is before that.

The scene operations know about palettes. `MergeGeometry` keeps a palette when its inputs share it, the same `*SHPalette` or a byte-identical one, and expands them otherwise. `Clip`, `TransformGeometry`, point updates, and `nt3dmesh.PointPieces` carry the labels, and pieces share the palette. A paletted splat has one stored coefficient, so `nt3d.MaxGaussians(1)` bounds a paletted cloud's pieces. Try it in `task meshes -- scene.spz`: `w` builds a palette for every piece in the background, with progress in the status line, then swaps it in; pressing `w` again swaps the originals back, and pressing it during the build cancels it.

### Budgeting splats

A capture can hold millions of splats, most too small to see at once. The decoders cluster each cloud at load (see [Gaussian clouds](../clustering/#gaussian-clouds)), and every frame draws a budgeted subset: clusters outside the view are dropped and the rest are thinned by their projected size, with the remaining splats enlarged to keep their coverage. Clustered plain alpha-blended point clouds (`HardPoint`, `SoftPoint`, and sprites with `Geometry.Clusters`) participate in the same selection and scale their radius by 1/√f when thinned. Splats and clustered alpha points are shared out under `Frame.SplatBudget`, one million (`DefaultSplatBudget`) when zero; a negative budget draws every splat, and `Scene.SetSplatBudget` sets it for the scene's frames and redraws the widget. `Frame.SplatSelection` returns how many splats the frame draws and how many its clouds hold, exactly what the renderers draw.

```go
scene.SetSplatBudget(250_000)
f, err := scene.Frame(camera, width, height)
drawn, resident := f.SplatSelection()
```

The GPU keys only the selected prefixes, so the sort and the draw cost follow the budget, not the capture's size. Whole `Render` times with readback on an Apple M5 Max (`NT3D_GPU_BENCH=1`):

| Frame | ms |
| --- | --- |
| 1M splats, unbudgeted | 7.2 to 7.5 |
| 2.5M splats, unbudgeted | 16.5 |
| 2.5M splats, clustered, default budget (1,004,804 drawn) | 11.2 to 11.4 |

The budgeted frame costs more than the 1M one for two reasons. Scaling the thinned clusters' axes to keep their coverage costs about 1 ms (forcing the scale to 1 took the frame from 11.0 to 10.2 ms); the rest is gathering points through the cluster order out of the full buffers, which storing points in cluster order at upload would fix (see the roadmap). Frames also skip revalidating geometry a scene stores: `SetNodeGeometry` certifies points and clusters once, so `Render` does not walk every point each frame (a 2.5M-splat frame took 67 ms before and 17 now, and a 1M frame 28 ms before and 7 now). Clustering 2.5M points at load takes about 400 ms.

Try it in `task gaussians` or `task meshes -- scene.spz`: `u` halves the budget, `y` doubles it, `z` restores the default, and the status shows the splats drawn of those loaded.

### Patching a cloud

A mesh drawn over a splat cloud sorts against it as one object, which is wrong wherever splats lie both in front of and behind it. `GaussianCloud` puts a mark into the cloud itself, as splats, so it sorts splat by splat with its surroundings, and can be taken out again.

```go
cloud, err := nt3d.NewGaussianCloud(model.Objects[0].Geometry)
splats, err := nt3d.BuildFlatGaussians(nt3d.FlatGaussians{
	Image:  mark,                    // texels under the alpha cutoff are left out
	Center: nt3dmath.Vec3{Y: -0.5},  // on the surface
	Normal: nt3dmath.Vec3{Y: -1},    // out of the surface
	Up:     nt3dmath.Vec3{Z: 1},
	Width:  2, Height: 2,
})
patch, err := cloud.Insert(splats)
err = scene.SetNodeGeometry(node, cloud.Geometry())

cloud.Remove(patch)
err = scene.SetNodeGeometry(node, cloud.Geometry())
```

- `BuildFlatGaussians` makes one thin splat for each cell of a grid over the image (`Columns` by `Rows`, by default the image's size up to 64 a side). It is placed as a [decal](../shapes/#decals) is, by `Center`, `Normal`, and `Up`.
- Every length is in the scene's units. The splats are sized from the grid, so the same patch is the same shape in a scene measured in millimeters or in kilometers. `Thickness` is their sigma along the normal; zero means an eighth of the smaller grid cell.
- A cloud is not part of the scene: after each `Insert`, `Remove`, or `ClearPatches`, give `cloud.Geometry()` to the scene again.
- `Insert` takes any Gaussian points, not only those `BuildFlatGaussians` makes. No points is an empty patch, so an image with nothing opaque needs no special case.
- A cloud with SH gives each inserted splat a view-independent color from its `Point.Color` (`SHDCFromColor`). A cloud with an SH palette keeps it, and the palette you passed is not changed.
- When the base cloud has `Clusters`, `Geometry()` keeps them intact, builds clusters for each non-empty patch once in `Insert`, and appends new patches onto tail buffers without copying the base splats, so [budgeted level of detail](#budgeting-splats) stays active across captures of millions of splats.

### Rendering and limits

Gaussians extend `Point` with three local one-sigma `GaussianAxes`, using
`PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend}`.
Set a positive `Radius` for point validation; Gaussian rendering uses the axes.
Node and baked affine transforms rotate and scale the axes. GPU rendering
reuses the point quad and auxiliary sprite buffer. Every frame the GPU sorts
the centers of **every alpha-blended point geometry together**, with a radix
sort in compute shaders, and draws them far to near. Depth runs from the
near plane to the far end of the frame's blended geometries, and is
quantized by its square root, so finer near the viewer. Within a geometry the
order follows a 16-bit depth.

**Gaussian clouds are ordered as one.** Every untextured Gaussian cloud of a
frame is keyed together, so the clouds of one capture, such as the tiles of
a streamed tileset or the slabs of a big cloud, blend splat by splat to that
16-bit depth, with no seam where two meet. The GPU does it by resolving each
selected splat once a frame in a compute pass (its position, its ellipse on
screen, and its color with harmonics evaluated: 32 bytes a splat) and
drawing all the clouds from that with one draw a depth slice. A cloud costs
no draws of its own, so a frame of 64 splat tiles draws faster than it did
with a slot each. Should the splats selected in a frame not fit one binding
at 32 bytes each (about 4.2 million at the default limit, more once
`SetBindingLimit` raises it), the clouds go back to a slot each, as below,
in both renderers.

Between other geometries (plain points and sprites, each with a slot of its
own), and against transparent meshes and additive points, the order is
accurate to one of 64 depth slices; a transparent mesh or an additive
geometry falls in the slice of its bounds' center and draws before the alpha
points of that slice, and geometries whose points fall in the same slice
draw one after another. The software renderer orders points by the same
slices and keys. A frame can hold at most 4095 alpha point geometries; more
are refused. Each slot costs an indirect draw a frame for every slice its
bounds span (all 64 unless the frame culls by its bounds, as `Scene.Frame`'s
do), so draw cost grows with the number of plain point and sprite
geometries: keep emitters in a handful of geometries, not one per particle.

GPU and software project covariance with the perspective/orthographic
Jacobian and evaluate `exp(-r²/2)` on three-sigma ellipses. Both use a 0.3
pixel-squared variance floor, a 256 logical-pixel maximum support radius,
and a 0.99 peak opacity cap. They depth-test against opaque geometry without
writing depth. Splats retain captured, view-dependent appearance; these SH coefficients are
not relightable materials. Splats are self-colored/unlit, receive fog, and use the normal
linear-color and supersampling paths. They do not cast lighting shadows.
Centers outside the near/far planes are discarded; large splats can therefore
pop when their centers cross a plane. This is a first-order projection and
center-depth ordering, not exact volumetric integration.

Software renders every Gaussian with the same sort and ellipse math, even in
interactive frames; it can be slow for large clouds or heavy overlap.
Wireframe draws the existing sampled point centers (up to about 2,000), without
ellipse shape or alpha. Start with **up to 10,000 splats on GPU** and **about
1,000 in software** for interactive use; these are conservative starting
budgets, not measured frame-rate guarantees. Coverage, resolution, and
supersampling matter as much as count. The hard limit is the storage binding,
per buffer of one geometry: the 128 MiB WebGPU guarantees unless
`SetBindingLimit` raises it (see [Limits](#limits)). The GPU stores splats
compactly by default: axes as half floats (24 bytes a splat) and each
spherical-harmonic channel as one byte at SPZ's quantization, the color byte
for the first coefficient and `(b-128)/128` for the bands, which clamp to
±1 as they do in SPZ. `PointStyle.Precise` keeps the float records the
software renderer draws, 48-byte axes and 12 bytes a coefficient, for splats
that must not be quantized. Compact axis components are half floats: magnitudes
from about 6e-5 to 65504 local units keep 2⁻¹¹ relative precision, a component
beyond 65504 clamps (which bends the axis), and one below about 3e-8 becomes
zero. The first coefficient saturates beyond about ±3.33, a base color outside
roughly −0.44 to 1.44. Scenes in unusual units, like millimetres with 65 m
background splats or kilometres with millimetre splats, or with extreme colors,
should set `Precise`. `nt3d.MaxGaussians(n)` gives the most compact
splats with `n` SH coefficients each at the limit in force (at the default,
2,796,202 at degree 3, 4,971,026 at degree 2, 5,592,405 at degree 0 or 1 or
without SH), and `nt3d.MaxPreciseGaussians(n)` the most with `Precise`
(699,050 at degree 3, 2,796,202 without SH). A larger cloud is [split into slabs](../meshes/#staying-safe-with-big-or-hostile-files).
The decoders split at the compact limit; to draw a decoded cloud `Precise`, set
`PointStyle.Precise` on each object's geometry and pass it through
`nt3dmesh.PointPieces` again, which re-splits at the precise limit.
Gaussian input obeys `Options.MaxBytes` (256 MiB by default).
A compact splat takes 44 GPU bytes (a 20-byte point record and 24 bytes of
axes), plus a 64-byte header per geometry, plus 3 bytes per RGB coefficient, 92 bytes at degree 3; a precise one
takes 68 plus 12 per coefficient, 260 at degree 3. A million degree-3 splats
take about 92 MB compact and 260 MB precise. With an [SH palette](#sh-palettes)
a splat holds 5 bytes of SH compact (49 in all, plus 45 bytes per centroid)
and 14 precise (82 in all, plus 180 per centroid), so a million paletted
splats take about 49 MB plus up to 2.9 MB compact. SH uses a separate buffer,
keeping each storage buffer within the binding limit even at the hard
count limit. The frame-wide sort adds 16 bytes per alpha point drawn in a
frame (two key and two index buffers), shared by all geometries and kept
between frames at the most a frame has needed, plus about 17 KiB a geometry
for its run table. On an Apple M5 Max through Metal, one geometry of a million
splats (640×360, camera inside a 10×10×2 slab) takes about 18 ms a frame, and
2.5 million splats about 43 ms, each a whole `Render` call: sort, draw, and
reading the image back to the CPU
(`NT3D_GPU_BENCH=1 go test -tags webgpu -run TestGPUSortMillion -v .`); these
depend on the GPU and on how much the splats overlap. For larger captures,
cluster-based [splat budgeting](#budgeting-splats) keeps sort and draw cost
proportional to `Frame.SplatBudget`, and
[`GPUSession.SetReleaseCPU`](../host-gpu/#releasing-cpu-copies-setreleasecpu)
reclaims the CPU point and SH arrays once uploaded.

`Geometry.GaussianSH` is an optional flat slice with 1, 4, 9, or 16 RGB
coefficients per point. Nil keeps ordinary point color behavior.
`PointStyle.SHDCOnly` evaluates only the first coefficient, making comparisons
possible without discarding data. Point updates preserve coefficients; use
`SetNodeGeometry` to replace them. `TransformGeometry` preserves the original
SH coordinate frame even under nonuniform scale. `MergeGeometry` requires
matching coefficient counts and SH coordinate frames. Coordinate conventions
are shared with `nt3dsh`; point color alpha remains the opacity.

## Spherical-harmonic lighting

The `nimbleterminal.dev/nt3d/sh` package (named `nt3dsh`) provides a shared
orthonormal real-SH basis through degree 3, projection, evaluation, rotation,
and diffuse convolution. `WGSL()` generates a shader evaluator from the same
polynomial definitions used by Go. RGB coefficients are color-space agnostic;
use **linear radiance** for lighting. No gamma conversion, clamping, or 3DGS
0.5 offset is implicit in this math package.

All image environments now use degree-two diffuse SH (nine RGB coefficients).
`NewSHEnvironment` also accepts coefficients directly, with an automatically
generated sky. Diffuse illumination retains HDR coefficients; the generated
sky is a clamped 128×64 sRGB image. `Environment.DiffuseSH` returns a copy of
the convolved coefficients for inspection or use elsewhere.

```go
radiance, err := nt3dsh.Project(2, func(d nt3dmath.Vec3) nt3dsh.RGB {
    warm := max(float32(0), d.X)
    return nt3dsh.RGB{0.1 + warm, 0.1 + 0.5*warm, 0.2}
})
// Handle err. Rotate the incoming lighting around world Z.
rotated, err := nt3dsh.Rotate(radiance, nt3dmath.RotationZ(math.Pi/4))
// Handle err; NewSHEnvironment applies diffuse convolution itself.
environment, err := nt3d.NewSHEnvironment(rotated)
// Handle err, then install on the scene.
scene.SetEnvironment(environment)
```

`nt3dsh.Diffuse` applies the clamped-cosine band factors divided by pi, so a
constant unit environment gives unit diffuse lighting. Evaluate the result
at a surface normal and multiply by albedo. It models broad diffuse lighting,
not sharp specular reflections, visibility, or shadows. Direct lights and
shadow maps remain available alongside it. SH can represent a probe's
lighting, but probe placement, baking, interpolation, and spatial occlusion
are not implemented.

Run `task lights` and press `h` to select the **SH studio** preset and rotate
it by 30° per press. The ordinary surfaces respond to the rotated environment.
Run `task meshes -- --up=-y /tmp/blackjacket_geofront.ply` for the downloaded
jacket, and press `h` to compare its captured full-SH appearance with DC-only.
For snapshots, `--sh-dc` selects the DC-only version. The two uses share the
basis math but evaluate different quantities: viewing direction for splats,
surface normal for diffuse illumination.

## Immersive WebXR

Call `nt3dwebxr.Open` from a WASM goroutine and keep the display for the lifetime of the page. Serve `webxr/session.js` as an ES module. From a user gesture call its `enterVR({step, eye, depthNear, depthFar, ended})` function over trusted HTTPS or localhost. It requires an immersive WebXR session and WebGL 2.

`step(dt, selecting)` advances the simulation once per tracked frame. In `eye(name, pose, projection, w, h)`, use the anchor camera's `WebXREye` with the two column-major matrices, ask the display for its render `Size`, take a scene frame, and return the canvas from `Display.Render`. Pass all 16 projection coefficients from the view. The eye camera preserves calibration terms, including shear, and converts WebGL depth to the renderer's depth convention. The presenter stretches each canvas across its original compositor viewport. The display scales both render dimensions together to fit the engine's pixel budget and the GPU's maximum texture dimension. A temporarily empty viewport is skipped. Tracking uses metres, +Y up, and local −Z forward. The anchor maps that space into the scene. Keep the anchor's heading independent of head rotation for vehicle controls.

WebGPU renders into two canvas surfaces that share geometry and pipelines. The presenter samples the canvases through WebGL into the XR layer. Without a WebGPU adapter the display draws smaller software images and the compositor scales them to fit. Call `Close` when the page releases the display.
