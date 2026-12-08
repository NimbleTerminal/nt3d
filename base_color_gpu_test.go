// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// GPU rendering of SetNodeBaseColor and ApplyBaseColor matches SoftwareRenderer
// across opaque tinting and AlphaTransparent fades, and updates SharedGeometry
// instances after GPUSession.SetReleaseCPU(true) with zero GPU re-uploads.
func TestGPUSetNodeBaseColorMatchesSoftwareAndWorksAfterCPURelease(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	swRenderer := NewSoftwareRenderer()
	defer swRenderer.Close()

	cam := Camera{
		Projection: Orthographic,
		Target:     nt3dmath.Vec3{},
		Distance:   4,
		Azimuth:    -90,
		Xmag:       1.3,
		Ymag:       1.1,
	}

	tex := makeFourBandStripTexture(t)
	panel := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -0.5, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.5, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.5, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: -0.5, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
		},
		UV:      []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Indices: []uint32{0, 3, 1, 1, 3, 2},
		Material: &Material{
			Shading: ShadeUnlit,
			Alpha:   AlphaTransparent,
			Texture: tex,
		},
	}
	sg, err := NewSharedGeometry(panel)
	check(t, err)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 18, G: 24, B: 38, A: 255}})
	leftID, err := s.SetShared("left", sg)
	check(t, err)
	check(t, s.SetTransform(leftID, nt3dmath.Translation(nt3dmath.Vec3{X: -0.62})))
	rightID, err := s.SetShared("right", sg)
	check(t, err)
	check(t, s.SetTransform(rightID, nt3dmath.Translation(nt3dmath.Vec3{X: 0.62})))

	for _, step := range []struct {
		name        string
		left, right color.RGBA
	}{
		{"full-and-half", color.RGBA{R: 255, G: 255, B: 255, A: 255}, color.RGBA{R: 255, G: 255, B: 255, A: 110}},
		{"tinted-and-faded-out", color.RGBA{R: 120, G: 240, B: 180, A: 190}, color.RGBA{R: 255, G: 255, B: 255, A: 0}},
		{"reset", color.RGBA{}, color.RGBA{R: 240, G: 90, B: 180, A: 220}},
	} {
		check(t, s.SetNodeBaseColor(leftID, step.left))
		check(t, s.SetNodeBaseColor(rightID, step.right))
		f, err := s.StillFrame(cam, 96, 72)
		check(t, err)
		gotGPU := renderGPUCopy(t, r, f)
		gotSW, err := swRenderer.Render(f)
		check(t, err)
		assertInteriorMatches(t, step.name, gotGPU, gotSW, 10)
	}

	// Verify per-frame fading after SetReleaseCPU(true) triggers zero GPU uploads.
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	sRel := NewScene()
	sRel.SetLook(Look{Background: color.RGBA{R: 12, G: 16, B: 24, A: 255}})
	sgRel, err := NewSharedGeometry(panel)
	check(t, err)
	aID, err := sRel.SetShared("a", sgRel)
	check(t, err)
	check(t, sRel.SetTransform(aID, nt3dmath.Translation(nt3dmath.Vec3{X: -0.62})))
	bID, err := sRel.SetShared("b", sgRel)
	check(t, err)
	check(t, sRel.SetTransform(bID, nt3dmath.Translation(nt3dmath.Vec3{X: 0.62})))

	const w, h = 64, 64
	_, viewTarget := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	tgt := GPUTarget{Color: viewTarget, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	f0, err := sRel.StillFrame(cam, w, h)
	check(t, err)
	check(t, session.Render(f0, tgt))
	if session.ReleasedCPUBytes() <= 0 {
		t.Fatalf("expected positive ReleasedCPUBytes after initial render, got %d", session.ReleasedCPUBytes())
	}

	session.ResetUploadStats()
	for i := 0; i <= 10; i++ {
		alpha := uint8(255 - i*25)
		check(t, sRel.SetNodeBaseColor(aID, color.RGBA{R: 255, G: 255, B: 255, A: alpha}))
		check(t, sRel.SetNodeBaseColor(bID, color.RGBA{R: 255, G: 180, B: 80, A: 255 - alpha}))
		fi, err := sRel.StillFrame(cam, w, h)
		check(t, err)
		check(t, session.Render(fi, tgt))
	}
	stats := session.UploadStats()
	if stats.EncodeGeometries != 0 || stats.EncodeBytes != 0 {
		t.Fatalf("SetNodeBaseColor re-uploaded GPU data after CPU release: %+v, want 0 uploads", stats)
	}
}
