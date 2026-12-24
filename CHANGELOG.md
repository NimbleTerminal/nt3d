# Changelog

## Unreleased

### Added

- `nt3dcam.Path.ControlPointFractions`: how far along a camera path each of its control points is, as the fraction `TimingSegment.To` takes, so timing can arrive at a given point at a given moment. It is nil for a B-spline, which does not pass through its points.
- `nt3dcam.Path.Position`: where a path is at a moment, without working out where it looks.
- `nt3dcam.LookSegment.Level`, `"level": true` in a document: a camera that looks along its path keeps the horizon level, where it otherwise tilts on a path that climbs and turns. Within about 15 degrees of straight up or down, where a level camera would spin, it rolls evenly from the level it leaves to the one it comes to. `nt3dframes.NewLevel` makes the frames. Looks without it are as before.

### Fixed

- `GPUSession.SetReleaseCPU`: releasing a mesh's CPU copy no longer races the scene. The renderer cleared slices inside the scene's own geometry, from its goroutine, so a pick index being built (by a first `Pick` or `WarmPickIndices`) could panic or miss the mesh for good, and `Scene.Frame` and scene edits raced a frame rendering elsewhere, which `Scene` promises is safe. The scene now lets go of released slices itself when it next makes a frame or an upload frame, or reports `HeldCPUBytes`; an app that stops making frames after an upload calls one of these once more to free them. A frame made before a release can be picked repeatedly: its second pick missed.
- `RenderSoftware` returns a `*CPUReleasedError` for a frame whose geometry or textures were released, as `NewSoftwareRenderer` does and the guide says. It returned a picture without them and no error.
- glTF: `Options.MaxBytes` stops a file of Gaussian splats, compressed with SPZ or not, when the limit is reached. The first of the decoder's two passes had no limit for splats, so a 14 KB file naming one cloud 24 times unpacked over 1 GiB under a 64 MiB limit before it was refused.
- SPZ: versions 2 and 3 are unpacked to the end of their arrays and no further. Extension data after them counted against `MaxBytes`, and was unpacked to be thrown away.
- Occlusion: a mesh with morph targets no longer has its clusters cut again, or its `Occluders` compiled again, for every frame with `FrameOptions.Occlude` on (11 ms a frame for two meshes of 80,000 triangles). Like a skinned mesh, it now hides others only through its `Boxes` or `Occluders`, and is hidden whole rather than in part.
- Software: huge finite repeating texture coordinates (such as `1e30`) and non-finite coordinates or LODs no longer overflow `int64` texel indices or produce `NaN` samples, and `encode8` / `softwareTarget` guard non-finite color and alpha values instead of panicking on `amd64` table lookup (found by `FuzzLayeredMaterial`).
- `nt3dclod.GPU`: the GPU selection of clustered points works in browsers. Its shader named a variable `common`, a word WGSL reserves, which Chrome refuses and the native translator accepts, so no pipeline was made and nothing was selected.
- `nt3d/cam`: a path with many consecutive points in one place is built in time proportional to its length. Each sample at rest searched the whole curve for a part that moves, so `nt3dcamspec.Parse` took 12 s over a 200 KB document of one repeated point. The camera faces the way it did.
- `nt3dcamscene.SceneResolver`: paths that look at each other, or at themselves, no longer evaluate each other's looks. Each look fading into the next multiplied the time of one `Eval` by about ten, so a path with five took 0.8 s a frame. The new `Path.Position` gives a path's place alone, for resolvers of your own.
- `nt3d/cam`: a camera that looks along a closed path no longer snaps in roll where the loop begins again, by 27 degrees on one that climbs and dives. The roll is spread over the whole loop, so such a camera is rolled a little differently on the way; open paths, and closed ones that stay level, are as they were.
- `nt3d/cam`: a camera that looks along a curve out and straight back stays level when it turns about. Rounding chose how far it rolled, so nearly half of such paths came back tilted by more than 5 degrees.
- `nt3d/cam`: a path whose easing takes the lens out of range is an error. A `cubic-bezier` that overshoots could make an aperture, focus distance or clip plane negative, or a field of view one that no camera has, for part of the way.
- `nt3d/cam`: rotation keyframes with `squad` interpolation turn smoothly however unevenly they are spaced in time. The angular velocity jumped at a keyframe with neighbors at different distances, fourfold where one was four times as far. Evenly spaced keyframes give the same rotations as before.
- `nt3d/host`: resizing a native window by its edge on macOS no longer leaves the left button held, so that the scene followed the mouse until the next click. A press on the title bar or an edge makes no gesture, and a drag under way ends as `Canceled` when the window is resized.
- `nt3dcamspec`: a path with a timing `Start` and no segments, which goes on from there at constant speed, can be written as a document and read back. The document had an empty list of segments, which is refused; `"timing": {"start": 0.25}` is now one of its own.

### Breaking changes

`nt3d/cam/spec` reads and writes JSON only. Its YAML parser and writer are gone. A document in braces that is not JSON, with a trailing comma, a comment or bare keys, was read as YAML and is now an error.

| Before | After |
| --- | --- |
| `nt3dcamspec.ParseYAML(data)` | write the document as JSON, and `nt3dcamspec.Parse(data)` |
| `nt3dcamspec.ParseJSON(data)` | `nt3dcamspec.Parse(data)` |
| `nt3dcamspec.MarshalYAML(doc)` | `nt3dcamspec.MarshalJSON(doc)` |
| `nt3dcamspec.Compile(yaml, opts...)` | `nt3dcamspec.Compile(json, opts...)` |

A malformed document is an error that names the place. The parser filled in, cut short or ignored what its own JSON Schema refuses, and the schema let through fields that mean nothing where they stand; a test now holds that both take the same documents.

| In a document | Before | After |
| --- | --- | --- |
| A point, `up` or handle of other than 3 numbers, or a rotation of other than 4 | missing numbers were `0`, extra ones dropped | an error |
| A required field left out, such as a timing segment's `to` or a keyframe's `v` | `0` | an error |
| A `null`, a field given twice, a name in the wrong case | skipped, the last one used, accepted | errors |
| An empty `look`, or an empty list in `lens` | ignored | an error; leave the field out |
| A look's field that belongs to another mode, a `fallback` beside a `point`, `sensor_height` without `focal_length` | ignored | an error; remove it |
| An easing that takes the field of view, aperture, focus distance or a clip plane out of range, also in `nt3dcam.NewPath` | evaluated as it came | an error; overshoot less |

### Changed

- WebGPU: a light's shadow map no longer comes with a color texture of its size (4 MiB for a directional or spot light's 2048×2048 map), and cutout and clipped meshes cast their shadows in the same pass as the rest, where they added a second pass to every face of the map. Holdouts and cutout shadows are drawn by depth-only shaders. The pictures are the same.
- `nt3dcamspec.Compile` builds the path once, where it built it three times to check it.
- `nt3d/mesh` and the formats under it no longer link `net/http`, which takes 450 KB of 1.7 MB off the compressed WebAssembly of a small program that only reads meshes. Metadata schemas and property tables, which glTF and 3D Tiles share, are in a package of their own, `nt3d/tiles3d/metadata`. `nt3dtiles3d` keeps its names for them, so nothing that uses them changes.
- Occlusion: a mesh is cut into clusters when `FrameOptions.Occlude` is first asked for, not whenever it is set. A program that never asks sets a mesh of 200,000 triangles in half the time and holds about 4 MB less for it. In one that does, the first frame with `Occlude` cuts the meshes already set that it has in view, and those set later are cut as they are set, as before. `GPUSession.SetReleaseCPU` still has every mesh cut, before its vertices go.

## v0.16.2 (2026-12-22)

A merged mesh can now draw several repeating surfaces in one batch through
layered 2D array textures (`NewTextureArray`, `NewNormalMapArray`,
`NewORMMapArray`), with each vertex naming its layer in `Geometry.Layer`,
`Material.Layers` scaling surface multipliers and overriding outline width
and color per layer without atlas mipmap bleed or UV-wrap seams, and
`Outline.Crease` drawing seam lines wherever the layer changes. Frames with
`FrameOptions.Occlude` now cull hidden draws and sub-mesh triangle clusters
conservatively on the CPU using a `128×72` hierarchical depth pyramid,
working with optional convex `Geometry.Occluders` or automatically from
opaque geometry across WebGPU, software, wireframe, and picking alike. A
streamed 3D Tiles tileset now takes its credits from the tiles on screen,
splitting `asset.copyright` on semicolons and ranking each glTF's credits
by how many shown tiles carry them, as CesiumJS does, before falling back
to a tileset's own copyright. Nothing that compiled against v0.16.1 stops
compiling; `Asset.Credits()`, `Tile.Credits`, and `Tileset.Credits()` now
return semicolon-separated copyrights split into parts rather than as one
line.

### Occlusion culling

- Conservative sub-node occlusion culling (`FrameOptions.Occlude`, `FrameOptions.OcclusionScratch`, `Occluder`, `Geometry.Occluders`, `Frame.Occluded()`, and `FrameStats.{DrawSpans, OcclusionTested, OccludedDraws, OccludedClusters, OccludedTriangles}`): when `FrameOptions.Occlude` is enabled on `Scene.FrameInto` or `Scene.StillFrameInto`, `nt3d` rasterizes near opaque occluders into a reusable `128×72` hierarchical depth pyramid on the current frame's view-projection matrix (zero latency across fast camera motion, sharp turns, camera cuts, and stateless `StillFrameInto`, with zero steady-state allocations when `OcclusionScratch` is supplied) and skips both whole occluded draws and hidden sub-mesh triangle clusters across WebGPU (native, browser, TinyGo, and iOS), software, wireframe, and picking alike. Indexed meshes are partitioned in place into contiguous ~128-triangle clusters (retaining original `Indices` order and `Hit` primitive indices, and surviving `GPUSession.SetReleaseCPU`), with adjacent visible clusters coalesced into merged `FirstVertex` spans so merged multi-building tiles shed hidden geometry without multiplying draw batches. Opaque geometries may optionally supply coarse solid convex `Geometry.Occluders` (`Occluder.Box` or an extruded convex XY `Occluder.Footprint` prism `[MinZ, MaxZ]`, preserved across `Clone`, `TransformGeometry` yaw/scale/translation, and `MergeGeometry`, and rejected by `Validate` and `Scene.ApplyMaterial` on cutout, edge-on, transparent, transmissive, and holdout materials); when `Occluders` is empty, `nt3d` falls back automatically to opaque `Boxes` and silhouette-free opaque mesh clusters, and exits immediately at high wide views where no occluder spans a few grid cells. Camera-occluded shadow casters whose bounds can shadow visible receivers remain in the shadow map pass while skipping camera, SSAO, outline, crease, blend, and pick passes, and omitted camera-occluded draws preserve their light-space `fitShadow` bounds so directional, spot, and point shadow maps never shift or swim.

### Materials and textures

- Layered 2D array textures let a merged mesh sample several repeating surfaces in a single draw batch without mipmap bleeding or UV-wrap seams across atlas neighbors. `NewTextureArray`, `NewNormalMapArray`, and `NewORMMapArray` build sRGB color, linear normal, and linear ORM `*Texture` arrays from same-sized `[]image.Image` slices (returning an error naming the first layer whose dimensions differ), with per-layer mipmaps (`NoMipmaps`, `GPUMipmaps`, `KeepCPU`, and coverage-preserving cutout chains). `Texture.Layers()` reports the layer count (`1` for ordinary textures, `0` for `nil`), `Texture.UpdateLayer(i, src)` replaces one layer in place without rebuilding or re-uploading the rest, and uploading a texture wider in layers than the GPU device's `MaxTextureArrayLayers` limit returns an error rather than clamping.

- `Geometry.Layer` (`[]uint16`, or `nil` for layer `0`) selects a 0-based texture layer per vertex across `Material.Texture`, `Material.Normal.Map`, `Material.PBR.ORMMap`, and `Material.Emission.Map` on WebGPU (native, browser, TinyGo, and iOS) and software alike. Single-layer maps mixed onto a layered material sample layer `0`; all multi-layer maps (and any `Material.Layers` table) must agree on the layer count, and out-of-range vertex layers are rejected by validation. `Repeat`, `UV`, `NormalUV`, `Tint`, cutouts, shadows, outlines, crease lines, `MergeGeometry`, `SharedGeometry`, LOD tiers, `SetReleaseCPU`, `Frame.Stats`, and CPU/GPU picking all preserve per-vertex layers.

- `Material.Layers` (`*LayerTable`, constructed via `NewLayerTable([]LayerStyle)`) optionally scales surface multipliers per layer in both WGSL and software (`nil` applies `Material`'s own scalars unchanged). `LayerStyle` carries the five dimensionless per-surface multipliers paired with the four layerable maps — `NormalStrength` / `NoNormal` (for `Normal.Map`), `OcclusionStrength` / `NoOcclusion`, `Roughness` / `NoRoughness`, and `Metallic` / `NoMetallic` (for `PBR.ORMMap`), and `EmissionIntensity` / `NoEmission` (for `Emission.Map`), where zero means `1` and `No*` sets `0` — because albedo and emissive color tints already vary per layer in the sRGB map layers (or per vertex via `Tint`), while shading model, alpha mode, cutout threshold, double-sidedness, transmission, clearcoat, sheen, and toon bands select pipeline/pass state or whole-material appearance rather than per-layer map scales.

- `LayerStyle` in `Material.Layers` (`NewLayerTable`) also accepts per-layer outline overrides — `OutlineWidth`, `OutlineColor`, and `NoOutline` — so surfaces with distinct outline colors and widths (or unoutlined surfaces) can merge into one draw batch. Zero `OutlineWidth` or `OutlineColor` inherits `Geometry.Outline` (`color.RGBA{A: 255}` is black, and per-layer `OutlineWidth > 0` enables outlines even when `Geometry.Outline.Width` is `0`), `NoOutline` disables silhouette and crease lines on that layer, and `OutlineStyle`'s width bounds (`0..32` for `PixelUnits`, `>= 0` for `WorldUnits`) are enforced across `NewLayerTable`, `Geometry.Validate`, `Scene.ApplyOutline`, and `Scene.ApplyMaterial`. `Units` and `Crease` stay on `Geometry.Outline` because one measurement space (and culling overhang) and one topological edge threshold govern the merged mesh as a whole.

- With `Outline.Crease > 0`, edges shared by faces on different `Geometry.Layer` indices now draw a crease line even when coplanar, and split-normal silhouette contours average within each `(position, layer)` so a merged multi-surface mesh draws the same silhouettes and seam lines as separate meshes on WebGPU (native, browser, TinyGo, and iOS) and software alike. A seam crease between two layers belongs to the higher layer index (keeping that face's UVs and opacity, with crease segments emitted in ascending layer order), so callers can order layers to match separate-mesh draw order.

### 3D Tiles

- 3D Tiles: credits come from the content on screen. `Tileset.Credits()` of `nt3d/tiles3d/scene` lists each glTF's `asset.copyright`, split on `;` and ranked by how many shown tiles carry it (ties by text), as CesiumJS does. A tileset's own `asset.copyright` is shown while none of its own shown tiles carries a credit; a tileset with no tile of its own shown, such as a root over external tilesets, shows it only while no shown tile at all carries one, so a dataset-wide credit does not sit beside the more particular credits of the tiles in view. Before anything is shown the root's copyright stands. `extras.attribution` is always shown, whole, for the root and for each nested tileset with a tile shown. At most 256 credits are returned, and the cap drops the tiles' credits before any attribution. `Tile.Credits` is the tile's own credits, or its tileset's copyright when it has none, then the tileset's attribution.

- Credits are split on `;`, each part cut at 512 bytes on its own, so a long credit line is no longer cut as a whole: `Asset.Credits()` splits the tileset's copyright, and the new `nt3dtiles3d.SplitCredits` splits any credit string.

- `nt3dtiles3d.Asset.Copyright` now holds up to 16 KiB (it was 512 bytes), so a copyright of several credits is kept whole until `SplitCredits` cuts each credit at 512 bytes.

- `nt3dmesh.Model.Copyright` keeps the glTF `asset.copyright` as written, and the glTF decoder sets it.

### Fixed

- Software: the back of a smooth-shaded `Material.DoubleSided` mesh is lit by each corner's own normal. The third corner of a back-facing triangle took the first corner's.
- Software: points of an alpha point geometry past the frame's slot limit, which are drawn unsorted, are cut by their own draw's clip planes and honor its `OnTop`, not those of the draw before them.
- glTF: a read with `Options.AssetOnly`, as `nt3d/tiles3d/scene` makes of a tile's content, decodes an image once however many primitives' textures use it, and charges `Options.MaxBytes` for it once. Each primitive decoded and charged it again, so a tile whose primitives shared one large image could fail with `ErrTooLarge`.
- `GPUSession.Pick` picks among the same draws as `Scene.Pick` when it has a depth read back from the GPU to go by: it no longer hits a draw the camera's occlusion test hid.
- `GPUSession.UploadRemaining` counts an item whose outline's crease edges, or whose layered material's bindings, `Upload` has still to make. It reported nothing remaining while `Upload` had work to do. The edges' bytes are not in its estimate: they are known once the edges are found.
- With `Frame.OIT`, a transparent mesh whose geometry also carries additive points is drawn once, in software and on WebGPU. It was drawn by the order-independent pass and then blended over itself again with the points.
- `Snapshot` drawn in software returns the error of a `VolumeSource` read that failed, and has the read tried again, as `RenderSoftware` and a software `Renderer` do. It returned a picture with the volume missing.

## v0.16.1 (2026-12-18)

A volume can be lit from within, as a cloud is, and blended toward another,
so that a field that changes glides from moment to moment; `task sky` shows
both, a cumulus that churns under the sun of a place and a time. A widget's
program can limit how far its wheel zooms. Nothing that compiled against
v0.16.0 stops compiling, and a `GPUSession` no longer panics when a few
labels change on a volume drawn in bricks.

### Widget

- `nt3dwidget.WithZoomRange` keeps the wheel and the zoom keys between a nearest and a farthest distance from the camera's target. `task sky` uses it, so that the cloud can neither be zoomed into nor lost.

- `nt3dwidget.WithZoomStep` sets how far one notch of the wheel, or press of a zoom key, goes.

- The wheel zooms only when it turns up or down. Scrolling sideways zoomed out, so zooming in on a trackpad, which always strays sideways a little, shook.

### Volumes, experimental

- `VolumeStyle.Scattering` (`VolumeScattering`, `MaxVolumeLightCells`) lights a composited volume from within, as light lights a cloud, smoke or fog: a directional light reaches each place through what of the volume lies between, so that the volume shades itself, is bright along its rim against the light and glows where it is thin; the sky's light comes from above and the ground's from below, shaded the same way; and `Forward` is how strongly light goes on in the direction it came. Light scattered many times over is approximated. How much light reaches each place is worked out on the CPU, on a grid of at most 96 cells a side, when the light's direction or the volume's density changes, and both renderers read it. The same grid lets rays leap through clear air without stepping. A volume from a `VolumeSource` cannot scatter light, and asking is `ErrVolume`.

- `Geometry.VolumeNext` and `VolumeStyle.Blend` draw a volume part of the way toward another of its size, format and place: the moments of a field that changes, such as a simulation's steps or a scan's phases, glide from one to the next. Every sample is mixed before the transfer function is applied, in both renderers and in `Frame.PickVolume`, and so is the light of `Scattering`. Each volume is uploaded once, the next one as soon as a geometry has it. Neither may have a `VolumeSource`.
- `Volume.PrepareLight` works out what `Scattering` needs of a volume ahead of the frame that draws it, on any goroutine.
- `task sky` is a cumulus lit by the sun of a place and a time, worked out by [`ntalmanac`](https://pkg.go.dev/nimbleterminal.dev/ntalmanac/astro), under a sky made from where the sun is, with a chart of the sun's path over the day in the corner. The cloud swells, shrinks and churns as the day passes; `e` holds it still.

### Changed

- Upgraded `charm.land/bubbletea/v2` to v2.4.1 and `charmbracelet/x/ansi` to v0.12.1, and the demos' `booba` to v0.15.0, whose terminal (`ntwebterm` v0.6.3) reads one row of the screen for a mouse movement where it read all of them several times: in a page, a demo that is being turned spends no time there, where it spent an eighth of every second. The gallery's pages make the terminal ready while a demo downloads, and start about a quarter sooner. The `gogpu` modules stay where they were: their newer releases need Go 1.27.

### Fixed

- A `GPUSession` no longer panics when a few hundred labels or fewer change at once on a volume drawn in bricks.
- On a phone, the gallery's demos open the keyboard only at the Keyboard button. Every tap and drag on the picture opened it.

## v0.16.0 (2026-12-16)

nt3d can now draw what is inside things. A `Volume` is a dense 3D field of
samples, drawn as a maximum intensity projection or composited through a
transfer function, lit by its own gradient, cut by planes, sectioned,
labeled, and picked, by the software renderer and on the GPU alike; one too
large for a texture, or read lazily from a `VolumeSource`, is drawn in
bricks within a memory budget. Clip planes set on a node cut the meshes and
volumes under it together, with caps over the cuts, and a node's lines,
arrows and points can be drawn on top of everything.

Nothing that compiled against v0.15.0 stops compiling, and one behavior
changes: `Scene.Pick` is exact about an arrow's head (see [Fixed](#fixed)).
**The volume API is experimental**: `Volume`, `VolumeGrid`, `VolumeSource`,
`VolumeStyle`, `VolumeLabels`, `VolumeBudget`, `VolumePick`, what goes with
them, and package `mask` may change in a later release without the usual
before-and-after notice. Clip planes on nodes, drawing on top, the marks and
`ClosedSurface` are not experimental.

| New | Where | In short |
| --- | --- | --- |
| Volumes | `Geometry.Volume`, `VolumeStyle` | Dense scalar fields, projected or composited, with sections, slabs, lighting and labels |
| Volumes larger than a texture | `VolumeSource`, `GPUSession.SetVolumeBudget` | Bricks loaded nearest first within a budget, with a coarse copy for the rest |
| Picking a volume | `Frame.PickVolume` | The first opaque place, the largest sample, a section's plane or a label along a pixel's ray |
| Clip planes | `Scene.SetNodeClip`, `SetNodeClipCap` | Cut everything under a node, and close the cuts |
| On top | `Scene.SetNodeOnTop` | Marks drawn over surfaces and volumes alike |
| Marks | `CrosshairLines`, `RulerLines`, `Frame.Project` | Line segments for annotations, and where a point is on the screen |
| Label surfaces | `nt3d/mask` | Smoothed, simplified surfaces of a label field, in pieces |
| Export checks | `nt3dmesh.ClosedSurface` | A welded, closed, consistently wound solid, or an error |
| A demo | `task volume` | A synthetic scan with each of these |

The guide has a new page for [Volumes](https://nimbleterminal.github.io/nt3d/docs/guide/volumes/), whose [last section](https://nimbleterminal.github.io/nt3d/docs/guide/volumes/#what-is-not-here) lists what they do not do, and a section on [clip planes](https://nimbleterminal.github.io/nt3d/docs/guide/scenes/#clip-planes).

### Clip planes

- `Scene.SetNodeClip` (`NodeClip`, `ClipPlane`, `Draw.Clip`, `MaxClipPlanes`, `MaxClipSets`, `ErrClip`) cuts a node and everything under it by up to six planes in the node's local coordinates. Triangles are cut across pixel by pixel, in the software renderer and in the GPU's fragment shaders alike, so the surface along a cut is exactly the whole surface's and nothing is rebuilt or uploaded when a plane moves; `Scene.Pick` and GPU picks go through what is cut. A volume under the node is cut by the same planes, so a volume and its surfaces are cut together. Boxes are cut as triangles are, lines and arrows where a plane crosses them, points whole by their centers, and outlines with their surfaces; an arrow cut through its head keeps the rest of the head at its size; what is cut away casts no shadow. Gaussian splats are not cut, and a geometry with a shader hook casts its whole shadow. `VolumeClip` is now another name for `ClipPlane`, and `ClipPlane.Transformed` takes a plane through a transform.

- `Scene.SetNodeClipCap` (`ClipCap`, `NodeClipCap`, `Draw.ClipCap`) closes the cuts through a clipped node's meshes in a color: the renderers draw the cap themselves wherever a cut shows the back of a surface, lit as a flat surface facing out of the cut, in software and on the GPU, with nothing made or uploaded when a plane moves.

- `SectionContour` and `SectionCap` give the lines in which a plane cuts a mesh's triangles and a flat cap over the loops they close, holes left open, for showing a cut through a closed surface as solid.

### On top

- `Scene.SetNodeOnTop` (`NodeOnTop`, `Draw.OnTop`) draws a node's lines, arrows and points over everything else in the picture, surfaces and volumes alike, in the software renderer and on the GPU, and picks them first.

### Meshes

- `nt3dmesh.ClosedSurface` readies a solid for export: it copies a geometry's triangles with vertices at exactly the same position welded, and returns an error unless they form a closed, consistently wound manifold surface. It does not check outward orientation, self-intersection or wall thickness.

### Volumes (`Volume`, `VolumeStyle`), experimental

- `VolumeStyle.SectionOpacity` displays a windowed grayscale cross-section on the first clipping plane in software and WebGPU.

- A volume in bricks keeps a coarse copy of itself beside its atlas, a sample for every 2, 4 or 8 each way within an eighth of the budget, and draws from it the bricks the atlas does not hold: those the budget has no room for, those still arriving, and those that lost their slot. A view larger than its budget is so drawn whole, in full near the eye and blurred beyond, where it was blank. `VolumeResidency.Coarse` counts the bricks drawn so and `VolumeResidency.Covered` reports that none was left out.

- `VolumeStyle.Sections` (`VolumeSection`, `MaxVolumeSections`) draws the field on up to four planes at once, each at its own depth in the volume: with its own `Opacity`, tint (`Color`), window (`Range`) and gray or transfer-function coloring (`Transfer`), on a clip plane's plane to show the cut face or anywhere with the volume on both sides. A section with a `Thickness` is a slab shown by the mean, largest or smallest sample across it (`VolumeSlab`, `VolumeSlabMean`, `VolumeSlabMax`, `VolumeSlabMin`). A section divides a maximum intensity projection into what is in front of it and what is behind. Section gray is display gray: on a frame that works in linear light, `SectionOpacity`'s gray is now decoded, so a sample half way up the window is a half-gray pixel there too.

- `VolumeStyle.Lighting` (`VolumeLighting`) shades a composited volume by the field's gradient: ambient, two-sided diffuse and a specular highlight, from a light at the camera or fixed in the scene, in proportion to how steep the field is (`Edge`), with `GradientOpacity` to thin what is level. Gradients are central differences, one-sided at the field's edge, taken in local units so that spacing, tilted axes and a node's uneven scale are allowed for, computed on demand for samples that are not transparent. The zero value is unlit and costs nothing.

- `VolumeStyle.Opacity` (`VolumeOpacityStop`) gives opacity apart from color, `VolumeStyle.SectionTransfer` gives sections a transfer function apart from the volume's, and `VolumeStyle.Evaluate` returns the color and opacity of a sample as the renderers map it, for legends and readouts.

- `Geometry.VolumeLabels` (`VolumeLabels`, `NewVolumeLabels`, `VolumeStyle.Labels`, `VolumeLabel`, `MaxVolumeLabels`) lays a field of up to 255 labels over a volume: each label filled or outlined in its color on the sections it lies on, drawn as a haze in the composited volume (`Solid`), or hidden, read from its nearest sample and never mixed, in software and on the GPU. `VolumeLabels.Update` replaces a box of labels and a GPU uploads that box alone. `VolumeHit.Label` and `VolumeFindLabel` pick labels. Nodes that show one volume may each have labels of their own. `GPUSession.Upload` stages labels with their volume, within its budget, and `UploadRemaining` counts them.

- Package `mask`: `SurfaceGridWith` (`Options`) smooths a label's surface without shrinking it, simplifies it by merging corners, and makes it in pieces that join exactly, with `Pieces` naming the pieces a changed box of labels alters.

- Marks on the data: `CrosshairLines`, `PolylineLines`, `BoxLines`, `RectangleLines`, `CircleLines` and `RulerLines` build line segments for `Geometry.Lines`; `VolumeStyle.Lines` (`VolumeLine`, `VolumeLines`, `MaxVolumeLines`) has a volume's own pass draw up to 32 of them antialiased, as dots where their ends meet, hidden by nearer surfaces or through them; and `Frame.Project` and `Frame.ProjectLocal` give a point's place on the screen for a HUD's labels. `MaxVolumeOutlineEdges` is now 96.

- `VolumeHolder` is what the GPU renderer and `GPUSession` both are for volumes: `SetVolumeBudget` and `VolumeResidency`. `widget.Model.Renderer` returns the model's GPU renderer, to ask it. `task volume` shows sections facing the camera, locked and as slabs, lighting, labels, a pick's crosshair and readout, a draft for while the view moves, and a field from a source with what the GPU holds of it.

- `Frame.PickVolume` (`VolumePick`, `VolumeFind…`, `VolumeHit`) picks a volume on the CPU along a pixel's ray as the picture cuts it: where the ray enters and leaves, the largest or smallest sample, the first place opaque enough, or a section's plane, returning the place in the frame's, local and grid coordinates, the nearest sample and its stored value, the interpolated field, the distance, the depth and the opacity in front. `Frame.VolumeRay` (`VolumeRay`) gives the ray in local coordinates with its entry and exit.

- A `VolumeClip` that is `Facing` turns with the camera: square to the view, whatever the node's scale, its `Offset` measured from the center of the volume's bounds. `VolumeClip.Resolve` and `Frame.VolumeView` give the fixed plane it is for a frame, to lock it.

- `VolumeOutline` (`VolumeSection.Outline`, `VolumeSection.Hollow`, `VolumeStyle.Box`, `MaxVolumeOutlineEdges`) draws, in the volume's own pass, an antialiased line where a section's plane and a slab's far face cut the field's box, and along the box's edges: of a color, opacity and pixel width, visible edge-on, hidden by nearer opaque surfaces or showing `Through` them. `Volume.Section` returns the polygon, and `nt3dmath.BoxSection` cuts any transformed box by any plane.

- A volume is drawn in bricks where it cannot be one texture: when a side is longer than the device's 3D textures (which was `ErrVolume`), when it is larger than the session's budget (`GPUSession.SetVolumeBudget`, `VolumeBudget`, `DefaultVolumeBudgetBytes`, `DefaultVolumeFrameBytes`), and when a `VolumeSource` supplies its samples (`VolumeGrid.Source`, `Format`, `Range`, `CacheBytes`, `VolumeSamples`, `MaxVolumeSourceDimension`, `DefaultVolumeCacheBytes`, `Volume.Sourced`, `Volume.ByteSize`). One draw marches every ray through all the bricks, found through a page table in an atlas of 33-sample bricks that share their faces' samples, so maximum intensity and compositing are right across brick boundaries and nothing is composited by the application. Frames load the bricks they can show nearest first, a frame's allowance at a time, skipping those the style leaves transparent; they keep them across camera, clip and style changes, and evict the ones no frame wants when the budget is full. A lit volume holds the bricks beside those it shows too, since light is taken from the samples to either side. A source's reads run in the background and are canceled when a session's last several frames have not wanted them. `GPUSession.VolumeResidency` (`VolumeResidency`) reports bricks wanted, resident, pending, missing and failed, bytes against budget, uploads and evictions. The software renderer, `Volume.At` and `Volume.Sample` read a source through the volume's own cache.

- A `Volume` (`NewVolume`, `VolumeGrid`, `VolumeFormat`, `ErrVolume`, `MaxVolumeDimension`, `MaxVolumeBytes`) is a dense 3D scalar field: a grid of `uint8`, `int16`, `uint16` or finite `float32` samples kept as they are given, i fastest, each a point at its integer grid coordinates, placed in local coordinates by an `Origin`, unit `Axes` (tilted or left-handed ones included) and a `Spacing` that is applied there and nowhere else. It never changes and is shared by pointer, so a frame snapshot costs a pointer. `Geometry.Volume` shows one, alone in its geometry; its `Bounds` count in culling, `Scene.Bounds` and `Camera.Fit`. `Volume.Sample` and `At` read the field as the renderers do, for slices and probes, through `LocalToGrid` and `GridToLocal`.

- `Geometry.VolumeStyle` (`VolumeStyle`, `VolumeMode`, `VolumeMIP`, `VolumeComposite`, `VolumeStop`, `VolumeClip`, `MaxVolumeStops`, `MaxVolumeClips`, `MaxVolumeSteps`) is how it is drawn, and changing it copies and uploads no samples: a maximum intensity projection (the maximum taken of the interpolated samples, then mapped) or front-to-back emission and absorption; the scalar `Range` the transfer function spans, in stored values, with the ends held and inversion allowed; a color and opacity `Transfer` function of stops; an `OpacityLength` and a `Step` in local units, with each step's opacity corrected for its length so the picture does not depend on the step; and up to six clip planes. The zero style is a white projection of the samples' own range.

- The software renderer marches one ray a pixel with trilinear interpolation, from the near plane (so a camera inside sees ahead of it) to the far plane or the nearest opaque surface in the depth buffer, whole steps then one shorter one, at most `MaxVolumeSteps`, stopping early once opaque. The GPU renderer does the same in a shader of its own (`wgsl/volume.wgsl`) over one 3D texture per volume: `r8unorm`, filtered by the sampler, for bytes, `r16uint`, read and mixed in the shader, for 16-bit samples, and `r32float`, read the same way, for floats, all core WebGPU and exact. The texture is uploaded once however the camera, node or style change, shared by the nodes and views that show the volume, staged by `GPUSession.Upload` and `Warm`, counted by `UploadStats` and `UploadRemaining`, and released when no scene shows the volume. A volume past a device's `maxTextureDimension3D` is `ErrVolume` at encode; software still draws it.

- A volume draws with the blended work, in the depth order of its bounds' center. Opaque, cutout and transmissive surfaces stop its rays, inside it or not; transparent meshes and other volumes blend wholly before or after it; picks pass through it; lighting, fog and shadows do not touch it; wireframe shows its box. `Clip`, `TransformGeometry`, `MergeGeometry` and `NewSharedGeometry` refuse a geometry with a volume.

- `task volume` is a synthetic scan of a shell and two inclusions at 1×1×2.5 spacing with an opaque bar through it, in both modes, with transfer functions, ranges, a cut, and two more fields to switch among, one of bytes and one of floats. The shader walk (`examples/shaders`) presses a demo's listed controls during its last variant, so that a browser compiles every kind of the volume shader. `nt3dmath.RayProbe.Span` gives the stretch of a ray inside a box. Fuzz targets `FuzzNewVolume` and `FuzzVolumeFrame` and benchmarks `BenchmarkSoftwareVolumeMIP`, `BenchmarkSoftwareVolumeComposite`, `BenchmarkVolumeStyleEdit` and `BenchmarkNewVolume` cover it; [docs/performance/volume.md](docs/performance/volume.md) records a run.

### Fixed

- `Scene.Pick` no longer finds an arrow just beside its head's point, where nothing is drawn: a pick's width narrows along the head as the picture's does.

### Dependencies

- Every module moves to `go-webgpu/goffi` v0.6.9-0.20261213231421, the last of it that does not need Go 1.27 (nt3d still builds with 1.26.8). It fixes the stack its C callbacks run on, and on arm64 a call allocates nothing for its arguments: a frame of 100 meshes allocates about 30% fewer bytes on an Apple M5 Max.

## v0.15.0 (2026-12-14)

A `GPUSession` can now draw, and pick, what its host's own shaders make,
with no copy through the CPU — sampling textures written by compute shaders
in place, drawing boxes and indexed point clouds straight from GPU buffers,
picking pixels asynchronously without stalling, staging hidden subtrees
ahead of time (`UploadFrame` / `GPUSession.Upload`), freeing uploaded CPU
copies (`SetReleaseCPU`), and building pruned draw-reusing frame snapshots
(`FrameInto`) — while a new standalone module, `nimbleterminal.dev/nt3d/host`
(`host/gesture`), runs one WebGPU app full screen in a browser page, natively
on iOS and iPadOS (`CAMetalLayer`), and in a desktop window. Package
`nt3d/globe` renders an adaptive tiled WGS84 Earth from orbit down to local
`nt3dgeo.ENU` scenes; glTF and streamed 3D Tiles decode and pick
`EXT_mesh_features` and `EXT_structural_metadata` entities and retry failed
tile loads; and overlapping Gaussian clouds now blend splat by splat where
they meet.

Nothing that compiled against v0.14.0 stops compiling. Seven behaviours
change: overlapping Gaussian clouds draw in a corrected order (a frame with
one cloud draws the picture it did); double-sided glTF materials now set
`Material.DoubleSided` instead of copying reversed triangles into geometry,
halving vertex and triangle counts (`Model.Triangles()` now reports authored
triangles, with `Model.DrawnTriangles()` reporting two-sided drawn counts; see
[Changed](#changed)); a tile whose load failed is retried,
so `Settle` waits those retries out; a tile of an implicit 3D Tiles tree
with no content stops refining once its error is within the threshold, so
such a tree whose empty root has an error shows nothing from far enough off
(explicit tilesets are unchanged); `HTTP.Fetch` reports a status as a
`*nt3dtiles3d.StatusError` whose text leaves out the URL's query and
fragment (see [Fixed](#fixed)); `nt3d-serve` now listens on
`127.0.0.1:8443` by default unless `-addr` overrides it (`task serve-tls`
still passes `-addr :8443` for phones on the network); and dragging
horizontally in `nt3d/widget` now turns the scene with the cursor instead of
away from it (see [Changed](#changed)).

| New | Where | In short |
| --- | --- | --- |
| External textures | `NewExternalTexture`, `Texture.SetExternalView` | A session samples a host's texture view in place of uploaded pixels |
| GPU boxes | `Geometry.GPUBoxes` | Boxes drawn from a host's record buffer and count, clamped on the GPU |
| GPU picking | `GPUSession.RequestPick`, `PollPick` | What a frame shows at a pixel, asked and answered without waiting |
| Warming up | `GPUSession.Warm` | Compiles and uploads what a frame needs at a time the host chooses |
| An example | `task gpuboxes` | The three together in a window, with a picture-in-picture view |
| A host | `nimbleterminal.dev/nt3d/host` | One app, full screen in a page, on iOS/iPadOS, and in a native window, with gestures |
| Splats across clouds | both renderers | Overlapping Gaussian clouds blended in depth order, splat by splat |
| Tile retries | `nt3d/tiles3d/scene` | `Options.MaxRetries`, `Options.RetryDelay`, `Stats.Failing` |
| Point reach | `Frame.PointsReach` | Whether a draw's points can be picked at a pixel, to skip the clouds that cannot |
| Secondary hook texture | `MaterialShader.WithTexture` | Optional `@group(3)` color texture sampled in WGSL (`nt3dSampleTexture`) and software hooks |
| Multi-scale & geodetic cameras | `nt3d/cam`, `nt3d/cam/scene` | Keyed `NearKeys`/`FarKeys`, `HeightTiming`, `ScheduleClipPlanes`, and `GeodeticPoint`/`ENU` path helpers |
| Pruned reusable frames | `Scene.FrameInto`, `StillFrameInto`, `Frame.DrawOrder`, `Frame.Omitted`, `Frame.StatsInto` | Reuse `[]Draw` and `StatsScratch` buffers across snapshots, prune hidden/culled nodes, and reorder draws by index |
| Ahead-of-time GPU upload | `Scene.UploadFrame`, `UploadFrameWith`, `GPUSession.Upload`, `UploadStats`, `UploadRemaining`, `Environment.Prefilter` | Stage hidden/off-screen or standalone GPU assets within a byte budget and prefilter specular IBL ahead of time |
| Dynamic textures & mipmap options | `NewTextureWithOptions`, `TextureOptions`, `Texture.Update` | Update texture pixels in place with optional `NoMipmaps` or GPU-generated mipmaps and transient CPU upload mips |
| Releasing CPU copies & GPU timing | `GPUSession.SetReleaseCPU`, `SharedGeometry.SetKeepCPU`, `CPUReleasedError`, `Scene.HeldCPUBytes`, `GPUSession.SetGPUTiming` | Free scene CPU meshes and textures after GPU upload, reclaiming VRAM when the Go value is collected (when the session closes, on TinyGo), with structured errors and optional GPU pass timing |
| Double-sided materials | `Material.DoubleSided`, `Model.DrawnTriangles` | Two-sided GPU and software shading, shadows, and picking without duplicating `doubleSided` glTF faces |
| Per-instance UV & base color | `Material.UV`, `UVStyle`, `Scene.SetNodeUV`, `NodeUV`, `ApplyUV`, `Scene.SetNodeBaseColor`, `NodeBaseColor`, `ApplyBaseColor` | Scroll/scale texture coordinates and tint or fade nodes per instance without re-uploading mesh buffers, keeping `SharedGeometry` instancing intact |
| GPU points | `Geometry.GPUPoints`, `EncodeGPUPointRecords`, `GPUPointRecordWGSL` | Points drawn straight from host or `nt3dclod.GPU` item and indirect buffers, clamped and picked on the GPU |
| glTF & 3D Tiles metadata | `EXT_mesh_features`, `EXT_structural_metadata`, `Schema.DecodePropertyTable`, `Tile.FeaturesAt` | Pickable per-feature IDs, binary property tables, property textures, and property attributes in glTF and streamed 3D Tiles |
| Patched splat LOD | `GaussianCloud` | Base and patch `Clusters` retained across `Insert` / `Remove` without cloning the base cloud |
| Tiled WGS84 globe | `nt3d/globe`, `task globe` | Adaptive WGS84 ellipsoid draped from a Web Mercator raster pyramid and equirectangular overview, with day/night city lights, horizon atmosphere rim, ground fade-out, and an orbit-to-ground host example |
| Scene queries & bounds opt-out | `Scene.NodeParent`, `NodeName`, `NodeTransform`, `NodeWorldTransform`, `TopologyRevision`, `SetNodeBoundsExcluded` | Zero-alloc hierarchy and `float64` world-pose queries, topology-only counter, and `Scene.Bounds` exclusion for overlays and gizmos |
| Widget keymaps & actions | `nt3d/widget` | Dependency-free `KeyMap`, `DefaultKeyMap`, `WithKeyMap`, `SetKeyMap`, and programmatic `ToggleProjection`, `SetForceGlyph`, `SetAutoRotate` |
| Large-world buoyancy | `nt3d/water` | `BodyState.Origin`, `BodyStateFromMat4d`, and ULP-scaled `WaveSurface.AtWorld` preserve `float64` probe spacing and wave torque |
| Benchmarks | `task bench` | Decoders, every gallery demo, scenes at scale, and math kernels, timed under Go and TinyGo, natively and as WebAssembly, and compared with `benchstat` |

The guide has new pages for [Host GPU data](https://nimbleterminal.github.io/nt3d/docs/guide/host-gpu/), [A window or a page](https://nimbleterminal.github.io/nt3d/docs/guide/host/), and [The globe](https://nimbleterminal.github.io/nt3d/docs/guide/globe/).

Because Go ignores `replace` directives in imported modules, downstream main modules running native Metal, iOS/iPadOS, or Vulkan GPU frames (or browser `Queue.CopyExternalImageToTexture`) should include nt3d's temporary `wgpu` pin, and downstream `nt3d/widget` (Bubble Tea and `booba` WASM) modules should include nt3d's temporary `ultraviolet` pin, in their own `go.mod` pending upstream adoption:

```go
replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261213223344-84bcc0aa131c
replace github.com/charmbracelet/ultraviolet => github.com/neomantra/ultraviolet v0.0.0-20261214174418-9b407e825b29
```

`nimbleterminal.dev/nt3d/host` is a separate module (`host/go.mod`) and stays untagged until `host/v0.1.0`, once `host/go.mod` no longer carries that `replace` directive; import it at a commit pseudo-version until then.

### Host GPU data (`GPUSession`)

- External textures (`NewExternalTexture`, `Texture.SetExternalView`, `ErrExternalTexture`) let a `GPUSession` sample a caller-owned `*wgpu.TextureView` on its device, such as a compute shader's output, in place of uploaded pixels (as a material's base or emission map, a sprite, or a billboard), in `RGBA8Unorm`, `RGBA8UnormSrgb`, `BGRA8Unorm`, `BGRA8UnormSrgb`, or `RGBA16Float`, with `NewTexture`'s sRGB convention (unorm views are decoded into an sRGB copy each frame). Replacing the view releases the old bind group only at the next frame's encode, after the frame that used it was submitted. A required fallback image supplies the texture's `Bounds`, the software and wireframe renderers, `AlphaCutout` picking, and `NewGPURenderer`, which cannot see the host's device; a view sampled in place (the sRGB formats and `RGBA16Float`) may be any size, so a 1×1 fallback serves and a resize needs only `SetExternalView`, while a decoded unorm view must be the fallback's size. nt3d makes no mipmaps for them.

- GPU boxes (`Geometry.GPUBoxes`, `GPUBoxes`, `GPUBoxRecordBytes`, `GPUBoxIndirectBytes`, `GPUBoxRecordWGSL`, `GPUBoxLimit`, `ErrGPUBoxes`) let a `GPUSession` draw boxes from a caller-owned storage buffer of 48-byte box records and an indirect count, both written by the caller's compute shaders, through the box pipeline with no CPU copy. Each frame a small compute pass writes `{36, min(count, Capacity), 0, 0}` into an nt3d-owned indirect buffer, reading only the caller's instance count, so a count past capacity never reads past the records. `Validate` holds the capacity to `GPUBoxLimit()` (`MaxBindingLimit / 48` records), not to `BindingLimit()`; `Encode` refuses, as `ErrGPUBoxes`, a capacity the session device's binding limit cannot hold. Caller-declared bounds drive culling, camera fit, and shadow fitting; GPU boxes are opaque and lit, cast no shadows, and take no outline, drop shadow, or transparency. `NewGPURenderer`, the software and wireframe renderers, and `Scene.Pick` draw and pick none of them, though their bounds still count in camera and shadow fitting there. A geometry with GPU boxes holds nothing else (a `Displacement`, `Billboard`, `LightMapUV`, `WireGrid`, `PointStyle` or `LineWidth` beside them is `ErrGPUBoxes` too), and `Frame.Stats` counts its node as a drawn instance.

- GPU points (`Geometry.GPUPoints`, `GPUPoints`, `GPUPointRecordBytes`, `GPUPointIndirectBytes`, `GPUPointRecordWGSL`, `EncodeGPUPointRecords`, `GPUPointLimit`, `ErrGPUPoints`) let a `GPUSession` draw `HardPoint` or `SoftPoint` discs (`PixelUnits` or `WorldUnits`, `OpaqueBlend` or `AdditiveBlend`, optional `ToonBands`) straight from a caller-owned storage buffer of 20-byte point records and a 16-byte indirect argument buffer—either unindexed (`Items == nil`) or indexed through a `u32` selection buffer such as `nt3dclod.GPU`'s `Items()` and `Indirect()` buffers, with no readback to the CPU. Before the scene pass, a compute pass clamps the indirect instance count to `Capacity` (or to `ItemsCapacity` when `Items` is set and `ItemsCapacity` is not zero; zero means `Capacity`) and writes per-column pick indirect slots for `OpaqueBlend`; indexed vertex shaders also discard any `Items[i] >= Capacity`, and `OpaqueBlend` GPU points participate in `GPUSession.RequestPick` (`PointPrimitive`, reporting the selected point record index in `GPUHit.Index` and `GPUHit.Datum`).

- GPU picking (`GPUSession.RequestPick`, `SetPickGeneration`, `MarkSubmitted`, `PollPick`, `GPUHit`, `PickTicket`, `ErrPickCapacity`) asks asynchronously what a session's frame shows at a pixel: the next `Encode` into a matching target draws the frame's opaque meshes (`AlphaCutout` respected), boxes, GPU boxes, and unsorted opaque points again for that one pixel, through the scene's vertex code and depth test, into an ID and depth target, and copies it into a staging slot; `MarkSubmitted`, after the host's submit, starts the map, and a non-blocking `PollPick` delivers the node, primitive, index, datum (a GPU box's from its record), depth, and world position. At most eight picks are queued or in flight; a pixel outside a picture-in-picture viewport is a miss without a pass; a pick extracted at a different pick generation from its request is flagged `Stale`, every result reports its extraction `Generation`, and picks stranded by an Encode into another target are delivered as Stale misses. A hit carries the node's `Data` and its `WorldPosition`, the frame's `Origin` added back, as `Hit` does. Lines, arrows, sprites, labels, transparent meshes, displaced meshes, and blended points remain `Scene.Pick`'s. A zero `Viewport` and the whole target's rectangle match each other, in the request and in the `Encode`.

- `examples/gpuboxes` (`task gpuboxes`) shows the three together in a GoGPU window: a compute shader animates a grid of GPU boxes and writes the ground's external texture each frame, clicks pick through `RequestPick` and are polled each frame without waiting, V toggles a picture-in-picture top view drawn by a second session into a sub-viewport, and R replaces the box buffers and the texture at a new size while a frame is in flight. Lifecycle tests cover replacing buffers and views mid-flight, `Close` with picks queued, extracted, or mapping, two sessions sharing one view, and resizing. The guide's Host GPU data page (`docs/hugo/content/guide/host-gpu.md`) documents the three for hosts: formats and usages, the indirect-argument and record rules, pick coverage and staleness, and the lifetime rules (one Encode per submission per session; the host owns its views and buffers, and the bind groups over them are released only by the next Encode, after the frame that used them was submitted).

- Warming up (`GPUSession.Warm`) draws a frame into a target of the session's own and discards the picture, so the pipelines the frame draws with are compiled, and its geometry and textures uploaded, before a frame that is shown needs them; shader-hook programs compiled during `Warm` stay pinned across idle frames rather than expiring while hidden. What is made depends on what the frame holds and its look, not its size; the format given is the one later frames resolve into (zero is `RGBA8Unorm`). See [Warming up](https://nimbleterminal.github.io/nt3d/docs/guide/host-gpu/#warming-up).

- Upload-ahead and scene-lifetime residency (`Scene.UploadFrame`, `UploadFrameInto`, `UploadFrameWith`, `UploadScratch`, `UploadOptions`, `GPUSession.Upload`, `UploadRemaining`, `UploadStats`, `GPUUploadStats`, `UploadTexture`, `ReleaseTexture`, `UploadSharedGeometry`, `ReleaseSharedGeometry`): `GPUSession.Encode` now uploads only drawn geometries and textures, keeping uploaded scene assets resident on the GPU across `SetVisible(false)` and frustum culling until `Remove`, `SetNodeGeometry`, `SetNodeShared`, `SetLOD`, `SetNodeTexture` (or normal/ORM/emissive/material replacement), or `Clear` retires them. To preload hidden or off-screen subtrees without a first-shown stall, `Scene.UploadFrame` (or zero-allocation `UploadFrameInto` / `UploadFrameWith(scratch, UploadOptions{Roots, Cameras, Cull, Width, Height})`) snapshots geometry nodes and LOD tiers under `Roots` (optionally restricted to LOD tiers and frustums selected by `Cameras`) and `GPUSession.Upload(f, budgetBytes)` uploads their GPU buffers, textures, material bind groups, and per-group instance sets either all at once (`budgetBytes <= 0`) or within a per-frame byte budget, with `UploadRemaining(f)` reporting `(remainingBytes, remainingItems, err)` and `UploadStats()` reporting cumulative `GPUUploadStats`. Procedural and external textures on preloaded nodes are skipped safely during `Upload` and resolved on `Encode`; stale `UploadFrame` snapshots taken before later `Scene` edits never evict newer scene assets or re-upload retired ones; and standalone textures or shared geometries not yet in any `Scene` can be pinned directly with `UploadTexture` / `ReleaseTexture` and `UploadSharedGeometry` / `ReleaseSharedGeometry`.

- Dynamic textures and mipmap options (`TextureOptions`, `NewTextureWithOptions`, `NewNormalMapWithOptions`, `NewORMMapWithOptions`, `Texture.Update`, `Texture.HasCPU`): `NewTexture`, `NewNormalMap`, and `NewORMMap` now build CPU mip levels transiently during GPU upload without retaining the mip pyramid in Go RAM unless sampled in software. `TextureOptions{NoMipmaps, GPUMipmaps, KeepCPU}` opts into single-level textures or GPU-generated mipmap chains, and `Texture.Update(img)` replaces a standard texture's pixels in place without recreating materials, `*wgpu.Texture` handles, or bind groups (`0 allocs/op` for `*image.RGBA` and `*image.NRGBA` when `NoMipmaps` or `GPUMipmaps` is set).

- Releasing CPU copies and GPU pass timing (`GPUSession.SetReleaseCPU`, `ReleaseCPU`, `ReleasedCPUBytes`, `SetSkipReleasedCPU`, `SkipReleasedCPU`, `CPUReleasedError`, `Scene.HeldCPUBytes`, `Geometry.KeepCPU`, `SharedGeometry.SetKeepCPU`, `SharedGeometry.KeepCPU`, `SharedGeometry.HasCPU`, `Texture.SetKeepCPU`, `Scene.TryPick`, `ErrCPUReleased`, `GPUSession.HasGPUTiming`, `SetGPUTiming`, `GPUTimes`, `GPUPassTimes`): opting into `session.SetReleaseCPU(true)` frees scene-owned CPU vertex/index/attribute slices and texture pixel/mip chains once GPU upload succeeds, shared across `session.NewView()` sessions (including shared static crease buffers on creased-outline meshes) and leaving other scenes in the same process untouched. Unuploaded hidden or off-screen nodes keep their CPU data until uploaded; `Geometry.KeepCPU` (`true` by default on `water.BuildWaveTiles`), `SharedGeometry.SetKeepCPU(true)` (for shared meshes already constructed by decoders such as `nt3dmesh.Decode`), and `Texture.SetKeepCPU(true)` (as well as flow-map textures) retain CPU copies where needed; full `SetNodePoints` updates continue to work after CPU release, and topology-retaining `SetNodeVertices` / `SetNodeVerticesWithTangents` updates continue on nodes that initialized the incremental mesh update before release; CPU-released `*Texture` and `*SharedGeometry` values removed from a `Scene` stay usable if re-added while reachable in Go and reclaim their VRAM on garbage collection (via `runtime.AddCleanup`; TinyGo has no such hook, so that memory is reclaimed when the `GPUSession` closes) or explicit `ReleaseTexture` / `ReleaseSharedGeometry`; and any operation needing released CPU data returns a `*CPUReleasedError` (`Node`, `Name`, `Resource`, `Texture`, `Shared`) unwrapping to `ErrCPUReleased` (or skips unuploadable draws when `SetSkipReleasedCPU(true)` is set). Native sessions whose adapter supports `FeatureTimestampQuery` also expose opt-in asynchronous GPU pass timing via `HasGPUTiming()`, `SetGPUTiming(bool)`, and `GPUTimes()`.

- Per-instance UV offset/scale and base-color tint/fade (`Material.UV`, `UVStyle`, `Scene.SetNodeUV`, `Scene.NodeUV`, `Scene.ApplyUV`, `Scene.SetNodeBaseColor`, `Scene.NodeBaseColor`, `Scene.ApplyBaseColor`): `Material.UV` shifts and scales `Geometry.UV` per draw (`u' = u*ScaleU + OffsetU`, `v' = v*ScaleV + OffsetV`, with zero scale defaulting to `1`) in the GPU `Instance` record and software rasterizer across albedo, ORM, emissive, hook, cutout shadow, cutout crease, CPU/GPU picking, and shared normal-map coordinates (preserving independent `Geometry.NormalUV` and `Geometry.LightMapUV`); and `Scene.SetNodeBaseColor` / `Scene.ApplyBaseColor` update `Material.BaseColor` (including `AlphaTransparent` opacity fades via `BaseColor.A / 255`) without `ApplyMaterial`. Once a node owns a private material (and until a `Frame`, `FrameInto`, `StillFrame`, or `StillFrameInto` snapshot requires copy-on-write isolation), `SetNodeUV`, `ApplyUV`, `SetNodeBaseColor`, and `ApplyBaseColor` mutate per-instance fields in place with zero heap allocations per call, zero mesh re-uploads (including after `GPUSession.SetReleaseCPU`), and intact `SharedGeometry` instancing.

### WebXR

- WebXR eye cameras preserve full headset projection matrices, including shear and tilted clip planes, for rendering, picking, and sky directions. The browser adapter in `webxr` presents stereo frames through an immersive WebXR session. Each eye's render target fits the frame-area and texture limits while the compositor draws it across the full viewport. Its two WebGPU views share uploaded scene geometry. A smaller software render is available when the browser cannot supply a GPU adapter.

### A window or a page (`nt3d/host`)

- A new module, `nimbleterminal.dev/nt3d/host` (untagged in this release; it gets its first tag, `host/v0.1.0`, once `host/go.mod` drops its `gogpu/wgpu` replacement), runs an app that draws with a `GPUSession` full screen in a page and in a native window, from one source: `Run(App, Options)` calls the app once to set up on the host's device, once for each frame the display offers (with the time step, the target, its size and scale, the safe-area insets and the frame's encoder), and for each gesture and change. It does not import the engine, and the engine links no window library. See [A window or a page](https://nimbleterminal.github.io/nt3d/docs/guide/host/).
- In a page it sizes the canvas to the viewport and draws fewer pixels than the display has when asked (`RenderScale`, `PixelBudget`, both changeable while running, and `Fit` for the arithmetic), asks the device for every limit the adapter offers, uses the browser's preferred format, stops the browser answering touches for itself, and writes a failure over the canvas. A lost device ends `Run` with `ErrDeviceLost`.
- `nimbleterminal.dev/nt3d/host/gesture` recognizes one- and multi-finger taps (`Gesture.Fingers`, reported at the fingers' centroid regardless of lift order), long presses, drags and slop-gated pinches from pointer events, in plain Go, with the mouse making the same gestures; it allocates nothing once made and has a fuzz target.
- A pinch says which way its fingers lie: `Gesture.AX`, `AY` in `nt3d/host/gesture` is the line from its first pointer to its second, in CSS pixels, on a `PinchStart` and each two-pointer `Pinch`, so an app can zoom one axis when the fingers lie along it. It is zero for everything else, a wheel step among them.
- `Clock`, `Meter`, `HostMeter`, and `PassTimer` give steps an app can move by, running frame-time figures (`FrameTimes`: median, 95th percentile, worst, the display's period, and `MissedSlots`), running medians of the host's own per-frame work (`Host.HostTimes`: `Acquire`, `Submit`, `Present`), and optional per-pass GPU execution medians (`Host.HasTimestamps`, `Host.NewPassTimer`) where the adapter offers `FeatureTimestampQuery`.
- `App.Key` hands the app each key pressed or released, named by the code browsers give the physical key (`"KeyW"`, `"Space"`, `"ArrowLeft"`) in a window and in a page alike, with the modifiers held.
- Natively on a desktop it runs on the GoGPU window library, where the device has the default limits. A render scale or pixel budget works there as in a page: the app draws into a smaller texture of the host's, which the host scales up to the window in the same frame. Minimizing, hiding, or completely covering the window with other windows on macOS (`NSWindow.occlusionState` / `isMiniaturized`) and Windows (`IsIconic` / `DWMWA_CLOAKED` / Z-order occlusion) cancels active gestures, stops frames, and delivers `Hidden` followed by `Shown` (with a zero `Step`) when revealed again; on Linux, where Wayland compositors do not report window occlusion to clients, `Hidden` and `Shown` reflect explicit hiding or a zero-area surface.
- Natively on iOS and iPadOS (`GOOS=ios GOARCH=arm64`, cgo confined to `nt3d/host`), it drives a full-screen `CAMetalLayer` through `gogpu/wgpu`'s Metal backend on a 120 Hz `CADisplayLink`, scaling smaller `RenderScale` or `PixelBudget` drawables in Core Animation hardware, reporting occlusion-aware `Frame.Insets` in UIKit points (classifying active `.occlusion` reserved regions to the nearest of all four edges capped below half the viewport span so side strips never inflate `Bottom`), reporting remaining dirty-memory headroom on devices via `nt3dhost.AvailableMemory()` (`os_proc_available_memory`, `0` in the simulator), mapping UIKit touches, Apple Pencil, trackpad pointers/scroll and hardware keyboards into the shared gesture and key model, forwarding Go's standard `log` output to Apple's unified log (`os_log`), delivering `Deactivated` / `Activated` focus events (with one synchronous frame drawn on iOS `willDeactivateNotification` so a privacy cover lands before UIKit's app-switcher snapshot), supporting `Frame.SkipPresent` to discard idle `CAMetalLayer` drawables without submitting or presenting, draining GPU work before background suspension, and showing GPU or startup failures (`nt3dhost.ShowFailure`, `Host.Fail`, and `Host.FailBanner` for separate log and banner strings, plus `Host.SimulateDeviceLost` for recovery testing) in an accessible, text-sized on-screen banner (up to half the view height) while keeping `CADisplayLink` alive so a second `Run` after `ErrDeviceLost` can recover onto a new Metal device. `host/ios/build.sh` (`task build-canvas-ios`, `task build-splats-ios`) wraps any `nt3d/host` app in a generated Swift shell for simulator or device — passing `-trimpath` and stripping Release local symbol paths by default, cleaning up partial `.app` bundles on build failure, and supporting `--clean`, `--tags`, safely quoted `--goflags`, repeatable `--resources DIR` (mirrored before signing so deleted source files are pruned on rebuild, located via `nt3dhost.ResourceDir()`), `--plist-key`, `--link`, `--framework`, `--xcconfig`, and device-only `Signing.local.xcconfig` lookup — and `host/ios/{sim.py,device.py}` install and launch it (`sim.py --no-open`, plus `--console` exit-code propagation). Side-by-side M5 iPad Pro native and Safari benchmarks (`examples/splats -batches`, `-bgload`, `-memcheck`) live in `docs/performance/ipad-native.md`.
- `examples/gpuboxes` now runs on the host, in a window as before and in a page (`task build-gpuboxes-web`): its compute passes and nt3d's share the frame's encoder there too, and a tap picks on the GPU. A long press does what `R` does, for a screen with no keyboard; `R`, `V` and Escape work through the host's keys.
- Every browser WebAssembly build now has a TinyGo counterpart using the Boehm collector (`-target wasm -no-debug -gc=boehm`): `task build-wasm-tinygo` and `task build-web-tinygo` for the 22-demo gallery (`dist/web-tiny`, served by `task serve DIR=dist/web-tiny`), `task build-canvas-tinygo`, `task build-globe-tinygo`, `task build-splats-tinygo`, `task build-gpuboxes-tinygo`, `task build-shaders-tinygo`, and `task build-video-tinygo` for the six browser host apps (`dist/*-tiny`), and `task build-tinygo` to build all of them. Where `tinygo` is installed, `task ci` compiles every browser host example and a gallery demo with TinyGo (`task check-tinygo`, skipped otherwise as `check-ios` is without Xcode), and `examples/canvas` and `examples/globe`'s browser tests also draw the TinyGo builds in a headless Chrome. Every TinyGo task, and the TinyGo browser tests, require a TinyGo release of 0.45.0 or newer (`task tinygo-version`), and fail on an older release or a development build.
- For the phone measurements still to make, `examples/splats` takes `-duration 5m` (`?duration=300`), reporting frames a second, frame times, waits of 100 ms or more, the app's work and memory every half minute, and `-sh 3 -palette` (`?sh=3&palette`) for a synthetic cloud with spherical harmonics. On iOS a relative `-splat` name is looked for in the app's bundled resources, `host/ios/device.py --device` picks among paired devices by UDID, name or model, and `NT3D_IOS_KEEP_AWAKE=1` in the launch environment keeps the screen from locking.

### On a phone

- `examples/splats` is an app to measure a device with, on the host module in a window (`task splats`) and in a page (`task build-splats-web`): it flies a looping camera path around a cloud of Gaussian splats (the bundled one, a PLY, SPZ or SOG file named in the page's address, or a synthetic cloud of any size), with drag, pinch, tap to pick and a long-press panel for the render scale, splat budget and cloud size. Its page shows frame rate, frame times, canvas size, splats loaded and drawn, WebAssembly memory and time to first frame, posts them to the serving task, measures every size at every render scale with `?bench`, grows the cloud until the page dies with `?grow`, and can be added to a home screen. See the guide's Development page.
- `examples/video` draws a page's video element (a stream the page animates, the camera with `?camera`, a file with `?video=URL`) on a screen in a scene: each frame is copied into a texture on the GPU with `gogpu/wgpu`'s `Queue.CopyExternalImageToTexture` and sampled in place through `NewExternalTexture`, never passing through WebAssembly memory. A camera's frames go by way of a 2D canvas, since Safari on an iPhone copies them from the video element without their rotation. In a window (`task video`) the picture is one the app paints. A test in `task ci` runs the copy in a headless Chrome, both ways. The guide's Host GPU data page has the recipe.
- `examples/shaders` draws every gallery demo in every variant (plain, multisampled, supersampled, post-processed) on the host and lists the shaders and pipelines a compiler refused, in a window (`task shaders`) and in a page (`task build-shaders-web`) for a browser's own WGSL compiler. A test in `task ci` runs the walk in a headless Chrome, so a shader Chrome rejects now fails there.
- `nt3d-serve` serves `.webmanifest` files as `application/manifest+json`.
- `task build-splats-tinygo` builds `examples/splats` with TinyGo, at about a third of the size; `docs/performance/phone-splats.md` records what the binary is made of and what makes it smaller.
- `examples/canvas` is the smallest app on the host module (`nimbleterminal.dev/nt3d/host`, below): a torus and a ball drawn by a `GPUSession` into the target the host hands it, natively (`task canvas`) and in a browser (`task build-canvas-web`, or `task build-canvas-tinygo` for a TinyGo build under half the size), where its page shows what it observes over the canvas and posts it back to its server. `cmd/nt3d-serve` (`task serve-tls CERT=… KEY=…`) serves a built example over HTTPS, as a phone requires before it offers WebGPU, and appends each report to a file. See [On a phone](https://nimbleterminal.github.io/nt3d/docs/guide/development/#on-a-phone).

### Secondary hook texture and multi-scale cameras (`MaterialShader`, `nt3d/cam`)

- `MaterialShader.WithTexture` (`MaterialShader.Texture`, `MaterialColorInput.SampleTexture`, `UVDX`, `UVDY`, and `nt3dSampleTexture(uv, gx, gy)` in WGSL `@group(3) @binding(1, 2)`) attaches an optional secondary color `*Texture` to a material shader hook in both the WebGPU (`15 / 16` fragment sampled textures) and software renderers.
- `nt3d/cam` adds keyed `LensTrack.NearKeys` and `LensTrack.FarKeys` (serialized as `lens.near` and `lens.far` in `nt3d/cam/spec`, each either a number or a keyframe array, alongside unchanged static `Near` and `Far`), `ClipPlanesForHeight` and `ScheduleClipPlanes` to hold `[0, 1]` `Depth32Float` precision across large altitude ranges without reversed depth, and `HeightTiming` (`ds/dt ∝ max(h(s), MinHeight)`) for scale-proportional camera timing. `nt3d/cam/scene` adds `GeodeticPoint`, `ECEFPoint`, `ENUHeightFunc`, and `ScheduleENUClipPlanes` for authoring high-altitude `Geodetic`/`ECEF` and low-altitude `ENU` waypoints on one `float64` path.

### Tiled WGS84 globe (`nt3d/globe`)

- Package `nt3dglobe` (`New`, `Options`, `Source`, `SourceFunc`, `Layer`, `Coord`, `ErrNoTile`, `AncestorUV`, `EllipsoidDrop`, `AtmosphereOptions`, `Stats`) draws the WGS84 Earth in an `nt3dgeo.ENU` scene from a required equirectangular `Overview` (plus optional `LightsOverview`) and an optional Web Mercator raster pyramid (`SurfaceLayer` and `LightsLayer`, decoding PNG, JPEG, and WebP tiles with `FuzzDecodeTile`).
- A 1-level balanced Web Mercator quadtree (`[-85.05112878°, +85.05112878°]`) paired with North and South polar caps refines by view frustum, horizon visibility, texel screen-space error, and ellipsoid chord sagitta, using 16 precomputed edge-stitching index tables over canonical integer grid coordinates so zoom boundaries, the `±180°` date line, and `±85.05112878°` cap rings are bit-for-bit watertight without skirts, while one wrapped border column on clamped overview textures wraps `±180°` filtering without opposite-pole bleed.
- Caller-set `MaxDecodesPerFrame` (with optional background fetch `Workers`) and `MaxTileBytes` LRU eviction (`AttachSession`, `Warm`) cap per-frame decode work and GPU tile memory while falling back independently per layer to coarser ancestors and the overview, compositing transparent `SurfaceLayer` pixels over coarser ancestors/`Overview` and optionally feathering sparse focus borders (`Options.EdgeFeather`). One shared WGSL/software `MaterialShader` (`PipelineCount = 3`) shades the smoothstep twilight terminator from `Sun` (switchable off via `Unlit` / `SetShading(false)`), night-only city lights, a 128-segment 3D horizon atmosphere annulus, and `FadeStart`/`FadeEnd` ground fade-out; see [The globe](https://nimbleterminal.github.io/nt3d/docs/guide/globe/).
- `examples/globe` (`task globe`, `task build-globe-web`, `task build-globe-tinygo`, `task build-globe-ios`) runs a looping orbit-to-street fall and ascent on `nt3d/host` around `-lat` / `-lon` (`?lat=&lon=`), streaming PMTiles v3 archives (`-surface`, `-ortho`, `-lights`, `FuzzPMTiles`) over small bundled Natural Earth public-domain overviews (`examples/globe/earth/SOURCE.md`), with drag to look around, pinch to scale speed, on-canvas frame-time/tile/memory telemetry, and `/report` device reporting.

### 3D Tiles and glTF per-feature metadata (`nt3d/tiles3d`, `nt3d/mesh`, `nt3d/mesh/gltf`, `nt3d/tiles3d/scene`)

- `nt3d/tiles3d` adds binary property table decoding (`Schema.DecodePropertyTable`, `Schema.PreparePropertyDecoder`, `PropertyTable`, `PropertyTableSpec`, `PropertyTableColumn`, `PropertyDecoder`) across `SCALAR`, `VEC2..4`, `MAT2..4` (`INT8..64`, `UINT8..64`, `FLOAT32..64`), `STRING`, `BOOLEAN` bitstreams, `ENUM`, and fixed- or variable-length arrays (applying raw `noData`, enum lookup, integer normalization, `offset`/`scale`, and `default` values), with typed getters (`String`, `Bool`, `Float64`, `Int64`, `Uint64`, `Strings`, `Floats`) on `*Entity` and a fuzz target (`FuzzDecodePropertyTable`).
- `nt3d/mesh` and `nt3d/mesh/gltf` decode `EXT_mesh_features` (per-vertex `_FEATURE_ID_n` accessors, multi-channel feature ID textures with `KHR_texture_transform`, implicit vertex IDs, and `nullFeatureId`) and `EXT_structural_metadata` (inline `schema`, external/data `schemaUri`, binary `propertyTables`, `propertyTextures`, and `propertyAttributes`) into `Model.Structural` (`*nt3dmesh.StructuralMetadata`), accepted in `extensionsRequired`, with `BindInstance`, `BindRoot`, `MergeInstanceFeatures`, `AtHit`, and `AtGPUHit` resolving surface picks across split, instanced, and mirrored meshes (`Scene.NodeWorldTransform` and `nt3dmath.TriangleBarycentrics`).
- `nt3d/tiles3d/scene` carries each content's `*nt3dmesh.StructuralMetadata` in `Tile.Structural` (index for index with `Tile.URIs`) and resolves CPU and GPU picks on streamed tiles with `Tile.FeaturesAt(scene, hit)` and `Tile.GPUFeaturesAt(scene, gpuHit)`, keeping `*Tile` as every tile node's `Scene.SetNodeData` value.

### Scene inspection, widget keymaps, and large-world buoyancy (`Scene`, `nt3d/widget`, `nt3d/water`)

- `Scene` adds non-cloning `O(1)` node accessors `NodeParent`, `NodeName`, and `NodeTransform` alongside exact `float64` `NodeWorldTransform` (`0 allocs/op`, without cloning child slices as `Scene.Node` does) and a topology-only counter `TopologyRevision` that increments on `NewScene`, `Add`, `Reparent`, and `Remove` (leaving transform, visibility, material, and bounds-exclusion edits untouched).
- `Scene.SetNodeBoundsExcluded` (`NodeBoundsExcluded`) omits a node and its descendants from `Scene.Bounds` while keeping them visible in rendered frames and shadow fitting, so debug wireframes, 3D gizmos, and reference grids do not inflate `Camera.Fit`.
- `nt3d/widget` adds a dependency-free `KeyMap` (`DefaultKeyMap`, `WithKeyMap`, `Model.SetKeyMap`, `Model.KeyMap`) mapping `tea.KeyPressMsg.String()` slices to each built-in camera and display action so host programs can unbind or rebind individual keys without `WithDefaultKeyBindings(false)`'s all-or-nothing toggle, plus direct action methods `ToggleProjection`, `AutoRotate` / `SetAutoRotate`, and `ForceGlyph` / `SetForceGlyph` alongside `Fit`.
- `nt3d/water` adds `BodyState.Origin [3]float64` (matching `Scene.SetNodeOrigin` and `Camera.Origin`) and `BodyStateFromMat4d`, evaluating hull probe world coordinates and water immersion in `float64` inside `BuoyantHull.Forces` and scaling `WaveSurface.AtWorld`'s Newton convergence tolerance with `float64` ULP so multi-probe hulls retain sub-millimeter probe spacing and wave pitch/roll torque at planetary coordinates (~25,000 km).

### Benchmarks (`task bench`)

- `task bench` runs the benchmarks under Go natively, Go's WebAssembly under Node (`js`) and wasmtime (`wasip1`), and TinyGo's under both, and compares them with `benchstat`, toolchain against toolchain and against an earlier run (`BASE`). New benchmarks cover the decoders (`nt3d/mesh`, `nt3d/mesh/gltf`, `nt3d/mesh/sog`, `nt3d/mesh/spz`, `nt3d/tiles3d`, globe tiles), every gallery demo drawn with the software renderer (`BenchmarkDemos`), picks and software frames of 64 splat tiles and 64 meshes, `GaussianCloud` patching, per-frame UV and color animation, `MergeGeometry`, and the kernels of `nt3d/math`, `nt3d/sh` and `nt3d/collide`. See the guide's [Benchmarks](https://nimbleterminal.github.io/nt3d/docs/guide/development/#benchmarks).

### Changed

- The engine no longer links package `regexp`: the one use, finding the names a shader hook declares, is now a hand-written scan held to the old pattern by a test and a fuzz target. A WebAssembly app is about 0.47 MB smaller (80 to 90 KB with Brotli); `examples/canvas` goes from 6.91 to 6.41 MB.
- **The GPU renderer makes a pipeline when a frame first draws with it**, including textured, cutout, blended-texture, sprite, and textured-shadow pipelines (`ensureTexturePipelines` now creates only the shared texture/sprite bind group and pipeline layouts on upload, leaving every render pipeline lazy until first draw). A session, and `NewGPURenderer`, used to make all 19 of the scene shader's pipelines up front. A browser compiles every pipeline it is asked for before it shows another frame: measured on an iPhone in Safari, a first visit showed one frame of a single mesh and then nothing for 11.6 s (2.7 s in Chrome on a desktop), and twice the pipelines took 31 s. Now a frame pays only for the kinds of thing it draws, and views of one device share what any of them made. Pictures are unchanged. The first frame to draw a new kind of thing (the first transparent mesh, the first Gaussian cloud) now compiles its pipeline then; `GPUSession.Warm` does it earlier.

- **Gaussian clouds blend splat by splat across clouds.** Every untextured Gaussian cloud of a frame is now keyed as one, so overlapping clouds, such as neighboring tiles of a streamed capture, are blended in depth order where they meet instead of one cloud after the other within each of the 64 depth slices. In the measurement this was judged by, two overlapping tiles 20 to 50 m off were blended up to 0.9 depth units out of order, and up to 12 with one blended draw 10 km behind; they are now within 0.001 and 0.02. Both renderers follow the same plan, and a frame with a single cloud draws the picture it did.

  On the GPU each selected splat is resolved once a frame by a compute pass (`splat_resolve.wgsl`: position, ellipse on screen, and color with its harmonics evaluated, 32 bytes a splat) and every cloud is drawn from that by one draw a depth slice. A frame of 64 clouds of 16,000 splats went from 14.9 ms to 9.0 ms; a single cloud of a million, and the budgeted 2.5 million, cost what they did. When the splats selected in a frame do not fit one binding at 32 bytes each, about 4.2 million at the default limit, the clouds take a slot each as before, in both renderers. Plain points and sprites keep a slot each.

- **Double-sided glTF materials no longer duplicate triangles (`Material.DoubleSided`, `Model.DrawnTriangles`).** `Material.DoubleSided` draws both sides of triangle meshes with `CullModeNone` and `@builtin(front_facing)` normal/tangent orientation on WebGPU (across opaque, cutout, holdout, transmissive, OIT, SSAO, shadow-map, shader-hook, and GPU pick pipelines, all compiled lazily on first use) and two-sided rasterization in software, wireframe, and CPU `Scene.Pick` / BVH picking, while preserving `SharedGeometry` instancing across `Scene.ApplyMaterial` and `Scene.SetMaterialVariant`. `nt3d/mesh/gltf` now sets `Material.DoubleSided` instead of emitting a reversed copy of every triangle, halving vertex buffers, indices, morph/skin deformation tables, and `Options.MaxTriangles` budget usage on `doubleSided` imports (and allowing `KHR_materials_variants` to switch `doubleSided` per colorway without warnings):

  | Call | Before | Now |
  | --- | --- | --- |
  | `nt3dgltf.Decode` on a `doubleSided` primitive of $N$ triangles | $2N$ triangles in `Indices`, charged $2N$ against `Options.MaxTriangles` | $N$ triangles in `Indices` with `Material.DoubleSided = true`, charged $N$ against `Options.MaxTriangles` |
  | `model.Triangles()` | $2N$ on `doubleSided` primitives | $N$ authored triangles (`model.DrawnTriangles()` returns $2N$ drawn sides) |

- **Horizontal orbit dragging in `nt3d/widget` now moves the scene with the cursor.** A plain mouse drag previously added `+dx*2` to `Camera.Azimuth`, moving the camera right as the cursor moved right so the foreground scene slid left, opposite to vertical orbit dragging (`+dy*2` on `Elevation`) and shift-drag panning (`Camera.Pan`), which both moved the scene with the cursor. Horizontal drag now passes `-dx*2`, so the scene follows the cursor in both axes. Keyboard orbit shortcuts (`left`/`h` and `right`/`l`, `Orbit(±5, 0)`) are unchanged:

  | Input in `nt3d/widget` | Before | Now |
  | --- | --- | --- |
  | Plain mouse drag by `(dx, dy)` cells | `Camera.Orbit(dx*2, dy*2)` (scene moved away from horizontal drag) | `Camera.Orbit(-dx*2, dy*2)` (scene follows cursor horizontally and vertically) |

### Renamed

| Package | Old | New | Notes |
| --- | --- | --- | --- |
| `nimbleterminal.dev/nt3d/host` | `FrameTimes.Missed` | `FrameTimes.MissedSlots` | Counts display refresh slots missed over the window (can exceed `Frames` during multi-slot stalls); `Missed` remains populated as a deprecated alias so existing callers still compile |

### Fixed

- Repeated depth reads and picks reuse the compute pipeline for the current
  sample count. The last view to close releases those pipelines.

- **A tileset that is not placed on the Earth opens upright.** With `Options.AtCenter`, a tileset in coordinates of its own, with no transform onto the Earth, was stood at latitude and longitude zero, 6,378 km down, where its middle happens to convert to, which turned a Z-up model on its side. It is now drawn in its own coordinates about its middle. `nt3dtiles3d.Tileset.Georeferenced` says whether a tileset's middle is anywhere near the Earth's surface, and `nt3dtiles3dscene.Tileset.Georeferenced` whether the scene's coordinates are a frame on the Earth; when they are not, `Frame()` is the zero frame and means nothing.
- **A tile that failed to load is asked for again.** One failure used to be final for the session: under `REPLACE` the parent stayed coarse, and a failed root drew nothing. A failure that may pass (a dropped connection, a timeout, a 408, 425, 429 or 5xx) is now retried `Options.MaxRetries` more times, 3 by default, waiting `Options.RetryDelay`, a second by default, and twice as long each time. A file that is not there, another 4xx, a response too large, and content that cannot be decoded stay failed. `Settle` waits the retries out and still ends. `Stats.Failing` counts the tiles in view that are failed now, and returns to zero when they load; `Stats.Failed` counts a tile once however many tries it takes, and `Stats.LastError` remains the most recent failure there has been.
- **Errors do not say a URL's query or fragment.** `HTTP.Fetch` reported a status with only a password masked, and passed on the standard library's errors, which quote the whole URL; a tile's error named its content URI whole. A key in `?key=…` therefore reached every error string. A status other than 200 is now a `*nt3dtiles3d.StatusError` naming the URL without query or fragment, request errors are rewritten the same way and still unwrap to what failed, `Resolve` no longer quotes a malformed reference, and tile errors name content through `nt3dtiles3d.Redact`, which is exported for a `Fetcher` of your own.
- `GPUSession.Close` now also drops the last frame's draw list, which pointed at released instance sets.
- **Browser WebGPU inter-stage variable count on `@builtin(front_facing)` fragment shaders.** Packing `Out`'s flat scalar varyings into one `@location` drops user-defined varyings from 16 to 13, keeping `fs_oit_main`, `fs_oit_texture`, and two-sided fragment shaders (`13 + 1 = 14`) within WebGPU's 16-variable `maxInterStageShaderVariables` limit in browsers.
- **Repeated geometry and texture replacements on a `Scene` keep CPU memory flat.** Replacing per-node or shared geometries (`SetNodeGeometry`, `SetNodeShared`, `SetLOD`, `Remove`) previously appended to `cpuGeometryStore`'s slice without reusing or retiring replaced entries; CPU-store entries now update in place and release on node removal, and GPU mesh/flow upload scratch slices are reused across uploads.
- **`GPUSession.Upload` handles procedural and external textures and stale upload snapshots.** Preloaded nodes referencing `NewProceduralTexture` or `NewExternalTexture` no longer fail `Upload` before `Encode` runs, and an `UploadFrame` snapshot taken before later `Scene` additions or removals no longer evicts newer scene assets or re-uploads retired ones.
- **A tile of an implicit 3D Tiles tree with no content stops refining once its error is within the threshold.** Such a tile was walked through to its children whatever its error, so an implicit tree of empty coarse tiles over fine ones, such as a quadtree of buildings, fetched every fine tile in view, and its subtree files, from any distance. It now refines only while its error shows, as the 3D Tiles specification has it; within its error it draws nothing and a replacing tile above it gives way as usual, so such a tree whose empty root has an error now shows nothing from far enough off. Explicit tilesets are unchanged: their empty tiles are still walked through whatever their error, as tilesets such as 3D BAG, which group their content under empty tiles with errors, expect. An implicit tile with no error, and a tile whose content is a nested tileset, are still walked through too.
- **A property table's array count cannot overflow.** A fixed-length array whose `count` does not fit, or whose product with the row count does not, is `ErrTooLarge` from `ParseSchema`, `PreparePropertyDecoder`, and `DecodePropertyTable`, instead of wrapping to an empty column or panicking in `make`.
- **A glTF `schemaUri` error leaves out the query.** The error names the URI through `nt3dtiles3d.Redact`, including when the file was fetched and then refused by the byte budget.
- **A multi-content tile retries a transient failure of one content.** The tile is fetched again, as a tile that failed whole is, and placed once a try succeeds. A content that is not there is still not retried; the parent stands in, and what arrived is shown only where nothing does.
- **Sparse glTF accessors fill feature IDs and property attributes.** A sparse or sparse-only accessor was read as zeros. The sparse indices and values are applied, and a sparse index that is out of range or not strictly increasing is an error.
- **Removing an empty patch from a `GaussianCloud` keeps the patches after it.** An empty patch removed from the already-copied prefix no longer makes the next patch look resident, which returned zeros or a patch that had been removed.
- **Tangent welding walks past a consumed edge.** A shared edge that hashed into the same probe chain as another was dropped once the first was paired, so those vertices were not smoothed together.
- **A displaced mesh keeps the CPU vertices a crease rereads.** `SetReleaseCPU` was freeing them for a single creased instance, and the next frame that moved the node failed with `*CPUReleasedError` or drew a stale crease.
- **CPU-released texture VRAM can be collected.** The texture's Go value was pinned by the session's cache after its last scene use, so `runtime.AddCleanup` never ran. The cache drops that pin when only the release retain remains. On TinyGo, which has no `runtime.AddCleanup`, that VRAM is reclaimed when the `GPUSession` closes.
- **The page host cancels its animation frame and removes its listeners when `Run` returns.** A queued frame no longer calls back into a program that has exited, and a second `Run` does not stack listeners.
- **A long press is reported when a second finger arrives after the hold,** and that finger starts a pinch only once it moves past the slop, including when the long press was already reported by a tick.
- **`device.py` prefers a connected device.** A paired iPad no longer outranks a connected iPhone, and `--device` will not select a match whose tunnel is down.
- **`SetGPUTiming` returns the error when the timestamp query set cannot be created.** It was reported as success while timing stayed off.
- **`cmd/nt3d-serve` binds loopback (`127.0.0.1:8443`) by default.** Running `nt3d-serve` without `-addr` no longer exposes `.` and `/report` on all network interfaces; pass `-addr :8443` (as `task serve-tls` does) to reach it from another device.
- **The root package builds with TinyGo for targets other than the browser.** The stand-in for GPU pass timing that TinyGo builds use was named `session_timing_js.go`, so Go's file-name rule limited it to `GOOS=js` and TinyGo's `wasip1` and native builds failed with `undefined: sessionGPUTimer`. It is now `session_timing_webasm.go`.
- **`nt3dclod.GPU.Read` returns its readback command buffer to the device pool.** `Read` now releases the command buffer if `Submit` fails and calls `dev.FreeCommandBuffer` once `staging.Map` completes.
- **iOS `Frame.Insets` keeps corner-radius and top-bar occlusion insets consistent across orientations.** `HostApp.swift` applies vertical `effectiveRadius` padding only when horizontal safe-area insets do not already clear the rounded corners, attributes active top-bar `.occlusion` pills to `Top` rather than the nearer side edge, and refreshes metrics alongside and after rotation transitions.
- **Native Metal per-frame `MTLCommandBuffer` and autorelease leaks (`neomantra/wgpu@937fde3eb090`).** `Queue.Present` in the Metal backend retained its presentation `MTLCommandBuffer` without releasing it (~1.65 KB/frame C heap and `phys_footprint` growth on iOS and macOS), `RenderPassEncoder.End` / `ComputePassEncoder.End` / `CommandBuffer.Destroy` / `Device.DestroyTextureView` lacked scoped `AutoreleasePool`s on non-RunLoop Go threads, and command-buffer completion callbacks left entries in `blockPtrToID`; a 10,000-frame `CAMetalLayer` presentation loop now holds C `malloc` flat instead of growing `+16.6 MB`.
- **`BenchmarkLinearOverlap` and sibling benchmarks in `nt3d/aabbtree` and `nt3d/cam` retain their results across toolchains.** `BenchmarkLinearOverlap` previously discarded `overlaps`'s boolean result inside `b.Loop()`, allowing TinyGo (LLVM) to eliminate the 20,000-box scan as dead code (`~4 ns` instead of tens of microseconds); `aabbtree` and `cam` benchmarks now accumulate results into package-level sinks and report `hits/op` on overlap and ray-cast queries.
- **Upgraded `ntgpuimage` to v0.7.0, `ntpicture` to v0.3.1, `ntcanvas` to v0.3.1, `booba` to v0.14.0, `charm.land/bubbletea/v2` to v2.3.0, `charmbracelet/ultraviolet` (`neomantra/ultraviolet@9b407e825b29`, rebased onto `39a299002c94`), `gogpu/wgpu` to v0.35.7 (`neomantra/wgpu@84bcc0aa131c`), `gogpu/naga` to v0.22.8, `klauspost/compress` to v1.21.0, `golang.org/x/image` to v0.49.0, and `golang.org/x/sys` to v0.51.0.** Drops the `neomantra/bubbletea` replacement in `examples/demos` in favor of upstream `bubbletea/v2` v2.3.0; pins `neomantra/ultraviolet` across `nt3d` and its Ultraviolet-consuming example modules (`examples/demos`, `examples/gogpu`, `examples/shaders`) to optimize Kitty placeholder rendering, Unicode width checks, unchanged-row handling, cursor movement, color conversion, and TrueColor pen updates while preserving Kitty protocol colors under reduced color profiles; and picks up `ntgpuimage` v0.7.0's direct-to-level mip passes and subresource tracking on `wgpu` v0.35, Vulkan render-pass attachment synchronization and maintenance buffer limits, encoder usage-tracker release on finish and submit, software-backend device-registry cleanup on resource destruction, non-zero array-layer copies in Vulkan `CopyTextureToTexture`, DX12 `ErrDeviceLost` reporting at submit/present, and MSL struct-argument varying flattening; all five `nt3d` GPU suites (`.`, `./clod`, `./globe`, `examples/demos`, and `examples/gpuboxes`) now pass on NVIDIA GB10 Vulkan under `VK_LAYER_KHRONOS_validation` synchronization validation with zero validation errors.
- **Panic-free picking, frame stats, fur, clustering, and camera-path bounds under expanded fuzzing (`task fuzz-smoke`, 46 targets).** `Scene.TryPick` (returning an error), `Scene.Pick` (returning `nil`), `Frame.Stats`, and `Frame.SplatSelection` reject malformed `Frame.DrawOrder` slices and bounds-check hand-built `Frame` geometry/textures without panicking; `GaussianCloud.Geometry()` detaches its working buffers after `Remove` or `ClearPatches` so earlier snapshots are never overwritten; `nt3dfur.Coat.Shells` and `Fins` preserve `Tangents`, `NormalUV`, and `LightMapUV` on the skin and stay finite on zero-extent unmapped meshes; `nt3dclod.Build` and `Select` keep `Cluster.Center` finite near `MaxFloat32` and refuse nil `Set` or `*Selection`; `nt3dcam.NewPath` and `ClipPlanesForHeight` reject or bound extreme `float64` coordinates and planet radii before arc-length or horizon math can overflow to `NaN`; and eight new fuzz targets cover `Frame` picking/stats, `GaussianCloud`, `nt3d/cam`, `nt3d/clod`, `nt3d/fur`, `nt3d/globe`, `nt3d/water`, and `nt3d/widget`.

### Faster

- **Frames with thousands of scene nodes (`docs/performance/frame-cost.md`).** `Scene` caches subtree world transforms and visible geometry nodes; `Scene.FrameInto` and `StillFrameInto` (`FrameOptions{SkipHidden, SkipCulled}`) reuse a caller-owned `[]Draw` slice and scene-owned light-traversal scratch while giving each returned `Frame` detached `Lighting.Lights` and `ReflectionProbes` slices (`0 allocs/op` when unlit without reflection probes, and one small slice copy each when lights or probes are active, while `Scene.Frame` and `StillFrame` remain unchanged); `Scene.GeometryCount()` (`O(1)`) and `Frame.Omitted()` report total and pruned counts; `StatsScratch` (`Frame.StatsInto`, `Frame.SplatSelectionInto`) and `GPUSession.LastFrameStats()` report frame stats with zero allocations; and `Frame.DrawOrder []int32` reorders draws by index without moving 912-byte `Draw` values. `GPUSession.Encode` validates and prepares only active draws with reused scratch buffers and inline group keys. `NewEnvironment` and `NewHDREnvironment` defer 6-level GGX specular convolution until a frame samples environment reflections (`!EnvironmentBackgroundOnly` or a `ReflectionProbe`, or ahead of time via `Environment.Prefilter()`). `GenerateTangents` replaces float-keyed and slice-valued maps with flat open-addressed welding and edge tables (`1,002,496` triangles in `187 ms` and `77` allocations instead of `989 ms` and `6.61M` allocations). On a 4,081-node streaming city scene (`~205–409` drawn normal-mapped + textured nodes and a `2048×1024` `EnvironmentBackgroundOnly` sky), browser `js/wasm` first-frame time dropped from `4,884 ms` to `396 ms`, steady `FrameInto + Encode` CPU from `13.90 ms` to `3.80 ms` (`9.00 ms` to `3.94 ms` natively), 90%-hidden `FrameInto` from `0.88 ms` (`3.6 MiB`) to `0.044 ms` (`64 B`), and WebAssembly linear memory from `1,956 MB` to `404 MB`.

- **A pick tests only the point clouds near the pixel.** `Scene.Pick` and `GPUSession.Pick` skip the points of a draw whose bounds, grown by the tolerance and by how large its points look, do not reach the pixel. A pick of a frame of 64 splat tiles and 64 meshes, a million splats and two million triangles in all, went from 8 ms to 0.5 ms; the answer is the same. `Frame.PointsReach(i, x, y, tolerance)` is that test, for a picker of your own that answers in its own terms: whether any point of `Frame.Draws[i]` may be picked at the pixel, counting how large its points look and the tolerance. False is certain; a draw without `Bounds` is always in reach.

- **A patched `GaussianCloud` keeps `Clusters` and avoids cloning the base cloud.** `GaussianCloud` precomputes base bounds once in `NewGaussianCloud`, clusters each non-empty patch once in `Insert`, appends incremental patches onto tail-sized working buffers without re-copying the base splat slices, and returns the base geometry in `O(1)` with zero allocations when no non-empty patches are held, keeping budgeted splat LOD active across patched captures.
- **Multi-child `Scene.SetTransform` allocates nothing and short-circuits unchanged matrices.** `validSubtree` now reuses an internal validation stack on `Scene` instead of escaping a per-call slice when a node has two or more children, and `SetTransform(id, m)` returns immediately when `n.Local == m` without dirtying subtrees or bumping `Revision()`.

## v0.14.0 (2026-11-27)

nt3d can now show a piece of the Earth. A scene can stream an OGC 3D Tiles
tileset, loading and drawing only what the camera needs and placing every
tile to the millimeter however far it is from the scene's origin; tiles may
hold meshes or Gaussian splats, which glTF can now carry. Three packages are
new: `nt3d/geo` for positions on the Earth, `nt3d/tiles3d` for reading
tilesets, and `nt3d/tiles3d/scene` for streaming one into a scene.

Nothing that compiled against v0.13.0 stops compiling. One behaviour changes:
a glTF placed more than 100 km from zero now decodes near zero with its
placement beside it (see [Changed](#changed)).

| New | Where | In short |
| --- | --- | --- |
| Positions on the Earth | `nt3d/geo` | WGS84, Earth-centered meters, and a local east-north-up frame |
| Reading 3D Tiles | `nt3d/tiles3d` | Tilesets, implicit trees, subtrees, b3dm, and fetching over files or HTTP |
| Streaming 3D Tiles | `nt3d/tiles3d/scene` | A tileset kept in step with the camera, with byte and splat budgets |
| Gaussian splats in glTF | `nt3d/mesh/gltf` | `KHR_gaussian_splatting`, plain or SPZ-compressed |
| Placement far from zero | `nt3d/mesh`, `nt3d/math` | `Model.Origin`, `CESIUM_RTC`, and a `float64` oriented box |
| A demo | `task tiles` | A generated town of three levels and a park of splats, or your own tileset |

The guide has a page for each: [Geographic scenes](https://nimbleterminal.github.io/nt3d/docs/guide/geo/)
and [3D Tiles](https://nimbleterminal.github.io/nt3d/docs/guide/tiles3d/).

### Positions on the Earth (`nt3d/geo`)

- Package `nt3dgeo` converts between WGS84 latitude, longitude and ellipsoidal height (`Geodetic`), Earth-centered meters (`Geodetic.ECEF`, `FromECEF`), and a local east-north-up frame (`ENU`), which is nt3d's Z-up world.
- `ENU.Place` splits a transform into Earth-centered meters, such as a 3D Tiles tile's, into a `float64` origin for `Scene.SetNodeOrigin` and a `float32` matrix with no translation, so a model 14 km from the scene's origin lands within a tenth of a millimeter.
- `Region` is a 3D Tiles bounding region, and `Region.Box` an oriented box that holds its curved surface and not only its corners.
- The package depends only on `nt3d/math`, and is tested against PROJ 9.9.0 reference values in `geo/testdata/geo-vectors.json`.

### Reading OGC 3D Tiles 1.1 (`nt3d/tiles3d`)

- Package `nt3dtiles3d` parses a tileset into plain data. `ParseTileset` reads tiles with transforms, box, region and sphere bounds, `ADD` and `REPLACE` refinement, one or several contents, and schema, tileset, group, tile and content metadata. Version 1.0 tilesets are read too.
- Implicit quadtrees and octrees: `Implicit`, `Coord`, and `ParseSubtree` for binary and JSON subtree files with bitstream or constant availability.
- The legacy b3dm wrapper: `UnwrapB3DM`, with its `RTC_CENTER`.
- `Volume.World` gives a tile's bounds as a box in Earth-centered meters. A sphere under a transform that stretches it unevenly is bounded by how far it reaches along each axis.
- Bytes are asked for through a `Fetcher`: `FS` for a directory or embedded files, and `HTTP` for a server, natively and in the browser. `Bearer` sends a token only to `https` on the tileset's own host, redirects included.
- Documents are limited by `Options` (`ErrTooLarge`), and credits come back as printable text (`Asset.Credits`).
- It depends only on `nt3d/math` and `nt3d/geo`.

### Streaming 3D Tiles into a scene (`nt3d/tiles3d/scene`)

Package `nt3dtiles3dscene` keeps a scene showing what the camera needs of a tileset.

- **Opening and updating.** `Open` binds a tileset to a scene drawn in an east-north-up frame, or with `Options.AtCenter` around the tileset's own middle (`nt3dtiles3d.Tileset.Center`). `Update`, each frame, chooses tiles, fetches and decodes the missing ones on background goroutines, and shows and hides nodes. `Settle` waits for a still picture, and leaves the same scene however the loads raced.
- **Placement.** Each tile is placed to the millimeter: its transform, a b3dm's `RTC_CENTER` and the glTF's `Model.Origin` are composed in `float64`.
- **What is chosen.** Tiles are chosen by their error on screen, measured to the nearest point of their bounds, so a large tile the camera stands inside always refines. A tile's geometric error scales with its transform in a 1.1 tileset, by the transform's greatest stretch in any direction, and is meters in a 1.0 one; each nested tileset is read by its own version. `SetMaxScreenSpaceError` changes the threshold while running.
- **No holes.** A replacing tile holds the view until every child in view has arrived, and goes on holding it for a child that failed, a child missing one of several contents, a content URI that cannot be read, or an implicit branch whose subtree is missing. Adding tiles draw with their children. Contentless tiles (whatever their error), nested tilesets, and implicit trees with their subtrees are walked through.
- **Budgets.** Unused tiles are evicted past `Options.MaxBytes`. `Options.SplatBudget` coarsens the selection across splat tiles, by error and, inside a tile, by level, and looks again when the camera or the tileset's parent moves or the threshold changes.
- **Under a parent node.** A tileset under an `Options.Parent` that is moved, turned or scaled, evenly or not, is chosen where that node puts it, with a tile's error stretched by its own transform and the parent's composed.
- **What a tile carries.** Every node of a tile carries a `*Tile` record, in a draw's `Data` and a pick's `Hit.Data`: its URIs, level, credits and metadata, with its contents' metadata and groups index for index with its URIs. `OnTileLoaded` and `OnTileUnloaded` let a caller restyle tiles or take their triangles as they stream.

Known limits: Gaussian splats from tiles that overlap in depth blend in approximate order where the tiles meet; per-feature metadata inside glTF (`EXT_structural_metadata`, `EXT_mesh_features`) and the binary property tables of subtrees are not read. Both are in `ROADMAP.md`.

### Gaussian splats in glTF (`KHR_gaussian_splatting`)

- `nt3d/mesh/gltf` reads a `POINTS` primitive carrying the ratified extension as a Gaussian cloud: x, y, z, w rotations, linear scales and opacity (float or the integer types the extension allows), and spherical harmonics of degree 0 through 3.
- An attribute whose accessor has no buffer view reads as zeros, as glTF defines it, and a primitive's indices choose which records are splats.
- The cloud turns from glTF's Y-up to Z-up once, harmonics included, follows its node's transform, and is finished like the other Gaussian decoders' (`Options.SHPalette`, pieces, clusters), in `Model.Objects` and `Model.Asset` alike. A cloud too large for one geometry is split in both.
- **SPZ compression.** A primitive may instead keep its data in one SPZ payload, under the draft compression extension's names (`KHR_gaussian_splatting_compression_spz_2`, `KHR_gaussian_splatting_compression_spz`, and the earlier `KHR_spz_gaussian_splats_compression`). It decodes to the cloud the same bytes give as an `.spz` file, with the stored values read as glTF's coordinates and nothing flipped, as CesiumJS reads them and against the draft's disputed left-up-front wording. The extension is a draft; this reading may change with it.
- `nt3dspz.Unpack` is the SPZ decoder's reading step on its own, a cloud in the file's axes, for containers that hold SPZ.
- A kernel other than `ellipse` falls back to plain points with a warning; any other compression is refused by name.
- `geo/testdata/geo-vectors.json` gains one Gaussian with its axes and color worked by hand, for readers and writers of splat tiles to agree on.

### Placement far from zero

- **`Model.Origin`.** `nt3dmesh.Model.Origin` is a `float64` point, in the model's Z-up space, that a model placed too far from zero for `float32` is relative to. The glTF decoder sets it from `CESIUM_RTC` (now read, and accepted in `extensionsRequired`) and from a root node translated more than 100 km out, and builds the geometry near zero, in `Objects` and `Asset` alike, moving the keys of a translation track on such a root with it.
- `Model.AddTo`, `AddLODTo` and `AddLODModels` set it as the node's origin; `AddLODModels` refuses tiers placed at different origins.
- **A `float64` oriented box and affine inverse in `nt3d/math`.** `OBBd` (`Distance`, `Nearest`, `Transformed`, `Corners`, `Radius`) bounds things placed where `float32` does not reach, and measures exactly to a box a transform has left askew. `Mat4d.InverseAffine` is `Mat4.InverseAffine` in `float64`.

### A streaming 3D Tiles demo

- `task tiles` streams a town generated in memory, three levels of detail and a park of Gaussian splats, or a tileset named by URL or path, with a reference picture in each renderer and a page in the web gallery.

### Changed

- **A glTF whose root node is more than 100 km from zero decodes near zero**, with the placement in `Model.Origin`. Before, its vertices were rounded to `float32` out there, in half-meter steps at Earth-centered sizes.

  | You | Before | Now |
  | --- | --- | --- |
  | add the model with `Model.AddTo` or `AddLODTo` | drawn in place, rounded | drawn in the same place, exactly; nothing to change |
  | read `Model.Objects`, or instantiate `Model.Asset` yourself | positions held the placement | positions are near zero; add `Model.Origin` |

### Tested

- Seven fuzz targets are new, and in `task fuzz-smoke`: `FuzzGeodetic` and `FuzzRegionBox` (`geo`), `FuzzParseTileset`, `FuzzParseSubtree`, `FuzzUnwrapB3DM` and `FuzzResolve` (`tiles3d`), and `FuzzStream` (`tiles3d/scene`), which streams arbitrary tilesets into a scene.

## v0.13.0 (2026-11-26)

### Added

- **Toon posterization for points and Gaussian splats**: `PointStyle.ToonBands` (`2..8`) quantizes point and 3DGS brightness into cel bands while preserving hue and chroma across WebGPU and software renderers. `Scene.ApplyToon` sets it, from the style's `Bands`, on the points and splats of a subtree along with the toon style of its meshes, so one call toons a scene of both.
- **Depth-only holdout proxy meshes with ink outlines**: `AlphaHoldout` and `Material.Holdout` (a `HoldoutStyle`, with `DepthOffset`) write scene depth without drawing surface color (using zero-alpha blending on WebGPU so browser color-mask defaults stay untouched), while drawing `OutlineStyle` silhouettes and `Crease` ink lines over blended splats.
- **Projected mesh decals and runtime Gaussian patches**: `BuildDecal` clips target triangles to an oriented box with planar `[0, 1]²` UVs and normal lift, while `GaussianCloud` and `BuildFlatGaussians` insert and remove surface-aligned 3DGS patches inside a single depth-sorted cloud (preserving SH palettes). Every length is in the scene's units: a patch's splats are sized from its grid, and `FlatGaussians.Thickness` sets their sigma along the normal. A mark that lands on nothing (a decal that misses, an image with no opaque texel, a patch of no splats) is an empty result, not an error. Known limit: while a cloud holds any patch, its geometry carries no `Clusters`, so the whole cloud draws without budgeted level of detail, and the next `Geometry()` after an insert or removal copies every point (several edits before it share one copy); fine for small clouds, costly for a captured scene of millions of splats.
- **Kinematic capsule collision (`nt3d/collide`)**: Z-up `float64` ray casts and `MoveCapsule` collide-and-slide against a static triangle mesh, with slope limits, curb step-up, and downward ground snapping. The package depends only on `nt3d/math`; `nt3d/collide/scene` builds a mesh from an `nt3d.Geometry`. `MoveCapsule` moves in substeps of at most half the capsule's radius, so speed and step length cannot carry it through a surface, and it returns an error for wrong input (a capsule or `MoveConfig` that fails `Validate`, a position, velocity or `dt` that is not finite) with the pose unchanged. `Mesh.RayCast` returns an error, not a miss, for a ray that cannot be cast.
- **The 3DGS color convention in one place**: `nt3dsh.Y00` is the constant spherical-harmonic basis function, and `SHDCFromColor` and `ColorFromSHDC` convert a color channel to and from the degree-0 coefficient that draws as it, so a tool that writes splats need not copy the constant.
- **The pieces of a mesh decoder, for decoders of your own**: `Options.ByteBudget()` and `Options.TriangleBudget()` count what a decode reads against `MaxBytes` and `MaxTriangles` and refuse the rest with `ErrTooLarge` and `ErrTooManyTriangles`; `ValidCoordinate` and `nt3d.MaxTextureSide` are the coordinate and texture-side checks; and `GaussianModel` finishes a decoded splat cloud (SH palette mode, pieces, clusters, validation). Every built-in decoder now uses these, where the four splat decoders each repeated the finish and the byte budget was written five ways.

### Changed

- **A decode that stops at a limit names the right one.** `ErrTooComplex` is new, for limits no option raises. Errors that told a caller to raise the wrong option, or wrapped nothing, changed:

  | Stopped by | Before | Now |
  | --- | --- | --- |
  | Gaussian PLY or compressed PLY over `MaxBytes` | an unwrapped error | wraps `ErrTooLarge` |
  | glTF with more points or line ends than nt3d draws | `ErrTooManyTriangles` | `ErrTooComplex` |
  | glTF hierarchy over 1024 levels, or more nodes or variants than the decoder walks | `ErrTooLarge`, or an unwrapped error | `ErrTooComplex` |

  `ErrTooLarge` now always carries what did not fit, where glTF returned it bare, and its text is "model takes more bytes than MaxBytes allows".
- **Decoded texture pixels count against `Options.MaxBytes`**: glTF PNG, JPEG and WebP images, and OBJ, PLY and 3MF textures, are charged four bytes a pixel before they are decoded, as KTX2 and SOG images already were. Before, only the 8192-pixel side limit applied, so a small file of highly compressible images could allocate far past the budget. A glTF image that does not fit fails the decode with `ErrTooLarge`; an OBJ, PLY or 3MF texture that does not fit is left out with a warning. A model with more than 256 MiB of decoded textures (four 4096² images) now needs a larger `MaxBytes`.
- **A glTF image, or an OBJ texture file, is decoded once** however many textures or materials name it, and they share its pixels.

### Fixed

- **A normal map is refused as an ORM map, and the reverse**: `NewORMMap` and `NewNormalMap` produced the same kind of texture, so `Material.Validate`, `SetNodeORMMap` and `SetNodeNormalMap` accepted either in the other's place and drew it wrongly.
- **Widget keys move a camera placed by a `Pose`**: the arrow, `h`/`j`/`k`/`l` and `+`/`-` keys changed the orbit fields directly, which a posed camera ignores; they now go through `Camera.Orbit` and `Camera.Zoom`, as the mouse does.
- `task fmt-check` covers every Go file; it skipped `collide`.

## v0.12.0 (2026-11-18)

This release reshapes the API so that it is hard to misuse, and it breaks
most programs that use nt3d. A frame is one list of draws; a material says
what kind of surface it is instead of being inferred from which fields are
set; scene methods address nodes one way; every angle on a camera or light is
in degrees; and a camera or material that cannot mean what it says is an
error where it used to be corrected or ignored. Alongside that, a scene can
now say its own draw order, look, and per-node data; the GPU draws in the
frame's order as software does; baked lightmaps and local reflection probes
are new; and the engine no longer links a terminal UI.

### Breaking changes

**These will not compile until updated.** Each has a before-and-after table
under *Migrating* below.

| What | Before | After |
| --- | --- | --- |
| A frame's contents | `Frame.Geometry`, `Instances`, `GeometryRevisions`, `Shared`; `Instance` | `Frame.Draws`, a slice of `Draw`; `Hidden` in place of `Visible` |
| A material's fields | 43 flat fields; `PBR`, `Unlit`, `Transparent`, `Cutout`, `EdgeOn` flags | `Shading` and `Alpha`, and the groups `Phong`, `PBR`, `Normal`, `Emission`, `Transmission` |
| Per-node texture setters | `SetTexture(name, …)` and three more, by name | `SetNodeTexture(id, …)` and three more, by `NodeID` |
| Methods that change a subtree | `SetMaterial`, `SetToon`, `SetOutline`, `SetDisplacement`, `SetMaterialShader` | `ApplyMaterial`, `ApplyToon`, `ApplyOutline`, `ApplyDisplacement`, `ApplyMaterialShader` |
| Camera angles | `Alpha`, `Beta` in degrees; `YFOV` in radians | `Elevation`, `Azimuth`, `FOV`, all in degrees |
| Spot light cones | `InnerCone`, `OuterCone` in radians | `InnerAngle`, `OuterAngle` in degrees |
| Camera-path bridge | `nt3d.CameraFromState` and four more | the same names in `nimbleterminal.dev/nt3d/cam/scene` |
| `TRS` | `nt3d.TRS(t, [4]float32, s)` | `nt3dmath.TRS(t, nt3dmath.Quat, s)` |
| Widget options | `WithEffects(pp)`; `WithPostProcess(fn)` | `WithPostProcess(pp)`; `WithImageFilter(fn)` |
| `Material.EnvironmentReflect` | a field | removed; use a reflection probe |
| `MaxVectors` | a constant | `MaxArrows` |

**These compile, and behave differently.** They are the ones to read.

- **A material is PBR only when it says `Shading: ShadePBR`.** Setting
  `Roughness`, `Metallic`, or another PBR field no longer switches it. A
  group that belongs to a lighting model the material does not use (`PBR` on
  a `ShadePhong` material, `Phong` on a `ShadePBR` one) is now an error when
  the geometry reaches a scene; it used to be ignored.
- **A normal map with `Strength` left zero is at full strength.** Zero used
  to mean off, so a map set alone did nothing. To have none, leave the map
  out.
- **A bad camera is an error.** `Scene.Frame`, `StillFrame`, and
  `SetNodeCamera` return one for a `FOV` of 180 or more, a `Far` at or before
  `Near`, only one of `Xmag` and `Ymag`, a mirrored `Pose`, a NaN, or a
  `Target` too far out for float32. All of these used to be corrected
  silently and draw some other view.
- **The GPU draws in the frame's order.** Of two surfaces at one depth the
  later draw shows, as in software. A picture that relied on textured meshes
  always winning, or on instances of a shared mesh drawing together, changes.
- **The PBR highlight's strength is no longer in `SpecularColor`'s alpha.**
  It is `PBR.Specular.Strength`, with `Off` for none; the color's alpha is
  ignored.
- **A geometry copied out of a frame carries no hidden state.** Code that
  edits a frame by assigning to a scene-made draw's `Geometry` should replace
  the whole `Draw`.
- **A shader hook that declares a name the scene shader uses is refused when
  it is made,** in software too. It never compiled on a GPU, but software
  accepted it.
- **glTF reading.** A light of zero intensity is read as `Off` with its
  color, where it was a black light. A document with `null` in an array of
  objects is refused, including a null nothing refers to. A normal texture
  of zero scale is left out.

### Added

- **A scene says more about its frames**: `SetNodeDrawOrder` (layer, then
  key, then the order added), `SetNodeData` (your own value on a node, back
  from picks and draws), `StillFrame` (a frame that depends on the scene and
  camera alone), and `SetLook` (background, lighting, fog, environment, and
  post-processing, set where the scene is built).
- **Validation you can call**: `Material.Validate` and `Camera.Validate`,
  the rules a scene applies, beside `Geometry.Validate`.
- **Flags that say "none"** where a zero means the default: `Light.Off`,
  `Ambient.Off`, `ReflectionProbe.Off`, `Bloom.NoThreshold`,
  `PBR.NoOcclusion`, `PBR.Specular.Off`.
- **Baked and local lighting**: `NewLightMap` and `Material.LightMap` for
  baked irradiance, `ReflectionProbe` for local reflections, and SSAO applied
  to indirect light only.
- **`nt3dmath` holds all the math**, in float32 and now float64: `Vec3d`,
  `Quatd`, `Mat4d`, `Quat`, `TRS`, `Mat4.Inverse`, and the ray and culling
  tests.
- `Geometry.Clone`, `Scene.SetNodeLabel`, and
  `nt3dmesh.Options.AssetOnly`, which decodes a glTF into its asset alone.

### Fixed

- The GPU ignored the frame's draw order between vertex-colored and textured
  meshes, and between instances of a shared mesh and a mesh drawn between
  them.
- An orthographic camera with only `Near` set drew nothing once `Near`
  reached its automatic far plane.
- A reflection probe or a light far from the camera's `Origin` kept the
  whole frame from drawing.
- In browsers, post-processing never drew and cutout shadows raised a
  pipeline error; both work now.
- Two decoder panics on malformed glTF and PLY files.
- `nt3dwidget` closed its GPU renderer when a software or wireframe frame
  was refused, and discarded errors from `Scene.Frame`.
- `nt3dwater.WaveTile.RestBounds` returned bounds that were treated as empty.

### Faster and smaller

- A 5 MB glTF with WebP textures decodes in 211 ms instead of 300, with 38
  thousand allocations instead of 13.9 million.
- `Scene.Frame` makes three allocations however many nodes it draws, where
  it made two per node.
- A program that does not use `nt3dwidget` no longer builds Bubble Tea, Lip
  Gloss, or bubblezone, and one that does not use camera paths no longer
  builds `nt3d/cam`.
- GPU shader-hook programs that go unused are released.

<details>
<summary><b>Migrating</b>: every breaking change, with before and after</summary>

#### A frame is one list of draws

`Frame.Geometry`, `Instances`, `GeometryRevisions`, and `Shared`, four slices
kept in step by index, are one slice, `Frame.Draws`, and `Instance` is gone.
A `Draw` holds a node's `Geometry`, `World`, `Node`, `Name`, `Data`,
`Revision`, and `Shared`, and is `Hidden` rather than not `Visible`, so that
`Draw{Geometry: g}` alone draws `g` where it lies: a zero `World` is the
identity.

| Before | After |
| --- | --- |
| `f.Geometry[i]` | `f.Draws[i].Geometry` |
| `f.Instances[i].World`, `.Node`, `.Name` | `f.Draws[i].World`, `.Node`, `.Name` |
| `f.Instances[i].Visible = false` | `f.Draws[i].Hidden = true` |
| `f.GeometryRevisions[i]`, `f.Shared[i]` | `f.Draws[i].Revision`, `f.Draws[i].Shared` |
| `Frame{Geometry: []Geometry{g}}` | `Frame{Draws: []Draw{{Geometry: g}}}` |
| reordering all four slices | `Scene.SetNodeDrawOrder`, or reorder `Draws` |

Per-node GPU caching is now per draw: a draw with a nonzero `Revision` needs
a `Node` that is nonzero and its alone, and a frame may mix cached and
uncached draws.

`Geometry` is plain data. Its eight unexported fields (certificates,
partial-update ranges, skin pose, rest bounds, level-of-detail tier) moved
beside it into the `Draw`, so every field of a `Geometry` is the
application's, and a geometry copied out of a frame carries nothing with it.
A frame edited by assigning to a scene-made draw's `Geometry` should replace
the whole `Draw` instead.

#### `Material` is grouped by feature

`Material` was 43 flat fields whose lighting model was chosen by which of
them were non-zero: sliding `Roughness` to zero turned a PBR material into a
Blinn-Phong one, and fields of the model not in use were ignored without a
word.

`Shading` is the lighting model (`ShadePhong`, the zero value; `ShadePBR`;
`ShadeUnlit`) and `Alpha` is what alpha does (`AlphaOpaque`, the zero value;
`AlphaCutout`; `AlphaEdgeOn`; `AlphaTransparent`). The rest are groups, each
off while it is zero, and each of type field-name-plus-`Style`.

| Before | After |
| --- | --- |
| `PBR: true`, or any PBR field non-zero | `Shading: ShadePBR` |
| `Unlit: true` | `Shading: ShadeUnlit` |
| `Transparent: true` | `Alpha: AlphaTransparent` |
| `Cutout: true` | `Alpha: AlphaCutout` |
| `Cutout: true, EdgeOn: true` | `Alpha: AlphaEdgeOn` |
| `Specular`, `Shininess`, `Reflectivity` | `Phong: PhongStyle{Specular, Shininess, Reflectivity}` |
| `Metallic`, `Roughness`, `IOR`, `ORMMap`, `ORMRepeat`, `OcclusionStrength` | `PBR: PBRStyle{…}`, same names |
| `Clearcoat`, `ClearcoatRoughness` | `PBR.Clearcoat: ClearcoatStyle{Amount, Roughness}` |
| `SheenColor`, `SheenRoughness` | `PBR.Sheen: SheenStyle{Color, Roughness}` |
| `SpecularColor`, `SpecularIntensity` | `PBR.Specular: SpecularStyle{Color, Intensity, Strength, Off}` |
| `NormalMap`, `NormalStrength`, `NormalRepeat` | `Normal: NormalStyle{Map, Strength, Repeat}` |
| `FlowMap`, `FlowPhase`, `FlowStrength`, `FlowRepeat` | `Normal.Flow: FlowStyle{Map, Phase, Strength, Repeat}` |
| `Emissive`, `EmissiveIntensity`, `EmissiveMap`, `EmissiveRepeat` | `Emission: EmissionStyle{Color, Intensity, Map, Repeat}` |
| `Transmission`, `Refraction`, `Absorption` | `Transmission: TransmissionStyle{Amount, Refraction, Absorption}` |

`Texture`, `Repeat`, `FullSize`, `Tint`, `BaseColor`, `Threshold`, `Toon`,
`LightMap`, and `Shader` are unchanged.

What changes besides the names:

- **Nothing switches the model by being set.** A material is PBR when its
  `Shading` is `ShadePBR` and not otherwise. Code that relied on a PBR field
  to make a material PBR must say `Shading: ShadePBR`.
- **A group for another model is an error.** `PBR` on a material that is not
  `ShadePBR`, or `Phong` on one that is not `ShadePhong`, is refused when the
  geometry reaches a scene, where it used to be ignored.
- **`Normal.Strength` left zero means 1,** like every other strength; it used
  to mean off, so a normal map set alone did nothing. To have none, leave the
  map out.
- **The PBR highlight's strength is `PBR.Specular.Strength`, and `Off`
  removes it.** It used to be carried in `SpecularColor`'s alpha, which is
  now ignored.
- **`PBR.NoOcclusion`** ignores the ORM map's occlusion channel, which a zero
  `OcclusionStrength` cannot ask for.

`Material.EnvironmentReflect` is removed. It let one material reflect the
environment when `EnvironmentBackgroundOnly` made it a backdrop. A reflection
probe holding the same panorama does that for every reflective surface inside
its box, and is independent of the setting:
`scene.SetReflectionProbes([]nt3d.ReflectionProbe{{Environment: sky,
Position: p, Bounds: box}})`. Where the environment lights the frame the
field did nothing and can simply be deleted.

#### Scene methods address nodes by `NodeID`

The texture setters found their node by name, alone among per-node setters,
and five methods named `Set…` changed every mesh under a node rather than the
node.

| Before | After |
| --- | --- |
| `SetTexture(name, t)` | `SetNodeTexture(id, t)` |
| `SetNormalMap(name, t)` | `SetNodeNormalMap(id, t)` |
| `SetORMMap(name, t)` | `SetNodeORMMap(id, t)` |
| `SetEmissiveMap(name, t)` | `SetNodeEmissiveMap(id, t)` |
| `SetMaterial(root, m)` | `ApplyMaterial(root, m)` |
| `SetToon(root, style)` | `ApplyToon(root, style)` |
| `SetOutline(root, style)` | `ApplyOutline(root, style)` |
| `SetDisplacement(root, d)` | `ApplyDisplacement(root, d)` |
| `SetMaterialShader(root, shader)` | `ApplyMaterialShader(root, shader)` |

Behaviour is unchanged. Use the ID a setter returned, or `Find(name)`. An
`Apply` method changes the meshes under `root` when it is called and
remembers nothing, so nodes added later are untouched. `SetGeometry`,
`SetShared`, and `SetLabel` still take a name, because they create the node
when it is missing; each returns the ID.

#### Angles are in degrees

Orbit angles were in degrees under Greek letters while the field of view and
spot cones were in radians.

| Before | After |
| --- | --- |
| `Camera.Alpha` (degrees) | `Camera.Elevation` (degrees) |
| `Camera.Beta` (degrees) | `Camera.Azimuth` (degrees) |
| `Camera.YFOV` (radians, zero is π/4) | `Camera.FOV` (degrees, zero is 45) |
| `Light.InnerCone`, `OuterCone` (radians) | `Light.InnerAngle`, `OuterAngle` (degrees, zero outer is 45) |

The renames are what make this safe: code that still sets the old fields
fails to compile instead of meaning another angle. Multiply a radian value by
`180 / math.Pi`. `nt3dmath`'s functions keep radians, as Go's `math` does,
and glTF cameras and lights, which store radians, are converted when read.

#### A camera that cannot mean what it says is an error

A camera used to be corrected silently, so a mistake drew some other view.
`Camera.Validate` now reports these, and `Scene.Frame`, `Scene.StillFrame`,
and `Scene.SetNodeCamera` return its error, as they do for a geometry.

| A camera with | Before | After |
| --- | --- | --- |
| `FOV` negative or 180 and over | drew at 45 degrees | error |
| `Far` at or before `Near`, or either negative | automatic clipping | error |
| only one of `Xmag`, `Ymag` | both ignored | error |
| a flattened or mirrored `Pose` | the orbit camera | error |
| NaN or infinity anywhere | the default | error |
| negative `Distance`, `AspectRatio`, `ResumeAfter` | the default | error |
| numbers too large or small for float32 | an empty or broken frame | error |
| zero `Distance`, `FOV`, `Near`, `Far`, extents | the default | the default |
| `Elevation` past ±89, `Distance` out of range | held to the limit | held to the limit |

"Too large or small for float32" covers a camera whose numbers are finite
but more than its view and projection can hold: a `Far` of 1e300, an
`AspectRatio` of 1e-300, a `Far` that equals `Near` once both are float32, or
a `Target` so far out that the orbit distance vanishes into it and the camera
has no direction left to look in. For coordinates that large, use `Origin`.

Methods that cannot return an error (`Matrix`, `Eye`, `Orbit`, `Pick`, and
`Valid`) still compute with a corrected camera, so nothing panics, and
`Valid` always returns a camera `Validate` accepts. `nt3dwidget` keeps an
invalid camera as given and draws nothing with it: `Err` reports why until a
sound camera is set.

#### Smaller moves and renames

- **The camera-path bridge has its own package.** `CameraFromState`,
  `StateFromCamera`, `SceneResolver`, `AppendCameraPathOverlay`, and
  `CameraPathOverlayOptions` move from package `nt3d` to
  `nimbleterminal.dev/nt3d/cam/scene` (package `nt3dcamscene`), under the same
  names.
- **`nt3d.TRS` moves to `nt3dmath.TRS`,** and takes its rotation as an
  `nt3dmath.Quat` rather than a `[4]float32`.
- **`MaxVectors` is renamed `MaxArrows`,** which is what it limits.
- **`nt3dwidget` options are named for what they take.**

  | Before | After |
  | --- | --- |
  | `WithEffects(pp)`, `SetEffects(pp)`, `Effects()` | `WithPostProcess(pp)`, `SetPostProcess(pp)`, `PostProcess()` |
  | `WithPostProcess(fn)`, `SetPostProcess(fn)` | `WithImageFilter(fn)`, `SetImageFilter(fn)` |

  The two old meanings of `WithPostProcess` take different types, so code
  that still means the function fails to compile rather than misbehaving.
- In the camera packages, `nt3dcam.Vec3d`, `nt3dcam.Quatd`,
  `nt3dcurve.Vec3`, and `nt3dframes.Quat` are now aliases of
  `nt3dmath.Vec3d` and `nt3dmath.Quatd`. Code using them is unchanged, though
  `go vet` now asks for field names in their struct literals.

</details>

<details>
<summary><b>What's new</b>, in detail</summary>

#### What a scene can say about its frames

Applications had been editing frames after they were made to get these.

- **Draw order.** `Scene.SetNodeDrawOrder(id, DrawOrder{Layer, Key})` places
  a node, and the nodes under it, among those a frame draws: by layer, then
  key, then the order they were added. Blended geometry can be put after what
  shows through it, and a scene that loads in the background can draw the
  same way every time. The sorted order is kept between frames.
- **Node data.** `Scene.SetNodeData(id, v)` attaches an application's own
  value to a node. It comes back from `NodeData`, `Node.Data`, `Draw.Data`,
  and `Hit.Data`, so nothing has to be encoded into node names.
  `SceneAsset.Instantiate` now documents how it names its nodes.
- **Stills.** `Scene.StillFrame` takes a frame that depends on the scene and
  camera alone: levels of detail are chosen by distance, and the hysteresis
  memory `Scene.Frame` keeps is neither read nor written. A capture no longer
  needs `SetLODHysteresis(0)` around it. `nt3dwidget`'s `Snapshot` uses it.
- **Look.** `Scene.SetLook(Look{...})` holds the background, lighting, fog,
  environment settings, and post-processing, and every frame starts out with
  them, so a scene is lit where it is built instead of on each frame.
  `SetEnvironment` sets the look's `Environment`. Light positions are world
  space and follow `Camera.Origin`. `nt3dwidget` draws the scene's look
  unless it was given a setting of its own (`WithBackground`, `SetFog`,
  `SetLighting`, `WithPostProcess`, and the rest).

#### Saying "none" where zero means the default

`Light.Intensity`, `Ambient.Intensity`, and `ReflectionProbe.Strength` treat
zero as 1, so none could not be asked for, and a value faded to exactly zero
came back at full strength. Flags say it: `Light.Off` (no light and no
shadow; the light keeps its place and settings), `Ambient.Off`, and
`ReflectionProbe.Off` (the probe is passed over). `Bloom.NoThreshold` lets
every pixel glow, which a zero `Threshold` could not ask for. The sky already
had `EnvironmentBackgroundOnly`. Nothing existing changes meaning, and the
caller still has to set the flag: a strength animated down to exactly zero
without it comes back at full.

#### Lighting

- **Baked lightmaps.** `NewLightMap` and `NewHDRLightMap`,
  `Material.LightMap`, and an independent `Geometry.LightMapUV` consume
  externally baked linear HDR irradiance. GPU and software replace indirect
  diffuse, preserve direct, specular, and emissive lighting, and share
  half-float mip filtering. UVs survive cloning, clipping, merging, and
  normal rebuilding.
- **Reflection probes.** `ReflectionProbe` is an authored local panorama
  with a capture position and an influence box, giving box-projected PBR,
  clearcoat, and classic reflections on GPU and software.
  `Scene.SetReflectionProbes` holds up to four, in order; surfaces no probe
  covers keep the environment's lighting.
- **SSAO darkens indirect light only,** on WebGPU and complete software
  frames, leaving direct lights, emission, and unlit surfaces alone. It
  combines with a material's own occlusion by taking the lesser visibility,
  and adds an opaque geometry pass before shading; with SSAO off there is
  still one scene pass.
- `task room` is an interactive cutaway-room demo with separate probe and
  lightmap toggles, in the terminal, the native gallery, and the web.

#### `nt3dmath`

Math written two and three times over now lives once in `nt3dmath`, which
gains a float64 family beside the float32 one:

- `Vec3d`, `Quatd`, and `Mat4d`, with `TRSd`, for transforms that carry
  geographic origins, matrices read from files, and camera paths. `D` and
  `Vec3`/`Quat`/`Mat4` convert between the families.
- `Quat`, a float32 quaternion with `Normalize` and `Slerp`, `TRS`, and
  `Mat4.Rotation`.
- `Mat4.Inverse`, for any invertible matrix, projections included.
- `RayProbe` and `AABB.Hits`, the ray-against-box test, and `Mat4.Outside`,
  the culling test.

The scene, the glTF decoder, the BVH, `nt3daabbtree`, `nt3dclod`, picking,
culling, and the camera packages use them in place of their own copies.

#### Smaller additions

- `Material.Validate` and `Camera.Validate` report what a scene would
  refuse, before there is a scene.
- `Geometry.Clone` returns a copy that can be edited without touching the
  original: every slice, the material, and the billboard are copied, and
  what a geometry only points at and never changes is shared.
- `Scene.SetNodeLabel(id, label)` labels a node you already hold, as
  `SetNodeGeometry` and `SetNodeShared` do for geometry.
- `nt3dmesh.Options.AssetOnly` decodes a glTF into `Model.Asset` alone,
  leaving `Objects` empty. A glTF decode otherwise reads every primitive
  twice, placed for the flat view and again in its own space for the asset;
  a caller that only instantiates needs the second. `MaxTriangles` then
  bounds what the asset holds, counting a shared mesh once.

</details>

<details>
<summary><b>Fixes, performance, and internals</b>, in detail</summary>

#### Fixes

- **The GPU keeps the frame's draw order, as software does.** Of two surfaces
  at one depth the later draw shows, which `DrawOrder` relies on, but the GPU
  broke it in two ways. It drew every vertex-colored mesh before any textured
  one, so a textured mesh always won; it now draws geometry by geometry. And
  it drew every instance of a shared mesh where the first was, so of red,
  blue, red at one place it showed blue; an instance now joins the earlier
  ones only when nothing drawn since overlaps it, which keeps instancing
  wherever order cannot show.
- **An orthographic camera with only `Near` set keeps its far plane beyond
  `Near`.** `Near` at or past the automatic far plane (200 units at the
  default distance) used to leave no depth, and a view matrix that was not
  finite, so nothing was drawn.
- **A reflection probe far from the camera's `Origin` no longer keeps the
  whole frame from drawing.** Rebased into the frame's float32 coordinates
  its box collapsed, and the frame was refused; such a probe is now left out.
  A light farther from the origin than float32 reaches did the same, its
  position coming out infinite: a directional light, which has no use for a
  position, keeps shining, and a point or spot light that far is off in the
  frame.
- **Two faults only a browser showed.** The post-processing resolve shader
  named a variable `smooth`, which WGSL reserves: browsers refused the
  module, so post-processing never drew there, while the native translator
  accepted it. And the cutout shadow pipeline asked for a color write mask
  of zero, which the browser binding omits, leaving the browser's default of
  every channel on a target the shader did not write; the shader now writes
  it. Both were in v0.11.1.
- **Two decoder panics on malformed files.** A glTF/GLB document with `null`
  in any array of objects (materials, scenes, cameras, mesh primitives,
  animation channels and samplers, and the rest) is refused by name, such as
  `materials[0] is null`, including a null nothing refers to, which was
  accepted before. A PLY range grid whose `num_cols` × `num_rows` overflows
  is skipped like any other size that does not match the element.
- **Shader hooks.** A hook whose WGSL declares a name the scene shader uses
  is refused by `NewVertexDisplacement` and `NewMaterialShader` with an error
  naming it. Hooks are compiled into the scene shader's module and share its
  names, so such a hook never compiled on a GPU; it now fails when it is
  made, in software too, instead of on the first GPU frame with the shader
  translator's message. A displacement and a material shader on one mesh
  that both declare a name fail that frame the same way.
- **`nt3dwidget`.** A frame that software or wireframe mode was asked for
  and refused no longer closes the GPU renderer held for WebGPU mode; only a
  GPU fallback lets it go, as documented. An error from `Scene.Frame` is
  reported through `Err`, where it was discarded.
- **`nt3dwater.WaveTile.RestBounds`** returns a valid `AABB`; it returned one
  that `IsValid`, `Transformed`, and culling treated as empty.
- **glTF.** A light with zero intensity is read as `Off` with its color
  kept, where it was a black light of intensity 1. `specularFactor` maps to
  `PBR.Specular.Strength` or `Off`, and a normal texture whose scale is zero
  is left out.

#### Performance

- **Textures convert without allocating per pixel.** `NewTexture`, and the
  glTF occlusion-roughness-metallic packer, read JPEG and WebP images
  (`YCbCr`, `NYCbCrA`), premultiplied `RGBA`, and `Gray` through their own
  accessors instead of boxing each pixel's color; the pixels are identical. A
  5 MB glTF with WebP textures decodes in 211 ms instead of 300, with 38
  thousand allocations instead of 13.9 million, and in 181 ms and 126 MB with
  `AssetOnly`, from 239 MB.
- **`Scene.Frame` makes three allocations however many nodes it draws.** It
  made two per node: 10,000 nodes cost 20,078 allocations and 43.7 MB, which
  the first step of this work cut to 8.9 MB in a little over half the time.
- **GPU hook programs no frame has drawn for 600 frames are released,** and
  compiled again if their source returns. They were kept until the renderer
  closed, so an application that generates shader sources grew without bound.

#### Dependencies

- **The engine no longer links the terminal UI stack.** `RenderWireframe`
  was the root package's only use of ntcanvas, whose single package brought
  Bubble Tea, Lip Gloss, and bubblezone to every importer, `water` and `fur`
  included. It now uses `nimbleterminal.dev/ntcanvas/grid` (ntcanvas v0.2.0),
  which imports none of them, and wireframe output is unchanged. Only
  `nt3dwidget` imports Bubble Tea.
- **The engine no longer imports `nt3d/cam`,** so a program that does not
  use camera paths does not build them.

#### Internals and tooling

- **Orientation for people and agents.** The package documentation describes
  the Scene, Frame, Renderer pipeline and where things are; the guide gains
  an Architecture page mapping packages and files and the rules that keep
  the renderers in step; `AGENTS.md` states the repository's invariants and
  workflow; and the root package and widget have compiled examples for the
  pipeline, draw order, node data, the look, materials, cameras, lights,
  editing a frame, and building one by hand.
- **Conventions held by tests.** Tests fail if the engine links a terminal
  UI or camera paths, if the byte counts Go writes for the scene uniform,
  instance, mesh, and point records differ from the structs the shader
  declares, if a scene method finds its node by name, if a `Material` group
  is not named for its field, or if `Geometry.Clone` misses a field.
- **Reference pictures.** Every demo is drawn at 240 by 160 and compared
  with a recorded picture, in software as part of `task ci` and on the GPU
  as part of `task test-gpu`; a picture fails when more than half a percent
  of its pixels move by more than eight levels. Until now rendering tests
  asked about a few pixels of small scenes or compared one renderer with the
  other, so nothing noticed a whole picture change. Against v0.11.1, every
  demo of this release draws the same picture to within 140 of 614,400
  pixels, in both renderers. The toon demo added its ground and roads in the
  order a map ranged over them, so its picture varied from run to run; the
  order is fixed.
- **Fuzzing.** `FuzzCamera` holds that `Camera.Valid` always satisfies
  `Camera.Validate`, and that a camera `Validate` accepts gives a frame a
  renderer accepts; it found the orthographic and float32-range camera
  faults above. `FuzzSceneFrame` holds the same for a whole scene: whatever
  material, lights, fog, reflection probe, and origins a scene accepts, the
  frame validates and software draws it; it found the far light.
  `FuzzNewHDRLightMap` covers the lightmap reader. The glTF fuzz target gains
  seeds aimed at the places where
  the reader has to translate a file into nt3d's stricter rules.
- **GPU renderer,** with no change in what is drawn beyond the draw-order
  fix: the unreachable single-renderer code path beside the shared device
  state is removed (some 300 lines); primitive slots, their entry points,
  and the draw order are named rather than numbered; and the scene shader is
  ten files by topic under `wgsl/`, joined into the same module text.
- **Indirect light** is sampled apart from material response in Go and
  WGSL, with premultiplied radiance and coverage, ready for further local
  and screen-space sources.
- **`nt3dgltf`.** Each material extension is a function and a row in one
  table, which also declares it supported, in place of a 330-line function;
  a test holds every extension name the package reads to the tables.
- **Camera.** The rules a camera has to satisfy are stated once, in a table
  that both `Validate` and the correction read.
- **`task ci`** type-checks the `webgpu`-tagged GPU tests in every module
  (`go vet -tags webgpu`), which no CI step compiled before. Running them
  still takes `task test-gpu` and a GPU.

</details>

## v0.11.1 (2026-11-16)

- Add `Scene.SetLODReferenceBounds`, which gives a `Scene.SetLOD` node shared
  reference bounds (in the node's local space) to measure its distance from
  instead of its own tier bounds, so the separate parts of one chunk switch
  tiers together. It resets the node's LOD hysteresis; `SceneAsset` already did
  this internally for multi-part props.

## v0.11.0 (2026-11-16)

This release completes pure-Go, WASM-safe glTF 2.0 and OGC 3D Tiles 1.1 asset
loading, instanced multi-colorway switching, and distance-tiered multi-LOD
compilation across `nt3d` and `nt3d/mesh`: KTX 2.0 (`KHR_texture_basisu`
BasisLZ/ETC1S and 19-mode UASTC), `KHR_mesh_quantization`, and
`EXT_meshopt_compression` decode without CGo; `EXT_texture_webp`,
`EXT_mesh_gpu_instancing`, `KHR_materials_variants`, and
`KHR_materials_specular` work across WebGPU and software renderers while
sharing `*SharedGeometry` GPU buffers; `(*SceneAsset).WithLOD`,
`CombineAssetLOD`, `Scene.SetLODBias`, and `Scene.SetLODHysteresis` scale
thousands of multi-tier props in `O(1)` per frame; and `task meshes` and
`task gogpu` inspect colorways and LOD tiers interactively out of the box.

### Pure-Go glTF and OGC 3D Tiles 1.1 codecs

- Add pure-Go, WASM-safe `KHR_texture_basisu` (KTX 2.0) decoding to
  `nt3d/mesh/gltf` (accepted in `extensionsRequired`, with zero new module
  dependencies):
  - Decodes `KHR_DF_MODEL_ETC1S` (`BasisLZ` global DPCM endpoint and raw/XOR-DPCM
    selector codebooks, canonical LSB-first Huffman + VLC + RLE +
    `approx_move_to_front` selector history slices, `2×2` spatial endpoint
    predictors, single-slice `RGB`/`RRR`, and dual-slice `RGBA` / `RRR+GGG`),
    `KHR_DF_MODEL_UASTC` across all 19 4×4 LDR block modes (`0..18`, including
    BISE trit/quint endpoints, 1/2/3-subset ASTC partitions, and dual-plane
    weights), and uncompressed 8-bit `VkFormat` payloads with `None`, Zstandard,
    or zlib supercompression bounded by `Options.MaxBytes`.
  - Automatically reconstructs unit tangent `+Z` on two-channel (`RRRG`,
    `RRR+GGG`, `R8G8`) normal maps before `NewNormalMap`, and resolves texture
    sources in priority order `KHR_texture_basisu` → `EXT_texture_webp` →
    `Texture.Source` with clean fallback when external side files are absent.
- Add pure-Go, WASM-safe `KHR_mesh_quantization` and `EXT_meshopt_compression`
  support to `nt3d/mesh/gltf` (accepted in `extensionsRequired`):
  - `KHR_mesh_quantization` decodes quantized `BYTE`, `UNSIGNED_BYTE`, `SHORT`,
    and `UNSIGNED_SHORT` `POSITION` and `TEXCOORD_n` accessors, normalized `BYTE` /
    `SHORT` `NORMAL` and `TANGENT` frames, and quantized morph target deltas
    (`POSITION`, `NORMAL`, `TANGENT`).
  - `EXT_meshopt_compression` decompresses `ATTRIBUTES`, `TRIANGLES`, and
    `INDICES` `bufferView` streams with `OCTAHEDRAL`, `QUATERNION`, and
    `EXPONENTIAL` post-filters and dummy `fallback` buffers within
    `Options.MaxBytes`, plus normalized integer `rotation` and `weights`
    animation sampler outputs.
- Add `EXT_texture_webp` and `EXT_mesh_gpu_instancing` support to
  `nt3d/mesh/gltf` (accepted in `extensionsRequired`), expanding per-instance
  `TRANSLATION`, `ROTATION` (`FLOAT` and normalized `BYTE` / `SHORT`
  quaternions), and `SCALE` accessors in both `Model.Objects` and `Model.Asset`
  within triangle, visit, and byte budgets.

### Material colorways, dielectric specular, and shared asset meshes

- Add glTF `KHR_materials_variants` support (`nt3d/mesh/gltf`, accepted in
  `extensionsRequired`), per-instance `Material.BaseColor`, and
  format-independent colorway switching (`SceneAsset.Variants`,
  `AssetNode.VariantMaterials`, `AnimatedInstance.Variants`,
  `nt3dmesh.Model.Variants`, `Scene.MaterialVariants`, `Scene.MaterialVariant`,
  and `Scene.SetMaterialVariant`) so multi-colorway props and vehicles switch
  materials per instantiated subtree while preserving `SharedGeometry` GPU
  vertex buffers and BVH pick indexes.
- Add `KHR_materials_specular` support (`nt3d/mesh/gltf`, accepted in
  `extensionsRequired`, leaving `ignoredExtensions` empty) and per-instance
  `Material.SpecularColor` and `Material.SpecularIntensity` across smooth PBR
  and `PBR` + `Toon` on both WebGPU and software renderers, packing
  `sqrt`-quantized dielectric `F0` RGB and grazing `F90` into existing GPU
  instance uniform slots without increasing `instanceRecordSize`.
- Add `AssetNode.Shared` (`*SharedGeometry`) and `SharedGeometry.Geometry` so
  `SceneAsset.Instantiate` attaches shared triangle meshes via
  `Scene.SetNodeShared`. Update `nt3d/mesh/gltf` to deduplicate undeformed
  static triangle primitives in `Model.Asset` into cached `*SharedGeometry`
  handles (including cached reflected handles for static mirrored nodes),
  sharing one GPU upload, instanced draw batch, and BVH pick index across
  repeated mesh nodes in a `.glb` and repeated `Model.AddTo` /
  `SceneAsset.Instantiate` placements in a scene.

### Multi-LOD compilation, distance scaling, and viewer inspection

- Add multi-LOD asset compilation and `Scene.SetLOD` template support:
  `AssetNode.LOD`, `AssetNode.LODBounds`, and `AssetNode.LODVariantMaterials`
  let `SceneAsset.Instantiate` bind shared `LODLevel` chains directly with
  synchronized multi-part AABB switching and per-tier `Scene.SetMaterialVariant`
  colorway updates; `(*SceneAsset).WithLOD`, `CombineAssetLOD`,
  `(*SceneAsset).LODTiers`, `(*SceneAsset).Bounds`, `(*SceneAsset).Triangles`,
  `nt3dmesh.Model.LODAsset`, `Model.AddLODTo`, `Model.LODTiers`,
  `nt3dmesh.CombineLOD`, and `nt3dmesh.AddLODModels` compile sibling `*_LOD0..N`
  `.glb` subtrees (including kitbash packs, nested containers, and
  showcase-offset previews) or separate per-tier files into instanced
  `SharedGeometry` LOD assets.
- Add `Scene.SetLODBias` / `LODBias` for `O(1)` scene-wide distance scaling
  across `Scene.SetLOD` tiers (including finite hide-beyond cutoffs) without
  rebuilding node geometries or invalidating GPU/BVH caches,
  `Scene.SetLODHysteresis` / `LODHysteresis` (`[0, 0.5]`) for deterministic
  per-node deadband anti-popping across WebGPU and software renderers, and
  `FrameStats.LODTierInstances` (`[8]int`, folding tiers `>= 7` into index `7`).
- Add interactive `KHR_materials_variants` and multi-LOD `.glb` inspection to
  `task meshes` (`v` colorway cycle, `l` `LOD auto` vs raw hierarchy toggle,
  `[`/`]` `SetLODBias` steps) and `task gogpu` (`V`/`Shift+V` colorways,
  `D`/`-`/`=`/`0` LOD controls, and live `LODTierInstances` HUD telemetry), and
  extend `forest` (`[`/`]` bias steps, `b` 5% hysteresis band).

### Fuzzing, dependencies, and validation

- Add `FuzzDecodeKTX2` and `FuzzDecodeMeshopt` in `nt3d/mesh/gltf` and
  `FuzzSceneAssetLOD` in root `nt3d` (registered in `Taskfile.yml`
  `FUZZ_TARGETS`), and expand `mesh/gltf:FuzzDecode`'s oracle to instantiate
  `SceneAsset`, cycle material variants, compile multi-LOD assets, and validate
  `Scene.Frame` outputs.
- Bump the nominal `nimbleterminal.dev/nt3d` requirement in `examples/demos` and
  `examples/gogpu` to `v0.10.0` while adding zero new external module
  dependencies (retaining `wgpu v0.34.5`, `naga v0.20.4`, `gputypes v0.8.2`, and
  `gogpu v0.54.0` for Apple Metal compatibility after verifying `wgpu v0.34.15`
  with `naga v0.22.4` still fails Metal environment pipeline creation).
- Full CI (`task ci`), fuzz smoke (`task fuzz-smoke` across all 17 targets),
  site/guide builds (`task build-site`), and Apple Metal hardware GPU suites
  (`task test-gpu`) pass across all library packages and 20 gallery demos. Linux
  Vulkan GPU validation remains open per [ROADMAP.md](ROADMAP.md).

----

## v0.10.0 (2026-11-15)

This release upgrades `nt3d`'s shading, lighting, camera, and transparency
pipeline on both WebGPU and software: Cook-Torrance GGX PBR with Clearcoat and
Sheen lobes, Radiance `.hdr` environments and roughness-filtered specular IBL,
spotlights and glTF punctual lights, Weighted Blended Order-Independent
Transparency, 4× WebGPU MSAA, HDR post-processing, data-driven vertex/material
shader hooks, in-place dynamic mesh updates, distance-tiered LOD, declarative
`float64` camera paths (`nt3d/cam` and `nt3d/cam/spec`) with jitter-free
camera-relative world origins, and softened toon street shadows with crease ink
on deforming and see-through meshes. It also moves `water` and `fur` into
dedicated subpackages.

### Breaking changes

- **Move water into `nt3d/water`:** Gerstner wave surfaces, wake impulses, tiled
  water meshes, and Archimedes hull buoyancy, drag, and planing evaluation move
  out of the root `nt3d` package into `nimbleterminal.dev/nt3d/water`
  (`package nt3dwater`), renaming `WaterSurface`, `WaterBodyState`, and
  `WaterForces` to `Surface`, `BodyState`, and `Forces`.
- **Move shell fur into `nt3d/fur`:** shell-fur and silhouette-fin builders move
  out of the root `nt3d` package into `nimbleterminal.dev/nt3d/fur`
  (`package nt3dfur`) as `Config`, `Coat`, and `New`. Expose `Texture.NRGBAAt`
  and `Texture.Sample` for straight-alpha texel reads and bilinear UV sampling.

### PBR, Clearcoat, Sheen, and HDR image-based lighting

- Add Cook-Torrance GGX metallic/roughness PBR, packed linear ORM maps,
  roughness-filtered specular IBL, and HDR emissive materials to `Material` on
  both WebGPU and software renderers (`PBR`, `Metallic`, `Roughness`, `IOR`,
  `ORMMap`, `ORMRepeat`, `OcclusionStrength`, `Emissive`, `EmissiveIntensity`,
  `EmissiveMap`, `EmissiveRepeat`, `NewORMMap`, `NewShaderORMMap`,
  `NewShaderORMMapWithParameters`, `Scene.SetORMMap`, and
  `Scene.SetEmissiveMap`).
- Add `Material.Clearcoat`, `Material.ClearcoatRoughness`,
  `Material.SheenColor`, and `Material.SheenRoughness` to both smooth PBR and
  `PBR` + `Toon` across WebGPU and software renderers. Clearcoat adds an
  energy-conserving dielectric top coat (`IOR = 1.5`, `F0 = 0.04`) along the
  unperturbed geometric surface normal with independent prefiltered GGX
  environment IBL, direct GGX specular, and quantized cel lacquer highlights
  over normal-mapped or rough bases; Sheen adds an Estevez & Kulla Charlie
  microfiber grazing/retroreflective lobe with Neubelt visibility,
  directional-albedo base attenuation, ambient cloth sheen, and quantized cel
  cloth bands.
- Update `nt3d/mesh/gltf` to decode glTF 2.0 PBR metallic/roughness, merged
  occlusion/metallic-roughness ORM maps, emissive textures, and
  `KHR_materials_clearcoat`, `KHR_materials_sheen`,
  `KHR_materials_emissive_strength`, `KHR_materials_ior`,
  `KHR_materials_transmission`, and `KHR_materials_volume` (accepted in
  `extensionsRequired`).
- Add `NewHDREnvironment`, a zero-dependency Radiance RGBE (`.hdr` / `.pic`)
  panorama decoder feeding unclamped `RGBA16Float` radiance into GGX specular
  IBL, diffuse SH, HDR skies, and `Bloom`, plus `Material.EnvironmentReflect`
  so reflective (`Reflectivity > 0`) and `PBR` materials can sample
  `Frame.Environment` reflections when `Frame.EnvironmentBackgroundOnly` keeps
  diffuse environment SH lighting off for the rest of the scene.

### Lighting, OIT, MSAA, and post-processing

- Add `SpotLight` (`InnerCone`, `OuterCone`, and single-face perspective shadow
  maps on GPU and software), scene-graph punctual light nodes
  (`Scene.SetNodeLight`, `Lights`, `NodeLight`, `SceneLights`), and glTF
  `KHR_lights_punctual` decoding in `nt3d/mesh/gltf`. Add `RotationX` and
  `RotationY` to `nt3d/math`.
- Add McGuire & Bavoil Weighted Blended Order-Independent Transparency
  (`Frame.OIT` and `nt3dwidget` `WithOIT` / `SetOIT` / `OIT`), compatible with
  1× and 4× WebGPU MSAA and software float accumulation.
- Add `Frame.MSAA` (4× WebGPU multisample anti-aliasing across scene passes,
  transmission captures, and `GPUSession.Pick` depth reads, shared across
  `GPUSession.NewView`) and `Frame.PostProcess` (`SSAO`, HDR `Bloom`,
  `Exposure`, `ReinhardToneMap` / `ACESToneMap`, and `Vignette`) on GPU with
  tiered CPU software fallbacks and `nt3dwidget` `WithMSAA` / `SetMSAA` and
  `WithEffects` / `SetEffects`.
- Showcase PBR, ORM/emissive, `coat+sheen`, `HDR IBL`, `spotlights`, MSAA, and
  post-processing in `lights`, intersecting-glass OIT (`m` and `t`) in `shapes`,
  an animated `KHR_lights_punctual` **Spotlight stage** scene in `animate`, and
  matching controls in `fur`, `mipmaps`, and `examples/gogpu`.

### Shader hooks, dynamic meshes, and level of detail

- Add data-driven shader hooks with pure-Go fallbacks for vertex displacement
  and per-fragment material color: `VertexDisplacement` (`NewVertexDisplacement`,
  `NewVertexDisplacementWithParameters`, `WithParameters`, `WithMaxDisplacement`,
  `Geometry.Displacement`, `Scene.SetDisplacement`) and `MaterialShader`
  (`NewMaterialShader`, `NewMaterialShaderWithParameters`, `WithParameters`,
  `Material.Shader`, `Scene.SetMaterialShader`, `MaxShaderParameters = 16`).
  WebGPU compiles lazily cached hook pipelines shared across
  `GPUSession.NewView` and updates `[16][4]float32` uniform blocks via
  `WriteBuffer` without mesh buffer re-uploads while preserving `SharedGeometry`
  instancing; software rendering, directional/point/spot shadow maps (including
  procedural `Cutout` shadows), silhouette outlines, wireframe, and `Scene.Pick`
  / `GPUSession.Pick` evaluate the Go fallbacks in parity. Wire live wave
  displacement and crest material shader hooks (`w`) into `procedural` and
  `terrain`.
- Add `Scene.SetNodeVertices`, `Scene.UpdateNodeVertices`,
  `Scene.SetNodeVerticesWithTangents`, and `(*nt3dwater.WaveTile).Apply` for
  in-place fixed-topology mesh updates that preserve indices, UVs, and
  materials, skip redundant per-frame `O(V + I)` validation and smooth-grid
  outline-normal maps, and overwrite existing WebGPU vertex buffers via
  `WriteBuffer` without buffer reallocations. Add `Scene.SetMaterial` to replace
  or clear materials atomically across indexed meshes in a subtree while
  preserving GPU mesh buffers when vertex-baked fields are unchanged. Wire these
  into `water`.
- Add `Scene.SetLOD` and `LODLevel` for multi-tier distance-based level of
  detail with shared GPU buffers and BVH pick indexes across instances,
  per-tier outline overrides, and optional far-distance cutoffs, plus
  `Frame.Stats` / `FrameStats` (`forest` `l` toggle) and `Camera.Forward` /
  `Camera.Basis`.

### Stylized toon shading and crease lines

- Add `ToonStyle.ShadowSoftness` (`0..1`) with continuous separable tent PCF
  (`sinc²` frequency response across `1.5..4.0` shadow-map texels on
  directional, spot, and point shadow maps) and decoupled cast-shadow band
  transitions so large toon-lit scenes smooth shadow-texel staircases across
  streets without blurring `N·L` cel bands on curved characters or creating
  mid-band contour rings.
- Extend `OutlineStyle.Crease` to deforming (skinned, morphed, in-place updated,
  and single- or instanced-`VertexDisplacement`) and see-through (`Cutout`,
  `Transmission`, sorted `Transparent`, and Weighted Blended `Frame.OIT`) meshes
  across both WebGPU and software renderers, with in-place `WriteBuffer` crease
  reuse on GPU.
- Expand `toon` with coated rain-slick asphalt, soft street shadows (`s`), a
  refractive/translucent inked transit shelter, and a breeze-animated skinned
  cloth-sheen pennant (`a`), plus crease linework on transparent/OIT glass in
  `shapes` and deforming rigs in `animate` and `characters`.

### Declarative camera paths and float64 world origins

- Add zero-dependency pure-`float64` camera path packages (`nt3d/cam`,
  `nt3d/cam/ease`, `nt3d/cam/curve`, `nt3d/cam/frames`, and `nt3d/cam/spec`
  with JSON Schema `ntcamera.schema.json`): precompiled immutable `Path` values
  evaluate `CameraState` (`Pos`, `Rot`, `FovY`, `OrthoScale`, `FocusDist`,
  `Aperture`, `Near`, `Far`) in ~0.2 µs with zero heap allocations at any
  `time.Duration` (`Eval` / `EvalWith` / `EvalOverrides`, `Blend`, `Switch`,
  `FitRect`), supporting centripetal Catmull-Rom, cubic Bézier, clamped/periodic
  B-splines, Gauss-Legendre arc-length parameterization, `C¹` `Squad` and `Slerp`
  orientation, Hanson & Ma Bishop parallel-transport tangent steering, causal
  look crossfades (`target`, `tangent`, `orient`, `path`), banking `roll`,
  keyframed `fov` / `focal_mm` / `ortho_scale` / depth-of-field hints, timeline
  markers, and YAML 1.2 + JSON parsing and round-trip marshaling.
- Add `Camera.Origin`, `Camera.WorldEye`, `Frame.Origin`, `Scene.SetNodeOrigin`,
  `Scene.NodeOrigin`, `Scene.NodeWorldPosition`, and `Hit.WorldPosition` so
  scenes, `nt3dwidget` viewports, and cameras placed at geographic or
  astronomical `float64` coordinates subtract `Camera.Origin` in `float64`
  before constructing `float32` render, shadow, lighting, and picking
  transforms, eliminating `float32` vertex and depth jitter far from `(0, 0, 0)`
  with zero overhead when origins are unset.
- Add `CameraFromState`, `StateFromCamera`, `SceneResolver` (resolving
  `"node:<name>"` world positions and `"path:<name>"` trajectories),
  `Frame.DynamicLineWidth`, and `AppendCameraPathOverlay`
  (`CameraPathOverlayOptions` / `DefaultCameraPathOverlayOptions`, including
  configurable pixel `LineWidth`) for 3D spline polylines, control points,
  Bézier tangents, marker ticks, target rays, and live camera frustum pyramids.
- Add the `campath` demo (`task campath`, browser gallery #20, and
  `examples/gogpu`) showcasing a banked canyon flythrough, a closed orbit with
  focal-length pull, causal camera switching, bidirectional scrubbing, and an
  interactive director camera with live 3D frustum and spline overlays.

### Reliability, dependencies, and documentation

- Add `FuzzNewHDREnvironment` for Radiance `.hdr` decoding with pre-allocation
  scanline bounds checks and `FuzzParse` for `nt3d/cam/spec` YAML/JSON round-trip
  validation, and include `examples/gogpu` in `task ci` builds, race tests, and
  `go vet`.
- Document remaining exported symbols across all library packages, and separate
  file copyright headers from `package` clauses so `go doc` and `pkg.go.dev`
  render clean package overviews.
- Split the `examples/gogpu` desktop viewer into focused source files,
  consolidate benchmark artifacts under `docs/performance/`, add
  `CODE_OF_CONDUCT.md`, and refresh `README.md` and the Hugo guide.
- Update Lip Gloss to v2.1.1 across the library and both example modules
  (`ntpicture v0.2.0`, `ntgpuimage v0.6.0`, `ntcanvas v0.1.4`, and
  `booba v0.13.0` remain at their latest releases).
- Retain `wgpu v0.34.5`, `naga v0.20.4`, `gputypes v0.8.2`, and `gogpu v0.54.0`
  for Metal compatibility: tested `wgpu v0.34.15` with `naga v0.21.12` and
  `v0.22.1` still fails Metal environment/reflection pipeline creation, and
  `gogpu v0.54.1` requires that newer GPU stack.

### Validation and known limitations

- Full CI (`task ci`), fuzz smoke (`task fuzz-smoke`), Hugo documentation builds
  (`task build-site`), and all Apple Metal hardware GPU suites (`task test-gpu`)
  pass across all library packages and 20 gallery demos.
- **Linux Vulkan GPU validation remains open** per [ROADMAP.md](ROADMAP.md)
  (NVIDIA GB10 rendering, particle-sort, clustered-LOD, and `water` device-loss
  follow-up). `v0.9.0`'s toon cast-shadow stair-stepping and rigid-only crease
  line limitations are resolved in `v0.10.0` via `ToonStyle.ShadowSoftness` and
  deforming/see-through crease support.

----

## v0.9.0 (2026-11-12)

This release adds toon shading and crease outlines to the GPU and software
renderers, with a new demo showing both. It also improves camera depth
precision, adds controls for embedding nt3d in applications with their own
camera and keyboard handling, and fixes a Vulkan binding-order crash.

### Toon shading and outlines

- Add `Material.Toon` and `ToonStyle{Bands, Softness, Shade, Rim}` for banded
  lighting, tinted ambient shading, flat specular highlights, and rim lighting.
  `Scene.SetToon` applies the style to indexed meshes throughout a subtree.
  Toon band edges use antialiasing to reduce jagged transitions on flat faces.
- Add `OutlineStyle.Crease`, an angle in degrees, to draw sharp edges, open
  borders, and edges shared by more than two faces on opaque rigid meshes.
  Crease lines use the outline's color and width, and their geometry caches
  stay bounded as styles change.
- Add the `toon` demo to `task toon`, the browser gallery, and the GoGPU
  viewer. Spot and the robot stand in a Manhattan block baked from
  OpenStreetMap data (`flatiron.obj`, © OpenStreetMap contributors, ODbL).
  The fur demo also gains a `t` toggle for toon bands and inked fur tips.

### Cameras and embedding

- Fix perspective cameras with only `Far` set: `Near == 0` now retains an
  automatic positive near plane instead of collapsing depth values. If Far
  falls inside the automatic near plane, scale Near to Far at the default
  4,000:1 ratio. Preserve infinite perspective far planes (`Near > 0,
  Far == 0`) and explicit zero near planes for orthographic cameras.
- **Clipping behavior change:** increase the automatic near plane from
  `Distance * 0.01 / 3.4` to `Distance * 0.05 / 3.4`. This improves perspective
  depth precision and reduces z-fighting, but clips geometry very close to
  the eye sooner. Set an explicit positive `Near` when closer viewing is
  needed; set `Far` too when a finite perspective far plane is desired.
- Add `Camera.LookDirection(eye, forward)` to position first-person and chase
  cameras while preserving Distance and the automatic clipping scale.
  `LookAt` continues to set Distance from the eye-to-target distance.
- Add `nt3dwidget.WithDefaultKeyBindings(false)` so host applications can own
  keyboard controls while retaining the widget's mouse orbit, zoom, and
  picking. Existing keyboard bindings remain enabled by default.

### Reliability and dependencies

- Fix Vulkan render and compute binding order: select pipelines before
  binding resources, restore scene lighting across pipeline layout changes,
  and defer resumed-pass bindings until a pipeline is selected. This removes
  the `SetBindGroup` nil-pointer crash and prevents dropped particle-sort and
  clustered-LOD compute bindings.
- Add native Go fuzz targets for mesh decoders, polygon triangulation,
  AABB tree operations, spherical-harmonic rotation, and line clipping.
  Decoder tests use bounded inputs and include format round trips where
  supported. Run all targets briefly with `task fuzz-smoke`.
- Update dependencies across the library and both example modules:
  ntpicture v0.2.0, booba v0.13.0, gpucontext v0.32.0, Lip Gloss v2.1.0,
  Bubblezone v2.0.1, compress v1.20.4, pflag v1.1.0, terminfo v1.3.1,
  and golang.org/x/image v0.48.0, x/sync v0.25.0, and x/sys v0.50.0.
- Retain wgpu v0.34.5, naga v0.20.4, and gogpu v0.54.0 for Metal
  compatibility. Tested wgpu v0.34.14 with naga v0.21.10 fails five Metal
  environment/reflection tests; gogpu v0.54.1 requires a newer GPU stack.

### Validation and known limitations

- Full CI passes on macOS and Linux ARM64, including race tests, vet, native
  builds, and browser builds. All Metal hardware GPU suites pass.
- **Linux Vulkan GPU validation is not yet passing.** Testing on an NVIDIA
  GB10 with driver 580.178.04 confirms the binding-order crash is fixed, but
  rendering, particle-sort, and clustered-LOD comparisons still fail, and
  the water GPU demo reports device loss. See [ROADMAP.md](ROADMAP.md) for
  reproduction details and follow-up work.
- Toon cast-shadow boundaries can remain stair-stepped in large scenes.
  Crease lines currently support opaque rigid meshes; skinned, morphed,
  transparent, cutout, and transmissive meshes retain hull outlines only.

----

## v0.8.1 (2026-11-04)

- Update gputypes to v0.8.2 and goffi to v0.6.8 across all three Go modules.
  Retain wgpu v0.34.5 and naga v0.20.4: wgpu v0.34.6/v0.34.7 fail Metal
  hardware tests with their matching naga versions.

- Update ntcanvas to v0.1.4 and ntpicture to v0.1.5 across the library and
  example modules; ntgpuimage remains at v0.6.0.
- Migrate the browser demos and asset tool from `github.com/NimbleMarkets/go-booba`
  v0.10.7 to `nimbleterminal.dev/booba` v0.12.1. Regenerate browser assets with
  `task build-web` to pick up the bundled ntwebterm v0.4.2 runtime.

## v0.8.0 (2026-10-30)

- Add `GPUSession` and `GPUTarget` for rendering into host-owned WebGPU devices,
  command encoders, and texture views without CPU readback. Support sRGB and
  linear RGBA/BGRA targets, RGBA16Float, alpha composition with `GPUTarget.Load`,
  and sub-viewports through `GPUTarget.Viewport`.
- Add `GPUSession.NewView` to share pipelines, geometry, splat, texture, and
  environment/reflection caches across views while keeping per-view state
  independent. Use ntgpuimage's borrowed-device support and accept any
  `BindingLimiter` in `AdoptBindingLimit`.
- Add GPU-depth picking, `ReadDepth`, `RenderToImage`, and `RenderToImageInto`,
  plus asynchronous BVH warming for CPU picking.
- Expand the GoGPU desktop example into an 18-demo gallery and model/splat
  viewer with file dialogs and drag-and-drop, HUD controls, pick annotations,
  translate/rotate/scale gizmos, a camera orientation triad, lighting and shadow
  presets, and PNG/GIF turntable capture. Pin published GoGPU v0.54.0 so no
  sibling GoGPU checkout is required.
- Add world-unit outlines with `OutlineStyle.Units` (`WorldUnits`) and
  position-averaged contour normals for seamless expansion of split-normal
  meshes on both GPU and software renderers.
- Include clustered alpha-blended point clouds in `Frame.SplatBudget` continuous
  LOD selection, scaling retained point radii by 1/√f. Carry leaf entry distances
  through `nt3daabbtree.Tree.RayCast` so each leaf is slab-tested once.
- Add `--kitty-frame-edits=auto|on|off`, active update-mode status, and an FPS
  readout for the animation demo. Add paired headless benchmarks for animation
  and water, with per-frame protocol bytes, uploaded pixel area, preparation/
  encoding time, and scene render time; include the recorded comparison results.
- Update ntcanvas to v0.1.3, ntgpuimage to v0.6.0, ntpicture to v0.1.4, go-booba
  to v0.10.7, terminfo to v1.3.0, and the browser-compatible Bubble Tea fork to
  `536722b0bdb6`. ntpicture brings unknown-terminal capability probing,
  synchronized image uploads to prevent replacement flicker, and cleanup of
  unanswered shared-memory probes.

----

## v0.7.0

- Update dependencies: `ntpicture` v0.1.2, `ntcanvas` v0.1.2, `ntgpuimage` v0.5.0, `go-booba` v0.10.5, Bubble Tea v2.1.1, and Ultraviolet at `a45b7c86333f`; synchronize the library and demo modules.

- `nt3d.SetBindingLimit` and `AdoptBindingLimit(renderer)` raise the per-geometry storage limit above WebGPU's 128 MiB baseline on capable devices, up to 1 GiB, with points still capped at 16,777,216 a geometry; `Validate`, `MaxGaussians`, the new `PointLimit`, `MeshTriangleLimit`, and `MeshIndexLimit`, and the decoders' piece splitting follow it, and the GPU renderer refuses a geometry past its device's own limit with a clear frame error. The demos adopt the device's limit before loading.

- The software renderer blends transparent fragments with headroom above white, as the GPU's 16-bit float target does, clamping once per pixel instead of at every blend, so splats whose spherical harmonics evaluate above 1 match the GPU renderer where they overlap.

- `nt3d-palette` (`cmd/nt3d-palette`, built to `bin/`) reads PLY, compressed PLY, SPZ, or SOG, builds an SH palette with `BuildSHPalette`, and writes a SOG v2 bundle through the new `nt3dsog.Encode`, so later loads keep the palette and skip the k-means; a SOG that already holds one passes through unchanged. The bundle's images are PNG, not WebP.

----

## v0.6.0

- Gaussian splats can share their spherical harmonics through a palette (`Geometry.GaussianSHPalette` and `GaussianSHLabels`), drawn by both renderers: `nt3dmesh.BuildSHPalette` (or `Options.SHPalette = SHPaletteBuild` for PLY, compressed PLY, and SPZ) builds one by two-level k-means, taking a degree-3 splat's SH from 48 bytes on the GPU to 5, plus a palette of at most 2.9 MB per geometry; `w` in the meshes demo builds one in the background. A decoded SOG now keeps its palette, so its `GaussianSH` holds DC only: code that reads a SOG's `GaussianSH` must call `nt3d.ExpandSHPalette` or decode with `Options.SHPalette = SHPaletteExpand`.

----

## v0.5.0

- Gaussian clouds cluster at load and both renderers draw a budgeted subset each frame (`Frame.SplatBudget`, default one million), culled and thinned by projected size with coverage scaling, so the sort and draw cost follow the budget rather than the capture's size.

- Frames no longer re-validate scene-stored geometry every frame: a store-time certificate covers points and clusters, so a 2.5M-splat frame dropped from 67 to 17 ms and a 1M frame from 28 to 7 ms on an M5 Max.

----

## v0.4.0

- Gaussian splats store compactly on the GPU by default: half-float axes and byte spherical harmonics at SPZ's precision, so a geometry holds 2,796,202 degree-3 splats instead of 699,050 and a million-splat cloud takes about 92 MB instead of 260; `PointStyle.Precise` keeps full-precision records. Niantic's SPZ samples now open as one slab each.

- Blended points sort on the GPU every frame, globally across geometries to within one of 64 depth slices, with transparent meshes interleaved; the software renderer orders the same way. Slabs of a big cloud and overlapping clouds blend in order.

- `nt3dmesh` decodes PlayCanvas SOG (`.sog` bundles, unbundled `meta.json`, legacy v1) through `nt3d/mesh/sog`, and SuperSplat compressed PLY through `DecodePLY`, into the same Gaussian geometry as PLY and SPZ.

- Water adds touring/sport handling, progressive throttle and steering, jet trim, rider lean, and predictive autopilot control. Debug pages show hull probe immersion, force/velocity arrows, handling telemetry, and landing measurements, with paused single-step inspection.

- `BuoyantHull` supplies world-space buoyancy, water-relative drag, and empirical planing forces/torques to external rigid-body engines. The water demo integrates these at 120 Hz with stern-jet propulsion, steering, and a `p` planing comparison.

- `WaveSurface.WithWake` adds bounded crest/trough impulses with analytic normals, tangents, and velocities shared by mesh and world queries.
- The water craft now deforms its wake and creates landing disturbances; `z` compares displacement independently of foam and spray.

- `NewFlowMap` and material flow phase/strength controls advect normal maps with matching GPU/software shading and continuous dual-phase blending.
- `BuildWaveTiles` creates bounded, independently culled water tiles with matching shared borders and allocation-free geometry updates.
- Water demonstrates terrain-driven shoreline foam, bank-aligned flow, and 10×10 / 30×30 water extents (`v` / `m` comparisons).

- Scene color/depth capture for `Material.Transmission`, normal-driven `Refraction`, and RGB Beer–Lambert `Absorption`, with GPU/software parity and foreground rejection.
- `PointStyle.SoftDistance` fades blended particles against opaque and transmissive surface depth. Water demonstrates refractive shallows and soft spray with `t` / `h` comparisons.

- Water wake ribbons and ballistic spray reuse transparent meshes and soft point particles, with bounded pools, wave-following foam, turn spray, landing bursts, and an `f` comparison control.
- Wireframe hides zero-alpha blended particles, matching dormant particle pools in the other renderers.

- Water driving prototype: throttle, steering, autopilot, crest launches and ballistic landings with fixed-step physics; animated ripple normals and sky reflections with comparison toggles.
- `Material.Reflectivity`: Schlick Fresnel environment reflections in GPU and software, respecting normal maps and environment intensity/background-only settings.
- `NewShaderNormalMap` / `NewShaderNormalMapWithParameters`: procedural linear-data normal targets with mipmaps and matching software fallbacks.
- Shared Gerstner wave surfaces: analytic normals and velocities, world-coordinate surface queries, and a `water` demo with a four-probe float on the same animated surface in every renderer.

----

## v0.3.1

- Update dependencies: `ntpicture` v0.1.1 (no per-pixel allocations in Kitty NRGBA packing, legacy glyph cache kept across views), `ntcanvas` v0.1.1 (no grid reallocation on unchanged resizes), and `go-booba` v0.10.2 for the browser demos (OSC 52 clipboard from wasm, wheel events as SGR mouse buttons, Ctrl+V / Cmd+V paste).

## v0.3.0

- The widget's `PickMsg` carries the click's world-space `Ray`, for scenes that pick their own way (the AABB tree demo casts it through its tree).
- Add `nt3d/aabbtree`, a generic dynamic AABB tree (`Tree[T]`): insert, remove, and update boxed values, and query them by box overlap or ray, independent of the scene and renderers. [AABB tree demo](https://nimbleterminal.github.io/nt3d/aabb/).
- Tangent frames for normal maps: `Geometry.Tangents` carries authored frames (glTF `TANGENT`), scenes generate MikkTSpace-compatible ones at upload (`GenerateTangents`) for normal-mapped meshes without them, and both renderers interpolate, skin, and morph them (`MorphTarget.Tangents`); the per-triangle basis remains the fallback. glTF models without `TANGENT` now shade as they do with it (green up the image). Also fixes the GPU reading independent normal UVs as zeros.
- Read Niantic SPZ Gaussian splats (versions 2 to 4, zstd included) through `nt3d/mesh/spz` or `nt3d/mesh/formats`, about ten times smaller than PLY. Point limits now derive from the 128 MiB WebGPU binding (`MaxPoints`, `MaxGaussians`), and point clouds larger than one geometry split into slabs along their longest axis (`nt3dmesh.PointPieces`).
- Coverage-preserving mipmaps for cutouts: cutout textures get a mip chain whose alpha is rank-matched to full size, so distant fur and leaves stay dense instead of thinning or shimmering, on the GPU and in software. `Material.FullSize` keeps the old full-size sampling; `m` in the [fur demo](https://nimbleterminal.github.io/nt3d/fur/) compares.
- Mipmap shader textures: the GPU renderer regenerates their chain each frame from the picture the shader draws (`ntgpuimage` v0.4.0 render-target mips), and the software renderer mips the fallback image, so distant procedural floors stop shimmering.
- Add `nt3d/clod`, clustered LOD selection: cluster a large item set once, then cull and thin clusters by distance each frame on the CPU or in WebGPU compute. [Point cloud demo](https://nimbleterminal.github.io/nt3d/cloud/).
- Speed up software texture sampling while preserving interpolation results.
- Avoid expensive color conversion for eligible unlit textured pixels, with byte-identical output.

----

## v0.2.0

- Add reusable animation clips, playback and blending, morph targets, and CPU/GPU skinning, with glTF support. [Animation demo](https://nimbleterminal.github.io/nt3d/animation/).
- Add self-contained animation galleries with embedded CC0 [Khronos samples](https://nimbleterminal.github.io/nt3d/animate/) and [Gobkit characters](https://nimbleterminal.github.io/nt3d/characters/).
- Add gradient and image skies with diffuse image-based lighting. [Lights demo](https://nimbleterminal.github.io/nt3d/lights/).
- Add normal-map rendering in GPU and software renderers, including glTF materials. Toggle with `n` in the [lights demo](https://nimbleterminal.github.io/nt3d/lights/).
- Add directional shadow maps and soft drop shadows. [Lights](https://nimbleterminal.github.io/nt3d/lights/) and [forest](https://nimbleterminal.github.io/nt3d/forest/) demos.
- Add world-anchored labels and billboards. [Terrain demo](https://nimbleterminal.github.io/nt3d/terrain/).
- Avoid per-pixel allocations when copying textures.

----

## v0.1.0

- Initial release of the scene engine, WebGPU/software/wireframe renderers, mesh loaders, terminal widget, and web gallery.
