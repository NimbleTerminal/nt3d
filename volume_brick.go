// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A volume is drawn whole, from one 3D texture, where a device can hold it
// so and the budget allows; otherwise, and always when its samples come from
// a VolumeSource, it is drawn in bricks. The bricks are a lattice over the
// grid, every brick volumeBrickEdge cells along each axis. A brick stores
// one sample more than that along each axis: the first samples of its
// neighbors, so that any position inside it is mixed from its own samples
// alone and neighboring bricks agree exactly where they meet.

// volumeBrickEdge is how many cells a brick spans along each axis.
const volumeBrickEdge = 32

const (
	// MaxVolumeSourceDimension is the most samples a volume supplied by a
	// VolumeSource has along one axis. It is drawn in bricks, so it may be
	// larger than a device's 3D textures.
	MaxVolumeSourceDimension = 4096
	// DefaultVolumeCacheBytes is the memory a volume keeps of a
	// VolumeSource's samples when its grid names none.
	DefaultVolumeCacheBytes = 256 << 20
)

// VolumeSamples is one slice of samples, of one VolumeFormat: the slice of
// that format is set and the others are nil.
type VolumeSamples struct {
	Uint8   []uint8
	Int16   []int16
	Uint16  []uint16
	Float32 []float32
}

// VolumeSource supplies a volume's samples a box at a time, so that a volume
// larger than memory, or one that is slow to read, need never be assembled
// whole. See VolumeGrid.Source.
type VolumeSource interface {
	// ReadVolume fills dst, the slice of it that is of the volume's format,
	// with the samples of a box of the grid: size[0]·size[1]·size[2] of
	// them from sample start, i running fastest as in VolumeGrid. The same
	// box always holds the same samples. It is called from several
	// goroutines at once; ctx ends when the samples are no longer wanted,
	// and an error then is not reported. An error while ctx has not ended,
	// context.Canceled included, is a read that failed.
	ReadVolume(ctx context.Context, start, size [3]int, dst VolumeSamples) error
}

// volumeBrick is one brick's samples: edge+1 along each axis, i fastest,
// those beyond the grid repeating its outermost.
type volumeBrick struct {
	u8     []uint8
	i16    []int16
	u16    []uint16
	f32    []float32
	lo, hi float32
}

// brickLattice is how many bricks of edge cells cover a grid along each axis.
func brickLattice(size [3]int, edge int) (n [3]int) {
	for k := range n {
		n[k] = max(1, (size[k]-1+edge-1)/edge)
	}
	return n
}

// brickCount is how many bricks the volume has.
func (v *Volume) brickCount() int { return v.lattice[0] * v.lattice[1] * v.lattice[2] }

// brickAt is the lattice position of a brick.
func (v *Volume) brickAt(index int) [3]int {
	return [3]int{index % v.lattice[0], index / v.lattice[0] % v.lattice[1], index / (v.lattice[0] * v.lattice[1])}
}

// brickBytes is the size of one brick's samples.
func (v *Volume) brickBytes() int {
	n := v.brick + 1
	return n * n * n * v.format.Bytes()
}

// brickBox is the part of the field a brick holds, in grid coordinates: the
// outer half voxels included at the grid's edges.
func (v *Volume) brickBox(index int) (lo, hi nt3dmath.Vec3) {
	b := v.brickAt(index)
	var l, h [3]float32
	for k := range 3 {
		l[k] = float32(b[k] * v.brick)
		h[k] = float32(min((b[k]+1)*v.brick, v.size[k]-1))
		if b[k] == 0 {
			l[k] = -.5
		}
		if b[k] == v.lattice[k]-1 {
			h[k] = float32(v.size[k]) - .5
		}
	}
	return nt3dmath.Vec3{X: l[0], Y: l[1], Z: l[2]}, nt3dmath.Vec3{X: h[0], Y: h[1], Z: h[2]}
}

// cutBrick copies a brick out of a whole grid's samples.
func cutBrick[T volumeSample](data []T, size [3]int, at [3]int, edge int, dst []T) []T {
	n := edge + 1
	dst = dst[:0]
	for z := range n {
		k := min(at[2]*edge+z, size[2]-1)
		for y := range n {
			j := min(at[1]*edge+y, size[1]-1)
			row := size[0] * (j + size[1]*k)
			first := at[0] * edge
			have := min(n, size[0]-first)
			dst = append(dst, data[row+first:row+first+have]...)
			for range n - have {
				dst = append(dst, data[row+size[0]-1])
			}
		}
	}
	return dst
}

// spreadBrick makes a whole brick of the n samples a side a source gave for
// one at the grid's edge, repeating the outermost.
func spreadBrick[T volumeSample](raw []T, n [3]int, edge int) []T {
	full := edge + 1
	if n == [3]int{full, full, full} {
		return raw
	}
	out := make([]T, 0, full*full*full)
	for z := range full {
		k := min(z, n[2]-1)
		for y := range full {
			j := min(y, n[1]-1)
			row := n[0] * (j + n[1]*k)
			out = append(out, raw[row:row+n[0]]...)
			for range full - n[0] {
				out = append(out, raw[row+n[0]-1])
			}
		}
	}
	return out
}

// appendSamples appends samples as a texture holds them: little-endian.
func appendSamples[T volumeSample](dst []byte, data []T) []byte {
	switch d := any(data).(type) {
	case []uint8:
		return append(dst, d...)
	case []int16:
		for _, s := range d {
			dst = append(dst, byte(s), byte(uint16(s)>>8))
		}
	case []uint16:
		for _, s := range d {
			dst = append(dst, byte(s), byte(s>>8))
		}
	case []float32:
		for _, s := range d {
			bits := math.Float32bits(s)
			dst = append(dst, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
		}
	}
	return dst
}

// bytes appends the brick's samples as a texture holds them.
func (b *volumeBrick) bytes(dst []byte) []byte {
	switch {
	case b.u8 != nil:
		return appendSamples(dst, b.u8)
	case b.i16 != nil:
		return appendSamples(dst, b.i16)
	case b.u16 != nil:
		return appendSamples(dst, b.u16)
	}
	return appendSamples(dst, b.f32)
}

// denseBrick cuts a brick out of a volume that holds all its samples.
func (v *Volume) denseBrick(index int, b *volumeBrick) {
	at := v.brickAt(index)
	switch v.format {
	case VolumeUint8:
		b.u8 = cutBrick(v.u8, v.size, at, v.brick, b.u8)
		b.lo, b.hi = sampleRange(b.u8)
	case VolumeInt16:
		b.i16 = cutBrick(v.i16, v.size, at, v.brick, b.i16)
		b.lo, b.hi = sampleRange(b.i16)
	case VolumeUint16:
		b.u16 = cutBrick(v.u16, v.size, at, v.brick, b.u16)
		b.lo, b.hi = sampleRange(b.u16)
	default:
		b.f32 = cutBrick(v.f32, v.size, at, v.brick, b.f32)
		b.lo, b.hi = sampleRange(b.f32)
	}
}

// brickRanges is every brick's smallest and largest sample, two to a brick,
// and whether each is known: a volume that holds its samples finds them all
// the first time they are asked for, and known is then nil; one with a
// source learns a brick's as it reads it, on other goroutines, so what is
// known by now is copied into the slices given.
func (v *Volume) brickRanges(ranges []float32, known []bool) ([]float32, []bool) {
	if v.source != nil {
		v.cache.mu.Lock()
		defer v.cache.mu.Unlock()
		return append(ranges[:0], v.cache.ranges...), append(known[:0], v.cache.known...)
	}
	v.rangesOnce.Do(func() {
		count := v.brickCount()
		v.ranges = make([]float32, 2*count)
		var b volumeBrick
		for i := range count {
			v.denseBrick(i, &b)
			v.ranges[2*i], v.ranges[2*i+1] = b.lo, b.hi
		}
	})
	return v.ranges, nil
}

// readBrick reads one brick from the volume's source.
func (v *Volume) readBrick(ctx context.Context, index int) (*volumeBrick, error) {
	at := v.brickAt(index)
	var start, n [3]int
	count := 1
	for k := range 3 {
		start[k] = at[k] * v.brick
		n[k] = min(v.brick+1, v.size[k]-start[k])
		count *= n[k]
	}
	b := &volumeBrick{}
	var dst VolumeSamples
	switch v.format {
	case VolumeUint8:
		dst.Uint8 = make([]uint8, count)
	case VolumeInt16:
		dst.Int16 = make([]int16, count)
	case VolumeUint16:
		dst.Uint16 = make([]uint16, count)
	default:
		dst.Float32 = make([]float32, count)
	}
	if err := v.source.ReadVolume(ctx, start, n, dst); err != nil {
		return nil, err
	}
	switch v.format {
	case VolumeUint8:
		b.u8 = spreadBrick(dst.Uint8, n, v.brick)
		b.lo, b.hi = sampleRange(b.u8)
	case VolumeInt16:
		b.i16 = spreadBrick(dst.Int16, n, v.brick)
		b.lo, b.hi = sampleRange(b.i16)
	case VolumeUint16:
		b.u16 = spreadBrick(dst.Uint16, n, v.brick)
		b.lo, b.hi = sampleRange(b.u16)
	default:
		sum := float32(0)
		for _, s := range dst.Float32 {
			sum += s - s
		}
		b.f32 = spreadBrick(dst.Float32, n, v.brick)
		b.lo, b.hi = sampleRange(b.f32)
		if sum != 0 || !validFloat(b.lo, b.hi) {
			return nil, fmt.Errorf("%w: a source's float32 samples must be finite", ErrVolume)
		}
	}
	return b, nil
}

// volumeReaders is how many of a source's reads run at once, and
// volumeReadAhead how many are running or waiting to run before frames ask
// for no more. A frame asks for its nearest bricks first, so what it has to
// leave out is what it can best do without, and a volume of a million
// bricks does not queue a million reads.
const (
	volumeReaders   = 4
	volumeReadAhead = 64
)

// brickCache is the bricks a volume has read from its source: what the
// software renderer, picking and Volume.Sample read, and what a GPU renderer
// uploads from. It keeps the most recently used, up to budget bytes, and
// every brick's range once it has been read.
type brickCache struct {
	v       *Volume
	mu      sync.Mutex
	entries map[int]*brickEntry
	bytes   int64
	budget  int64
	clock   uint64
	ranges  []float32
	known   []bool
	readers chan struct{}
	reads   int64
	reading int // Reads that have not ended.
}

// brickEntry is a brick that is cached, or being read: done is closed when
// brick or err is set.
type brickEntry struct {
	brick  *volumeBrick
	err    error
	done   chan struct{}
	cancel context.CancelFunc
	used   uint64
	asker  *gpuBricks // Whose frame last asked for it.
	pinned bool       // Someone waits on it: no frame's moving on cancels it.
}

// errReadCanceled is the error of a read the cache itself canceled. A
// source's own context.Canceled is not it, and is a read that failed.
var errReadCanceled = errors.New("nt3d: a volume read was canceled")

func newBrickCache(v *Volume, budget int64) *brickCache {
	count := v.brickCount()
	return &brickCache{v: v, entries: make(map[int]*brickEntry), budget: budget, ranges: make([]float32, 2*count), known: make([]bool, count), readers: make(chan struct{}, volumeReaders)}
}

// get is a brick, read from the source if the cache does not hold it. With
// wait it returns when the brick is read; without, at once, and pending
// reports that the brick is being read: for asker, whose frames may then
// cancel it with cancelUnwanted. A read that volumeReadAhead leaves no room
// for is not begun, and is as pending as one that is.
func (c *brickCache) get(index int, wait bool, asker *gpuBricks) (b *volumeBrick, pending bool, err error) {
	for {
		e := c.ask(index, wait, asker)
		if e == nil {
			return nil, true, nil
		}
		if wait {
			<-e.done
		} else {
			select {
			case <-e.done:
			default:
				return nil, true, nil
			}
		}
		if e.err != errReadCanceled {
			return e.brick, false, e.err
		}
		// A frame's read was canceled before this caller came for it.
		if !wait {
			return nil, true, nil
		}
		// The read asked for next is pinned from its start, so nothing
		// cancels it: this goes round once.
	}
}

// holds reports whether a brick can be had without reading the source: it is
// cached, or its read is under way or has failed.
func (c *brickCache) holds(index int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[index] != nil
}

// ask is the entry of a brick, its read started if there is none; nil when
// the read would have to wait behind too many others and the caller does not
// wait for it.
func (c *brickCache) ask(index int, wait bool, asker *gpuBricks) *brickEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[index]
	if e == nil {
		if !wait && c.reading >= volumeReadAhead {
			return nil
		}
		c.reading++
		ctx, cancel := context.WithCancel(context.Background())
		e = &brickEntry{done: make(chan struct{}), cancel: cancel}
		c.entries[index] = e
		go c.read(ctx, index, e)
	}
	c.clock++
	e.used = c.clock
	if wait {
		e.pinned = true
	} else {
		e.asker = asker
	}
	return e
}

// read reads a brick and keeps it. A read that is canceled is forgotten, to
// be started again when the brick is next wanted; one that fails is kept, so
// that it is not tried again every frame.
func (c *brickCache) read(ctx context.Context, index int, e *brickEntry) {
	var b *volumeBrick
	var err error
	select {
	case c.readers <- struct{}{}:
		b, err = c.v.readBrick(ctx, index)
		<-c.readers
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil && ctx.Err() != nil {
		err = errReadCanceled
	}
	c.mu.Lock()
	c.reading--
	e.brick, e.err = b, err
	e.cancel()
	switch {
	case err == errReadCanceled:
		delete(c.entries, index)
	case err == nil:
		c.reads++
		c.ranges[2*index], c.ranges[2*index+1], c.known[index] = b.lo, b.hi, true
		c.bytes += int64(c.v.brickBytes())
		c.evict(index)
	}
	close(e.done)
	c.mu.Unlock()
}

// evict forgets the bricks used longest ago until the cache is within its
// budget, sparing one. The caller holds the lock.
func (c *brickCache) evict(spare int) {
	for c.bytes > c.budget {
		oldest, at := uint64(math.MaxUint64), -1
		for i, e := range c.entries {
			if i != spare && e.brick != nil && e.used < oldest {
				oldest, at = e.used, i
			}
		}
		if at < 0 {
			return
		}
		delete(c.entries, at)
		c.bytes -= int64(c.v.brickBytes())
	}
}

// cancelUnwanted ends the reads that asker's frames asked for last and that
// wanted says they no longer want: the camera has moved on. Reads another
// session asked for since are for its own frames to cancel.
func (c *brickCache) cancelUnwanted(asker *gpuBricks, wanted func(index int) bool) {
	c.mu.Lock()
	for i, e := range c.entries {
		if e.brick == nil && e.err == nil && !e.pinned && e.asker == asker && !wanted(i) {
			e.cancel()
		}
	}
	c.mu.Unlock()
}

// retry forgets the reads that failed, so that they are tried again.
func (c *brickCache) retry() {
	c.mu.Lock()
	for i, e := range c.entries {
		if e.err != nil {
			delete(c.entries, i)
		}
	}
	c.mu.Unlock()
}

// failure is the error of a read that failed, if one has.
func (c *brickCache) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.err != nil && e.err != errReadCanceled {
			return e.err
		}
	}
	return nil
}

// brickMemo is the brick a ray last read: a ray's next sample is nearly
// always in the same one, and neighboring rays' too.
type brickMemo struct {
	index int
	brick *volumeBrick
	err   error
}

// trilinearBrick is trilinear for a brick's samples: n a side.
func trilinearBrick[T volumeSample](data []T, n int, i0, i1, j0, j1, k0, k1 int, fx, fy, fz float32) float32 {
	a, b, c, d := (j0+k0*n)*n, (j1+k0*n)*n, (j0+k1*n)*n, (j1+k1*n)*n
	mix := func(p, q T) float32 { return float32(p) + (float32(q)-float32(p))*fx }
	lo := mix(data[a+i0], data[a+i1])
	lo += (mix(data[b+i0], data[b+i1]) - lo) * fy
	hi := mix(data[c+i0], data[c+i1])
	hi += (mix(data[d+i0], data[d+i1]) - hi) * fy
	return lo + (hi-lo)*fz
}

// brickCell is the brick that holds the cell from sample i0, and the cell's
// place in it.
func (v *Volume) brickCell(i0, i1, axis int) (brick, l0, l1 int) {
	brick = min(i0/v.brick, v.lattice[axis]-1)
	l0 = i0 - brick*v.brick
	return brick, l0, l0 + i1 - i0
}

// brickSample reads the field at grid coordinates through the volume's
// bricks, as the brick shader does: absent, when it is not nil, says which
// bricks to leave out, and the sample of one that is left out, or that could
// not be read, is no sample.
func (v *Volume) brickSample(m *brickMemo, absent []bool, x, y, z float32) (float32, bool) {
	return v.brickSampleCoarse(m, absent, nil, x, y, z)
}

// brickSampleCoarse is brickSample with the coarse copy a device draws
// absent bricks from.
func (v *Volume) brickSampleCoarse(m *brickMemo, absent []bool, coarse *coarseView, x, y, z float32) (float32, bool) {
	i0, i1, fx := gridCell(x, v.size[0])
	j0, j1, fy := gridCell(y, v.size[1])
	k0, k1, fz := gridCell(z, v.size[2])
	bx, i0, i1 := v.brickCell(i0, i1, 0)
	by, j0, j1 := v.brickCell(j0, j1, 1)
	bz, k0, k1 := v.brickCell(k0, k1, 2)
	index := bx + v.lattice[0]*(by+v.lattice[1]*bz)
	if absent != nil && absent[index] {
		// As a device that does not hold the brick draws it: from its
		// coarse copy, if it has one.
		if coarse != nil && coarse.valid[index] {
			return coarse.sample(v, [3]int{bx, by, bz}, index, x, y, z), true
		}
		return 0, false
	}
	if v.source == nil {
		return v.sample(x, y, z), true
	}
	if m.brick == nil || m.index != index {
		b, _, err := v.cache.get(index, true, nil)
		if err != nil {
			m.err = err
			return 0, false
		}
		m.index, m.brick = index, b
	}
	n := v.brick + 1
	switch b := m.brick; v.format {
	case VolumeUint8:
		return trilinearBrick(b.u8, n, i0, i1, j0, j1, k0, k1, fx, fy, fz), true
	case VolumeInt16:
		return trilinearBrick(b.i16, n, i0, i1, j0, j1, k0, k1, fx, fy, fz), true
	case VolumeUint16:
		return trilinearBrick(b.u16, n, i0, i1, j0, j1, k0, k1, fx, fy, fz), true
	default:
		return trilinearBrick(b.f32, n, i0, i1, j0, j1, k0, k1, fx, fy, fz), true
	}
}
