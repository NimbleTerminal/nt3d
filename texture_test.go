// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func testTexture(t *testing.T, c color.RGBA) *Texture {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, c)
		}
	}
	tex, err := NewTexture(img)
	if err != nil {
		t.Fatal(err)
	}
	return tex
}
func TestTextureOwnershipAndValidation(t *testing.T) {
	src := image.NewNRGBA(image.Rect(5, -3, 7, -1))
	colors := []color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 255, 255}}
	for i, c := range colors {
		src.SetNRGBA(5+i%2, -3+i/2, c)
	}
	tex, err := NewTexture(src)
	if err != nil {
		t.Fatal(err)
	}
	src.SetNRGBA(5, -3, color.NRGBA{})
	if tex.Bounds() != image.Rect(0, 0, 2, 2) || tex.At(0, 0) != (color.RGBA{255, 0, 0, 255}) {
		t.Fatal("snapshot bounds or ownership")
	}
	for i, uv := range []UV{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		if got := tex.sample(uv); got != colors[i] {
			t.Fatal("orientation", uv, got)
		}
	}
	if got := tex.sample(UV{.5, .5}); got != (color.NRGBA{128, 128, 128, 255}) {
		t.Fatal("bilinear", got)
	}
	if tex.sample(UV{-2, 3}) != tex.sample(UV{0, 1}) {
		t.Fatal("clamp")
	}
	var nilImage *image.RGBA
	for _, src := range []image.Image{nil, nilImage, image.NewRGBA(image.Rect(0, 0, 0, 1))} {
		if _, err := NewTexture(src); err == nil {
			t.Fatal("accepted invalid image")
		}
	}
}

// Alpha is kept, straight, for cutout materials; At reports it premultiplied,
// as image.Image requires.
func TestTextureKeepsAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	src.SetNRGBA(0, 0, color.NRGBA{200, 100, 50, 255})
	src.SetNRGBA(1, 0, color.NRGBA{200, 100, 50, 0})
	tex, err := NewTexture(src)
	check(t, err)
	if got := tex.sample(UV{0, 0}); got != (color.NRGBA{200, 100, 50, 255}) {
		t.Fatal(got)
	}
	if got := tex.sample(UV{1, 0}); got.A != 0 || got.R != 200 {
		t.Fatal("straight alpha lost", got)
	}
	if got := tex.sample(UV{.5, 0}); got.A < 120 || got.A > 135 {
		t.Fatal("alpha not filtered", got)
	}
	if tex.At(1, 0) != (color.RGBA{}) || tex.At(0, 0) != (color.RGBA{200, 100, 50, 255}) {
		t.Fatal("At not premultiplied", tex.At(1, 0))
	}
}

// Huge finite repeating UVs, non-finite UVs, non-finite LODs, and extreme
// anisotropic footprints must always return finite in-range samples without
// overflowing int64 or panicking.
func TestTextureSampleLargeAndNonFiniteUVsStayFinite(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			src.SetNRGBA(x, y, color.NRGBA{uint8(40 + x*50), uint8(30 + y*50), 180, 200})
		}
	}
	tex, err := NewTextureWithOptions(src, TextureOptions{KeepCPU: true})
	check(t, err)

	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	uvs := []UV{
		{1e30, 1e30},
		{-1e30, 1e30},
		{math.MaxFloat32, -math.MaxFloat32},
		{nan, nan},
		{posInf, negInf},
		{-1e-20, 0.5},
	}
	for _, repeat := range []bool{false, true} {
		for _, uv := range uvs {
			for _, lod := range []float32{0, 1, nan, posInf, negInf} {
				c := tex.sampleLinearLayer(0, uv, repeat, lod, false)
				for k, v := range c {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < -1e-5 || v > 1+1e-5 {
						t.Fatalf("sampleLinearLayer(uv=%v, repeat=%v, lod=%v)[%d] = %v", uv, repeat, lod, k, v)
					}
				}
			}
			c := tex.sampleFootprintLayer(0, uv, UV{uv.U + 1e30, uv.V + 1e-10}, UV{uv.U, uv.V + 1e-10}, repeat, 8)
			for k, v := range c {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < -1e-5 || v > 1+1e-5 {
					t.Fatalf("sampleFootprintLayer(uv=%v, repeat=%v)[%d] = %v", uv, repeat, k, v)
				}
			}
			_ = tex.sampleWrap(uv, repeat)
		}
	}

	// HDR / lightmap sampling with huge or non-finite UV and LOD stays finite.
	hdr := hdrImage{
		width:  2,
		height: 2,
		pix:    []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
	}
	for _, uv := range uvs {
		c := sampleHDRImg(hdr, uv.U, uv.V)
		for k, v := range c {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("sampleHDRImg(uv=%v)[%d] = %v", uv, k, v)
			}
		}
		for _, lod := range []float32{0, nan, posInf, negInf} {
			c := sampleLightMapLevels([]hdrImage{hdr, hdr}, uv, lod)
			for k, v := range c {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatalf("sampleLightMapLevels(uv=%v, lod=%v)[%d] = %v", uv, lod, k, v)
				}
			}
		}
	}
}

// sample uses the same texel-center convention as a bilinear clamp-to-edge
// sampler, filtering straight alpha as the GPU does.
func (t *Texture) sample(uv UV) color.NRGBA { return t.sampleWrap(uv, false) }
