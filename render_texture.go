// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type sharedTexDataKey struct {
	src              *Texture
	cutout, fullSize bool
}

type sharedTexData struct {
	tex      *wgpu.Texture
	view     *wgpu.TextureView
	byteSize int64
	key      sharedTexDataKey
	refs     int
}

type gpuTexture struct {
	tex        *wgpu.Texture
	view       *wgpu.TextureView
	sampler    *wgpu.Sampler
	spriteBind *wgpu.BindGroup
	shared     *gpuShared
	data       *sharedTexData
	key        textureKey
	refs       int
	byteSize   int64
	owner      assetOwner
}

func (t *gpuTexture) ensureSpriteBind(dev *wgpu.Device, layout *wgpu.BindGroupLayout) error {
	if t.shared != nil {
		t.shared.mu.Lock()
		defer t.shared.mu.Unlock()
	}
	if t.spriteBind != nil {
		return nil
	}
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: layout,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, TextureView: t.view},
			{Binding: 1, Sampler: t.sampler},
		},
	})
	if err != nil {
		return err
	}
	t.spriteBind = bind
	return nil
}

func (t *gpuTexture) release() {
	if t == nil {
		return
	}
	releaseTexData := true
	if t.shared != nil {
		t.shared.mu.Lock()
		t.refs--
		if t.refs > 0 {
			t.shared.mu.Unlock()
			return
		}
		delete(t.shared.textures, t.key)
		if td := t.data; td != nil {
			td.refs--
			if td.refs > 0 {
				releaseTexData = false
			} else if t.shared.texData[td.key] == td {
				delete(t.shared.texData, td.key)
			}
		}
		t.shared.mu.Unlock()
	}
	if t.spriteBind != nil {
		t.spriteBind.Release()
	}
	if t.sampler != nil {
		t.sampler.Release()
	}
	if releaseTexData {
		if t.view != nil {
			t.view.Release()
		}
		if t.tex != nil {
			t.tex.Release()
		}
	}
	*t = gpuTexture{}
}

type materialBindKey struct {
	baseView, normalView, ormView, emissiveView, lightMapView *wgpu.TextureView
	baseSamp, normalSamp, ormSamp, emissiveSamp, lightMapSamp *wgpu.Sampler
}

func (k materialBindKey) usesView(v *wgpu.TextureView) bool {
	return k.baseView == v || k.normalView == v || k.ormView == v || k.emissiveView == v || k.lightMapView == v
}

func (g *gpuRenderer) releaseBindsUsingView(v *wgpu.TextureView) {
	if v == nil {
		return
	}
	for mk, bind := range g.materialBinds {
		if mk.usesView(v) {
			bind.Release()
			delete(g.materialBinds, mk)
		}
	}
	for bk, bind := range g.hookBinds {
		if bk.view == v {
			bind.Release()
			delete(g.hookBinds, bk)
		}
	}
}

func (g *gpuRenderer) slotBinding(key textureKey) (*wgpu.TextureView, *wgpu.Sampler) {
	if key.src.shader != "" {
		p := g.procedural[proceduralKey{key.src, key.repeat}]
		return p.view, p.sampler
	}
	if e := g.externalSlots[key]; e != nil {
		return e.sampled(), e.sampler
	}
	t := g.textures[key]
	return t.view, t.sampler
}

func (g *gpuRenderer) materialKey(m *Material, aniso int) materialBindKey {
	var normRep, ormRep, emRep bool
	if m != nil {
		normRep, ormRep, emRep = m.Normal.Repeat, m.PBR.ORMRepeat, m.Emission.Repeat
	}
	bv, bs := g.slotBinding(baseKey(m, aniso))
	nv, ns := g.slotBinding(textureKey{src: normalMap(m), repeat: normRep, aniso: aniso})
	ov, os := g.slotBinding(textureKey{src: ormMap(m), repeat: ormRep, aniso: aniso})
	ev, es := g.slotBinding(textureKey{src: emissiveMap(m), repeat: emRep, aniso: aniso})
	lv, ls := g.slotBinding(textureKey{src: lightMapTexture(m), aniso: aniso})
	return materialBindKey{
		lightMapView: lv, lightMapSamp: ls,
		baseView: bv, normalView: nv, ormView: ov, emissiveView: ev,
		baseSamp: bs, normalSamp: ns, ormSamp: os, emissiveSamp: es,
	}
}

func uploadTextureLevels(dev *wgpu.Device, levels []*image.NRGBA, srgb bool, addrU, addrV gputypes.AddressMode, aniso int) (*gpuTexture, error) {
	w, h := levels[0].Rect.Dx(), levels[0].Rect.Dy()
	format := gputypes.TextureFormatRGBA8Unorm
	if srgb {
		format = gputypes.TextureFormatRGBA8UnormSrgb
	}
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "nt3d texture",
		Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: uint32(len(levels)),
		SampleCount:   1,
		Dimension:     wgpu.TextureDimension2D,
		Format:        format,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, err
	}
	var totalBytes int64
	for m, level := range levels {
		lw, lh := level.Rect.Dx(), level.Rect.Dy()
		stride := level.Stride
		lsize := wgpu.Extent3D{Width: uint32(lw), Height: uint32(lh), DepthOrArrayLayers: 1}
		data := level.Pix[:(lh-1)*stride+lw*4]
		totalBytes += int64(lw * lh * 4)
		if err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, MipLevel: uint32(m)},
			data,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(lh)},
			&lsize,
		); err != nil {
			tex.Release()
			return nil, err
		}
	}
	view, err := dev.CreateTextureView(tex, nil)
	if err != nil {
		tex.Release()
		return nil, err
	}
	sampler, err := dev.CreateSampler(&wgpu.SamplerDescriptor{
		AddressModeU: addrU,
		AddressModeV: addrV,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
		Anisotropy:   uint16(max(1, min(aniso, MaxAnisotropy))),
	})
	if err != nil {
		view.Release()
		tex.Release()
		return nil, err
	}
	return &gpuTexture{tex: tex, view: view, sampler: sampler, byteSize: totalBytes}, nil
}

func releaseBatch(b gpuBatch) {
	if b.bind != nil {
		b.bind.Release()
	}
	if b.buffer != nil {
		b.buffer.Release()
	}
}

func sampledEntries(pairs int) []gputypes.BindGroupLayoutEntry {
	entries := make([]gputypes.BindGroupLayoutEntry, 0, pairs*2)
	for i := range pairs {
		entries = append(entries,
			gputypes.BindGroupLayoutEntry{
				Binding:    uint32(i * 2),
				Visibility: wgpu.ShaderStageFragment,
				Texture:    &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D},
			},
			gputypes.BindGroupLayoutEntry{
				Binding:    uint32(i*2 + 1),
				Visibility: wgpu.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		)
	}
	return entries
}

func (g *gpuRenderer) setupTextureLayouts(dev *wgpu.Device) (err error) {
	if g.materialBindLayout == nil {
		if g.materialBindLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d material", Entries: sampledEntries(5)}); err != nil {
			return err
		}
	}
	if g.spriteBindLayout == nil {
		if g.spriteBindLayout, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d sprite", Entries: sampledEntries(1)}); err != nil {
			return err
		}
	}
	if g.textureLayout == nil {
		g.textureLayout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{g.bindLayout, g.shadowLayout, g.materialBindLayout}})
		if err != nil {
			return err
		}
	}
	if g.spriteLayout == nil {
		g.spriteLayout, err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{g.pointBindLayout, g.shadowLayout, g.spriteBindLayout}})
		if err != nil {
			return err
		}
	}
	return nil
}

// textureKey is an uploaded texture: an image texture, by its sampler's
// addressing, repeating or clamped, and anisotropy, and by its chain: a
// cutout uploads the texture's coverage-preserving chain, with no
// anisotropy, whose taps would average its alpha thin again; a FullSize
// material uploads level 0 alone, with no anisotropy, so the sampler takes
// one tap of it whatever the gradients say.
type textureKey struct {
	src              *Texture
	repeat           bool
	aniso            int
	cutout, fullSize bool
}

// baseKey is the upload a material's base texture needs in a frame of the
// given anisotropy.
func baseKey(m *Material, aniso int) textureKey {
	if m == nil {
		return textureKey{src: whiteMap, aniso: aniso}
	}
	key := textureKey{src: baseMap(m), repeat: m.Repeat, aniso: aniso}
	switch {
	case m.FullSize:
		key.fullSize, key.aniso = true, 1
	case m.cutout():
		key.cutout, key.aniso = true, 1
	}
	return key
}

func (g *gpuRenderer) ensureTexturePipelines(dev *wgpu.Device) error {
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	g.materialBindLayout = g.shared.materialBindLayout
	g.spriteBindLayout = g.shared.spriteBindLayout
	g.textureLayout = g.shared.textureLayout
	g.spriteLayout = g.shared.spriteLayout
	if g.textureLayout == nil || g.spriteLayout == nil {
		if err := g.setupTextureLayouts(dev); err != nil {
			return err
		}
		g.shared.materialBindLayout = g.materialBindLayout
		g.shared.spriteBindLayout = g.spriteBindLayout
		g.shared.textureLayout = g.textureLayout
		g.shared.spriteLayout = g.spriteLayout
	}
	return nil
}

func drawTextureKeys(dst *[7]textureKey, geom *Geometry, st *geometryState, aniso int) (keys []textureKey, spriteKey textureKey, hasSprite, needTextured bool) {
	n := 0
	if mapped(*geom) && st.indexCount(geom) > 0 {
		m := materialOrZero(geom.Material)
		needTextured = true
		dst[0] = baseKey(geom.Material, aniso)
		dst[1] = textureKey{src: normalMap(&m), repeat: m.Normal.Repeat, aniso: aniso}
		dst[2] = textureKey{src: ormMap(&m), repeat: m.PBR.ORMRepeat, aniso: aniso}
		dst[3] = textureKey{src: emissiveMap(&m), repeat: m.Emission.Repeat, aniso: aniso}
		dst[4] = textureKey{src: lightMapTexture(&m), aniso: aniso}
		dst[5] = textureKey{src: hookMap(&m), repeat: hookRepeat(&m), aniso: aniso}
		n = 6
	}
	if geom.PointStyle.Texture != nil && st.pointCount(geom) > 0 {
		needTextured = true
		spriteKey = textureKey{src: geom.PointStyle.Texture, aniso: aniso}
		dst[n] = spriteKey
		n++
		hasSprite = true
	}
	return dst[:n], spriteKey, hasSprite, needTextured
}

func isStandInTexture(src *Texture) bool {
	return src == whiteMap || src == normalMap(nil) || src == ormMap(nil) || src == emissiveMap(nil) || src == lightMapTexture(nil)
}

func (g *gpuRenderer) ensureUploadedTexture(dev *wgpu.Device, key textureKey, sceneID uint64, manual bool, usedExternal *map[externalKey]bool) (uploadedBytes int64, err error) {
	src := key.src
	if src == nil || src.shader != "" {
		return 0, nil
	}
	if ext := src.external.Load(); ext != nil && g.session {
		if g.externalSlots == nil {
			g.externalSlots = make(map[textureKey]*externalTexture)
		}
		if *usedExternal == nil {
			*usedExternal = make(map[externalKey]bool, 4)
		}
		return 0, g.prepareExternal(dev, key, ext, *usedExternal)
	}
	t := g.textures[key]
	var td *sharedTexData
	dk := sharedTexDataKey{src: src, cutout: key.cutout, fullSize: key.fullSize}
	if t == nil {
		g.shared.mu.Lock()
		if cached := g.shared.textures[key]; cached != nil {
			cached.refs++
			t = cached
			g.textures[key] = t
		} else if existingData := g.shared.texData[dk]; existingData != nil {
			existingData.refs++
			td = existingData
		}
		g.shared.mu.Unlock()
	}
	if t == nil && td != nil {
		addr := gputypes.AddressModeClampToEdge
		if key.repeat && !src.hdrSource {
			addr = gputypes.AddressModeRepeat
		}
		sampler, sErr := dev.CreateSampler(&wgpu.SamplerDescriptor{
			AddressModeU: addr,
			AddressModeV: addr,
			MagFilter:    gputypes.FilterModeLinear,
			MinFilter:    gputypes.FilterModeLinear,
			MipmapFilter: gputypes.FilterModeLinear,
			Anisotropy:   uint16(max(1, min(key.aniso, MaxAnisotropy))),
		})
		if sErr != nil {
			g.shared.mu.Lock()
			td.refs--
			g.shared.mu.Unlock()
			return 0, sErr
		}
		t = &gpuTexture{tex: td.tex, view: td.view, sampler: sampler, data: td, byteSize: td.byteSize}
		g.shared.mu.Lock()
		t.shared = g.shared
		t.key = key
		t.refs = 1
		g.shared.textures[key] = t
		g.shared.mu.Unlock()
		g.textures[key] = t
	}
	if t == nil {
		if src.isCPUReleased() {
			return 0, ErrCPUReleased
		}
		if len(src.hdr) > 0 {
			var tex *wgpu.Texture
			var view *wgpu.TextureView
			var sampler *wgpu.Sampler
			tex, view, sampler, err = uploadHDRLevels(dev, src.hdr, "nt3d lightmap", gputypes.AddressModeClampToEdge, key.aniso)
			if err != nil {
				return 0, err
			}
			var hdrBytes int64
			for _, lv := range src.hdr {
				hdrBytes += int64(lv.width * lv.height * 8)
			}
			t = &gpuTexture{tex: tex, view: view, sampler: sampler, byteSize: hdrBytes}
		} else {
			chain := src.levels()
			if key.cutout {
				chain = src.cutoutLevels()
			}
			if key.fullSize {
				chain = chain[:1]
			}
			addr := gputypes.AddressModeClampToEdge
			if key.repeat {
				addr = gputypes.AddressModeRepeat
			}
			if t, err = uploadTextureLevels(dev, chain, !src.data, addr, addr, key.aniso); err != nil {
				return 0, err
			}
		}
		uploadedBytes = t.byteSize
		g.shared.mu.Lock()
		if g.shared.texData == nil {
			g.shared.texData = make(map[sharedTexDataKey]*sharedTexData)
		}
		td = &sharedTexData{tex: t.tex, view: t.view, byteSize: t.byteSize, key: dk, refs: 1}
		g.shared.texData[dk] = td
		t.data = td
		t.shared = g.shared
		t.key = key
		t.refs = 1
		g.shared.textures[key] = t
		g.shared.mu.Unlock()
		g.textures[key] = t
		g.textureUploads++
	}
	if isStandInTexture(src) {
		t.owner.pin = true
	} else if sceneID != 0 {
		t.owner.addScene(sceneID)
	} else if manual {
		t.owner.manual = true
	}
	return uploadedBytes, nil
}

func (g *gpuRenderer) evictRetiredTextures(live *sceneLiveSet, manualUsed map[textureKey]bool) {
	if live != nil {
		if g.texRetireSeq == nil {
			g.texRetireSeq = make(map[uint64]uint64, 2)
		}
		if g.texRetireSeq[live.sceneID] == live.seq {
			return
		}
		g.texRetireSeq[live.sceneID] = live.seq
		for key, t := range g.textures {
			if !t.owner.hasScene(live.sceneID) {
				continue
			}
			if _, ok := live.texs[key.src]; ok {
				continue
			}
			t.owner.removeScene(live.sceneID)
			if t.owner.empty() {
				g.releaseBindsUsingView(t.view)
				t.release()
				delete(g.textures, key)
			}
		}
		return
	}
	for key, t := range g.textures {
		if !t.owner.manual || manualUsed[key] {
			continue
		}
		t.owner.manual = false
		if t.owner.empty() {
			g.releaseBindsUsingView(t.view)
			t.release()
			delete(g.textures, key)
		}
	}
}

func (g *gpuRenderer) ensureMaterialBind(dev *wgpu.Device, m *Material, aniso int) (*wgpu.BindGroup, error) {
	mk := g.materialKey(m, aniso)
	if bind := g.materialBinds[mk]; bind != nil {
		return bind, nil
	}
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout: g.materialBindLayout,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, TextureView: mk.baseView},
			{Binding: 1, Sampler: mk.baseSamp},
			{Binding: 2, TextureView: mk.normalView},
			{Binding: 3, Sampler: mk.normalSamp},
			{Binding: 4, TextureView: mk.ormView},
			{Binding: 5, Sampler: mk.ormSamp},
			{Binding: 6, TextureView: mk.emissiveView},
			{Binding: 7, Sampler: mk.emissiveSamp},
			{Binding: 8, TextureView: mk.lightMapView},
			{Binding: 9, Sampler: mk.lightMapSamp},
		},
	})
	if err != nil {
		return nil, err
	}
	g.materialBinds[mk] = bind
	return bind, nil
}

// prepareTextures uploads any new image textures on active draws, caches
// material bind groups, and releases textures retired by the Scene.
func (g *gpuRenderer) prepareTextures(dev *wgpu.Device, f Frame, activeDraws []int) error {
	if g.textures == nil {
		g.textures = make(map[textureKey]*gpuTexture)
	}
	if g.materialBinds == nil {
		g.materialBinds = make(map[materialBindKey]*wgpu.BindGroup)
	}
	if len(g.externalSlots) > 0 {
		clear(g.externalSlots)
	}

	var sceneID uint64
	manual := f.sceneLive == nil
	var manualUsed map[textureKey]bool
	if f.sceneLive != nil {
		sceneID = f.sceneLive.sceneID
		g.evictRetiredTextures(f.sceneLive, nil)
	} else {
		manualUsed = make(map[textureKey]bool, len(activeDraws)*2)
	}

	var usedExternal map[externalKey]bool
	var spriteBuf [16]textureKey
	spriteKeys := spriteBuf[:0]
	needTextured := false
	aniso := f.anisotropy()
	var keyBuf [7]textureKey

	for _, di := range activeDraws {
		d := &f.Draws[di]
		geom := &d.Geometry
		keys, sk, hasSprite, texNeeded := drawTextureKeys(&keyBuf, geom, &d.state, aniso)
		if texNeeded {
			needTextured = true
		}
		if hasSprite {
			spriteKeys = append(spriteKeys, sk)
		}
		for _, key := range keys {
			if manual && key.src != nil && key.src.shader == "" && !isStandInTexture(key.src) {
				manualUsed[key] = true
			}
			if _, err := g.ensureUploadedTexture(dev, key, sceneID, manual, &usedExternal); err != nil {
				if errors.Is(err, ErrCPUReleased) {
					return cpuReleasedDrawError(d)
				}
				return err
			}
		}
	}
	if manual {
		g.evictRetiredTextures(nil, manualUsed)
	}
	if len(g.externals) > 0 {
		for key, e := range g.externals {
			if !usedExternal[key] {
				g.releaseBindsUsingView(e.sampled())
				e.release()
				delete(g.externals, key)
			}
		}
		g.pruneExternalCopies()
	}
	if needTextured && (g.materialBindLayout == nil || g.spriteBindLayout == nil || g.textureLayout == nil || g.spriteLayout == nil) {
		if err := g.ensureTexturePipelines(dev); err != nil {
			return err
		}
	}
	for _, sk := range spriteKeys {
		if e := g.externalSlots[sk]; e != nil {
			if err := e.ensureSpriteBind(dev, g.spriteBindLayout); err != nil {
				return err
			}
			continue
		}
		if err := g.textures[sk].ensureSpriteBind(dev, g.spriteBindLayout); err != nil {
			return err
		}
	}
	for _, di := range activeDraws {
		d := &f.Draws[di]
		geom := &d.Geometry
		if mapped(*geom) && d.indexCount() > 0 {
			if _, err := g.ensureMaterialBind(dev, geom.Material, aniso); err != nil {
				return err
			}
		}
	}
	return nil
}

// drawSprite draws a geometry's sprites unsorted: opaque or additive. Its
// points bind with the empty run at offset 0 of the run table.
func (g *gpuRenderer) drawSprite(pass *wgpu.RenderPassEncoder, f Frame, d gpuDraw) {
	style := f.Draws[d.index].Geometry.PointStyle
	g.setScenePipeline(pass, g.spriteScenePipeline(int(style.Blend)))
	pass.SetBindGroup(0, d.set.binds[slotPoint], noRunOffset)
	pass.SetBindGroup(2, g.spriteBind(textureKey{src: style.Texture, aniso: f.anisotropy()}), nil)
	pass.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: d.geom.batches[slotPoint].count})
}

// noRunOffset is the dynamic offset of unsorted points' stand-in run. It is
// shared and never written.
var noRunOffset = []uint32{0}
