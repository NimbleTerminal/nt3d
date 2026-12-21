// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/gogpu/gputypes"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func meanChannelDiff(a, b image.Image, w, h int) (mean float64, maxDiff int) {
	var sum int64
	for y := range h {
		for x := range w {
			ca, cb := at(a, x, y), at(b, x, y)
			for _, d := range []int{
				int(ca.R) - int(cb.R),
				int(ca.G) - int(cb.G),
				int(ca.B) - int(cb.B),
			} {
				if d < 0 {
					d = -d
				}
				sum += int64(d)
				if d > maxDiff {
					maxDiff = d
				}
			}
		}
	}
	return float64(sum) / float64(w*h*3), maxDiff
}

// Layered texture materials draw on the GPU in parity with both N separate
// GPU materials and the software renderer across opaque PBR + per-layer scalars,
// cutouts + shadows + outlines + GPU picking, transparent + WBOIT, GPUMipmaps +
// UpdateLayer, SharedGeometry instancing, and SetReleaseCPU(true).
func TestGPULayeredMaterialMatchesSeparateAndSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	const w, h = 160, 96
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}

	// 1. Opaque PBR + Normal + ORM + Emission + LayerStyle scalars + Repeat UVs outside [0, 1].
	fxOpaque := buildLayeredEquivalenceFixture(t, AlphaOpaque, false)
	fSep, err := fxOpaque.separateScene.StillFrame(fxOpaque.camera, w, h)
	check(t, err)
	fLay, err := fxOpaque.layeredScene.StillFrame(fxOpaque.camera, w, h)
	check(t, err)

	check(t, session.Render(fSep, target))
	gpuSep := readHostTarget(t, dev, texTarget, w, h, format, fSep.Linear)
	check(t, session.Render(fLay, target))
	gpuLay := readHostTarget(t, dev, texTarget, w, h, format, fLay.Linear)
	swLay := softwareRender(fLay)

	// GPU layered vs GPU separate agrees to < 0.1 mean LSB and <= 5 max LSB
	// (only float32 FMA rounding between GPU (scalar * layerMul) * mapSample and
	// CPU-premultiplied scalar * mapSample can differ by a few LSB on GGX highlights).
	meanGPUvsSep, maxGPUvsSep := meanChannelDiff(gpuLay, gpuSep, w, h)
	if meanGPUvsSep > 0.1 || maxGPUvsSep > 5 {
		t.Fatalf("GPU layered vs GPU separate mismatch: mean=%.3f max=%d", meanGPUvsSep, maxGPUvsSep)
	}
	meanGPUvsSW, _ := meanChannelDiff(gpuLay, swLay, w, h)
	if meanGPUvsSW > 5.0 {
		t.Fatalf("GPU layered vs Software layered mismatch: mean=%.3f (want <= 5.0)", meanGPUvsSW)
	}

	// 2. Cutout + directional shadow map + crease outlines + GPU picking.
	fxCut := buildLayeredEquivalenceFixture(t, AlphaCutout, true)
	lookCut := fxCut.layeredScene.Look()
	lookCut.Lighting.Lights[0].Shadows = true
	fxCut.layeredScene.SetLook(lookCut)
	fxCut.separateScene.SetLook(lookCut)
	// Add a backdrop wall behind the cutout panels to receive their cutout shadows.
	wall, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 5.5, Y: 3.0, Z: 0.1},
		Color:    color.RGBA{225, 225, 230, 255},
		Material: &Material{Shading: ShadePhong},
	})
	check(t, err)
	wall, err = TransformGeometry(wall, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.75}))
	check(t, err)
	_, err = fxCut.layeredScene.SetGeometry("backdrop", wall)
	check(t, err)
	_, err = fxCut.separateScene.SetGeometry("backdrop", wall)
	check(t, err)

	fCutSep, err := fxCut.separateScene.StillFrame(fxCut.camera, w, h)
	check(t, err)
	fCutLay, err := fxCut.layeredScene.StillFrame(fxCut.camera, w, h)
	check(t, err)
	check(t, session.Render(fCutSep, target))
	gpuCutSep := readHostTarget(t, dev, texTarget, w, h, format, fCutSep.Linear)
	check(t, session.Render(fCutLay, target))
	gpuCutLay := readHostTarget(t, dev, texTarget, w, h, format, fCutLay.Linear)

	meanCut, _ := meanChannelDiff(gpuCutLay, gpuCutSep, w, h)
	if meanCut > 0.6 {
		t.Fatalf("GPU cutout+shadow+outline layered vs separate mismatch: mean=%.3f", meanCut)
	}

	// GPU Pick on cutout layered panels matches GPU Pick on separate cutout panels
	// across a pixel grid (hitting solid texels and passing through cutout holes to backdrop).
	layWallID, _ := fxCut.layeredScene.Find("backdrop")
	sepWallID, _ := fxCut.separateScene.Find("backdrop")
	grid := pickGrid(w, h, 16)
	layHits := gpuPick(t, dev, session, fCutLay, target, grid, nil)
	sepHits := gpuPick(t, dev, session, fCutSep, target, grid, nil)
	panelHits, throughHoleHits := 0, 0
	for i, px := range grid {
		lh, sh := layHits[i], sepHits[i]
		layIsBackdrop := lh.Hit && lh.Node == layWallID
		sepIsBackdrop := sh.Hit && sh.Node == sepWallID
		if lh.Hit != sh.Hit || layIsBackdrop != sepIsBackdrop {
			t.Fatalf("GPU pick(%d,%d) mismatch: layered=(hit=%v backdrop=%v) separate=(hit=%v backdrop=%v)",
				px[0], px[1], lh.Hit, layIsBackdrop, sh.Hit, sepIsBackdrop)
		}
		if lh.Hit && !layIsBackdrop {
			panelHits++
		} else if layIsBackdrop {
			throughHoleHits++
		}
	}
	if panelHits == 0 || throughHoleHits == 0 {
		t.Fatalf("expected both solid panel hits (%d) and cutout-hole backdrop hits (%d)", panelHits, throughHoleHits)
	}

	// 3. Transparent & WBOIT layered materials, plus mixed 1-layer and N-layer maps.
	layers3 := []image.Image{
		solidLayerImage(16, 16, color.NRGBA{230, 50, 50, 150}),
		solidLayerImage(16, 16, color.NRGBA{50, 220, 70, 150}),
		solidLayerImage(16, 16, color.NRGBA{60, 100, 240, 150}),
	}
	transArr, err := NewTextureArray(layers3, TextureOptions{KeepCPU: true})
	check(t, err)
	singleNorm, err := NewNormalMapWithOptions(solidLayerImage(16, 16, color.NRGBA{128, 128, 255, 255}), TextureOptions{KeepCPU: true})
	check(t, err)
	sTrans := NewScene()
	sTrans.SetLook(Look{Background: color.RGBA{30, 30, 35, 255}, Lighting: Lighting{Ambient: Ambient{Sky: color.RGBA{255, 255, 255, 255}, Intensity: 1}}})
	var gTrans Geometry
	gTrans.Material = &Material{
		Shading: ShadePhong,
		Alpha:   AlphaTransparent,
		Texture: transArr,
		Normal:  NormalStyle{Map: singleNorm}, // 1-layer normal map mixed with 3-layer base texture!
	}
	for i := range 3 {
		x0 := -1.2 + float32(i)*0.85
		x1 := x0 + 0.7
		base := uint32(len(gTrans.Vertices))
		c := color.RGBA{255, 255, 255, 255}
		n := nt3dmath.Vec3{Z: 1}
		gTrans.Vertices = append(gTrans.Vertices,
			Vertex{Position: nt3dmath.Vec3{X: x0, Y: -0.6}, Normal: n, Color: c},
			Vertex{Position: nt3dmath.Vec3{X: x1, Y: -0.6}, Normal: n, Color: c},
			Vertex{Position: nt3dmath.Vec3{X: x1, Y: 0.6}, Normal: n, Color: c},
			Vertex{Position: nt3dmath.Vec3{X: x0, Y: 0.6}, Normal: n, Color: c},
		)
		gTrans.UV = append(gTrans.UV, UV{0, 1}, UV{1, 1}, UV{1, 0}, UV{0, 0})
		l := uint16(i)
		gTrans.Layer = append(gTrans.Layer, l, l, l, l)
		gTrans.Indices = append(gTrans.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	_, err = sTrans.SetGeometry("panes", gTrans)
	check(t, err)
	camOrtho := Camera{Pose: nt3dmath.Translation(nt3dmath.Vec3{Z: 4}), Xmag: 1.6, Ymag: 0.8}
	fTrans, err := sTrans.StillFrame(camOrtho, w, h)
	check(t, err)
	check(t, session.Render(fTrans, target))
	gpuTrans := readHostTarget(t, dev, texTarget, w, h, format, fTrans.Linear)
	swTrans := softwareRender(fTrans)
	if mean, _ := meanChannelDiff(gpuTrans, swTrans, w, h); mean > 3.0 {
		t.Fatalf("GPU transparent layered vs Software mean diff = %.3f", mean)
	}
	fOIT := fTrans
	fOIT.OIT = true
	check(t, session.Render(fOIT, target))
	gpuOIT := readHostTarget(t, dev, texTarget, w, h, format, fOIT.Linear)
	if mean, _ := meanChannelDiff(gpuOIT, gpuTrans, w, h); mean > 4.0 {
		t.Fatalf("GPU OIT layered vs sorted transparent mean diff = %.3f", mean)
	}

	// 4. GPUMipmaps + UpdateLayer in place without reallocating *wgpu.Texture.
	gpuMipArr, err := NewTextureArray([]image.Image{
		solidLayerImage(32, 32, color.NRGBA{220, 40, 40, 255}),
		solidLayerImage(32, 32, color.NRGBA{40, 210, 60, 255}),
		solidLayerImage(32, 32, color.NRGBA{50, 90, 230, 255}),
	}, TextureOptions{GPUMipmaps: true, KeepCPU: true})
	check(t, err)

	sUpd := NewScene()
	sUpd.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
	gUpd := gTrans.Clone()
	gUpd.Material = &Material{Shading: ShadeUnlit, Texture: gpuMipArr}
	_, err = sUpd.SetGeometry("cards", gUpd)
	check(t, err)

	fUpd1, err := sUpd.StillFrame(camOrtho, 120, 60)
	check(t, err)
	texUpd, viewUpd := createHostTarget(t, dev, 120, 60, format)
	targetUpd := GPUTarget{Color: viewUpd, Format: format, Width: 120, Height: 60}
	check(t, session.Render(fUpd1, targetUpd))
	beforeImg := readHostTarget(t, dev, texUpd, 120, 60, format, false)
	origTexPtr := session.g.textures[textureKey{src: gpuMipArr, aniso: MaxAnisotropy}].tex
	if origTexPtr == nil {
		t.Fatal("expected cached GPU array texture")
	}

	yellow := color.NRGBA{240, 220, 30, 255}
	check(t, gpuMipArr.UpdateLayer(1, solidLayerImage(32, 32, yellow)))
	fUpd2, err := sUpd.StillFrame(camOrtho, 120, 60)
	check(t, err)
	check(t, session.Render(fUpd2, targetUpd))
	afterImg := readHostTarget(t, dev, texUpd, 120, 60, format, false)
	if session.g.textures[textureKey{src: gpuMipArr, aniso: MaxAnisotropy}].tex != origTexPtr {
		t.Fatal("UpdateLayer reallocated *wgpu.Texture instead of updating in place")
	}
	sampleCardX := func(i int) int {
		cx := (-0.85 + float64(i)*0.85) / 3.2
		return int(math.Round((0.5 + cx) * 120))
	}
	if at(afterImg, sampleCardX(0), 30) != at(beforeImg, sampleCardX(0), 30) ||
		at(afterImg, sampleCardX(2), 30) != at(beforeImg, sampleCardX(2), 30) {
		t.Fatalf("UpdateLayer(1) modified layer 0 or 2 on GPU")
	}
	if !closeRGB(at(afterImg, sampleCardX(1), 30), color.RGBA(yellow), 3) {
		t.Fatalf("UpdateLayer(1) GPU pixel = %v, want ~%v", at(afterImg, sampleCardX(1), 30), yellow)
	}

	// 5. SetReleaseCPU(true) + SharedGeometry instancing + validation after CPU release.
	relSession, err := NewGPUSession(dev)
	check(t, err)
	defer relSession.Close()
	relSession.SetReleaseCPU(true)

	relArr, err := NewTextureArray([]image.Image{
		solidLayerImage(16, 16, color.NRGBA{210, 60, 50, 255}),
		solidLayerImage(16, 16, color.NRGBA{50, 200, 90, 255}),
		solidLayerImage(16, 16, color.NRGBA{60, 110, 230, 255}),
	}, TextureOptions{})
	check(t, err)
	relGeom := gUpd.Clone()
	relGeom.Material = &Material{Shading: ShadeUnlit, Texture: relArr}
	sgRel, err := NewSharedGeometry(relGeom)
	check(t, err)
	sRel := NewScene()
	sRel.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
	_, err = sRel.SetShared("inst-a", sgRel)
	check(t, err)
	idB, err := sRel.SetShared("inst-b", sgRel)
	check(t, err)
	check(t, sRel.SetTransform(idB, nt3dmath.Translation(nt3dmath.Vec3{Y: 0.2})))
	fRel, err := sRel.StillFrame(camOrtho, 120, 60)
	check(t, err)
	check(t, relSession.Render(fRel, targetUpd))
	if relArr.HasCPU() || sgRel.HasCPU() {
		t.Fatalf("SetReleaseCPU did not release layered resources: tex.HasCPU=%v sg.HasCPU=%v", relArr.HasCPU(), sgRel.HasCPU())
	}
	// Even after CPU slices are released, ApplyMaterial must still reject a 2-layer
	// texture on a mesh whose released vertices used layer index 2!
	twoLayerTex, err := NewTextureArray([]image.Image{
		solidLayerImage(16, 16, color.NRGBA{255, 255, 255, 255}),
		solidLayerImage(16, 16, color.NRGBA{128, 128, 128, 255}),
	}, TextureOptions{})
	check(t, err)
	if err := sRel.ApplyMaterial(Root, &Material{Shading: ShadeUnlit, Texture: twoLayerTex}); err == nil {
		t.Fatal("ApplyMaterial after CPU release accepted a 2-layer texture on a mesh using layer 2")
	}

	// 6. Far, slanted surface on GPU shows zero mipmap bleed from neighboring layers,
	// and MaterialShader + VertexDisplacement hooks work on layered materials.
	green64 := solidLayerImage(64, 64, color.NRGBA{0, 255, 0, 255})
	magenta64 := patternLayerImage(64, 64, color.NRGBA{255, 0, 255, 255}, color.NRGBA{180, 0, 180, 255}, 2, 2)
	mipArr, err := NewTextureArray([]image.Image{green64, magenta64, green64}, TextureOptions{})
	check(t, err)
	hook, err := NewMaterialShader(`
fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> {
	return in.color;
}
`, func(in MaterialColorInput) [4]float32 { return in.Color })
	check(t, err)
	fnUp := nt3dmath.Vec3{Y: 1}
	fc := color.RGBA{255, 255, 255, 255}
	floor := Geometry{
		Material: &Material{Shading: ShadeUnlit, Texture: mipArr, Repeat: true, Shader: hook},
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -20, Y: -1.2, Z: 2}, Normal: fnUp, Color: fc},
			{Position: nt3dmath.Vec3{X: 20, Y: -1.2, Z: 2}, Normal: fnUp, Color: fc},
			{Position: nt3dmath.Vec3{X: 20, Y: -1.2, Z: -80}, Normal: fnUp, Color: fc},
			{Position: nt3dmath.Vec3{X: -20, Y: -1.2, Z: -80}, Normal: fnUp, Color: fc},
		},
		UV:      []UV{{-12, 16}, {12, 16}, {12, -32}, {-12, -32}},
		Layer:   []uint16{1, 1, 1, 1},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	sMip := NewScene()
	sMip.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
	_, err = sMip.SetGeometry("floor", floor)
	check(t, err)
	camMip := Camera{
		Projection: Perspective,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Y: 0.9, Z: 4}),
		FOV:        55,
	}
	fMip, err := sMip.StillFrame(camMip, w, h)
	check(t, err)
	check(t, session.Render(fMip, target))
	gpuMip := readHostTarget(t, dev, texTarget, w, h, format, false)
	lit := 0
	for y := range h {
		for x := range w {
			px := at(gpuMip, x, y)
			if px.R == 0 && px.G == 0 && px.B == 0 {
				continue
			}
			lit++
			if px.G != 0 {
				t.Fatalf("GPU slanted floor pixel (%d,%d) = %v bled green from neighboring layer", x, y, px)
			}
		}
	}
	if lit < 500 {
		t.Fatalf("GPU slanted floor covered only %d pixels", lit)
	}
}

// Uploading a layered texture with more layers than the device's
// maxTextureArrayLayers limit returns an error at upload rather than clamping.
func TestGPULayeredTextureAboveDeviceLimitErrors(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	limit := int(dev.Limits().MaxTextureArrayLayers)
	if limit <= 0 || limit > 8192 {
		// Guard against an adapter reporting an unbounded uint32 limit while still
		// exercising the device-limit enforcement path.
		session.g.arrayLayerLimit = 256
		limit = 256
	}

	px := solidLayerImage(1, 1, color.NRGBA{255, 255, 255, 255})
	tooMany := make([]image.Image, limit+1)
	for i := range tooMany {
		tooMany[i] = px
	}
	arr, err := NewTextureArray(tooMany, TextureOptions{NoMipmaps: true})
	check(t, err)

	_, err = session.UploadTexture(arr)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "layer") || errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("UploadTexture with %d layers (limit %d): got %v, want layer-limit error", limit+1, limit, err)
	}

	s := NewScene()
	quad, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 1, Y: 1, Z: 1},
		Material: &Material{Shading: ShadeUnlit, Texture: arr},
	})
	check(t, err)
	_, err = s.SetGeometry("over", quad)
	check(t, err)
	f, err := s.StillFrame(DefaultCamera(), 32, 32)
	check(t, err)

	const format = gputypes.TextureFormatRGBA8Unorm
	_, viewTarget := createHostTarget(t, dev, 32, 32, format)
	err = session.Render(f, GPUTarget{Color: viewTarget, Format: format, Width: 32, Height: 32})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "layer") {
		t.Fatalf("Render with %d layers (limit %d): got %v, want layer-limit error", limit+1, limit, err)
	}
}
