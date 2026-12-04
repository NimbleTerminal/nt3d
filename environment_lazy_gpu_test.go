// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
)

// Rendering with EnvironmentBackgroundOnly (or without any drawn PBR surface)
// uploads only mip level 0 of the panorama without running GGX specular
// prefiltering, and upgrades to the full prefiltered mip chain once a drawn
// PBR surface reflects the environment (or when Environment.Prefilter is called).
func TestGPUBackgroundOnlyEnvironmentSkipsPrefilterAndUpgradesOnDemand(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	envImg := image.NewNRGBA(image.Rect(0, 0, 256, 128))
	for y := range 128 {
		for x := range 256 {
			c := color.NRGBA{R: uint8(40 + y), G: uint8(90 + x/3), B: 210, A: 255}
			if x > 100 && x < 156 && y > 20 && y < 60 {
				c = color.NRGBA{R: 255, G: 245, B: 210, A: 255}
			}
			envImg.SetNRGBA(x, y, c)
		}
	}
	env, err := NewEnvironment(envImg)
	check(t, err)
	if env.isPrefiltered() {
		t.Fatal("NewEnvironment prefiltered specular levels eagerly")
	}

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}

	s := NewScene()
	s.SetLook(Look{
		Background:                color.RGBA{R: 10, G: 12, B: 16, A: 255},
		Environment:               env,
		EnvironmentBackgroundOnly: true,
		Lighting:                  DefaultLighting(),
	})
	phongSphere, err := BuildSphere(Sphere{
		Radius: 0.65, Segments: 20, Rings: 12,
		Color:    color.RGBA{R: 200, G: 180, B: 160, A: 255},
		Material: &Material{Phong: PhongStyle{Specular: 0.4, Shininess: 32}},
	})
	check(t, err)
	sphereID, err := s.SetGeometry("sphere", phongSphere)
	check(t, err)

	// 1. Background-only sky: mip 0 only, no GGX prefiltering.
	fBg, err := s.StillFrame(DefaultCamera(), w, h)
	check(t, err)
	check(t, session.Render(fBg, target))
	if env.isPrefiltered() {
		t.Fatal("EnvironmentBackgroundOnly triggered GGX specular prefiltering")
	}
	if session.g.environmentTexture == nil || session.g.environmentTexture.mips != 1 {
		t.Fatalf("environmentTexture mips = %v, want 1", session.g.environmentTexture)
	}
	gotBg := readHostTarget(t, dev, texTarget, w, h, format, fBg.Linear)
	wantBg := softwareRender(fBg)
	if !closeRGB(at(gotBg, 4, 4), at(wantBg, 4, 4), 3) {
		t.Fatalf("sky corner pixel = %v, want %v", at(gotBg, 4, 4), at(wantBg, 4, 4))
	}

	// 2. Diffuse sky enabled (EnvironmentBackgroundOnly: false), still Phong non-PBR: still mip 0 only!
	look := s.Look()
	look.EnvironmentBackgroundOnly = false
	s.SetLook(look)
	fDiffuse, err := s.StillFrame(DefaultCamera(), w, h)
	check(t, err)
	check(t, session.Render(fDiffuse, target))
	if env.isPrefiltered() || session.g.environmentTexture.mips != 1 {
		t.Fatalf("non-PBR scene triggered specular prefiltering (prefiltered=%v, mips=%d)",
			env.isPrefiltered(), session.g.environmentTexture.mips)
	}

	// 3. Switch sphere to rough PBR: upgrades GPU environment texture to full GGX mip chain and matches software!
	pbrSphere := phongSphere
	pbrSphere.Material = &Material{
		Shading: ShadePBR,
		PBR:     PBRStyle{Metallic: 0.9, Roughness: 0.55},
	}
	check(t, s.SetNodeGeometry(sphereID, pbrSphere))
	fPBR, err := s.StillFrame(DefaultCamera(), w, h)
	check(t, err)
	check(t, session.Render(fPBR, target))
	if !env.isPrefiltered() || session.g.environmentTexture.mips <= 1 {
		t.Fatalf("PBR scene did not upgrade environment mips (prefiltered=%v, mips=%d)",
			env.isPrefiltered(), session.g.environmentTexture.mips)
	}
	gotPBR := readHostTarget(t, dev, texTarget, w, h, format, fPBR.Linear)
	wantPBR := softwareRender(fPBR)
	if !closeRGB(at(gotPBR, w/2, h/2), at(wantPBR, w/2, h/2), 5) {
		t.Fatalf("PBR center pixel = %v, want %v", at(gotPBR, w/2, h/2), at(wantPBR, w/2, h/2))
	}

	// 4. Explicit Environment.Prefilter() precomputes GGX specular mips ahead of first render.
	env2, err := NewEnvironment(envImg)
	check(t, err)
	env2.Prefilter()
	if !env2.isPrefiltered() {
		t.Fatal("Environment.Prefilter did not populate specular mips")
	}
}
