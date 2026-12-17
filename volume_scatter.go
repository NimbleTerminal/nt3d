// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"math"
	"runtime"
	"sync"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// VolumeScattering lights a composited volume from within, as light lights
// a cloud, smoke or fog: a directional light, the sun, reaches each place
// through what of the volume lies between, so that the volume shades itself,
// is bright along the rim the light comes through, and glows where it is
// looked through toward the light. The sky's light comes from above and the
// ground's from below, and each is shaded the same way. What each sample scatters toward the eye is its color
// in the transfer function times the light that reaches it; the function's
// opacity, over OpacityLength, is how dense it is.
//
// Light that scatters more than once, which is most of what leaves a thick
// cloud, is approximated by a few terms that each reach deeper than the one
// before and favor a direction less. The light is worked out once for a
// direction and a transfer function, on the CPU, on a grid of at most
// MaxVolumeLightCells a side, and both renderers read it: turning the camera
// costs nothing more, and moving the light a few milliseconds.
//
// The whole volume shades itself, whatever Clip leaves of it. Other geometry
// neither shades it nor is shaded by it. VolumeMIP is not lit, and a volume
// from a VolumeSource cannot be: its light would need every sample. The zero
// value is no scattering, and costs nothing.
type VolumeScattering struct {
	// Direction points toward the light, in the scene's space, so that the
	// light stays put as the volume turns. It is needed where Intensity is
	// not zero.
	Direction nt3dmath.Vec3
	// Color is the light's, and Intensity its strength, as a Light's are: a
	// white sample in full light, scattering evenly, is as bright as
	// Intensity. A zero Color means white.
	Color     color.RGBA
	Intensity float32
	// Sky is the color of the light from above (+Z of the scene), from all
	// over it alike, and SkyIntensity its strength; Ground and
	// GroundIntensity are those of the light from below. A zero color means
	// white.
	Sky, Ground                   color.RGBA
	SkyIntensity, GroundIntensity float32
	// Forward is how strongly light goes on in the direction it came, 0 to
	// .95: 0 scatters it evenly, and a water cloud's .8 or so makes the rim
	// between the eye and the sun blaze.
	Forward float32
}

// MaxVolumeLightCells is the most cells along a side of the grid on which a
// volume's scattered light is worked out.
const MaxVolumeLightCells = 96

func (s *VolumeScattering) on() bool {
	return s.Intensity > 0 || s.SkyIntensity > 0 || s.GroundIntensity > 0
}

func (s *VolumeScattering) validate() error {
	if !finiteVec(s.Direction) || !validFloat(s.Intensity, s.SkyIntensity, s.GroundIntensity, s.Forward) || s.Intensity < 0 || s.SkyIntensity < 0 || s.GroundIntensity < 0 || s.Forward < 0 || s.Forward > .95 {
		return fmt.Errorf("%w: scattering must be finite, its intensities not negative and Forward 0..0.95", ErrVolume)
	}
	if d := s.Direction; s.Intensity > 0 && !(d.Dot(d) > 1e-12) {
		return fmt.Errorf("%w: scattering needs the Direction of its light", ErrVolume)
	}
	return nil
}

// scatterOrders is how many terms approximate light scattered over and over.
// Each has scatterGain of the last one's strength, is shaded by scatterReach
// of its depth, and favors its direction by scatterSpread of it.
const (
	scatterOrders = 4
	scatterGain   = .55
	scatterReach  = .3
	scatterSpread = .5
	// skyReach is how much of the depth over a place shades the sky's light,
	// and of that under it the ground's: what is scattered on the way comes
	// through too.
	skyReach = .2
)

// scatterPhase is how much of the light a place sends toward the eye, next
// to what it would scattering evenly, when the eye looks along a direction
// whose cosine with the direction to the light is cos: a forward lobe, with
// a little sent back.
func scatterPhase(g, cos float32) float32 {
	lobe := func(g, cos float64) float64 {
		return (1 - g*g) / math.Pow(1+g*g-2*g*cos, 1.5)
	}
	return float32(.82*lobe(float64(g), float64(cos)) + .18*lobe(-.35*float64(g), float64(cos)))
}

// skyTilt is how far from the vertical, as a cosine, the sky's light is
// followed besides straight down: four ways around.
const skyTilt = .55

// volumeLight is the light in each cell of a grid over a volume: the optical
// depth toward the sun, as the half floats a GPU holds, and what does not
// change as the sun moves. The software renderer reads the same numbers,
// through depth, which it fills when it first needs it.
type volumeLight struct {
	id    uint64
	dims  [3]int
	sun   []byte
	air   *volumeAir
	once  sync.Once
	depth []float32
}

// volumeAir is the rest of it: how much of the sky's light and the ground's
// gets to each cell, and how far it is from anything that shows (clearAir),
// four half floats to a cell with one to spare.
type volumeAir struct {
	id    uint64
	cells []byte
	once  sync.Once
	value []float32
}

// read readies the light for at.
func (l *volumeLight) read() {
	l.once.Do(func() { l.depth = halfValues(l.sun) })
	l.air.once.Do(func() { l.air.value = halfValues(l.air.cells) })
}

func halfValues(b []byte) []float32 {
	out := make([]float32, len(b)/2)
	for i := range out {
		out[i] = float16value(uint16(b[2*i]) | uint16(b[2*i+1])<<8)
	}
	return out
}

func putHalf(b []byte, x float32) {
	var h uint16
	if x >= 6.2e-5 && x < 65000 {
		// float16bits for what is nearly every cell: the exponent moved
		// over, and the fraction rounded to even.
		bits := math.Float32bits(x)
		h = uint16((bits - 112<<23 + 0xfff + bits>>13&1) >> 13)
	} else {
		h = float16bits(x)
	}
	_ = b[1]
	b[0], b[1] = byte(h), byte(h>>8)
}

// volumeLightKey is what a volume's light depends on besides its samples:
// the extinction of each entry of the transfer table, the mapping to it, and
// the two directions, in local coordinates.
type volumeLightKey struct {
	opacity   [volumeLUTSize]float32
	lo, scale float32
	length    float32
	sun, up   nt3dmath.Vec3
}

// volumeLights keeps the lights a volume was last drawn with, the latest
// first, and the densities they came from.
type volumeLights struct {
	mu      sync.Mutex
	density []float32
	clear   []uint16 // clearAir of the density.
	dims    [3]int
	of      volumeLightKey // Of the density: its directions are not set.
	// air is the density's with up at airUp: the sun moves without it.
	air    *volumeAir
	airUp  nt3dmath.Vec3
	keys   []volumeLightKey
	lights []*volumeLight
}

// keptVolumeLights is how many lights a volume keeps: enough for a few views
// or nodes that light it differently.
const keptVolumeLights = 4

// light is the volume's light for a key, worked out if it is not kept, and
// with rests if nothing waits for it: see parallelRows.
func (v *Volume) light(key volumeLightKey, rest bool) *volumeLight {
	c := &v.lights
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.keys {
		if c.keys[i] == key {
			k, l := c.keys[i], c.lights[i]
			copy(c.keys[1:i+1], c.keys[:i])
			copy(c.lights[1:i+1], c.lights[:i])
			c.keys[0], c.lights[0] = k, l
			return l
		}
	}
	of := key
	of.sun, of.up = nt3dmath.Vec3{}, nt3dmath.Vec3{}
	if c.density == nil || c.of != of {
		c.density, c.clear, c.dims = v.lightDensity(&key, rest)
		c.of, c.air = of, nil
	}
	if c.air == nil || c.airUp != key.up {
		c.air, c.airUp = v.lightAir(c.density, c.clear, c.dims, key.up, rest), key.up
	}
	l := &volumeLight{id: nextRevision.Add(1), dims: c.dims, sun: make([]byte, 2*len(c.density)), air: c.air}
	if key.sun != (nt3dmath.Vec3{}) {
		for at, d := range v.lightDepth(c.density, c.dims, key.sun) {
			putHalf(l.sun[2*at:], min(d, 60000))
		}
	}
	if len(c.keys) == keptVolumeLights {
		c.keys, c.lights = c.keys[:keptVolumeLights-1], c.lights[:keptVolumeLights-1]
	}
	c.keys = append([]volumeLightKey{key}, c.keys...)
	c.lights = append([]*volumeLight{l}, c.lights...)
	return l
}

// lightDensity is the volume's extinction over a local unit, averaged over
// the samples in each cell of the light's grid, and how far each cell is from
// any that shows.
func (v *Volume) lightDensity(key *volumeLightKey, rest bool) ([]float32, []uint16, [3]int) {
	var dims [3]int
	most := max(v.size[0], v.size[1], v.size[2])
	for k := range dims {
		dims[k] = v.size[k]
		if most > MaxVolumeLightCells {
			dims[k] = max(1, (v.size[k]*MaxVolumeLightCells+most-1)/most)
		}
	}
	// What each entry of the table absorbs: opacity a over a length is an
	// extinction of -ln(1-a) of it, and opaque is merely very dense.
	var extinction [volumeLUTSize]float32
	for i, a := range key.opacity {
		extinction[i] = float32(-math.Log(1-min(float64(a), .9999))) / key.length
	}
	mapped := volumeCaster{mode: VolumeComposite, lo: key.lo, scale: key.scale, opacity: key.opacity}
	lut := newBrickLUT(&mapped)
	shows := make([]bool, dims[0]*dims[1]*dims[2])
	of := func(s float32) float32 {
		i, f := mapped.mapped(s)
		return extinction[i] + (extinction[i+1]-extinction[i])*f
	}
	out := make([]float32, dims[0]*dims[1]*dims[2])
	var table []float32
	if v.format == VolumeUint8 {
		table = make([]float32, 256)
		for i := range table {
			table[i] = of(float32(i))
		}
	}
	// The cells partition the samples: a cell's run from its share of the
	// side to the next one's.
	parallelRows(dims[2], rest, func(z int) {
		k0, k1 := z*v.size[2]/dims[2], (z+1)*v.size[2]/dims[2]
		for y := range dims[1] {
			j0, j1 := y*v.size[1]/dims[1], (y+1)*v.size[1]/dims[1]
			for x := range dims[0] {
				i0, i1 := x*v.size[0]/dims[0], (x+1)*v.size[0]/dims[0]
				sum := float32(0)
				for k := k0; k < k1; k++ {
					for j := j0; j < j1; j++ {
						row := v.size[0] * (j + v.size[1]*k)
						for i := row + i0; i < row+i1; i++ {
							switch v.format {
							case VolumeUint8:
								sum += table[v.u8[i]]
							case VolumeInt16:
								sum += of(float32(v.i16[i]))
							case VolumeUint16:
								sum += of(float32(v.u16[i]))
							default:
								sum += of(v.f32[i])
							}
						}
					}
				}
				at := x + dims[0]*(y+dims[1]*z)
				out[at] = sum / float32((k1-k0)*(j1-j0)*(i1-i0))
				// Places between this cell's samples and the next ones' show
				// what lies between them, which a transfer function may make
				// something of where both are clear.
				shows[at] = sum > 0 || lut.shows(v.sampleSpan([3]int{i0 - 1, j0 - 1, k0 - 1}, [3]int{i1 + 1, j1 + 1, k1 + 1}))
			}
		}
	})
	return out, clearAir(shows, dims), dims
}

// sampleSpan is the smallest and largest of the samples from lo up to, not
// including, hi, of those that the grid has.
func (v *Volume) sampleSpan(lo, hi [3]int) (least, most float32) {
	for k := range 3 {
		lo[k], hi[k] = max(lo[k], 0), min(hi[k], v.size[k])
	}
	least, most = float32(math.Inf(1)), float32(math.Inf(-1))
	for k := lo[2]; k < hi[2]; k++ {
		for j := lo[1]; j < hi[1]; j++ {
			row := v.size[0] * (j + v.size[1]*k)
			var a, b float32
			switch v.format {
			case VolumeUint8:
				a, b = sampleRange(v.u8[row+lo[0] : row+hi[0]])
			case VolumeInt16:
				a, b = sampleRange(v.i16[row+lo[0] : row+hi[0]])
			case VolumeUint16:
				a, b = sampleRange(v.u16[row+lo[0] : row+hi[0]])
			default:
				a, b = sampleRange(v.f32[row+lo[0] : row+hi[0]])
			}
			least, most = min(least, a), max(most, b)
		}
	}
	return least, most
}

// clearAir is how many cells, along the axis it goes fastest, a ray may go
// on from anywhere in each cell and meet nothing that shows, as half floats:
// two less than the cell's distance from one that does, and so right for a
// place mixed from the cells about it, which are at most one farther off. A
// ray leaps that far instead of taking its steps through nothing.
func clearAir(shows []bool, dims [3]int) []uint16 {
	const far = 255
	d := make([]uint8, len(shows))
	for i, s := range shows {
		if !s {
			d[i] = far
		}
	}
	// The distance counted as a king moves, in three dimensions: along each
	// axis in turn would not be right for it, so each cell takes the least
	// of the neighbors already settled, one way through the grid and back.
	row, slab := dims[0], dims[0]*dims[1]
	settle := func(x, y, z, dir int) {
		at := x + row*y + slab*z
		best := d[at]
		if best == 0 {
			return
		}
		for k := -1; k <= 0; k++ {
			for j := -1; j <= 1; j++ {
				for i := -1; i <= 1; i++ {
					if k == 0 && (j > 0 || j == 0 && i >= 0) {
						break
					}
					a, b, c := x+dir*i, y+dir*j, z+dir*k
					if a < 0 || b < 0 || c < 0 || a >= dims[0] || b >= dims[1] || c >= dims[2] {
						continue
					}
					if n := d[a+row*b+slab*c]; n < far {
						best = min(best, n+1)
					}
				}
			}
		}
		d[at] = best
	}
	for z := range dims[2] {
		for y := range dims[1] {
			for x := range dims[0] {
				settle(x, y, z, 1)
			}
		}
	}
	for z := dims[2] - 1; z >= 0; z-- {
		for y := dims[1] - 1; y >= 0; y-- {
			for x := dims[0] - 1; x >= 0; x-- {
				settle(x, y, z, -1)
			}
		}
	}
	out := make([]uint16, len(d))
	for i, n := range d {
		out[i] = float16bits(float32(max(int(n)-2, 0)))
	}
	return out
}

// lightAir is what of a volume's light the sun has no part in. The share of
// the light from above, and of that from below, that reaches a cell is the
// mean of what gets through straight down and from four ways around, and
// the same upward. One way alone would leave the shade in streaks along it.
func (v *Volume) lightAir(density []float32, clear []uint16, dims [3]int, up nt3dmath.Vec3, rest bool) *volumeAir {
	air := &volumeAir{id: nextRevision.Add(1), cells: make([]byte, 8*len(density))}
	for at, n := range clear {
		air.cells[8*at+4], air.cells[8*at+5] = byte(n), byte(n>>8)
	}
	if up == (nt3dmath.Vec3{}) {
		return air
	}
	side := up.Cross(nt3dmath.Vec3{X: 1})
	if abs(up.X) > .8 {
		side = up.Cross(nt3dmath.Vec3{Y: 1})
	}
	side = side.Normalize()
	ahead := up.Cross(side).Normalize()
	slant := float32(math.Sqrt(1 - skyTilt*skyTilt))
	ways := [5]nt3dmath.Vec3{up}
	for k, round := range [4]nt3dmath.Vec3{side.Add(ahead), side.Sub(ahead), ahead.Sub(side), side.Add(ahead).Scale(-1)} {
		ways[k+1] = up.Scale(skyTilt).Add(round.Normalize().Scale(slant))
	}
	var depths [2 * len(ways)][]float32
	parallelRows(len(depths), rest, func(i int) {
		way := ways[i/2]
		if i%2 == 1 {
			way = way.Scale(-1)
		}
		depths[i] = v.lightDepth(density, dims, way)
	})
	parallelRows(dims[2], rest, func(z int) {
		slab := dims[0] * dims[1]
		for at := z * slab; at < (z+1)*slab; at++ {
			for half := range 2 {
				share := float32(0)
				for i := half; i < len(depths); i += 2 {
					share += float32(math.Exp(float64(-depths[i][at] * skyReach)))
				}
				putHalf(air.cells[8*at+2*half:], share/float32(len(ways)))
			}
		}
	})
	return air
}

// lightDepth is the optical depth from each cell to the edge of the volume
// along a direction, given in local coordinates. It goes slice by slice away
// from the light, along the axis the direction crosses the most cells of:
// what lies between a cell and the light is what lies between the place its
// ray came through the slice before, and half of each slice's own density.
func (v *Volume) lightDepth(density []float32, dims [3]int, dir nt3dmath.Vec3) []float32 {
	out := make([]float32, len(density))
	grid := v.localToGrid.Direction(dir.Normalize())
	// Cells to a local unit along the direction, by axis.
	var pace [3]float32
	for k, g := range [3]float32{grid.X, grid.Y, grid.Z} {
		pace[k] = g * float32(dims[k]) / float32(v.size[k])
	}
	main := 0
	for k := 1; k < 3; k++ {
		if abs(pace[k]) > abs(pace[main]) {
			main = k
		}
	}
	if pace[main] == 0 {
		return out
	}
	step := 1 / abs(pace[main]) // Local units between slices.
	a, b := (main+1)%3, (main+2)%3
	stride := [3]int{1, dims[0], dims[0] * dims[1]}
	// The place one slice nearer the light, off from the cell's own column,
	// and the share of each of the four cells about it.
	da, db := pace[a]*step, pace[b]*step
	fa, fb := float32(math.Floor(float64(da))), float32(math.Floor(float64(db)))
	wa, wb := da-fa, db-fb
	ia, ib := int(fa), int(fb)
	toward := 1
	first := dims[main] - 1
	if pace[main] < 0 {
		toward, first = -1, 0
	}
	// passed is the last slice's depths to its far side: what a ray through
	// a cell of it has behind it. It has a border of nothing, as there is
	// beyond the grid, wide enough for any cell's four: a ray moves at most a
	// cell over between slices, or it would cross more of them the other way.
	half := step / 2
	wide := dims[a] + 3
	passed, next := make([]float32, wide*(dims[b]+3)), make([]float32, wide*(dims[b]+3))
	// One goroutine: a slice is a few thousand cells, done sooner than
	// others could be woken for it.
	nearA, farA, nearB, farB := 1-wa, wa, 1-wb, wb
	for n := range dims[main] {
		slice := (first - toward*n) * stride[main]
		for q := range dims[b] {
			over := (q+1+ib)*wide + 1 + ia
			near, far := passed[over:][:dims[a]+1], passed[over+wide:][:dims[a]+1]
			row := next[(q+1)*wide+1:][:dims[a]]
			at := slice + q*stride[b]
			lowNear, lowFar := near[0], far[0]
			for p := range row {
				highNear, highFar := near[p+1], far[p+1]
				own := density[at] * half
				behind := (lowNear*nearA+highNear*farA)*nearB + (lowFar*nearA+highFar*farA)*farB
				out[at] = behind + own
				row[p] = behind + 2*own
				lowNear, lowFar = highNear, highFar
				at += stride[a]
			}
		}
		passed, next = next, passed
	}
	return out
}

// at is the depth toward the light and the shares of the sky's light and the
// ground's at grid coordinates of a volume of a size, mixed from the cells
// around.
func (l *volumeLight) at(size [3]int, p nt3dmath.Vec3) (out [3]float32) {
	var lo, hi [3]int
	var f [3]float32
	for k, g := range [3]float32{p.X, p.Y, p.Z} {
		lo[k], hi[k], f[k] = gridCell((g+.5)/float32(size[k])*float32(l.dims[k])-.5, l.dims[k])
	}
	row, slab := l.dims[0], l.dims[0]*l.dims[1]
	for c := range out {
		get := func(i, j, k int) float32 {
			at := i + row*j + slab*k
			if c == 0 {
				return l.depth[at]
			}
			return l.air.value[4*at+c-1]
		}
		mix := func(a, b, t float32) float32 { return a + (b-a)*t }
		near := mix(mix(get(lo[0], lo[1], lo[2]), get(hi[0], lo[1], lo[2]), f[0]), mix(get(lo[0], hi[1], lo[2]), get(hi[0], hi[1], lo[2]), f[0]), f[1])
		far := mix(mix(get(lo[0], lo[1], hi[2]), get(hi[0], lo[1], hi[2]), f[0]), mix(get(lo[0], hi[1], hi[2]), get(hi[0], hi[1], hi[2]), f[0]), f[1])
		out[c] = mix(near, far, f[2])
	}
	return out
}

// leap is how many whole steps a ray may skip from a place in clear air: pace
// is how many cells it crosses in one step, along the axis it crosses most.
func (l *volumeLight) leap(size [3]int, p nt3dmath.Vec3, pace float32) int {
	var at [3]int
	for k, g := range [3]float32{p.X, p.Y, p.Z} {
		at[k] = min(max(int((g+.5)/float32(size[k])*float32(l.dims[k])), 0), l.dims[k]-1)
	}
	return int(l.air.value[4*(at[0]+l.dims[0]*(at[1]+l.dims[1]*at[2]))+2] / pace)
}

// pace is how many cells a step of a ray crosses, along the axis it crosses
// the most of: never nothing.
func (l *volumeLight) pace(size [3]int, step nt3dmath.Vec3) float32 {
	most := float32(1e-6)
	for k, g := range [3]float32{step.X, step.Y, step.Z} {
		most = max(most, abs(g)*float32(l.dims[k])/float32(size[k]))
	}
	return most
}

// casterScatter is a style's scattering prepared for a frame.
type casterScatter struct {
	on     bool
	toward nt3dmath.Vec3 // The light, in the frame's space, a unit vector.
	// The three lights, in the light the frame works in, by their intensities.
	sun, sky, ground [3]float32
	forward          float32
	light            *volumeLight
	// next is the light of the volume blended toward, by blend. stepping says
	// a ray may not leap: two clear samples may then make one that shows.
	next     *volumeLight
	blend    float32
	stepping bool
}

// setScatter prepares the draw's scattering for the frame.
func (c *volumeCaster) setScatter(d *Draw, opacityLength float32, rest bool) {
	s := &c.style.Scattering
	if !s.on() || c.mode != VolumeComposite || c.vol.source != nil {
		return
	}
	c.scatter.on, c.scatter.forward = true, s.Forward
	key := volumeLightKey{opacity: c.opacity, lo: c.lo, scale: c.scale, length: opacityLength}
	tint := func(rgba color.RGBA, strength float32) (out [3]float32) {
		if rgba == (color.RGBA{}) {
			rgba = color.RGBA{255, 255, 255, 255}
		}
		for k, b := range [3]uint8{rgba.R, rgba.G, rgba.B} {
			out[k] = c.working(float32(b)/255) * strength
		}
		return out
	}
	if s.Intensity > 0 {
		c.scatter.toward = s.Direction.Normalize()
		c.scatter.sun = tint(s.Color, s.Intensity)
		key.sun = lightKeyDirection(c.toLocal.Direction(c.scatter.toward))
	}
	if s.SkyIntensity > 0 || s.GroundIntensity > 0 {
		c.scatter.sky, c.scatter.ground = tint(s.Sky, s.SkyIntensity), tint(s.Ground, s.GroundIntensity)
		key.up = lightKeyDirection(c.toLocal.Direction(nt3dmath.Vec3{Z: 1}))
	}
	c.scatter.light = c.vol.light(key, rest)
	if c.next != nil {
		c.scatter.next, c.scatter.blend = c.next.light(key, rest), c.blend
		// Whatever lies between two values that show nothing shows nothing,
		// where all that do not are together in the table.
		runs := 0
		for i, a := range c.opacity {
			if a == 0 && (i == 0 || c.opacity[i-1] > 0) {
				runs++
			}
		}
		c.scatter.stepping = runs > 1
	}
}

// read readies the light for at and leap.
func (s *casterScatter) read() {
	s.light.read()
	if s.next != nil {
		s.next.read()
	}
}

// pace is how many cells a step of a ray crosses, or 0 when it may not leap.
func (s *casterScatter) pace(size [3]int, step nt3dmath.Vec3) float32 {
	if s.stepping {
		return 0
	}
	return s.light.pace(size, step)
}

// leap is how many whole steps a ray may skip: as many as both volumes let it.
func (s *casterScatter) leap(size [3]int, p nt3dmath.Vec3, pace float32) int {
	n := s.light.leap(size, p, pace)
	if s.next != nil {
		n = min(n, s.next.leap(size, p, pace))
	}
	return n
}

// PrepareLight works out, ahead of the frame that draws it, what a style's
// Scattering needs of the volume when it is drawn by a node with a world
// transform: some tens of milliseconds for millions of samples, that the
// frame would otherwise wait for. It may be called on any goroutine, as for a
// volume that will be blended toward while the one before it is on screen.
// The volume keeps the last few it was asked for. A style without
// Scattering, or that does not suit the volume, needs nothing. Where there is
// one processor, as in a browser, it rests often, so that the rest of the
// program goes on, and takes the longer for it.
func (v *Volume) PrepareLight(style VolumeStyle, world nt3dmath.Mat4) {
	if v == nil || v.id == 0 || !style.Scattering.on() || style.validate() != nil {
		return
	}
	style.Blend = 0
	f := Frame{Width: 1, Height: 1, Matrix: nt3dmath.Identity(), Forward: nt3dmath.Vec3{Z: -1}}
	makeVolumeCaster(&f, &Draw{Geometry: Geometry{Volume: v, VolumeStyle: style}, World: world}, 1, 1, 1, true)
}

// lightKeyDirection is a unit direction rounded to about a hundredth of a
// degree, so that a node turned and turned back finds the light it had.
func lightKeyDirection(d nt3dmath.Vec3) nt3dmath.Vec3 {
	d = d.Normalize()
	round := func(x float32) float32 { return float32(math.Round(float64(x)*8192)) / 8192 }
	return nt3dmath.Vec3{X: round(d.X), Y: round(d.Y), Z: round(d.Z)}
}

// phases is how much each order of scattering sends along a ray.
func (s *casterScatter) phases(dir nt3dmath.Vec3) (out [scatterOrders]float32) {
	cos := min(max(dir.Dot(s.toward), -1), 1)
	gain, g := float32(1), s.forward
	for i := range out {
		out[i] = gain * scatterPhase(g, cos)
		gain *= scatterGain
		g *= scatterSpread
	}
	return out
}

// at is the light scattered toward the eye by a white sample at a place.
func (s *casterScatter) at(size [3]int, phases *[scatterOrders]float32, p nt3dmath.Vec3) [3]float32 {
	light := s.light.at(size, p)
	if s.next != nil {
		for k, next := range s.next.at(size, p) {
			light[k] += (next - light[k]) * s.blend
		}
	}
	direct, reach := float32(0), float32(1)
	for _, phase := range phases {
		direct += phase * float32(math.Exp(float64(-light[0]*reach)))
		reach *= scatterReach
	}
	var out [3]float32
	for k := range out {
		out[k] = s.sun[k]*direct + s.sky[k]*light[1] + s.ground[k]*light[2]
	}
	return out
}

// parallelRows calls do for 0..n-1, on several goroutines where there are
// processors for them. Where there is one, and the work is to rest, it leaves
// the processor to others for as long as it had it, every few milliseconds:
// in a browser nothing else happens, not a key or a frame, until a goroutine
// sleeps.
func parallelRows(n int, rest bool, do func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), 8, n)
	if workers < 2 {
		begun := time.Now()
		for i := range n {
			do(i)
			if took := time.Since(begun); rest && took > 3*time.Millisecond {
				time.Sleep(took)
				begun = time.Now()
			}
		}
		return
	}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < n; i += workers {
				do(i)
			}
		}()
	}
	wg.Wait()
}
