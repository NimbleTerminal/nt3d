---
title: "Host GPU data"
weight: 75
---

# Host GPU data

A [`GPUSession`](../rendering/#host-owned-gpu-targets-gpusession) draws on a device its host owns, so it can draw what the host's own shaders make, with no copy through the CPU: a texture the host computes or draws, sampled in place.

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

## Lifetimes

A session encodes at most one frame per submitted command buffer: the host submits the encoder a frame was recorded into before it calls `Encode` (or `Render`) on that session again. Use one session per viewport, as a picture-in-picture inset does with `NewView`, to draw several frames into one encoder.

Each `Encode` releases the cached textures and bind groups the previous frame used and this one does not. By the rule above that frame has been submitted, and the device keeps what a submitted command buffer references alive until it completes. (Releasing them before submission instead would fail the submission: `gogpu/wgpu` validates that a command buffer references no released bind group.)

So `SetExternalView` releases nothing: a frame recorded with the old view, not yet submitted, still submits and shows it, and the next `Encode` samples the new view and releases what the old view's draws held. The host owns the views: it keeps each one alive, and its contents written (by earlier submissions, or by passes recorded earlier into the frame's encoder), until the frames that sample it are submitted, and may release a replaced view after that.
