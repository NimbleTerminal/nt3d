// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"nimbleterminal.dev/ntgpuimage"
)

// UV is a normalized image coordinate; (0,0) is the top-left corner.
type UV struct{ U, V float32 }

// TextureOptions configures mipmap generation and CPU retention for
// NewTextureWithOptions, NewNormalMapWithOptions, and NewORMMapWithOptions.
// The zero value matches NewTexture (CPU mipmaps generated transiently on
// upload, eligible for SetReleaseCPU).
type TextureOptions struct {
	// NoMipmaps uploads and samples level 0 alone (1.0x pixel bytes rather than
	// 1.33x), skipping mipmap generation on both CPU and GPU. Use it for live
	// video frames, HUD cards, or surfaces never viewed far off or at a slant.
	NoMipmaps bool
	// GPUMipmaps generates the mipmap chain on the GPU during upload or in-place
	// Update instead of building CPU mipmaps. Software rendering still builds
	// CPU mips lazily only if a software renderer samples the texture.
	GPUMipmaps bool
	// KeepCPU sets Texture.SetKeepCPU(true) on the returned texture.
	KeepCPU bool
}

// Texture holds straight (non-premultiplied) RGBA8 image pixels, with alpha
// used by Cutout and Transparent materials. The zero value is invalid.
// GPU resources are owned by each renderer, not by Texture, except an
// external texture's view (NewExternalTexture), which its caller owns.
type Texture struct {
	hdr       []hdrImage // Internal linear HDR lightmap mip chain.
	hdrSource bool

	data          bool // Linear vector data, not sRGB color.
	orm           bool // Data that is occlusion, roughness and metalness, not a normal.
	noMipmaps     bool
	gpuMipmaps    bool
	layers        int // Number of 2D array layers; 0 or 1 means a single-layer 2D texture.
	width, height int
	pixels        []byte
	shader        string
	parameters    [4]float32
	mips          []*image.NRGBA   // Layer 0 mipmaps, built when first sampled in software.
	cutMips       []*image.NRGBA   // Layer 0 cutout mipmaps: alpha rank-matched to level 0.
	layerMips     [][]*image.NRGBA // Per-layer mipmaps for layers > 0 when layers > 1.
	layerCutMips  [][]*image.NRGBA // Per-layer cutout mipmaps for layers > 0 when layers > 1.
	layerRev      []uint64         // Per-layer revision timestamps for UpdateLayer on GPU.
	// external is an external texture's view (NewExternalTexture), which a
	// GPUSession samples in place of pixels; nil for other textures.
	external    atomic.Pointer[externalView]
	keepCPU     atomic.Bool
	cpuMu       sync.RWMutex
	cpuReleased atomic.Bool
	cpuOwner    atomic.Pointer[gpuShared]
	revision    atomic.Uint64
	texID       atomic.Uint64
}

func (t *Texture) ensureID() uint64 {
	if t == nil {
		return 0
	}
	if id := t.texID.Load(); id != 0 {
		return id
	}
	id := nextRevision.Add(1)
	if t.texID.CompareAndSwap(0, id) {
		return id
	}
	return t.texID.Load()
}

func buildTextureLevels(pixels []byte, width, height int, data, noMipmaps bool) []*image.NRGBA {
	base := &image.NRGBA{Pix: pixels, Stride: width * 4, Rect: image.Rect(0, 0, width, height)}
	if noMipmaps {
		return []*image.NRGBA{base}
	}
	chain, err := ntgpuimage.MipChain(base, ntgpuimage.MipOptions{SRGB: !data, AlphaWeighted: !data})
	if err != nil {
		return []*image.NRGBA{base}
	}
	out := make([]*image.NRGBA, len(chain))
	for i, level := range chain {
		out[i] = level.(*image.NRGBA)
	}
	return out
}

func buildCutoutLevels(levels []*image.NRGBA) []*image.NRGBA {
	if len(levels) <= 1 {
		return levels
	}
	base := levels[0]
	opaque := true
	for i := 3; i < len(base.Pix); i += 4 {
		if base.Pix[i] != 255 {
			opaque = false
			break
		}
	}
	if opaque {
		return levels
	}
	out := make([]*image.NRGBA, len(levels))
	out[0] = base
	want := bilinearAlphaShares(base)
	for i := 1; i < len(levels); i++ {
		out[i] = rankMatchAlpha(levels[i], want)
	}
	return out
}

// Layers returns the number of 2D layers in t: 1 for an ordinary texture, the
// slice length passed to NewTextureArray / NewNormalMapArray / NewORMMapArray
// for a layered texture, or 0 when t is nil.
func (t *Texture) Layers() int {
	if t == nil {
		return 0
	}
	if t.layers <= 1 {
		return 1
	}
	return t.layers
}

func (t *Texture) layerPixelsLocked(layer int) []byte {
	stride := t.width * t.height * 4
	if stride <= 0 || layer < 0 || (layer+1)*stride > len(t.pixels) {
		return nil
	}
	return t.pixels[layer*stride : (layer+1)*stride]
}

// levels is the texture's mip chain for software sampling: level 0, then each
// half the size down to 1×1, averaged in linear light by ntgpuimage.MipChain
// (or level 0 alone when NoMipmaps is set).
func (t *Texture) levels() []*image.NRGBA {
	t.cpuMu.RLock()
	if m := t.mips; len(m) > 0 {
		t.cpuMu.RUnlock()
		return m
	}
	t.cpuMu.RUnlock()

	t.cpuMu.Lock()
	defer t.cpuMu.Unlock()
	if len(t.mips) == 0 {
		pix := t.layerPixelsLocked(0)
		if pix == nil {
			return nil
		}
		t.mips = buildTextureLevels(pix, t.width, t.height, t.data, t.noMipmaps)
	}
	return t.mips
}

func (t *Texture) levelsLayer(layer int) []*image.NRGBA {
	if t.layers <= 1 || layer <= 0 {
		return t.levels()
	}
	layer = min(layer, t.layers-1)
	t.cpuMu.RLock()
	if layer < len(t.layerMips) && len(t.layerMips[layer]) > 0 {
		m := t.layerMips[layer]
		t.cpuMu.RUnlock()
		return m
	}
	t.cpuMu.RUnlock()

	t.cpuMu.Lock()
	defer t.cpuMu.Unlock()
	if len(t.layerMips) < t.layers {
		grown := make([][]*image.NRGBA, t.layers)
		copy(grown, t.layerMips)
		t.layerMips = grown
	}
	if len(t.layerMips[layer]) == 0 {
		pix := t.layerPixelsLocked(layer)
		if pix == nil {
			return nil
		}
		t.layerMips[layer] = buildTextureLevels(pix, t.width, t.height, t.data, t.noMipmaps)
	}
	return t.layerMips[layer]
}

// uploadLayerLevels returns the mip chain needed to upload a layer of t to a
// GPU without caching transient mip chains on t when software rendering has
// not requested them, so kept textures hold only their level-0 pixels in CPU
// memory.
func (t *Texture) uploadLayerLevels(layer int, cutout, fullSize bool) ([]*image.NRGBA, error) {
	t.cpuMu.RLock()
	defer t.cpuMu.RUnlock()
	pix := t.layerPixelsLocked(layer)
	if t.cpuReleased.Load() || pix == nil {
		return nil, ErrCPUReleased
	}
	if fullSize || t.noMipmaps {
		return []*image.NRGBA{{Pix: pix, Stride: t.width * 4, Rect: image.Rect(0, 0, t.width, t.height)}}, nil
	}
	if layer == 0 {
		if cutout && len(t.cutMips) > 0 {
			return t.cutMips, nil
		}
		if !cutout && len(t.mips) > 0 {
			return t.mips, nil
		}
	} else {
		if cutout && layer < len(t.layerCutMips) && len(t.layerCutMips[layer]) > 0 {
			return t.layerCutMips[layer], nil
		}
		if !cutout && layer < len(t.layerMips) && len(t.layerMips[layer]) > 0 {
			return t.layerMips[layer], nil
		}
	}
	levels := buildTextureLevels(pix, t.width, t.height, t.data, false)
	if cutout {
		levels = buildCutoutLevels(levels)
	}
	return levels, nil
}

// cutoutLevels is the chain cutout materials sample: the levels of levels(),
// with the alpha of each level below the first rank-matched to level 0's,
// so that the share of texels at or above any threshold stays about what
// it is at full size. A box average alone blends a strand's alpha with the
// transparent texels around it, so far off it falls under the threshold
// and the strand vanishes; sampled full size instead, it shimmers. Rank
// matching keeps the box average's shapes (it is a monotone remap of each
// level's alpha) and re-widens them to the coverage they had. It preserves
// coverage at every threshold at once, which fur needs: its layers cut one
// texture at a different threshold each, and EdgeOn raises the threshold
// as a surface turns. Colors keep their alpha-weighted average.
//
// The chain preserves how much shows, not exactly where: a thin strand far
// off is a somewhat wider, shorter one. Thresholds from one half up hold
// within a few percent; below it a coarse level shows a little more, never
// less, as its edge ramps cover more of the low range. It is for alpha
// that is tested, not blended; a level whose texels are wider than the
// shapes can only approximate the coverage (a 1×1 level is all or
// nothing: it shows when level 0 covers more than half); and the match is
// over the whole texture, not region by region. An opaque texture shares
// the ordinary chain, whose alpha it would leave as it is.
func (t *Texture) cutoutLevels() []*image.NRGBA {
	t.cpuMu.RLock()
	if cm := t.cutMips; len(cm) > 0 {
		t.cpuMu.RUnlock()
		return cm
	}
	t.cpuMu.RUnlock()

	t.cpuMu.Lock()
	defer t.cpuMu.Unlock()
	if len(t.cutMips) == 0 {
		if len(t.mips) == 0 {
			pix := t.layerPixelsLocked(0)
			if pix == nil {
				return nil
			}
			t.mips = buildTextureLevels(pix, t.width, t.height, t.data, t.noMipmaps)
		}
		t.cutMips = buildCutoutLevels(t.mips)
	}
	return t.cutMips
}

func (t *Texture) cutoutLevelsLayer(layer int) []*image.NRGBA {
	if t.layers <= 1 || layer <= 0 {
		return t.cutoutLevels()
	}
	layer = min(layer, t.layers-1)
	t.cpuMu.RLock()
	if layer < len(t.layerCutMips) && len(t.layerCutMips[layer]) > 0 {
		cm := t.layerCutMips[layer]
		t.cpuMu.RUnlock()
		return cm
	}
	t.cpuMu.RUnlock()

	t.cpuMu.Lock()
	defer t.cpuMu.Unlock()
	if len(t.layerMips) < t.layers {
		grown := make([][]*image.NRGBA, t.layers)
		copy(grown, t.layerMips)
		t.layerMips = grown
	}
	if len(t.layerCutMips) < t.layers {
		grown := make([][]*image.NRGBA, t.layers)
		copy(grown, t.layerCutMips)
		t.layerCutMips = grown
	}
	if len(t.layerCutMips[layer]) == 0 {
		if len(t.layerMips[layer]) == 0 {
			pix := t.layerPixelsLocked(layer)
			if pix == nil {
				return nil
			}
			t.layerMips[layer] = buildTextureLevels(pix, t.width, t.height, t.data, t.noMipmaps)
		}
		t.layerCutMips[layer] = buildCutoutLevels(t.layerMips[layer])
	}
	return t.layerCutMips[layer]
}

// rankMatchAlpha is a copy of level whose alpha, as a renderer samples it,
// is distributed as want, the bilinearAlphaShares of level 0: the sample
// at rank r among level's gets the alpha at rank r among level 0's.
// Samples are what a renderer sees, taken bilinearly at sixteen phases
// over every texel (bilinearAlphaShares), not the texels themselves: the
// taps average a coarse level's narrow shapes
// toward their surroundings, so the texels are matched to the wanted
// distribution read nearer its mean, spread past the target by about what
// the taps contract them, trying a few spreads and keeping the one whose
// samples come nearest the target between the extremes (the shares of
// exactly transparent and opaque samples differ anyway, as a coarse level
// has proportionally more edges). Texels rank by alpha, then by the alpha
// of their eight neighbors (clamped at the edges), so of two texels alike
// the one nearer a shape's middle ranks higher, and a level of few
// distinct values is not stuck with their few shares; texels alike in both
// take the midpoint of their group's ranks, and the smallest base alpha
// whose cumulative share exceeds the rank, so a tie falls toward showing.
// Colors are untouched.
func rankMatchAlpha(level *image.NRGBA, want [256]float64) *image.NRGBA {
	keys, hist := alphaRankKeys(level)
	mean := 0.0
	for b, share := range want {
		previous := 0.0
		if b > 0 {
			previous = want[b-1]
		}
		mean += float64(b) * (share - previous)
	}
	var best *image.NRGBA
	least := math.Inf(1)
	for _, spread := range []float64{1, .9, .8, .7, .6, .5, .4} {
		var target [256]float64
		for b := range target {
			at := max(0, min(255, mean+spread*(float64(b)-mean)))
			lo := int(at)
			target[b] = want[lo]
			if lo < 255 {
				target[b] += (want[lo+1] - want[lo]) * (at - float64(lo))
			}
		}
		target[255] = 1
		out := remapAlpha(level, keys, hist, target)
		got := bilinearAlphaShares(out)
		miss := 0.0
		for b := 1; b < 255; b++ {
			miss += math.Abs(got[b] - want[b])
		}
		if miss < least {
			best, least = out, miss
		}
	}
	return best
}

// bilinearAlphaShares is the cumulative distribution of an image's alpha
// as a renderer samples it: shares[b] is the share of samples with alpha
// at most b, among samples filtered bilinearly at sixteen phases over
// every texel, clamped at the edges.
func bilinearAlphaShares(img *image.NRGBA) (shares [256]float64) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	alpha := func(x, y int) float64 {
		return float64(img.Pix[max(0, min(h-1, y))*img.Stride+max(0, min(w-1, x))*4+3])
	}
	phases := [4]float64{0, .25, .5, .75}
	var hist [256]int
	for y := range h {
		for x := range w {
			a00, a10, a01, a11 := alpha(x, y), alpha(x+1, y), alpha(x, y+1), alpha(x+1, y+1)
			for _, fy := range phases {
				for _, fx := range phases {
					top, bottom := a00+(a10-a00)*fx, a01+(a11-a01)*fx
					hist[int(math.Round(top+(bottom-top)*fy))]++
				}
			}
		}
	}
	total := float64(w * h * len(phases) * len(phases))
	sum := 0
	for b := range shares {
		sum += hist[b]
		shares[b] = float64(sum) / total
	}
	return shares
}

// alphaRankKeys orders an image's texels for rankMatchAlpha: each texel's
// key is its alpha, then the sum of its eight neighbors' (0 to 2040), and
// hist counts the texels of each key.
func alphaRankKeys(img *image.NRGBA) (keys []int32, hist []int32) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	alpha := func(x, y int) int {
		return int(img.Pix[max(0, min(h-1, y))*img.Stride+max(0, min(w-1, x))*4+3])
	}
	const neighbors = 8*255 + 1
	keys = make([]int32, w*h)
	hist = make([]int32, 256*neighbors)
	for y := range h {
		for x := range w {
			around := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx != 0 || dy != 0 {
						around += alpha(x+dx, y+dy)
					}
				}
			}
			k := int32(alpha(x, y)*neighbors + around)
			keys[y*w+x] = k
			hist[k]++
		}
	}
	return keys, hist
}

// remapAlpha is a copy of img whose texels, ranked by keys, take the
// smallest alpha whose cumulative target share exceeds their rank, the
// midpoint of their key's group.
func remapAlpha(img *image.NRGBA, keys, hist []int32, target [256]float64) *image.NRGBA {
	remap := make([]uint8, len(hist))
	n := float64(len(keys))
	below, b := 0, 0
	for k, count := range hist {
		if count == 0 {
			continue
		}
		rank := float64(2*below+int(count)) / (2 * n)
		for b < 255 && target[b] <= rank {
			b++
		}
		remap[k] = uint8(b)
		below += int(count)
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := &image.NRGBA{Pix: make([]byte, len(img.Pix)), Stride: img.Stride, Rect: img.Rect}
	copy(out.Pix, img.Pix)
	for y := range h {
		for x := range w {
			out.Pix[y*img.Stride+x*4+3] = remap[keys[y*w+x]]
		}
	}
	return out
}

// sampleLinear samples linear-light color and alpha, 0 to 1, at uv: filtered
// bilinearly within a level, as sampleWrap is, but in linear light, and
// blended between the two levels nearest lod (zero is full size), as the
// GPU's trilinear filtering does. A cutout samples cutoutLevels.
func (t *Texture) sampleLinear(uv UV, repeat bool, lod float32, cutout bool) [4]float32 {
	return t.sampleLinearLayer(0, uv, repeat, lod, cutout)
}

func clampLOD(lod float32, count int) float32 {
	if !(lod > 0) || count <= 1 {
		return 0
	}
	hi := float32(count - 1)
	if lod > hi {
		return hi
	}
	return lod
}

// sanitizeTexCoord keeps a texture coordinate safe for texel indexing:
// non-finite values map to 0, clamped coordinates lie in [0, 1], and repeating
// coordinates large enough to risk int64 floor overflow wrap modulo 1 while
// preserving bit-exact addressing for ordinary coordinates.
func sanitizeTexCoord(u float64, repeat bool) float64 {
	if math.IsNaN(u) || math.IsInf(u, 0) {
		return 0
	}
	if repeat {
		if u < -1e9 || u > 1e9 {
			u -= math.Floor(u)
			if !(u >= 0 && u < 1) {
				return 0
			}
		}
		return u
	}
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	return u
}

func (t *Texture) sampleLinearLayer(layer int, uv UV, repeat bool, lod float32, cutout bool) [4]float32 {
	if len(t.hdr) > 0 {
		return sampleLightMapLevels(t.hdr, uv, lod)
	}
	levels := t.levelsLayer(layer)
	if cutout {
		levels = t.cutoutLevelsLayer(layer)
	}
	if len(levels) == 0 {
		return [4]float32{}
	}
	lod = clampLOD(lod, len(levels))
	l0 := int(lod)
	c := sampleLevelData(levels[l0], uv, repeat, t.data)
	if f := lod - float32(l0); f > 0 && l0+1 < len(levels) {
		d := sampleLevelData(levels[l0+1], uv, repeat, t.data)
		for i := range c {
			c[i] += (d[i] - c[i]) * f
		}
	}
	return c
}

// sampleFootprint samples the texels a pixel covers: those between uv and
// dx, dy, where the coordinates fall a pixel right and down. A pixel seen
// square-on takes one trilinear sample, as textureLOD chooses; one seen at a
// slant covers a long, thin run of texels, and takes up to aniso samples
// spread along it, at the mip level for its width, as GPUs filter
// anisotropically.
func (t *Texture) sampleFootprint(uv, dx, dy UV, repeat bool, aniso int) [4]float32 {
	return t.sampleFootprintLayer(0, uv, dx, dy, repeat, aniso)
}

func (t *Texture) sampleFootprintLayer(layer int, uv, dx, dy UV, repeat bool, aniso int) [4]float32 {
	w, h := float64(t.width), float64(t.height)
	ax, ay := float64(dx.U-uv.U), float64(dx.V-uv.V)
	bx, by := float64(dy.U-uv.U), float64(dy.V-uv.V)
	lx, ly := math.Hypot(ax*w, ay*h), math.Hypot(bx*w, by*h)
	major, minor, mu, mv := lx, ly, ax, ay
	if ly > lx {
		major, minor, mu, mv = ly, lx, bx, by
	}
	n := 1
	if aniso > 1 && major > 1 && !math.IsInf(major, 0) {
		n = aniso
		if minor > 0 {
			if ratio := major / minor; ratio < float64(aniso) {
				n = max(1, int(math.Ceil(ratio)))
			}
		}
	}
	lod := float32(0)
	if step := major / float64(n); step > 1 {
		lod = float32(math.Log2(step))
	}
	if n == 1 {
		return t.sampleLinearLayer(layer, uv, repeat, lod, false)
	}
	var sum [4]float32
	for i := range n {
		f := (float64(i)+.5)/float64(n) - .5
		c := t.sampleLinearLayer(layer, UV{uv.U + float32(mu*f), uv.V + float32(mv*f)}, repeat, lod, false)
		for k := range sum {
			sum[k] += c[k]
		}
	}
	for k := range sum {
		sum[k] /= float32(n)
	}
	return sum
}

// sampleLevel filters one level bilinearly in linear light.
func sampleLevel(img *image.NRGBA, uv UV, repeat bool) [4]float32 {
	return sampleLevelData(img, uv, repeat, false)
}
func sampleLevelData(img *image.NRGBA, uv UV, repeat, data bool) [4]float32 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	u := sanitizeTexCoord(float64(uv.U), repeat)
	v := sanitizeTexCoord(float64(uv.V), repeat)
	x := u*float64(w) - .5
	y := v*float64(h) - .5
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	fx, fy := float32(x-float64(x0)), float32(y-float64(y0))
	x1, y1 := x0+1, y0+1
	if repeat {
		x0, x1 = wrapTexel(x0, w), wrapTexel(x1, w)
		y0, y1 = wrapTexel(y0, h), wrapTexel(y1, h)
	} else {
		x0, x1 = max(0, min(w-1, x0)), max(0, min(w-1, x1))
		y0, y1 = max(0, min(h-1, y0)), max(0, min(h-1, y1))
	}
	x0, x1, y0, y1 = x0*4, x1*4, y0*img.Stride, y1*img.Stride
	weights := [4]float32{(1 - fx) * (1 - fy), fx * (1 - fy), (1 - fx) * fy, fx * fy}
	decode := &srgbDecode
	if data {
		decode = &dataDecode
	}
	var c [4]float32
	// Explicit taps preserve top-left, top-right, bottom-left, bottom-right
	// accumulation while eliminating both fixed-size inner loops.
	{
		px := img.Pix[y0+x0 : y0+x0+4]
		weight := weights[0]
		c[0] += weight * decode[px[0]]
		c[1] += weight * decode[px[1]]
		c[2] += weight * decode[px[2]]
		c[3] += weight * float32(px[3]) / 255
	}
	{
		px := img.Pix[y0+x1 : y0+x1+4]
		weight := weights[1]
		c[0] += weight * decode[px[0]]
		c[1] += weight * decode[px[1]]
		c[2] += weight * decode[px[2]]
		c[3] += weight * float32(px[3]) / 255
	}
	{
		px := img.Pix[y1+x0 : y1+x0+4]
		weight := weights[2]
		c[0] += weight * decode[px[0]]
		c[1] += weight * decode[px[1]]
		c[2] += weight * decode[px[2]]
		c[3] += weight * float32(px[3]) / 255
	}
	{
		px := img.Pix[y1+x1 : y1+x1+4]
		weight := weights[3]
		c[0] += weight * decode[px[0]]
		c[1] += weight * decode[px[1]]
		c[2] += weight * decode[px[2]]
		c[3] += weight * float32(px[3]) / 255
	}

	return c
}

// dataDecode shares the exact float32 division used by linear-data sampling.
// Like srgbDecode, this is one process-wide table, not per-texture storage.
var dataDecode = func() (t [256]float32) {
	for i := range t {
		t[i] = float32(i) / 255
	}
	return
}()

func wrapTexel(i, n int) int {
	i %= n
	if i < 0 {
		i += n
	}
	return i
}

// straightAlpha turns what Color.RGBA returns, 16-bit channels premultiplied
// by alpha, into 8-bit straight alpha, exactly as color.NRGBAModel does.
func straightAlpha(r, g, b, a uint32) color.NRGBA {
	switch a {
	case 0xffff:
		return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xff}
	case 0:
		return color.NRGBA{}
	}
	r, g, b = r*0xffff/a, g*0xffff/a, b*0xffff/a
	return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

func copyImagePixels(dst []byte, w, h int, src image.Image, forceOpaqueAlpha bool) error {
	b := src.Bounds()
	var pixels []byte
	var stride, offset int
	switch img := src.(type) {
	case *image.NRGBA:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
		pixels, stride, offset = img.Pix, img.Stride, img.PixOffset(b.Min.X, b.Min.Y)
	case *image.RGBA:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
		if img.Opaque() {
			pixels, stride, offset = img.Pix, img.Stride, img.PixOffset(b.Min.X, b.Min.Y)
		}
	}
	if pixels != nil {
		for y := 0; y < h; y++ {
			copy(dst[y*w*4:(y+1)*w*4], pixels[offset+y*stride:offset+y*stride+w*4])
		}
		if forceOpaqueAlpha {
			for i := 3; i < len(dst); i += 4 {
				dst[i] = 255
			}
		}
		return nil
	}
	var at func(x, y int) (r, g, b, a uint32)
	switch img := src.(type) {
	case *image.YCbCr:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
		at = func(x, y int) (r, g, b, a uint32) { return img.YCbCrAt(x, y).RGBA() }
	case *image.NYCbCrA:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
		at = func(x, y int) (r, g, b, a uint32) { return img.NYCbCrAAt(x, y).RGBA() }
	case *image.RGBA:
		at = func(x, y int) (r, g, b, a uint32) { return img.RGBAAt(x, y).RGBA() }
	case *image.Gray:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
		at = func(x, y int) (r, g, b, a uint32) { return img.GrayAt(x, y).RGBA() }
	default:
		if reflect.ValueOf(src).Kind() == reflect.Ptr && reflect.ValueOf(src).IsNil() {
			return fmt.Errorf("nt3d: nil texture image")
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c color.NRGBA
			if at != nil {
				c = straightAlpha(at(b.Min.X+x, b.Min.Y+y))
			} else {
				c = color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			}
			if forceOpaqueAlpha {
				c.A = 255
			}
			i := (y*w + x) * 4
			dst[i], dst[i+1], dst[i+2], dst[i+3] = c.R, c.G, c.B, c.A
		}
	}
	return nil
}

// NewTexture snapshots src, including images with nonzero bounds, of at most
// MaxTextureSide pixels per side. Channels are sRGB-encoded, as images are; textures
// are filtered in linear light, and mipmapped, so surfaces seen far off or
// at a slant average their texels rather than shimmer. Alpha is kept for
// Cutout and Transparent materials; others draw every texel opaque. Cutouts
// sample mipmaps of their own, whose alpha keeps their coverage.
func NewTexture(src image.Image) (*Texture, error) {
	return NewTextureWithOptions(src, TextureOptions{})
}

// NewTextureWithOptions snapshots src with the mipmap and CPU-retention options
// in opts; see NewTexture and TextureOptions.
func NewTextureWithOptions(src image.Image, opts TextureOptions) (*Texture, error) {
	if opts.NoMipmaps && opts.GPUMipmaps {
		return nil, fmt.Errorf("nt3d: TextureOptions cannot set both NoMipmaps and GPUMipmaps")
	}
	if src == nil || (reflect.ValueOf(src).Kind() == reflect.Ptr && reflect.ValueOf(src).IsNil()) {
		return nil, fmt.Errorf("nt3d: nil texture image")
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > MaxTextureSide || h > MaxTextureSide {
		return nil, fmt.Errorf("nt3d: texture dimensions must be 1..%d", MaxTextureSide)
	}
	t := &Texture{
		width:      w,
		height:     h,
		pixels:     make([]byte, w*h*4),
		noMipmaps:  opts.NoMipmaps,
		gpuMipmaps: opts.GPUMipmaps,
	}
	if opts.KeepCPU {
		t.keepCPU.Store(true)
	}
	if err := copyImagePixels(t.pixels, w, h, src, false); err != nil {
		return nil, err
	}
	return t, nil
}

// NewTextureArray snapshots layers as a 2D texture array with per-layer
// mipmaps configured by opts, so a merged mesh carrying Geometry.Layer can
// tile many surfaces in a single draw batch without atlas bleeding. Every
// layer must have identical dimensions in 1..MaxTextureSide; otherwise an
// error naming the first differing layer index is returned.
func NewTextureArray(layers []image.Image, opts TextureOptions) (*Texture, error) {
	if opts.NoMipmaps && opts.GPUMipmaps {
		return nil, fmt.Errorf("nt3d: TextureOptions cannot set both NoMipmaps and GPUMipmaps")
	}
	if len(layers) == 0 {
		return nil, fmt.Errorf("nt3d: empty texture layer slice")
	}
	if len(layers) > maxTextureLayers {
		return nil, fmt.Errorf("nt3d: texture layer count %d exceeds %d", len(layers), maxTextureLayers)
	}
	first := layers[0]
	if first == nil || (reflect.ValueOf(first).Kind() == reflect.Ptr && reflect.ValueOf(first).IsNil()) {
		return nil, fmt.Errorf("nt3d: nil texture image at layer 0")
	}
	b0 := first.Bounds()
	w, h := b0.Dx(), b0.Dy()
	if w <= 0 || h <= 0 || w > MaxTextureSide || h > MaxTextureSide {
		return nil, fmt.Errorf("nt3d: texture dimensions must be 1..%d", MaxTextureSide)
	}
	for i := 1; i < len(layers); i++ {
		img := layers[i]
		if img == nil || (reflect.ValueOf(img).Kind() == reflect.Ptr && reflect.ValueOf(img).IsNil()) {
			return nil, fmt.Errorf("nt3d: nil texture image at layer %d", i)
		}
		bi := img.Bounds()
		if bi.Dx() != w || bi.Dy() != h {
			return nil, fmt.Errorf("nt3d: texture layer %d size %dx%d does not match layer 0 size %dx%d", i, bi.Dx(), bi.Dy(), w, h)
		}
	}
	strideBytes := int64(w) * int64(h) * 4
	totalBytes := strideBytes * int64(len(layers))
	if totalBytes > math.MaxInt32 {
		return nil, fmt.Errorf("nt3d: texture array byte size exceeds limit")
	}
	t := &Texture{
		layers:     len(layers),
		width:      w,
		height:     h,
		pixels:     make([]byte, int(totalBytes)),
		noMipmaps:  opts.NoMipmaps,
		gpuMipmaps: opts.GPUMipmaps,
	}
	if opts.KeepCPU {
		t.keepCPU.Store(true)
	}
	layerBytes := w * h * 4
	for i, src := range layers {
		if err := copyImagePixels(t.pixels[i*layerBytes:(i+1)*layerBytes], w, h, src, false); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// Update overwrites a single-layer texture's CPU pixels in place from src
// (which must have the same Bounds dimensions as t) without allocating a new
// pixel buffer, and marks t for in-place GPU Queue.WriteTexture re-upload on
// the next Encode or Upload without reallocating GPU textures or material bind
// groups. Multi-layer textures must use UpdateLayer.
//
// Cost: copying width*height*4 bytes into t's existing slice (0 heap
// allocations for *image.NRGBA or opaque *image.RGBA), plus Queue.WriteTexture
// on the next frame (level 0 alone when NoMipmaps or Material.FullSize is set,
// GPU downsample passes when GPUMipmaps is set, or transient CPU mip generation
// otherwise). Call Update between frames rather than while a Frame referencing
// t is being rendered in software. Procedural shader textures, external
// textures, HDR lightmaps, and CPU-released textures cannot be updated in place.
func (t *Texture) Update(src image.Image) error {
	if t == nil {
		return fmt.Errorf("nt3d: nil texture")
	}
	if t.Layers() > 1 {
		return fmt.Errorf("nt3d: texture has %d layers; use UpdateLayer", t.Layers())
	}
	return t.UpdateLayer(0, src)
}

// UpdateLayer overwrites layer i of t in place from src (which must have the
// same Bounds dimensions as t) without rebuilding the other layers or
// reallocating GPU textures and material bind groups.
func (t *Texture) UpdateLayer(i int, src image.Image) error {
	if t == nil {
		return fmt.Errorf("nt3d: nil texture")
	}
	if t.hdrSource || t.shader != "" || t.external.Load() != nil {
		return fmt.Errorf("nt3d: Update requires an image texture, not a procedural, external, or HDR texture")
	}
	nLayers := t.Layers()
	if i < 0 || i >= nLayers {
		return fmt.Errorf("nt3d: texture layer %d out of range for %d layers", i, nLayers)
	}
	if src == nil {
		return fmt.Errorf("nt3d: nil texture image")
	}
	switch img := src.(type) {
	case *image.NRGBA:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
	case *image.RGBA:
		if img == nil {
			return fmt.Errorf("nt3d: nil texture image")
		}
	default:
		if reflect.ValueOf(src).Kind() == reflect.Ptr && reflect.ValueOf(src).IsNil() {
			return fmt.Errorf("nt3d: nil texture image")
		}
	}
	b := src.Bounds()
	if b.Dx() != t.width || b.Dy() != t.height {
		return fmt.Errorf("nt3d: texture Update size %dx%d does not match %dx%d", b.Dx(), b.Dy(), t.width, t.height)
	}
	t.cpuMu.Lock()
	defer t.cpuMu.Unlock()
	layerBytes := t.width * t.height * 4
	if t.cpuReleased.Load() || len(t.pixels) != nLayers*layerBytes {
		return ErrCPUReleased
	}
	if err := copyImagePixels(t.pixels[i*layerBytes:(i+1)*layerBytes], t.width, t.height, src, t.data); err != nil {
		return err
	}
	if i == 0 {
		t.mips = nil
		t.cutMips = nil
	} else {
		if i < len(t.layerMips) {
			t.layerMips[i] = nil
		}
		if i < len(t.layerCutMips) {
			t.layerCutMips[i] = nil
		}
	}
	rev := t.revision.Add(1)
	if nLayers > 1 {
		if len(t.layerRev) < nLayers {
			grown := make([]uint64, nLayers)
			copy(grown, t.layerRev)
			t.layerRev = grown
		}
		t.layerRev[i] = rev
	}
	return nil
}

// HasCPU reports whether t currently holds its CPU pixel copy (false for nil
// textures or after a GPUSession with SetReleaseCPU(true) has released it).
func (t *Texture) HasCPU() bool {
	if t == nil || t.cpuReleased.Load() {
		return false
	}
	t.cpuMu.RLock()
	ok := (t.width > 0 && t.height > 0 && len(t.pixels) == t.Layers()*t.width*t.height*4) || len(t.hdr) > 0
	t.cpuMu.RUnlock()
	return ok
}

func (t *Texture) hasCPUPixels() bool {
	if t == nil || t.cpuReleased.Load() {
		return false
	}
	t.cpuMu.RLock()
	ok := t.width > 0 && t.height > 0 && len(t.pixels) == t.Layers()*t.width*t.height*4
	t.cpuMu.RUnlock()
	return ok
}

func (t *Texture) snapshotLayerRev() []uint64 {
	t.cpuMu.RLock()
	defer t.cpuMu.RUnlock()
	if len(t.layerRev) == 0 {
		return nil
	}
	out := make([]uint64, len(t.layerRev))
	copy(out, t.layerRev)
	return out
}

func (t *Texture) extraLayerMipBytesLocked() int64 {
	var bytes int64
	for l, lm := range t.layerMips {
		if l == 0 {
			continue
		}
		for i := 1; i < len(lm); i++ {
			bytes += int64(len(lm[i].Pix))
		}
	}
	for l, cm := range t.layerCutMips {
		if l == 0 || len(cm) <= 1 {
			continue
		}
		var lm []*image.NRGBA
		if l < len(t.layerMips) {
			lm = t.layerMips[l]
		}
		if len(lm) == 0 || &cm[0] != &lm[0] {
			for i := 1; i < len(cm); i++ {
				bytes += int64(len(cm[i].Pix))
			}
		}
	}
	return bytes
}

func (t *Texture) valid() bool {
	return t.hasCPUPixels() || (t != nil && t.width > 0 && t.height > 0 && !t.hdrSource && t.cpuReleased.Load())
}
func textured(g Geometry) bool { return g.Material != nil && g.Material.Texture != nil }

// sample uses the same texel-center convention as a bilinear clamp-to-edge
// sampler, filtering straight alpha as the GPU does.
func (t *Texture) sample(uv UV) color.NRGBA { return t.sampleWrap(uv, false) }

// sampleWrap samples clamped, or repeating, as the GPU's sampleMap does:
// wrapping the four texels it blends, so tiles meet without a seam.
func (t *Texture) sampleWrap(uv UV, repeat bool) color.NRGBA {
	t.cpuMu.RLock()
	defer t.cpuMu.RUnlock()
	if len(t.pixels) < t.width*t.height*4 {
		return color.NRGBA{}
	}
	return sampleWrapPixels(t.pixels, t.width, t.height, uv, repeat)
}

func sampleWrapPixels(pixels []byte, width, height int, uv UV, repeat bool) color.NRGBA {
	u := sanitizeTexCoord(float64(uv.U), repeat)
	v := sanitizeTexCoord(float64(uv.V), repeat)
	x := u*float64(width) - .5
	y := v*float64(height) - .5
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	fx, fy := x-float64(x0), y-float64(y0)
	at := func(i, n int) int {
		if repeat {
			return ((i % n) + n) % n
		}
		return max(0, min(n-1, i))
	}
	pixel := func(x, y, c int) float64 {
		return float64(pixels[(at(y, height)*width+at(x, width))*4+c])
	}
	var c [4]uint8
	for i := range c {
		c[i] = uint8((pixel(x0, y0, i)*(1-fx)+pixel(x0+1, y0, i)*fx)*(1-fy) + (pixel(x0, y0+1, i)*(1-fx)+pixel(x0+1, y0+1, i)*fx)*fy + .5)
	}
	return color.NRGBA{c[0], c[1], c[2], c[3]}
}

// Bounds returns the snapshot dimensions with a zero origin.
func (t *Texture) Bounds() image.Rectangle {
	if t == nil {
		return image.Rectangle{}
	}
	return image.Rect(0, 0, t.width, t.height)
}

// ColorModel implements image.Image without exposing mutable storage.
func (t *Texture) ColorModel() color.Model { return color.RGBAModel }

// At implements image.Image. Pixels outside Bounds are transparent black.
func (t *Texture) At(x, y int) color.Color {
	return color.RGBAModel.Convert(t.NRGBAAt(x, y))
}

// NRGBAAt returns the unpremultiplied straight-alpha texel at (x, y), or
// transparent black when t is nil, CPU-released, or (x, y) lies outside Bounds.
func (t *Texture) NRGBAAt(x, y int) color.NRGBA {
	if t == nil || x < 0 || y < 0 || x >= t.width || y >= t.height || t.cpuReleased.Load() {
		return color.NRGBA{}
	}
	t.cpuMu.RLock()
	defer t.cpuMu.RUnlock()
	if len(t.pixels) < t.width*t.height*4 {
		return color.NRGBA{}
	}
	i := (y*t.width + x) * 4
	return color.NRGBA{t.pixels[i], t.pixels[i+1], t.pixels[i+2], t.pixels[i+3]}
}

// Sample performs bilinear straight-alpha sampling at uv, clamping to [0, 1]
// or wrapping across tile edges when repeat is true, matching GPU sampling.
// Nil, CPU-released, and non-finite coordinates return transparent black.
func (t *Texture) Sample(uv UV, repeat bool) color.NRGBA {
	if t == nil || !validFloat(uv.U, uv.V) || t.cpuReleased.Load() {
		return color.NRGBA{}
	}
	return t.sampleWrap(uv, repeat)
}

// NewShaderTexture creates an immutable procedural texture. source must define
// fn nt3dTexture(uv: vec2<f32>) -> vec4<f32>, returning straight RGBA in [0,1];
// alpha matters only to Cutout materials.
// UV (0,0) is the top-left. nt3dTextureParams is a zero-valued vec4<f32> uniform. WGSL is compiled lazily
// by the GPU renderer; compilation errors are returned by Render.
// fallback is required: it sets the target dimensions and supplies pixels for
// software rendering and image.Image access. GPU rendering never uploads these
// pixels: it generates and samples the texture on the same device.
func NewShaderTexture(source string, fallback image.Image) (*Texture, error) {
	return NewShaderTextureWithParameters(source, [4]float32{}, fallback)
}

// NewShaderTextureWithParameters snapshots a procedural texture and its parameters.
// WGSL can read nt3dTextureParams (vec4<f32>, group 0 binding 0). Parameters must
// be finite. Supply fallback pixels evaluated with the same parameters for software
// rendering. Create a new texture and use Scene.SetNodeTexture to advance animation;
// previous textures and frames remain immutable. Unchanged source and dimensions
// allow the renderer to reuse GPU resources across successive snapshots.
func NewShaderTextureWithParameters(source string, parameters [4]float32, fallback image.Image) (*Texture, error) {
	for _, v := range parameters {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, fmt.Errorf("nt3d: non-finite texture parameter")
		}
	}
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("nt3d: empty texture shader")
	}
	t, err := NewTexture(fallback)
	if err != nil {
		return nil, err
	}
	t.shader = source
	t.parameters = parameters
	return t, nil
}
