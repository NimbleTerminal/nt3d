// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	_ "embed"
	"encoding/binary"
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
const volumeUniformSize = 3*64 + 15*16 + volumeCasterClips*16 + MaxVolumeSections*64 + MaxVolumeOutlineEdges*48 + 2*volumeLUTSize*16 + MaxVolumeLabels*16 + MaxVolumeLabels/2*16 + volumeLUTSize/4*16

// volumeFactorOffset is where the uniform holds brick.z, the factor of a
// bricked volume's coarse copy: after the three matrices and six vectors.
const volumeFactorOffset = 3*64 + 6*16 + 8

// volumeShaderSections are the parts of the volume shader that only some
// kinds of texture use.
var volumeShaderSections = []string{"FILTERED", "UNORM", "UINT", "FLOAT", "LOADED", "BRICKED", "COARSE_UNORM", "COARSE_UINT", "COARSE_FLOAT", "NEXT_UINT", "NEXT_FLOAT"}

// volumeShaderSource is the volume shader for one kind of texture: the
// file with the other kind's section cut out and its constants filled in.
func volumeShaderSource(variant int) string {
	bricked, kind := variant >= volumeBricked, variant%volumeBricked
	keep := map[string]bool{
		"FILTERED": kind == volumeFiltered && !bricked, "UNORM": kind == volumeFiltered && bricked,
		"UINT": kind == volumeLoaded, "FLOAT": kind == volumeLoadedFloat,
		"NEXT_UINT": kind == volumeLoaded && !bricked, "NEXT_FLOAT": kind == volumeLoadedFloat && !bricked,
		"LOADED": kind != volumeFiltered && !bricked, "BRICKED": bricked,
		"COARSE_UNORM": kind == volumeFiltered && bricked, "COARSE_UINT": kind == volumeLoaded && bricked, "COARSE_FLOAT": kind == volumeLoadedFloat && bricked,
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
		"MAX_LABELS", strconv.Itoa(MaxVolumeLabels)+"u",
		"HALF_LABELS", strconv.Itoa(MaxVolumeLabels/2)+"u",
		"EDGE_BIAS", strconv.FormatFloat(outlineBias, 'g', -1, 32),
		"SLAB_STEPS", strconv.Itoa(volumeSlabSteps)+".0",
		"SCATTER_ORDERS", strconv.Itoa(scatterOrders),
		"SCATTER_GAIN", strconv.FormatFloat(scatterGain, 'g', -1, 32),
		"SCATTER_REACH", strconv.FormatFloat(scatterReach, 'g', -1, 32),
		"SCATTER_SPREAD", strconv.FormatFloat(scatterSpread, 'g', -1, 32),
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
	dst = appendFloats(dst, float32(c.vol.brick), flag(c.linear), 0, c.blend) // And the coarse copy's factor: see volumeFactorOffset.
	dst = appendFloats(dst, c.frame[0], c.frame[1], float32(c.edgeCount), 0)
	dst = appendFloats(dst, c.light.X, c.light.Y, c.light.Z, flag(c.lit))
	dst = appendFloats(dst, c.ambient, c.diffuse, c.specular, c.shininess)
	labels := float32(0)
	if c.labels != nil {
		labels = 1
		if c.labelSolid {
			labels = 2
		}
	}
	dst = appendFloats(dst, c.edgeScale, c.gradientOpacity, labels, 0)
	dst = appendFloats(dst, c.scatter.toward.X, c.scatter.toward.Y, c.scatter.toward.Z, flag(c.scatter.on))
	dst = appendFloats(dst, c.scatter.sun[0], c.scatter.sun[1], c.scatter.sun[2], c.scatter.forward)
	dst = appendFloats(dst, c.scatter.sky[0], c.scatter.sky[1], c.scatter.sky[2], flag(c.scatter.stepping))
	dst = appendFloats(dst, c.scatter.ground[0], c.scatter.ground[1], c.scatter.ground[2], 0)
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
	for i := range c.palette {
		p := &c.palette[i]
		dst = appendFloats(dst, p.rgb[0], p.rgb[1], p.rgb[2], p.fill)
	}
	for i := range c.palette {
		dst = appendFloats(dst, c.palette[i].solid, c.palette[i].solidStep)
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
	// lightGroup is the layout of the group a draw's light is bound in.
	lightGroup *wgpu.BindGroupLayout
	textures   map[uint64]*sharedVolume
	budget     VolumeBudget
	clock      uint32 // Counts the frames that prepared volumes.
	// labels is every uploaded field of labels, by its identity, and
	// noLabels the single zero a draw without labels reads.
	labels       map[uint64]*sharedLabels
	noLabels     *wgpu.Texture
	noLabelsView *wgpu.TextureView
}

// sharedLabels is a field of labels on a device, counted by the views that
// hold it, as it stood at a revision.
type sharedLabels struct {
	tex      *wgpu.Texture
	view     *wgpu.TextureView
	refs     int
	revision uint64
	// filling is the revision of a whole upload that is under way, or 0,
	// and filled how many of its slices are written.
	filling uint64
	filled  int
}

// gpuLabels is a view's hold on a field of labels over a volume. staged
// says that no frame has drawn it yet.
type gpuLabels struct {
	shared *sharedLabels
	vol    *Volume
	staged bool
}

func (l *sharedLabels) release() {
	if l.view != nil {
		l.view.Release()
	}
	if l.tex != nil {
		l.tex.Release()
	}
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
	factor  int // Of the coarse copy, or 0 for none.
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
	// The coarse copy comes out of the budget first, and the atlas has the
	// rest.
	factor := coarseFactor(v, budget.Bytes, limit)
	left := budget.Bytes - int64(12*v.brickCount()) // The page table and the bricks' ranges.
	if factor > 0 {
		d := coarseDims(v, factor)
		left -= int64(d[0]) * int64(d[1]) * int64(d[2]) * int64(v.format.Bytes())
	}
	return volumePlan{bricked: true, grid: brickSlots(v, left, limit), factor: factor}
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
	if s.lightGroup != nil {
		s.lightGroup.Release()
	}
	for _, t := range s.textures {
		t.release()
	}
	for _, l := range s.labels {
		l.release()
	}
	if s.noLabelsView != nil {
		s.noLabelsView.Release()
	}
	if s.noLabels != nil {
		s.noLabels.Release()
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
	pages          *wgpu.TextureView // A bricked volume's page table,
	coarse, ranges *wgpu.TextureView // its coarse copy and its bricks' ranges.
	labels         *wgpu.TextureView // The draw's labels, or the single zero.
	light          gpuVolumeLight    // The draw's scattered light, or a single cell of none.
	next           *wgpu.TextureView // The samples blended toward, or the draw\'s own.
	nextLight      gpuVolumeLight    // And their light.
}

// gpuVolumeLight is the textures a draw reads its volume's light from: the
// sun's, which is written again each time the sun moves, and the rest. A draw
// keeps its own.
type gpuVolumeLight struct {
	sun, air gpuCells
	bind     *wgpu.BindGroup
}

// gpuCells is a texture over a grid of cells, and what it holds.
type gpuCells struct {
	tex  *wgpu.Texture
	view *wgpu.TextureView
	dims [3]int
	id   uint64
}

func (c *gpuCells) release() {
	if c.view != nil {
		c.view.Release()
	}
	if c.tex != nil {
		c.tex.Release()
	}
	*c = gpuCells{}
}

func (l *gpuVolumeLight) release() {
	if l.bind != nil {
		l.bind.Release()
		l.bind = nil
	}
	l.sun.release()
	l.air.release()
}

// holdLight brings a draw's light textures up to date.
func (g *gpuRenderer) holdLight(dev *wgpu.Device, h *gpuVolumeLight, l *volumeLight) error {
	if l == nil {
		if h.sun.tex != nil {
			return nil // Nothing reads what they hold.
		}
		l = &volumeLight{dims: [3]int{1, 1, 1}, sun: make([]byte, 2), air: &volumeAir{cells: make([]byte, 8)}}
	}
	if err := g.holdCells(dev, h, &h.sun, l.id, l.dims, gputypes.TextureFormatR16Float, l.sun); err != nil {
		return err
	}
	return g.holdCells(dev, h, &h.air, l.air.id, l.dims, gputypes.TextureFormatRGBA16Float, l.air.cells)
}

// holdCells writes a grid of cells to one of a light's textures, if it holds
// another, making it anew when the grid is another size. An id of 0 is a
// stand-in, and is not counted as an upload.
func (g *gpuRenderer) holdCells(dev *wgpu.Device, h *gpuVolumeLight, c *gpuCells, id uint64, dims [3]int, format gputypes.TextureFormat, cells []byte) (err error) {
	if c.tex != nil && c.id == id {
		return nil
	}
	size := wgpu.Extent3D{Width: uint32(dims[0]), Height: uint32(dims[1]), DepthOrArrayLayers: uint32(dims[2])}
	made := c.tex == nil || c.dims != dims
	if made {
		if h.bind != nil {
			h.bind.Release()
			h.bind = nil
		}
		c.release()
		if c.tex, err = dev.CreateTexture(&wgpu.TextureDescriptor{
			Label: "nt3d volume light", Size: size, MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: format,
			Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		}); err != nil {
			return err
		}
		if c.view, err = dev.CreateTextureView(c.tex, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D}); err != nil {
			return err
		}
		c.dims = dims
	}
	row := len(cells) / (dims[1] * dims[2])
	if err = dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: c.tex}, cells, &wgpu.ImageDataLayout{BytesPerRow: uint32(row), RowsPerImage: uint32(dims[1])}, &size); err != nil {
		return err
	}
	if id != 0 {
		g.shared.recordTextureUpload(g.stagingUpload, int64(len(cells)), !made)
	}
	c.id = id
	return nil
}

func (d *gpuVolumeDraw) release() {
	if d.bind != nil {
		d.bind.Release()
	}
	if d.uniform != nil {
		d.uniform.Release()
	}
	d.light.release()
	d.nextLight.release()
	*d = gpuVolumeDraw{}
}

// gpuVolumes is a view's volumes: the textures it holds, and its draws, of
// which the first count are the frame's.
type gpuVolumes struct {
	held      map[*Volume]*gpuVolume
	labels    map[uint64]*gpuLabels // By the field's identity.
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
			if b, err = newBricks(dev, v, plan.grid, plan.factor); err != nil {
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
			if sv.bricks == nil || sv.bricks.remaining() == 0 {
				return 0, 0
			}
			return int64(sv.bricks.stats.Pending)*int64(v.brickBytes()) + int64(sv.bricks.blank)*sv.bricks.coarseBytes(v), 1
		}
	}
	if g.volumeBudgetSet {
		budget = g.volumeBudget
	}
	return min(v.ByteSize(), budget.filled().Bytes), 1
}

// SetVolumeBudget sets what the renderer's device spends on volumes, from
// the next frame that draws one: see VolumeBudget and VolumeHolder.
func (g *gpuRenderer) SetVolumeBudget(b VolumeBudget) {
	g.mu.Lock()
	g.setVolumeBudget(b)
	g.mu.Unlock()
}

// VolumeResidency reports what the renderer's device holds of a volume: see
// VolumeHolder.
func (g *gpuRenderer) VolumeResidency(v *Volume) (VolumeResidency, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.volumeResidency(v)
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
		if (d.samples == h.shared.samples() || d.next == h.shared.samples()) && d.bind != nil {
			d.bind.Release()
			d.bind, d.samples, d.depth, d.pages = nil, nil, nil, nil
		}
	}
	for id, l := range vs.labels {
		if l.vol == v {
			g.dropLabels(id)
		}
	}
	g.shared.mu.Lock()
	h.shared.refs--
	dead := h.shared.refs <= 0
	if dead && h.shared.bricks != nil && v.source != nil {
		// No frame will want what its frames asked for.
		v.cache.cancelUnwanted(h.shared.bricks, func(int) bool { return false })
	}
	if dead && g.shared.volume.textures[h.id] == h.shared {
		delete(g.shared.volume.textures, h.id)
	}
	g.shared.mu.Unlock()
	if dead {
		h.shared.release()
	}
}

// dropLabels ends the view's hold on a field of labels, which is released
// when no view holds it, with the bind groups that held it.
func (g *gpuRenderer) dropLabels(id uint64) {
	vs := &g.volumes
	h := vs.labels[id]
	if h == nil {
		return
	}
	delete(vs.labels, id)
	for _, d := range vs.draws {
		if d.labels == h.shared.view && d.bind != nil {
			d.bind.Release()
			d.bind, d.samples, d.depth, d.pages, d.labels = nil, nil, nil, nil, nil
		}
	}
	g.shared.mu.Lock()
	h.shared.refs--
	dead := h.shared.refs <= 0
	if dead && g.shared.volume.labels[id] == h.shared {
		delete(g.shared.volume.labels, id)
	}
	g.shared.mu.Unlock()
	if dead {
		h.shared.release()
	}
}

// settleLabels drops the labels a frame has replaced: those the view holds
// over a volume the frame shows and that none of the frame's draws has over
// it. A frame that is drawn leaves alone what is only staged, for a frame
// to come, and one that is staged leaves what has been drawn.
func (g *gpuRenderer) settleLabels(f *Frame, staging bool) {
	for id, h := range g.volumes.labels {
		if h.staged != staging {
			continue
		}
		shown, used := false, false
		for i := range f.Draws {
			if f.Draws[i].Geometry.Volume == h.vol {
				shown = true
			}
			if l := f.Draws[i].Geometry.VolumeLabels; l != nil && l.id == id {
				used = true
			}
		}
		if shown && !used {
			g.dropLabels(id)
		}
	}
}

// labelUploadSlab is about how many bytes of labels one queue write carries.
const labelUploadSlab = 4 << 20

// noLabels is the texture view a draw that shows no labels reads: a single
// zero.
func (g *gpuRenderer) noLabels(dev *wgpu.Device) (*wgpu.TextureView, error) {
	s := &g.shared.volume
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if s.noLabelsView == nil {
		tex, view, err := newLabelTexture(dev, "nt3d no labels", [3]int{1, 1, 1})
		if err != nil {
			return nil, err
		}
		s.noLabels, s.noLabelsView = tex, view
	}
	return s.noLabelsView, nil
}

func newLabelTexture(dev *wgpu.Device, label string, size [3]int) (*wgpu.Texture, *wgpu.TextureView, error) {
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: label, Size: wgpu.Extent3D{Width: uint32(size[0]), Height: uint32(size[1]), DepthOrArrayLayers: uint32(size[2])},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: gputypes.TextureFormatR8Uint,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}
	view, err := dev.CreateTextureView(tex, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D})
	if err != nil {
		tex.Release()
		return nil, nil, err
	}
	return tex, view, nil
}

// holdLabels is the view's hold on a field of labels over a volume: the
// field's own texture, made if no view of the device has, and brought up to
// date by the boxes Update has replaced since. It uploads no more than
// about the allowance of bytes, a slab at a time, and returns how many it
// did and whether the texture is then as the field is.
func (g *gpuRenderer) holdLabels(dev *wgpu.Device, v *Volume, l *VolumeLabels, allowance int64) (h *gpuLabels, uploaded int64, ready bool, err error) {
	s := &g.shared.volume
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	if h = g.volumes.labels[l.id]; h == nil {
		sl := s.labels[l.id]
		if sl == nil {
			if limit := volumeTextureLimit(dev); limit > 0 && uint32(max(l.size[0], l.size[1], l.size[2])) > limit {
				return nil, 0, false, fmt.Errorf("%w: %d×%d×%d labels need a 3D texture larger than this device's limit of %d a side", ErrVolume, l.size[0], l.size[1], l.size[2], limit)
			}
			tex, view, err := newLabelTexture(dev, "nt3d volume labels", l.size)
			if err != nil {
				return nil, 0, false, fmt.Errorf("%w: %d×%d×%d label texture: %w", ErrVolume, l.size[0], l.size[1], l.size[2], err)
			}
			sl = &sharedLabels{tex: tex, view: view}
			if s.labels == nil {
				s.labels = make(map[uint64]*sharedLabels)
			}
			s.labels[l.id] = sl
		}
		sl.refs++
		h = &gpuLabels{shared: sl, vol: v, staged: g.stagingUpload}
		if g.volumes.labels == nil {
			g.volumes.labels = make(map[uint64]*gpuLabels)
		}
		g.volumes.labels[l.id] = h
	}
	h.vol = v // Of the volumes it is drawn over, the last.
	sl := h.shared
	write := func(lo, hi [3]int) error {
		nx, ny, n := hi[0]-lo[0], hi[1]-lo[1], hi[2]-lo[2]
		g.volumes.scratch = g.volumes.scratch[:0]
		for k := lo[2]; k < hi[2]; k++ {
			for j := lo[1]; j < hi[1]; j++ {
				row := lo[0] + l.size[0]*(j+l.size[1]*k)
				g.volumes.scratch = append(g.volumes.scratch, l.data[row:row+nx]...)
			}
		}
		err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: sl.tex, Origin: wgpu.Origin3D{X: uint32(lo[0]), Y: uint32(lo[1]), Z: uint32(lo[2])}}, g.volumes.scratch,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(nx), RowsPerImage: uint32(ny)},
			&wgpu.Extent3D{Width: uint32(nx), Height: uint32(ny), DepthOrArrayLayers: uint32(n)})
		if err == nil {
			uploaded += int64(len(g.volumes.scratch))
			g.shared.recordTextureUpload(g.stagingUpload, int64(len(g.volumes.scratch)), sl.revision != 0 || lo[2] > 0)
		}
		return err
	}
	// A field the device does not yet have, or whose changes it has lost
	// track of, is uploaded whole, perhaps over several calls, as of the
	// revision it begins at: what changes meanwhile is a box to replace.
	lo, hi, now, whole := l.since(sl.revision)
	if whole && sl.filling == 0 {
		sl.filling, sl.filled = now, 0
	}
	if sl.filling != 0 {
		slices := max(1, labelUploadSlab/(l.size[0]*l.size[1]))
		for sl.filled < l.size[2] {
			if uploaded >= allowance {
				return h, uploaded, false, nil
			}
			end := min(sl.filled+slices, l.size[2])
			if err = write([3]int{0, 0, sl.filled}, [3]int{l.size[0], l.size[1], end}); err != nil {
				return nil, uploaded, false, err
			}
			sl.filled = end
		}
		sl.revision, sl.filling = sl.filling, 0
		if lo, hi, now, whole = l.since(sl.revision); whole {
			// More changed meanwhile than the field remembers: once more.
			lo, hi = [3]int{}, l.size
		}
	}
	if now == sl.revision {
		return h, uploaded, true, nil
	}
	if uploaded >= allowance {
		return h, uploaded, false, nil
	}
	slices := max(1, labelUploadSlab/max((hi[0]-lo[0])*(hi[1]-lo[1]), 1))
	for z := lo[2]; z < hi[2]; z += slices {
		if err = write([3]int{lo[0], lo[1], z}, [3]int{hi[0], hi[1], min(z+slices, hi[2])}); err != nil {
			return nil, uploaded, false, err
		}
	}
	sl.revision = now
	return h, uploaded, true, nil
}

// labelsRemaining is about how many bytes of a field of labels are still to
// upload.
func (g *gpuRenderer) labelsRemaining(l *VolumeLabels) int64 {
	all := int64(len(l.data))
	if g.shared == nil {
		return all
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	sl := g.shared.volume.labels[l.id]
	if sl == nil {
		return all
	}
	slice := int64(l.size[0]) * int64(l.size[1])
	if sl.filling != 0 {
		return slice * int64(l.size[2]-sl.filled)
	}
	lo, hi, now, whole := l.since(sl.revision)
	switch {
	case whole:
		return all
	case now == sl.revision:
		return 0
	}
	return int64(hi[0]-lo[0]) * int64(hi[1]-lo[1]) * int64(hi[2]-lo[2])
}

// loadBricks readies the bricks of a held volume that a draw wants, where
// the volume is drawn in bricks. c is the draw's caster, if it has one;
// allowance is the bytes it may upload, and reads the bytes of bricks that
// an upload with an allowance may read from a source.
func (g *gpuRenderer) loadBricks(dev *wgpu.Device, v *Volume, h *gpuVolume, c *volumeCaster, ok bool, f *Frame, d *Draw, wait bool, allowance, reads *int64) (done brickLoad, err error) {
	b := h.shared.bricks
	if b == nil {
		return done, nil
	}
	g.shared.mu.Lock()
	defer g.shared.mu.Unlock()
	b.clock = g.shared.volume.clock
	before, counts := *allowance, b.counts()
	sourceErr := counts.err
	counts.err = nil // So that an error afterwards is this draw's.
	b.setCounts(counts)
	b.want(v, c, ok, f, d)
	err = b.load(g, dev, v, wait, allowance, reads)
	if err == nil && wait && ok && c.lit && v.source != nil {
		// Reading the bricks may have shown which ones have light taken
		// from a brick beside them: a picture that waits has those too.
		b.setCounts(counts)
		b.want(v, c, ok, f, d)
		err = b.load(g, dev, v, wait, allowance, reads)
	}
	if v.source != nil {
		v.cache.cancelUnwanted(b, b.wantedLately)
	}
	done.uploaded, done.err = before-*allowance, b.stats.Err
	done.remaining = b.remaining() - counts.pending
	if b.factor > 0 {
		done.remaining -= counts.blank
	}
	if done.err != nil {
		done.err = fmt.Errorf("nt3d: reading a volume's source: %w", done.err)
	} else {
		b.stats.Err = sourceErr
	}
	return done, err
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
		loaded, err := g.loadBricks(dev, caster.vol, h, &caster, true, &f, d, wait, &allowance, &allowance)
		if err == nil && wait {
			err = loaded.err
		}
		if err != nil {
			failed = err
			continue
		}
		own := func(h *gpuVolume, v *Volume) {
			if f.sceneLive != nil {
				h.owner.addScene(f.sceneLive.sceneID)
			} else {
				h.owner.manual = true
				if used != nil {
					used[v] = true
				}
			}
		}
		own(h, caster.vol)
		// The volume blended toward is held from when a geometry has it, so
		// that a blend begins with nothing left to upload.
		next := h.shared.samples()
		if v := d.Geometry.VolumeNext; caster.vol.blendsToward(v) {
			n, _, err := g.holdVolume(dev, v)
			if err == nil && (n.shared.bricks != nil || h.shared.bricks != nil) {
				err = fmt.Errorf("%w: a volume that blends toward another is held whole, and %d×%d×%d %s is more than the device's textures or the volume budget allow", ErrVolume, v.size[0], v.size[1], v.size[2], v.format)
			}
			if err != nil {
				failed = err
				continue
			}
			own(n, v)
			next = n.shared.samples()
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
		var labels *wgpu.TextureView
		if caster.labels != nil {
			var l *gpuLabels
			if l, _, _, err = g.holdLabels(dev, caster.vol, caster.labels, math.MaxInt64); err == nil {
				l.staged = false
				labels = l.shared.view
			}
		} else {
			labels, err = g.noLabels(dev)
		}
		if err != nil {
			failed = err
			continue
		}
		if l := caster.scatter.light; l != nil && draw.light.sun.id != l.id && draw.nextLight.sun.id == l.id {
			// The moment blended toward has come: its light is here already.
			draw.light, draw.nextLight = draw.nextLight, draw.light
		}
		if err = g.holdLight(dev, &draw.light, caster.scatter.light); err == nil {
			err = g.holdLight(dev, &draw.nextLight, caster.scatter.next)
		}
		if err != nil {
			failed = err
			continue
		}
		if (draw.samples != h.shared.samples() || draw.next != next || draw.labels != labels) && draw.bind != nil {
			draw.bind.Release()
			draw.bind = nil
		}
		draw.labels, draw.next = labels, next
		draw.index, draw.variant, draw.samples, draw.pages = i, volumeVariant(caster.vol, h.shared.bricks != nil), h.shared.samples(), nil
		draw.coarse, draw.ranges = nil, nil
		if b := h.shared.bricks; b != nil {
			draw.pages, draw.coarse, draw.ranges = b.pagesView, b.proxyView, b.rangesView
			// The uniform was written before the bricks were made: its
			// coarse factor is the atlas's. The scratch that held it has
			// held labels or light since.
			var factor [4]byte
			binary.LittleEndian.PutUint32(factor[:], math.Float32bits(float32(b.factor)))
			if err = dev.Queue().WriteBuffer(draw.uniform, volumeFactorOffset, factor[:]); err != nil {
				failed = err
				continue
			}
		}
		vs.count++
	}
	g.activeDraws = kept
	g.settleLabels(&f, false)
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
					gputypes.BindGroupLayoutEntry{Binding: 3, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUint, ViewDimension: gputypes.TextureViewDimension3D}},
					gputypes.BindGroupLayoutEntry{Binding: 5, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: kind, ViewDimension: gputypes.TextureViewDimension3D}},
					gputypes.BindGroupLayoutEntry{Binding: 6, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat, ViewDimension: gputypes.TextureViewDimension3D}})
			}
		}
		if variant < volumeBricked {
			// The samples blended toward, read as the first ones are.
			entries = append(entries, gputypes.BindGroupLayoutEntry{Binding: 5, Visibility: wgpu.ShaderStageFragment, Texture: entries[2].Texture})
		}
		entries = append(entries,
			gputypes.BindGroupLayoutEntry{Binding: 4, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUint, ViewDimension: gputypes.TextureViewDimension3D}})
		if s.groups[variant], err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d volume", Entries: entries}); err != nil {
			return err
		}
	}
	if s.lightGroup == nil {
		// A group of its own: gogpu/wgpu refuses a filtering sampler in one
		// that holds a 32-bit float texture, as some volumes' samples are,
		// whether or not the one ever reads the other.
		if s.lightGroup, err = dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Label: "nt3d volume light", Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension3D}},
			{Binding: 1, Visibility: wgpu.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
			{Binding: 2, Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension3D}},
		}}); err != nil {
			return err
		}
	}
	if s.sampler == nil {
		s.sampler, err = dev.CreateSampler(&wgpu.SamplerDescriptor{
			Label:        "nt3d volume",
			AddressModeU: gputypes.AddressModeClampToEdge, AddressModeV: gputypes.AddressModeClampToEdge, AddressModeW: gputypes.AddressModeClampToEdge,
			MagFilter: gputypes.FilterModeLinear, MinFilter: gputypes.FilterModeLinear, MipmapFilter: gputypes.FilterModeNearest, Anisotropy: 1,
		})
		if err != nil {
			return err
		}
	}
	s.layouts[variant], err = dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{Label: "nt3d volume", BindGroupLayouts: []*wgpu.BindGroupLayout{s.groups[variant], s.lightGroup, s.lightGroup}})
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
		for _, l := range []*gpuVolumeLight{&d.light, &d.nextLight} {
			if l.bind != nil {
				continue
			}
			bind, err := dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Label: "nt3d volume light", Layout: s.lightGroup, Entries: []wgpu.BindGroupEntry{
				{Binding: 0, TextureView: l.sun.view}, {Binding: 1, Sampler: s.sampler}, {Binding: 2, TextureView: l.air.view}}})
			if err != nil {
				return err
			}
			l.bind = bind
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
			entries = append(entries, wgpu.BindGroupEntry{Binding: 3, TextureView: d.pages},
				wgpu.BindGroupEntry{Binding: 5, TextureView: d.coarse}, wgpu.BindGroupEntry{Binding: 6, TextureView: d.ranges})
		}
		if d.variant < volumeBricked {
			entries = append(entries, wgpu.BindGroupEntry{Binding: 5, TextureView: d.next})
		}
		entries = append(entries, wgpu.BindGroupEntry{Binding: 4, TextureView: d.labels})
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
	pass.SetBindGroup(1, d.light.bind, nil)
	pass.SetBindGroup(2, d.nextLight.bind, nil)
	pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	g.bindLighting(pass)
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

var (
	_ VolumeHolder = (*gpuRenderer)(nil)
	_ VolumeHolder = (*GPUSession)(nil)
)
