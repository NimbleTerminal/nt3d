// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"math"
	"math/rand/v2"
	"runtime"
	"sync"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A cumulus, made of noise. Seeded puffs, each a squashed ball, are heaped
// on a flat base: a few wide ones, and smaller ones budding from the tops
// and sides of those, over and over, as the real ones boil upward. How deep
// a place lies inside the heap is worked out on a coarse grid. Cellular
// noise, whose level sets bulge like a cauliflower, then pushes the surface
// in and out at smaller and smaller scales, and the density rises from
// nothing over a thin shell of it.

// cumulusSize is the cloud's grid, and cumulusVoxel a voxel's side in km.
var cumulusSize = [3]int{296, 200, 148}

const cumulusVoxel = .0165

type puff struct {
	c nt3dmath.Vec3
	r nt3dmath.Vec3
}

// cumulusPuffs heaps the puffs of a seed, in km, the base at z = 0.
func cumulusPuffs(seed uint64) []puff {
	rng := rand.New(rand.NewPCG(seed, 0x636c6f7564))
	span := func(lo, hi float32) float32 { return lo + (hi-lo)*rng.Float32() }
	var puffs []puff
	// The heap's middle stands highest, to one side of the center.
	lean := span(-.45, .45)
	for i := range 11 {
		x := -1.85 + 3.7*(float32(i)+span(.1, .9))/11
		height := max(1-(x-lean)*(x-lean)/2.4, .12)
		r := (.2 + .3*height) * span(.8, 1.2)
		puffs = append(puffs, puff{nt3dmath.Vec3{X: x, Y: span(-.62, .62) * (1.1 - .35*abs32(x)), Z: r * .5}, nt3dmath.Vec3{X: r * span(1, 1.35), Y: r * span(1, 1.3), Z: r * span(.75, 1.05)}})
	}
	// Towers over the middle: a cone of them, narrowing to one that stands
	// past the others.
	for i := range 16 {
		up := float32(i) / 15
		wide := .95 * (1 - .8*up)
		r := span(.3, .44) * (1.12 - .3*up)
		puffs = append(puffs, puff{
			nt3dmath.Vec3{X: lean + span(-wide, wide), Y: span(-.6, .6) * (1 - .7*up), Z: .3 + 1.2*up*span(.8, 1)},
			nt3dmath.Vec3{X: r * span(.95, 1.2), Y: r * span(.95, 1.2), Z: r * span(.85, 1.15)}})
	}
	first := 0
	for generation := range 3 {
		last := len(puffs)
		for _, parent := range puffs[first:last] {
			for range [3]int{5, 4, 3}[generation] {
				// A bud on the upper part of its parent.
				a, up := span(0, 2*math.Pi), span(-.15, 1)
				flat := float32(math.Sqrt(float64(1 - up*up)))
				out := nt3dmath.Vec3{X: flat * float32(math.Cos(float64(a))), Y: flat * float32(math.Sin(float64(a))), Z: up}
				k := span(.34, .58)
				r := parent.r.Scale(k)
				puffs = append(puffs, puff{parent.c.Add(nt3dmath.Vec3{X: out.X * parent.r.X, Y: out.Y * parent.r.Y, Z: out.Z * parent.r.Z}.Scale(.86)), nt3dmath.Vec3{X: r.X, Y: r.Y, Z: r.Z}})
			}
		}
		first = last
	}
	return puffs
}

func abs32(x float32) float32 { return float32(math.Abs(float64(x))) }

// rowsOf runs do for 0..n-1 on the processors there are. Where there is one,
// and the work is to rest, it leaves the processor to the rest of the demo for
// as long as it had it, every few milliseconds: a browser draws nothing and
// hears no key until it does.
func rowsOf(n int, rest bool, do func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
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
		wg.Go(func() {
			for i := w; i < n; i += workers {
				do(i)
			}
		})
	}
	wg.Wait()
}

// billowEdge is the side of the tile of cellular noise.
const billowEdge = 64

// billowTile is a cube of noise that repeats: 1 at the points scattered
// through it and falling away from each, at three scales laid together.
func billowTile(seed uint64) []float32 {
	out := make([]float32, billowEdge*billowEdge*billowEdge)
	rng := rand.New(rand.NewPCG(seed, 0x62696c6c6f77))
	for octave, cells := range []int{4, 8, 16} {
		points := make([]nt3dmath.Vec3, cells*cells*cells)
		for i := range points {
			points[i] = nt3dmath.Vec3{X: rng.Float32(), Y: rng.Float32(), Z: rng.Float32()}
		}
		weight := [3]float32{.625, .25, .125}[octave]
		rowsOf(billowEdge, false, func(z int) {
			for y := range billowEdge {
				for x := range billowEdge {
					p := nt3dmath.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}.Scale(float32(cells) / billowEdge)
					cx, cy, cz := int(p.X), int(p.Y), int(p.Z)
					near := float32(9)
					for k := cz - 1; k <= cz+1; k++ {
						for j := cy - 1; j <= cy+1; j++ {
							for i := cx - 1; i <= cx+1; i++ {
								q := points[(i+cells)%cells+cells*((j+cells)%cells+cells*((k+cells)%cells))]
								d := nt3dmath.Vec3{X: float32(i), Y: float32(j), Z: float32(k)}.Add(q).Sub(p)
								near = min(near, d.Dot(d))
							}
						}
					}
					out[x+billowEdge*(y+billowEdge*z)] += weight * (1 - min(float32(math.Sqrt(float64(near))), 1))
				}
			}
		})
	}
	return out
}

// billow reads the tile at a place, mixed and repeating.
func billow(tile []float32, p nt3dmath.Vec3) float32 {
	var lo, hi [3]int
	var f [3]float32
	for k, x := range [3]float32{p.X, p.Y, p.Z} {
		below := float32(math.Floor(float64(x)))
		f[k] = x - below
		lo[k] = int(below) & (billowEdge - 1)
		hi[k] = (lo[k] + 1) & (billowEdge - 1)
	}
	at := func(i, j, k int) float32 { return tile[i+billowEdge*(j+billowEdge*k)] }
	mix := func(a, b, t float32) float32 { return a + (b-a)*t }
	return mix(
		mix(mix(at(lo[0], lo[1], lo[2]), at(hi[0], lo[1], lo[2]), f[0]), mix(at(lo[0], hi[1], lo[2]), at(hi[0], hi[1], lo[2]), f[0]), f[1]),
		mix(mix(at(lo[0], lo[1], hi[2]), at(hi[0], lo[1], hi[2]), f[0]), mix(at(lo[0], hi[1], hi[2]), at(hi[0], hi[1], hi[2]), f[0]), f[1]), f[2])
}

// cumulusShell is how far from the cloud's surface, either way, its volume
// tells: beyond it every sample is as deep, or as far out, as any.
const cumulusShell = .1

// cumulus is a seed's cloud, at any time of its life.
type cumulus struct {
	puffs []puff
	// How fast each puff swells and shrinks, in radians a second, and where
	// in that it is at time 0.
	pulse, phase []float32
	tile         []float32
}

func newCumulus(seed uint64) *cumulus {
	c := &cumulus{puffs: cumulusPuffs(seed), tile: billowTile(seed)}
	rng := rand.New(rand.NewPCG(seed, 0x6c696665))
	for range c.puffs {
		c.pulse = append(c.pulse, 2*math.Pi/(38+44*rng.Float32()))
		c.phase = append(c.phase, 2*math.Pi*rng.Float32())
	}
	return c
}

// at is the cloud t seconds on: how deep each place lies inside it, in km,
// from -cumulusShell outside to cumulusShell, its base at z = 0 and its
// middle over the origin. The puffs swell and shrink and are carried a
// little up and down, each in its own time, and the noise that folds the
// surface streams up through it, as the air does that boils up through a real
// one: the fine of it slower than the coarse, so that none goes farther than
// its own size between two moments, and is lost in their mean. Depth and not density, so
// that the mean of two moments is a surface between theirs and not the one
// showing through the other. It rests now and then if it is to: see rowsOf.
func (c *cumulus) at(t float32, rest bool) (*nt3d.Volume, error) {
	const coarse = 4 // Voxels to a cell of the grid the heap is measured on.
	puffs := make([]puff, len(c.puffs))
	for i, p := range c.puffs {
		turn := float64(c.pulse[i]*t + c.phase[i])
		swell := 1 + .13*float32(math.Sin(turn))
		p.c.Z += .16 * p.r.Z * float32(math.Sin(turn-.9))
		p.r = p.r.Scale(swell)
		puffs[i] = p
	}
	var dims [3]int
	for k, n := range cumulusSize {
		dims[k] = n/coarse + 2
	}
	half := nt3dmath.Vec3{X: float32(cumulusSize[0]) * cumulusVoxel / 2, Y: float32(cumulusSize[1]) * cumulusVoxel / 2, Z: .2}
	depth := make([]float32, dims[0]*dims[1]*dims[2])
	rowsOf(dims[2], rest, func(k int) {
		// The puffs' union, smoothed where two meet: each is added to the
		// places within two and a half of its radii.
		slab := depth[dims[0]*dims[1]*k:][:dims[0]*dims[1]]
		z := float32(k)*coarse*cumulusVoxel - half.Z
		for _, b := range puffs {
			over := (z - b.c.Z) / b.r.Z
			if over*over > 6 {
				continue
			}
			span := func(c, r, half float32, n int) (lo, hi int) {
				const reach, cell = 2.4495, coarse * cumulusVoxel
				return max(int((c-reach*r+half)/cell), 0), min(int((c+reach*r+half)/cell)+1, n)
			}
			i0, i1 := span(b.c.X, b.r.X, half.X, dims[0])
			j0, j1 := span(b.c.Y, b.r.Y, half.Y, dims[1])
			least := min(b.r.X, b.r.Y, b.r.Z)
			for j := j0; j < j1; j++ {
				up := (float32(j)*coarse*cumulusVoxel - half.Y - b.c.Y) / b.r.Y
				for i := i0; i < i1; i++ {
					along := (float32(i)*coarse*cumulusVoxel - half.X - b.c.X) / b.r.X
					if l := along*along + up*up + over*over; l <= 6 {
						slab[i+dims[0]*j] += float32(math.Exp(float64((1 - float32(math.Sqrt(float64(l)))) * least * 28)))
					}
				}
			}
		}
		for i, sum := range slab {
			d := float32(-1)
			if sum > 0 {
				d = float32(math.Log(float64(sum))) / 28
			}
			// Flat underneath, where the rising air reaches its dew point.
			slab[i] = min(d, (z+.04)*1.4)
		}
	})
	// Where each scale of the noise has streamed to, in the tile's cells.
	stream := func(scale, speed, x, y, z float32) nt3dmath.Vec3 {
		// The tile repeats, so that a cloud hours old is as finely folded.
		far := float32(math.Mod(float64(speed*scale*t/.025), 4*billowEdge))
		return nt3dmath.Vec3{X: x + .25*far, Y: y, Z: z - far}
	}
	folds := [4]nt3dmath.Vec3{stream(.83, .012, 0, 0, 0), stream(2.1, .01, 17, 5, 31), stream(4.3, .007, 40, 8, 19), stream(7.7, .005, 3, 50, 12)}
	tile := c.tile
	data := make([]uint8, cumulusSize[0]*cumulusSize[1]*cumulusSize[2])
	rowsOf(cumulusSize[2], rest, func(k int) {
		c := k / coarse
		fz := float32(k%coarse) / coarse
		for j := range cumulusSize[1] {
			b := j / coarse
			fy := float32(j%coarse) / coarse
			// How deep inside the heap, from the coarse grid: along the row,
			// from each of its cells' sides to the next.
			side := func(a int) float32 {
				at := func(j, k int) float32 { return depth[a+dims[0]*(b+j+dims[1]*(c+k))] }
				mix := func(p, q, t float32) float32 { return p + (q-p)*t }
				return mix(mix(at(0, 0), at(1, 0), fy), mix(at(0, 1), at(1, 1), fy), fz)
			}
			row := data[cumulusSize[0]*(j+cumulusSize[1]*k):][:cumulusSize[0]]
			here := side(0)
			for a := 0; a*coarse < len(row); a++ {
				from, to := here, side(a+1)
				here = to
				if max(from, to) <= -.36 {
					continue // Clear air, whatever the folds.
				}
				for i := a * coarse; i < min((a+1)*coarse, len(row)); i++ {
					d := from + (to-from)*float32(i-a*coarse)/coarse
					if d > -.36 && d < .42 {
						// The surface in and out, by puffs of puffs of puffs.
						// The noise is read from bent places, so that no two
						// bulges meet along a plane, and the finest of it
						// frays what is already thin.
						p := nt3dmath.Vec3{X: float32(i), Y: float32(j), Z: float32(k)}.Scale(cumulusVoxel / .025)
						bend := billow(tile, p.Scale(.31).Add(nt3dmath.Vec3{X: 9, Y: 41, Z: 23})) - .5
						p = p.Add(nt3dmath.Vec3{X: 26 * bend, Y: -19 * bend, Z: 15 * bend})
						d += .34 * (billow(tile, p.Scale(.83).Add(folds[0])) - .55)
						d += .17 * (billow(tile, p.Scale(2.1).Add(folds[1])) - .55)
						d += .07 * (billow(tile, p.Scale(4.3).Add(folds[2])) - .55)
						d -= .06 * billow(tile, p.Scale(7.7).Add(folds[3])) * min(max(1-d/.12, 0), 1)
					}
					row[i] = uint8(min(max(d/cumulusShell, -1), 1)*127.5 + 127.5)
				}
			}
		}
	})
	return nt3d.NewVolume(nt3d.VolumeGrid{Size: cumulusSize, Uint8: data, Origin: half.Scale(-1), Spacing: nt3dmath.Vec3{X: cumulusVoxel, Y: cumulusVoxel, Z: cumulusVoxel}})
}

// cumulusOpacity is how much of what is behind it 60 m of the cloud hides,
// by how deep: nothing at its surface and nine tenths 60 m in.
func cumulusOpacity() []nt3d.VolumeOpacityStop {
	stops := []nt3d.VolumeOpacityStop{{Value: 0, Opacity: 0}}
	const steps, in = 8, .06
	for i := range steps + 1 {
		t := float32(i) / steps
		stops = append(stops, nt3d.VolumeOpacityStop{Value: .5 + t*in/cumulusShell/2, Opacity: .9 * t * t * (3 - 2*t)})
	}
	return stops
}

// buildCumulus is a seed's cloud at the beginning.
func buildCumulus(seed uint64) (*nt3d.Volume, error) { return newCumulus(seed).at(0, false) }
