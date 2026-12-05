// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func renderGPUCopy(t *testing.T, r *gpuRenderer, f Frame) *image.RGBA {
	t.Helper()
	img, err := r.Render(f)
	check(t, err)
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, img.Bounds(), img, image.Point{}, draw.Src)
	return out
}

func assertInteriorMatches(t *testing.T, label string, got, want image.Image, tol int) {
	t.Helper()
	b := want.Bounds()
	compared, off := 0, 0
	for y := b.Min.Y + 2; y < b.Max.Y-2; y++ {
		for x := b.Min.X + 2; x < b.Max.X-2; x++ {
			if !flat(want, x, y, 2) {
				continue
			}
			compared++
			gc, wc := at(got, x, y), at(want, x, y)
			if !closeRGB(gc, wc, tol) {
				off++
			}
		}
	}
	if compared == 0 {
		t.Fatalf("%s: no flat interior pixels to compare", label)
	}
	if off > compared/50 {
		t.Fatalf("%s: %d of %d flat pixels differ beyond %d", label, off, compared, tol)
	}
}

// GPU rendering of double-sided back faces matches software rendering across
// untextured, PBR normal-mapped, cutout, holdout, transmissive, OIT, SSAO,
// MSAA, supersampled, shadow-casting, and shader-hook passes, and Warm
// precompiles double-sided pipelines ahead of time.
func TestGPUDoubleSidedMatchesSoftwareAcrossPasses(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	sw := NewSoftwareRenderer()

	bg := color.RGBA{18, 22, 30, 255}
	nm := makeAsymmetricNormalMap(t)
	cutTex := makeCheckerCutoutTexture(t)
	hook := testFacingCutoutHook(t)
	disp := testWaveDisplacement(t, 0.3, 0.06, 2.5)

	lighting := Lighting{
		Ambient: Ambient{Sky: color.RGBA{70, 80, 95, 255}, Ground: color.RGBA{25, 25, 30, 255}},
		Lights: []Light{
			{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.35, Y: -0.82, Z: -0.45}, Color: color.RGBA{255, 245, 230, 255}, Intensity: 1.15, Shadows: true},
		},
	}

	buildFrame := func(mat *Material, displacement *VertexDisplacement, withTangents bool, msaa bool, ss int, ssao bool, oit bool) Frame {
		s := NewScene()
		var pp PostProcess
		if ssao {
			pp = PostProcess{SSAO: SSAO{Strength: 0.6, Radius: 0.35}}
		}
		s.SetLook(Look{Background: bg, Lighting: lighting, PostProcess: pp})
		// Receiver wall at Y = -1.1 facing +Y toward the camera and light.
		wall := doubleSidedSheet(1.5, -1.1, color.RGBA{210, 200, 190, 255}, &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .8}}, false, true)
		_, err := s.SetGeometry("wall", wall)
		check(t, err)

		sheet := doubleSidedSheet(0.85, 0, color.RGBA{185, 215, 245, 255}, mat, withTangents, false)
		sheet.Displacement = displacement
		_, err = s.SetGeometry("sheet", sheet)
		check(t, err)

		f, err := s.Frame(backViewCamera(2.6), 88, 88)
		check(t, err)
		f.Linear = true
		f.Complete = true
		f.MSAA = msaa
		f.Supersample = ss
		f.OIT = oit
		return f
	}

	cases := []struct {
		name string
		f    Frame
		tol  int
	}{
		{
			name: "untextured Phong",
			f:    buildFrame(&Material{DoubleSided: true, Phong: PhongStyle{Specular: .5, Shininess: 32}}, nil, false, false, 1, false, false),
			tol:  6,
		},
		{
			name: "untextured PBR MSAA",
			f:    buildFrame(&Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .35, Metallic: .3}}, nil, false, true, 1, false, false),
			tol:  6,
		},
		{
			name: "PBR framed normal map",
			f:    buildFrame(&Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .3}, Normal: NormalStyle{Map: nm}}, nil, true, false, 1, false, false),
			tol:  7,
		},
		{
			name: "PBR derivative normal map supersample",
			f:    buildFrame(&Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .3}, Normal: NormalStyle{Map: nm}}, nil, false, false, 2, false, false),
			tol:  8,
		},
		{
			name: "cutout shadow+SSAO",
			f:    buildFrame(&Material{Alpha: AlphaCutout, Threshold: .5, DoubleSided: true, Texture: cutTex}, nil, false, false, 1, true, false),
			tol:  10,
		},
		{
			name: "transmission",
			f:    buildFrame(&Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .15}, Transmission: TransmissionStyle{Amount: .75, Refraction: .1}}, nil, false, false, 1, false, false),
			tol:  8,
		},
		{
			name: "transparent OIT",
			f:    buildFrame(&Material{Shading: ShadePBR, Alpha: AlphaTransparent, DoubleSided: true, BaseColor: color.RGBA{255, 255, 255, 150}, PBR: PBRStyle{Roughness: .3}, Normal: NormalStyle{Map: nm}}, nil, true, false, 1, false, true),
			tol:  8,
		},
		{
			name: "hook+displacement+cutout",
			f:    buildFrame(&Material{Alpha: AlphaCutout, Threshold: .5, DoubleSided: true, Texture: cutTex, Shader: hook}, disp, false, false, 1, false, false),
			tol:  10,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gpuImg := renderGPUCopy(t, r, tc.f)
			swImg, err := sw.Render(tc.f)
			check(t, err)
			assertInteriorMatches(t, tc.name, gpuImg, swImg, tc.tol)
		})
	}

	// Holdout double-sided occludes geometry behind it on GPU just like Software.
	t.Run("holdout+mixed shared instances+Warm", func(t *testing.T) {
		_, _, dev := newTestHostDevice(t)
		sess, err := NewGPUSession(dev)
		check(t, err)
		defer sess.Close()

		sg, err := NewSharedGeometry(doubleSidedSheet(0.45, 0, color.RGBA{80, 190, 250, 255}, &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .4}}, false, false))
		check(t, err)

		s := NewScene()
		s.SetLook(Look{Background: bg, Lighting: lighting})
		left, err := s.SetShared("single", sg)
		check(t, err)
		right, err := s.SetShared("double", sg)
		check(t, err)
		check(t, s.SetTransform(left, nt3dmath.Translation(nt3dmath.Vec3{X: -0.55})))
		check(t, s.SetTransform(right, nt3dmath.Translation(nt3dmath.Vec3{X: 0.55})))
		check(t, s.ApplyMaterial(right, &Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .4}}))

		// Also include a double-sided holdout and a double-sided cutout so Warm precompiles all of them.
		_, err = s.SetGeometry("holdout", doubleSidedSheet(0.2, 0.3, white, &Material{Shading: ShadeUnlit, Alpha: AlphaHoldout, DoubleSided: true}, false, false))
		check(t, err)
		_, err = s.SetGeometry("cutout", doubleSidedSheet(0.2, -0.3, white, &Material{Alpha: AlphaCutout, DoubleSided: true, Texture: cutTex}, false, false))
		check(t, err)

		f, err := s.Frame(backViewCamera(2.6), 96, 64)
		check(t, err)
		check(t, sess.Warm(f, gputypes.TextureFormatRGBA8Unorm))
		warmed := scenePipelineCount(sess)

		tex, view := createHostTarget(t, dev, f.Width, f.Height, gputypes.TextureFormatRGBA8Unorm)
		defer view.Release()
		defer tex.Release()
		check(t, sess.Render(f, GPUTarget{Color: view, Format: gputypes.TextureFormatRGBA8Unorm, Width: f.Width, Height: f.Height}))
		if after := scenePipelineCount(sess); after != warmed {
			t.Fatalf("Render after Warm created %d extra pipelines (warmed=%d, after=%d)", after-warmed, warmed, after)
		}
		gpuImg := readHostTarget(t, dev, tex, f.Width, f.Height, gputypes.TextureFormatRGBA8Unorm, true)
		swImg, err := sw.Render(f)
		check(t, err)

		// From +Y looking -Y, X=-0.55 (single-sided) projects to screen right (72,32)
		// and X=+0.55 (double-sided) projects to screen left (24,32).
		if c := at(gpuImg, 72, 32); !closeRGB(c, bg, 3) {
			t.Fatalf("single-sided shared instance drew on back view: %v", c)
		}
		if c := at(gpuImg, 24, 32); closeRGB(c, bg, 8) || !closeRGB(c, at(swImg, 24, 32), 6) {
			t.Fatalf("double-sided shared instance mismatch at (24,32): gpu=%v sw=%v", c, at(swImg, 24, 32))
		}
	})
}

// Both GPUSession.RequestPick and GPUSession.Pick hit double-sided back faces
// (untextured, textured, and cutout) while ignoring single-sided back faces.
func TestGPUPickHitsDoubleSidedBackFaces(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	cutTex := makeCheckerCutoutTexture(t)
	cam := backViewCamera(2.5)
	const w, h = 80, 80
	tex, view := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	defer view.Release()
	defer tex.Release()
	target := GPUTarget{Color: view, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	pickAt := func(s *Scene, f Frame, x, y int) GPUHit {
		ticket, err := sess.RequestPick(target, x, y)
		check(t, err)
		enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "pick test"})
		check(t, err)
		check(t, sess.Encode(f, enc, target))
		cmd, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cmd)
		check(t, err)
		sess.MarkSubmitted()
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cmd)
		hits := sess.PollPick()
		if len(hits) != 1 || hits[0].Ticket != ticket {
			t.Fatalf("expected 1 pick result for ticket %d, got %+v", ticket, hits)
		}
		return hits[0]
	}

	// 1. Untextured single-sided vs double-sided back face.
	for _, doubleSided := range []bool{false, true} {
		s := NewScene()
		id, err := s.SetGeometry("sheet", doubleSidedSheet(0.9, 0, white, &Material{DoubleSided: doubleSided}, false, false))
		check(t, err)
		f, err := s.Frame(cam, w, h)
		check(t, err)
		gh := pickAt(s, f, 36, 44)
		if gh.Hit != doubleSided || (doubleSided && gh.Node != id) {
			t.Fatalf("untextured doubleSided=%v: GPUHit=%+v, want hit=%v node=%d", doubleSided, gh, doubleSided, id)
		}
		ch := sess.Pick(s, cam, f, 36.5, 44.5, 0)
		if (ch != nil) != doubleSided || (doubleSided && ch.Node != id) {
			t.Fatalf("sess.Pick doubleSided=%v: Hit=%+v", doubleSided, ch)
		}
	}

	// 2. Textured cutout double-sided back face passes through holes to a far wall.
	s := NewScene()
	farID, err := s.SetGeometry("far", doubleSidedSheet(1.5, -1.0, color.RGBA{220, 30, 30, 255}, &Material{Shading: ShadeUnlit}, false, true))
	check(t, err)
	nearID, err := s.SetGeometry("near", doubleSidedSheet(1.0, 0, white, &Material{Shading: ShadeUnlit, Alpha: AlphaCutout, Threshold: .5, DoubleSided: true, Texture: cutTex}, false, false))
	check(t, err)
	f, err := s.Frame(cam, w, h)
	check(t, err)
	swImg, err := NewSoftwareRenderer().Render(f)
	check(t, err)

	var opaquePt, holePt [2]int
	for y := 22; y < 58; y++ {
		for x := 22; x < 58; x++ {
			if !flat(swImg, x, y, 2) {
				continue
			}
			c := at(swImg, x, y)
			if c.R > 200 && c.G < 40 {
				holePt = [2]int{x, y}
			} else if c.G > 80 {
				opaquePt = [2]int{x, y}
			}
		}
	}
	if opaquePt == ([2]int{}) || holePt == ([2]int{}) {
		t.Fatal("failed to locate interior opaque and hole pixels on cutout sheet")
	}
	if gh := pickAt(s, f, opaquePt[0], opaquePt[1]); !gh.Hit || gh.Node != nearID {
		t.Fatalf("cutout opaque pixel %v hit %+v, want near node %d", opaquePt, gh, nearID)
	}
	if gh := pickAt(s, f, holePt[0], holePt[1]); !gh.Hit || gh.Node != farID {
		t.Fatalf("cutout hole pixel %v hit %+v, want far node %d", holePt, gh, farID)
	}
}
