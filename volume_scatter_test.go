// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// fogVolume is an even fog: every sample 1, so that with evenFog a place d
// deep in it is behind d of optical depth.
func fogVolume(t *testing.T, size [3]int, spacing nt3dmath.Vec3) *Volume {
	t.Helper()
	data := make([]uint8, size[0]*size[1]*size[2])
	for i := range data {
		data[i] = 200
	}
	return newTestVolume(t, VolumeGrid{Size: size, Uint8: data, Spacing: spacing})
}

// evenFog absorbs 1-1/e over ten local units: an optical depth of a tenth to
// each, in white.
func evenFog(s VolumeScattering) VolumeStyle {
	a := float32(1 - math.Exp(-1))
	return VolumeStyle{Mode: VolumeComposite, Range: [2]float32{0, 100}, OpacityLength: 10, Scattering: s,
		Transfer: []VolumeStop{{0, color.RGBA{255, 255, 255, 255}}}, Opacity: []VolumeOpacityStop{{0, a}}}
}

// The depth toward the light is the length of fog on the way there times its
// density, whichever way the light comes, on an uneven grid too: exact down
// an axis, and within a cell or so across the grid.
func TestVolumeLightDepthIsTheFogOnTheWay(t *testing.T) {
	for name, c := range map[string]struct {
		size    [3]int
		spacing nt3dmath.Vec3
	}{
		"a cube":           {[3]int{48, 48, 48}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1}},
		"slices far apart": {[3]int{60, 40, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 3}},
		"a coarser light":  {[3]int{200, 100, 60}, nt3dmath.Vec3{X: .5, Y: .5, Z: 1}},
	} {
		v := fogVolume(t, c.size, c.spacing)
		lo, hi := v.Bounds().Min, v.Bounds().Max
		for _, toward := range []nt3dmath.Vec3{{X: 1}, {Y: -1}, {Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -.3, Y: .2, Z: .9}, {X: .9, Y: -.5, Z: -.2}} {
			toward = toward.Normalize()
			_, _, f := volumeFrame(t, v, evenFog(VolumeScattering{Direction: toward, Intensity: 1}), DefaultCamera().Fit(v.Bounds(), 1), 16, 16)
			cast, ok := newVolumeCaster(&f, &f.Draws[0], 16, 16)
			if !ok || !cast.scatter.on {
				t.Fatal("no scattering")
			}
			for _, at := range []nt3dmath.Vec3{{X: .5, Y: .5, Z: .5}, {X: .3, Y: .6, Z: .4}, {X: .7, Y: .4, Z: .7}} {
				p := nt3dmath.Vec3{X: lo.X + (hi.X-lo.X)*at.X, Y: lo.Y + (hi.Y-lo.Y)*at.Y, Z: lo.Z + (hi.Z-lo.Z)*at.Z}
				_, out, ok := nt3dmath.Ray{Origin: p, Direction: toward}.Probe().Span(lo, hi, 0, 1e9)
				if !ok {
					t.Fatal("not inside")
				}
				cast.scatter.light.read()
				got := cast.scatter.light.at(v.size, v.localToGrid.Point(p))[0]
				want := out / 10
				if slack := float32(.02) + .06*want; abs(got-want) > slack+.15 && toward.X*toward.Y*toward.Z != 0 || toward.X*toward.Y*toward.Z == 0 && abs(got-want) > .02+.01*want {
					t.Errorf("%s, light from %v: %v of depth over %v; want %v", name, toward, got, p, want)
				}
			}
		}
	}
}

// A volume shades itself: the side toward the light is the brighter, as much
// so when the node is turned as when it is not, and the light, which is in
// the scene's space, stays where it is.
func TestVolumeScatteringShadesTheFarSide(t *testing.T) {
	v := fogVolume(t, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	style := evenFog(VolumeScattering{Direction: nt3dmath.Vec3{X: 1}, Intensity: 1})
	style.OpacityLength = 2
	for _, turn := range []float64{0, math.Pi / 2, 2.4} {
		s, id, _ := volumeFrame(t, v, style, DefaultCamera(), 16, 16)
		center := nt3dmath.Vec3{X: 19.5, Y: 19.5, Z: 19.5}
		check(t, s.SetTransform(id, nt3dmath.RotationZ(turn).Mul(nt3dmath.Translation(center.Scale(-1)))))
		f, err := s.StillFrame(lookAlong(nt3dmath.Vec3{Z: 100}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 24, 200), 48, 48)
		check(t, err)
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if near, far := at(img, 38, 24).R, at(img, 10, 24).R; int(near) < int(far)+40 {
			t.Errorf("turned %v: %d toward the light and %d away from it", turn, near, far)
		}
	}
}

// Looked at toward the light through a thin place, a volume that scatters
// forward is brighter than from behind the light, and one that scatters
// evenly is not; over all directions each sends on as much light.
func TestVolumeScatteringFavorsForward(t *testing.T) {
	for _, g := range []float32{0, .4, .75, .95} {
		sum := 0.
		const n = 200000
		for i := range n {
			cos := -1 + 2*(float64(i)+.5)/n
			sum += float64(scatterPhase(g, float32(cos))) / n
		}
		if math.Abs(sum-1) > .01 {
			t.Errorf("Forward %v sends on %.3f of the light", g, sum)
		}
		toward, away := scatterPhase(g, 1), scatterPhase(g, -1)
		if g == 0 && toward != away || g > 0 && toward < 2*away {
			t.Errorf("Forward %v: %v toward the light and %v away", g, toward, away)
		}
	}
}

// The sky's light comes from above and the ground's from below, whichever
// way the node is turned: a thick block's top has the one's color, its
// underside the other's, and its walls, which see both, as much of each.
func TestVolumeScatteringSkyAndGround(t *testing.T) {
	v := fogVolume(t, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	style := evenFog(VolumeScattering{Sky: color.RGBA{0, 0, 255, 255}, SkyIntensity: 1, Ground: color.RGBA{0, 255, 0, 255}, GroundIntensity: 1})
	style.OpacityLength = .5
	for _, turn := range []float64{0, math.Pi / 2, math.Pi} {
		s, id, _ := volumeFrame(t, v, style, DefaultCamera(), 16, 16)
		check(t, s.SetTransform(id, nt3dmath.RotationX(turn).Mul(nt3dmath.Translation(nt3dmath.Vec3{X: -19.5, Y: -19.5, Z: -19.5}))))
		seen := func(from, up nt3dmath.Vec3) color.RGBA {
			f, err := s.StillFrame(lookAlong(from.Scale(100), from.Scale(-1), up, 30, 200), 60, 60)
			check(t, err)
			img, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			return at(img, 30, 30)
		}
		if c := seen(nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}); c.B < 200 || c.G > 60 {
			t.Errorf("turned %v: the top is %v; want the sky's blue", turn, c)
		}
		if c := seen(nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}); c.G < 200 || c.B > 60 {
			t.Errorf("turned %v: the underside is %v; want the ground's green", turn, c)
		}
		if c := seen(nt3dmath.Vec3{Y: -1}, nt3dmath.Vec3{Z: 1}); int(c.G)-int(c.B) > 12 || int(c.B)-int(c.G) > 12 || c.G < 60 {
			t.Errorf("turned %v: a wall is %v; want as much of the one as of the other", turn, c)
		}
	}
}

// Scattering that cannot be is an error, as is any on a volume whose samples
// a source supplies; none at all draws as it did.
func TestVolumeScatteringIsValidated(t *testing.T) {
	v := fogVolume(t, [3]int{8, 8, 8}, nt3dmath.Vec3{})
	nan := float32(math.NaN())
	up := nt3dmath.Vec3{Z: 1}
	for name, s := range map[string]VolumeScattering{
		"a light from nowhere":     {Intensity: 1},
		"a direction not a number": {Direction: nt3dmath.Vec3{X: nan}, Intensity: 1},
		"a negative light":         {Direction: up, Intensity: -1},
		"a negative sky":           {SkyIntensity: -1},
		"a negative ground":        {GroundIntensity: -1},
		"all of it forward":        {Direction: up, Intensity: 1, Forward: 1},
		"a light not a number":     {Direction: up, Intensity: nan},
	} {
		g := Geometry{Volume: v, VolumeStyle: evenFog(s)}
		if err := g.Validate(); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
	}
	good := evenFog(VolumeScattering{Direction: up, Intensity: 1})
	if err := (&Geometry{Volume: v, VolumeStyle: good}).Validate(); err != nil {
		t.Error(err)
	}
	held := testPhantom(t, VolumeUint8, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	from, _ := sourced(t, held, 0)
	if err := (&Geometry{Volume: from, VolumeStyle: good}).Validate(); !errors.Is(err, ErrVolume) {
		t.Errorf("scattering in a volume from a source: %v, want ErrVolume", err)
	}
}

// The light is worked out when it or the volume's density changes, and not
// when the camera does; a few are kept.
func TestVolumeLightIsKept(t *testing.T) {
	v := fogVolume(t, [3]int{30, 30, 30}, nt3dmath.Vec3{})
	light := func(style VolumeStyle, camera Camera) uint64 {
		_, _, f := volumeFrame(t, v, style, camera, 16, 16)
		c, ok := newVolumeCaster(&f, &f.Draws[0], 16, 16)
		if !ok {
			t.Fatal("no caster")
		}
		return c.scatter.light.id
	}
	camera := DefaultCamera()
	style := evenFog(VolumeScattering{Direction: nt3dmath.Vec3{X: 1, Z: 1}, Intensity: 1, SkyIntensity: 1})
	first := light(style, camera)
	brighter := style
	brighter.Scattering.Intensity, brighter.Scattering.Color, brighter.Scattering.Forward = 5, color.RGBA{255, 0, 0, 255}, .8
	if light(style, camera.Orbit(70, 20)) != first || light(brighter, camera) != first {
		t.Error("turning the camera, or the light's color and strength, worked the light out again")
	}
	moved, denser := style, style
	moved.Scattering.Direction.Y = 1
	denser.OpacityLength = 5
	if light(moved, camera) == first || light(denser, camera) == first {
		t.Error("a light that moved, or a denser fog, kept the old light")
	}
	if light(style, camera) != first {
		t.Error("the light was not kept while another was drawn")
	}
}

// A ray that leaps through clear air draws, to the last bit, what one that
// takes every step there does: for puffs scattered in clear air, with the
// light's grid finer and coarser than the samples, cut and sectioned, from
// outside and inside, and where the transfer function shows only what lies
// between two samples and neither of them.
func TestVolumeRaysLeapOnlyClearAir(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 5))
	for _, size := range [][3]int{{60, 50, 40}, {230, 60, 45}} {
		data := make([]uint8, size[0]*size[1]*size[2])
		for range 14 {
			cx, cy, cz, r := rng.IntN(size[0]), rng.IntN(size[1]), rng.IntN(size[2]), 1+rng.IntN(7)
			for z := max(cz-r, 0); z < min(cz+r, size[2]); z++ {
				for y := max(cy-r, 0); y < min(cy+r, size[1]); y++ {
					for x := max(cx-r, 0); x < min(cx+r, size[0]); x++ {
						if (x-cx)*(x-cx)+(y-cy)*(y-cy)+(z-cz)*(z-cz) < r*r {
							data[x+size[0]*(y+size[1]*z)] = 255
						}
					}
				}
			}
		}
		v := newTestVolume(t, VolumeGrid{Size: size, Uint8: data, Spacing: nt3dmath.Vec3{X: 1, Y: 1, Z: 1.6}})
		center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
		plane := VolumeClip{Normal: nt3dmath.Vec3{X: .3, Y: 1, Z: .2}, Offset: center.Y}
		sun := VolumeScattering{Direction: nt3dmath.Vec3{X: 1, Y: .4, Z: .7}, Intensity: 1, SkyIntensity: .3, Forward: .6}
		for name, style := range map[string]VolumeStyle{
			"puffs":         {OpacityLength: 3},
			"a coarse step": {OpacityLength: 3, Step: 2.7},
			"sectioned":     {OpacityLength: 3, Clip: []VolumeClip{plane}, Sections: []VolumeSection{{Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: center.Z}, Opacity: .5}}},
			"shells between samples": {OpacityLength: .5, Transfer: []VolumeStop{{0, color.RGBA{255, 255, 255, 255}}},
				Opacity: []VolumeOpacityStop{{0, 0}, {.4, 0}, {.5, .9}, {.6, 0}, {1, 0}}},
		} {
			style.Mode, style.Scattering = VolumeComposite, sun
			for where, camera := range map[string]Camera{
				"outside": Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(v.Bounds(), 1),
				"along":   Camera{Elevation: 0, Azimuth: 0}.Fit(v.Bounds(), 1),
				"inside":  Camera{Projection: Perspective, FOV: 80, Near: .1, Far: 900}.LookAt(center, center.Add(nt3dmath.Vec3{X: 5, Y: 2, Z: 1})),
			} {
				_, _, f := volumeFrame(t, v, style, camera, 48, 48)
				c, ok := newVolumeCaster(&f, &f.Draws[0], 48, 48)
				if !ok {
					t.Fatal("no caster")
				}
				leaping := c.scatter.light
				leaping.read()
				still := &volumeAir{cells: slices.Clone(leaping.air.cells)}
				stepping := &volumeLight{dims: leaping.dims, sun: leaping.sun, air: still}
				clear := 0
				for i := 4; i < len(still.cells); i += 8 {
					if still.cells[i] != 0 || still.cells[i+1] != 0 {
						clear++
					}
					still.cells[i], still.cells[i+1] = 0, 0
				}
				if clear == 0 {
					t.Fatalf("%v, %s: there is nowhere to leap", size, name)
				}
				other := c
				other.scatter.light = stepping
				seen := 0
				for y := range 48 {
					for x := range 48 {
						px, py := float32(x)+.5, float32(y)+.5
						got, want := c.cast(px, py, noDepth), other.cast(px, py, noDepth)
						if got != want {
							t.Fatalf("%v, %s, %s: pixel %d, %d is %v leaping and %v stepping", size, name, where, x, y, got, want)
						}
						if want[3] > 0 {
							seen++
						}
					}
				}
				if seen == 0 {
					t.Errorf("%v, %s, %s: nothing was drawn", size, name, where)
				}
			}
		}
	}
}

// putHalf is float16bits, for every size of number a cell holds.
func TestPutHalfIsTheHalfFloat(t *testing.T) {
	var b [2]byte
	for bits := uint32(0); bits < 0x47800000; bits += 977 {
		x := math.Float32frombits(bits)
		if putHalf(b[:], x); uint16(b[0])|uint16(b[1])<<8 != float16bits(x) {
			t.Fatalf("%v is %#x%02x; want %#04x", x, b[1], b[0], float16bits(x))
		}
	}
}

// A light a hair from any diagonal, where its ray moves a whole cell over
// between slices, stays within the grid.
func TestVolumeLightAlongDiagonals(t *testing.T) {
	v := fogVolume(t, [3]int{9, 7, 5}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	density, _, dims := v.lightDensity(&volumeLightKey{length: 1, scale: 1}, false)
	for _, x := range []float32{-1, 0, 1} {
		for _, y := range []float32{-1, 0, 1} {
			for _, z := range []float32{-1, 0, 1} {
				for _, off := range []float32{0, 1e-7, -1e-7, 1e-4, -1e-4} {
					for _, dir := range []nt3dmath.Vec3{{X: x + off, Y: y, Z: z}, {X: x, Y: y + off, Z: z}, {X: x, Y: y, Z: z + off}} {
						if dir != (nt3dmath.Vec3{}) {
							v.lightDepth(density, dims, dir)
						}
					}
				}
			}
		}
	}
}
