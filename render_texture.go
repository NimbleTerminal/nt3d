// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"sync/atomic"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type sharedTexDataKey struct {
	src              *Texture
	cutout, fullSize bool
}

type sharedTexData struct {
	tex       *wgpu.Texture
	view      *wgpu.TextureView
	arrayView *wgpu.TextureView
	byteSize  int64
	key       sharedTexDataKey
	refs      int
	revision  atomic.Uint64
	layerRev  []uint64
	gpuMips   []proceduralMip
}

type gpuMipScratch struct {
	w, h int
	data bool
	mips []proceduralMip
}

func releaseProceduralMips(mips []proceduralMip) {
	for _, mip := range mips {
		if mip.downBind != nil {
			mip.downBind.Release()
		}
		if mip.view != nil {
			mip.view.Release()
		}
		if mip.tex != nil {
			mip.tex.Release()
		}
	}
}

func (s *gpuMipScratch) release() {
	releaseProceduralMips(s.mips)
	*s = gpuMipScratch{}
}

// sharedTexture holds the device-level sampler and sprite bind group for one
// textureKey across GPUSession views; each view keeps its own gpuTexture with
// per-view assetOwner tracking so retiring an asset in one view never hides
// retirement from sibling views.
type sharedTexture struct {
	tex        *wgpu.Texture
	view       *wgpu.TextureView
	arrayView  *wgpu.TextureView
	sampler    *wgpu.Sampler
	spriteBind *wgpu.BindGroup
	shared     *gpuShared
	data       *sharedTexData
	key        textureKey
	refs       int
	byteSize   int64
}

type gpuTexture struct {
	tex        *wgpu.Texture
	view       *wgpu.TextureView
	arrayView  *wgpu.TextureView
	sampler    *wgpu.Sampler
	spriteBind *wgpu.BindGroup
	data       *sharedTexData
	shared     *sharedTexture
	byteSize   int64
	owner      assetOwner
}

func newViewTexture(st *sharedTexture) *gpuTexture {
	return &gpuTexture{
		tex:        st.tex,
		view:       st.view,
		arrayView:  st.arrayView,
		sampler:    st.sampler,
		spriteBind: st.spriteBind,
		data:       st.data,
		shared:     st,
		byteSize:   st.byteSize,
	}
}

func (t *gpuTexture) ensureSpriteBind(dev *wgpu.Device, layout *wgpu.BindGroupLayout) error {
	if t.spriteBind != nil {
		return nil
	}
	st := t.shared
	if st != nil && st.shared != nil {
		st.shared.mu.Lock()
		defer st.shared.mu.Unlock()
		if st.spriteBind != nil {
			t.spriteBind = st.spriteBind
			return nil
		}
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
	if st != nil {
		st.spriteBind = bind
	}
	t.spriteBind = bind
	return nil
}

func (st *sharedTexture) release() {
	if st == nil {
		return
	}
	releaseTexData := true
	if st.shared != nil {
		st.shared.mu.Lock()
		st.refs--
		if st.refs > 0 {
			st.shared.mu.Unlock()
			return
		}
		delete(st.shared.textures, st.key)
		if td := st.data; td != nil {
			td.refs--
			if td.refs > 0 {
				releaseTexData = false
				// The last scene wrapper has gone and only the CPU-release
				// retain is left. The map key holds *Texture, which would
				// keep the value alive and stop its cleanup from running.
				if td.refs == 1 && releasedTexHolds(st.shared, td) {
					if st.shared.texData[td.key] == td {
						delete(st.shared.texData, td.key)
					}
					td.key.src = nil
				}
			} else if st.shared.texData[td.key] == td {
				delete(st.shared.texData, td.key)
			}
		}
		st.shared.mu.Unlock()
	}
	if st.spriteBind != nil {
		st.spriteBind.Release()
	}
	if st.sampler != nil {
		st.sampler.Release()
	}
	if releaseTexData {
		if st.data != nil {
			releaseProceduralMips(st.data.gpuMips)
			st.data.gpuMips = nil
		}
		if st.arrayView != nil && st.arrayView != st.view {
			st.arrayView.Release()
		}
		if st.view != nil {
			st.view.Release()
		}
		if st.tex != nil {
			st.tex.Release()
		}
	}
	*st = sharedTexture{}
}

func (t *gpuTexture) release() {
	if t == nil {
		return
	}
	if t.shared != nil {
		t.shared.release()
		*t = gpuTexture{}
		return
	}
	if t.spriteBind != nil {
		t.spriteBind.Release()
	}
	if t.sampler != nil {
		t.sampler.Release()
	}
	if t.data != nil {
		releaseProceduralMips(t.data.gpuMips)
		t.data.gpuMips = nil
	}
	if t.arrayView != nil && t.arrayView != t.view {
		t.arrayView.Release()
	}
	if t.view != nil {
		t.view.Release()
	}
	if t.tex != nil {
		t.tex.Release()
	}
	*t = gpuTexture{}
}

type materialBindKey struct {
	baseView, normalView, ormView, emissiveView, lightMapView *wgpu.TextureView
	baseSamp, normalSamp, ormSamp, emissiveSamp, lightMapSamp *wgpu.Sampler
	layerBuf                                                  *wgpu.Buffer
	layered                                                   bool
}

func (k materialBindKey) usesView(v *wgpu.TextureView) bool {
	return k.baseView == v || k.normalView == v || k.ormView == v || k.emissiveView == v || k.lightMapView == v
}

func (k materialBindKey) complete() bool {
	return k.baseView != nil && k.baseSamp != nil &&
		k.normalView != nil && k.normalSamp != nil &&
		k.ormView != nil && k.ormSamp != nil &&
		k.emissiveView != nil && k.emissiveSamp != nil &&
		k.lightMapView != nil && k.lightMapSamp != nil &&
		(!k.layered || k.layerBuf != nil)
}

func (g *gpuRenderer) pruneLayerBuffers() {
	if len(g.layerBuffers) == 0 {
		return
	}
	for id, buf := range g.layerBuffers {
		inUse := false
		for mk := range g.materialBinds {
			if mk.layerBuf == buf {
				inUse = true
				break
			}
		}
		if !inUse {
			buf.Release()
			delete(g.layerBuffers, id)
		}
	}
}

func (g *gpuRenderer) releaseBindsUsingView(v *wgpu.TextureView) {
	if v == nil {
		return
	}
	removed := false
	for mk, bind := range g.materialBinds {
		if mk.usesView(v) {
			bind.Release()
			delete(g.materialBinds, mk)
			removed = true
		}
	}
	for bk, bind := range g.hookBinds {
		if bk.view == v {
			bind.Release()
			delete(g.hookBinds, bk)
		}
	}
	if removed {
		g.pruneLayerBuffers()
	}
}

func (g *gpuRenderer) releaseBindsUsingTexture(t *gpuTexture) {
	if t == nil {
		return
	}
	g.releaseBindsUsingView(t.view)
	if t.arrayView != nil && t.arrayView != t.view {
		g.releaseBindsUsingView(t.arrayView)
	}
}

func (g *gpuRenderer) slotBinding(key textureKey) (*wgpu.TextureView, *wgpu.Sampler) {
	return g.slotBindingFor(key, false)
}

func (g *gpuRenderer) slotBindingFor(key textureKey, array bool) (*wgpu.TextureView, *wgpu.Sampler) {
	if key.src == nil {
		return nil, nil
	}
	if key.src.shader != "" {
		if p := g.procedural[proceduralKey{key.src, key.repeat}]; p != nil {
			if array {
				return p.arrayView, p.sampler
			}
			return p.view, p.sampler
		}
		return nil, nil
	}
	if e := g.externalSlots[key]; e != nil {
		if array {
			return nil, nil
		}
		return e.sampled(), e.sampler
	}
	if t := g.textures[key]; t != nil {
		if array {
			return t.arrayView, t.sampler
		}
		return t.view, t.sampler
	}
	return nil, nil
}

func (g *gpuRenderer) lookupLayerBuffer(m *Material) *wgpu.Buffer {
	if m == nil || !m.layered() {
		return nil
	}
	if m.Layers == nil {
		if g.shared != nil {
			return g.shared.defaultLayerBuffer
		}
		return nil
	}
	return g.layerBuffers[m.Layers.id]
}

func (g *gpuRenderer) ensureLayerBuffer(dev *wgpu.Device, m *Material) (*wgpu.Buffer, error) {
	if m == nil || !m.layered() {
		return nil, nil
	}
	if m.Layers == nil {
		return g.shared.defaultLayerBuffer, nil
	}
	if g.layerBuffers == nil {
		g.layerBuffers = make(map[uint64]*wgpu.Buffer, 4)
	}
	if buf := g.layerBuffers[m.Layers.id]; buf != nil {
		return buf, nil
	}
	raw := make([]byte, 0, len(m.Layers.packed)*32)
	for i := range m.Layers.packed {
		p := &m.Layers.packed[i]
		raw = appendFloats(raw, p[0][0], p[0][1], p[0][2], p[0][3], p[1][0], p[1][1], p[1][2], p[1][3])
	}
	buf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "nt3d layer styles",
		Size:  uint64(len(raw)),
		Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
	})
	if err != nil {
		return nil, err
	}
	if err := dev.Queue().WriteBuffer(buf, 0, raw); err != nil {
		buf.Release()
		return nil, err
	}
	g.layerBuffers[m.Layers.id] = buf
	return buf, nil
}

func (g *gpuRenderer) materialKey(m *Material, aniso int) materialBindKey {
	var normRep, ormRep, emRep bool
	if m != nil {
		normRep, ormRep, emRep = m.Normal.Repeat, m.PBR.ORMRepeat, m.Emission.Repeat
	}
	layered := m.layered()
	bv, bs := g.slotBindingFor(baseKey(m, aniso), layered)
	nv, ns := g.slotBindingFor(textureKey{src: normalMap(m), repeat: normRep, aniso: aniso}, layered)
	ov, os := g.slotBindingFor(textureKey{src: ormMap(m), repeat: ormRep, aniso: aniso}, layered)
	ev, es := g.slotBindingFor(textureKey{src: emissiveMap(m), repeat: emRep, aniso: aniso}, layered)
	lv, ls := g.slotBindingFor(textureKey{src: lightMapTexture(m), aniso: aniso}, false)
	return materialBindKey{
		lightMapView: lv, lightMapSamp: ls,
		baseView: bv, normalView: nv, ormView: ov, emissiveView: ev,
		baseSamp: bs, normalSamp: ns, ormSamp: os, emissiveSamp: es,
		layerBuf: g.lookupLayerBuffer(m),
		layered:  layered,
	}
}

func writeTextureLayerMipChain(dev *wgpu.Device, tex *wgpu.Texture, layer int, levels []*image.NRGBA) (int64, error) {
	var totalBytes int64
	for m, level := range levels {
		lw, lh := level.Rect.Dx(), level.Rect.Dy()
		stride := level.Stride
		lsize := wgpu.Extent3D{Width: uint32(lw), Height: uint32(lh), DepthOrArrayLayers: 1}
		data := level.Pix[:(lh-1)*stride+lw*4]
		totalBytes += int64(lw * lh * 4)
		if err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, MipLevel: uint32(m), Origin: wgpu.Origin3D{Z: uint32(layer)}},
			data,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(lh)},
			&lsize,
		); err != nil {
			return totalBytes, err
		}
	}
	return totalBytes, nil
}

func writeTextureMipChain(dev *wgpu.Device, tex *wgpu.Texture, levels []*image.NRGBA) (int64, error) {
	return writeTextureLayerMipChain(dev, tex, 0, levels)
}

func writeTextureLayerFromCPU(dev *wgpu.Device, tex *wgpu.Texture, src *Texture, layer int, cutout, fullSize bool) (int64, error) {
	if fullSize || src.noMipmaps {
		src.cpuMu.RLock()
		defer src.cpuMu.RUnlock()
		pix := src.layerPixelsLocked(layer)
		if src.cpuReleased.Load() || pix == nil {
			return 0, ErrCPUReleased
		}
		w, h := src.width, src.height
		lsize := wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}
		if err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0, Origin: wgpu.Origin3D{Z: uint32(layer)}},
			pix,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(w * 4), RowsPerImage: uint32(h)},
			&lsize,
		); err != nil {
			return 0, err
		}
		return int64(w * h * 4), nil
	}
	chain, err := src.uploadLayerLevels(layer, cutout, fullSize)
	if err != nil {
		return 0, err
	}
	return writeTextureLayerMipChain(dev, tex, layer, chain)
}

func writeTextureFromCPU(dev *wgpu.Device, tex *wgpu.Texture, src *Texture, cutout, fullSize bool) (int64, error) {
	return writeTextureLayerFromCPU(dev, tex, src, 0, cutout, fullSize)
}

func allocProceduralMips(dev *wgpu.Device, downGroup *wgpu.BindGroupLayout, dims [][2]int, format gputypes.TextureFormat) ([]proceduralMip, error) {
	mips := make([]proceduralMip, len(dims))
	for m, d := range dims {
		usage := gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopySrc
		if m == 0 {
			usage = gputypes.TextureUsageCopyDst | gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopySrc
		}
		mip := proceduralMip{w: d[0], h: d[1]}
		var err error
		mip.tex, err = dev.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "nt3d gpu mip scratch",
			Size:          wgpu.Extent3D{Width: uint32(d[0]), Height: uint32(d[1]), DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     wgpu.TextureDimension2D,
			Format:        format,
			Usage:         usage,
		})
		if err != nil {
			releaseProceduralMips(mips[:m])
			return nil, err
		}
		mip.view, err = dev.CreateTextureView(mip.tex, nil)
		if err != nil {
			mip.tex.Release()
			releaseProceduralMips(mips[:m])
			return nil, err
		}
		if m > 0 {
			mip.downBind, err = dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
				Layout:  downGroup,
				Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: mips[m-1].view}},
			})
			if err != nil {
				mip.view.Release()
				mip.tex.Release()
				releaseProceduralMips(mips[:m])
				return nil, err
			}
		}
		mips[m] = mip
	}
	return mips, nil
}

func encodeGPUMipDownsampleLayer(enc *wgpu.CommandEncoder, downPipe *wgpu.RenderPipeline, mips []proceduralMip, dstTex *wgpu.Texture, dstLayer uint32, dstOldUsage gputypes.TextureUsage) error {
	for m := 1; m < len(mips); m++ {
		if m > 1 {
			enc.TransitionTextures([]wgpu.TextureBarrier{{
				Texture: mips[m-1].tex,
				Usage: wgpu.TextureUsageTransition{
					OldUsage: gputypes.TextureUsageRenderAttachment,
					NewUsage: gputypes.TextureUsageTextureBinding,
				},
			}})
		}
		mpass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			ColorAttachments: []wgpu.RenderPassColorAttachment{{
				View:    mips[m].view,
				LoadOp:  gputypes.LoadOpClear,
				StoreOp: gputypes.StoreOpStore,
			}},
		})
		if err != nil {
			return err
		}
		mpass.SetPipeline(downPipe)
		mpass.SetBindGroup(0, mips[m].downBind, nil)
		mpass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		if err := mpass.End(); err != nil {
			return err
		}
	}
	preCopy := make([]wgpu.TextureBarrier, 0, len(mips)+1)
	for m := range mips {
		oldUsage := gputypes.TextureUsageTextureBinding
		if m == len(mips)-1 {
			oldUsage = gputypes.TextureUsageRenderAttachment
		}
		preCopy = append(preCopy, wgpu.TextureBarrier{
			Texture: mips[m].tex,
			Usage:   wgpu.TextureUsageTransition{OldUsage: oldUsage, NewUsage: gputypes.TextureUsageCopySrc},
		})
	}
	preCopy = append(preCopy, wgpu.TextureBarrier{
		Texture: dstTex,
		Usage:   wgpu.TextureUsageTransition{OldUsage: dstOldUsage, NewUsage: gputypes.TextureUsageCopyDst},
	})
	enc.TransitionTextures(preCopy)
	for m, mip := range mips {
		enc.CopyTextureToTexture(mip.tex, dstTex, []wgpu.TextureCopy{{
			Source:      wgpu.ImageCopyTexture{Texture: mip.tex, MipLevel: 0, Aspect: gputypes.TextureAspectAll},
			Destination: wgpu.ImageCopyTexture{Texture: dstTex, MipLevel: uint32(m), Origin: wgpu.Origin3D{Z: dstLayer}, Aspect: gputypes.TextureAspectAll},
			Size:        wgpu.Extent3D{Width: uint32(mip.w), Height: uint32(mip.h), DepthOrArrayLayers: 1},
		}})
	}
	postCopy := make([]wgpu.TextureBarrier, 0, len(mips)+1)
	for m, mip := range mips {
		nextUsage := gputypes.TextureUsageRenderAttachment
		if m == 0 {
			nextUsage = gputypes.TextureUsageTextureBinding
		}
		postCopy = append(postCopy, wgpu.TextureBarrier{
			Texture: mip.tex,
			Usage:   wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopySrc, NewUsage: nextUsage},
		})
	}
	postCopy = append(postCopy, wgpu.TextureBarrier{
		Texture: dstTex,
		Usage:   wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopyDst, NewUsage: gputypes.TextureUsageTextureBinding},
	})
	enc.TransitionTextures(postCopy)
	return nil
}

func (g *gpuRenderer) writeTextureGPUMipsLayer(dev *wgpu.Device, enc *wgpu.CommandEncoder, dstTex *wgpu.Texture, src *Texture, layer int, dstOldUsage gputypes.TextureUsage, td *sharedTexData) (int64, error) {
	w, h := src.width, src.height
	dims := mipDims(w, h)
	if len(dims) <= 1 {
		return writeTextureLayerFromCPU(dev, dstTex, src, layer, false, true)
	}
	downGroup, downPipe, err := g.ensureProcDownPipeline(dev, src.data)
	if err != nil {
		return 0, err
	}
	format := gputypes.TextureFormatRGBA8UnormSrgb
	if src.data {
		format = gputypes.TextureFormatRGBA8Unorm
	}

	if enc != nil && td != nil && src.Layers() == 1 {
		var mips []proceduralMip
		if g.shared != nil {
			g.shared.mu.Lock()
		}
		mips = td.gpuMips
		if g.shared != nil {
			g.shared.mu.Unlock()
		}
		if len(mips) == 0 {
			allocated, err := allocProceduralMips(dev, downGroup, dims, format)
			if err != nil {
				return 0, err
			}
			if g.shared != nil {
				g.shared.mu.Lock()
			}
			if len(td.gpuMips) == 0 {
				td.gpuMips = allocated
				mips = allocated
			} else {
				mips = td.gpuMips
				releaseProceduralMips(allocated)
			}
			if g.shared != nil {
				g.shared.mu.Unlock()
			}
		}
		src.cpuMu.RLock()
		pix := src.layerPixelsLocked(layer)
		if src.cpuReleased.Load() || pix == nil {
			src.cpuMu.RUnlock()
			return 0, ErrCPUReleased
		}
		lsize := wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}
		err = dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: mips[0].tex, MipLevel: 0},
			pix,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(w * 4), RowsPerImage: uint32(h)},
			&lsize,
		)
		src.cpuMu.RUnlock()
		if err != nil {
			return 0, err
		}
		if err := encodeGPUMipDownsampleLayer(enc, downPipe, mips, dstTex, uint32(layer), dstOldUsage); err != nil {
			return 0, err
		}
		return int64(w * h * 4), nil
	}

	if g.gpuMipScratch.w != w || g.gpuMipScratch.h != h || g.gpuMipScratch.data != src.data || len(g.gpuMipScratch.mips) != len(dims) {
		g.gpuMipScratch.release()
		mips, err := allocProceduralMips(dev, downGroup, dims, format)
		if err != nil {
			return 0, err
		}
		g.gpuMipScratch = gpuMipScratch{w: w, h: h, data: src.data, mips: mips}
	}
	src.cpuMu.RLock()
	pix := src.layerPixelsLocked(layer)
	if src.cpuReleased.Load() || pix == nil {
		src.cpuMu.RUnlock()
		return 0, ErrCPUReleased
	}
	lsize := wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}
	err = dev.Queue().WriteTexture(
		&wgpu.ImageCopyTexture{Texture: g.gpuMipScratch.mips[0].tex, MipLevel: 0},
		pix,
		&wgpu.ImageDataLayout{BytesPerRow: uint32(w * 4), RowsPerImage: uint32(h)},
		&lsize,
	)
	src.cpuMu.RUnlock()
	if err != nil {
		return 0, err
	}
	mipEnc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "nt3d gpu mipmaps"})
	if err != nil {
		return 0, err
	}
	if err := encodeGPUMipDownsampleLayer(mipEnc, downPipe, g.gpuMipScratch.mips, dstTex, uint32(layer), dstOldUsage); err != nil {
		mipEnc.DiscardEncoding()
		return 0, err
	}
	cmd, err := mipEnc.Finish()
	if err != nil {
		return 0, err
	}
	if _, err := dev.Queue().Submit(cmd); err != nil {
		cmd.Release()
		return 0, err
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
	return int64(w * h * 4), nil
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
	totalBytes, err := writeTextureMipChain(dev, tex, levels)
	if err != nil {
		tex.Release()
		return nil, err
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

func arrayMaterialEntries() []gputypes.BindGroupLayoutEntry {
	entries := make([]gputypes.BindGroupLayoutEntry, 0, 11)
	for i := range 5 {
		dim := gputypes.TextureViewDimension2DArray
		if i == 4 {
			dim = gputypes.TextureViewDimension2D // LightMap stays a 2D texture.
		}
		entries = append(entries,
			gputypes.BindGroupLayoutEntry{
				Binding:    uint32(i * 2),
				Visibility: wgpu.ShaderStageFragment,
				Texture:    &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: dim},
			},
			gputypes.BindGroupLayoutEntry{
				Binding:    uint32(i*2 + 1),
				Visibility: wgpu.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		)
	}
	entries = append(entries, gputypes.BindGroupLayoutEntry{
		Binding:    10,
		Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment,
		Buffer: &gputypes.BufferBindingLayout{
			Type:           gputypes.BufferBindingTypeReadOnlyStorage,
			MinBindingSize: 32,
		},
	})
	return entries
}

func (g *gpuRenderer) ensureArrayTexturePipelines(dev *wgpu.Device) error {
	if err := g.ensureTexturePipelines(dev); err != nil {
		return err
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.arrayShader == nil {
		mod, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{
			Label: "nt3d layered",
			WGSL:  layeredSceneShaderSource(),
		})
		if err != nil {
			return err
		}
		g.shared.arrayShader = mod
	}
	if g.shared.arrayMaterialBindLayout == nil {
		bl, err := dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
			Label:   "nt3d layered material",
			Entries: arrayMaterialEntries(),
		})
		if err != nil {
			return err
		}
		g.shared.arrayMaterialBindLayout = bl
	}
	if g.shared.arrayTextureLayout == nil {
		pl, err := dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
			Label:            "nt3d layered texture layout",
			BindGroupLayouts: []*wgpu.BindGroupLayout{g.bindLayout, g.shadowLayout, g.shared.arrayMaterialBindLayout},
		})
		if err != nil {
			return err
		}
		g.shared.arrayTextureLayout = pl
	}
	if g.shared.defaultLayerBuffer == nil {
		var def [32]byte
		one := math.Float32bits(1)
		negOne := math.Float32bits(-1)
		for _, off := range []int{0, 4, 8, 12, 16} {
			binary.LittleEndian.PutUint32(def[off:], one)
		}
		for _, off := range []int{20, 24} {
			binary.LittleEndian.PutUint32(def[off:], negOne)
		}
		buf, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "nt3d default layer style",
			Size:  32,
			Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
		})
		if err != nil {
			return err
		}
		if err := dev.Queue().WriteBuffer(buf, 0, def[:]); err != nil {
			buf.Release()
			return err
		}
		g.shared.defaultLayerBuffer = buf
	}
	g.arrayShader = g.shared.arrayShader
	g.arrayMaterialBindLayout = g.shared.arrayMaterialBindLayout
	g.arrayTextureLayout = g.shared.arrayTextureLayout
	return nil
}

func (g *gpuRenderer) maxTextureArrayLayers(dev *wgpu.Device) uint32 {
	if g.arrayLayerLimit > 0 {
		return g.arrayLayerLimit
	}
	if dev != nil {
		if lim := dev.Limits().MaxTextureArrayLayers; lim > 0 {
			return lim
		}
	}
	return 256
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

// releasedTexHolds reports whether a CPU-release retain still points at td.
// The caller holds the session lock.
func releasedTexHolds(s *gpuShared, td *sharedTexData) bool {
	for _, held := range s.releasedTexData {
		if held == td {
			return true
		}
	}
	return false
}

func isStandInTexture(src *Texture) bool {
	return src == whiteMap || src == normalMap(nil) || src == ormMap(nil) || src == emissiveMap(nil) || src == lightMapTexture(nil)
}

func (g *gpuRenderer) ensureUploadedTexture(dev *wgpu.Device, enc *wgpu.CommandEncoder, key textureKey, sceneID uint64, manual bool, usedExternal *map[externalKey]bool) (uploadedBytes int64, err error) {
	src := key.src
	if src == nil || src.shader != "" {
		return 0, nil
	}
	if maxLayers := g.maxTextureArrayLayers(dev); uint32(src.Layers()) > maxLayers {
		return 0, fmt.Errorf("nt3d: texture layer count %d exceeds device maxTextureArrayLayers (%d)", src.Layers(), maxLayers)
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
			t = newViewTexture(cached)
			g.textures[key] = t
		} else if existingData := g.shared.texData[dk]; existingData != nil {
			existingData.refs++
			td = existingData
		} else if rk := (releasedTexKey{texID: src.ensureID(), cutout: key.cutout, fullSize: key.fullSize}); g.shared.releasedTexData[rk] != nil {
			existingData := g.shared.releasedTexData[rk]
			existingData.refs++
			existingData.key = dk
			if g.shared.texData == nil {
				g.shared.texData = make(map[sharedTexDataKey]*sharedTexData)
			}
			g.shared.texData[dk] = existingData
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
		st := &sharedTexture{tex: td.tex, view: td.view, arrayView: td.arrayView, sampler: sampler, shared: g.shared, data: td, key: key, refs: 1, byteSize: td.byteSize}
		g.shared.mu.Lock()
		g.shared.textures[key] = st
		g.shared.mu.Unlock()
		t = newViewTexture(st)
		g.textures[key] = t
	}
	useGPUMips := src.gpuMipmaps && !key.cutout && !key.fullSize && !src.noMipmaps && len(src.hdr) == 0
	if t == nil {
		if src.isCPUReleased() {
			return 0, ErrCPUReleased
		}
		startRev := src.revision.Load()
		startLayerRev := src.snapshotLayerRev()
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
			addr := gputypes.AddressModeClampToEdge
			if key.repeat {
				addr = gputypes.AddressModeRepeat
			}
			w, h := src.width, src.height
			nLayers := src.Layers()
			mipCount := 1
			if !key.fullSize && !src.noMipmaps {
				mipCount = len(mipDims(w, h))
			}
			format := gputypes.TextureFormatRGBA8UnormSrgb
			if src.data {
				format = gputypes.TextureFormatRGBA8Unorm
			}
			tex, tErr := dev.CreateTexture(&wgpu.TextureDescriptor{
				Label:         "nt3d texture",
				Size:          wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: uint32(nLayers)},
				MipLevelCount: uint32(mipCount),
				SampleCount:   1,
				Dimension:     wgpu.TextureDimension2D,
				Format:        format,
				Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
			})
			if tErr != nil {
				return 0, tErr
			}
			var ub int64
			curUsage := gputypes.TextureUsageNone
			for layer := range nLayers {
				var lb int64
				if useGPUMips {
					lb, err = g.writeTextureGPUMipsLayer(dev, nil, tex, src, layer, curUsage, nil)
					curUsage = gputypes.TextureUsageTextureBinding
				} else {
					lb, err = writeTextureLayerFromCPU(dev, tex, src, layer, key.cutout, key.fullSize)
				}
				if err != nil {
					tex.Release()
					return 0, err
				}
				ub += lb
			}
			arrayView, avErr := dev.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
				Dimension:       gputypes.TextureViewDimension2DArray,
				BaseArrayLayer:  0,
				ArrayLayerCount: uint32(nLayers),
				BaseMipLevel:    0,
				MipLevelCount:   uint32(mipCount),
			})
			if avErr != nil {
				tex.Release()
				return 0, avErr
			}
			view := arrayView
			if nLayers == 1 {
				var vErr error
				view, vErr = dev.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
					Dimension:       gputypes.TextureViewDimension2D,
					BaseArrayLayer:  0,
					ArrayLayerCount: 1,
					BaseMipLevel:    0,
					MipLevelCount:   uint32(mipCount),
				})
				if vErr != nil {
					arrayView.Release()
					tex.Release()
					return 0, vErr
				}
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
				if arrayView != view {
					arrayView.Release()
				}
				view.Release()
				tex.Release()
				return 0, sErr
			}
			t = &gpuTexture{tex: tex, view: view, arrayView: arrayView, sampler: sampler, byteSize: ub}
		}
		uploadedBytes = t.byteSize
		g.shared.mu.Lock()
		if g.shared.texData == nil {
			g.shared.texData = make(map[sharedTexDataKey]*sharedTexData)
		}
		td = &sharedTexData{tex: t.tex, view: t.view, arrayView: t.arrayView, byteSize: t.byteSize, key: dk, refs: 1, layerRev: startLayerRev}
		td.revision.Store(startRev)
		g.shared.texData[dk] = td
		st := &sharedTexture{tex: t.tex, view: t.view, arrayView: t.arrayView, sampler: t.sampler, shared: g.shared, data: td, key: key, refs: 1, byteSize: t.byteSize}
		g.shared.textures[key] = st
		g.shared.mu.Unlock()
		t.data = td
		t.shared = st
		g.textures[key] = t
		g.textureUploads++
		g.shared.recordTextureUpload(g.stagingUpload, uploadedBytes, isStandInTexture(src))
	} else if t.data != nil && len(src.hdr) == 0 {
		if curRev := src.revision.Load(); t.data.revision.Load() != curRev {
			nLayers := src.Layers()
			var ub int64
			if nLayers <= 1 {
				if useGPUMips {
					ub, err = g.writeTextureGPUMipsLayer(dev, enc, t.data.tex, src, 0, gputypes.TextureUsageTextureBinding, t.data)
				} else {
					ub, err = writeTextureLayerFromCPU(dev, t.data.tex, src, 0, key.cutout, key.fullSize)
				}
				if err != nil {
					return 0, err
				}
			} else {
				curLayerRev := src.snapshotLayerRev()
				for layer := range nLayers {
					var prev uint64
					if layer < len(t.data.layerRev) {
						prev = t.data.layerRev[layer]
					}
					var next uint64
					if layer < len(curLayerRev) {
						next = curLayerRev[layer]
					}
					if len(curLayerRev) > 0 && next == prev {
						continue
					}
					var lb int64
					if useGPUMips {
						lb, err = g.writeTextureGPUMipsLayer(dev, enc, t.data.tex, src, layer, gputypes.TextureUsageTextureBinding, t.data)
					} else {
						lb, err = writeTextureLayerFromCPU(dev, t.data.tex, src, layer, key.cutout, key.fullSize)
					}
					if err != nil {
						return 0, err
					}
					ub += lb
				}
				t.data.layerRev = curLayerRev
			}
			t.data.revision.Store(curRev)
			uploadedBytes += ub
			g.textureUploads++
			g.shared.recordTextureUpload(g.stagingUpload, ub, isStandInTexture(src))
		}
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

func (g *gpuRenderer) recordSceneLive(live *sceneLiveSet) *sceneLiveSet {
	if live == nil {
		return nil
	}
	if g.sceneLiveSeen == nil {
		g.sceneLiveSeen = make(map[uint64]*sceneLiveSet, 2)
	}
	cur := g.sceneLiveSeen[live.sceneID]
	if cur == nil || live.seq > cur.seq {
		g.sceneLiveSeen[live.sceneID] = live
		return live
	}
	return cur
}

func (g *gpuRenderer) evictRetiredTextures(live *sceneLiveSet, manualUsed map[textureKey]bool) {
	if live != nil {
		g.recordSceneLive(live)
		if g.texRetireSeq == nil {
			g.texRetireSeq = make(map[uint64]uint64, 2)
		}
		if live.seq <= g.texRetireSeq[live.sceneID] {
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
				g.releaseBindsUsingTexture(t)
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
			g.releaseBindsUsingTexture(t)
			t.release()
			delete(g.textures, key)
		}
	}
}

func (g *gpuRenderer) ensureMaterialBind(dev *wgpu.Device, m *Material, aniso int) (*wgpu.BindGroup, error) {
	if m.layered() {
		if g.arrayMaterialBindLayout == nil || g.arrayTextureLayout == nil || g.arrayShader == nil {
			if err := g.ensureArrayTexturePipelines(dev); err != nil {
				return nil, err
			}
		}
		if _, err := g.ensureLayerBuffer(dev, m); err != nil {
			return nil, err
		}
	}
	mk := g.materialKey(m, aniso)
	if bind := g.materialBinds[mk]; bind != nil {
		return bind, nil
	}
	entries := []wgpu.BindGroupEntry{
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
	}
	layout := g.materialBindLayout
	if mk.layered {
		layout = g.arrayMaterialBindLayout
		bufSize := uint64(32)
		if m != nil && m.Layers != nil {
			bufSize = uint64(len(m.Layers.packed) * 32)
		}
		entries = append(entries, wgpu.BindGroupEntry{Binding: 10, Buffer: mk.layerBuf, Size: bufSize})
	}
	bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Layout:  layout,
		Entries: entries,
	})
	if err != nil {
		return nil, err
	}
	g.materialBinds[mk] = bind
	return bind, nil
}

// prepareTextures uploads any new image textures on active draws, caches
// material bind groups, and releases textures retired by the Scene.
func (g *gpuRenderer) prepareTextures(dev *wgpu.Device, enc *wgpu.CommandEncoder, f Frame, drawn []bool) error {
	if g.shared != nil {
		g.shared.drainDeferredReleases()
	}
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
		manualUsed = make(map[textureKey]bool, len(g.activeDraws)*2)
	}

	var usedExternal map[externalKey]bool
	var spriteBuf [16]textureKey
	spriteKeys := spriteBuf[:0]
	needTextured := false
	aniso := f.anisotropy()
	var keyBuf [7]textureKey
	skipReleased := g.shared != nil && g.shared.skipReleasedCPU.Load()

	kept := g.activeDraws[:0]
	for _, di := range g.activeDraws {
		d := &f.Draws[di]
		geom := &d.Geometry
		keys, sk, hasSprite, texNeeded := drawTextureKeys(&keyBuf, geom, &d.state, aniso)
		drawSkipped := false
		for _, key := range keys {
			if manual && key.src != nil && key.src.shader == "" && !isStandInTexture(key.src) {
				manualUsed[key] = true
			}
			if _, err := g.ensureUploadedTexture(dev, enc, key, sceneID, manual, &usedExternal); err != nil {
				if errors.Is(err, ErrCPUReleased) {
					if skipReleased {
						drawSkipped = true
						drawn[di] = false
						g.shared.skippedReleasedCPU.Add(1)
						break
					}
					return cpuReleasedTextureError(d.Node, d.Name, key.src)
				}
				return err
			}
		}
		if drawSkipped {
			continue
		}
		if texNeeded {
			needTextured = true
		}
		if hasSprite {
			spriteKeys = append(spriteKeys, sk)
		}
		kept = append(kept, di)
	}
	g.activeDraws = kept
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
	for _, di := range g.activeDraws {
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
