// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed wgsl/volume.wgsl
var volumeShaderFile string

// A volume's samples are one of three kinds of 3D texture, each with its own
// compilation of the volume shader, bind group layout and pipelines.
//
// An 8-bit volume is an r8unorm texture, which every device filters: one
// filtered read a sample. A 16-bit volume is an r16uint texture holding the
// samples' bits, signed or not, read eight at a time and mixed in the
// shader. The formats that would let the sampler mix 16-bit samples are not
// to be had everywhere: r16unorm and r16snorm need a device feature
// (texture-formats-tier1), r32float is filterable only with another
// (float32-filterable) and doubles the memory, and r16float keeps whole
// numbers only to 2048. r16uint is exact, as small as the samples, and core
// WebGPU. A float32 volume is an r32float texture, read and mixed the same
// way, as a texture that is not filtered: also core WebGPU.
//
// A volume drawn in bricks (render_volume_bricks.go) has three more: the
// same three formats as an atlas of bricks, found through a page table and
// always read eight samples at a time.
const (
	volumeFiltered = iota
	volumeLoaded
	volumeLoadedFloat
	volumeBricked  // The first of the three kinds of atlas, in the same order.
	volumeVariants = 2 * volumeBricked
)

// volumeVariant is the kind of texture a volume's samples make.
func volumeVariant(v *Volume, bricked bool) int {
	variant := volumeLoaded
	switch v.format {
	case VolumeUint8:
		variant = volumeFiltered
	case VolumeFloat32:
		variant = volumeLoadedFloat
	}
	if bricked {
		variant += volumeBricked
	}
	return variant
}

// volumeUniformSize is the bytes of the volume shader's VolumeUniforms,
// which volumeCaster.uniform writes; a layout test compares them.
const volumeUniformSize = 3*64 + 11*16 + volumeCasterClips*16 + MaxVolumeSections*64 + MaxVolumeOutlineEdges*48 + 2*volumeLUTSize*16 + volumeLUTSize/4*16

// volumeShaderSections are the parts of the volume shader that only some
// kinds of texture use.
var volumeShaderSections = []string{"FILTERED", "UNORM", "UINT", "FLOAT", "LOADED", "BRICKED"}

// volumeShaderSource is the volume shader for one kind of texture: the
// file with the other kind's section cut out and its constants filled in.
func volumeShaderSource(variant int) string {
	bricked, kind := variant >= volumeBricked, variant%volumeBricked
	keep := map[string]bool{
		"FILTERED": kind == volumeFiltered && !bricked, "UNORM": kind == volumeFiltered && bricked,
		"UINT": kind == volumeLoaded, "FLOAT": kind == volumeLoadedFloat,
		"LOADED": kind != volumeFiltered && !bricked, "BRICKED": bricked,
	}
	src := volumeShaderFile
	for _, section := range volumeShaderSections {
		if keep[section] {
			continue
		}
		begin, end := "// BEGIN_"+section+"\n", "// END_"+section+"\n"
		if i, j := strings.Index(src, begin), strings.Index(src, end); i >= 0 && j > i {
			src = src[:i] + src[j+len(end):]
		}
	}
	return strings.NewReplacer(
		"MAX_STEPS", strconv.Itoa(MaxVolumeSteps)+".0",
		"LUT_SIZE", strconv.Itoa(volumeLUTSize)+"u",
		"LUT_QUARTER", strconv.Itoa(volumeLUTSize/4)+"u",
		"MAX_CLIPS", strconv.Itoa(volumeCasterClips)+"u",
		"MAX_SECTIONS", strconv.Itoa(MaxVolumeSections)+"u",
		"MAX_EDGES", strconv.Itoa(MaxVolumeOutlineEdges)+"u",
		"EDGE_BIAS", strconv.FormatFloat(outlineBias, 'g', -1, 32),
		"SLAB_STEPS", strconv.Itoa(volumeSlabSteps)+".0",
		"OPAQUE", strconv.FormatFloat(volumeOpaque, 'g', -1, 32),
	).Replace(src)
}

// uniform appends the caster as the volume shader's VolumeUniforms.
func (c *volumeCaster) uniform(dst []byte) []byte {
	flag := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	dst = appendFloats(dst, c.inverse[:]...)
	dst = appendFloats(dst, c.toLocal[:]...)
	dst = appendFloats(dst, c.toGrid[:]...)
	dst = appendFloats(dst, c.eye.X, c.eye.Y, c.eye.Z, flag(c.perspective))
	dst = appendFloats(dst, c.right.X, c.right.Y, c.right.Z, float32(c.mode))
	dst = appendFloats(dst, c.up.X, c.up.Y, c.up.Z, float32(c.clipCount))
	dst = appendFloats(dst, c.forward.X, c.forward.Y, c.forward.Z, flag(c.vol.format == VolumeInt16))
	dst = appendFloats(dst, float32(c.vol.size[0]), float32(c.vol.size[1]), float32(c.vol.size[2]), c.step)
	dst = appendFloats(dst, c.lo, c.scale, c.stepLengths, float32(c.sectionCount))
	dst = appendFloats(dst, float32(c.vol.brick), flag(c.linear), 0, 0)
	dst = appendFloats(dst, c.frame[0], c.frame[1], float32(c.edgeCount), 0)
	dst = appendFloats(dst, c.light.X, c.light.Y, c.light.Z, flag(c.lit))
	dst = appendFloats(dst, c.ambient, c.diffuse, c.specular, c.shininess)
	dst = appendFloats(dst, c.edgeScale, c.gradientOpacity, 0, 0)
	for i := range c.clips {
		dst = appendFloats(dst, c.clips[i][:]...)
	}
	for i := range c.sections {
		s := &c.sections[i]
		dst = appendFloats(dst, s.plane[:]...)
		dst = appendFloats(dst, s.opacity, s.far, float32(s.slab), flag(s.transfer))
		dst = appendFloats(dst, s.lo, s.scale, 0, 0)
		dst = appendFloats(dst, s.tint[0], s.tint[1], s.tint[2], 0)
	}
	for i := range c.edges {
		e := &c.edges[i]
		dst = appendFloats(dst, e.a[0], e.a[1], e.a[2], e.half)
		dst = appendFloats(dst, e.b[0], e.b[1], e.b[2], float32(2*e.group)+flag(e.through))
		dst = appendFloats(dst, e.color[:]...)
	}
	for i := range c.lut {
		dst = appendFloats(dst, c.lut[i][:]...)
	}
	for i := range c.sectionLUT {
		dst = appendFloats(dst, c.sectionLUT[i][:]...)
	}
	return appendFloats(dst, c.opacity[:]...)
}

// gpuVolumeShared is what a device holds for volumes, shared by its views:
// the shader, layouts and pipelines of each kind of texture, made when a
// frame first draws a volume of that kind, and every uploaded volume's
// texture, by the volume's identity. A volume never changes, so its texture
// is uploaded once and serves every node, view and frame that shows it.
type gpuVolumeShared struct {
	shaders   [volumeVariants]*wgpu.ShaderModule
	groups    [volumeVariants]*wgpu.BindGroupLayout
	layouts   [volumeVariants]*wgpu.PipelineLayout
	pipelines [volumeVariants][2]*wgpu.RenderPipeline // By the scene pass's sample count.
	sampler   *wgpu.Sampler
	textures  map[uint64]*sharedVolume
	budget    VolumeBudget
	clock     uint32 // Counts the frames that prepared volumes.
}

// sharedVolume is a volume's samples on a device, counted by the views that
// hold it.
type sharedVolume struct {
	tex   *wgpu.Texture
	view  *wgpu.TextureView
	bytes int64
	refs  int
	// bricks is set, and tex is not, for a volume drawn in bricks; plan is
	// what decided which, and how many bricks' room there is.
	bricks *gpuBricks
	plan   volumePlan
}

func (sv *sharedVolume) release() {
	if sv.bricks != nil {
		sv.bricks.release()
	}
	if sv.view != nil {
		sv.view.Release()
	}
	if sv.tex != nil {
		sv.tex.Release()
	}
}

// samples is the texture view a draw's bind group reads the samples from.
func (sv *sharedVolume) samples() *wgpu.TextureView {
	if sv.bricks != nil {
		return sv.bricks.atlasView
	}
	return sv.view
}

// volumePlan is how a device holds a volume: whole, or as an atlas of so
// many slots.
type volumePlan struct {
	bricked bool
	grid    [3]int
}

// planVolume decides how a device holds a volume. It is held whole where it
// can be: when it has its samples, a 3D texture can be as large, and the
// budget allows as much.
func planVolume(dev *wgpu.Device, v *Volume, budget VolumeBudget) volumePlan {
	limit := volumeTextureLimit(dev)
	if limit == 0 {
		limit = MaxVolumeDimension
	}
	if v.source == nil && uint32(max(v.size[0], v.size[1], v.size[2])) <= limit && v.ByteSize() <= budget.Bytes {
		return volumePlan{}
	}
	return volumePlan{bricked: true, grid: brickSlots(v, budget.Bytes, limit)}
}

func (s *gpuVolumeShared) release() {
	for i := range s.pipelines {
		for _, p := range s.pipelines[i] {
			if p != nil {
				p.Release()
			}
		}
		if s.layouts[i] != nil {
			s.layouts[i].Release()
		}
		if s.groups[i] != nil {
			s.groups[i].Release()
		}
		if s.shaders[i] != nil {
			s.shaders[i].Release()
		}
	}
	if s.sampler != nil {
		s.sampler.Release()
	}
	for _, t := range s.textures {
		t.release()
	}
	*s = gpuVolumeShared{}
}

// gpuVolume is a view's hold on a volume's texture, and who keeps it: the
// scenes whose frames showed it, or the last frame built by hand.
type gpuVolume struct {
	shared *sharedVolume
	id     uint64
	owner  assetOwner
}

// gpuVolumeDraw is one volume draw of a frame: its uniform, and the bind
// group over that, the volume's texture and the scene's depth snapshot. A
// view keeps them from frame to frame; the group is made again when the
// texture or the snapshot is another.
type gpuVolumeDraw struct {
	index          int // The frame's draw.
	variant        int
	uniform        *wgpu.Buffer
	bind           *wgpu.BindGroup
	samples, depth *wgpu.TextureView // What bind holds.
	pages          *wgpu.TextureView // A bricked volume's page table.
}

func (d *gpuVolumeDraw) release() {
	if d.bind != nil {
		d.bind.Release()
	}
	if d.uniform != nil {
		d.uniform.Release()
	}
	*d = gpuVolumeDraw{}
}

// gpuVolumes is a view's volumes: the textures it holds, and its draws, of
// which the first count are the frame's.
type gpuVolumes struct {
	held      map[*Volume]*gpuVolume
	draws     []*gpuVolumeDraw
	count     int
	retireSeq map[uint64]uint64
	scratch   []byte
}

// volumeUploadSlab is about how many bytes of a volume one queue write
// carries: whole slices, so that a large volume is not one large write.
const volumeUploadSlab = 4 << 20

// volumeAbsentBricks says which of a volume's bricks a software caster
// leaves out, if any; tests stand in for it, to draw in software the
// picture a device draws that holds only some.
var volumeAbsentBricks = func(*Volume) []bool { return nil }

// volumeTextureLimit is the most samples along one side of a 3D texture a
// device holds; tests stand in for it.
var volumeTextureLimit = func(dev *wgpu.Device) uint32 { return dev.Limits().MaxTextureDimension3D }

// uploadVolume makes a whole volume's texture on a device and writes its
// samples, as they are stored.
func uploadVolume(dev *wgpu.Device, v *Volume) (*sharedVolume, error) {
	nx, ny, nz := v.size[0], v.size[1], v.size[2]
	format, bpp := volumeTextureFormat(v.format), v.format.Bytes()
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "nt3d volume", Size: wgpu.Extent3D{Width: uint32(nx), Height: uint32(ny), DepthOrArrayLayers: uint32(nz)},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: format,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %d×%d×%d %s texture: %w", ErrVolume, nx, ny, nz, v.format, err)
	}
	slice := nx * ny
	slices := max(1, volumeUploadSlab/(slice*bpp))
	var scratch []byte
	for z := 0; z < nz; z += slices {
		n := min(slices, nz-z)
		first, end := z*slice, (z+n)*slice
		var data []byte
		switch v.format {
		case VolumeUint8:
			data = v.u8[first:end]
		case VolumeInt16:
			scratch = scratch[:0]
			for _, s := range v.i16[first:end] {
				scratch = append(scratch, byte(s), byte(uint16(s)>>8))
			}
			data = scratch
		case VolumeUint16:
			scratch = scratch[:0]
			for _, s := range v.u16[first:end] {
				scratch = append(scratch, byte(s), byte(s>>8))
			}
			data = scratch
		default:
			scratch = scratch[:0]
			for _, s := range v.f32[first:end] {
				bits := math.Float32bits(s)
				scratch = append(scratch, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
			}
			data = scratch
		}
		err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, Origin: wgpu.Origin3D{Z: uint32(z)}}, data,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(nx * bpp), RowsPerImage: uint32(ny)},
			&wgpu.Extent3D{Width: uint32(nx), Height: uint32(ny), DepthOrArrayLayers: uint32(n)})
		if err != nil {
			tex.Release()
			return nil, err
		}
	}
	view, err := dev.CreateTextureView(tex, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D})
	if err != nil {
		tex.Release()
		return nil, err
	}
	return &sharedVolume{tex: tex, view: view, bytes: int64(v.Bytes())}, nil
}

// holdVolume is the view's hold on a volume's texture, uploading it if no
// view of the device has, and the bytes that took. A volume drawn in bricks
// gets its atlas here, empty: loadBricks fills it. A hold made under
// another budget, one that would now hold the volume otherwise, is made
// again.
func (g *gpuRenderer) holdVolume(dev *wgpu.Device, v *Volume) (*gpuVolume, int64, error) {
	vs := &g.volumes
	g.shared.mu.Lock()
	if g.volumeBudgetSet {
		g.shared.volume.budget, g.volumeBudgetSet = g.volumeBudget, false
	}
	budget := g.shared.volume.budget.filled()
	g.shared.mu.Unlock()
	plan := planVolume(dev, v, budget)
	if h := vs.held[v]; h != nil {
		if h.shared.plan == plan {
			return h, 0, nil
		}
		owner := h.owner
		g.dropVolume(v, h)
		h, uploaded, err := g.holdVolume(dev, v)
		if h != nil {
			h.owner = owner
		}
		return h, uploaded, err
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if g.shared.volume.textures == nil {
		g.shared.volume.textures = make(map[uint64]*sharedVolume)
	}
	uploaded := int64(0)
	sv := g.shared.volume.textures[v.id]
	if sv != nil && sv.plan != plan {
		// Another view holds it as an earlier budget had it, until it next
		// draws; this one starts over.
		sv = nil
	}
	if sv == nil {
		var err error
		if plan.bricked {
			var b *gpuBricks
			if b, err = newBricks(dev, v, plan.grid); err != nil {
				return nil, 0, err
			}
			b.stats.BudgetBytes = budget.Bytes
			sv = &sharedVolume{bricks: b, bytes: b.stats.Bytes}
		} else {
			if sv, err = uploadVolume(dev, v); err != nil {
				return nil, 0, err
			}
			uploaded = sv.bytes
			g.shared.recordTextureUpload(g.stagingUpload, sv.bytes, false)
		}
		sv.plan = plan
		g.shared.volume.textures[v.id] = sv
	}
	sv.refs++
	if vs.held == nil {
		vs.held = make(map[*Volume]*gpuVolume)
	}
	h := &gpuVolume{shared: sv, id: v.id}
	vs.held[v] = h
	return h, uploaded, nil
}

// volumeRemaining is about how much of a volume is still to upload: all of
// it, if no view of the device holds it, or as much as its budget lets a
// device hold; and of one held in bricks, those the last frame wanted and
// did not have.
func (g *gpuRenderer) volumeRemaining(v *Volume) (bytes int64, items int) {
	budget := VolumeBudget{}
	if g.shared != nil {
		g.shared.mu.Lock()
		defer g.shared.mu.Unlock()
		budget = g.shared.volume.budget
		if sv := g.shared.volume.textures[v.id]; sv != nil {
			if sv.bricks == nil || sv.bricks.stats.Pending == 0 {
				return 0, 0
			}
			return int64(sv.bricks.stats.Pending) * int64(v.brickBytes()), 1
		}
	}
	if g.volumeBudgetSet {
		budget = g.volumeBudget
	}
	return min(v.ByteSize(), budget.filled().Bytes), 1
}

// setVolumeBudget sets what the device spends on volumes, from when a frame
// next draws one.
func (g *gpuRenderer) setVolumeBudget(b VolumeBudget) {
	g.volumeBudget, g.volumeBudgetSet = b, true
}

// dropVolume ends the view's hold on a volume's texture, which is released
// when no view holds it, with the draws' bind groups that held it. The
// frames that drew it have been submitted (see prepareTextures).
func (g *gpuRenderer) dropVolume(v *Volume, h *gpuVolume) {
	vs := &g.volumes
	delete(vs.held, v)
	for _, d := range vs.draws {
		if d.samples == h.shared.samples() && d.bind != nil {
			d.bind.Release()
			d.bind, d.samples, d.depth, d.pages = nil, nil, nil, nil
		}
	}
	g.shared.mu.Lock()
	h.shared.refs--
	dead := h.shared.refs <= 0
	if dead && g.shared.volume.textures[h.id] == h.shared {
		delete(g.shared.volume.textures, h.id)
	}
	g.shared.mu.Unlock()
	if dead {
		h.shared.release()
	}
}

// loadBricks readies the bricks of a held volume that a draw wants, where
// the volume is drawn in bricks, and returns the bytes uploaded. c is the
// draw's caster, if it has one.
func (g *gpuRenderer) loadBricks(dev *wgpu.Device, v *Volume, h *gpuVolume, c *volumeCaster, ok bool, f *Frame, d *Draw, wait bool, allowance *int64) (int64, error) {
	b := h.shared.bricks
	if b == nil {
		return 0, nil
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	b.clock = g.shared.volume.clock
	before := *allowance
	b.want(v, c, ok, f, d)
	err := b.load(g, dev, v, wait, allowance)
	if v.source != nil && b.clock > 2 {
		v.cache.cancelUnwanted(b.clock - 2)
	}
	return before - *allowance, err
}

// volumeResidency is what the device holds of a volume.
func (g *gpuRenderer) volumeResidency(v *Volume) (VolumeResidency, bool) {
	if g.shared == nil || v == nil {
		return VolumeResidency{}, false
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	sv := g.shared.volume.textures[v.id]
	if sv == nil {
		return VolumeResidency{}, false
	}
	if sv.bricks == nil {
		return VolumeResidency{Whole: true, Bytes: sv.bytes, BudgetBytes: g.shared.volume.budget.filled().Bytes}, true
	}
	return sv.bricks.stats, true
}

// evictVolumes drops the volumes a scene no longer shows, when its frame
// says so, or, for a frame built by hand, the ones the frame before it
// showed and this one does not: as textures are kept and dropped.
func (g *gpuRenderer) evictVolumes(live *sceneLiveSet, used map[*Volume]bool) {
	vs := &g.volumes
	if live != nil {
		if vs.retireSeq == nil {
			vs.retireSeq = make(map[uint64]uint64, 2)
		}
		if live.seq <= vs.retireSeq[live.sceneID] {
			return
		}
		vs.retireSeq[live.sceneID] = live.seq
		for v, h := range vs.held {
			if !h.owner.hasScene(live.sceneID) {
				continue
			}
			if _, ok := live.vols[v]; ok {
				continue
			}
			h.owner.removeScene(live.sceneID)
			if h.owner.empty() {
				g.dropVolume(v, h)
			}
		}
		return
	}
	for v, h := range vs.held {
		if !h.owner.manual || used[v] {
			continue
		}
		h.owner.manual = false
		if h.owner.empty() {
			g.dropVolume(v, h)
		}
	}
}

// prepareVolumes takes the frame's volume draws out of the active draws,
// which the scene shader's geometry is prepared from, and readies them
// itself: each volume's texture, uploaded once (ahead of time by
// GPUSession.Upload or Warm, or here), and each draw's uniform,
// written every frame, since it holds the camera, the node's transform and
// the style, none of which the texture depends on. Bind groups wait for the
// frame's depth snapshot (bindVolumes).
func (g *gpuRenderer) prepareVolumes(dev *wgpu.Device, f Frame) error {
	vs := &g.volumes
	vs.count = 0
	g.shared.mu.Lock()
	g.shared.volume.clock++
	budget := g.shared.volume.budget
	if g.volumeBudgetSet {
		budget = g.volumeBudget
	}
	g.shared.mu.Unlock()
	// A frame uploads so much of its bricks; a picture that is returned, or
	// staged ahead of time, has all of them.
	wait := !g.session || g.stagingUpload || g.volumeWait
	allowance := budget.filled().FrameBytes
	if wait {
		allowance = math.MaxInt64
		retryVolumeSources(&f)
	}
	var used map[*Volume]bool
	if f.sceneLive != nil {
		g.evictVolumes(f.sceneLive, nil)
	} else if len(vs.held) > 0 {
		used = make(map[*Volume]bool)
	}
	kept := g.activeDraws[:0]
	var failed error
	for _, i := range g.activeDraws {
		d := &f.Draws[i]
		if !d.volume() {
			kept = append(kept, i)
			continue
		}
		if failed != nil {
			continue
		}
		caster, ok := newVolumeCaster(&f, d, f.Width, f.Height)
		if !ok {
			continue
		}
		h, _, err := g.holdVolume(dev, caster.vol)
		if err != nil {
			failed = err
			continue
		}
		if _, err = g.loadBricks(dev, caster.vol, h, &caster, true, &f, d, wait, &allowance); err != nil {
			failed = err
			continue
		}
		if r := h.shared.bricks; wait && r != nil && r.stats.Err != nil {
			failed = fmt.Errorf("nt3d: reading a volume's source: %w", r.stats.Err)
			continue
		}
		if f.sceneLive != nil {
			h.owner.addScene(f.sceneLive.sceneID)
		} else {
			h.owner.manual = true
			if used != nil {
				used[caster.vol] = true
			}
		}
		if vs.count == len(vs.draws) {
			vs.draws = append(vs.draws, &gpuVolumeDraw{})
		}
		draw := vs.draws[vs.count]
		if draw.uniform == nil {
			if draw.uniform, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d volume uniform", Size: volumeUniformSize, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
				failed = err
				continue
			}
		}
		vs.scratch = caster.uniform(vs.scratch[:0])
		if len(vs.scratch) != volumeUniformSize {
			failed = fmt.Errorf("nt3d: volume uniform is %d bytes, the shader's is %d", len(vs.scratch), volumeUniformSize)
			continue
		}
		if err = dev.Queue().WriteBuffer(draw.uniform, 0, vs.scratch); err != nil {
			failed = err
			continue
		}
		if draw.samples != h.shared.samples() && draw.bind != nil {
			draw.bind.Release()
			draw.bind = nil
		}
		draw.index, draw.variant, draw.samples, draw.pages = i, volumeVariant(caster.vol, h.shared.bricks != nil), h.shared.samples(), nil
		if h.shared.bricks != nil {
			draw.pages = h.shared.bricks.pagesView
		}
		vs.count++
	}
	g.activeDraws = kept
	if f.sceneLive == nil && used != nil {
		g.evictVolumes(nil, used)
	}
	return failed
}

// ensureVolumeVariant makes the shader and layouts of one kind of volume
// texture, once for the device. The caller holds the shared lock.
func (s *gpuVolumeShared) ensureVariant(dev *wgpu.Device, variant int) (err error) {
	if s.layouts[variant] != nil {
		return nil
	}
	if s.shaders[variant] == nil {
		if s.shaders[variant], err = dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: "nt3d volume", WGSL: volumeShaderSource(variant)}); err != nil {
			return err
		}
	}
	if s.groups[variant] == nil {
		entries := []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeDepth, ViewDimension: gputypes.TextureViewDimension2D}},
		}
		if variant == volumeFiltered {
			entries = append(entries,
				gputypes.BindGroupLayoutEntry{Binding: 2, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension3D}},
				gputypes.BindGroupLayoutEntry{Binding: 3, Visibility: wgpu.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}})
		} else {
			kind := gputypes.TextureSampleTypeUint
			switch variant % volumeBricked {
			case volumeFiltered:
				kind = gputypes.TextureSampleTypeFloat // An atlas of 8-bit samples, read and not filtered.
			case volumeLoadedFloat:
				kind = gputypes.TextureSampleTypeUnfilterableFloat
			}
			entries = append(entries,
				gputypes.BindGroupLayoutEntry{Binding: 2, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: kind, ViewDimension: gputypes.TextureViewDimension3D}})
			if variant >= volumeBricked {
				entries = append(entries,
					gputypes.BindGroupLayoutEntry{Binding: 3, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUint, ViewDimension: gputypes.TextureViewDimension3D}})
			}
		}
		if s.groups[variant], err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d volume", Entries: entries}); err != nil {
			return err
		}
	}
	if variant == volumeFiltered && s.sampler == nil {
		s.sampler, err = dev.CreateSampler(&wgpu.SamplerDescriptor{
			Label:        "nt3d volume",
			AddressModeU: gputypes.AddressModeClampToEdge, AddressModeV: gputypes.AddressModeClampToEdge, AddressModeW: gputypes.AddressModeClampToEdge,
			MagFilter: gputypes.FilterModeLinear, MinFilter: gputypes.FilterModeLinear, MipmapFilter: gputypes.FilterModeNearest, Anisotropy: 1,
		})
		if err != nil {
			return err
		}
	}
	s.layouts[variant], err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "nt3d volume", BindGroupLayouts: []*wgpu.BindGroupLayout{s.groups[variant]}})
	return err
}

// bindVolumes makes the frame's volume draws' pipelines and bind groups,
// once the frame's depth snapshot exists.
func (g *gpuRenderer) bindVolumes(dev *wgpu.Device) error {
	vs := &g.volumes
	if vs.count == 0 {
		return nil
	}
	depth := g.screen.depthView
	if depth == nil {
		return fmt.Errorf("nt3d: no scene depth snapshot for a volume to read")
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	s := &g.shared.volume
	for _, d := range vs.draws[:vs.count] {
		if err := s.ensureVariant(dev, d.variant); err != nil {
			return err
		}
		if s.pipelines[d.variant][g.sampleIdx] == nil {
			// One triangle over the target, never depth tested (each ray
			// reads the depth snapshot instead) and blended premultiplied.
			blend := gputypes.BlendStatePremultiplied()
			p, err := dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Label:        "nt3d volume",
				Layout:       s.layouts[d.variant],
				Vertex:       wgpu.VertexState{Module: s.shaders[d.variant], EntryPoint: "vs_volume"},
				Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
				DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: false, DepthCompare: gputypes.CompareFunctionAlways},
				Multisample:  g.multisample(),
				Fragment:     &wgpu.FragmentState{Module: s.shaders[d.variant], EntryPoint: "fs_volume", Targets: []gputypes.ColorTargetState{{Format: sceneFormat, Blend: &blend, WriteMask: gputypes.ColorWriteMaskAll}}},
			})
			if err != nil {
				return err
			}
			s.pipelines[d.variant][g.sampleIdx] = p
		}
		if d.bind != nil && d.depth == depth {
			continue
		}
		if d.bind != nil {
			d.bind.Release()
			d.bind = nil
		}
		entries := []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: d.uniform, Size: volumeUniformSize},
			{Binding: 1, TextureView: depth},
			{Binding: 2, TextureView: d.samples},
		}
		if d.variant == volumeFiltered {
			entries = append(entries, wgpu.BindGroupEntry{Binding: 3, Sampler: s.sampler})
		} else if d.pages != nil {
			entries = append(entries, wgpu.BindGroupEntry{Binding: 3, TextureView: d.pages})
		}
		bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d volume", Layout: s.groups[d.variant], Entries: entries})
		if err != nil {
			return err
		}
		d.bind, d.depth = bind, depth
	}
	return nil
}

// volumeDraw is the frame's volume draw of frame draw index, or nil.
func (g *gpuRenderer) volumeDraw(index int) *gpuVolumeDraw {
	for _, d := range g.volumes.draws[:g.volumes.count] {
		if d.index == index {
			return d
		}
	}
	return nil
}

// drawVolume draws a volume over the scene pass: where the blended work of
// its depth slice falls, over everything opaque and whatever is blended
// behind it.
func (g *gpuRenderer) drawVolume(pass *wgpu.RenderPassEncoder, d *gpuVolumeDraw) {
	g.shared.mu.Lock()
	pipeline := g.shared.volume.pipelines[d.variant][g.sampleIdx]
	g.shared.mu.Unlock()
	if pipeline == nil || d.bind == nil {
		return
	}
	pass.SetPipeline(pipeline)
	pass.SetBindGroup(0, d.bind, nil)
	pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
}

// releaseVolumes ends everything the view holds for volumes.
func (g *gpuRenderer) releaseVolumes() {
	vs := &g.volumes
	for _, d := range vs.draws {
		d.release()
	}
	vs.draws, vs.count = nil, 0
	if g.shared != nil {
		for v, h := range vs.held {
			g.dropVolume(v, h)
		}
	}
	*vs = gpuVolumes{}
}
