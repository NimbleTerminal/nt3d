// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// slope is a field that rises steadily along a direction of local space:
// its sample at local p is 100 + rise·(p·along), on a grid of any spacing.
func slope(t *testing.T, size [3]int, spacing, along nt3dmath.Vec3, rise float32) *Volume {
	t.Helper()
	data := make([]float32, size[0]*size[1]*size[2])
	for k := range size[2] {
		for j := range size[1] {
			for i := range size[0] {
				p := nt3dmath.Vec3{X: float32(i) * spacing.X, Y: float32(j) * spacing.Y, Z: float32(k) * spacing.Z}
				data[i+size[0]*(j+size[1]*k)] = 100 + rise*p.Dot(along)
			}
		}
	}
	return newTestVolume(t, VolumeGrid{Size: size, Float32: data, Spacing: spacing})
}

// lightCast is what a white haze of a volume adds to the middle of a frame
// seen from far along a direction, in encoded color: its brightness is
// then its shading, times the haze's coverage.
func lightCast(t *testing.T, v *Volume, light VolumeLighting, toward nt3dmath.Vec3, transform nt3dmath.Mat4) (brightness, coverage float32) {
	t.Helper()
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(40), Range: [2]float32{0, 200}, Lighting: light}
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	up := nt3dmath.Vec3{Y: 1}
	if abs(toward.Normalize().Y) > .9 {
		up = nt3dmath.Vec3{X: 1}
	}
	camera := lookAlong(transform.Point(center).Sub(toward.Normalize().Scale(200)), toward, up, 1, 400)
	s, id, _ := volumeFrame(t, v, style, camera, 9, 9)
	check(t, s.SetTransform(id, transform))
	f, err := s.StillFrame(camera, 9, 9)
	check(t, err)
	f.Linear = false
	got := castCenter(t, f)
	if got[3] <= 0 {
		return 0, 0
	}
	return got[0] / got[3], got[3]
}

// A lit volume is shaded by the field's gradient: fully where the gradient
// faces the light, either way, and not at all where it is square to it,
// with the light at the camera or fixed in the scene. The gradient allows
// for spacing: on a grid four times as coarse along one axis, a field that
// rises along a diagonal of local space is lit as one that does, and not
// as its samples' differences alone would have it. A node's turning turns
// the gradient with it, while a light fixed in the scene stays.
func TestVolumeLightingFollowsTheGradient(t *testing.T) {
	diagonal := nt3dmath.Vec3{X: 1, Z: 1}.Normalize()
	across := nt3dmath.Vec3{X: 1, Z: -1}.Normalize()
	// A rise of 2 a unit is 1/100 of the range of 200: lit in full.
	head := VolumeLighting{Diffuse: 1, Edge: .01}
	for name, c := range map[string]struct {
		spacing nt3dmath.Vec3
		along   nt3dmath.Vec3
	}{
		"a cubic grid":          {nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, diagonal},
		"slices four apart":     {nt3dmath.Vec3{X: 1, Y: 1, Z: 4}, diagonal},
		"columns a third apart": {nt3dmath.Vec3{X: 1. / 3, Y: 1, Z: 1}, diagonal},
		"along an axis":         {nt3dmath.Vec3{X: 1, Y: 2, Z: 3}, nt3dmath.Vec3{Y: 1}},
	} {
		v := slope(t, [3]int{24, 12, 12}, c.spacing, c.along, 2)
		square := c.along.Cross(nt3dmath.Vec3{X: .3, Y: .5, Z: .8}).Normalize()
		half := c.along.Add(square.Scale(float32(math.Sqrt(3)))).Normalize() // 60 degrees from the gradient.
		for view, want := range map[nt3dmath.Vec3]float32{c.along: 1, c.along.Scale(-1): 1, square: 0, half: .5} {
			if got, _ := lightCast(t, v, head, view, nt3dmath.Identity()); !near32(got, want, .02) {
				t.Errorf("%s: seen along %v with the light at the camera, the shading is %v; want %v", name, view, got, want)
			}
		}
		// A light fixed in the scene, seen from anywhere.
		fixed := VolumeLighting{Diffuse: 1, Edge: .01, Direction: half.Scale(3)}
		for _, view := range []nt3dmath.Vec3{c.along, square, half} {
			if got, _ := lightCast(t, v, fixed, view, nt3dmath.Identity()); !near32(got, .5, .02) {
				t.Errorf("%s: lit from 60 degrees off the gradient and seen along %v, the shading is %v; want 0.5", name, view, got)
			}
		}
	}
	// Turned a quarter about y, the diagonal gradient points across.
	v := slope(t, [3]int{16, 12, 16}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2}, diagonal, 2)
	quarter := nt3dmath.RotationY(math.Pi / 2)
	turned := quarter.Direction(diagonal)
	fixed := VolumeLighting{Diffuse: 1, Edge: .01, Direction: diagonal}
	if got, _ := lightCast(t, v, fixed, across, nt3dmath.Identity()); !near32(got, 1, .02) {
		t.Errorf("lit along its gradient, the shading is %v; want 1", got)
	}
	if got, _ := lightCast(t, v, fixed, across, quarter); !near32(got, abs(turned.Dot(diagonal)), .02) {
		t.Errorf("turned a quarter under the same light, the shading is %v; want %v", got, abs(turned.Dot(diagonal)))
	}
	// A node's scale stretches the volume and, where it is uneven, tilts
	// the surfaces the field is level along: the light meets them as they
	// then lie.
	stretch := nt3dmath.Scaling(nt3dmath.Vec3{X: 1, Y: 1, Z: 3})
	tilted := nt3dmath.Vec3{X: 1, Z: 1. / 3}.Normalize() // The gradient, through the inverse transpose.
	if got, _ := lightCast(t, v, head, tilted, stretch); !near32(got, 1, .02) {
		t.Errorf("stretched three times along z and seen along its tilted gradient, the shading is %v; want 1", got)
	}
}

// Shading is by how steep the field is: full at Edge and beyond, in
// proportion below it, and none where the field is level, which is drawn
// as it is unlit. The field's edge is no exception: a slope two samples
// thick is lit as a thick one. GradientOpacity thins what is level.
// Ambient is shown whatever the light, a highlight is added where the
// surface mirrors the light, and a maximum projection is not lit.
func TestVolumeLightingByHowSteep(t *testing.T) {
	x := nt3dmath.Vec3{X: 1}
	z := nt3dmath.Vec3{Z: 1}
	one := nt3dmath.Vec3{X: 1, Y: 1, Z: 1}
	level := slope(t, [3]int{12, 12, 12}, one, x, 0)
	steep := slope(t, [3]int{12, 12, 12}, one, x, 2) // 1/100 of the range of 200 a unit.
	dark := VolumeLighting{Diffuse: 1, Edge: .01}
	if got, _ := lightCast(t, level, dark, z, nt3dmath.Identity()); !near32(got, 1, 1e-3) {
		t.Errorf("a level field under a light square to nothing is shaded %v; want 1, as unlit", got)
	}
	// Seen square to its gradient, a slope is dark by how steep it is.
	for edge, want := range map[float32]float32{.01: 0, .005: 0, .02: .5, .04: .75} {
		if got, _ := lightCast(t, steep, VolumeLighting{Diffuse: 1, Edge: edge}, z, nt3dmath.Identity()); !near32(got, want, .02) {
			t.Errorf("a slope of 0.01 with an edge of %v is shaded %v; want %v", edge, got, want)
		}
	}
	thin := slope(t, [3]int{12, 12, 2}, one, z, 2)
	if got, _ := lightCast(t, thin, dark, x, nt3dmath.Identity()); !near32(got, 0, .02) {
		t.Errorf("a slope two samples thick, seen square to its gradient, is shaded %v; want 0", got)
	}
	one1 := slope(t, [3]int{12, 12, 1}, one, x, 2)
	if got, _ := lightCast(t, one1, dark, z, nt3dmath.Identity()); !near32(got, 0, .02) {
		t.Errorf("a single slice's slope across it is shaded %v; want 0", got)
	}

	_, whole := lightCast(t, level, VolumeLighting{}, z, nt3dmath.Identity())
	if _, got := lightCast(t, level, VolumeLighting{GradientOpacity: 1}, z, nt3dmath.Identity()); got != 0 && !near32(got, 0, 1e-4) {
		t.Errorf("a level field with gradient opacity covers %v; want nothing", got)
	}
	if _, got := lightCast(t, level, VolumeLighting{GradientOpacity: .5}, z, nt3dmath.Identity()); !(got > .2*whole && got < .8*whole) {
		t.Errorf("a level field with half gradient opacity covers %v of an unlit %v", got, whole)
	}
	_, lit := lightCast(t, steep, VolumeLighting{GradientOpacity: 1, Edge: .01}, z, nt3dmath.Identity())
	if _, unlit := lightCast(t, steep, VolumeLighting{}, z, nt3dmath.Identity()); !near32(lit, unlit, 1e-3) {
		t.Errorf("a slope as steep as the edge covers %v with gradient opacity; want %v, as without", lit, unlit)
	}

	if got, _ := lightCast(t, steep, VolumeLighting{Ambient: .3, Diffuse: .6, Edge: .01}, z, nt3dmath.Identity()); !near32(got, .3, .02) {
		t.Errorf("square to the light, with ambient 0.3: %v", got)
	}
	plain, _ := lightCast(t, steep, VolumeLighting{Ambient: .3, Diffuse: .6, Edge: .01}, x, nt3dmath.Identity())
	shiny, _ := lightCast(t, steep, VolumeLighting{Ambient: .3, Diffuse: .6, Specular: .25, Edge: .01}, x, nt3dmath.Identity())
	if !near32(plain, .9, .02) || !near32(shiny, 1.15, .02) {
		t.Errorf("facing the light: %v without a highlight and %v with one; want 0.9 and 1.15", plain, shiny)
	}
	if off, _ := lightCast(t, steep, VolumeLighting{Ambient: .3, Diffuse: .6, Specular: .25, Edge: .01}, nt3dmath.Vec3{X: 1, Z: 1}, nt3dmath.Identity()); off > .3+.6*.72 {
		t.Errorf("45 degrees off the mirror direction the highlight still adds: %v", off)
	}

	style := VolumeStyle{Lighting: VolumeLighting{Diffuse: 1, Specular: 1}}
	_, _, f := volumeFrame(t, steep, style, DefaultCamera().Fit(steep.Bounds(), 1), 24, 24)
	_, _, g := volumeFrame(t, steep, VolumeStyle{}, DefaultCamera().Fit(steep.Bounds(), 1), 24, 24)
	if castCenter(t, f) != castCenter(t, g) {
		t.Error("lighting changed a maximum intensity projection")
	}
}

// Opacity stops give opacity apart from color, a section transfer function
// colors sections apart from the volume, and Evaluate gives the color and
// opacity of a sample as the renderers map it.
func TestVolumeOpacityAndSectionTransferFunctions(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	style := VolumeStyle{
		Mode:     VolumeComposite,
		Range:    [2]float32{0, 7},
		Transfer: []VolumeStop{{0, color.RGBA{255, 0, 0, 255}}, {1, color.RGBA{0, 0, 255, 255}}},
		Opacity:  []VolumeOpacityStop{{.25, 0}, {.75, 1}},
	}
	for sample, want := range map[float32]color.NRGBA{
		0:    {255, 0, 0, 0},
		1.75: {191, 0, 64, 0},
		3.5:  {128, 0, 128, 128},
		5.25: {64, 0, 191, 255},
		7:    {0, 0, 255, 255},
		-9:   {255, 0, 0, 0},
		99:   {0, 0, 255, 255},
	} {
		got := style.Evaluate(v, sample)
		for k, pair := range [4][2]uint8{{got.R, want.R}, {got.G, want.G}, {got.B, want.B}, {got.A, want.A}} {
			if gap(int(pair[0])-int(pair[1])) > 1 {
				t.Errorf("a sample of %v evaluates to %v; want %v (channel %d)", sample, got, want, k)
			}
		}
	}
	if got := (VolumeStyle{}).Evaluate(v, 3.5); got != (color.NRGBA{255, 255, 255, 128}) {
		t.Errorf("the zero style evaluates the middle of the range to %v", got)
	}
	// The ray meets nothing opaque until a quarter of the way up the ramp.
	f := encodedFrame(t, v, style, downZ(), 16, 16)
	if hit, ok := f.PickVolume(8, 8, VolumePick{Find: VolumeFindOpacity, Threshold: .01}); !ok || hit.Grid.Z < 1.75 || hit.Grid.Z > 2.6 {
		t.Errorf("the first opacity is met at slice %v; want just past 1.75", hit.Grid.Z)
	}
	// A section colored by its own function, the volume by the style's.
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	style.Clip = []VolumeClip{plane}
	style.Sections = []VolumeSection{{Plane: plane, Transfer: true}}
	style.SectionTransfer = []VolumeStop{{0, color.RGBA{0, 0, 0, 255}}, {1, color.RGBA{0, 255, 0, 255}}}
	f = encodedFrame(t, v, style, downZ(), 16, 16)
	if got := castCenter(t, f); !near32(got[1], .5, 5e-3) || got[0] != 0 || got[2] != 0 || got[3] != 1 {
		t.Errorf("a section with a transfer function of its own is %v; want half green", got)
	}
	style.SectionTransfer = nil
	f = encodedFrame(t, v, style, downZ(), 16, 16)
	if got := castCenter(t, f); !near32(got[0], .5, 5e-3) || !near32(got[2], .5, 5e-3) {
		t.Errorf("a section colored by the style's transfer function is %v; want half red, half blue", got)
	}

	nan := float32(math.NaN())
	for name, bad := range map[string]VolumeStyle{
		"opacity above one":        {Opacity: []VolumeOpacityStop{{0, 2}}},
		"opacity values backward":  {Opacity: []VolumeOpacityStop{{.5, 0}, {.2, 1}}},
		"too many opacity stops":   {Opacity: make([]VolumeOpacityStop, MaxVolumeStops+1)},
		"section stops backward":   {SectionTransfer: []VolumeStop{{Value: .5}, {Value: .2}}},
		"negative diffuse":         {Lighting: VolumeLighting{Diffuse: -1}},
		"a light not a number":     {Lighting: VolumeLighting{Diffuse: 1, Direction: nt3dmath.Vec3{X: nan}}},
		"gradient opacity above 1": {Lighting: VolumeLighting{GradientOpacity: 1.5}},
		"a negative edge":          {Lighting: VolumeLighting{Diffuse: 1, Edge: -1}},
	} {
		if err := bad.validate(); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
		if got := bad.Evaluate(v, 1); got != (color.NRGBA{}) {
			t.Errorf("%s: an invalid style evaluates to %v", name, got)
		}
	}
}
