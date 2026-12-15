// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// A volume drawn in bricks has a coarse copy beside its atlas: the whole
// grid at one sample for every few each way, each the mean of the samples
// it stands for, in one small texture. Where the atlas does not hold a
// brick, because the budget has no room for it or because it is still to
// be uploaded, the shader reads the coarse copy instead, so that the
// picture is blurred there and not blank. The coarse copy is filled a
// brick at a time, from the samples of each brick as they are first read:
// a brick that has never been read has no coarse copy either, and adds
// nothing. A brick that loses its slot falls back to its coarse copy.
//
// Within a brick the coarse samples are mixed as fine ones are, but never
// with a neighboring brick's, which may not have been read; and what is
// read is held to the brick's own smallest and largest sample, so that a
// brick the style leaves transparent stays transparent when it is drawn
// coarse.

// coarseShare is the part of a volume's budget its coarse copy may take.
const coarseShare = 8

// coarseFrameBytes is about how many bytes of coarse samples one frame of
// a session uploads, beside its allowance of bricks.
const coarseFrameBytes = 2 << 20

// coarseFactor is how many samples each way one coarse sample stands for:
// the smallest of 2, 4 and 8 whose copy of the volume fits its share of the
// budget and a 3D texture, or 0 when none does and there is no coarse copy.
func coarseFactor(v *Volume, budget int64, limit uint32) int {
	for _, f := range []int{2, 4, 8} {
		dims := coarseDims(v, f)
		bytes := int64(dims[0]) * int64(dims[1]) * int64(dims[2]) * int64(v.format.Bytes())
		if v.brick%f == 0 && bytes <= budget/coarseShare && uint32(max(dims[0], dims[1], dims[2])) <= limit {
			return f
		}
	}
	return 0
}

// coarseDims is the size of a volume's coarse copy at a factor.
func coarseDims(v *Volume, factor int) (dims [3]int) {
	for k := range dims {
		dims[k] = (v.size[k] + factor - 1) / factor
	}
	return dims
}

// coarseView is a device's coarse copy of a volume as the software ray
// marcher reads it, to draw in software the picture the device draws:
// which bricks have a coarse copy, the copy's samples, and each brick's
// smallest and largest sample, which the coarse samples are held to.
type coarseView struct {
	factor int
	dims   [3]int
	valid  []bool
	data   []float32
	ranges []float32
}

// sample reads the coarse copy at grid coordinates within a brick, as the
// brick shader's coarseField does.
func (c *coarseView) sample(v *Volume, brick [3]int, index int, x, y, z float32) float32 {
	f := float32(c.factor)
	m := v.brick / c.factor
	var a, b [3]int
	var w [3]float32
	for k, p := range [3]float32{x, y, z} {
		lo := brick[k] * m
		hi := min(lo+m, c.dims[k]) - 1
		at := min(max((p-(f-1)*.5)/f, float32(lo)), float32(hi))
		below := float32(math.Floor(float64(at)))
		a[k] = int(below)
		b[k] = min(a[k]+1, hi)
		w[k] = at - below
	}
	read := func(i, j, k int) float32 { return c.data[i+c.dims[0]*(j+c.dims[1]*k)] }
	mix := func(p, q, t float32) float32 { return p + (q-p)*t }
	x00 := mix(read(a[0], a[1], a[2]), read(b[0], a[1], a[2]), w[0])
	x10 := mix(read(a[0], b[1], a[2]), read(b[0], b[1], a[2]), w[0])
	x01 := mix(read(a[0], a[1], b[2]), read(b[0], a[1], b[2]), w[0])
	x11 := mix(read(a[0], b[1], b[2]), read(b[0], b[1], b[2]), w[0])
	value := mix(mix(x00, x10, w[1]), mix(x01, x11, w[1]), w[2])
	return min(max(value, c.ranges[2*index]), c.ranges[2*index+1])
}

// volumeCoarseView is the coarse copy a software caster reads where
// volumeAbsentBricks leaves a brick out; tests stand in for it.
var volumeCoarseView = func(*Volume) *coarseView { return nil }

// keepCoarseView has a device's bricks keep their coarse samples on the
// CPU as well, for coarseView; tests set it.
var keepCoarseView = false

// meanBlock is the coarse samples of a brick: the mean of each factor
// samples a side of the n-a-side brick's own cells, m a side.
func meanBlock[T volumeSample](data []T, n, factor int, dst []float64) []float64 {
	m := (n - 1) / factor
	dst = dst[:0]
	scale := 1 / float64(factor*factor*factor)
	for z := range m {
		for y := range m {
			for x := range m {
				sum := float64(0)
				for k := range factor {
					for j := range factor {
						row := (x * factor) + n*((y*factor+j)+n*(z*factor+k))
						for i := range factor {
							sum += float64(data[row+i])
						}
					}
				}
				dst = append(dst, sum*scale)
			}
		}
	}
	return dst
}

// newCoarse makes the textures of a volume's coarse copy and of its bricks'
// ranges. Without a factor the coarse copy is a single sample that nothing
// reads.
func (b *gpuBricks) newCoarse(dev *wgpu.Device, v *Volume, factor int) (err error) {
	b.factor, b.coarseDims = factor, [3]int{1, 1, 1}
	if factor > 0 {
		b.coarseDims = coarseDims(v, factor)
		b.coarse = make([]bool, v.brickCount())
	}
	d := b.coarseDims
	if b.proxy, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "nt3d volume coarse", Size: wgpu.Extent3D{Width: uint32(d[0]), Height: uint32(d[1]), DepthOrArrayLayers: uint32(d[2])},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: volumeTextureFormat(v.format),
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	}); err != nil {
		return err
	}
	if b.ranges, err = dev.CreateTexture(&wgpu.TextureDescriptor{
		Label: "nt3d volume brick ranges", Size: wgpu.Extent3D{Width: uint32(v.lattice[0]), Height: uint32(v.lattice[1]), DepthOrArrayLayers: uint32(v.lattice[2])},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension3D, Format: gputypes.TextureFormatRG32Float,
		Usage: gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	}); err != nil {
		return err
	}
	if b.proxyView, err = dev.CreateTextureView(b.proxy, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D}); err != nil {
		return err
	}
	if b.rangesView, err = dev.CreateTextureView(b.ranges, &wgpu.TextureViewDescriptor{Dimension: gputypes.TextureViewDimension3D}); err != nil {
		return err
	}
	if keepCoarseView && factor > 0 {
		b.view = &coarseView{factor: factor, dims: d, valid: b.coarse, data: make([]float32, d[0]*d[1]*d[2]), ranges: make([]float32, 2*v.brickCount())}
	}
	return nil
}

// coarsen fills a brick's part of the coarse copy from the brick's samples,
// and writes the brick's range beside it; it returns the bytes uploaded.
func (b *gpuBricks) coarsen(dev *wgpu.Device, v *Volume, index int, brick *volumeBrick) (int64, error) {
	if b.factor == 0 || b.coarse[index] {
		return 0, nil
	}
	n := v.brick + 1
	switch v.format {
	case VolumeUint8:
		b.means = meanBlock(brick.u8, n, b.factor, b.means)
	case VolumeInt16:
		b.means = meanBlock(brick.i16, n, b.factor, b.means)
	case VolumeUint16:
		b.means = meanBlock(brick.u16, n, b.factor, b.means)
	default:
		b.means = meanBlock(brick.f32, n, b.factor, b.means)
	}
	// The block's place in the coarse copy, less what lies beyond the grid.
	m := v.brick / b.factor
	at := v.brickAt(index)
	var lo, size [3]int
	for k := range 3 {
		lo[k] = at[k] * m
		size[k] = min(m, b.coarseDims[k]-lo[k])
		if size[k] < 1 {
			return 0, nil
		}
	}
	data := b.scratch[:0]
	for z := range size[2] {
		for y := range size[1] {
			for x := range size[0] {
				mean := b.means[x+m*(y+m*z)]
				var stored float32
				switch v.format {
				case VolumeUint8:
					s := uint8(math.Floor(mean + .5))
					data, stored = append(data, s), float32(s)
				case VolumeInt16:
					s := int16(math.Floor(mean + .5))
					data, stored = append(data, byte(s), byte(uint16(s)>>8)), float32(s)
				case VolumeUint16:
					s := uint16(math.Floor(mean + .5))
					data, stored = append(data, byte(s), byte(s>>8)), float32(s)
				default:
					stored = float32(mean)
					bits := math.Float32bits(stored)
					data = append(data, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
				}
				if b.view != nil {
					d := b.coarseDims
					b.view.data[lo[0]+x+d[0]*(lo[1]+y+d[1]*(lo[2]+z))] = stored
				}
			}
		}
	}
	b.scratch = data
	err := dev.Queue().WriteTexture(
		&wgpu.ImageCopyTexture{Texture: b.proxy, Origin: wgpu.Origin3D{X: uint32(lo[0]), Y: uint32(lo[1]), Z: uint32(lo[2])}}, data,
		&wgpu.ImageDataLayout{BytesPerRow: uint32(size[0] * v.format.Bytes()), RowsPerImage: uint32(size[1])},
		&wgpu.Extent3D{Width: uint32(size[0]), Height: uint32(size[1]), DepthOrArrayLayers: uint32(size[2])})
	if err != nil {
		return 0, err
	}
	var bounds [8]byte
	for k, f := range [2]float32{brick.lo, brick.hi} {
		bits := math.Float32bits(f)
		bounds[4*k], bounds[4*k+1], bounds[4*k+2], bounds[4*k+3] = byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24)
	}
	if err = dev.Queue().WriteTexture(
		&wgpu.ImageCopyTexture{Texture: b.ranges, Origin: wgpu.Origin3D{X: uint32(at[0]), Y: uint32(at[1]), Z: uint32(at[2])}}, bounds[:],
		&wgpu.ImageDataLayout{BytesPerRow: 8, RowsPerImage: 1}, &wgpu.Extent3D{Width: 1, Height: 1, DepthOrArrayLayers: 1}); err != nil {
		return 0, err
	}
	if b.view != nil {
		b.view.ranges[2*index], b.view.ranges[2*index+1] = brick.lo, brick.hi
	}
	b.coarse[index] = true
	if b.brickSlot[index] < 0 {
		// Not in the atlas: the page table sends its samples here.
		copy(b.page[4*index:], []byte{0, 0, 0, 2})
		b.dirty = append(b.dirty, int32(index))
	}
	return int64(len(data)) + 8, nil
}
