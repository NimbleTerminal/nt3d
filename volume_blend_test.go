// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// blendPair is a field and a later moment of it, and the moment a quarter of
// the way between, as samples: their values are multiples of 4, so that it
// is exact in every format.
func blendPair(t testing.TB, format VolumeFormat, size [3]int) (from, to, quarter *Volume) {
	t.Helper()
	a, b := testPhantom(t, VolumeUint8, size, nt3dmath.Vec3{X: 1, Y: 1, Z: 1.5}), testPhantom(t, VolumeUint8, size, nt3dmath.Vec3{X: 1, Y: 1, Z: 1.5})
	n := len(a.u8)
	make3 := func(value func(p, q int) int) *Volume {
		grid := VolumeGrid{Size: size, Spacing: a.spacing, Origin: a.gridToLocal.Point(nt3dmath.Vec3{})}
		values := make([]int, n)
		for i := range values {
			// The later moment is the field turned end for end.
			values[i] = value(int(a.u8[i]&^3), int(b.u8[n-1-i]&^3))
		}
		switch format {
		case VolumeUint8:
			for _, x := range values {
				grid.Uint8 = append(grid.Uint8, uint8(x))
			}
		case VolumeInt16:
			for _, x := range values {
				grid.Int16 = append(grid.Int16, int16(x*20-2000))
			}
		case VolumeUint16:
			for _, x := range values {
				grid.Uint16 = append(grid.Uint16, uint16(x*200))
			}
		default:
			for _, x := range values {
				grid.Float32 = append(grid.Float32, float32(x)/4-9)
			}
		}
		v, err := NewVolume(grid)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return make3(func(p, _ int) int { return p }), make3(func(_, q int) int { return q }), make3(func(p, q int) int { return p + (q-p)/4 })
}

// styles that read the samples in every way there is, over one range.
func blendStyles(v *Volume) map[string]VolumeStyle {
	lo, hi := v.Range()
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	cut := VolumeClip{Normal: nt3dmath.Vec3{X: .3, Z: 1}, Offset: center.Z}
	return map[string]VolumeStyle{
		"a maximum":            {Range: [2]float32{lo, hi}},
		"composited, lit":      {Range: [2]float32{lo, hi}, Mode: VolumeComposite, Transfer: brickTransferSoft, OpacityLength: 3, Lighting: VolumeLighting{Ambient: .4, Diffuse: .6}},
		"sectioned, with slab": {Range: [2]float32{lo, hi}, Mode: VolumeComposite, Transfer: brickTransferSoft, OpacityLength: 3, Clip: []VolumeClip{cut}, Sections: []VolumeSection{{Plane: cut, Thickness: 4, Slab: VolumeSlabMean}}},
	}
}

var brickTransferSoft = []VolumeStop{{0, color.RGBA{}}, {.3, color.RGBA{40, 80, 200, 20}}, {1, color.RGBA{255, 240, 200, 230}}}

// A volume blended toward another is drawn, and picked, as the volume of
// their samples' means would be, in every format; blended none of the way it
// is itself, and all of it, the other.
func TestVolumeBlendIsTheMeanOfTheSamples(t *testing.T) {
	camera := Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
		from, to, quarter := blendPair(t, format, [3]int{26, 22, 18})
		camera := camera.Fit(from.Bounds(), 1)
		for name, style := range blendStyles(from) {
			frame := func(v, next *Volume, blend float32) Frame {
				style := style
				style.Blend = blend
				s := NewScene()
				_, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeNext: next, VolumeStyle: style})
				check(t, err)
				f, err := s.StillFrame(camera, 64, 64)
				check(t, err)
				return f
			}
			for _, c := range []struct {
				blend float32
				want  *Volume
			}{{0, from}, {.25, quarter}, {1, to}} {
				f, g := frame(from, to, c.blend), frame(c.want, nil, 0)
				got, err := NewSoftwareRenderer().Render(f)
				check(t, err)
				want, err := NewSoftwareRenderer().Render(g)
				check(t, err)
				worst, seen := 0, 0
				for y := range 64 {
					for x := range 64 {
						p, q := at(got, x, y), at(want, x, y)
						for _, d := range [3]int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
							worst = max(worst, d, -d)
						}
						if q.R > 20 {
							seen++
						}
					}
				}
				if worst > 1 || seen < 100 {
					t.Errorf("%s, %s, blended %v: %d levels from the mean's picture, of %d pixels", format, name, c.blend, worst, seen)
				}
				a, ok := f.PickVolume(32, 32, VolumePick{Find: VolumeFindMaximum})
				b, also := g.PickVolume(32, 32, VolumePick{Find: VolumeFindMaximum})
				if ok != also || ok && (!near32(a.Sample, b.Sample, .01) || a.Position.Sub(b.Position).Dot(a.Position.Sub(b.Position)) > 1e-3) {
					t.Errorf("%s, %s, blended %v: picked %v at %v; the mean's is %v at %v", format, name, c.blend, a.Sample, a.Position, b.Sample, b.Position)
				}
			}
		}
	}
}

// Rays through a blended volume leap only where both of its volumes let them,
// and not at all under a transfer function that may show what lies between
// two samples it does not.
func TestVolumeBlendLeapsOnlyClearAir(t *testing.T) {
	size := [3]int{70, 40, 36}
	ball := func(cx int) *Volume {
		data := make([]uint8, size[0]*size[1]*size[2])
		for i := range data {
			x, y, z := i%70-cx, i/70%40-20, i/70/40-18
			data[i] = uint8(max(0, 255-(x*x+y*y+z*z)*4))
		}
		return newTestVolume(t, VolumeGrid{Size: size, Uint8: data})
	}
	from, to := ball(12), ball(56)
	sun := VolumeScattering{Direction: nt3dmath.Vec3{X: 1, Z: 1}, Intensity: 1, SkyIntensity: .3}
	for name, opacity := range map[string][]VolumeOpacityStop{
		"a haze":  {{0, 0}, {1, .8}},
		"a shell": {{0, 0}, {.3, 0}, {.4, .9}, {.5, 0}, {1, 0}},
	} {
		style := VolumeStyle{Mode: VolumeComposite, Range: [2]float32{0, 255}, OpacityLength: 2, Opacity: opacity, Transfer: []VolumeStop{{0, color.RGBA{255, 255, 255, 255}}}, Scattering: sun, Blend: .4}
		s := NewScene()
		_, err := s.SetGeometry("volume", Geometry{Volume: from, VolumeNext: to, VolumeStyle: style})
		check(t, err)
		f, err := s.StillFrame(Camera{Projection: Perspective, Elevation: 20, Azimuth: 70}.Fit(from.Bounds(), 1), 64, 40)
		check(t, err)
		c, ok := newVolumeCaster(&f, &f.Draws[0], 64, 40)
		if !ok || c.scatter.next == nil {
			t.Fatal("no blended caster")
		}
		if want := name == "a shell"; c.scatter.stepping != want {
			t.Errorf("%s: rays kept from leaping: %v, want %v", name, c.scatter.stepping, want)
		}
		stepping := c
		stepping.scatter.stepping = true
		left, right := 0, 0
		for y := range 40 {
			for x := range 64 {
				got, want := c.cast(float32(x)+.5, float32(y)+.5, noDepth), stepping.cast(float32(x)+.5, float32(y)+.5, noDepth)
				if got != want {
					t.Fatalf("%s: pixel %d, %d is %v leaping and %v stepping", name, x, y, got, want)
				}
				if want[3] > .05 && x < 32 {
					left++
				} else if want[3] > .05 {
					right++
				}
			}
		}
		if left < 10 || right < 10 {
			t.Errorf("%s: %d pixels of one ball and %d of the other", name, left, right)
		}
	}
}

// What cannot be blended is an error.
func TestVolumeBlendIsValidated(t *testing.T) {
	from, to, _ := blendPair(t, VolumeUint8, [3]int{12, 10, 8})
	other, _, _ := blendPair(t, VolumeUint8, [3]int{12, 10, 9})
	shorts, _, _ := blendPair(t, VolumeInt16, [3]int{12, 10, 8})
	moved := newTestVolume(t, VolumeGrid{Size: [3]int{12, 10, 8}, Uint8: from.u8, Spacing: from.spacing, Origin: nt3dmath.Vec3{X: 50}})
	sourcedFrom, _ := sourced(t, from, 0)
	for name, g := range map[string]Geometry{
		"a blend toward nothing":      {Volume: from, VolumeStyle: VolumeStyle{Blend: .5}},
		"a blend past the end":        {Volume: from, VolumeNext: to, VolumeStyle: VolumeStyle{Blend: 1.1}},
		"a blend before the start":    {Volume: from, VolumeNext: to, VolumeStyle: VolumeStyle{Blend: -.1}},
		"a next of another size":      {Volume: from, VolumeNext: other},
		"a next of another format":    {Volume: from, VolumeNext: shorts},
		"a next somewhere else":       {Volume: from, VolumeNext: moved},
		"a next that NewVolume":       {Volume: from, VolumeNext: &Volume{}},
		"a volume from a source":      {Volume: sourcedFrom, VolumeNext: from},
		"a next with no volume first": {VolumeNext: to},
	} {
		if err := g.Validate(); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
	}
	if err := (Geometry{Volume: from, VolumeNext: to, VolumeStyle: VolumeStyle{Blend: 1}}).Validate(); err != nil {
		t.Error(err)
	}
}

// PrepareLight leaves a frame nothing of a volume's light to work out, and
// may be called while the volume is drawn.
func TestVolumePrepareLight(t *testing.T) {
	v := fogVolume(t, [3]int{30, 30, 30}, nt3dmath.Vec3{})
	style := evenFog(VolumeScattering{Direction: nt3dmath.Vec3{X: 1, Z: 1}, Intensity: 1, SkyIntensity: 1})
	world := nt3dmath.Translation(nt3dmath.Vec3{X: 3}).Mul(nt3dmath.RotationZ(.7))
	done := make(chan struct{})
	go func() {
		v.PrepareLight(style, world)
		close(done)
	}()
	for waiting := true; waiting; {
		select {
		case <-done:
			waiting = false
		default:
			_, _, f := volumeFrame(t, v, VolumeStyle{}, DefaultCamera(), 8, 8)
			_, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			time.Sleep(time.Millisecond)
		}
	}
	prepared := v.lights.lights[0]
	s, id, _ := volumeFrame(t, v, style, DefaultCamera(), 8, 8)
	check(t, s.SetTransform(id, world))
	f, err := s.StillFrame(DefaultCamera(), 8, 8)
	check(t, err)
	if c, ok := newVolumeCaster(&f, &f.Draws[0], 8, 8); !ok || c.scatter.light != prepared {
		t.Error("the frame worked its light out again")
	}
	var none *Volume
	none.PrepareLight(style, world)
	v.PrepareLight(VolumeStyle{}, world)
}
