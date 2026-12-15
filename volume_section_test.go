// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// zRamp is a field whose sample at slice k is k: 8 slices of 4×4, a unit
// apart unless spacing says otherwise.
func zRamp(t *testing.T, spacing nt3dmath.Vec3) *Volume {
	t.Helper()
	data := make([]uint8, 4*4*8)
	for i := range data {
		data[i] = uint8(i / 16)
	}
	return newTestVolume(t, VolumeGrid{Size: [3]int{4, 4, 8}, Uint8: data, Spacing: spacing})
}

// encodedFrame is volumeFrame for a frame that works in encoded color, so
// that what a ray returns is what the pixel shows.
func encodedFrame(t *testing.T, v *Volume, style VolumeStyle, camera Camera, w, h int) Frame {
	t.Helper()
	_, _, f := volumeFrame(t, v, style, camera, w, h)
	f.Linear = false
	return f
}

// downZ looks along +z at the middle of a zRamp.
func downZ() Camera {
	return lookAlong(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 2, 100)
}

// A section is drawn at its own depth: the volume in front of it is
// composited over it, the volume behind shows through what it leaves, and
// an opaque one hides what is behind. Which way its plane faces does not
// matter.
func TestVolumeSectionLiesAtItsDepthInTheVolume(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	const haze = 26 // Of 255: each unit of ray absorbs about a tenth.
	a := float64(haze) / 255
	front := math.Pow(1-a, 4) // The ray enters at z = -0.5 and meets the plane at 3.5.
	for _, plane := range []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}, {Normal: nt3dmath.Vec3{Z: -2}, Offset: -7}} {
		style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(haze), Sections: []VolumeSection{{Plane: plane}}}
		f := encodedFrame(t, v, style, downZ(), 16, 16)
		got := castCenter(t, f)
		// White haze in front, then the section's gray: the sample at 3.5 of 0..7.
		want := float32(1 - front + front*.5)
		if !near32(got[0], want, 2e-3) || !near32(got[3], 1, 1e-4) {
			t.Errorf("plane %+v: an opaque section behind four units of haze is %v; want %v, opaque", plane, got, want)
		}
		style.Sections[0].Opacity = .25
		f = encodedFrame(t, v, style, downZ(), 16, 16)
		got = castCenter(t, f)
		// And the four units of haze behind it, through what it leaves.
		want = float32(1 - front + front*.25*.5 + front*.75*(1-front))
		through := float32(front * .75 * front)
		if !near32(got[0], want, 2e-3) || !near32(got[3], 1-through, 2e-3) {
			t.Errorf("plane %+v: a quarter-opaque section in haze is %v; want %v with %v left over", plane, got, want, through)
		}
	}
}

// A section divides a maximum intensity projection: the largest sample in
// front of it is drawn over it, and the largest behind shows through what
// the two leave. SectionOpacity is a section on the first clip plane.
func TestVolumeSectionDividesAMaximumProjection(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	style := VolumeStyle{Sections: []VolumeSection{{Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}, Opacity: .5}}}
	f := encodedFrame(t, v, style, downZ(), 16, 16)
	got := castCenter(t, f)
	// In front the maximum is nearly 3.5 of 7, half opaque white; then the
	// section, half gray and half opaque; then the 7 behind, opaque white.
	if want := float32(.5 + .5*.5*.5 + .5*.5*1); !near32(got[0], want, .02) || !near32(got[3], 1, 1e-4) {
		t.Errorf("a section across a maximum projection is %v; want %v, opaque", got, want)
	}
	clip := []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}}
	short := VolumeStyle{Clip: clip, SectionOpacity: .5}
	long := VolumeStyle{Clip: clip, Sections: []VolumeSection{{Plane: clip[0], Opacity: .5}}}
	fs := encodedFrame(t, v, short, downZ(), 16, 16)
	fl := encodedFrame(t, v, long, downZ(), 16, 16)
	if a, b := castCenter(t, fs), castCenter(t, fl); a != b || !near32(a[0], .5*.5+.5, 1e-3) {
		t.Errorf("SectionOpacity draws %v, a section on the first clip plane %v; want both %v", a, b, .75)
	}
}

// A section with a thickness shows the samples along each ray across its
// slab, by their largest, smallest or mean; the thickness is in local
// units along the plane's normal, whatever the normal's length and the
// grid's spacing.
func TestVolumeSectionSlabProjectsAcrossItsThickness(t *testing.T) {
	for name, c := range map[string]struct {
		spacing    nt3dmath.Vec3
		plane      VolumeClip
		thickness  float32
		lo, hi, of float32 // The slab's ends, and the ramp's top, in samples.
	}{
		"unit spacing":       {nt3dmath.Vec3{}, VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 2}, 3, 2, 5, 7},
		"a longer normal":    {nt3dmath.Vec3{}, VolumeClip{Normal: nt3dmath.Vec3{Z: 4}, Offset: 8}, 3, 2, 5, 7},
		"a backward normal":  {nt3dmath.Vec3{}, VolumeClip{Normal: nt3dmath.Vec3{Z: -1}, Offset: -5}, 3, 2, 5, 7},
		"slices 2.5 apart":   {nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}, VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 5}, 7.5, 2, 5, 7},
		"beyond the field":   {nt3dmath.Vec3{}, VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 6}, 30, 6, 7.5, 7},
		"a thin slab's mean": {nt3dmath.Vec3{}, VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3}, .25, 3, 3.25, 7},
	} {
		v := zRamp(t, c.spacing)
		for slab, want := range map[VolumeSlab]float32{VolumeSlabMax: c.hi, VolumeSlabMin: c.lo, VolumeSlabMean: (c.lo + c.hi) / 2} {
			style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Range: [2]float32{0, 7},
				Sections: []VolumeSection{{Plane: c.plane, Thickness: c.thickness, Slab: slab}}}
			f := encodedFrame(t, v, style, downZ(), 16, 16)
			got := castCenter(t, f)
			// Samples are taken at the middles of steps of half a unit at
			// most, and the field stops changing past its last sample at 7.
			want = min(want, c.of)
			if !near32(got[0]*c.of, want, .26) || got[3] != 1 {
				t.Errorf("%s, slab %d: shows sample %v; want about %v", name, slab, got[0]*c.of, want)
			}
		}
	}
}

// A facing plane is square to the view wherever the camera is and however
// the node is placed, through the middle of the volume's bounds at offset
// zero: it draws what the fixed plane Resolve gives for that view draws.
func TestVolumeFacingPlaneFollowsTheCamera(t *testing.T) {
	v := testPhantom(t, VolumeUint8, [3]int{40, 30, 24}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	renderer := NewSoftwareRenderer()
	for _, camera := range []Camera{
		DefaultCamera().Fit(v.Bounds(), 1),
		Camera{Projection: Perspective, Elevation: -30, Azimuth: 200}.Fit(v.Bounds(), 1),
	} {
		for _, transform := range []nt3dmath.Mat4{nt3dmath.Identity(), nt3dmath.RotationZ(.6).Mul(nt3dmath.RotationX(-.4)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: .9, Y: .9, Z: .9}))} {
			facing := VolumeClip{Facing: true, Offset: 2}
			style := func(p VolumeClip) VolumeStyle {
				return VolumeStyle{Mode: VolumeComposite, Clip: []VolumeClip{p}, Sections: []VolumeSection{{Plane: p}}}
			}
			s, id, _ := volumeFrame(t, v, style(facing), camera, 64, 64)
			check(t, s.SetTransform(id, transform))
			f, err := s.StillFrame(camera, 64, 64)
			check(t, err)
			toward, ok := f.VolumeView(id)
			if !ok {
				t.Fatal("the frame has no view direction for the volume's node")
			}
			fixed := facing.Resolve(v.Bounds(), toward)
			if fixed.Facing || !near32(fixed.Normal.Dot(fixed.Normal), 1, 1e-4) {
				t.Fatalf("a facing plane resolves to %+v", fixed)
			}
			center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
			if got := fixed.Normal.Dot(center) - fixed.Offset; !near32(got, -2, 1e-3) {
				t.Errorf("the resolved plane is %v from the bounds' center; want 2 beyond it", -got)
			}
			want, err := renderer.Render(f)
			check(t, err)
			check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: style(fixed)}))
			f2, err := s.StillFrame(camera, 64, 64)
			check(t, err)
			got, err := renderer.Render(f2)
			check(t, err)
			if !bytes.Equal(pix(want), pix(got)) {
				t.Errorf("a facing plane draws another picture than the plane it resolves to")
			}
			// The section fills the cut face: the middle of the picture is opaque gray.
			if c := castCenter(t, f); transform == nt3dmath.Identity() && (c[3] != 1 || c[0] != c[1] || c[1] != c[2]) {
				t.Errorf("the middle of a facing section is %v; want opaque gray", c)
			}
		}
	}
}

// A section has a window, a tint and a coloring of its own: its Range maps
// its gray apart from the style's, Color tints it, and Transfer takes the
// transfer function's color without its opacity. Gray is display gray: a
// sample half way up the window is a half-gray pixel whether the frame
// works in linear light or not.
func TestVolumeSectionWindowTintAndColor(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	transfer := []VolumeStop{{0, color.RGBA{255, 0, 0, 0}}, {1, color.RGBA{0, 0, 255, 0}}}
	base := VolumeStyle{Mode: VolumeComposite, Transfer: transfer, Clip: []VolumeClip{plane}}
	renderer := NewSoftwareRenderer()
	middle := func(sec VolumeSection, linear bool) color.RGBA {
		t.Helper()
		style := base
		style.Sections = []VolumeSection{sec}
		_, _, f := volumeFrame(t, v, style, downZ(), 16, 16)
		f.Linear = linear
		img, err := renderer.Render(f)
		check(t, err)
		return color.RGBAModel.Convert(img.At(8, 8)).(color.RGBA)
	}
	for _, linear := range []bool{false, true} {
		if c := middle(VolumeSection{Plane: plane}, linear); gap(int(c.R)-128) > 1 || c.R != c.G || c.G != c.B {
			t.Errorf("linear %v: a sample half way up the range is %v; want half gray", linear, c)
		}
		if c := middle(VolumeSection{Plane: plane, Range: [2]float32{3, 5}}, linear); gap(int(c.R)-64) > 1 {
			t.Errorf("linear %v: 3.5 in a window of 3..5 is %v; want a quarter gray", linear, c)
		}
		if c := middle(VolumeSection{Plane: plane, Range: [2]float32{5, 3}}, linear); gap(int(c.R)-191) > 1 {
			t.Errorf("linear %v: 3.5 in an inverted window is %v; want three quarters gray", linear, c)
		}
		if c := middle(VolumeSection{Plane: plane, Color: color.RGBA{255, 128, 0, 255}}, linear); gap(int(c.R)-128) > 1 || gap(int(c.G)-64) > 1 || c.B != 0 {
			t.Errorf("linear %v: an orange tint of half gray is %v; want (128, 64, 0)", linear, c)
		}
	}
	// Half way from red to blue, as encoded, and opaque though the
	// transfer function is transparent throughout.
	if c := middle(VolumeSection{Plane: plane, Transfer: true}, false); gap(int(c.R)-128) > 2 || c.G != 0 || gap(int(c.B)-128) > 2 {
		t.Errorf("a section colored by the transfer function is %v; want half red, half blue", c)
	}
}

// Several sections are drawn at once, each at its depth: where two cross,
// the nearer hides the farther.
func TestVolumeSectionsCross(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	red, green := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Range: [2]float32{-7, 7}, Sections: []VolumeSection{
		{Plane: VolumeClip{Normal: nt3dmath.Vec3{X: 1, Z: 1}, Offset: 5}, Color: red, Range: [2]float32{-100, -99}},
		{Plane: VolumeClip{Normal: nt3dmath.Vec3{X: -1, Z: 1}, Offset: 2}, Color: green, Range: [2]float32{-100, -99}},
	}}
	_, _, f := volumeFrame(t, v, style, downZ(), 64, 64)
	// The red plane is z = 5 - x and the green z = 2 + x: red is nearer
	// where x > 1.5, which this camera, whose right is -x, has on its left.
	left, right := castAt(t, f, 16, 32), castAt(t, f, 48, 32)
	if left != ([4]float32{1, 0, 0, 1}) || right != ([4]float32{0, 1, 0, 1}) {
		t.Errorf("crossing sections show %v on the left and %v on the right; want red, then green", left, right)
	}
}

// A style's sections are checked with the rest of it.
func TestVolumeSectionsAreValidated(t *testing.T) {
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}}
	nan := float32(math.NaN())
	for name, style := range map[string]VolumeStyle{
		"too many":                    {Sections: make([]VolumeSection, MaxVolumeSections+1)},
		"too many with the short":     {Clip: []VolumeClip{plane}, SectionOpacity: 1, Sections: []VolumeSection{{Plane: plane}, {Plane: plane}, {Plane: plane}, {Plane: plane}}},
		"no normal":                   {Sections: []VolumeSection{{}}},
		"opacity above one":           {Sections: []VolumeSection{{Plane: plane, Opacity: 1.5}}},
		"negative thickness":          {Sections: []VolumeSection{{Plane: plane, Thickness: -1}}},
		"a thickness not a number":    {Sections: []VolumeSection{{Plane: plane, Thickness: nan}}},
		"an unknown slab":             {Sections: []VolumeSection{{Plane: plane, Slab: 9}}},
		"a range of no width":         {Sections: []VolumeSection{{Plane: plane, Range: [2]float32{4, 4}}}},
		"a clip plane's offset":       {Clip: []VolumeClip{{Facing: true, Offset: nan}}},
		"a clip plane with no normal": {Clip: []VolumeClip{{}}},
	} {
		if name == "too many" {
			for i := range style.Sections {
				style.Sections[i].Plane = plane
			}
		}
		if err := style.validate(); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
	}
	good := VolumeStyle{Clip: []VolumeClip{{Facing: true}}, Sections: []VolumeSection{{Plane: VolumeClip{Facing: true, Offset: -3}, Thickness: 2, Slab: VolumeSlabMax, Transfer: true}}}
	if err := good.validate(); err != nil {
		t.Errorf("facing planes and a slab: %v", err)
	}
}

// pix is a rendered picture's bytes.
func pix(img image.Image) []byte {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba.Pix
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out.Pix
}
