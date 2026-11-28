// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"image"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// ErrExternalTexture reports an invalid external texture: a nil view, an
// unsupported format, a missing or empty fallback, or a texture that is not
// external.
var ErrExternalTexture = errors.New("nt3d: invalid external texture")

// externalView is an external texture's current view and format. It is
// replaced whole, never changed, so a renderer reads a consistent pair.
type externalView struct {
	view   *wgpu.TextureView
	format gputypes.TextureFormat
}

// externalFormat reports whether format can back an external texture: a
// filterable float color format a GPUSession target also accepts.
func externalFormat(format gputypes.TextureFormat) bool {
	switch format {
	case gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb,
		gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatBGRA8UnormSrgb,
		gputypes.TextureFormatRGBA16Float:
		return true
	}
	return false
}

// externalDecode reports whether a format's texels are sRGB-encoded bytes
// that sampling would not decode, so nt3d decodes them itself.
func externalDecode(format gputypes.TextureFormat) bool {
	return format == gputypes.TextureFormatRGBA8Unorm || format == gputypes.TextureFormatBGRA8Unorm
}

// srgbSibling is format's sRGB or non-sRGB counterpart, the only other
// format a view of a texture of that format may have; others are their own.
func srgbSibling(format gputypes.TextureFormat) gputypes.TextureFormat {
	switch format {
	case gputypes.TextureFormatRGBA8Unorm:
		return gputypes.TextureFormatRGBA8UnormSrgb
	case gputypes.TextureFormatRGBA8UnormSrgb:
		return gputypes.TextureFormatRGBA8Unorm
	case gputypes.TextureFormatBGRA8Unorm:
		return gputypes.TextureFormatBGRA8UnormSrgb
	case gputypes.TextureFormatBGRA8UnormSrgb:
		return gputypes.TextureFormatBGRA8Unorm
	}
	return format
}

func checkExternalView(view *wgpu.TextureView, format gputypes.TextureFormat) error {
	if view == nil {
		return fmt.Errorf("%w: nil view", ErrExternalTexture)
	}
	if !externalFormat(format) {
		return fmt.Errorf("%w: unsupported format %v", ErrExternalTexture, format)
	}
	// A view of a known texture must be of its format or its sRGB sibling.
	if tex := view.Texture(); tex != nil && tex.Format() != format && tex.Format() != srgbSibling(format) {
		return fmt.Errorf("%w: format %v for a view of a %v texture", ErrExternalTexture, format, tex.Format())
	}
	return nil
}

// NewExternalTexture makes a Texture whose GPU contents are a caller-owned
// view on a GPUSession's device: a texture the caller computes or draws,
// sampled in place, with no upload. It is for Material.Texture and
// PointStyle.Texture, as an image texture is.
//
// The view's format is one of RGBA8Unorm, RGBA8UnormSrgb, BGRA8Unorm,
// BGRA8UnormSrgb, or RGBA16Float, and format must be the view's actual
// format: nt3d checks it against the view's texture where it can, but a
// view labelled as its sRGB or non-sRGB sibling cannot be told apart, and
// samples with the wrong transfer curve. Its texture needs
// TextureUsageTextureBinding, one sample, and the 2D dimension. A view of
// RGBA8Unorm or BGRA8Unorm, which nt3d decodes into a copy it sizes from
// the fallback, must be the size of fallback. A view sampled in place (the
// sRGB formats and RGBA16Float) may be any size: the session samples it by
// texture coordinate, and its size is the caller's business. gogpu/wgpu
// reports only a texture's format, so the format is all nt3d checks: a view
// that breaks the other rules fails device validation when a frame binds
// it, and a decoded view of another size is cropped, or read past its
// edge, into the copy.
//
// Colors follow NewTexture's convention, sRGB-encoded texels filtered in
// linear light: an sRGB format decodes as it is sampled, as nt3d's own
// textures do; RGBA16Float holds linear light and is sampled as it is.
// RGBA8Unorm and BGRA8Unorm, which compute shaders can write, hold
// sRGB-encoded bytes too, which every frame that draws the texture decodes
// into an sRGB copy nt3d owns: one extra render pass over the whole texture
// a frame, with the barriers around it, and a second texture of its size.
// Callers who care about that cost give an sRGB view (of a texture created
// with that view format) or an RGBA16Float one. Alpha is straight, used as
// NewTexture's is.
//
// nt3d makes no mipmaps for it: a single-level view, the usual kind, is
// sampled full size however far off. A caller that wants mipmaps fills the
// levels itself, in a view sampled in place (an sRGB format or
// RGBA16Float), whose levels nt3d filters between; the decoded copy of a
// unorm view has level 0 alone. It takes no anisotropic filtering.
//
// fallback is required. It sets the size the Texture reports (Bounds), and
// supplies the pixels wherever
// the view cannot be used: the software and wireframe renderers, picking
// through AlphaCutout materials, image.Image access (so an environment or
// anything else built from the texture as an image), and NewGPURenderer,
// which owns its own device. Only a GPUSession samples the view, and only
// for Material.Texture, Material.Emission.Map, PointStyle.Texture, and
// billboards and labels, which are textured meshes; normal and ORM maps
// must be NewNormalMap's and NewORMMap's.
//
// GPUSession reads the view when it encodes a frame that draws the texture,
// not when the frame is made, so a frame shows the view current at Encode.
// The caller owns the view and keeps it alive, and its contents complete
// (written by commands submitted before, or recorded earlier into the same
// encoder), until frames that sampled it are submitted; see SetExternalView.
func NewExternalTexture(view *wgpu.TextureView, format gputypes.TextureFormat, fallback image.Image) (*Texture, error) {
	if err := checkExternalView(view, format); err != nil {
		return nil, err
	}
	t, err := NewTexture(fallback)
	if err != nil {
		return nil, fmt.Errorf("%w: fallback: %w", ErrExternalTexture, err)
	}
	t.external.Store(&externalView{view: view, format: format})
	return t, nil
}

// SetExternalView replaces an external texture's view, which must be in one
// of NewExternalTexture's formats, and the size of its fallback if nt3d
// decodes it (RGBA8Unorm, BGRA8Unorm); a view sampled in place may be any
// size, so a host can resize it without a new Texture. It is
// safe to call while frames are encoded on other goroutines: the next
// Encode that draws the texture samples the new view, and frames already
// recorded keep the old one. It releases nothing: a GPUSession releases the
// old view's bind group when it encodes the first frame that no longer uses
// it, which, as a session encodes one frame per submission, is after the
// frames that used it were submitted. The caller may release the old view
// once those frames are submitted.
func (t *Texture) SetExternalView(view *wgpu.TextureView, format gputypes.TextureFormat) error {
	if t == nil || t.external.Load() == nil {
		return fmt.Errorf("%w: not an external texture", ErrExternalTexture)
	}
	if err := checkExternalView(view, format); err != nil {
		return err
	}
	t.external.Store(&externalView{view: view, format: format})
	return nil
}

// externalKey is an external texture's bind group in a GPUSession: by the
// view and format current when a frame is encoded, and its sampler's
// addressing. A replaced view is a new key; the old one's entry is released
// by the first frame encoded without it.
type externalKey struct {
	src    *Texture
	view   *wgpu.TextureView
	format gputypes.TextureFormat
	repeat bool
}

// decodeKey is a unorm view's decoded copy in a GPUSession: by the texture,
// view and format, and not the sampler's addressing, so a view sampled both
// repeated and clamped is decoded once a frame.
type decodeKey struct {
	src    *Texture
	view   *wgpu.TextureView
	format gputypes.TextureFormat
}

func (k externalKey) decodeKey() decodeKey {
	return decodeKey{src: k.src, view: k.view, format: k.format}
}

// externalTexture is what a GPUSession binds for an external view: its
// sampler, and the view sampled in place, or, for a unorm view, decoded, an
// sRGB copy of its texels that the frame's decode pass refills. A material
// samples it through the material bind group, which is keyed by the view
// and sampler; a sprite through sprite, made when a frame first needs it.
type externalTexture struct {
	view    *wgpu.TextureView // The caller's; never released here.
	sampler *wgpu.Sampler
	sprite  *wgpu.BindGroup
	decoded *externalCopy // Nil when the view is sampled in place; shared, not owned.
}

// externalCopy is the nt3d-owned sRGB copy of a unorm external view, which
// every entry of its decodeKey samples: the copy, and the decode pass's bind
// group over the caller's view, with a sampler of its own the layout needs
// (the pass loads texels and samples nothing).
type externalCopy struct {
	texture *wgpu.Texture
	view    *wgpu.TextureView
	sampler *wgpu.Sampler
	bind    *wgpu.BindGroup // The caller's view, read by the decode pass.
	written bool            // Decoded into, and so sampled, at least once.
}

func (c *externalCopy) release() {
	if c == nil {
		return
	}
	if c.bind != nil {
		c.bind.Release()
	}
	if c.sampler != nil {
		c.sampler.Release()
	}
	if c.view != nil {
		c.view.Release()
	}
	if c.texture != nil {
		c.texture.Release()
	}
	*c = externalCopy{}
}

// sampled is the view the frame's draws sample: the decoded copy, or the
// caller's view in place.
func (e *externalTexture) sampled() *wgpu.TextureView {
	if e.decoded != nil {
		return e.decoded.view
	}
	return e.view
}

func (e *externalTexture) ensureSpriteBind(dev *wgpu.Device, layout *wgpu.BindGroupLayout) (err error) {
	if e.sprite != nil {
		return nil
	}
	e.sprite, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:   "nt3d external sprite",
		Layout:  layout,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: e.sampled()}, {Binding: 1, Sampler: e.sampler}},
	})
	return err
}

// release releases the entry's own resources; its decoded copy, which
// other entries may share, is released by pruneExternalCopies.
func (e *externalTexture) release() {
	if e == nil {
		return
	}
	if e.sprite != nil {
		e.sprite.Release()
	}
	if e.sampler != nil {
		e.sampler.Release()
	}
	*e = externalTexture{}
}

// externalDecodeShader decodes a unorm view's sRGB-encoded texels, one
// fragment a texel, into an sRGB target, which encodes them again as it
// stores them: the copy holds the same bytes, and samples as nt3d's own
// textures do, decoded before it is filtered.
const externalDecodeShader = `
@group(0) @binding(0) var src: texture_2d<f32>;
@vertex fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = array<vec2<f32>, 6>(
		vec2<f32>(-1.0, 1.0), vec2<f32>(1.0, 1.0), vec2<f32>(1.0, -1.0),
		vec2<f32>(-1.0, 1.0), vec2<f32>(1.0, -1.0), vec2<f32>(-1.0, -1.0));
	return vec4<f32>(p[i], 0.0, 1.0);
}
@fragment fn fs_main(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	let c = textureLoad(src, vec2<i32>(pos.xy), 0);
	let rgb = select(pow((c.rgb + 0.055) / 1.055, vec3<f32>(2.4)), c.rgb / 12.92, c.rgb <= vec3<f32>(0.04045));
	return vec4<f32>(rgb, c.a);
}`

// prepareExternal binds an external texture's current view for the frame's
// draws of key, making its entry if the view is new.
func (g *gpuRenderer) prepareExternal(dev *wgpu.Device, key textureKey, ext *externalView, used map[externalKey]bool) error {
	if g.externals == nil {
		g.externals = make(map[externalKey]*externalTexture)
	}
	ek := externalKey{src: key.src, view: ext.view, format: ext.format, repeat: key.repeat}
	used[ek] = true
	e := g.externals[ek]
	if e == nil {
		var err error
		if e, err = g.newExternal(dev, ek); err != nil {
			return err
		}
		g.externals[ek] = e
	}
	g.externalSlots[key] = e
	return nil
}

func (g *gpuRenderer) newExternal(dev *wgpu.Device, key externalKey) (_ *externalTexture, err error) {
	// e, and a copy made for it, are released, whatever of them was made,
	// when any step fails.
	e := &externalTexture{view: key.view}
	var fresh *externalCopy
	defer func() {
		if err != nil {
			fresh.release()
			e.release()
		}
	}()
	addr := gputypes.AddressModeClampToEdge
	if key.repeat {
		addr = gputypes.AddressModeRepeat
	}
	if e.sampler, err = externalSampler(dev, addr); err != nil {
		return nil, err
	}
	if err = externalStep("sampler", e); err != nil {
		return nil, err
	}
	if externalDecode(key.format) {
		dk := key.decodeKey()
		if e.decoded = g.externalCopies[dk]; e.decoded == nil {
			if fresh, err = g.newExternalCopy(dev, dk); err != nil {
				return nil, err
			}
			e.decoded = fresh
		}
		if err = externalStep("decode", e); err != nil {
			return nil, err
		}
		if fresh != nil {
			if g.externalCopies == nil {
				g.externalCopies = make(map[decodeKey]*externalCopy)
			}
			g.externalCopies[dk] = fresh
		}
	}
	return e, nil
}

func externalSampler(dev *wgpu.Device, addr gputypes.AddressMode) (*wgpu.Sampler, error) {
	return dev.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "nt3d external sampler",
		AddressModeU: addr,
		AddressModeV: addr,
		AddressModeW: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
		LodMinClamp:  0,
		LodMaxClamp:  32,
		Anisotropy:   1,
	})
}

// newExternalCopy makes a unorm view's decoded copy, the fallback's size,
// and the decode pass's bind group over the view.
func (g *gpuRenderer) newExternalCopy(dev *wgpu.Device, key decodeKey) (_ *externalCopy, err error) {
	c := &externalCopy{}
	defer func() {
		if err != nil {
			c.release()
		}
	}()
	if err = g.ensureExternalDecode(dev); err != nil {
		return nil, err
	}
	w, h := key.src.width, key.src.height
	c.texture, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "nt3d external decoded",
		Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8UnormSrgb,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageRenderAttachment,
	})
	if err != nil {
		return nil, err
	}
	if c.view, err = dev.CreateTextureView(c.texture, nil); err != nil {
		return nil, err
	}
	if c.sampler, err = externalSampler(dev, gputypes.AddressModeClampToEdge); err != nil {
		return nil, err
	}
	c.bind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:   "nt3d external decode bind",
		Layout:  g.externalBindLayout,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: key.view}, {Binding: 1, Sampler: c.sampler}},
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// pruneExternalCopies releases the decoded copies no cached entry samples.
func (g *gpuRenderer) pruneExternalCopies() {
	live := make(map[*externalCopy]bool, len(g.externals))
	for _, e := range g.externals {
		if e.decoded != nil {
			live[e.decoded] = true
		}
	}
	for key, c := range g.externalCopies {
		if !live[c] {
			c.release()
			delete(g.externalCopies, key)
		}
	}
}

// externalFault, when set (by tests), runs after each step of newExternal,
// with the entry as made so far; an error it returns fails that step.
var externalFault func(step string, e *externalTexture) error

func externalStep(step string, e *externalTexture) error {
	if externalFault == nil {
		return nil
	}
	return externalFault(step, e)
}

func (g *gpuRenderer) ensureExternalDecode(dev *wgpu.Device) (err error) {
	if g.externalPipeline != nil {
		return nil
	}
	if g.externalShader == nil {
		if g.externalShader, err = dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d external decode", WGSL: externalDecodeShader}); err != nil {
			return err
		}
	}
	if g.externalBindLayout == nil {
		if g.externalBindLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d external decode", Entries: sampledEntries(1)}); err != nil {
			return err
		}
	}
	if g.externalLayout == nil {
		if g.externalLayout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "nt3d external decode", BindGroupLayouts: []*wgpu.BindGroupLayout{g.externalBindLayout}}); err != nil {
			return err
		}
	}
	g.externalPipeline, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:       "nt3d external decode",
		Layout:      g.externalLayout,
		Vertex:      wgpu.VertexState{Module: g.externalShader, EntryPoint: "vs_main"},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
		Multisample: gputypes.DefaultMultisampleState(),
		Fragment: &wgpu.FragmentState{
			Module:     g.externalShader,
			EntryPoint: "fs_main",
			Targets:    []gputypes.ColorTargetState{{Format: gputypes.TextureFormatRGBA8UnormSrgb, WriteMask: gputypes.ColorWriteMaskAll}},
		},
	})
	return err
}

// drawExternal refills the frame's decoded copies of unorm views, ahead of
// the passes that sample them: every frame, since the caller may have
// rewritten the view, and once a frame for each view, however many
// samplers read it.
func (g *gpuRenderer) drawExternal(enc *wgpu.CommandEncoder) error {
	for _, t := range g.externalCopies {
		old := gputypes.TextureUsageNone
		if t.written {
			old = gputypes.TextureUsageTextureBinding
		}
		enc.TransitionTextures([]wgpu.TextureBarrier{{
			Texture: t.texture,
			Usage:   wgpu.TextureUsageTransition{OldUsage: old, NewUsage: gputypes.TextureUsageRenderAttachment},
		}})
		pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			Label:            "nt3d external decode",
			ColorAttachments: []wgpu.RenderPassColorAttachment{{View: t.view, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}},
		})
		if err != nil {
			return err
		}
		pass.SetPipeline(g.externalPipeline)
		pass.SetBindGroup(0, t.bind, nil)
		pass.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: 1})
		if err := pass.End(); err != nil {
			return err
		}
		enc.TransitionTextures([]wgpu.TextureBarrier{{
			Texture: t.texture,
			Usage:   wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageRenderAttachment, NewUsage: gputypes.TextureUsageTextureBinding},
		}})
		t.written = true
	}
	return nil
}

// spriteBind is the sprite bind group the frame's draws of key sample: an
// external texture's current view, or the uploaded image.
func (g *gpuRenderer) spriteBind(key textureKey) *wgpu.BindGroup {
	if e := g.externalSlots[key]; e != nil {
		return e.sprite
	}
	return g.textures[key].spriteBind
}

func (g *gpuRenderer) releaseExternals() {
	for key, e := range g.externals {
		e.release()
		delete(g.externals, key)
	}
	g.pruneExternalCopies()
	clear(g.externalSlots)
	if g.externalPipeline != nil {
		g.externalPipeline.Release()
		g.externalPipeline = nil
	}
	if g.externalLayout != nil {
		g.externalLayout.Release()
		g.externalLayout = nil
	}
	if g.externalBindLayout != nil {
		g.externalBindLayout.Release()
		g.externalBindLayout = nil
	}
	if g.externalShader != nil {
		g.externalShader.Release()
		g.externalShader = nil
	}
}
