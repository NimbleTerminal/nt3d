---
title: "Volumes"
weight: 49
---

# Volumes

[Try the volume demo](../demos/#volume) with `task volume`: a synthetic scan with an opaque bar through it; `m` switches between a maximum intensity projection and compositing, `t` the transfer function, `[` and `]` the range, `x` cuts it open, and `f` shows another field.

> **Experimental.** `Volume`, `VolumeGrid`, `VolumeSource`, `VolumeStyle`, `VolumeLabels`, `VolumeBudget`, `VolumePick` and what goes with them may change in a later release without the usual before-and-after notice. [What is not here](#what-is-not-here) lists their limits. Clip planes on scene nodes, which cut volumes and meshes together, are not experimental.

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
| `Opacity` | Opacity across the range, apart from color: stops of a value and an opacity. `Transfer` then gives the color alone | `Transfer`'s own alpha |
| `Lighting` | Shading by the field's gradient; see [Lighting](#lighting) | Unlit |
| `Sections` | Up to `MaxVolumeSections` planes the field itself is drawn on; see [Sections](#sections) | No sections |
| `SectionTransfer` | The transfer function of sections whose `Transfer` is set, apart from the volume's | `Transfer` |
| `Box` | An outline of the field's box | No outline |
| `SectionOpacity` | Short for one more section: on the first clip plane, in gray across `Range`, of this opacity | No section |

**Maximum intensity projection** shows, for each pixel, the largest sample on its ray. The maximum is taken of the samples themselves, interpolated, before any mapping; that one value is then mapped through `Range` and `Transfer`, and its opacity is how much of the pixel it covers. With the default transfer function over a black background, that is the familiar gray projection.

**Compositing** accumulates front to back: each sample, mapped through `Range` and `Transfer`, adds its color in proportion to its opacity and hides that share of everything behind it. A ray stops early once less than 1/512 of what is behind could still show.

The style is display state alone. Changing it, moving the camera and moving the node copy and upload no samples; set the node's geometry again with the same `Volume` and the new style.

### Transfer functions

`Transfer` and `Opacity` are plain slices of stops: keep one and give it to as many styles as should share it, edit a copy and set it, or animate its stops. A style reaches the renderers as a table of 256 colors and opacities in the draw's uniform, so editing a transfer function writes a few kilobytes and uploads no samples, on every renderer.

`VolumeStyle.Evaluate(volume, sample)` gives the color and opacity a sample gets, mapped as the renderers map it, for a legend, a preview strip or a readout beside a pick:

```go
for i := range legend {
	sample := lo + (hi-lo)*float32(i)/float32(len(legend)-1)
	legend[i] = style.Evaluate(volume, sample) // color.NRGBA, not premultiplied
}
```

nt3d has no presets: a named window or a color scale for some kind of data is the application's to keep.

### Lighting

`VolumeStyle.Lighting` shades a composited volume by the field's gradient, as if each place were a small piece of the surface the field is level along there. Where the samples change the volume takes light and shows its shape; where they are level there is no surface to light, and it is drawn as it is unlit.

```go
style.Lighting = nt3d.VolumeLighting{
	Ambient: .3, Diffuse: .7, // The share shown whatever the light, and where it faces it.
	Specular: .2,             // A white highlight, as sharp as Shininess (32 unless named).
}
```

| `VolumeLighting` | Meaning | Zero means |
| --- | --- | --- |
| `Ambient`, `Diffuse`, `Specular`, `Shininess` | The strengths of each, and the highlight's sharpness | None, none, none, 32 |
| `Direction` | Toward the light, in the scene's space: the light stays put as the volume turns | The light is at the camera, and turns with it |
| `Edge` | How steep the field must be to be lit in full: the share of `Range` it changes by in a local unit. Shallower places are lit in proportion | A quarter of the range across the smallest spacing |
| `GradientOpacity` | Thins the volume where the field is level, up to 1: at 1 a sample is as opaque as its gradient is steep, so boundaries show and what lies evenly between them does not | Opacity as the transfer function has it |

Lighting is on when `Diffuse`, `Specular` or `GradientOpacity` is not zero, and the zero value costs nothing. The gradient is taken by central differences a sample to either side, one-sided at the field's edge, and carried into local units, so spacing and tilted axes are allowed for: a boundary is as steep and faces the same way however the grid samples it. A node's transform, uneven scale included, turns it with the volume. A surface is lit from either side. `VolumeMIP` and sections are not lit.

Each sample that is not transparent reads six more for its gradient, on demand: lighting costs time and no memory. Transparent samples, which are most of them under a typical transfer function, read none. A gradient texture made ahead of time would cost one read a sample and four times an 8-bit volume's memory; nt3d does not keep one. For a volume that is slow to light, draw it unlit while it moves and lit when it settles: the style is a few numbers.

### Rays

For every pixel the renderers cast one ray: from the eye through the pixel for a perspective camera, along the view from the pixel's point on the near plane for an orthographic one. It runs from the near plane, so a camera inside the volume sees what is ahead of it, to the far plane or the nearest opaque surface in the depth buffer. It is taken into the volume's local coordinates, where the clip planes cut it and its length is measured, and then into grid coordinates, where the field's box bounds it.

Each sample is mixed from the eight around it (trilinear interpolation). Samples are taken at the middles of whole steps, then one shorter step covers what is left, so the steps cover the ray's stretch exactly whatever `Step` is. A step of length *s* absorbs `1-(1-a)^(s/OpacityLength)`, so the picture does not depend on the step: a slab of one value is as opaque at any step, to float32 rounding. A finer step only resolves finer detail, and a projection's maximum can fall short of an isolated bright sample by what the step straddles (at the default half-voxel step, a ray along a grid axis through a lone bright voxel's center finds at least three quarters of it, and a diagonal one about five eighths).

Steps and `OpacityLength` are in the volume's local units. Zooming the camera changes where rays go and nothing else, and scaling the node resizes the volume without making it denser or thinner.

A ray takes at most `MaxVolumeSteps` (2048) samples. A stretch that would need more at the style's step is covered by that many longer steps, and still absorbs what its length says.

## Scattering

`Lighting` shades a volume as if it were made of surfaces, which suits a scan. A cloud, smoke or fog has none: it is bright where light gets in and dark where the rest of it is in the way. `VolumeStyle.Scattering` is that light:

```go
style := nt3d.VolumeStyle{
	Mode:          nt3d.VolumeComposite,
	Transfer:      []nt3d.VolumeStop{{Value: 0, Color: white}},
	Opacity:       []nt3d.VolumeOpacityStop{{Value: 0, Opacity: 0}, {Value: 1, Opacity: .9}},
	OpacityLength: .06, // How dense it is: here, 60 m of the thickest hides nine tenths.
	Scattering: nt3d.VolumeScattering{
		Direction: toSun, Color: sunlight, Intensity: 2,
		Sky: skyBlue, SkyIntensity: .4, Ground: grass, GroundIntensity: .1,
		Forward: .75,
	},
}
```

| `VolumeScattering` | Meaning | Zero means |
| --- | --- | --- |
| `Direction`, `Color`, `Intensity` | Toward the light, in the scene's space; its color; and its strength, as a `Light`'s: a white sample in full light, scattering evenly, is as bright as `Intensity` | No such light; a zero `Color`, white |
| `Sky`, `SkyIntensity` | The light from above, from all over the sky alike | None; white |
| `Ground`, `GroundIntensity` | The light from below | None; white |
| `Forward` | How strongly light goes on the way it came, up to .95. Water droplets do so at about .8: it is what makes a cloud's rim blaze when the sun is behind it | Light scatters evenly |

Each sample sends on its color in the transfer function times the light that reaches it, so a cloud is white and soot dark. How much light reaches each place, through all of the volume that lies between, is worked out on the CPU, on a grid of at most `MaxVolumeLightCells` (96) a side, when the light's direction, the volume's density or the way its node is turned changes: about 1 ms on a desktop CPU, or 11 in a browser, when only the light moves, with an upload of at most 2 MB, and 20 ms when the density does, for a volume of nine million samples, with 9 MB. Turning the camera, and changing the lights' colors and strengths, costs nothing more than a style edit. Each sample that shows then costs one more texture read. The grid also knows how far each place is from anything that shows, and rays leap that far through clear air instead of stepping, with no change to the picture: a cloud that fills a twentieth of its box draws about three times as fast.

Light that scatters more than once, which is most of what leaves a thick cloud, is approximated by a few terms that each reach deeper than the last and favor a direction less. The whole volume shades itself, whatever `Clip` leaves of it. It is not shaded by other geometry and does not shade it. Its samples must be held: a volume from a `VolumeSource` cannot scatter light, and asking is `ErrVolume`. On a frame that works in linear light, set an exposure and a tone map (`PostProcess`): sunlit cloud is much brighter than the sky around it.

`task sky` draws a [cumulus](../demos/#sky) with it.

## A field that changes

A volume's samples are fixed. A field that changes, such as a simulation's steps or a heart through its beat, is a volume for each moment, and `VolumeNext` with `VolumeStyle.Blend` draws what lies between two of them:

```go
// t is the time, in steps of the simulation.
step := int(t)
err := scene.SetNodeGeometry(id, nt3d.Geometry{
	Volume: steps[step], VolumeNext: steps[step+1],
	VolumeStyle: nt3d.VolumeStyle{Blend: float32(t) - float32(step)},
})
```

Every sample is the mean of the two volumes', by `Blend`, before the transfer function is applied, in both renderers and to `PickVolume`. What that looks like depends on what the samples are. Between two densities, one fades into the other. Between two distances from a surface, below zero outside it and above inside, the surface moves: that is how the sky demo's cloud swells. Something that travels farther than its own size from one moment to the next fades out and in either way, so moments should be closer together than that.

Both volumes are of one size, format and place. They must be held whole: one from a `VolumeSource`, or too large for the device's textures or the volume budget, is `ErrVolume`. Each is uploaded once, the next one from when a geometry has it, even at a `Blend` of 0; changing `Blend` uploads nothing. A sample that shows costs twice the texture reads while `Blend` is above 0.

With [`Scattering`](#scattering), a new moment also needs its light, which takes tens of milliseconds. `Volume.PrepareLight` works it out on a goroutine of yours beforehand, for the style and the node's world transform you will draw it with. In a browser, where Go has one thread, it rests every few milliseconds so that frames go on.

## With other geometry

- **Opaque surfaces** stop rays. A mesh in front of a volume hides it, one behind shows through all of it, and one inside shows through just the part in front of it. Cutout and transmissive surfaces count as opaque here. A volume writes no depth.
- **Order.** A volume draws with the blended work, after everything opaque, in the depth order of its bounds' center among transparent meshes and blended points. A transparent mesh wholly in front of the volume or wholly behind it therefore blends correctly; one inside or crossing the volume is drawn wholly before or after it, not interleaved with it. With `Frame.OIT`, transparent meshes are composited first and every volume draws over them.
- **Several volumes** are each marched alone and laid over one another whole; see [Several volumes](#several-volumes).
- **Picking.** `Scene.Pick` and GPU picks pass through a volume to what is behind it. `Frame.PickVolume` picks the volume itself; see [Picking a volume](#picking-a-volume).
- **The scene's lighting, fog and shadows** do not touch a volume: it emits and absorbs, and is shaded only by its own [`Lighting`](#lighting). Its bounds count where bounds do, in shadow fitting as in culling. Bloom, exposure and tone mapping apply to it as to the rest of the picture.
- **Background.** Over an opaque background, what a volume does not cover shows the background. A `GPUSession` composing over a target it keeps (`GPUTarget.Load` with a transparent `Background`) shows the host's picture through it by the same coverage. The software renderer's picture is always opaque.
- **Wireframe** draws the twelve edges of the field's box, where the node puts it.

## Several volumes

A scene shows as many volumes as it has nodes for, each with its own grid and spacing, its own place and orientation through its node's transform, its own range, transfer function, opacity and visibility. What is guaranteed of them together:

- **Each is marched alone**, and they are laid over one another whole: the one whose bounds' center is nearer the camera over the other and, of two in the same place, the one drawn later (`SetNodeDrawOrder`, else the order they were added) over the earlier.
- **Their samples are not mixed along a ray.** Where two overlap in depth the nearer one's picture covers the farther's by its coverage, as if it lay wholly in front. Two aligned fields are therefore layered, not fused sample by sample.
- **One plane cuts them all.** Volumes under a node with `SetNodeClip` are cut by that node's planes, each in its own coordinates as the node's transform has them, with the meshes under it.
- **Sections on one plane blend.** A section is flat, so two volumes' sections on the same plane are at the same depth, and the later one's `Opacity` and `Color` lay it over the earlier: one field over another on a shared cutting plane, such as a colored map over a gray scan.
- **Registration is not nt3d's.** It takes each volume's transform as it is given.

```go
study, _ := scene.Add(nt3d.Root, "study")
_ = scene.SetNodeClip(study, []nt3d.ClipPlane{plane})           // Cuts both.
_ = scene.Reparent(scan, study)                                 // Gray section, opaque.
_ = scene.Reparent(overlay, study)                              // Drawn later: its section over the scan's,
_ = scene.SetTransform(overlay, registration)                   // by its Opacity, in its transfer function's colors.
```

## While it moves

A volume's cost is its rays' samples, and both are the style's to trade while something moves:

- **`Step`** is the distance between samples. Twice the default halves the samples; opacity is corrected for the step, so the picture keeps its density and loses only fine detail.
- **`Lighting`** costs six more reads of each sample that is not transparent. Draw unlit while moving.
- **The frame's size** is the number of rays. A frame of half the width and height costs a quarter.
- **`VolumeBudget.FrameBytes`** bounds what a frame uploads of a volume in bricks, so a camera move never waits on data: the frame draws what it has and `VolumeResidency` says what is still to come.

Set the draft style while the pointer is down and the full one when it lifts: a style is a few numbers and uploads nothing. A source's reads that a moved camera has not wanted for several frames are canceled, and early rays end as soon as what is behind could no longer show.

## On the GPU

A volume is one 3D texture, uploaded when a frame first shows it (or ahead of time by `GPUSession.Upload` or `Warm`) and kept while a scene shows the volume, hidden or out of view included. It is released when the scene shows another or none, and for a frame built by hand, by the first frame without it. Nodes and views of a device that show one volume share one texture. `GPUSession.UploadStats` counts the upload as a texture of `Volume.Bytes` bytes, and `UploadRemaining` counts it until it is made.

| Samples | Texture | Read by |
| --- | --- | --- |
| `uint8` | `r8unorm` | The sampler, which filters it: one read a sample |
| `int16`, `uint16` | `r16uint`, holding the samples' bits | Eight reads a sample, mixed in the shader |
| `float32` | `r32float`, as a texture that is not filtered | Eight reads a sample, mixed in the shader |

All three are core WebGPU and keep every value. The 16-bit formats a sampler could filter are not to be had everywhere: `r16unorm` and `r16snorm` need a device feature, `r32float` is filterable only with another and doubles the memory, and `r16float` keeps whole numbers only to 2048.

A device holds 3D textures up to its `maxTextureDimension3D` a side, 2048 where WebGPU's default limits apply. A volume past the device's limit, or past the session's budget, is drawn in bricks instead.

The shader is a module of its own (`wgsl/volume.wgsl`), compiled when a frame first draws a volume, once for each kind of texture it meets. Each ray reads the scene's depth from the snapshot the scene pass takes after its opaque work, which costs a frame with a volume two short extra passes.

## In bricks

A volume is drawn whole where it can be. It is drawn in bricks when a side is longer than the device's 3D textures, when its samples are more than the session's volume budget, and always when a `VolumeSource` supplies its samples. The picture is the same: one draw marches every ray through all the bricks, so a maximum is the maximum across them and compositing runs front to back across their boundaries as it does within one. Nothing is composited by the application.

A brick spans 32 cells a side and holds 33 samples, the last of them its neighbors' first, so a position in a brick is mixed from that brick alone and neighbors agree exactly where they meet. The device holds an atlas, a 3D texture of brick-sized slots in the volume's own format, and a page table, a small texture with a texel for each brick saying which slot holds it. A brick the atlas does not hold adds nothing to a ray.

```go
session.SetVolumeBudget(nt3d.VolumeBudget{
	Bytes:      256 << 20, // The texture memory one volume may take.
	FrameBytes: 8 << 20,   // How much of its bricks one frame uploads.
})
```

Each frame works out which bricks it can show: those inside the view and the clip planes whose samples the style does not leave transparent throughout, and those a section cuts. A lit volume wants the bricks beside those it shows as well, since light is taken from the samples to either side. It uploads the ones it lacks nearest the eye first, as far as `FrameBytes` goes, and draws with what it has, so a large volume arrives over several frames and none of them stalls. Bricks stay when the camera, the clip planes or the style change. When the atlas is full, a brick no frame wants any longer gives up its slot, the one wanted longest ago first. When every slot holds a brick the frame wants, the nearest keep theirs and the rest are missing.

A missing brick is not blank. Beside the atlas the device keeps a coarse copy of the volume: one sample for every 2, 4 or 8 each way, each the mean of the samples it stands for, in a texture that takes at most an eighth of the budget. Where the atlas does not hold a brick, because the budget has no room for it or because it has not been uploaded yet, the shader reads the coarse copy instead, so the picture is blurred there, and whole. A budget smaller than what a view shows draws the near part of it in full and the far part coarse; a volume arriving over several frames sharpens as it arrives; and a brick that loses its slot falls back to its coarse copy. The coarse copy is filled from each brick's samples when they are first read, so a brick nothing has read has none. A volume more than about sixty times its budget has no coarse copy, and its missing bricks are blank.

`GPUSession.VolumeResidency` says where a volume stands, for a HUD and to know whether a picture is complete:

```go
if r, ok := session.VolumeResidency(volume); ok && !r.Complete() {
	// r.Wanted bricks in view, r.Resident of them drawn in full, r.Pending
	// still to load, r.Missing without room, r.Coarse of those two drawn
	// from the coarse copy; r.Bytes of r.BudgetBytes used.
	requestAnotherFrame()
}
```

`Complete` says every wanted brick was drawn in full, and `Covered` that every one was drawn in full or coarse: a picture that is covered and not complete is whole, and blurred somewhere. While bricks are pending, draw again; where they are missing, the budget is what it is, and the picture is the best it allows.

`GPUSession.Warm`, `RenderToImage`, and the renderers that return pictures load everything the frame wants before they return, as `GPUSession.Upload` does when it is given no budget. An `Upload` with a budget of bytes keeps about within it, the coarse copy and the labels included, reads no more than about as much of a source for all the frame's draws together, and says what is left for the next call. A call that waits on a source holds up the other views of its device that draw volumes until it returns: where the source is slow, stage with small budgets, or let `Render` load in the background.

### Samples from a source

A `VolumeSource` supplies samples a box at a time, for a volume too large to hold or too slow to read at once:

```go
type VolumeSource interface {
	ReadVolume(ctx context.Context, start, size [3]int, dst VolumeSamples) error
}

volume, err := nt3d.NewVolume(nt3d.VolumeGrid{
	Size:   [3]int{2048, 2048, 1200},
	Source: file, Format: nt3d.VolumeUint16,
	Range:  [2]float32{0, 4095}, // Nothing has read the samples: say what they span.
	Spacing: nt3dmath.Vec3{X: .5, Y: .5, Z: 1},
})
```

Each side may be up to `MaxVolumeSourceDimension`, 4096, and `MaxVolumeBytes` does not apply. Reads are whole bricks: a box from a multiple of 32, 33 samples a side or fewer at the grid's far edges. Up to four run at once, on goroutines of their own, so a session's frames never wait on the source, and no more than 64 are asked for at a time, the nearest bricks first. A read's context ends when a session's last several frames have not wanted the brick, as when the camera has moved on, and when the volume leaves the scene or the session closes; an error it returns after that is not reported. A read that fails is counted in `VolumeResidency.Failed`, kept in `Err`, tried again by the next call that waits, and returned by it.

The volume keeps what it has read, most recently used first, up to `VolumeGrid.CacheBytes` (256 MiB unless named). The software renderer, `Volume.At` and `Volume.Sample` read through the same cache and wait for what they need, so CPU sampling works whatever the GPU holds.

## Sections

A `VolumeSection` draws the field on a plane through the volume: a flat picture of the samples the plane passes through, at the plane's own depth. The volume in front of it is composited over it and the volume behind shows through whatever it leaves, so it sits in the volume as a sheet of glass would. Opaque geometry hides it as it hides the volume.

```go
plane := nt3d.VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 42}
style := nt3d.VolumeStyle{
	Mode:     nt3d.VolumeComposite,
	Transfer: haze,
	Clip:     []nt3d.VolumeClip{plane}, // Cut away what is in front of the plane...
	Sections: []nt3d.VolumeSection{{   // ...and show the cut face.
		Plane:   plane,
		Outline: nt3d.VolumeOutline{Color: color.RGBA{0, 224, 255, 255}},
	}},
}
```

A section does not cut the volume: `Clip` does. A section on a clip plane's own plane shows the cut face; one without a clip plane has the volume on both sides of it.

| `VolumeSection` | Meaning | Zero means |
| --- | --- | --- |
| `Plane` | Where it lies, as a `VolumeClip`: fixed in the volume, or `Facing` the camera | |
| `Opacity` | How much of what is behind it it hides | 1, opaque |
| `Color` | A tint | White |
| `Transfer` | Color it by the style's transfer function, ignoring the function's opacity | Gray |
| `Range` | A window of its own: the scalar range it spans, which may be inverted | The style's `Range` |
| `Thickness`, `Slab` | A slab this thick, in local units along the plane's normal, shown by the mean (`VolumeSlabMean`), largest (`VolumeSlabMax`) or smallest (`VolumeSlabMin`) of the samples along each ray across it | The samples on the plane |
| `Outline` | A line where the plane, and a slab's far face, cut the field's box | No outline |
| `Hollow` | Draw only the outline | Draw the section |

Gray is display gray: a sample half way up the window is a half-gray pixel, whether the frame works in linear light or not.

A section divides a **maximum intensity projection**, which has no depth of its own, in two: the largest sample in front of the section is drawn over it, and the largest behind shows through what the two leave. Several sections cross each other correctly, each at its depth.

A slab's samples are taken along each ray, at the style's `Step` and at most 32 of them, between the plane and its far face. Seen square on, that is a projection through `Thickness` of the field; `VolumeSlabMax` is the thin-slab maximum intensity projection. To draw nothing but the slab, add clip planes on both of its faces.

### Planes that face the camera

A `VolumeClip` whose `Facing` is set turns with the camera instead of staying with the volume. It is square to the view, and its `Offset` is how far beyond the center of the volume's bounds it lies along the view, in local units; `Normal` is not read. It serves as a clip plane, a section's plane, or both, and a mouse wheel that changes `Offset` walks it through the volume.

To lock such a plane in place, so that orbiting then looks at it from the side, resolve it against the frame it was last drawn in:

```go
toward, _ := frame.VolumeView(node) // The view direction in the node's local coordinates.
fixed := facing.Resolve(volume.Bounds(), toward)
```

### Outlines

A `VolumeOutline` is a line the volume's own pass draws: `VolumeSection.Outline` where a section's plane cuts the field's box, the whole box whatever the clip planes leave of the volume, and `VolumeStyle.Box` along the box's twelve edges. It has a `Color`, whose alpha is its opacity, a `Width` in pixels (1.5 unless named) and a soft edge a pixel wide. A plane seen edge-on is outlined as one line. It is hidden where an opaque surface is nearer than the line itself, unless it is `Through`. It is drawn over the volume, and is no denser at its corners.

`Volume.Section` gives the same polygon as points in local coordinates, to anchor a label or build geometry of your own, and `nt3dmath.BoxSection` cuts any box, turned and stretched by a matrix, by any plane.

## Marks

A crosshair where a pick landed, the outline of a region, a ruler between two points: marks are line segments in the data's own coordinates, so they stay with the data as the node moves. These build them, two vertices a segment as `Geometry.Lines` holds them:

| | |
| --- | --- |
| `CrosshairLines(center, half, color)` | Three segments through a point, one along each axis |
| `PolylineLines(points, closed, color)` | Each point to the next |
| `BoxLines(lower, upper, matrix, color)` | The twelve edges of a box, turned and stretched by a matrix |
| `RectangleLines(center, u, v, color)` | The four edges of a rectangle turned any way |
| `CircleLines(center, normal, radius, segments, color)` | A circle square to a normal |
| `RulerLines(a, b, side, every, tick, color)` | A segment with a tick at every division, and its length |
| `SectionContour`, `Volume.Section` | Where a plane cuts a mesh, or a volume's box |

Drawn as `Geometry.Lines` on a node of their own they are lines like any others, in any scene: `LineWidth` pixels wide, and hidden by what is in front of them unless the node is [on top](../scenes/#on-top). Given to a volume they are drawn by the volume's own pass, as its outlines are: antialiased, and through surfaces in front of them if asked.

```go
hit, _ := frame.PickVolume(x, y, nt3d.VolumePick{Find: nt3d.VolumeFindOpacity})
cross := nt3d.CrosshairLines(hit.Local, 8, color.RGBA{255, 220, 0, 255})
style.Lines = nt3d.VolumeLines(cross, 2, true) // 2 pixels wide, showing through.
```

`VolumeStyle.Lines` holds up to `MaxVolumeLines` (32) `VolumeLine`s. A line whose ends are one point is a round dot of its width, for a marker. Lines that follow one another alike are laid as one, so a translucent polyline is no denser at its joints. The volume's clip planes do not cut them.

Text, and what a mark means, is the application's. `Frame.Project(position)` and `Frame.ProjectLocal(node, local)` say where a point is on the screen, in pixels with its depth and whether it is in view, to put a label or a control beside it:

```go
if x, y, _, visible := frame.ProjectLocal(node, hit.Local); visible {
	hud.Label(x+6, y-6, fmt.Sprintf("%.0f", hit.Value))
}
```

## Labels

A `VolumeLabels` is a field of labels on a volume's grid: one small integer a sample, in the grid's own order, saying what the sample belongs to, with 0 for nothing. Give it to the geometry beside the volume, and say in the style how each label is drawn:

```go
labels, err := nt3d.NewVolumeLabels(volume.Size(), segmentation) // []uint8, copied
geometry := nt3d.Geometry{
	Volume:       volume,
	VolumeLabels: labels,
	VolumeStyle: nt3d.VolumeStyle{
		Mode:     nt3d.VolumeComposite,
		Sections: []nt3d.VolumeSection{{Plane: cut}},
		Labels: []nt3d.VolumeLabel{
			{},                                           // Label 0 is no label.
			{Color: color.RGBA{255, 110, 40, 90}},        // 1: filled on sections, a third strong.
			{Color: color.RGBA{60, 220, 255, 255}, Outline: true}, // 2: its edge alone.
			{Color: color.RGBA{255, 220, 0, 255}, Solid: .2},      // 3: on sections, and in the volume.
		},
	},
}
```

| `VolumeLabel` | Meaning |
| --- | --- |
| `Color` | The label's color; its alpha is how strongly the label marks the sections it lies on, laid over the section's own picture. A zero alpha leaves sections unmarked |
| `Outline` | Mark only the label's edge on sections: its samples that have a neighbor of another label |
| `Solid` | Draw the label in the composited volume itself, as a haze of its color this opaque over one `OpacityLength`, in front of the field there. `VolumeMIP` does not draw it |
| `Hidden` | Draw nothing of it |

Labels are categories, so they are never mixed: a place has the label of its nearest sample, on every renderer. There are 255 of them besides 0, any number shown at once, each on or off by its style alone. Labels are cut as the volume is: on sections they are where the section is, and in the volume where the clip planes leave it.

`labels.Update(start, size, box)` replaces a box of labels, as a brush does. A GPU renderer keeps the labels in a texture of their own and uploads the box that changed, and no more; the volume's samples are not touched. Labels are a texture the size of the whole grid, a byte a sample, so a labeled volume must fit a 3D texture on the device even where its samples are drawn in bricks.

`VolumeHit.Label` is the label where a pick lands, and `VolumeFindLabel` finds the first labeled place on a ray.

For a label as a surface, lit and shadowed like any mesh, package `nimbleterminal.dev/nt3d/mask` cuts one out of the labels by marching cubes: `mask.SurfaceGridWith(size, volume.GridToLocal(), labels.Labels(), label, color, mask.Options{Smooth: 3})`. `Options.Simplify` thins it, and `Options.Lo` and `Hi` make it in pieces, so that after a brush stroke only the pieces `mask.Pieces` names are made again. Put the surfaces under a node with the volume and clip that node, and they are cut together; `SectionCap` closes a surface where the plane cuts it.

## Picking a volume

`Frame.PickVolume` looks along the ray through a pixel for something in the volumes the frame draws, and says where it is every way an application wants it:

```go
hit, ok := frame.PickVolume(x, y, nt3d.VolumePick{Find: nt3d.VolumeFindOpacity, Threshold: .3})
if ok {
	// hit.Position in the frame's space, hit.Local in the volume's local
	// coordinates, hit.Grid in samples; hit.Index the nearest sample and
	// hit.Value what it stores; hit.Sample the field at the place itself;
	// hit.Distance along the ray, hit.Depth to compare with a mesh's Hit.Depth.
}
```

| `VolumePick.Find` | Finds |
| --- | --- |
| `VolumeFindEntry`, the zero value | Where the ray enters the volume as it is drawn |
| `VolumeFindExit` | Where it leaves |
| `VolumeFindOpacity` | The first place where the samples in front have together hidden `Threshold` (a half unless named) of what is behind: the surface of what looks solid. Opacity is accumulated as `VolumeComposite` accumulates it, by the style's range, transfer function, opacity length and step, whatever the style's mode |
| `VolumeFindMaximum`, `VolumeFindMinimum` | The largest or smallest sample on the ray: what a maximum intensity projection shows |
| `VolumeFindSection` | Where the ray meets the plane of `Sections[Section]` |
| `VolumeFindLabel` | The first place with a label in the geometry's `VolumeLabels`: `Label`, or any the style does not hide |

The ray is the pixel's ray as the picture has it: cut by the camera's near plane, the node's transform, the grid's spacing and axes, the style's clip planes and the node's, and the field's box. `Depth` stops it at a depth of the frame, so that what an opaque surface hides is not picked: pick the meshes first and pass `Hit.Depth`. `Node` picks one node's volume; otherwise the nearest hit among the frame's volumes is returned. `hit.Opacity` is how much the volume in front of the place hides of it.

Samples are read on the CPU, as `Volume.Sample` reads them, whatever a GPU holds. A volume with a `VolumeSource` reads the bricks the ray passes through and waits for them.

`Frame.VolumeRay(node, x, y)` gives the ray itself, in the volume's local coordinates with a local unit to each unit along it, and the distances at which it enters and leaves, for an application that wants to walk it its own way.

## Reading the field

`Volume.Sample` reads the field at grid coordinates exactly as the renderers do, and reports whether the point is in the field at all:

```go
toGrid := volume.LocalToGrid()
value, ok := volume.Sample(toGrid.Point(localPoint))
```

A reformatted stack, a profile along a line or a statistic over a region is the field read this way. To see the field on a plane, draw a [section](#sections).

## What is not here

Bricks have two levels of detail, their own and one coarse copy of the whole volume: there is no pyramid of levels between, chosen by distance. Rays step through the bricks they do not draw, a read of the page table each, rather than leaping them. Overlapping volumes, and transparent meshes inside a volume, are layered whole and not mixed sample by sample. Labels are bytes, and a labeled volume's labels must fit one 3D texture. Gradients are computed as they are needed, not kept. Scattered light stops at the volume: it neither shades other geometry nor is shaded by it, and a `Volume` never changes, so a cloud that drifts or churns is a new one each time. There are no isosurfaces of a field, only surfaces of labels (`nt3d/mask`). A sample is drawn in 32-bit floats: a `float32` field, or a `Range` narrower than about one part in ten million of the values it lies among, is as fine as that. Timings are from a desktop GPU and an NVIDIA GB10; phones, integrated GPUs and Safari have not been measured. `ROADMAP.md` lists what is open.
