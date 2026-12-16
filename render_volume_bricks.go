// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"math"
	"slices"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A volume that is not drawn whole is drawn from two textures. The atlas is
// a 3D texture of slots, each one brick's samples; it is as large as the
// budget allows, or as the volume needs if that is less. The page table is
// a small 3D texture with a texel for every brick of the volume's lattice:
// the slot that holds the brick, or that none does. The shader finds each
// sample's brick in the page table and reads its eight neighbors from that
// brick's slot, so one draw marches every ray through all the bricks at
// once: a maximum is the maximum across them, and compositing runs front to
// back across their boundaries as it does within one.
//
// Bricks are loaded as frames want them and as the frame's allowance lets
// them be: nearest the eye first, and only those a ray can show (inside the
// view and the clip planes, and not transparent throughout under the
// style). A brick that is wanted and not yet held adds nothing to the
// picture, which is then incomplete, as VolumeResidency says. When the
// atlas is full, a brick no frame wants any longer gives up its slot, the
// one wanted longest ago first; when every slot holds a brick this frame
// wants, the nearest keep theirs.

const (
	// DefaultVolumeBudgetBytes is the texture memory a device gives one
	// volume when VolumeBudget names none.
	DefaultVolumeBudgetBytes = 512 << 20
	// DefaultVolumeFrameBytes is how much of a volume's bricks one frame
	// uploads when VolumeBudget names no amount.
	DefaultVolumeFrameBytes = 16 << 20
)

// VolumeBudget bounds what a GPU device spends on volumes. A zero field
// means its default.
type VolumeBudget struct {
	// Bytes is the most texture memory one volume takes. A volume that
	// needs more, like one from a VolumeSource or one larger than the
	// device's 3D textures, is drawn in bricks, of which the device then
	// holds as many as fit: at least one.
	Bytes int64
	// FrameBytes is about how many bytes of bricks one drawn frame uploads,
	// so that a large volume arrives over several frames and none of them
	// stalls. GPUSession.Upload and Warm, and a renderer that returns
	// pictures, load all that a frame wants before they return.
	FrameBytes int64
}

func (b VolumeBudget) filled() VolumeBudget {
	if b.Bytes <= 0 {
		b.Bytes = DefaultVolumeBudgetBytes
	}
	if b.FrameBytes <= 0 {
		b.FrameBytes = DefaultVolumeFrameBytes
	}
	return b
}

// VolumeResidency is what a GPU device holds of a volume, as of the last
// frame that drew it: for a HUD, and to know whether a picture is complete.
type VolumeResidency struct {
	// Whole says the volume is one texture, all of it held. The brick
	// counts are then zero.
	Whole bool
	// Bricks is how many bricks the volume has; Wanted, how many the last
	// frame could show; Resident, how many of those the device held when it
	// drew. Pending are wanted and still to be read from the source or
	// uploaded; Missing are wanted with no room in the budget; Failed are
	// those whose read failed. Held counts every brick the device holds,
	// wanted or not.
	Bricks, Wanted, Resident, Pending, Missing, Failed, Held int
	// Coarse is how many of the wanted bricks that were not Resident the
	// frame drew from the volume's coarse copy instead: blurred, not blank.
	Coarse int
	// Bytes is the texture memory the volume takes, of BudgetBytes allowed.
	Bytes, BudgetBytes int64
	// Uploads and Evictions count bricks uploaded and bricks whose slot was
	// given to another, since the device first held the volume.
	Uploads, Evictions int64
	// Err is the error of a read that failed, if one has.
	Err error
}

// Complete reports whether the last frame drew with every brick it wanted.
func (r VolumeResidency) Complete() bool { return r.Whole || r.Resident == r.Wanted }

// Covered reports whether the last frame drew something of every brick it
// wanted: each in full, or from the coarse copy. A picture that is covered
// and not complete is whole, and blurred where the budget ran out or the
// bricks are still arriving.
func (r VolumeResidency) Covered() bool { return r.Whole || r.Resident+r.Coarse == r.Wanted }

// brickWant is a brick a frame wants, and how soon: the smallest key first.
type brickWant struct {
	index int32
	key   float32
	cut   bool // A section cuts it, or light beside it is taken from it: it is wanted whatever its samples.
}

// gpuBricks is a device's atlas and page table for one volume.
type gpuBricks struct {
	atlas, pages         *wgpu.Texture
	atlasView, pagesView *wgpu.TextureView
	grid                 [3]int // Slots along each axis of the atlas.
	slotBrick            []int32
	brickSlot            []int32
	stamp                []uint32 // The frame that last wanted each brick.
	page                 []byte
	dirty                []int32 // Bricks whose page table texel is to be written.
	free                 []int32
	victims              []int32
	victimAt             int
	victimClock          uint32
	clock, statsClock    uint32
	order                []brickWant
	lut                  brickLUT // The style of the draw whose bricks are being loaded.
	tail                 int
	scratch              []byte
	brick                volumeBrick
	stats                VolumeResidency
	// The coarse copy (render_volume_coarse.go): factor samples a side to
	// each of its own, 0 when there is none; which bricks it holds; and each
	// brick's smallest and largest sample, in a texture beside it.
	factor                int
	coarseDims            [3]int
	coarse                []bool
	proxy, ranges         *wgpu.Texture
	proxyView, rangesView *wgpu.TextureView
	means                 []float64
	view                  *coarseView
	// What a source's volume has learned of its bricks, as of this draw.
	rangesNow []float32
	knownNow  []bool
	shown     []bool // Whether the style shows something of each brick, for a lit draw.
	// blank is how many bricks the last frame wanted that have no slot and
	// that a budgeted upload left out of the coarse copy.
	blank int
}

// counts are what load adds up for the draws of one frame.
type brickCounts struct {
	wanted, resident, pending, missing, failed, coarse, blank int
	err                                                       error
}

func (b *gpuBricks) counts() brickCounts {
	st := &b.stats
	if b.statsClock != b.clock {
		return brickCounts{}
	}
	return brickCounts{st.Wanted, st.Resident, st.Pending, st.Missing, st.Failed, st.Coarse, b.blank, st.Err}
}

func (b *gpuBricks) setCounts(c brickCounts) {
	st := &b.stats
	b.statsClock = b.clock
	st.Wanted, st.Resident, st.Pending, st.Missing, st.Failed, st.Coarse, b.blank, st.Err = c.wanted, c.resident, c.pending, c.missing, c.failed, c.coarse, c.blank, c.err
}

func (b *gpuBricks) release() {
	for _, v := range []*wgpu.TextureView{b.atlasView, b.pagesView, b.proxyView, b.rangesView} {
		if v != nil {
			v.Release()
		}
	}
	for _, t := range []*wgpu.Texture{b.atlas, b.pages, b.proxy, b.ranges} {
		if t != nil {
			t.Release()
		}
	}
	*b = gpuBricks{}
}

// volumeTextureFormat is the texture format that holds a volume's samples
// as they are.
func volumeTextureFormat(f VolumeFormat) gputypes.TextureFormat {
	switch f {
	case VolumeInt16, VolumeUint16:
		return gputypes.TextureFormatR16Uint
	case VolumeFloat32:
		return gputypes.TextureFormatR32Float
	}
	return gputypes.TextureFormatR8Unorm
}

// brickSlots is how many slots a volume's atlas has under a budget, on a
// device whose 3D textures are limit a side, and how they are arranged.
func brickSlots(v *Volume, budget int64, limit uint32) (grid [3]int) {
	pitch := v.brick + 1
	// The page table names a slot with a byte along each axis.
	most := min(max(1, int(limit)/pitch), 256)
	room := int(min(int64(most*most*most), max(1, budget/int64(v.brickBytes()))))
	// A box with a slot for every brick, as near a cube as may be, if there
	// is room for one.
	count := v.brickCount()
	grid[0] = min(most, int(math.Ceil(math.Cbrt(float64(count)))))
	grid[1] = min(most, int(math.Ceil(math.Sqrt(float64(count)/float64(grid[0])))))
	grid[2] = min(most, (count+grid[0]*grid[1]-1)/(grid[0]*grid[1]))
	if grid[0]*grid[1]*grid[2] <= room {
		return grid
	}
	// Otherwise the box of the most slots there is room for: a texture is a
	// box, and one larger than the budget is not to be had.
	best := 0
	for x := 1; x <= most && x*x*x <= room; x++ {
		for y := x; y <= most && x*y*y <= room; y++ {
			z := min(most, room/(x*y))
			if x*y*z > best {
				best, grid = x*y*z, [3]int{x, y, z}
			}
		}
	}
	return grid
}

// newBricks makes a volume's atlas and page table, holding nothing yet.
func newBricks(dev *wgpu.Device, v *Volume, grid [3]int, factor int) (*gpuBricks, error) {
	b := &gpuBricks{grid: grid}
	pitch := uint32(v.brick + 1)
	var err error
	fail := func(err error) (*gpuBricks, error) {
		b.release()
		return nil, fmt.Errorf("%w: textures for a %d×%d×%d %s volume's bricks: %w", ErrVolume, v.size[0], v.size[1], v.size[2], v.format, err)
	}
	if b.atlas, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "nt3d volume bricks", Size: wgpu.Extent3D{Width: uint32(grid[0]) * pitch, Height: uint32(grid[1]) * pitch, DepthOrArrayLayers: uint32(grid[2]) * pitch},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: volumeTextureFormat(v.format),
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	}); err != nil {
		return fail(err)
	}
	if b.pages, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "nt3d volume pages", Size: wgpu.Extent3D{Width: uint32(v.lattice[0]), Height: uint32(v.lattice[1]), DepthOrArrayLayers: uint32(v.lattice[2])},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: gputypes.TextureFormatRGBA8Uint,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	}); err != nil {
		return fail(err)
	}
	if b.atlasView, err = dev.CreateTextureView(b.atlas, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D}); err != nil {
		return fail(err)
	}
	if b.pagesView, err = dev.CreateTextureView(b.pages, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D}); err != nil {
		return fail(err)
	}
	if err = b.newCoarse(dev, v, factor); err != nil {
		return fail(err)
	}
	slots, count := grid[0]*grid[1]*grid[2], v.brickCount()
	b.slotBrick, b.brickSlot = make([]int32, slots), make([]int32, count)
	b.stamp, b.page = make([]uint32, count), make([]byte, 4*count)
	for i := range b.brickSlot {
		b.brickSlot[i] = -1
	}
	for s := slots - 1; s >= 0; s-- {
		b.slotBrick[s] = -1
		b.free = append(b.free, int32(s))
	}
	// A new texture is all zeros already: no brick is held.
	d := b.coarseDims
	b.stats = VolumeResidency{Bricks: count, Bytes: int64(slots)*int64(v.brickBytes()) + int64(12*count) + int64(d[0])*int64(d[1])*int64(d[2])*int64(v.format.Bytes())}
	return b, nil
}

// brickLUT says where a style's transfer function is not transparent, so
// that the bricks it leaves invisible are not loaded: a count of the table
// entries with any opacity, below each entry.
type brickLUT struct {
	solid   [volumeLUTSize + 1]uint16
	c       *volumeCaster
	section bool
}

func newBrickLUT(c *volumeCaster) (l brickLUT) {
	l.c = c
	for i, a := range c.opacity {
		l.solid[i+1] = l.solid[i]
		if a > 0 {
			l.solid[i+1]++
		}
	}
	return l
}

// shows reports whether a brick whose samples span lo..hi can add anything
// to a ray. A compositing ray adds what the brick's own samples map to. A
// maximum intensity ray shows one sample, the largest it meets, so a brick
// may be left out only if neither its largest sample nor any smaller one
// maps to anything: leaving it out then changes no pixel.
func (l *brickLUT) shows(lo, hi float32) bool {
	// The table entries a sample is mixed from: the one at or below it,
	// and the next unless it falls exactly on the first.
	entries := func(s float32) (int, int) {
		i, f := l.c.mapped(s)
		if f == 0 {
			return i, i
		}
		return i, i + 1
	}
	a, a1 := entries(lo)
	b, b1 := entries(hi)
	first, last := min(a, b), max(a1, b1)
	if l.c.mode == VolumeMIP {
		if l.c.scale >= 0 {
			first, last = 0, b1
		} else {
			first, last = b, volumeLUTSize-1
		}
	}
	return l.solid[last+1] > l.solid[first]
}

// gridPlane is a plane of local or clip space as a function of grid
// coordinates: its value at g is n·g + d.
type gridPlane struct {
	n nt3dmath.Vec3
	d float32
}

// span is the least and greatest value of the plane over a box.
func (p gridPlane) span(lo, hi nt3dmath.Vec3) (least, most float32) {
	least, most = p.d, p.d
	for _, t := range [3][3]float32{{p.n.X, lo.X, hi.X}, {p.n.Y, lo.Y, hi.Y}, {p.n.Z, lo.Z, hi.Z}} {
		a, b := t[0]*t[1], t[0]*t[2]
		least, most = least+min(a, b), most+max(a, b)
	}
	return least, most
}

// want lists the bricks a draw can show, nearest the eye first: those
// within the view and the clip planes whose samples the style does not
// leave transparent, and those a section cuts. A lit draw takes gradients
// from a sample to either side, so it wants the bricks beside those it
// shows as well. Without a camera, as for a frame that only stages uploads,
// it is every brick.
func (b *gpuBricks) want(v *Volume, c *volumeCaster, ok bool, f *Frame, d *Draw) {
	b.order = b.order[:0]
	b.lut = brickLUT{}
	count := v.brickCount()
	if !ok {
		b.rangesNow, b.knownNow = v.brickRanges(b.rangesNow, b.knownNow)
		for i := range count {
			b.order = append(b.order, brickWant{index: int32(i), key: float32(i)})
		}
		return
	}
	lut := newBrickLUT(c)
	b.lut = lut
	b.rangesNow, b.knownNow = v.brickRanges(b.rangesNow, b.knownNow)
	ranges, known := b.rangesNow, b.knownNow
	reachOut := nt3dmath.Vec3{}
	if c.lit {
		reachOut = nt3dmath.Vec3{X: 1, Y: 1, Z: 1}
		b.shown = slices.Grow(b.shown[:0], count)[:count]
		for i := range count {
			b.shown[i] = (known == nil || known[i]) && lut.shows(ranges[2*i], ranges[2*i+1])
		}
	}
	// beside reports whether a brick shares a face with one that shows.
	beside := func(i int) bool {
		if !c.lit {
			return false
		}
		at, stride := v.brickAt(i), 1
		for k := range 3 {
			if at[k] > 0 && b.shown[i-stride] || at[k]+1 < v.lattice[k] && b.shown[i+stride] {
				return true
			}
			stride *= v.lattice[k]
		}
		return false
	}
	g := v.gridToLocal
	row := func(m *nt3dmath.Mat4, r int) (nt3dmath.Vec3, float32) {
		return nt3dmath.Vec3{X: m[r], Y: m[4+r], Z: m[8+r]}, m[12+r]
	}
	var planes [volumeCasterClips + 4]gridPlane
	n := 0
	for i := range c.clipCount {
		// n·(G·g) - offset, as a function of g.
		p := nt3dmath.Vec3{X: c.clips[i][0], Y: c.clips[i][1], Z: c.clips[i][2]}
		planes[n] = gridPlane{
			n: nt3dmath.Vec3{X: p.X*g[0] + p.Y*g[1] + p.Z*g[2], Y: p.X*g[4] + p.Y*g[5] + p.Z*g[6], Z: p.X*g[8] + p.Y*g[9] + p.Z*g[10]},
			d: p.X*g[12] + p.Y*g[13] + p.Z*g[14] - c.clips[i][3],
		}
		n++
	}
	// Each section's slab, as a plane and how far beyond it the slab reaches.
	var sections [MaxVolumeSections]gridPlane
	var reach [MaxVolumeSections]float32
	for i := range c.sectionCount {
		s := &c.sections[i]
		p := nt3dmath.Vec3{X: s.plane[0], Y: s.plane[1], Z: s.plane[2]}
		sections[i] = gridPlane{
			n: nt3dmath.Vec3{X: p.X*g[0] + p.Y*g[1] + p.Z*g[2], Y: p.X*g[4] + p.Y*g[5] + p.Z*g[6], Z: p.X*g[8] + p.Y*g[9] + p.Z*g[10]},
			d: p.X*g[12] + p.Y*g[13] + p.Z*g[14] - s.plane[3],
		}
		reach[i] = s.far - s.plane[3]
	}
	// The view's four sides, each w ± x or w ± y of clip space.
	clip := f.Matrix.Mul(d.world()).Mul(g)
	w, wd := row(&clip, 3)
	for r := range 2 {
		x, xd := row(&clip, r)
		planes[n] = gridPlane{w.Add(x), wd + xd}
		planes[n+1] = gridPlane{w.Sub(x), wd - xd}
		n += 2
	}
	eye, ahead := c.toLocal.Point(c.eye), c.toLocal.Direction(c.forward)
next:
	for i := range count {
		lo, hi := v.brickBox(i)
		for k := range n {
			if _, most := planes[k].span(lo.Sub(reachOut), hi.Add(reachOut)); most < 0 {
				continue next
			}
		}
		cut := false
		if learned := known == nil || known[i]; !learned || !lut.shows(ranges[2*i], ranges[2*i+1]) {
			for k := range c.sectionCount {
				least, most := sections[k].span(lo, hi)
				cut = cut || least <= reach[k] && most >= 0
			}
			cut = cut || beside(i)
			if learned && !cut {
				continue
			}
		}
		center := g.Point(lo.Add(hi).Scale(.5))
		key := center.Dot(ahead)
		if c.perspective {
			away := center.Sub(eye)
			key = away.Dot(away)
		}
		b.order = append(b.order, brickWant{int32(i), key, cut})
	}
	slices.SortFunc(b.order, func(p, q brickWant) int {
		switch {
		case p.key < q.key:
			return -1
		case p.key > q.key:
			return 1
		}
		return int(p.index - q.index)
	})
}

// takeSlot is a slot for the wanted brick at position at of the order: a
// free one, else that of a brick no frame wants now, the one wanted longest
// ago first, else that of a wanted brick farther from the eye. It is -1
// when there is none.
func (b *gpuBricks) takeSlot(at int) int32 {
	if n := len(b.free); n > 0 {
		s := b.free[n-1]
		b.free = b.free[:n-1]
		return s
	}
	if b.victimClock != b.clock {
		b.victimClock, b.victimAt = b.clock, 0
		b.victims = b.victims[:0]
		for s, brick := range b.slotBrick {
			if brick >= 0 && b.stamp[brick] != b.clock {
				b.victims = append(b.victims, int32(s))
			}
		}
		slices.SortFunc(b.victims, func(p, q int32) int {
			sp, sq := b.stamp[b.slotBrick[p]], b.stamp[b.slotBrick[q]]
			switch {
			case sp < sq:
				return -1
			case sp > sq:
				return 1
			}
			return int(p - q)
		})
	}
	for b.victimAt < len(b.victims) {
		s := b.victims[b.victimAt]
		b.victimAt++
		if brick := b.slotBrick[s]; brick >= 0 && b.stamp[brick] != b.clock {
			b.evict(s)
			return s
		}
	}
	for b.tail > at {
		brick := b.order[b.tail].index
		b.tail--
		if s := b.brickSlot[brick]; s >= 0 {
			b.evict(s)
			return s
		}
	}
	return -1
}

func (b *gpuBricks) evict(slot int32) {
	brick := b.slotBrick[slot]
	b.slotBrick[slot], b.brickSlot[brick] = -1, -1
	// It falls back to its coarse copy, if it has one.
	state := byte(0)
	if b.factor > 0 && b.coarse[brick] {
		state = 2
	}
	copy(b.page[4*brick:], []byte{0, 0, 0, state})
	b.dirty = append(b.dirty, brick)
	b.stats.Evictions++
	b.stats.Held--
}

// brickPageBatch is how many page table texels are written one by one
// before the whole table is written instead.
const brickPageBatch = 64

// load readies the bricks a draw wants, as far as the allowance of bytes
// goes, and brings the page table up to date. With wait, it waits for a
// source's reads; otherwise the bricks still being read are pending, and
// arrive in a later frame. An upload that waits and has an allowance keeps
// within it: the coarse copy counts against it, and it reads no more bytes
// of bricks from a source than reads has left, so that it returns, with the
// rest pending, for the next.
func (b *gpuBricks) load(g *gpuRenderer, dev *wgpu.Device, v *Volume, wait bool, allowance, reads *int64) error {
	st := &b.stats
	b.setCounts(b.counts()) // Zero for the first of the frame's draws of this volume.
	budgeted := wait && *allowance < math.MaxInt64/2
	for _, w := range b.order {
		b.stamp[w.index] = b.clock
	}
	pitch := v.brick + 1
	b.tail = len(b.order) - 1
	st.Wanted += len(b.order)
	var failed error
	known := b.knownNow
	// What a session's frame uploads of the coarse copy, beside its bricks.
	coarseLeft := int64(coarseFrameBytes)
	if wait {
		coarseLeft = math.MaxInt64
	}
	if budgeted {
		coarseLeft = *allowance
	}
	charge := func(n int64) {
		coarseLeft -= n
		if budgeted {
			*allowance -= n
			coarseLeft = *allowance
		}
	}
	// affords reports whether a brick may be had of the source: the cache
	// holds it, or the reads have not run out.
	affords := func(index int32) bool {
		return !budgeted || v.source == nil || *reads > 0 || v.cache.holds(int(index))
	}
	// fetch is a brick from the source, every read of which goes through it:
	// pending when it is not to be had now, and counted as Failed when it
	// could not be read.
	fetch := func(index int32) (brick *volumeBrick, pending bool) {
		if !affords(index) {
			return nil, true
		}
		if budgeted && !v.cache.holds(int(index)) {
			*reads -= int64(v.brickBytes())
		}
		brick, pending, err := v.cache.get(int(index), wait, b)
		if err != nil {
			st.Failed++
			st.Err = err
			return nil, false
		}
		return brick, pending
	}
	// blurred draws a brick that has no slot from the coarse copy, filling
	// the brick's part of it first if nothing has: from samples already in
	// hand, or read now. It counts the brick under count, unless it is found
	// to be one whose read failed.
	blurred := func(index int32, brick *volumeBrick, count *int) {
		if b.factor == 0 {
			*count++
			return
		}
		if !b.coarse[index] && coarseLeft > 0 {
			switch {
			case brick != nil:
			case v.source == nil:
				v.denseBrick(int(index), &b.brick)
				brick = &b.brick
			default:
				var pending bool
				if brick, pending = fetch(index); brick == nil && !pending {
					return
				}
			}
			if brick != nil {
				n, err := b.coarsen(dev, v, int(index), brick)
				if err != nil && failed == nil {
					failed = err
				}
				charge(n)
				g.shared.recordTextureUpload(g.stagingUpload, n, true)
			}
		}
		*count++
		if b.coarse[index] {
			st.Coarse++
		} else {
			b.blank++
		}
	}
	for at, w := range b.order {
		if at > b.tail && b.brickSlot[w.index] < 0 {
			// A nearer brick took this one's slot, or none is left.
			blurred(w.index, nil, &st.Missing)
			continue
		}
		if b.brickSlot[w.index] >= 0 {
			st.Resident++
			continue
		}
		if *allowance <= 0 {
			blurred(w.index, nil, &st.Pending)
			continue
		}
		if !affords(w.index) {
			st.Pending++
			continue
		}
		// A brick whose samples nothing has read yet is read first, to learn
		// whether the style shows it at all: one it leaves transparent
		// throughout takes no slot, and is not wanted again. One that is
		// known to show takes its slot first, and is read only if it has one.
		learned := v.source == nil || len(known) > 0 && known[w.index]
		var brick *volumeBrick
		read := func() (ok bool) {
			var pending bool
			if brick, pending = fetch(w.index); pending {
				st.Pending++
			}
			return brick != nil
		}
		if !learned {
			if !read() {
				continue
			}
			if b.lut.c != nil && !w.cut && !b.lut.shows(brick.lo, brick.hi) {
				st.Wanted--
				continue
			}
		}
		slot := b.takeSlot(at)
		if slot < 0 {
			blurred(w.index, brick, &st.Missing)
			continue
		}
		var data []byte
		switch {
		case v.source == nil:
			v.denseBrick(int(w.index), &b.brick)
			brick = &b.brick
		case brick == nil && !read():
			b.free = append(b.free, slot)
			continue
		}
		b.scratch = brick.bytes(b.scratch[:0])
		data = b.scratch
		sx, sy, sz := int(slot)%b.grid[0], int(slot)/b.grid[0]%b.grid[1], int(slot)/(b.grid[0]*b.grid[1])
		err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: b.atlas, Origin: wgpu.Origin3D{X: uint32(sx * pitch), Y: uint32(sy * pitch), Z: uint32(sz * pitch)}}, data,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(pitch * v.format.Bytes()), RowsPerImage: uint32(pitch)},
			&wgpu.Extent3D{Width: uint32(pitch), Height: uint32(pitch), DepthOrArrayLayers: uint32(pitch)})
		if err != nil {
			b.free = append(b.free, slot)
			failed = err
			break
		}
		b.slotBrick[slot], b.brickSlot[w.index] = w.index, slot
		copy(b.page[4*w.index:], []byte{byte(sx), byte(sy), byte(sz), 1})
		b.dirty = append(b.dirty, w.index)
		*allowance -= int64(len(data))
		st.Uploads++
		st.Held++
		st.Resident++
		g.shared.recordTextureUpload(g.stagingUpload, int64(len(data)), st.Uploads > 1)
		// Its coarse copy too, for when it loses its slot.
		if n, err := b.coarsen(dev, v, int(w.index), brick); err != nil {
			failed = err
			break
		} else {
			if budgeted {
				charge(n)
			}
			g.shared.recordTextureUpload(g.stagingUpload, n, true)
		}
	}
	if err := b.writePages(dev, v); err != nil {
		return err
	}
	return failed
}

// writePages writes the page table's changed texels.
func (b *gpuBricks) writePages(dev *wgpu.Device, v *Volume) error {
	if len(b.dirty) == 0 {
		return nil
	}
	defer func() { b.dirty = b.dirty[:0] }()
	if len(b.dirty) > brickPageBatch {
		return dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: b.pages}, b.page,
			&wgpu.ImageDataLayout{BytesPerRow: uint32(4 * v.lattice[0]), RowsPerImage: uint32(v.lattice[1])},
			&wgpu.Extent3D{Width: uint32(v.lattice[0]), Height: uint32(v.lattice[1]), DepthOrArrayLayers: uint32(v.lattice[2])})
	}
	for _, brick := range b.dirty {
		at := v.brickAt(int(brick))
		err := dev.Queue().WriteTexture(
			&wgpu.ImageCopyTexture{Texture: b.pages, Origin: wgpu.Origin3D{X: uint32(at[0]), Y: uint32(at[1]), Z: uint32(at[2])}}, b.page[4*brick:4*brick+4],
			&wgpu.ImageDataLayout{BytesPerRow: 4, RowsPerImage: 1}, &wgpu.Extent3D{Width: 1, Height: 1, DepthOrArrayLayers: 1})
		if err != nil {
			return err
		}
	}
	return nil
}

// brickReadFrames is how many frames a brick's read outlives the last that
// wanted it. Each of a session's views counts its own frames on the one
// clock, so this is also how many views may take turns without one's frames
// ending another's reads.
const brickReadFrames = 16

// brickLoad is what one call of loadBricks came to, for its own draw: other
// views' frames may be loading the same bricks, so what the bricks themselves
// say may be read only under the shared lock, and adds up every view's.
type brickLoad struct {
	uploaded  int64
	remaining int   // Bricks left for a later call: see gpuBricks.remaining.
	err       error // Of a read of the source that failed.
}

// remaining is how many bricks the last frame left for another to upload:
// those pending, and those with no slot whose part of the coarse copy is
// still to be filled.
func (b *gpuBricks) remaining() int {
	if b.factor == 0 {
		return b.stats.Pending
	}
	return b.stats.Pending + b.blank
}

// coarseBytes is the size of a brick's part of the coarse copy.
func (b *gpuBricks) coarseBytes(v *Volume) int64 {
	if b.factor == 0 {
		return 0
	}
	m := int64(v.brick / b.factor)
	return m * m * m * int64(v.format.Bytes())
}

// wantedLately reports whether a recent frame wanted a brick, whether or not
// it had the allowance or the slot to ask for it.
func (b *gpuBricks) wantedLately(index int) bool {
	return b.clock-b.stamp[index] <= brickReadFrames
}

// absent is which bricks the device does not hold: what a software caster
// leaves out to draw the picture the device draws.
func (b *gpuBricks) absent() []bool {
	out := make([]bool, len(b.brickSlot))
	for i, s := range b.brickSlot {
		out[i] = s < 0
	}
	return out
}
