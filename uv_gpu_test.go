// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// GPU rendering of Material.UV (SetNodeUV, ApplyUV, ApplyMaterial) matches
// software rendering across repeating scrolling strips, scaled/mirrored normal
// maps, independent NormalUVs, cutout shadows, cutout outlines and creases, OIT
// transparency, and GPU RequestPick, while uploading zero mesh buffers across
// per-frame scrolls even after SetReleaseCPU(true) frees CPU mesh slices.
func TestGPUUVTransformMatchesSoftwareAndZeroUploads(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	sw := NewSoftwareRenderer()
	defer sw.Close()

	stripTex := makeFourBandStripTexture(t)
	cutTex := makeHalfCutoutTexture(t)
	nm := makeAsymmetricNormalMap(t)

	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{},
		Distance:   3.2,
		Azimuth:    90,
		Elevation:  8,
		FOV:        45,
	}

	lighting := Lighting{
		Ambient: Ambient{Sky: color.RGBA{75, 85, 100, 255}, Ground: color.RGBA{25, 25, 30, 255}},
		Lights: []Light{
			{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.35, Y: -0.82, Z: -0.42}, Color: color.RGBA{255, 245, 230, 255}, Intensity: 1.2, Shadows: true},
		},
	}

	// 1. Parity across normal-mapped mirrored UVs (with generated vertex tangents),
	// independent NormalUV, cutout shadow + outline + crease, and OIT transparency.
	cases := []struct {
		name        string
		mat         *Material
		indepNormUV bool
		outline     OutlineStyle
		oit         bool
	}{
		{
			name: "scrolled-strip",
			mat: &Material{
				Shading: ShadeUnlit,
				Texture: stripTex,
				Repeat:  true,
				UV:      UVStyle{OffsetU: 0.375, OffsetV: 0.25, ScaleU: 0.5, ScaleV: 2.0},
			},
		},
		{
			name: "mirrored-normal-map",
			mat: &Material{
				Shading: ShadePBR,
				Texture: stripTex,
				Repeat:  true,
				Normal:  NormalStyle{Map: nm, Strength: 0.9, Repeat: true},
				PBR:     PBRStyle{Roughness: 0.35},
				UV:      UVStyle{OffsetU: 0.25, ScaleU: -1.0, ScaleV: 1.0},
			},
		},
		{
			name:        "independent-normal-uv",
			indepNormUV: true,
			mat: &Material{
				Shading: ShadePBR,
				Texture: stripTex,
				Repeat:  true,
				Normal:  NormalStyle{Map: nm, Strength: 0.9, Repeat: true},
				PBR:     PBRStyle{Roughness: 0.35},
				UV:      UVStyle{OffsetU: 0.5, ScaleU: 0.5},
			},
		},
		{
			name:    "cutout-shadow-outline-crease",
			outline: OutlineStyle{Width: 2, Crease: 30, Color: color.RGBA{15, 20, 30, 255}},
			mat: &Material{
				Shading: ShadePhong,
				Alpha:   AlphaCutout,
				Texture: cutTex,
				Repeat:  true,
				UV:      UVStyle{OffsetU: 0.5},
			},
		},
		{
			name: "oit-transparent-scroll",
			oit:  true,
			mat: &Material{
				Shading:   ShadeUnlit,
				Alpha:     AlphaTransparent,
				BaseColor: color.RGBA{255, 255, 255, 190},
				Texture:   stripTex,
				Repeat:    true,
				UV:        UVStyle{OffsetU: 0.625, ScaleU: 0.5},
			},
		},
	}

	for _, tc := range cases {
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{18, 22, 30, 255}, Lighting: lighting})

		wall, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 2.6, Y: 0.1, Z: 2.2},
			Color:    color.RGBA{210, 205, 195, 255},
			Material: &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.8}},
		})
		check(t, err)
		wallID, err := s.SetGeometry("wall", wall)
		check(t, err)
		check(t, s.SetTransform(wallID, nt3dmath.Translation(nt3dmath.Vec3{Y: -0.9})))

		box, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 1.3, Y: 0.4, Z: 1.1},
			Color:    white,
			Material: tc.mat,
		})
		check(t, err)
		box.Outline = tc.outline
		if tc.indepNormUV {
			box.NormalUV = make([]UV, len(box.UV))
			for i, u := range box.UV {
				box.NormalUV[i] = UV{U: u.U * 2, V: u.V * 2}
			}
		}
		_, err = s.SetGeometry("box", box)
		check(t, err)

		f, err := s.StillFrame(cam, 96, 96)
		check(t, err)
		f.OIT = tc.oit
		gotGPU := renderGPUCopy(t, r, f)
		wantSW, err := sw.Render(f)
		check(t, err)
		assertInteriorMatches(t, tc.name, gotGPU, wantSW, 10)
	}

	// 2. Zero mesh re-uploads during per-frame scrolling on GPUSession with
	// SetReleaseCPU(true) + SharedGeometry instancing + GPU RequestPick!
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{12, 14, 18, 255}})
	cutQuad := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -0.9, Z: 0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.9, Z: 0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.9, Z: -0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: -0.9, Z: -0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
		},
		UV:      []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Indices: []uint32{0, 3, 1, 1, 3, 2},
		Material: &Material{
			Shading: ShadeUnlit,
			Alpha:   AlphaCutout,
			Texture: cutTex,
			Repeat:  true,
		},
	}
	sg, err := NewSharedGeometry(cutQuad)
	check(t, err)
	topID, err := s.SetShared("top-band", sg)
	check(t, err)
	check(t, s.SetTransform(topID, nt3dmath.Translation(nt3dmath.Vec3{Z: 0.5}).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1, Y: 1, Z: 0.4}))))
	botID, err := s.SetShared("bot-band", sg)
	check(t, err)
	check(t, s.SetTransform(botID, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.5}).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1, Y: 1, Z: 0.4}))))

	ortho := Camera{
		Projection: Orthographic,
		Target:     nt3dmath.Vec3{},
		Distance:   4,
		Azimuth:    -90,
		Xmag:       1.1,
		Ymag:       1.1,
	}

	const w, h = 64, 64
	_, viewTarget := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	tgt := GPUTarget{Color: viewTarget, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	f0, err := s.StillFrame(ortho, w, h)
	check(t, err)
	check(t, session.Render(f0, tgt))
	if session.ReleasedCPUBytes() <= 0 {
		t.Fatalf("expected positive ReleasedCPUBytes after initial render, got %d", session.ReleasedCPUBytes())
	}

	session.ResetUploadStats()
	// Scroll top-band and bot-band to opposite offsets over 10 frames after CPU release!
	for step := 1; step <= 10; step++ {
		off := float32(step) * 0.05
		check(t, s.SetNodeUV(topID, UVStyle{OffsetU: off}))
		check(t, s.SetNodeUV(botID, UVStyle{OffsetU: 1 - off}))
		fStep, err := s.StillFrame(ortho, w, h)
		check(t, err)
		check(t, session.Render(fStep, tgt))
	}
	stats := session.UploadStats()
	if stats.EncodeGeometries != 0 || stats.EncodeBytes != 0 {
		t.Fatalf("SetNodeUV re-uploaded GPU data: %+v, want 0 geometry/texture uploads", stats)
	}

	// Verify GPU RequestPick honors Material.UV on cutout SharedGeometry instances:
	// At OffsetU = 0.5 on top-band (Z = +0.5 -> upper half y=16), left (x=18) is now cutout miss and right (x=46) is hit!
	check(t, s.SetNodeUV(topID, UVStyle{OffsetU: 0.5}))
	check(t, s.SetNodeUV(botID, UVStyle{OffsetU: 0.0}))
	fPick, err := s.StillFrame(ortho, w, h)
	check(t, err)
	tLeft, err := session.RequestPick(tgt, 18, 16)
	check(t, err)
	tRight, err := session.RequestPick(tgt, 46, 16)
	check(t, err)
	check(t, session.Render(fPick, tgt))
	dev.Poll(wgpu.PollWait)
	hits := session.PollPick()
	if len(hits) != 2 {
		t.Fatalf("got %d pick results, want 2: %+v", len(hits), hits)
	}
	for _, hp := range hits {
		switch hp.Ticket {
		case tLeft:
			if hp.Hit {
				t.Fatalf("left pixel on shifted cutout should miss, got hit %+v", hp)
			}
		case tRight:
			if !hp.Hit || hp.Node != topID {
				t.Fatalf("right pixel on shifted cutout should hit top-band (%d), got %+v", topID, hp)
			}
		}
	}
	_ = image.Point{}
}
