// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// NewTextureWithOptions(NoMipmaps / GPUMipmaps), transient CPU upload mips on
// kept textures, and in-place Texture.Update render in parity with Software
// without retaining CPU mip chains or reallocating GPU textures/bind groups.
func TestGPUTextureOptionsAndInPlaceUpdateMatchSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	makeImg := func(c color.NRGBA) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}

	red := makeImg(color.NRGBA{R: 230, G: 50, B: 45, A: 255})
	green := makeImg(color.NRGBA{R: 45, G: 215, B: 85, A: 255})
	blue := makeImg(color.NRGBA{R: 50, G: 110, B: 235, A: 255})

	// 1. Ordinary kept texture: GPU upload must NOT populate tex.mips on CPU!
	keptTex, err := NewTextureWithOptions(red, TextureOptions{KeepCPU: true})
	check(t, err)
	// 2. NoMipmaps texture: uploads level 0 alone (64*64*4 = 16,384 B, not 21,844 B).
	noMipTex, err := NewTextureWithOptions(red, TextureOptions{NoMipmaps: true})
	check(t, err)
	// 3. GPUMipmaps texture: uploads level 0 from CPU and builds mips on GPU.
	gpuMipTex, err := NewTextureWithOptions(blue, TextureOptions{GPUMipmaps: true})
	check(t, err)

	nb, err := session.UploadTexture(noMipTex)
	check(t, err)
	if nb != 64*64*4 {
		t.Fatalf("NoMipmaps UploadTexture bytes = %d, want %d", nb, 64*64*4)
	}
	_, err = session.UploadTexture(keptTex)
	check(t, err)
	if len(keptTex.mips) != 0 || len(keptTex.cutMips) != 0 {
		t.Fatalf("GPU upload retained CPU mip chain on kept texture: mips=%d cutMips=%d", len(keptTex.mips), len(keptTex.cutMips))
	}

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 15, G: 15, B: 20, A: 255}, Lighting: Lighting{Ambient: Ambient{Sky: color.RGBA{255, 255, 255, 255}, Intensity: 1}}})

	quad, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 2.2, Y: 2.2, Z: 2.2},
		Material: &Material{Shading: ShadeUnlit, Texture: noMipTex},
	})
	check(t, err)
	nodeID, err := s.SetGeometry("screen", quad)
	check(t, err)

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	cam := DefaultCamera()

	// Frame 1: renders red.
	f1, err := s.StillFrame(cam, w, h)
	check(t, err)
	check(t, session.Render(f1, target))
	got1 := readHostTarget(t, dev, texTarget, w, h, format, f1.Linear)
	want1 := softwareRender(f1)
	if !closeRGB(at(got1, w/2, h/2), at(want1, w/2, h/2), 4) {
		t.Fatalf("frame 1 center = %v, want %v", at(got1, w/2, h/2), at(want1, w/2, h/2))
	}

	// Update noMipTex in place to green WITHOUT calling SetNodeTexture:
	// GPU overwrites the existing *wgpu.Texture in place and matches Software!
	origPtr := session.g.textures[textureKey{src: noMipTex, aniso: MaxAnisotropy}].tex
	check(t, noMipTex.Update(green))
	f2, err := s.StillFrame(cam, w, h)
	check(t, err)
	check(t, session.Render(f2, target))
	afterPtr := session.g.textures[textureKey{src: noMipTex, aniso: MaxAnisotropy}].tex
	if afterPtr != origPtr {
		t.Fatal("Texture.Update reallocated *wgpu.Texture instead of updating in place")
	}
	got2 := readHostTarget(t, dev, texTarget, w, h, format, f2.Linear)
	want2 := softwareRender(f2)
	if !closeRGB(at(got2, w/2, h/2), at(want2, w/2, h/2), 4) {
		t.Fatalf("frame 2 updated center = %v, want %v", at(got2, w/2, h/2), at(want2, w/2, h/2))
	}

	// Switch node to GPUMipmaps texture viewed slanted/far and compare with Software!
	check(t, s.SetNodeTexture(nodeID, gpuMipTex))
	farCam := DefaultCamera()
	farCam.Distance = 14
	f3, err := s.StillFrame(farCam, w, h)
	check(t, err)
	check(t, session.Render(f3, target))
	got3 := readHostTarget(t, dev, texTarget, w, h, format, f3.Linear)
	want3 := softwareRender(f3)
	if !closeRGB(at(got3, w/2, h/2), at(want3, w/2, h/2), 4) {
		t.Fatalf("GPUMipmaps center = %v, want %v", at(got3, w/2, h/2), at(want3, w/2, h/2))
	}

	// Update GPUMipmaps texture in place during Encode and verify mip chain updates too!
	origGPUMipPtr := session.g.textures[textureKey{src: gpuMipTex, aniso: MaxAnisotropy}].tex
	check(t, gpuMipTex.Update(green))
	f4, err := s.StillFrame(farCam, w, h)
	check(t, err)
	check(t, session.Render(f4, target))
	if session.g.textures[textureKey{src: gpuMipTex, aniso: MaxAnisotropy}].tex != origGPUMipPtr {
		t.Fatal("GPUMipmaps Texture.Update reallocated *wgpu.Texture instead of updating in place")
	}
	got4 := readHostTarget(t, dev, texTarget, w, h, format, f4.Linear)
	want4 := softwareRender(f4)
	if !closeRGB(at(got4, w/2, h/2), at(want4, w/2, h/2), 4) {
		t.Fatalf("GPUMipmaps updated center = %v, want %v", at(got4, w/2, h/2), at(want4, w/2, h/2))
	}
}
