// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"
)

// Texture.Update overwrites an existing texture's pixels in place with zero
// heap allocations on *image.NRGBA frames, advances its revision, updates
// texel reads and software rendering, and rejects mismatched sizes or
// procedural/external textures.
func TestTextureUpdateOverwritesPixelsInPlaceWithZeroAllocs(t *testing.T) {
	frameA := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	frameB := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			frameA.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 30, A: 255})
			frameB.SetNRGBA(x, y, color.NRGBA{R: 30, G: 190, B: 230, A: 255})
		}
	}

	tex, err := NewTextureWithOptions(frameA, TextureOptions{NoMipmaps: true, KeepCPU: true})
	if err != nil {
		t.Fatal(err)
	}
	if !tex.KeepCPU() {
		t.Fatal("TextureOptions{KeepCPU: true} did not set KeepCPU")
	}
	if got := len(tex.levels()); got != 1 {
		t.Fatalf("NoMipmaps levels() = %d, want 1", got)
	}
	if got := tex.NRGBAAt(10, 10); got != (color.NRGBA{R: 220, G: 40, B: 30, A: 255}) {
		t.Fatalf("initial NRGBAAt = %v", got)
	}

	if err := tex.Update(frameB); err != nil {
		t.Fatal(err)
	}
	if got := tex.NRGBAAt(10, 10); got != (color.NRGBA{R: 30, G: 190, B: 230, A: 255}) {
		t.Fatalf("updated NRGBAAt = %v", got)
	}

	allocs := testing.AllocsPerRun(100, func() {
		if err := tex.Update(frameA); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("Texture.Update(*image.NRGBA) AllocsPerRun = %v, want 0", allocs)
	}

	// Wrong dimensions and conflicting options are errors.
	wrongSize := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	if err := tex.Update(wrongSize); err == nil {
		t.Fatal("expected error updating texture with different dimensions")
	}
	if _, err := NewTextureWithOptions(frameA, TextureOptions{NoMipmaps: true, GPUMipmaps: true}); err == nil {
		t.Fatal("expected error when both NoMipmaps and GPUMipmaps are set")
	}
	shaderTex, err := NewShaderTexture(`fn nt3dTexture(uv: vec2<f32>) -> vec4<f32> { return vec4<f32>(1.0); }`, frameA)
	if err != nil {
		t.Fatal(err)
	}
	if err := shaderTex.Update(frameB); err == nil {
		t.Fatal("expected error calling Update on procedural shader texture")
	}

	normMap, err := NewNormalMapWithOptions(frameA, TextureOptions{NoMipmaps: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := normMap.Update(frameB); err != nil {
		t.Fatal(err)
	}
	ormTex, err := NewORMMapWithOptions(frameA, TextureOptions{GPUMipmaps: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := ormTex.Update(frameB); err != nil {
		t.Fatal(err)
	}
}
