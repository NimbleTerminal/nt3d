---
title: "Volumes"
weight: 49
---

# Volumes

[Try the volume demo](../demos/#volume) with `task volume`: a synthetic scan with an opaque bar through it; `m` switches between a maximum intensity projection and compositing, `t` the transfer function, `[` and `]` the range, `x` cuts it open, and `f` shows another field.

> **Experimental.** `VolumeGrid`, `VolumeStyle` and the rest of the volume API may change in a later release without the usual before-and-after notice, until an application has been built on them.

A `Volume` is a dense 3D scalar field: a box of samples on a regular grid, such as a CT or MR scan, a simulation's density, or a measured field. A geometry shows one, and the software and GPU renderers draw it by marching a ray through it for every pixel. Nothing about it is medical: the engine knows samples, spacing and a transfer function, and leaves file formats, units, orientation conventions and windowing presets to the application.

```go
volume, err := nt3d.NewVolume(nt3d.VolumeGrid{
    Size:    [3]int{512, 512, 180},
    Int16:   samples,                               // As stored: no conversion to display bytes.
    Spacing: nt3dmath.Vec3{X: .7, Y: .7, Z: 2.5},   // Between sample centers, in local units.
})
id, err := scene.SetGeometry("scan", nt3d.Geometry{Volume: volume})
```

That draws a maximum intensity projection in white. `VolumeStyle` says otherwise:

```go
style := nt3d.VolumeStyle{
    Mode:  nt3d.VolumeComposite,
    Range: [2]float32{-200, 1200}, // In the samples' own units.
    Transfer: []nt3d.VolumeStop{
        {Value: 0, Color: color.RGBA{}},
        {Value: .3, Color: color.RGBA{R: 200, G: 90, B: 60, A: 40}},
        {Value: 1, Color: color.RGBA{R: 255, G: 250, B: 240, A: 255}},
    },
}
err = scene.SetNodeGeometry(id, nt3d.Geometry{Volume: volume, VolumeStyle: style})
```

## The samples and where they lie

A `Volume` never changes once `NewVolume` has made it. It keeps the grid's sample slice rather than copying it, so do not alter the samples afterward; to show other samples, make another volume. Scenes, frames and renderers share it by pointer, so a frame snapshot costs a pointer and an old snapshot stays valid.

- **Samples** are `uint8`, `int16`, `uint16` or `float32`, in exactly one of `VolumeGrid.Uint8`, `Int16`, `Uint16` and `Float32`. Floats must be finite. They are kept, interpolated and uploaded in that type. A scan's rescale slope and intercept stay the application's: give `VolumeStyle.Range` in stored values.
- **Order.** Sample (i, j, k) is at index `i + Size[0]·(j + Size[1]·k)`: i runs fastest, then j, then k.
- **Voxel centers.** A sample is a point at its integer grid coordinates, the center of its voxel. The field reaches half a voxel beyond the outermost samples, from -0.5 to `Size`-0.5 on each axis; within that outer half voxel the outermost samples continue unchanged, and beyond it there is nothing.
- **Placement.** `Origin`, `Axes` and `Spacing` take grid coordinates to the geometry's local coordinates: sample (i, j, k) is at `Origin + i·Spacing.X·Axes[0] + j·Spacing.Y·Axes[1] + k·Spacing.Z·Axes[2]`. `Axes` are unit directions, independent but not necessarily perpendicular or right-handed, so a tilted or mirrored acquisition is described as it is; all zero means X, Y and Z. `Spacing` all zero means 1.
- **Spacing is applied once**, there. The node's transform then places the local coordinates in the world as it does any geometry's, and should not repeat the spacing as a scale. `Volume.GridToLocal` is the whole placement as one matrix and `LocalToGrid` its inverse.

`NewVolume` returns `ErrVolume` for a grid that cannot mean anything: a size outside 1..`MaxVolumeDimension` (2048), more than `MaxVolumeBytes` (1 GiB) of samples, a sample count that is not the product of the sizes (the product is checked before anything is read, and cannot overflow), no sample slice or more than one, a float sample that is not finite, spacing that is not positive and finite, axes that are not independent unit directions, or corners that are not finite.

`Volume.Bounds` is the local box holding the whole field. It is the geometry's bounds: a volume counts in `Scene.Bounds` and `Camera.Fit`, and is culled when it leaves the view.

A geometry with a `Volume` holds nothing else. Put the mesh that goes with it on another node.

## How it is drawn

| `VolumeStyle` | Meaning | Zero means |
| --- | --- | --- |
| `Mode` | `VolumeMIP` or `VolumeComposite` | `VolumeMIP` |
| `Range` | The sample values the transfer function spans, low then high; samples beyond either end hold that end. The low end may be the larger, which inverts the mapping. | The volume's smallest and largest sample |
| `Transfer` | Color and opacity across the range: stops at 0..1, mixed linearly between neighbors (in linear light on a linear frame), the first and last holding outside them. Two stops at one value make a step. | White, as opaque as the mapped value |
| `OpacityLength` | The length of ray, in local units, over which a sample of opacity *a* absorbs *a* | The smallest spacing: opacity per voxel |
| `Step` | The distance between a ray's samples, in local units | Half the smallest spacing |
| `Clip` | Up to `MaxVolumeClips` planes, in local coordinates; only where `Normal·p ≥ Offset` is the volume drawn | No planes |
| `SectionOpacity` | Grayscale opacity from 0 to 1 at the first clip plane | No section |

To show a cross-section, set `SectionOpacity` to 0.8 and use `VolumeComposite` with a translucent transfer function. The renderer interpolates the scalar at the plane and maps it through `Range` to grayscale. The transfer function controls the surrounding volume independently. Orbiting behind the plane puts the retained volume in front of the section.

For a maximum intensity projection through a slab, leave `SectionOpacity` at zero and set `Mode` to `VolumeMIP`. Use a unit normal **n** and offset **d** on the first plane. Give the second plane normal **−n** and offset **−(d + thickness)** in local units.

**Maximum intensity projection** shows, for each pixel, the largest sample on its ray. The maximum is taken of the samples themselves, interpolated, before any mapping; that one value is then mapped through `Range` and `Transfer`, and its opacity is how much of the pixel it covers. With the default transfer function over a black background, that is the familiar gray projection.

**Compositing** accumulates front to back: each sample, mapped through `Range` and `Transfer`, adds its color in proportion to its opacity and hides that share of everything behind it. A ray stops early once less than 1/512 of what is behind could still show.

The style is display state alone. Changing it, moving the camera and moving the node copy and upload no samples; set the node's geometry again with the same `Volume` and the new style.

### Rays

For every pixel the renderers cast one ray: from the eye through the pixel for a perspective camera, along the view from the pixel's point on the near plane for an orthographic one. It runs from the near plane, so a camera inside the volume sees what is ahead of it, to the far plane or the nearest opaque surface in the depth buffer. It is taken into the volume's local coordinates, where the clip planes cut it and its length is measured, and then into grid coordinates, where the field's box bounds it.

Each sample is mixed from the eight around it (trilinear interpolation). Samples are taken at the middles of whole steps, then one shorter step covers what is left, so the steps cover the ray's stretch exactly whatever `Step` is. A step of length *s* absorbs `1-(1-a)^(s/OpacityLength)`, so the picture does not depend on the step: a slab of one value is as opaque at any step, to float32 rounding. A finer step only resolves finer detail, and a projection's maximum can fall short of an isolated bright sample by what the step straddles (at the default half-voxel step, a ray along a grid axis through a lone bright voxel's center finds at least three quarters of it, and a diagonal one about five eighths).

Steps and `OpacityLength` are in the volume's local units. Zooming the camera changes where rays go and nothing else, and scaling the node resizes the volume without making it denser or thinner.

A ray takes at most `MaxVolumeSteps` (2048) samples. A stretch that would need more at the style's step is covered by that many longer steps, and still absorbs what its length says.

## With other geometry

- **Opaque surfaces** stop rays. A mesh in front of a volume hides it, one behind shows through all of it, and one inside shows through just the part in front of it. Cutout and transmissive surfaces count as opaque here. A volume writes no depth.
- **Order.** A volume draws with the blended work, after everything opaque, in the depth order of its bounds' center among transparent meshes and blended points. A transparent mesh wholly in front of the volume or wholly behind it therefore blends correctly; one inside or crossing the volume is drawn wholly before or after it, not interleaved with it. With `Frame.OIT`, transparent meshes are composited first and every volume draws over them.
- **Several volumes** are each marched alone and composited in that order. Where two overlap, the one whose center is nearer is drawn over the other; their samples are not mixed along the ray.
- **Picking.** `Scene.Pick` and GPU picks pass through a volume to what is behind it. `Volume.Sample` reads the field at a point of your choosing.
- **Lighting, fog and shadows** do not touch a volume: it emits and absorbs, and is not shaded. Its bounds count where bounds do, in shadow fitting as in culling. Bloom, exposure and tone mapping apply to it as to the rest of the picture.
- **Background.** Over an opaque background, what a volume does not cover shows the background. A `GPUSession` composing over a target it keeps (`GPUTarget.Load` with a transparent `Background`) shows the host's picture through it by the same coverage. The software renderer's picture is always opaque.
- **Wireframe** draws the twelve edges of the field's box, where the node puts it.

## On the GPU

A volume is one 3D texture, uploaded when a frame first shows it (or ahead of time by `GPUSession.Upload` or `Warm`) and kept while a scene shows the volume, hidden or out of view included. It is released when the scene shows another or none, and for a frame built by hand, by the first frame without it. Nodes and views of a device that show one volume share one texture. `GPUSession.UploadStats` counts the upload as a texture of `Volume.Bytes` bytes, and `UploadRemaining` counts it until it is made.

| Samples | Texture | Read by |
| --- | --- | --- |
| `uint8` | `r8unorm` | The sampler, which filters it: one read a sample |
| `int16`, `uint16` | `r16uint`, holding the samples' bits | Eight reads a sample, mixed in the shader |
| `float32` | `r32float`, as a texture that is not filtered | Eight reads a sample, mixed in the shader |

All three are core WebGPU and keep every value. The 16-bit formats a sampler could filter are not to be had everywhere: `r16unorm` and `r16snorm` need a device feature, `r32float` is filterable only with another and doubles the memory, and `r16float` keeps whole numbers only to 2048.

A device holds 3D textures up to its `maxTextureDimension3D` a side, 2048 where WebGPU's default limits apply. A volume past the device's limit is `ErrVolume` when the frame is encoded or uploaded; the software renderer draws it all the same, so an application can fall back.

The shader is a module of its own (`wgsl/volume.wgsl`), compiled when a frame first draws a volume, once for each kind of texture it meets. Each ray reads the scene's depth from the snapshot the scene pass takes after its opaque work, which costs a frame with a volume two short extra passes.

## Slices

`Volume.Sample` reads the field at grid coordinates exactly as the renderers do, and reports whether the point is in the field at all:

```go
toGrid := volume.LocalToGrid()
value, ok := volume.Sample(toGrid.Point(localPoint))
```

A slice on any plane, or a reformatted stack, is the plane's points read this way; an application that wants one as a picture fills a texture from it and shows it on a quad, which sits in the scene with the volume like any other surface.

## What is not here

Volumes are whole, dense grids. There is no bricking or streaming of grids larger than a texture, no skipping of empty space, no gradient lighting or isosurfaces, no sample-by-sample mixing of overlapping volumes or of transparent meshes inside one, and no picking of what a ray meets inside. `ROADMAP.md` lists them.
