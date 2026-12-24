# nt3d roadmap

What is open, roughly in priority order within each section. Finished items
move to Done with their commit; git history has the details.

## Next

- [ ] **Move the applications onto the reshaped API.** v0.12.0 released the
  breaking changes: `Frame.Draws`, plain `Geometry`, degrees, node
  addressing, camera validation, and the grouped `Material`. ntcharts3d
  builds against v0.15.0, so ntmaps' examples can raise their nt3d
  requirement once that is tagged; newlock.city and nebula build
  against a tagged release and follow in their own time.

## Rendering

- [ ] **Clustered LOD follow-ups**: hierarchical levels that draw an interior
  node as one aggregate (a preprocessing tool's job); per-frame rebuilds
  cheap enough for moving particles.
- [ ] **Gaussian splatting follow-ups**: streaming and partial loading. Measured and
  dropped (2026-10-26): storing points in cluster order so budgeted gathers
  are contiguous saved only 0.5 ms of the budgeted 2.5M frame's 12 ms
  (against 7 for 1M unbudgeted); the gap is the draw pass gathering by
  sorted index from a 2.5× larger buffer, which only compacting the
  selection into a dense per-frame buffer would address.

- [ ] **Settle the volume API**: volumes were released as experimental in
  v0.16.0. Take the first applications' experience of `VolumeStyle`,
  `VolumeSource` and `VolumeBudget`, make what changes it asks for, and drop
  the notice.
- [ ] **Clouds on the GPU** (`task sky`, `VolumeScattering`): the cloud's
  moments are worked out on the CPU and blended (`Geometry.VolumeNext`); a
  volume whose samples a host's compute shader writes, with its light worked
  out on the GPU too, would change every frame, in a browser as well; detail finer than the
  grid, added in the shader; jittered ray starts and frames mixed over time;
  and a volume's shade on the geometry around it, and theirs on it.
- [ ] **Volume follow-ups** (`Volume`, drawn whole or in bricks of one level of detail):
  a pyramid of brick levels chosen by distance, where today there is the
  full level and one coarse copy; a source that supplies its own coarse
  copy, so that a far brick need not be read in full to be drawn blurred;
  leaping empty bricks along a ray instead of stepping
  through them, and clear air in a volume that does not scatter light, as
  one that does already is; isosurfaces; mixing overlapping volumes, and transparent
  meshes inside one, sample by sample instead of whole; 16-bit labels, and
  labels in bricks; a gradient texture where on-demand gradients are too
  slow; clip planes for Gaussian splats and for the shadows of geometry with
  shader hooks, and caps drawn at the plane's own depth; jittered ray starts
  against the banding a coarse slice spacing shows; filtered `r16unorm`
  where a device offers it, in place of eight reads a sample; releasing
  the CPU samples after upload (`SetReleaseCPU`); controls for the demo
  from ntimgui, which nt3d's demos do not link; and measuring bricks,
  lighting and labels on phones and integrated GPUs.
- [ ] **Shared points, lines, and boxes**, only if something needs them
  (particles don't: they are many positions, not many copies): charts
  keep all their markers in one geometry, already one upload and draw,
  and sharing them means instancing shaders that index primitives by
  instance today.
- [ ] **Fur fins don't sway** with the wind; only slightly visible.

## Formats

- [ ] **Stream 3D Tiles into a scene.** `nt3d/geo`, `nt3d/tiles3d` and
  `nt3d/tiles3d/scene` read, place and stream a tileset. What remains:
  follow the SPZ compression draft (KhronosGroup/glTF pull 2531) to
  ratification (`nt3d/mesh/gltf` reads it under its three names and takes the
  payload's values as glTF's coordinates, unflipped, as CesiumJS does; the
  draft's text says left-up-front, which negates X and Z; `spzSplats` is the
  one place to change).
- [ ] **Exact 3MF painting**: painted faces are approximated per face today;
  exact rendering means subdividing them.

## Assets and licensing

- [ ] **License-aware assets**: per-asset provenance and usage policy (source,
  license, "may be shown to AI", redistributable), carried from asset import
  through the scene. Captures for an AI or other restricted consumers can
  then substitute stand-ins ("downgrade" to proxies such as bounds boxes,
  placeholder meshes or a neutral material) or omit the asset. Editors and
  exporters can refuse to export restricted assets, and web builds can pack
  rather than serve raw files. Prompt:
  `docs/prompts/2026-11-16-license-aware-assets.md`.

## Robustness

- [ ] **Check glTF decoding against files from other encoders.** The KTX2
  and meshopt tests read fixtures nt3d's own test code wrote, so a shared
  misreading of the formats would pass. Fixtures from `gltfpack` or
  `toktx` would settle it.
- [ ] **A strength faded to zero comes back at full.** A zero `Intensity` or
  `Strength` means 1, so code that animates one down to exactly zero gets
  the default on the last step. `Light.Off`, `Ambient.Off`,
  `ReflectionProbe.Off`, `PBR.NoOcclusion`, and `PBR.Specular.Off` say none,
  but the caller has to set them; `Material.BaseColor` has the same shape
  for transparent black.
- [ ] **Check an external view's texture beyond its format.**
  `NewExternalTexture` and `SetExternalView` should refuse, as
  `ErrExternalTexture`, a texture without `TextureUsageTextureBinding`,
  multisampled or not 2D, and a decoded unorm view not the fallback's size.
  `gogpu/wgpu` v0.34.5's `Texture` reports only its format; ask upstream for
  size, usage, sample count and dimension accessors, then check them.
- [ ] **Verify a nonzero first vertex in `DrawIndirect` on D3D12.** A GPU box
  pick column reaches the shader in the high bits of its indirect draw's
  `firstVertex` (`{36, count, column<<28, 0}`), and the shader reads it
  through `vertex_index`. Metal and NVIDIA GB10 Vulkan have run 8-column
  `TestGPUPickBoxes`; a D3D12 backend that drops or rebases an indirect first
  vertex would pick every column as column 0.
- [ ] **Test a real GPU running out of memory**; failure reporting is only
  tested with a fake renderer.
## Web demos

- [ ] **Request the adapter's storage limits in ntgpuimage** (an option on
  `ntgpuimage.Options`, and a `Limits()` accessor), so a browser build can
  raise `nt3d.SetBindingLimit` past the 128 MiB a default device gets; the
  native backend already hands out the adapter's full limits.
- [ ] **The touch-control bar's wasm cost**: about 640 KB per demo, from
  `bubbles/help` and booba's help publishing.
- [ ] **The action list's 2048-byte limit**: the terrain scene has room for
  about three more buttons; less-used keys could move behind More.

## Housekeeping

- [ ] **The host (`nt3d/host`): its first tag, `host/v0.1.0`**, once
  `host/go.mod` no longer replaces `gogpu/wgpu`. What a phone had left to
  measure is measured (`docs/performance/phone.md` indexes it).
- [ ] **Waits of 100 to 190 ms between frames in a page** were recorded on
  an iPhone, an iPad and in desktop Chrome with `examples/canvas`, and are
  still unexplained, but narrower: not Go's garbage collector (measured on
  the iPhone), not Chrome's (its longest collection is 3.7 ms), not seen
  in three later Chrome loads, and not seen in three minutes of
  `examples/splats` on the iPhone. Next: fly `examples/canvas` and
  `examples/splats` side by side on the phone without touching either,
  to tell the canvas page's own instrumentation from Safari. Calls from
  Go into the page allocate 15 KB a frame in JavaScript; fewer calls a
  frame is `gogpu/wgpu`'s browser backend's to do. See
  `docs/performance/phone-canvas.md`.
- [ ] **Pipelines still compile while the page waits.** Scene pipelines are
  now made on first use, which cut a cold start in Chrome from 22 pipelines
  to 4, but each one a frame needs is still compiled before the browser
  shows another frame (about half a second apiece in iPhone Safari on a
  first visit). `gogpu/wgpu`'s browser backend has no
  `createRenderPipelineAsync`; with it, `GPUSession.Warm` could compile
  without holding frames back. The post, outline, texture and sort
  pipelines were already made on first use and are untouched.
- [ ] **Per-view copies of the device's GPU objects are kept in step by hand.**
  The scene pipelines no longer are: a view reads them from its own
  `scenePipelineSet`, the type the device's views share. The layouts, the
  sort's pipelines and the rest (about 40 fields) are still copied field by
  field in `syncFrom` and `copyTo`, and a geometry's and a texture's records
  exist in a shared and a per-view form; a field added to one and not the
  other is caught by nothing. Per-view structs could read through
  `g.shared`.
- [ ] **A node's geometry is stored in two shapes that must agree.** A node
  with levels of detail keeps each level's geometry, and its own fields
  mirror the first level's. The setters that edit a material now share
  `editStored` and `replaceNodeMap`, but `ApplyMaterial`,
  `ApplyMaterialShader`, `ApplyDisplacement`, and the code that reads a
  node's geometry still fork on `len(n.lod) > 0`. A plain node could be a
  chain of one level.
- [ ] **What a draw needs is decided in several places.** `Upload`,
  `UploadRemaining` and `Encode` each walk a frame's draws with their own
  copy of the test (`itemNeedsUpload` and `inspectItem` in
  `render_geometry.go` had drifted apart once), `Scene.uploadFrame`
  repeats `frameInto`'s frustum test and draw construction, and a volume
  is staged by `uploadFrame` and by `prepareVolumes`.
- [ ] **Some of a geometry's and a material's rules are written twice.**
  `validateReleasedFrameGeometry` restates about a dozen of
  `validateGeometryCert`'s rules and omits `validateLayerOutline`; the
  rules that a map needs vertex UVs are in `checkMaterial` and twice more
  in `material.go`. Splitting the geometry check into the part that needs
  no vertex data and the scans would let the released path call the first.
- [ ] **Package `math` lacks what the engine spells out by hand**: a
  float32 `Vec3` has no `Len`, `Lerp` or `IsFinite` (about 35 sites take a
  square root of a dot product), there is no clamp, an `AABB` has no
  corners or `Contains` (the eight-corner loop is written about a dozen
  times), and ray against triangle is in `pick.go` and again in `collide`.
- [ ] **The occlusion pass**: `applyFrameOcclusion` is one function of 730
  lines; its shadow fit repeats `shadow.go`'s and must match it exactly; and
  nothing in `docs/performance/` records what its tuning bought.
- [ ] **The inset rules an iPhone draws by are Swift's**
  (`effectiveInsets` in `host/ios/HostApp.swift`), and no test holds them.
- [ ] **A native window's edge, pressed and dragged along on macOS, leaves the
  left button held** until the next click, if the window's size never changes.
  The host ends the press at the first frame drawn during a resize, and here
  there is none. `gogpu/gogpu` v0.56.0 passes on a press on the window's frame
  and never its release: `handleEvent` in its `platform_darwin.go` would have
  to keep the one or send the other.
- [ ] **The list of demos is kept by hand in about ten places** (the
  Taskfile's two lists and their expansions, `demoNames` and the two setup
  switches in `examples/demos/internal/demo`, `cmd/*`, `web/*`, the README,
  the guide, the reference pictures, and `examples/gogpu`'s menu, which
  lists 18 of the 24); no test joins them, and `run` and `NewRunner` set a
  demo up twice.
- [ ] **A globe tile that fails three times is missing for good**
  (`globe/cache.go`): there is no delay between tries and no telling a
  passing failure from a lasting one, as `tiles3d/scene` does.
- [ ] **Older per-node scene methods lack the `SetNode` prefix**
  (`SetTransform`, `SetVisible`, `SetLOD`, `SetDeformation`,
  `SetMorphWeights`). They take a `NodeID` like the rest; only the name
  differs from the convention.
- [ ] **Re-record the cloud poster** with `task tapes -- cloud`; `web/assets/cloud.png`
  is a `--snapshot` of the demo for now.
- [ ] **Report the Metal wait that never ends upstream**: `Device.WaitIdle`
  in `gogpu/wgpu`, which `RenderToImage` waits with, can deadlock. It takes
  the frame semaphore's slots and gives them all back while a frame's
  completion is still to give its own, which then blocks Metal's callback
  queue. Two goroutines that wait for one device at once make it likely, but
  one is enough on a busy machine: a 5 ms delay before the completion gives
  its slot hangs `TestGPUViewsLoadOneVolumeAtOnce`, which waits one view at a
  time. v0.15.0 does it too.
- [ ] **Read volume sources outside the shared lock**: a call that waits on a
  `VolumeSource` holds the device's lock while it reads, and so holds up the
  other views that draw volumes.
- [ ] **Report the shader translator bug upstream**: WGSL functions named
  `texture…` are miscompiled (an empty body, and the call turned into a
  texture constructor); nt3d avoids the name.

## Done

- **`nt3d/mesh` without the tileset fetcher** (Unreleased): the metadata
  schema and property tables glTF and 3D Tiles share are in
  `nt3d/tiles3d/metadata`, so a program that only reads meshes no longer
  links `net/http` (1.26 MB of compressed WebAssembly, from 1.71).
- **The write mask workarounds** (Unreleased): `gogpu/wgpu`'s browser layer
  now passes on a color target's `writeMask` of none, and depth-only pipelines
  may have a fragment stage, so holdouts and cutout shadows are drawn by
  shaders that give no color, without a scratch texture or a second shadow
  pass, on Metal, Vulkan, and in Chrome.
- **Conservative sub-node occlusion culling** (v0.16.2)
  (`FrameOptions.Occlude`, `FrameOptions.OcclusionScratch`, `Occluder`,
  `Geometry.Occluders`, `Frame.Occluded()`, `FrameStats.DrawSpans` and
  `Occluded*`): current-frame `128×72` hierarchical depth pyramid on the
  CPU, culling whole draws and contiguous mesh triangle clusters across
  WebGPU, software, wireframe, and picking with optional convex occluders
  or automatic opaque fallback, preserved across `SetReleaseCPU` and with
  shadow casters kept in the shadow pass.
- **Layered 2D array textures and per-layer outlines** (v0.16.2)
  (`NewTextureArray`, `NewNormalMapArray`, `NewORMMapArray`,
  `Geometry.Layer`, `Material.Layers`, `Outline.Crease` layer seams):
  merged meshes sample multiple repeating surfaces in one batch with
  per-layer surface multipliers, per-layer outline width/color overrides,
  and coplanar layer-boundary crease lines on WebGPU and software alike.
- **3D Tiles on-screen credits** (v0.16.2) (`Tileset.Credits()`,
  `nt3dtiles3d.SplitCredits`, `nt3dmesh.Model.Copyright`): credits come
  from shown glTF tiles, split on `;` and ranked by tile count before
  falling back to the tileset's own copyright.
- **Volumes that scatter light and change** (v0.16.1), experimental
  (`VolumeStyle.Scattering`, `Geometry.VolumeNext`, `task sky`): a composited
  volume lit from within by a sun, the sky and the ground, on a grid of light
  that also lets rays leap through clear air; and a volume blended toward
  another, so that a field's moments glide from one to the next.
- **Volume rendering** (v0.16.0), experimental
  (`Volume`, `VolumeStyle`, `task volume`): dense 3D
  scalar fields of 8-bit, 16-bit and float samples, kept as stored and placed by an
  origin, axes and spacing, ray marched by the software renderer and by a
  GPU shader of its own from one 3D texture uploaded once, as a maximum
  intensity projection or emission/absorption compositing through a range,
  a transfer function and clip planes, with rays stopped at opaque
  surfaces; software and GPU pixels compared, every shader kind compiled
  in a browser, fuzzed, and benchmarked (`docs/performance/volume.md`).
  Then, for the first application built on it: bricks within a memory
  budget for volumes larger than a texture or supplied by a `VolumeSource`,
  with residency reported; sections, slabs and camera-facing planes with
  antialiased outlines; clip planes on scene nodes that cut meshes and
  volumes together, with contours and caps; CPU picking of volumes;
  gradient lighting; opacity and section transfer functions; label fields
  with brush updates and smoothed, simplified label surfaces; marks and
  screen projection; and the demo showing each.
- **NVIDIA GB10 Vulkan parity across `nt3d` (`ntgpuimage` v0.7.0, `gogpu/wgpu` v0.35.7 / `neomantra/wgpu@84bcc0aa131c`, `gogpu/naga` v0.22.8)**:
  root, `host`, and example modules build against tagged `ntgpuimage` v0.7.0,
  upstream `naga` v0.22.8, and the rebased `local/v0.35.7-fixes` `wgpu` fork;
  all five GPU suites (`.`, `./clod`, `./globe`, `examples/demos` including
  all 22 reference pictures, and `examples/gpuboxes`) now pass on NVIDIA GB10
  Vulkan under `VK_LAYER_KHRONOS_validation` synchronization
  validation with zero validation errors.
- **Native Metal per-frame memory growth (`neomantra/wgpu@937fde3eb090`)**:
  `Queue.Present` now releases its retained presentation `MTLCommandBuffer`
  after `commit` (~1.65 KB/frame C malloc leak on iOS and macOS),
  `RenderPassEncoder.End`, `ComputePassEncoder.End`, `CommandBuffer.Destroy`,
  and `Device.DestroyTextureView` drain scoped `AutoreleasePool`s on
  non-RunLoop Go threads, and Metal command-buffer completion callbacks delete
  their `blockPtrToID` `sync.Map` entries on invocation.
- **Phone measurements for the host**: five minutes of flight, Low Power
  Mode, and a cloud with degree-3 harmonics, natively on an iPhone 17 Pro
  Max (`docs/performance/iphone-native.md`).
- **A TinyGo build in `task ci`**: `task check-tinygo`, guarded on
  `command -v tinygo` as `check-ios` is on Xcode, builds `examples/canvas`
  and `examples/splats` with TinyGo, and the canvas browser test draws the
  TinyGo build in a headless Chrome.
- **Keep `Clusters` when a `GaussianCloud` holds patches**: `GaussianCloud`
  retains the base cloud's `Clusters` and clusters each non-empty patch once
  in `Insert`, appending new patches onto tail buffers without copying the
  base splats and returning the base geometry with zero allocations when no
  non-empty patches remain, so budgeted splat LOD stays active across
  patched captures.
- **GPU points (`Geometry.GPUPoints`)**: `GPUSession` draws `HardPoint` and
  `SoftPoint` discs straight from caller-owned 20-byte point records (`Records`)
  and indirect counts (`Indirect`), either unindexed or indexed through a
  `u32` selection buffer (`Items`) such as `nt3dclod.GPU`'s `Items()` and
  `Indirect()` buffers, clamping indirect counts on the GPU and supporting
  asynchronous GPU picking (`GPUSession.RequestPick`) on opaque points.
- **Per-feature glTF and 3D Tiles metadata (`EXT_mesh_features`,
  `EXT_structural_metadata`)**: `nt3d/tiles3d` decodes binary property tables
  (`Schema.DecodePropertyTable`, typed `Entity` getters, `FuzzDecodePropertyTable`);
  `nt3d/mesh/gltf` decodes `EXT_mesh_features` and `EXT_structural_metadata`
  into `Model.Structural` (`BindRoot`, `BindInstance`, `AtHit`, `AtGPUHit`);
  and `nt3d/tiles3d/scene` exposes `Tile.Structural`, `Tile.FeaturesAt`, and
  `Tile.GPUFeaturesAt` on streamed tiles.
- **Double-sided glTF materials without copying faces**: `Material.DoubleSided`
  draws, lights, shadows, and picks both sides of triangle meshes via lazy
  `CullModeNone` + `@builtin(front_facing)` WebGPU pipelines and two-sided
  software, wireframe, and BVH ray paths while keeping `SharedGeometry`
  instancing intact; `nt3d/mesh/gltf` sets `Material.DoubleSided` instead of
  duplicating reversed faces (including across `KHR_materials_variants`),
  halving vertex/index memory and `Options.MaxTriangles` budget usage, while
  `Model.Triangles()` and `Model.DrawnTriangles()` report authored and drawn
  triangle counts.
- **Gaussian clouds blend splat by splat across clouds**: every untextured
  Gaussian cloud of a frame is keyed as one slot, so overlapping clouds, such
  as the tiles of a streamed capture, blend in depth order where they meet.
  The GPU resolves each selected splat once a frame in a compute pass
  (`splat_resolve.wgsl`, 32 bytes a splat) and draws every cloud with one
  draw a depth slice; past what one binding holds the clouds take a slot
  each. `TestBlendOrderAcrossOverlappingSplatTiles` holds the order, and
  `TestGPUSharedSplatSlotMatchesSoftware` the picture.
- **External textures**: `NewExternalTexture` and `Texture.SetExternalView`
  let a `GPUSession` sample a caller-owned texture view (a compute shader's
  output) in place of uploaded pixels, with a fallback image for every
  other renderer; a view sampled in place may be any size (a1a5132,
  fa5ca08).
- **GPU boxes**: `Geometry.GPUBoxes` draws boxes from a caller-owned record
  buffer and indirect count with no CPU copy, the count clamped to the
  declared capacity by a tiny compute pass (2f8be2a).
- **GPU primitives example and lifecycle tests**: `examples/gpuboxes`
  (`task gpuboxes`) draws compute-written GPU boxes over a compute-written
  external texture in a GoGPU window, picks on the GPU without stalling,
  and replaces its buffers and view in flight; `lifecycle_gpu_test.go`
  covers replacement mid-flight, `Close` with picks pending, two sessions
  sharing a view, and resize (55e114d).
- **GPU picking**: `GPUSession.RequestPick` resolves a pixel asynchronously
  on the GPU, occlusion-aware, covering opaque meshes, boxes, GPU boxes and
  unsorted opaque points, through a one-pixel ID and depth pass in `Encode`
  and a staging readback started by `MarkSubmitted` and delivered by
  `PollPick`; hidden instances are neither reported nor occluding (7d234f9,
  ff78a6e).
- **Split software triangle rendering.** Mesh faces and drop shadows share
  the top-left coverage rule. Surface evaluation handles texturing, normals,
  material hooks, and cutout for both the color pass and the AO depth prepass.
  Hand-built frames retain their encoded-color default through `Frame.Linear`.
- **`Material` grouped by feature, with its lighting model explicit**:
  `Shading` and `Alpha` say what kind of surface it is, and `Phong`, `PBR`,
  `Normal`, `Emission`, `Transmission`, and `Toon` are groups that are off
  while zero. Nothing switches the model by being set, and a group for
  another model is an error.
- **Wrong input is an error, not a correction**: `Camera.Validate` and
  `Material.Validate`, returned by the scene as `Geometry.Validate` is.
  `FuzzCamera` holds that `Camera.Valid` always satisfies `Validate` and that
  an accepted camera draws.
- **One way to address a node**: scene methods take a `NodeID`, a method that
  reaches a subtree is `ApplyX`, and only `Find` and the create-or-replace
  shortcuts take a name. A test holds it.
- **Degrees for every angle on a camera or light**, under names that say what
  they measure, and flags that say "none" where zero means the default.
- **No terminal UI stack in the engine**: the wireframe renderer uses
  `nimbleterminal.dev/ntcanvas/grid` (ntcanvas v0.2.0), so the root package and
  `water`, `fur`, `mesh`, `clod`, `cam`, `sh`, `aabbtree`, and `math` no longer
  link Bubble Tea, Lip Gloss, or bubblezone; only `widget` does. A test fails
  if they do again.
- **The frame contract**: nodes declare their draw order
  (`Scene.SetNodeDrawOrder`) and carry application data (`SetNodeData`), a
  still is taken without touching level-of-detail memory (`StillFrame`), and
  the scene holds its look (`SetLook`). `Frame` is one slice of `Draw`s in
  place of four index-aligned slices, and `Geometry` is plain data with no
  unexported fields: what a scene knows about a geometry rides beside it in
  the `Draw`.
- **Pure-Go `KHR_texture_basisu` (KTX 2.0) and `KHR_materials_specular` +
  `Material.PBR.Specular.Color` / `PBR.Specular.Intensity`**: `nt3d/mesh/gltf` decodes
  KTX 2.0 BasisLZ/ETC1S, 19-mode UASTC, and uncompressed `VkFormat` textures
  (with None, Zstandard, and zlib supercompression, `Options.MaxBytes`
  enforcement, two-channel normal-map `Z` reconstruction, and fallback to
  `EXT_texture_webp` / `Texture.Source`) in pure Go with zero CGo, completing
  OGC 3D Tiles 1.1 `.glb` payload parity across native and WASM builds.
  `KHR_materials_specular` moves from `ignoredExtensions` into
  `supportedExtensions` (accepted in `extensionsRequired`), mapping to
  per-instance `Material.PBR.Specular.Color` and `Material.PBR.Specular.Intensity` across
  WebGPU and software PBR renderers without growing `instanceRecordSize`.

- **Interactive `KHR_materials_variants` and multi-LOD `.glb` inspection in
  `task meshes` and `task gogpu`**: `(*SceneAsset).LODTiers`, `Bounds`,
  `Triangles`, and `(*nt3dmesh.Model).LODTiers` inspect arbitrary assets for
  compilable `*_LOD0..N` subtrees; `task meshes -- model.glb` preserves PBR
  `SceneAsset` hierarchies, auto-collapses multi-LOD packs (`l` toggles auto vs
  raw, `[`/`]` step `SetLODBias`, `v` cycles colorways), and `task gogpu` adds
  matching `V`/`Shift+V` colorway and `D`/`-`/`=`/`0` LOD controls with live
  per-tier `LODTierInstances` HUD telemetry.

- **Multi-LOD `.glb` and multi-file `Scene.SetLOD` helpers**: `AssetNode.LOD`,
  `AssetNode.LODBounds`, and `AssetNode.LODVariantMaterials` extend `SceneAsset`
  so `Instantiate` binds shared `LODLevel` chains with synchronized multi-part
  prop bounds and `Scene.SetMaterialVariant` colorway switching across tiers.
  `(*SceneAsset).WithLOD` / `nt3dmesh.Model.LODAsset` / `Model.AddLODTo` collapse
  sibling `*_LOD0..N` subtrees in single or kitbash `.glb` packs, and
  `CombineAssetLOD` / `nt3dmesh.CombineLOD` / `AddLODModels` merge separate
  per-tier files while preserving `SharedGeometry` GPU instancing and BVH pick
  indexes.

- **glTF `KHR_materials_variants`, `Material.BaseColor`, and per-instance
  `Scene.SetMaterialVariant`**: `Material.BaseColor` packs per-instance sRGB
  albedo tint and transparent opacity into existing GPU instance uniforms so
  solid/tinted colorways switch without re-encoding mesh vertices or detaching
  `SharedGeometry`. `SceneAsset.Variants`, `AssetNode.VariantMaterials`,
  `nt3dmesh.Model.Variants`, and `Scene.MaterialVariants` / `MaterialVariant` /
  `SetMaterialVariant` (with `""` reset and automatic `SharedGeometry`
  reattachment) expose named colorways across independent instances, and
  `nt3d/mesh/gltf` decodes `KHR_materials_variants` (accepted in
  `extensionsRequired`) while pre-populating UVs and tangents needed by textured
  or normal-mapped variants.

- **glTF `KHR_mesh_quantization` and pure-Go `EXT_meshopt_compression`**:
  `nt3d/mesh/gltf` supports `KHR_mesh_quantization` (`BYTE` / `UNSIGNED_BYTE` /
  `SHORT` / `UNSIGNED_SHORT` `POSITION` and `TEXCOORD_n`, normalized `BYTE` /
  `SHORT` `NORMAL` and `TANGENT`, and quantized morph `POSITION` / `NORMAL` /
  `TANGENT` deltas) and a zero-CGo, WASM-safe `EXT_meshopt_compression`
  byte-stream decoder (`ATTRIBUTES`, `TRIANGLES`, and `INDICES` modes with
  `OCTAHEDRAL`, `QUATERNION`, and `EXPONENTIAL` post-filters, dummy `fallback`
  buffers, and normalized integer `rotation` / `weights` animation tracks),
  bounded by `Options.MaxBytes` and accepted in `extensionsRequired`.

- **glTF `EXT_texture_webp`, `EXT_mesh_gpu_instancing`, and `SceneAsset`
  `SharedGeometry` deduplication**: `AssetNode.Shared` (`*SharedGeometry`) and
  `SharedGeometry.Geometry` let `SceneAsset.Instantiate` bind shared triangle
  meshes via `Scene.SetNodeShared`, and `nt3d/mesh/gltf` caches undeformed
  static triangle primitives in `Model.Asset` (plus reflected handles for static
  mirrored nodes) so multi-node kitbash `.glb` packs and repeated `Model.AddTo`
  placements across geographic scenes share one GPU upload, instanced draw
  batch, and BVH pick index. `nt3d/mesh/gltf` also registers WebP decoding
  directly and supports `EXT_texture_webp` (with fallback to `Texture.Source`
  when an external WebP side file is absent) and `EXT_mesh_gpu_instancing`
  (`TRANSLATION`, `FLOAT` / normalized `BYTE` / normalized `SHORT` `ROTATION`,
  and `SCALE` accessors) in `extensionsRequired`.

- **`Scene.SetLOD` bias, hysteresis, and per-tier `FrameStats`**:
  `Scene.SetLODBias` / `LODBias` scales every `LODLevel.MaxDistance` (including
  finite final hide-beyond cutoffs) in `O(1)` via FMA-free `float64`→`float32`
  threshold scaling without touching node geometries or GPU/BVH caches, while
  bumping a scene bias epoch so budget steps take effect immediately.
  `Scene.SetLODHysteresis` / `LODHysteresis` (`[0, 0.5]`) remembers each visible
  LOD node's selected state across `Scene.Frame` calls, requiring `> D*(1+band)`
  to step coarser (or hide) and `< D*(1-band)` to step finer (or re-show),
  resetting on first frames, `SetLOD`, `SetVisible`, and bias changes.
  `FrameStats.LODTierInstances` (`[8]int`, folding `7+` into index `7`) reports
  drawn LOD instances per tier, showcased in `forest` (`[` / `]` bias `×0.9` /
  `×1.1`, `b` 5% hysteresis band).

- **Declarative `float64` camera paths (`nt3d/cam`, `nt3d/cam/spec`) and
  camera-relative world origins**: zero-dependency pure-`float64` packages
  (`nt3d/cam`, `nt3d/cam/ease`, `nt3d/cam/curve`, `nt3d/cam/frames`, and
  `nt3d/cam/spec` with JSON Schema `ntcamera.schema.json`) precompile JSON
  `camera_path` v1 rigs (YAML 1.2 as well, until it was dropped) into
  immutable `*nt3dcam.Path` trajectories that evaluate `CameraState` in
  ~0.2 µs with zero allocations (`Eval`, `EvalWith`, `EvalOverrides`,
  `Blend`, `Switch`, `FitRect`), supporting
  centripetal Catmull-Rom, cubic Bézier, clamped/periodic B-splines,
  Gauss-Legendre arc-length parameterization, `C¹` `Squad` and `Slerp`, Hanson &
  Ma Bishop parallel-transport tangent steering, causal `look` crossfades,
  banking `roll`, keyframed `fov` / `focal_length` / DoF hints, and
  timeline markers. `Camera.Origin` / `WorldEye`, `Frame.Origin`,
  `Scene.SetNodeOrigin` / `NodeOrigin` / `NodeWorldPosition`, and
  `Hit.WorldPosition` subtract `Camera.Origin` in `float64` before `float32`
  render, shadow, widget, and picking transforms for jitter-free geographic
  coordinates, paired with `CameraFromState`, `StateFromCamera`,
  `SceneResolver`, `Frame.DynamicLineWidth`, `AppendCameraPathOverlay`, and the
  `campath` demo.

- **Clearcoat & Sheen on `Material` + glTF `KHR_materials_clearcoat` and
  `KHR_materials_sheen`**: `Material.PBR.Clearcoat.Amount` and
  `Material.PBR.Clearcoat.Roughness` (`0..1`) add an energy-conserving dielectric
  top layer (`PBR.IOR = 1.5`, `F0 = 0.04`) evaluated along the unperturbed
  geometric surface normal with independent prefiltered GGX environment IBL,
  direct GGX specular, and quantized cel lacquer highlights in `PBR` + `Toon`,
  keeping base normal maps (car-paint flakes, wood grain, rain-wet cobblestones)
  underneath a smooth glossy coat. `Material.PBR.Sheen.Color` and
  `Material.PBR.Sheen.Roughness` (`0..1`) add an Estevez & Kulla Charlie microfiber
  grazing/retroreflective lobe with Neubelt visibility, directional-albedo base
  energy scaling, ambient cloth sheen, and quantized cel cloth bands across
  both WebGPU and software renderers while preserving `Scene.ApplyMaterial` GPU
  mesh buffers and `SharedGeometry` instancing. `nt3d/mesh/gltf` promotes
  `KHR_materials_clearcoat` and `KHR_materials_sheen` out of
  `ignoredExtensions` into `supportedExtensions`. Showcased in `lights` (`e`
  `coat+sheen` preset) and `toon` (rain-slick coated street ribbons and
  cloth-sheen articulated pennant).

- **Softened toon cast shadows (`ToonStyle.ShadowSoftness`) and crease lines on
  deforming & see-through meshes**: `ToonStyle.ShadowSoftness` (`0..1`) pairs a
  continuous separable tent PCF shadow filter (`1.5..4.0` texels, `sinc²`
  frequency response across directional, spot, and point shadow maps) with a
  decoupled cast-shadow band transition (`toonShadowFactor`), eliminating
  stair-stepped shadow-texel teeth on large city streets while keeping curved
  characters' `N·L` cel bands crisp in sunlight and avoiding mid-band contour
  rings. `OutlineStyle.Crease` now renders architectural/mechanical crease
  linework on deforming (skinned, morphed, in-place vertex-updated, and single-
  or instanced-`VertexDisplacement`) and see-through (`AlphaCutout` textures and
  `Material.Shader`, post-depth `Transmission`, sorted `AlphaTransparent`, and
  Weighted Blended `Frame.OIT` at 1× and 4× MSAA) meshes across both WebGPU and
  software renderers, reusing GPU crease buffers via `WriteBuffer`. Showcased in
  `toon` (`s` soft street shadows, refractive/translucent inked transit shelter,
  and `a` breeze-animated skinned pennant), `shapes` (`b` + `t`), `animate`, and
  `characters`.

- **Data-driven shader hooks (`VertexDisplacement` and `MaterialShader`)**:
  `Geometry.Displacement` (`NewVertexDisplacement`,
  `NewVertexDisplacementWithParameters`, `WithParameters`, `WithMaxDisplacement`,
  `Scene.ApplyDisplacement`) and `Material.Shader` (`NewMaterialShader`,
  `NewMaterialShaderWithParameters`, `WithParameters`, `Scene.ApplyMaterialShader`)
  pair immutable WGSL (`fn nt3dDisplace` / `fn nt3dMaterial` plus `Time` and up
  to `MaxShaderParameters = 16` `vec4` uniforms) with pure-Go fallbacks
  (`VertexDisplaceFunc` / `MaterialColorFunc`). WebGPU compiles lazily cached
  per-hook shader programs shared across `GPUSession.NewView`, recycles uniform
  buffers via `WriteBuffer` without mesh re-uploads, preserves `SharedGeometry`
  instancing, pads culling/shadow/picking bounds from rest bounds by
  `MaxDisplacement` without drifting `DropShadow`, and keeps software rendering,
  directional/point/spot shadow maps (including procedural `AlphaCutout` shadows),
  silhouette outlines, wireframe, and `Scene.Pick` / `GPUSession.Pick` in parity.
  `MaterialShader` evaluates in linear light with unclamped HDR output (`> 1.0`
  feeding `Bloom` and tone mapping) and procedural alpha feeding `AlphaCutout`,
  alpha blending, and `Frame.OIT`. Showcased in `procedural` / `terrain` (`w`
  toggles live wave displacement + crest material shader hooks).

- **In-place fixed-topology mesh updates, `Material.EnvironmentReflect`, and
  subtree `Scene.ApplyMaterial`**: `Scene.SetNodeVertices`,
  `Scene.UpdateNodeVertices`, `Scene.SetNodeVerticesWithTangents`, and
  `(*nt3dwater.WaveTile).Apply` update animated mesh vertices and tangents
  without re-validating or cloning indices/UVs/materials, skip `O(V + I)` frame
  re-validation via mesh certificates and smooth-grid `outlineNormals` map
  allocations, and overwrite existing WebGPU vertex buffers via `WriteBuffer`
  with reusable scratch buffers (~5.2× faster CPU scene updates and zero GPU
  buffer reallocations). `Material.EnvironmentReflect` opts classic
  `Phong.Reflectivity` and `PBR` surfaces into environment reflections while
  `Frame.EnvironmentBackgroundOnly` keeps diffuse environment SH lighting off
  for the rest of the scene. `Scene.ApplyMaterial` atomically validates and
  replaces (or clears) materials across indexed meshes in a subtree—including
  `SharedGeometry`, `LOD` tiers, and deformed meshes—preserving GPU mesh
  buffers and instanced `SharedGeometry` when vertex-baked fields are unchanged.

- **Radiance `.hdr` panoramas, `SpotLight` + `KHR_lights_punctual`, and Weighted
  Blended Order-Independent Transparency (`Frame.OIT`)**: `NewHDREnvironment`
  decodes Radiance RGBE (`.hdr` / `.pic`) panoramas (adaptive RLE and
  uncompressed, `EXPOSURE`, and `-Y/+Y`/`+X/-X` orientations) with zero
  dependencies, feeding unclamped `RGBA16Float` radiance into the 6-level GGX
  specular IBL mip chain, degree-2 SH diffuse sky, HDR sky background pass,
  `Bloom`, and `ACESToneMap` on both WebGPU and software (with 8-bit wireframe
  fallback). `SpotLight` (`InnerCone`, `OuterCone`) adds smooth quadratic cone
  attenuation and single-face 2048² perspective shadow maps alongside
  `SetNodeLight` / `NodeLight` / `Lights` / `SceneLights` and glTF
  `KHR_lights_punctual` decoding (`directional`, `point`, and `spot` lights on
  scene nodes). `Frame.OIT` (`WithOIT` / `SetOIT` on `nt3dwidget`) implements
  McGuire & Bavoil Weighted Blended OIT across `RGBA16Float` accumulation +
  `R8Unorm` revealage targets on WebGPU (compatible with both 1× and 4× MSAA and
  shared across `GPUSession.NewView`) and matching float accumulators in
  software, eliminating mesh-order popping on intersecting glass and multi-layer
  shells. Showcased in `lights` (`HDR IBL` and `spotlights` presets), `shapes` /
  `meshes` (`t` cycles `opaque` → `glass (OIT)` → `glass (sorted)`), and
  `examples/gogpu` (`-env`, `-oit`, `HDR Studio Sun`, `Spotlights`, `N` OIT).
- **Cook-Torrance GGX PBR, ORM maps, roughness-filtered IBL, HDR emissive
  materials, and glTF material extensions**: unified `Material` gains `PBR`,
  `PBR.Metallic`, `PBR.Roughness`, `PBR.IOR`, packed linear `PBR.ORMMap` (`NewORMMap`,
  `NewShaderORMMap`, `Scene.SetNodeORMMap`, `PBR.OcclusionStrength`), and HDR
  `Emission.Color` / `Emission.Intensity` / `Emission.Map` (`Scene.SetNodeEmissiveMap`) on
  both WebGPU (consolidated 8-binding material group + procedural GPU mip
  downsampling + 6-level GGX-prefiltered environment specular mip chain) and
  software, composing with `Toon` and `Transmission`. `mesh/gltf` decodes real
  PBR factors, packed/merged ORM textures, emissive maps, and
  `KHR_materials_emissive_strength`, `KHR_materials_ior`,
  `KHR_materials_transmission`, and `KHR_materials_volume`.
- **4× WebGPU MSAA and GPU post-processing pipeline**: `Frame.MSAA` enables 4×
  hardware multisampling across every WebGPU scene pass, transmission snapshot,
  and GPU depth pick (`GPUSession.NewView` shares both 1× and 4× pipeline sets,
  while software and wireframe gracefully ignore `MSAA`). `Frame.PostProcess`
  adds screen-space ambient occlusion (`SSAO` with bilateral depth blur), a
  five-level `RGBA16Float` HDR `Bloom` pyramid, `Exposure`, `ReinhardToneMap` /
  `ACESToneMap`, and `Vignette` on GPU (`Renderer` and `GPUSession`, including
  `Viewport`, `Load`, and crisp post-resolve `Overlays`), with tiered CPU
  software fallbacks (exact HDR exposure/tone mapping/vignette, quarter-res
  two-level bloom, and `Complete`-only SSAO) and wireframe no-op. Exposed in
  `nt3dwidget` (`WithMSAA` / `SetMSAA`, `WithEffects` / `SetEffects`), the
  demos (`--msaa`, `--effect`, `x` AA and `e`/`p` post presets in `fur`,
  `mipmaps`, and `lights`), and `examples/gogpu` (`-msaa`, `-post`, `4`/`M`,
  `F12`/`X`).
- **Toon shading, crease lines, and the toon demo** (`2d82e04`…): `Material.Toon`
  / `ToonStyle` and `Scene.ApplyToon`, banded diffuse and cast shadows with a
  shade tint, flat specular, and rim; `OutlineStyle.Crease` for sharp-edge
  ink on opaque rigid meshes; both in the GPU and software renderers. The
  `toon` demo shows them on Spot, the robot, and a baked Flatiron block.
- **GPUSession, GoGPU desktop viewer, world-unit & split-normal outlines, budgeted plain point clouds, and single-pass AABB raycast** (`ba2f565`…`adac237`):
  - **Host-supplied GPU rendering (`GPUSession` / `GPUTarget`)**: `NewGPUSession`,
    `NewGPUSessionFromProvider`, `Encode`, and `Render` resolve frames directly into a
    caller-owned `*wgpu.TextureView` (`RGBA8Unorm`, `RGBA8UnormSrgb`, `BGRA8Unorm`,
    `BGRA8UnormSrgb`, or `RGBA16Float`) on a caller-owned `*wgpu.Device` and
    `*wgpu.CommandEncoder` without CPU readback, with sub-rectangle resolve
    (`GPUTarget.Viewport`) and coverage-preserving alpha composition (`GPUTarget.Load`).
  - **Shared GPU resources (`NewView` & `ntgpuimage` `v0.6.0`)**: `(*GPUSession).NewView()`
    shares compiled pipelines, bind group layouts, shaders, and ref-counted geometry,
    Gaussian splat, procedural/image texture (`ntgpuimage.NewFromDevice`), and
    environment/reflection panorama (`Texture.View()` / `Texture.Sampler()`) caches
    across viewports and windows while isolating per-view uniforms, transforms, sort
    buffers, and targets. `Pick` / `ReadDepth` read the session's hardware depth buffer
    to accelerate picking while warming static BVH indexes in the background, and
    `RenderToImage` / `RenderToImageInto` capture offscreen `*image.NRGBA` frames on the
    session's device reusing its caches (`ba2f565`…`1452f77`).
  - **Desktop GoGPU application (`examples/gogpu`)**: `task gogpu` runs all 18 gallery
    demos (`-demo <name>`, `[` / `]`, interactive HUD dropdown menu `M`, and demo
    shortcuts) plus a 3D model and Gaussian splat viewer (`-file <path>` and window
    drag-and-drop) with GPU-depth picking, 3D callout annotations, a 3D transform
    gizmo (`G`: `Translate` -> `Rotate` -> `Scale` -> `Off` with per-axis and uniform
    handles), an interactive top-right 3D Camera Orientation Triad (`+X`/`-X`/`+Y`/`-Y`/`+Z`/`-Z`),
    lighting/environment/shadow controls (`1`–`5`, `E`, `K`), PNG screenshot (`P`) and
    animated GIF turntable capture (`T`), picture-in-picture sub-viewport (`V`), `Load`
    compositing (`L`), supersampling (`S`), and multi-window GPU sharing (`2`).
  - **Outlines, budgeted point clouds, and AABB raycast** (`adac237`):
    `OutlineStyle.Units` (`WorldUnits`) scales outlines with distance, and vertices
    sharing a position with split normals expand along their 18-bit position-averaged
    contour normal on both GPU and software. Clustered plain alpha-blended point clouds
    (`HardPoint`, `SoftPoint`, sprites) participate in `Frame.SplatBudget`, and
    `nt3daabbtree.Tree.RayCast` slab-tests each leaf once.
- **`v0.7.0`** (`0293cb9`…`9e2c4b6`): `SetBindingLimit` / `AdoptBindingLimit` up to
  1 GiB, `nt3d-palette` and `nt3dsog.Encode` for SOG v2 SH-palette bundles, and
  unclamped software transparent blending headroom matching the GPU's `RGBA16Float`
  target.

- **`v0.6.0`** (`f44ada1`…`e2664cf`): spherical-harmonic palettes below.
- **SH palettes**: a Gaussian geometry keeps its spherical-harmonic bands
  above DC as a palette of up to 65,536 centroids shared by pointer
  (`Geometry.GaussianSHPalette`) with a 16-bit label a splat
  (`GaussianSHLabels`), DC staying per splat, so a million degree-3 splats
  take about 49 MB plus at most 2.9 MB of palette instead of 92. Both
  renderers resolve the palette, inside the two existing SH buffers.
  `nt3dmesh.BuildSHPalette` builds one by deterministic two-level k-means
  (a million splats in about 2.5 s on an M5 Max), at load through
  `Options.SHPalette` (`Keep` by default, which keeps a SOG's own palette;
  `Build`; `Expand` for the old per-splat shape) or in the background with
  a swap, as the meshes demo's `w` shows; `ExpandSHPalette` inverts
  (`f44ada1`…`e2664cf`).
- **`v0.5.0`** (`2bfe699`…`6ddfaf3`): budgeted splat level of detail below.
- **Budgeted splat LOD**: every splat decoder clusters its clouds at load
  (`Geometry.Clusters`; `nt3dmesh.Options.NoClusters` opts out), and both
  renderers draw a per-frame subset under `Frame.SplatBudget` (default one
  million): each visible cluster gets a prefix of its spread order sized by
  its projected area, survivors scale by 1/√f to keep coverage, the GPU keys
  and sorts only the selection, and `Frame.SplatSelection()` reports drawn
  and resident counts. Shares are continuous, so the clustered-LOD items on
  the renderer consuming selections directly and on flicker between levels
  are closed. A store-time validation certificate stops `Render`
  re-validating stored geometry each frame (a 1M-splat frame 28→7 ms)
  (`2bfe699`…`6ddfaf3`).
- **`v0.4.0`** (`8e1e04d`…`72c0fcc`): water, from shared Gerstner wave
  surfaces with wakes, buoyancy, drag and planing hull forces, flow maps,
  transmission, refraction and absorption, environment reflections, and soft
  particles to the water demo's driven craft; then the three splat projects
  below: SOG and compressed PLY decoding, global GPU splat sorting, and
  compact GPU splat storage.
- **Compact GPU splat storage**: Gaussian splats upload as 24-byte half-float
  axes and one byte per SH channel at SPZ's quantization (bands clamp to ±1),
  decoded in the shader, so a geometry holds 2,796,202 degree-3 splats instead
  of 699,050 and Niantic's SPZ samples open as one slab each;
  `PointStyle.Precise` keeps the float records and `MaxPreciseGaussians`
  their limit (`75fbc7c`…`8d11e63`).
- **Global GPU splat sorting**: blended points sort on the GPU every frame
  across every alpha point geometry, to within one of 64 depth slices, with
  transparent meshes and additive points interleaved by slice; the software
  renderer orders by the same plan, so overlapping clouds and the slabs of a
  big cloud blend in order (`8f49a76`…`f5bbd25`).
- **SOG and compressed PLY decoding**: PlayCanvas SOG versions 1 and 2
  (`.sog` bundles and unbundled `meta.json`) in `nt3dmesh/sog`, and
  SuperSplat compressed PLY in `DecodePLY`, into the same Gaussian geometry
  as PLY and SPZ. A shared `GaussianSH` helper assembles point-major
  coefficients for every splat decoder, and registered sniffs may claim a zip
  before it defaults to 3MF (`3336623`…`9f66b22`).
- **gloss on `nt3dmesh`**: gloss decodes STL, OBJ, PLY, and 3MF through
  `nt3dmesh` (gloss `aa49fd3`, `ef31abc`, `e21ce3f`) and draws its export
  outlines from `RenderSoftware`'s normalized depth with relative thresholds,
  so no view-distance helper was needed. nt3d's side was `Model.Keep`,
  `RenderSoftware`, and the 3MF `Model.Summary`.
- **`v0.3.1`**: adopted `ntpicture` `v0.1.1`, `ntcanvas` `v0.1.1`, and
  `go-booba` `v0.10.2` for the web demos (wheel events as SGR mouse buttons,
  OSC 52 clipboard from wasm) (`0350219`, `5a0a3b8`).
- **`v0.3.0`** (`18023bb`): the AABB tree, tangent frames, SPZ splats, cutout
  mips, mipmapped shader textures, and clustered LOD below; the widget's
  `PickMsg` carries the click's world ray (`be53a91`).
- **Dynamic AABB tree (`nt3daabbtree`)**: a generic `Tree[T]` spatial index
  with insert, remove, update, inclusive overlap and near-first ray queries,
  Box2D-style balancing, and the spatial index guide (`d419650`…`2784ca9`);
  `Ancestors`/`Walk` and the AABB tree demo of clicked-box ancestry and
  drifting updates (`6609285`…`99621f5`).
- **Tangent frames for normal maps**: authored `Geometry.Tangents` (glTF
  `TANGENT`), MikkTSpace-compatible generation at scene upload and in the
  glTF loader (per corner, splitting vertices), skinned and morphed frames
  on both renderers, the per-triangle basis as fallback (`76c4cb0`…`6c500b5`).
- **SPZ Gaussian splats**: Niantic's compressed format, versions 2 to 4, in
  `nt3dmesh/spz`; point limits from the WebGPU binding (`MaxPoints`,
  `MaxGaussians`) and big clouds split into slabs (`552bee4`…`b7febd6`).
- **Coverage-preserving alpha mips for cutouts**: a chain per cutout texture
  whose alpha is rank-matched to full size, sampled trilinearly by both
  renderers; `Material.FullSize` for comparing, `m` in the fur demo
  (`5f112e3`…`29e8691`).
- **Clustered LOD selection (`nt3dclod`)**: median-split clusters with a
  progressive item order, CPU and WebGPU compute selection (frustum culling,
  distance levels, indirect draw arguments) that agree, the point cloud demo
  of a million points, and the clustering guide (`cdc18b0`…`7ec5cbd`).

- **Shared spherical harmonics**: `nt3dsh` provides degree 0–3 real SH,
  projection, rotation, diffuse convolution, and a shared Go/WGSL basis.
  Gaussian PLY retains full view-dependent SH; image and analytic environments
  use nine-coefficient diffuse lighting. Model-viewer DC/full-SH controls and
  a rotatable SH studio lighting preset exercise both uses.

- **3D Gaussian splatting (first version)**: standard uncompressed 3DGS PLY
  with DC color, anisotropic GPU ellipses using the point pipeline and CPU radix
  sorting, matching software ellipses, wireframe centers, and an embedded gallery
  sample. See the rendering guide for count budgets and ordering limitations.

- **glTF hierarchy, cameras and texture transforms**: static and animated files
  instantiate reusable `SceneAsset` trees; node cameras expose authored perspective
  and orthographic lenses, roll, and animated poses. `KHR_texture_transform` and UV
  set overrides feed independent color/normal UVs on GPU and software. Flat rest-pose
  objects remain available. Generic animation, skins and gallery demos shipped earlier.

- **Particle updates and atlas sprites**: `SetNodePoints` / `UpdateNodePoints`
  preserve snapshots, skip unrelated validation/copies and bounds scans, and
  reuse GPU buffers with range uploads. Image sprites and per-point atlas frames
  support opaque cutouts, alpha and additive blending on GPU and software;
  wireframe uses dots. The particles demo uses the fast path and `t` toggles sprites.


- [x] **Silhouette outlines** — configurable pixel-width back-face hulls on GPU
  and software, with depth, alpha, animation, and supersampling support; `b` in
  the shapes and characters galleries.

- [x] **Normal-map rendering** — linear-data textures, matching GPU/software
  diffuse/specular/environment shading, morph/skin support through generated
  triangle bases, glTF material mapping, and the lights gallery's `n` toggle.

- [x] **Environment sky and diffuse IBL** — gradient or equirectangular image,
  shared GPU/software lighting, terminal sky fallback, and lighting gallery presets.

- [x] **World-anchored labels and billboards** — textured, depth-tested scene
  geometry with pixel/world sizes, fixed or camera-facing orientation, shared
  instances, picking, and terminal text fallback. Terrain gallery annotations.

Recent milestones, newest first:

- [x] **Point-light shadows and fixed drop-shadow floors**: six-face point maps
  on GPU/software; `DropShadow.FixedFloor` / `FloorZ` keep discs on a world plane.
  Lights demo: `s` shadows, `l` presets, `b` lift shapes.

- shadows: drop discs and directional shadow maps, both renderers; `s` in
  lights and forest (API: `b19983c`, `bf7b9ad`)

- `v0.1.0`: the first release, at `nimbleterminal.dev/nt3d`
- `749834b`…`d5a711f` sprite points: soft, sized in world units, alpha and additive blending, both renderers, 20-byte GPU records; the particles demo
- adopted `ntpicture` `v0.1.0` (stale-frame reporting, `KeepOnMainScreen`); no more sibling checkout
- lighting rig: hemisphere ambient, up to eight directional and
  point lights, per-pixel diffuse, both renderers; the lights demo
- adopted `ntgpuimage` `v0.3.0` (sRGB, mipmaps, samplers, anisotropy); no more sibling checkout
- `e1f3f0a`, `c30c9b4` anisotropic texture filtering (`Frame.Anisotropy`), both renderers; in the mipmaps demo
- `1d860e7` 3MF `Model.Summary`: bounds, area, and mesh counts past the triangle limit (for gloss)
- `6e4685a`, `cf8172c` forest demo of shared geometry; transforms check only
  the subtree they move (updating every node was quadratic: 3.3 s for 5,000)
- `83f3da2`, `cd7488b` mipmaps and linear-light texture filtering, both
  renderers; mipmaps demo (`83b4925` builds against the sibling `ntgpuimage`)
- `4fe7974` `RenderSoftware`: software pictures with their depth buffer (for gloss's outlines)
- `3a1ccc4` shared geometry and GPU instancing (`NewSharedGeometry`, `SetShared`)
- `b79bfc1` widget `Keep()`: leave the last frame on screen at exit (for gloss)
- `4cd35b4`, `2c577bc` mesh format registry; glTF in `mesh/gltf`, `mesh/formats` bundle
- `c82960e`, `768c46c` specular highlights and fog
- `bf94678` linear lighting, blending, and supersampling
- `60162d9`, `972f2a4` transparency blending; glass in the shapes demo
- `73bf4d8` picking through cutout gaps
- `e243240` per-node frustum culling
- `b84c180` frame rate and render time in the demos
- `1c75f12` touch controls (booba Terminal Actions) in the web demos
- PLY range grids and Stanford `.conf`; leaner wasm demos; fur fins and fur
  without UVs; texture repeat; supersampling and post-processing; PLY reading
