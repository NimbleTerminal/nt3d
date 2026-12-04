// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func makeDistinctTexturedCuboid(t *testing.T, seed int) (Geometry, *Texture, *Texture) {
	t.Helper()
	baseImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	normImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			baseImg.SetNRGBA(x, y, color.NRGBA{
				R: uint8(40 + (seed*31+x*5)%180),
				G: uint8(50 + (seed*47+y*5)%180),
				B: uint8(60 + (seed*61)%170),
				A: 255,
			})
			normImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	baseTex, err := NewTexture(baseImg)
	check(t, err)
	normTex, err := NewNormalMap(normImg)
	check(t, err)
	g, err := BuildCuboid(Cuboid{
		Size: nt3dmath.Vec3{X: 0.6, Y: 0.6, Z: 0.6},
		Material: &Material{
			Texture: baseTex,
			Normal:  NormalStyle{Map: normTex, Strength: 0.7},
		},
	})
	check(t, err)
	return g, baseTex, normTex
}

// GPUSession.Encode uploads only drawn nodes, leaving off-screen and hidden
// scene nodes unuploaded even when Scene.Frame includes them in Frame.Draws.
func TestGPUEncodeUploadsOnlyDrawnNodes(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	s := NewScene()
	visGeom, _, _ := makeDistinctTexturedCuboid(t, 1)
	_, err = s.SetGeometry("in-view", visGeom)
	check(t, err)

	for i := range 10 {
		offGeom, _, _ := makeDistinctTexturedCuboid(t, 100+i)
		id, err := s.SetGeometry(fmt.Sprintf("off-%d", i), offGeom)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 500 + float32(i)*10, Y: 500, Z: 0})))
	}
	for i := range 10 {
		hidGeom, _, _ := makeDistinctTexturedCuboid(t, 200+i)
		id, err := s.SetGeometry(fmt.Sprintf("hid-%d", i), hidGeom)
		check(t, err)
		check(t, s.SetVisible(id, false))
	}

	const w, h = 64, 64
	_, viewTarget := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	target := GPUTarget{Color: viewTarget, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	f, err := s.Frame(DefaultCamera(), w, h)
	check(t, err)
	if len(f.Draws) != 21 {
		t.Fatalf("Draws = %d, want 21", len(f.Draws))
	}
	check(t, session.Render(f, target))

	if session.g.uploads != 1 {
		t.Fatalf("geometry uploads = %d, want 1 (only the drawn node)", session.g.uploads)
	}
	// Only 1 base texture + 1 normal map + stand-in white/flat/black maps should be uploaded, not 20*2 extra maps.
	if session.g.textureUploads > 6 {
		t.Fatalf("textureUploads = %d, want <= 6 (culled and hidden textures must not upload)", session.g.textureUploads)
	}
}

// Once uploaded, scene geometry and textures remain resident on the GPU while
// culled or hidden (even when omitted from Frame.Draws by FrameInto), and are
// released only when replaced or removed on the Scene.
func TestGPUResidencyPersistsAcrossCullAndHideUntilSceneRetires(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 15, G: 18, B: 22, A: 255}, Lighting: DefaultLighting()})
	g1, base1, _ := makeDistinctTexturedCuboid(t, 7)
	id, err := s.SetGeometry("hero", g1)
	check(t, err)

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	cam := DefaultCamera()

	// Frame 1: draw in view -> uploads geometry and textures.
	f1, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(f1, target))
	gotImg1 := readHostTarget(t, dev, texTarget, w, h, format, f1.Linear)
	uploadsAfter1 := session.g.uploads
	texUploadsAfter1 := session.g.textureUploads
	bufBytesAfter1 := gpuSessionBufferBytes(session)
	if uploadsAfter1 != 1 || bufBytesAfter1 == 0 {
		t.Fatalf("after frame 1: uploads=%d bufBytes=%d", uploadsAfter1, bufBytesAfter1)
	}

	// Frame 2: hide node -> FrameInto produces 0 Draws, GPU keeps buffers & textures resident.
	check(t, s.SetVisible(id, false))
	f2, err := s.StillFrameInto(f1.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	if len(f2.Draws) != 0 {
		t.Fatalf("expected 0 draws while hidden, got %d", len(f2.Draws))
	}
	check(t, session.Render(f2, target))
	if got := gpuSessionBufferBytes(session); got != bufBytesAfter1 {
		t.Fatalf("buffer bytes while hidden = %d, want %d", got, bufBytesAfter1)
	}

	// Frame 3: unhide but move off-screen -> FrameInto produces 0 Draws, GPU still keeps residency.
	check(t, s.SetVisible(id, true))
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 400, Y: 400, Z: 0})))
	f3, err := s.StillFrameInto(f2.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	if len(f3.Draws) != 0 {
		t.Fatalf("expected 0 draws while culled, got %d", len(f3.Draws))
	}
	check(t, session.Render(f3, target))
	if got := gpuSessionBufferBytes(session); got != bufBytesAfter1 {
		t.Fatalf("buffer bytes while culled = %d, want %d", got, bufBytesAfter1)
	}

	// Frame 4: move back to origin -> draws from resident GPU cache with 0 new uploads!
	check(t, s.SetTransform(id, nt3dmath.Identity()))
	f4, err := s.StillFrameInto(f3.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(f4, target))
	if session.g.uploads != uploadsAfter1 || session.g.textureUploads != texUploadsAfter1 {
		t.Fatalf("re-uploaded after unhide/uncull: uploads %d->%d, texUploads %d->%d",
			uploadsAfter1, session.g.uploads, texUploadsAfter1, session.g.textureUploads)
	}
	gotImg := readHostTarget(t, dev, texTarget, w, h, format, f4.Linear)
	for y := range h {
		for x := range w {
			if at(gotImg, x, y) != at(gotImg1, x, y) {
				t.Fatalf("pixel (%d,%d) after hide+cull = %v, want frame 1 %v", x, y, at(gotImg, x, y), at(gotImg1, x, y))
			}
		}
	}
	wantImg := softwareRender(f4)
	if !closeRGB(at(gotImg, w/2, h/2), at(wantImg, w/2, h/2), 16) {
		t.Fatalf("center pixel = %v, want near software %v", at(gotImg, w/2, h/2), at(wantImg, w/2, h/2))
	}

	// Frame 5: SetNodeTexture retires base1 from the GPU texture cache.
	_, base2, _ := makeDistinctTexturedCuboid(t, 99)
	check(t, s.SetNodeTexture(id, base2))
	f5, err := s.StillFrameInto(f4.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(f5, target))
	for key := range session.g.textures {
		if key.src == base1 {
			t.Fatal("replaced base1 texture remained in session.g.textures after SetNodeTexture")
		}
	}

	// Frame 6: Remove(id) releases all GPU geometry buffers and node textures on next render.
	check(t, s.Remove(id))
	f6, err := s.StillFrameInto(f5.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(f6, target))
	if got := gpuSessionBufferBytes(session); got != 0 {
		t.Fatalf("buffer bytes after Scene.Remove = %d, want 0", got)
	}
	for key := range session.g.textures {
		if key.src == base2 {
			t.Fatal("removed node's texture remained in session.g.textures after Scene.Remove")
		}
	}
}

// Scene.UploadFrame + GPUSession.Upload streams hidden/off-screen subtrees onto
// the GPU within a byte budget so showing them mid-flight triggers zero uploads
// on the first-shown frame, and NewView shares the uploaded assets.
func TestGPUUploadAheadEliminatesFirstShownHitchAndRespectsBudget(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	view, err := session.NewView()
	check(t, err)
	defer view.Close()

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 14, G: 16, B: 20, A: 255}, Lighting: DefaultLighting()})
	preloadGroup, err := s.Add(Root, "preload-district")
	check(t, err)
	check(t, s.SetVisible(preloadGroup, false))

	const tileCount = 16
	for i := range tileCount {
		g, _, _ := makeDistinctTexturedCuboid(t, 300+i)
		id, err := s.Add(preloadGroup, fmt.Sprintf("tile-%02d", i))
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{
			X: float32(i%4-2) * 0.45,
			Y: float32(i/4-2) * 0.45,
			Z: 0,
		})))
		check(t, s.SetNodeGeometry(id, g))
	}

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	cam := DefaultCamera()

	// Render one frame while preloadGroup is hidden: nothing in preloadGroup uploads yet.
	fHidden, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(fHidden, target))
	if session.g.uploads != 0 {
		t.Fatalf("uploads while hidden = %d, want 0", session.g.uploads)
	}

	// Build an UploadFrame for the hidden preloadGroup and upload in bounded slices.
	uf, err := s.UploadFrame(nil, preloadGroup)
	check(t, err)
	if len(uf.Draws) != tileCount {
		t.Fatalf("UploadFrame Draws = %d, want %d", len(uf.Draws), tileCount)
	}

	const budget = 32 * 1024 // ~1-2 cuboids + textures per step
	steps := 0
	prevRem := tileCount + 1
	for {
		steps++
		upBytes, rem, err := session.Upload(uf, budget)
		check(t, err)
		if upBytes <= 0 && rem > 0 {
			t.Fatalf("step %d made no progress: uploaded=%d remaining=%d", steps, upBytes, rem)
		}
		if rem >= prevRem {
			t.Fatalf("step %d remaining did not decrease: %d -> %d", steps, prevRem, rem)
		}
		prevRem = rem
		if rem == 0 {
			break
		}
	}
	if steps < 2 {
		t.Fatalf("expected budgeted Upload to take multiple steps, took %d", steps)
	}

	// Calling Upload again when everything is already resident is a zero-upload no-op.
	upAgain, remAgain, err := session.Upload(uf, budget)
	check(t, err)
	if upAgain != 0 || remAgain != 0 {
		t.Fatalf("repeat Upload = (%d, %d), want (0, 0)", upAgain, remAgain)
	}

	uploadsBeforeShow := session.g.uploads
	texUploadsBeforeShow := session.g.textureUploads

	// Unhide preloadGroup mid-flight and draw on BOTH session and view: zero new uploads!
	check(t, s.SetVisible(preloadGroup, true))
	fShown, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, session.Encode(fShown, enc, target))
	cb, err := enc.Finish()
	check(t, err)
	_, err = dev.Queue().Submit(cb)
	check(t, err)
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cb)

	if session.g.uploads != uploadsBeforeShow || session.g.textureUploads != texUploadsBeforeShow {
		t.Fatalf("first-shown frame triggered uploads: geom %d->%d, tex %d->%d",
			uploadsBeforeShow, session.g.uploads, texUploadsBeforeShow, session.g.textureUploads)
	}

	// Secondary view shares the uploaded geometry and textures without uploading anew.
	check(t, view.Render(fShown, target))
	if view.g.uploads != 0 || view.g.textureUploads != 0 {
		t.Fatalf("NewView re-uploaded shared resources: geom=%d tex=%d", view.g.uploads, view.g.textureUploads)
	}

	gotImg := readHostTarget(t, dev, texTarget, w, h, format, fShown.Linear)
	wantImg := softwareRender(fShown)
	if !closeRGB(at(gotImg, w/2, h/2), at(wantImg, w/2, h/2), 3) {
		t.Fatalf("first-shown center pixel = %v, want %v", at(gotImg, w/2, h/2), at(wantImg, w/2, h/2))
	}
}
