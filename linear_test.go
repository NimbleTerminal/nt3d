// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"math"
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

func TestSRGBRoundTrip(t *testing.T) {
	for i := range 256 {
		if got := encode8(srgbDecode[i]); int(got) != i {
			t.Fatalf("sRGB %d decodes and encodes to %d", i, got)
		}
	}
}

// litPane is a gray pane facing the camera, lit from straight on or at an
// angle whose cosine is cos; with linear light or without.
func litPane(t *testing.T, cos float64, linear bool) color.RGBA {
	t.Helper()
	gray := color.RGBA{200, 200, 200, 255}
	l := oldLight(nt3dmath.Vec3{X: float32(math.Sqrt(1 - cos*cos)), Z: float32(cos)}, .3, linear)
	f := blendScene(t, &l, quad(1, .3, gray, nil, false))
	f.Linear = linear
	return at(softwareRender(f), 40, 40)
}

// Linear light adds as light does: a surface at 60° to the light gets half
// its light in linear terms, brighter on screen than half the encoded
// value; full light, and a surface turned away, look as they did.
func TestLinearLighting(t *testing.T) {
	for _, c := range []struct {
		name string
		cos  float64
	}{{"facing the light", 1}, {"turned away", 0}} {
		if l, e := litPane(t, c.cos, true), litPane(t, c.cos, false); !closeRGB(l, e, 2) {
			t.Errorf("%s: linear %v, encoded %v", c.name, l, e)
		}
	}
	ambient := decodeSRGB(.3)
	want := uint8(encodeSRGB(decodeSRGB(200./255)*(ambient+(1-ambient)*.5))*255 + .5)
	if got := litPane(t, .5, true); !closeRGB(got, color.RGBA{want, want, want, 255}, 1) {
		t.Fatalf("at 60°: %v, want %d", got, want)
	}
	if l, e := litPane(t, .5, true), litPane(t, .5, false); l.R <= e.R+10 {
		t.Fatalf("at 60°, linear %v is not brighter than encoded %v", l, e)
	}
}

// Supersampling averages edges in linear light: a black and white edge
// pixel half covered is encoded half light, not half the encoded value.
func TestShrinkLinear(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range big.Pix {
		big.Pix[i] = 255
	}
	for _, i := range []int{0, 4} { // The top row black.
		big.Pix[i], big.Pix[i+1], big.Pix[i+2] = 0, 0, 0
	}
	if got, want := shrink(big, 2, true).Pix[0], encode8(.5); got != want {
		t.Fatalf("linear average %d, want %d", got, want)
	}
	if got := shrink(big, 2, false).Pix[0]; got != 128 {
		t.Fatalf("encoded average %d, want 128", got)
	}
}

// encode8 and softwareTarget never panic or poison their accumulator on
// non-finite or out-of-range linear light values (on amd64, int(NaN) is
// MinInt64 and indexing srgbEncode without guarding NaN panics).
func TestEncode8AndSoftwareTargetGuardNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	for _, tc := range []struct {
		name string
		in   float32
		want uint8
	}{
		{"NaN", nan, 0},
		{"-Inf", negInf, 0},
		{"+Inf", posInf, 255},
		{"negative", -1, 0},
		{"above one", 2, 255},
	} {
		if got := encode8(tc.in); got != tc.want {
			t.Errorf("encode8(%s) = %d, want %d", tc.name, got, tc.want)
		}
		if got := encodeOpaque8(tc.in); got != tc.want {
			t.Errorf("encodeOpaque8(%s) = %d, want %d", tc.name, got, tc.want)
		}
	}

	for _, linear := range []bool{false, true} {
		dst := softwareTarget{
			img:    image.NewRGBA(image.Rect(0, 0, 2, 2)),
			depth:  []float32{1, 1, 1, 1},
			width:  2,
			height: 2,
			scale:  1,
			linear: linear,
		}
		dst.putWork(0, 0, 0.5, [3]float32{nan, posInf, negInf})
		dst.blend(0, 0, 0.4, [3]float32{nan, nan, nan}, nan)
		dst.add(0, 0, 0.4, [3]float32{nan, nan, nan}, nan)
		for i, v := range dst.acc {
			if math.IsNaN(float64(v)) {
				t.Fatalf("linear=%v: acc[%d] poisoned with NaN", linear, i)
			}
		}
	}
}
