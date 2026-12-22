---
title: "Host GPU data"
weight: 75
---

# Host GPU data

A [`GPUSession`](../rendering/#host-owned-gpu-targets-gpusession) draws on a device its host owns, so it can draw what the host's own shaders make, with no copy through the CPU: a texture the host computes or draws, sampled in place, and boxes whose records and count the host's compute shaders write; and it can ask the GPU what its frame shows at a pixel, GPU boxes included.

## External textures

`NewExternalTexture(view, format, fallback)` makes a `Texture` whose GPU contents are a host-owned `*wgpu.TextureView` on the session's device: a compute result, a 2D canvas, a video frame. It goes wherever an image texture does (`Material.Texture`, `Material.Emission.Map`, `PointStyle.Texture`, billboards and labels) and is sampled in place, with no upload. Its view's texture needs `TextureUsageTextureBinding`.

```go
ext, err := nt3d.NewExternalTexture(view, gputypes.TextureFormatRGBA8Unorm, fallback)
if err != nil { return err }
scene.SetGeometry("ground", nt3d.Geometry{ /* … */ Material: &nt3d.Material{Texture: ext}})

// Later, at a new size, or a new view of the same texture:
err = ext.SetExternalView(newView, gputypes.TextureFormatRGBA8Unorm)
```

A view nt3d decodes (`RGBA8Unorm`, `BGRA8Unorm`) must be the fallback image's size, since the decoded copy is sized from it. A view sampled in place (the sRGB formats and `RGBA16Float`) may be any size: the session samples it by texture coordinate, so a 1×1 fallback serves a view of any size, and `SetExternalView` can swap in a view of another size, as a host resizing a panel does. The fallback is then only what non-session renderers and `image.Image` access see. A nil view, another format, or a missing or empty fallback is `ErrExternalTexture`.

**Colors.** Colors follow `NewTexture`'s convention: texels are sRGB-encoded and filtered in linear light, so an external texture and `NewTexture` of the same pixels render alike, to within one level.

| View format | Texels hold | How the session samples it |
| :--- | :--- | :--- |
| `RGBA8UnormSrgb`, `BGRA8UnormSrgb` | sRGB-encoded bytes | In place; the hardware decodes before filtering, as for nt3d's own image textures. |
| `RGBA8Unorm`, `BGRA8Unorm` | sRGB-encoded bytes | Each frame, a decode pass copies the view, one fragment a texel, into an nt3d-owned `RGBA8UnormSrgb` texture (decoding, then re-encoded on store: the same bytes), which is sampled as above. It costs, every frame that draws the texture, one extra render pass over the whole texture with the barriers around it, and a second texture of its size. It exists for compute-written 8-bit views; if the cost matters, give an `RGBA8UnormSrgb` view of the same texture (created with that view format) or an `RGBA16Float` one, which skip it. |
| `RGBA16Float` | Linear light | In place. |

Compute shaders cannot store to sRGB formats, so a host computing a texture writes `RGBA8Unorm` (sRGB-encoded values) or `RGBA16Float` (linear values). The declared format must be the view's actual format. nt3d checks it against the view's texture where it can, but a view mislabelled as its sRGB or non-sRGB sibling cannot be detected, and samples with the wrong transfer curve.

**Mipmaps.** nt3d makes none: a single-level view is sampled full size at any distance. A host wanting mipmaps fills the levels of a view that is sampled in place, and the sampler filters between them; the decoded copy of a unorm view has level 0 alone. External textures take no anisotropic filtering.

**Renderers.** Only `GPUSession` (and its `NewView`s) samples the view. `NewGPURenderer` owns a device of its own, so it uploads the fallback image as an ordinary texture; the software and wireframe renderers, picking through `AlphaCutout` materials, and `image.Image` access also use the fallback. Every texture use other than those above takes the fallback or refuses the texture: an environment map, or anything else built from the texture as an `image.Image`, reads the fallback's pixels; fur, flow maps, and procedural textures make textures of their own; and normal and ORM maps must be `NewNormalMap`'s and `NewORMMap`'s linear data, so geometry validation rejects an external texture there.

**When the view is read.** Each `Encode` reads the texture's current view, so a frame shows the view current when it is encoded, not when `Scene.Frame` made it. A session keeps a sampler (and, for a unorm view, the decoded copy) for each texture, view, format and addressing it draws, and the material bind groups over them, keyed by the views they hold.

### A video

In a page, a video's current frame goes into such a texture on the GPU with `gogpu/wgpu`'s `Queue.CopyExternalImageToTexture`, which is WebGPU's `copyExternalImageToTexture`: the frame never passes through WebAssembly memory. The source is the page's `<video>` element as a `js.Value` (a camera's stream, a file, a canvas, an `ImageBitmap`):

```go
tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
    Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
    MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D,
    Format:        gputypes.TextureFormatRGBA8UnormSrgb, // sRGB: sampled in place
    // The browser draws the frame into the texture, so it is a render
    // attachment as well as a copy's destination.
    Usage: wgpu.TextureUsageCopyDst | wgpu.TextureUsageRenderAttachment | wgpu.TextureUsageTextureBinding,
})
view, err := device.CreateTextureView(tex, nil)
texture, err := nt3d.NewExternalTexture(view, gputypes.TextureFormatRGBA8UnormSrgb, fallback)

// Each frame, before the session encodes:
err = device.Queue().CopyExternalImageToTexture(
    &wgpu.CopyExternalImageSourceInfo{Source: video},
    &wgpu.CopyExternalImageDestInfo{Texture: tex},
    &wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
)
```

- The call exists only in a browser build (`GOOS=js GOARCH=wasm`), as `js.Value` does.
- A video with no frame to give yet makes the copy an error carrying the browser's exception; skip that frame and draw what the texture holds.
- A video changes size: a phone's camera turns with the phone. Read `videoWidth` and `videoHeight` each frame and make the texture again when they change, releasing the old one once the frames that drew it are submitted.
- A phone's camera, copied straight from its video element, arrives turned in Safari: an iPhone held upright reports a 480×640 video and copies the sensor's frame without the rotation the element applies when it shows it (seen on an iPhone 17 Pro Max, Safari 27.2). Draw the video into a 2D canvas its size each frame, which does apply the rotation, and copy from the canvas; it costs one more draw of the frame on the GPU. `examples/video` does this for a camera, and `&direct` in its address copies the element itself, to compare.
- A file from another origin can be copied only when that origin allows it (`crossOrigin` on the element, and the server's headers).

`examples/video` does all of it on the host: `task build-video-web`, then the page shows a stream it animates itself, the camera with `?camera` (`&front` for the one facing the user), or a file with `?video=URL`; `?canvas` sends any of them through a 2D canvas, as a camera's frames go. `task video` runs the same scene in a window, where there is no video element and the picture is one the app paints and uploads.

On native iOS and iPadOS (`GOOS=ios`), `h.Device().HAL().Metal.Device` already exposes the underlying `id<MTLDevice>` needed for `CVMetalTextureCacheCreateTextureFromImage` over an AVFoundation or ARKit `CVPixelBuffer`, and `NewExternalTexture` already samples `BGRA8UnormSrgb` and `RGBA8UnormSrgb` views in place. What `gogpu/wgpu` v0.35.7 does not yet expose is a constructor wrapping an external `id<MTLTexture>` as a `*wgpu.Texture` / `*wgpu.TextureView`; until that small wrapper is added to `wgpu`, an iOS app copies locked `CVPixelBuffer` bytes into a `BGRA8UnormSrgb` `wgpu.Texture` with `Queue.WriteTexture` (one unified-memory copy on Apple Silicon).

## GPU boxes

`Geometry.GPUBoxes` draws boxes whose records live in a host-owned storage buffer on the session's device, with their count in a host-owned indirect buffer, both written by the host's compute shaders. The session draws them through its ordinary box pipeline, binding `Records` in place of the geometry's uploaded items, with no copy.

```go
gb := &nt3d.GPUBoxes{
    Records:  records,  // BufferUsageStorage; at least Capacity·GPUBoxRecordBytes bytes
    Indirect: indirect, // BufferUsageStorage; {vertexCount, instanceCount, firstVertex, firstInstance} at offset 0
    Capacity: 4096,
    Bounds:   nt3dmath.AABB{Min: lo, Max: hi}, // every box the buffers may hold, in local space
}
id, err := scene.SetGeometry("boxes", nt3d.Geometry{GPUBoxes: gb})
```

**Records.** A record is nt3d's own box record, `GPUBoxRecordBytes` (48) bytes: `a = (min.xyz, 1.0)`, `b = (size.xyz, bitcast<f32>(datum))`, `color = (r, g, b, 0)`, the color sRGB-encoded in 0..1 (as `Box.Color`'s bytes over 255; the shader decodes it). The box shader ignores `b.w`; the datum is kept there, bit for bit, NaN patterns included. `color.w` must be 0: the box shader reads it as the index of the record's instance transform slot (as for every nt3d box record), and a GPU box draw binds one slot, the node's, at index 0; any other value reads past the transforms. `GPUBoxRecordWGSL` declares `struct GPUBoxRecord` and `pack_gpu_box(min, size, rgba_srgb, datum) -> GPUBoxRecord`, which writes `color.w = 0`, for host shaders to include; it declares no other names, so a host shader may have its own `Item`.

**The count.** The host's `Indirect` buffer holds draw arguments at offset 0, but the session never draws from it. Each frame, before its shadow and scene passes, one compute pass writes, for every GPU box draw, the whole tuple `{36, min(instanceCount, Capacity), 0, 0}` into an indirect buffer the session owns (one per draw, reused across frames), reading only `instanceCount` (word 1) of the host's; after it, the same buffer holds one record for each of the eight [GPU pick](#gpu-picking) columns, `{36, min(instanceCount, Capacity), column<<28, 0}`, 144 bytes in all. A count past `Capacity` draws `Capacity` boxes, so the draw never reads past the records bound; a wrong vertex count, or a nonzero first vertex or first instance, which would break the shader's fixed corner indexing or shift records past the capacity, is ignored. `Indirect` therefore needs only `BufferUsageStorage` (for that pass to read it), and `Records` `BufferUsageStorage`; `GPUBoxes.Validate` checks those usages, `Records` holding `Capacity·48` bytes, `Indirect` 16, `1 ≤ Capacity ≤ GPUBoxLimit()` (`MaxBindingLimit / 48`, about 22.4 million records), and finite bounds, and returns `ErrGPUBoxes`. It does not measure the capacity against `BindingLimit()`, the process-wide limit for nt3d's own uploads, which `SetBindingLimit` raises: the records are the host's, on a device the host sized. The device's own limit (`GPUSession.BindingLimit()`) is checked by `Encode`, which returns `ErrGPUBoxes` for a capacity whose `Capacity·48` bytes the device cannot bind.

**Ordering.** Host compute recorded into the frame's encoder before `Encode` is ordered before the session's clamp and draw passes, which see its writes; so are earlier submissions.

**Bounds and drawing.** `GPUBoxes.Bounds` is the host's promise of the local bounds of every box the buffers may hold. It is the geometry's `Bounds` (`GeometryBounds` includes it), so the node's transform carries it to world space for frustum culling, camera fit, and shadow fitting, as any geometry's bounds. GPU boxes are opaque and lit as `Geometry.Boxes` are, at the node's transform; they receive shadows but cast none, and take no outline, drop shadow, material, or transparency. A `Geometry` with `GPUBoxes` and any other content is `ErrGPUBoxes`, so it stays one draw, and `TransformGeometry`, `MergeGeometry`, `Clip` and `NewSharedGeometry` refuse it: transform its node instead.

**Renderers.** Only `GPUSession` draws GPU boxes. `NewGPURenderer` owns a device of its own and cannot see the host's buffers; it, the software and wireframe renderers, and `Scene.Pick` have no records to read, and draw or pick none of the boxes; a session's [GPU pick](#gpu-picking) does. The geometry is not absent there: its `Bounds` still feed camera fit, shadow fitting, and culling, so those renderers may frame the view or fit a shadow map around boxes they do not show.

**Bind groups.** A session keeps each GPU box draw's bind groups (the scene's, over `Records`, and the clamp pass's, over `Indirect`) with the draw's instance set, keyed by the buffers and capacity, made again when they change and otherwise reused. Replaced groups, and those of a draw that is gone, are released by the next `Encode`, after the frame that used them was submitted (see [Lifetimes](#lifetimes)).

## GPU points

`Geometry.GPUPoints` draws `HardPoint` or `SoftPoint` discs (`PixelUnits` or `WorldUnits`, `OpaqueBlend` or `AdditiveBlend`, optional `ToonBands`) straight from caller-owned GPU buffers on a `GPUSession`—either unindexed from a 20-byte point record buffer and an indirect count, or indexed through a `u32` selection buffer such as [`nt3dclod.GPU`](../clustering/#on-the-gpu)'s `Items()` and `Indirect()` buffers, with no readback to the CPU.

```go
raw, err := nt3d.EncodeGPUPointRecords(nil, points, nt3d.PixelUnits)
// Write raw into ptRecords once; or write GPUPointRecord structs from a compute shader.

gp := &nt3d.GPUPoints{
    Records:       ptRecords,     // BufferUsageStorage; at least Capacity·GPUPointRecordBytes (20) bytes
    Items:         clod.Items(),  // optional BufferUsageStorage u32 index buffer
    Indirect:      clod.Indirect(),
    Capacity:      len(points),
    ItemsCapacity: len(points),   // 0 means Capacity when Items != nil
    Bounds:        bounds,
}
_, err = scene.SetGeometry("cloud", nt3d.Geometry{
    PointStyle: nt3d.PointStyle{Shape: nt3d.SoftPoint, Units: nt3d.PixelUnits},
    GPUPoints:  gp,
})
```

**Records and clamping.** Each record is `GPUPointRecordBytes` (20) bytes: `x, y, z` (`f32`), `radius` (`f32`, positive in `1..32` for `PixelUnits` or `-worldRadius` for `WorldUnits`), and `color` (`u32`, `R | G<<8 | B<<16 | A<<24` in sRGB). `EncodeGPUPointRecords` packs a `[]Point` slice on the CPU, and `GPUPointRecordWGSL` declares `struct GPUPointRecord` and `pack_gpu_point(pos, radius, rgba_srgb)` for host compute shaders. Before the scene pass, a small compute pass writes `{6, min(instanceCount, limit), 0, 0}` into an nt3d-owned indirect buffer (with `limit = Capacity` when `Items == nil` or `ItemsCapacity` is zero, and `ItemsCapacity` otherwise, plus per-column pick indirect slots for `OpaqueBlend`), and the indexed vertex shaders also discard any `Items[i] >= Capacity`. `Validate` checks buffer sizes, `BufferUsageStorage`, `1 ≤ Capacity ≤ GPUPointLimit()` (`16,777,216`, matching `MaxPointIndex` and `nt3dclod.MaxItems`), finite bounds, and unsupported point features (`GaussianPoint`, sprite `Texture`, `AlphaBlend`), returning `ErrGPUPoints`. `OpaqueBlend` GPU points participate in asynchronous [GPU picking](#gpu-picking), reporting `PointPrimitive` and the selected point record index in both `GPUHit.Index` and `GPUHit.Datum`.

## GPU picking

`Scene.Pick` ray-casts on the CPU and cannot see GPU boxes, whose records only the GPU holds. A session's GPU pick asks the frame itself: it draws the frame's pickable geometry again, for one pixel, into IDs and depth, and reads that pixel back asynchronously.

```go
// On a click, in target coordinates:
ticket, err := session.RequestPick(nt3d.GPUTarget{Width: w, Height: h}, x, y) // nil Color: any view

// Each frame:
_ = session.Encode(frame, enc, target) // extracts queued picks into staging slots
submit(enc)
_ = session.MarkSubmitted() // starts their maps
for _, hit := range session.PollPick() { // never blocks
    if hit.Ticket == ticket && hit.Hit && !hit.Stale { select(hit.Node, hit.Index, hit.Datum) }
}
```

**Requests and lifecycle.** `RequestPick(target, x, y)` queues a pick and returns a `PickTicket`; at most eight picks are queued or in flight (extracted and not yet delivered), past which it returns `ErrPickCapacity`. The next `Encode` into a matching target (the same `Width`, `Height` and `Viewport`, where a zero `Viewport` and the whole target's rectangle are the same, and the same `Color` view unless the request's `Color` is nil, which matches any view, as a swapchain host whose view changes each frame needs) extracts it: after the frame's passes it records the pick pass and a copy of the pick's pixel into one of eight nt3d-owned staging slots (`MapRead|CopyDst`, 256 bytes, a texel row's copy alignment). The slot is busy from then until `PollPick` delivers the result. The host submits the encoder and calls `MarkSubmitted()`, which starts `MapAsync` for the picks the last `Encode` extracted: the only place a map starts, so no slot is mapped while an unsubmitted command buffer copies into it. `PollPick()` drives the device without blocking (`Device.Poll(PollPoll)`) and returns the finished picks by ticket, freeing their slots. `Render` submits and marks itself. Picks of an `Encode` not marked with `MarkSubmitted` before the next `Encode` are taken again by that one. `RenderToImage` neither extracts nor strands picks. `RequestPick` is the asynchronous ID pick for GPU-resident content (GPU boxes) and per-frame hover; `GPUSession.Pick` and `ReadDepth` read the depth buffer synchronously and suit one-off queries where a stall is acceptable.

An `Encode` into a target that does not match a queued pick strands it: a session draws one viewport, so a different target means the pick's is gone (the host resized, say), and the pick is delivered by the next `PollPick` as a stale miss (`Hit` false, `Stale` true, `Generation` its request's), freeing its capacity. So off-screen, export and screenshot renders through `Encode` or `Render` take a session of their own, and a swapchain host requests with a nil `Color`. A map fails only when cancelled; a failed one is delivered as a stale miss, not dropped. `Close` waits for maps in flight, unmaps and releases the slots, and drops undelivered picks.

**Results.** A `GPUHit` names, when `Hit`, the `Node`, `Name` and `Data` (the node's `Scene.SetNodeData` value), the `Primitive` (`TrianglePrimitive`, `BoxPrimitive` or `PointPrimitive`), the `Index` (triangle, box, a GPU box's record, or point) and `Datum` (a box's or point's `Datum` unchanged, a GPU box record's datum bits as `int(uint32)`, a triangle's index, as `Hit` has), both `int` as `Hit`'s are, the `Depth` (0 near, 1 far), and the world `Position` and `WorldPosition`, the frame's `Origin` added back, as `Scene.Pick` reports them.

**Viewports.** Pixels are in target coordinates. A pixel outside the frame, which with a non-empty `Viewport` means outside the viewport (a picture-in-picture inset), is a miss, delivered by the `PollPick` after the `Encode` that takes it, with no pass or readback. Inside, the frame pixel is the target pixel less the viewport's origin.

**The pass.** One render pass, after the scene's, draws into an `RGBA32Uint` ID target and a `Depth32Float` depth target of eight by one texels, a column a pick, each pick's viewport and scissor its column. The pass runs at the frame's own resolution, one sample at the pixel centre, whatever `Frame.Supersample` or `Frame.MSAA` is: the scene's sub-samples average about that same centre, so this is the centre sample. Its vertex entry points call the scene's vertex code, with the frame's uniform, matrices, transforms, culled draws and instance sets, then map the pick pixel to the column's whole viewport in clip space, `xy' = (xy − c·w)·(W, H)` with `c` the pixel centre in NDC: `z` and `w`, and so depth, stay the scene's, and point radii, computed from the frame's pixel size before the mapping, stay the scene's too. The column reaches the shader in the four high bits of the draw's first vertex, as shadow faces do; a GPU box draw takes a per-column copy of its sanitised arguments. Each pick's pixel centre and the frame's size sit at the end of the scene uniform (`picks: array<vec4<f32>, 8>`). The depth test is the scene's (`LessEqual`, depth writing), so a pixel reports the front-most covered surface, whatever the draw order, never one behind.

**IDs.** The fragment writes `(tag | kind<<24, index, datum, depth bits)`, carried from the vertex stage in flat `u32` outputs, so the pick adds no storage binding to any stage. `tag` is the frame draw's index plus one, from the instance record's normal-matrix element that held only the visibility flag (zero still hides; the scene shader tests only for zero); 0 is a miss. CPU boxes' and points' data, which nt3d's GPU records do not hold, come from the frame's draws on the CPU, as do `Node`, `Name` and `Data`; `Position` comes from unprojecting the pixel centre at the read depth through the frame's inverse view-projection. The session holds the frame's `Draws` slice until delivery. The tag is exact as a float below 2²⁴, and its 24 bits all set mean "out of reach": draws 0 to 2²⁴−3 are reported, and any from index 2²⁴−2 on pick as misses (they still occlude), never as another draw.

**Coverage.** Opaque meshes, untextured, textured, or `AlphaCutout` (the base texture's alpha against the threshold, sampled as the scene's cutout shader samples it; a `Material.Shader`'s alpha is not consulted), holdouts, transmissive meshes (drawn depth-writing), CPU boxes, GPU boxes, and opaque untextured points. Not covered, neither reported nor occluding: lines, arrows, sprites (textured points), billboards and labels, transparent meshes, meshes with a `Geometry.Displacement` (drawn by a hook shader the pick pass does not have), and blended or sorted points. `Scene.Pick` covers those on the CPU, and the two agree, within tolerance, where both cover the scene.

**Cost.** The pass costs, for each pick, the vertex work of the frame's opaque draws again (at most eight picks, so at most eight times the opaque vertex work, for one pixel of fragments each). When the frame culls (`Frame.Cull`), a draw is skipped for a pick when every instance's bounds, widened by the geometry's overhang as frustum culling widens them, lie outside the pick pixel's own frustum, so a pick draws only what may cover its pixel.

**Generations.** `SetPickGeneration(gen)` sets the session's pick generation, which a host changes when what a pick means changes (camera, scene, the interpretation of its data). A request records it; the `Encode` that extracts it records it again, and `GPUHit.Generation` reports that extraction generation, which the result describes, whatever the generation is by delivery; a result whose two differ is `Stale`: it describes the later frame, not the one the request was made against. A host that reinterprets data after extraction compares `Generation` with its own.

## Warming up

A session makes each of its pipelines when a frame first draws with it, not when the session is created: a scene of opaque meshes never pays for the pipelines that draw Gaussian splats, transparent meshes or lines. This matters most in a browser, which compiles every pipeline it has been asked for before it shows another frame. On an iPhone that is about half a second a pipeline, and the page shows nothing new meanwhile; the browser keeps what it compiled, so the cost is a first visit's, and comes back when a release changes the shader.

The cost that remains lands in the first frame that draws each kind of thing. `Warm` moves it to a time the host chooses:

```go
small, _ := scene.Frame(camera, 16, 16)
err := session.Warm(small, target.Format) // behind a loading screen
```

`Warm` draws the frame into a target of the session's own and throws the picture away, so everything the frame needs exists afterwards: its pipelines, compiled, and its geometry and textures, uploaded. Shader-hook programs compiled during `Warm` are pinned on the device so hiding that geometry for minutes never evicts and recompiles them. What is made depends on what the frame holds and on its look (antialiasing, shadows, post-processing), not on its size, so a small frame warms as much as a large one. The format is the one later frames resolve into. A kind of geometry the warmed frame did not hold is made when a frame first draws it; to have no late frame when, say, a transparent panel first appears, warm with a frame of a scene that holds one.

`Warm` submits its own command buffer, as `Render` does, so the rule of [Lifetimes](#lifetimes) applies: submit the encoder of the last `Encode` first.

### Uploading hidden subtrees ahead and releasing CPU copies

`GPUSession.Encode` uploads only drawn geometries and textures, keeping uploaded scene assets resident on the GPU while hidden (`SetVisible(id, false)`) or outside the frustum and releasing them only when `Remove`, `SetNodeGeometry`, `SetNodeShared`, `SetLOD`, `SetNodeTexture`, or `Clear` retires them on the `Scene`.

When an application preloads districts or props hidden and reveals them mid-flight with `SetVisible(id, true)`, stage their GPU buffers, textures, material bind groups, and instance sets ahead of time with `Scene.UploadFrame` (or zero-allocation `Scene.UploadFrameInto` / `Scene.UploadFrameWith` reusing an `UploadScratch`) and `GPUSession.Upload`—either all at once (`budgetBytes <= 0`) or spread across frames within a byte budget:

```go
var uploadScratch nt3d.UploadScratch
upload, err := scene.UploadFrameWith(&uploadScratch, nt3d.UploadOptions{
    Roots:   []nt3d.NodeID{preloadRoot},
    Cameras: []nt3d.Camera{openingCamera}, // optional: stage only LOD tiers selected along these poses
})
// Across frames before SetVisible(preloadRoot, true):
uploaded, remaining, err := session.Upload(upload, 2<<20) // ~2 MiB/frame
bytesLeft, itemsLeft, err := session.UploadRemaining(upload)
stats := session.UploadStats() // UploadBytes, UploadGeometries, UploadTextures, EncodeBytes, ...
```

`Upload` stages GPU buffers, textures, and bind groups, whereas render pipelines are compiled lazily on first draw: behind a loading screen, pair `Upload` with `Warm` on a small `16×16` frame carrying the target `Format`, `Look`, and material features so the first visible frame pays neither upload nor pipeline compilation cost. Procedural (`NewShaderTexture`) and external (`NewExternalTexture`) textures on preloaded nodes are skipped safely during `Upload` and resolved on `Encode`, and an older `UploadFrame` snapshot taken before later `Scene` edits never evicts newer scene assets or re-uploads retired ones. Assets kept outside any `Scene` can also be pinned directly in VRAM with `session.UploadTexture` / `ReleaseTexture` and `session.UploadSharedGeometry` / `ReleaseSharedGeometry`.

#### Dynamic textures and mipmap options

By default, `NewTexture`, `NewNormalMap`, and `NewORMMap` generate CPU mipmaps transiently during GPU upload without retaining the mip pyramid in Go RAM unless a software renderer samples the texture. `NewTextureWithOptions`, `NewNormalMapWithOptions`, and `NewORMMapWithOptions` take `TextureOptions`:

- `NoMipmaps: true` uploads and samples level 0 alone (`1.0×` pixel bytes instead of `1.33×`), ideal for live video frames, HUD panels, or cards never seen edge-on.
- `GPUMipmaps: true` generates the mip chain on the GPU via render passes during upload and in-place updates instead of building mips on the CPU.
- `KeepCPU: true` sets `SetKeepCPU(true)` at construction time.

`tex.Update(img)` replaces the pixels of a standard same-dimensions `Texture` in place without recreating materials, `*wgpu.Texture` handles, or bind groups; for `*image.RGBA` and `*image.NRGBA` with `NoMipmaps` or `GPUMipmaps`, `Update` + `Encode` allocates zero heap bytes per frame.

#### Zero-allocation frame telemetry and GPU pass timing

For per-frame HUDs and adaptive quality loops:

- `Scene.GeometryCount()` returns the number of scene nodes carrying geometry or LOD tiers in `O(1)`, `Frame.Omitted()` returns `(hidden, culled)` counts skipped by `FrameInto` under `FrameOptions{SkipHidden, SkipCulled}`, and `Frame.Occluded()` (alongside `FrameStats.{DrawSpans, OcclusionTested, OccludedDraws, OccludedClusters, OccludedTriangles}`) reports mesh draw spans plus draws, sub-mesh clusters, and triangles skipped by `FrameOptions{Occlude: true, OcclusionScratch: &occScratch}`.
- `Frame.StatsInto(&statsScratch)` and `Frame.SplatSelectionInto(&statsScratch)` compute `FrameStats` and `SplatSelection` reusing a `StatsScratch` with zero per-frame allocations, and `session.LastFrameStats()` returns the `FrameStats` already computed during the most recent `GPUSession.Encode` / `Render` without re-walking `Frame.Draws`.
- Where the native adapter supports `FeatureTimestampQuery`, `session.HasGPUTiming()` reports `true` and `session.SetGPUTiming(true)` opts into per-category GPU pass timestamps read back asynchronously via `session.GPUTimes()` (`GPUPassTimes`: `Compute`, `Shadow`, `Scene`, `Post`, `Total`). GPU timing is off by default; on macOS and iOS Metal, active `MTLCounterSampleBuffer` pass timestamps can conflict with Xcode GPU Capture, so leave `SetGPUTiming` off while capturing a Metal frame trace.

#### Releasing CPU copies (`SetReleaseCPU`)

For large GPU-only scenes (especially in WebAssembly where linear memory never shrinks once grown, and on iOS where Go heap and Metal buffers share the per-process dirty-memory budget), `session.SetReleaseCPU(true)` opts the session—and any `session.NewView()` views sharing it—into freeing scene-owned CPU vertex/index/attribute slices and texture pixel/mip chains once GPU upload succeeds, reporting cumulative bytes freed via `session.ReleasedCPUBytes()` and remaining scene-held CPU bytes via `scene.HeldCPUBytes()` (`tex.HasCPU()` and `sg.HasCPU()` for an individual texture or `SharedGeometry`).

- A session may release while the scene is edited, or a pick index built, on another goroutine. The scene lets go of released geometry when it next makes a frame (`Frame`, `FrameInto`, `StillFrame`, `UploadFrame`) or reports `HeldCPUBytes()`, so an app that stops making frames after an upload calls one of these once more to free it. A `Frame` made before the release keeps its geometry, and can still be picked, until it is dropped.
- Unuploaded nodes keep their CPU data until uploaded; set `Geometry.KeepCPU = true` (or `sg.SetKeepCPU(true)` on a `SharedGeometry` already created by a decoder such as `nt3dmesh.Decode`) and `tex.SetKeepCPU(true)` on any node picked on the CPU (`Scene.Pick` / `Scene.TryPick`), cloned via `sg.Geometry()`, deformed from CPU base vertices, or rendered in software (`water.BuildWaveTiles` sets `Geometry.KeepCPU = true` automatically, and flow-map textures retain CPU pixels for software/CPU sampling). A mesh with vertex displacement keeps its CPU vertices when a crease must reread them.
- After CPU release, full `SetNodePoints` replacements continue to work, `SetNodeVertices` / `SetNodeVerticesWithTangents` continue to work on nodes that had already initialized incremental mesh updates before release (retaining index/crease topology for normal recomputation), and compiled `Geometry.Occluders` volumes and compact welded sub-mesh cluster positions and bounds stay retained so `FrameOptions.Occlude` continues culling (in both explicit-occluder and automatic mesh-cluster modes) without CPU vertex/index arrays.
- CPU-released `*Texture` and `*SharedGeometry` values removed from a `Scene` stay usable if re-added later while reachable in Go, reclaiming their GPU buffers and textures automatically once garbage-collected (or immediately via `ReleaseTexture` / `ReleaseSharedGeometry`). TinyGo has no `runtime.AddCleanup`, so that reclamation happens when the `GPUSession` closes.
- Any operation that requires released CPU data returns a `*CPUReleasedError` (`Node`, `Name`, `Resource`, `Texture`, `Shared`) unwrapping to `ErrCPUReleased`. Callers that deliberately share already-released assets across an independent session may opt into `session.SetSkipReleasedCPU(true)` (`GPUUploadStats.SkippedReleasedCPU`) to skip unuploadable draws instead of failing `Encode` or `Upload`.

## Lifetimes

A session encodes at most one frame per submitted command buffer: the host submits the encoder a frame was recorded into before it calls `Encode`, `Render`, `RenderToImage` or `RenderToImageInto` on that session again (each runs the same encode, which releases the previous frame's resources and rewrites the uniform). Use one session per viewport, as a picture-in-picture inset does with `NewView`, to draw several frames into one encoder.

Each `Encode` releases the cached textures and bind groups the previous frame used and this one does not. By the rule above that frame has been submitted, and the device keeps what a submitted command buffer references alive until it completes. (Releasing them before submission instead would fail the submission: `gogpu/wgpu` validates that a command buffer references no released bind group.)

So `SetExternalView` releases nothing: a frame recorded with the old view, not yet submitted, still submits and shows it, and the next `Encode` samples the new view and releases what the old view's draws held. The host owns the views: it keeps each one alive, and its contents written (by earlier submissions, or by passes recorded earlier into the frame's encoder), until the frames that sample it are submitted, and may release a replaced view after that.

GPU boxes are held the same way: a `Frame` holds the `GPUBoxes` value, references to the host's buffers, whose contents the session reads when the frame's command buffer runs, not when the frame is made; the host keeps both buffers alive, and their contents written, until the frames that draw them are submitted.

GPU picks follow the same rule: an `Encode` that extracts picks records their copies into its staging slots, and `MarkSubmitted()` must follow the submit of that encoder, and precede the next `Encode`, for their maps to start; nothing is mapped otherwise, and the next `Encode` extracts them again. `PollPick` never blocks. `Close` is safe with maps in flight: it waits for them. It is not safe with an encoder still to submit: submit or discard (`DiscardEncoding`) an encoder an `Encode` recorded into, picks extracted or not, before `Close`, which releases the session's resources, staging slots among them, that the encoder references. A session holds a frame's `Draws` slice from the `Encode` that extracts a pick until `PollPick` delivers it, and reads the hit's node, name, data and CPU datum from it.
