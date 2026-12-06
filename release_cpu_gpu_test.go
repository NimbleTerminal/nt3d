// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func makeReleaseCPUTestTexture(t *testing.T, c color.NRGBA) *Texture {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, c)
		}
	}
	tex, err := NewTexture(img)
	if err != nil {
		t.Fatal(err)
	}
	return tex
}

func makeReleaseCPUTestNormalMap(t *testing.T) *Texture {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	nm, err := NewNormalMap(img)
	if err != nil {
		t.Fatal(err)
	}
	return nm
}

// Opting into SetReleaseCPU on a GPUSession releases uploaded geometry and
// texture CPU copies after GPU upload succeeds, reports ReleasedCPUBytes, keeps
// unuploaded hidden nodes' CPU data until uploaded, honors per-geometry and
// per-texture KeepCPU opt-outs, and keeps working across NewView sessions.
func TestGPUSessionReleaseCPUFreesUploadedDataAndSharesAcrossViews(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if session.ReleaseCPU() || session.ReleasedCPUBytes() != 0 {
		t.Fatalf("unexpected default ReleaseCPU=%v bytes=%d", session.ReleaseCPU(), session.ReleasedCPUBytes())
	}
	session.SetReleaseCPU(true)
	if !session.ReleaseCPU() {
		t.Fatal("expected ReleaseCPU() to report true")
	}

	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 12, G: 14, B: 20, A: 255}
	s.SetLook(look)

	shownTex := makeReleaseCPUTestTexture(t, color.NRGBA{R: 220, G: 70, B: 50, A: 255})
	shownNorm := makeReleaseCPUTestNormalMap(t)
	shownGeom, err := BuildCuboid(Cuboid{
		Size: nt3dmath.Vec3{X: 1.4, Y: 1.4, Z: 1.4},
		Material: &Material{
			Shading: ShadePBR,
			Texture: shownTex,
			PBR:     PBRStyle{Roughness: 0.6},
			Normal:  NormalStyle{Map: shownNorm, Strength: 0.8},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	shownID, err := s.SetGeometry("shown-cube", shownGeom)
	if err != nil {
		t.Fatal(err)
	}

	hiddenTex := makeReleaseCPUTestTexture(t, color.NRGBA{R: 60, G: 190, B: 90, A: 255})
	hiddenGeom, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 1.0, Y: 1.0, Z: 1.0},
		Material: &Material{Shading: ShadePBR, Texture: hiddenTex, PBR: PBRStyle{Roughness: 0.5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	hiddenID, err := s.SetGeometry("hidden-cube", hiddenGeom)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTransform(hiddenID, nt3dmath.Translation(nt3dmath.Vec3{X: 2.0})); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVisible(hiddenID, false); err != nil {
		t.Fatal(err)
	}

	keptTex := makeReleaseCPUTestTexture(t, color.NRGBA{R: 60, G: 110, B: 230, A: 255})
	keptTex.SetKeepCPU(true)
	if !keptTex.KeepCPU() {
		t.Fatal("expected keptTex.KeepCPU() to be true")
	}
	keptGeom, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Material: &Material{Shading: ShadePBR, Texture: keptTex, PBR: PBRStyle{Roughness: 0.5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	keptGeom.KeepCPU = true
	keptID, err := s.SetGeometry("kept-cube", keptGeom)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTransform(keptID, nt3dmath.Translation(nt3dmath.Vec3{X: -2.2})); err != nil {
		t.Fatal(err)
	}

	cam := Camera{
		Target:    nt3dmath.Vec3{X: 0, Y: 0, Z: 0},
		Distance:  6.0,
		Elevation: 18,
		Azimuth:   24,
		FOV:       50,
	}

	var draws []Draw
	f1, err := s.FrameInto(draws, cam, 96, 96, FrameOptions{SkipHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	draws = f1.Draws
	img1, err := session.RenderToImage(f1)
	if err != nil {
		t.Fatalf("first GPU render failed: %v", err)
	}
	releasedAfterShown := session.ReleasedCPUBytes()
	if releasedAfterShown <= 0 {
		t.Fatalf("expected positive ReleasedCPUBytes after uploading shown-cube, got %d", releasedAfterShown)
	}

	// Subsequent frames on the same session and on a NewView session must
	// continue rendering identically without CPU vertex/index/texture arrays.
	f2, err := s.FrameInto(draws, cam, 96, 96, FrameOptions{SkipHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	draws = f2.Draws
	img2, err := session.RenderToImage(f2)
	if err != nil {
		t.Fatalf("second GPU render after CPU release failed: %v", err)
	}
	if !sameImage(img1, img2) {
		t.Fatal("rendering after CPU release changed the GPU image")
	}

	view, err := session.NewView()
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if view.ReleasedCPUBytes() != releasedAfterShown {
		t.Fatalf("NewView ReleasedCPUBytes=%d, want %d", view.ReleasedCPUBytes(), releasedAfterShown)
	}
	imgView, err := view.RenderToImage(f2)
	if err != nil {
		t.Fatalf("NewView render after CPU release failed: %v", err)
	}
	if !sameImage(img1, imgView) {
		t.Fatal("NewView rendered a different image from parent session after CPU release")
	}

	// Kept node (Geometry.KeepCPU + Texture.SetKeepCPU) must still pick and
	// render in software when isolated from released nodes.
	keptCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: -2.2},
		Distance:   2.5,
		Azimuth:    90,
		Elevation:  20,
		FOV:        45,
	}
	fKept, err := s.FrameInto(nil, keptCam, 64, 64, FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		t.Fatal(err)
	}
	hit, err := s.TryPick(keptCam, fKept, 30, 30, 2)
	if err != nil {
		t.Fatalf("TryPick on KeepCPU node failed: %v", err)
	}
	if hit == nil || hit.Node != keptID {
		t.Fatalf("expected TryPick hit on kept-cube (%d), got %+v", keptID, hit)
	}
	sw := NewSoftwareRenderer()
	defer sw.Close()
	if _, err := sw.Render(fKept); err != nil {
		t.Fatalf("software render of KeepCPU node failed: %v", err)
	}

	// Hidden node was not uploaded yet, so its CPU copy must still be intact!
	if !hiddenTex.hasCPUPixels() {
		t.Fatal("unuploaded hidden texture lost its CPU pixels prematurely")
	}
	if err := s.SetVisible(shownID, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVisible(hiddenID, true); err != nil {
		t.Fatal(err)
	}
	hiddenCam := DefaultCamera()
	hiddenCam.Target = nt3dmath.Vec3{X: 2.0}
	hiddenCam.Distance = 3.0
	fHidden, err := s.FrameInto(nil, hiddenCam, 64, 64, FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Render(fHidden); err != nil {
		t.Fatalf("software render of not-yet-uploaded hidden node failed: %v", err)
	}

	// Uploading hidden-cube ahead via GPUSession.Upload now releases its CPU data too.
	if err := s.SetVisible(hiddenID, false); err != nil {
		t.Fatal(err)
	}
	uf, err := s.UploadFrame(nil, hiddenID)
	if err != nil {
		t.Fatal(err)
	}
	if _, rem, err := session.Upload(uf, 0); err != nil || rem != 0 {
		t.Fatalf("session.Upload(hidden-cube) failed: rem=%d err=%v", rem, err)
	}
	if session.ReleasedCPUBytes() <= releasedAfterShown {
		t.Fatalf("expected ReleasedCPUBytes to grow after uploading hidden-cube: before=%d after=%d", releasedAfterShown, session.ReleasedCPUBytes())
	}
	if err := s.SetVisible(hiddenID, true); err != nil {
		t.Fatal(err)
	}
	fHiddenAfter, err := s.FrameInto(nil, hiddenCam, 64, 64, FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := view.RenderToImage(fHiddenAfter); err != nil {
		t.Fatalf("view render of upload-ahead hidden-cube after CPU release failed: %v", err)
	}
}

// Anything that later needs CPU data released by a GPUSession—an unrelated
// GPUSession, NewGPURenderer, SoftwareRenderer, RenderWireframe, Scene.TryPick,
// or re-upload after device loss—returns an error wrapping ErrCPUReleased and
// naming the node, never a wrong answer, while other scenes in the same process
// continue rendering in software unaffected.
func TestGPUSessionReleaseCPUNamesNodeWhenCPUDataNeededLater(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session1, err := NewGPUSession(dev)
	if err != nil {
		t.Fatal(err)
	}
	defer session1.Close()
	session1.SetReleaseCPU(true)

	s := NewScene()
	tex := makeReleaseCPUTestTexture(t, color.NRGBA{R: 230, G: 160, B: 40, A: 255})
	geom, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 2.0, Y: 2.0, Z: 2.0},
		Material: &Material{Shading: ShadePBR, Texture: tex, PBR: PBRStyle{Roughness: 0.5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	heroID, err := s.SetGeometry("hero-tower", geom)
	if err != nil {
		t.Fatal(err)
	}

	// Place a KeepCPU backdrop behind hero-tower (along the -X view ray from
	// Azimuth=0) so a silent skip during Pick would return the wrong node.
	backGeom, err := BuildCuboid(Cuboid{
		Size:  nt3dmath.Vec3{X: 0.5, Y: 3.0, Z: 3.0},
		Color: color.RGBA{R: 100, G: 100, B: 220, A: 255},
	})
	if err != nil {
		t.Fatal(err)
	}
	backGeom.KeepCPU = true
	backID, err := s.SetGeometry("backdrop", backGeom)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTransform(backID, nt3dmath.Translation(nt3dmath.Vec3{X: -3.0})); err != nil {
		t.Fatal(err)
	}

	cam := Camera{
		Target:   nt3dmath.Vec3{},
		Distance: 5.0,
		FOV:      45,
	}

	f1, err := s.FrameInto(nil, cam, 64, 64, FrameOptions{SkipHidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session1.RenderToImage(f1); err != nil {
		t.Fatalf("session1 render failed: %v", err)
	}

	// Build a fresh Frame so f.Draws reflects the post-release scene state.
	f, err := s.FrameInto(nil, cam, 64, 64, FrameOptions{SkipHidden: true})
	if err != nil {
		t.Fatal(err)
	}

	assertNamesHero := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s succeeded on released CPU data; want ErrCPUReleased", what)
		}
		if !errors.Is(err, ErrCPUReleased) {
			t.Fatalf("%s returned %v; want errors.Is(_, ErrCPUReleased)", what, err)
		}
		if !strings.Contains(err.Error(), "hero-tower") {
			t.Fatalf("%s error %q does not name node \"hero-tower\"", what, err.Error())
		}
	}

	// 1. Second unrelated GPUSession.
	session2, err := NewGPUSession(dev)
	if err != nil {
		t.Fatal(err)
	}
	defer session2.Close()
	_, err = session2.RenderToImage(f)
	assertNamesHero("unrelated GPUSession.RenderToImage", err)

	uf, err := s.UploadFrame(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = session2.Upload(uf, 0)
	assertNamesHero("unrelated GPUSession.Upload", err)

	// 2. Standalone NewGPURenderer.
	gpuR := NewGPURenderer()
	defer gpuR.Close()
	_, err = gpuR.Render(f)
	assertNamesHero("NewGPURenderer.Render", err)

	// 3. SoftwareRenderer on released scene fails naming node, while another
	// scene in the same process renders in software without issue.
	sw := NewSoftwareRenderer()
	defer sw.Close()
	_, err = sw.Render(f)
	assertNamesHero("SoftwareRenderer.Render", err)

	otherScene := NewScene()
	otherCube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{R: 200, G: 80, B: 80, A: 255}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherScene.SetGeometry("snapshot-cube", otherCube); err != nil {
		t.Fatal(err)
	}
	otherFrame, err := otherScene.Frame(cam, 32, 32)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Render(otherFrame); err != nil {
		t.Fatalf("software render of unrelated scene in same process failed: %v", err)
	}

	// 4. Wireframe renderer.
	_, err = RenderWireframe(f, 40, 20)
	assertNamesHero("RenderWireframe", err)

	// 5. Scene.TryPick returns ErrCPUReleased naming hero-tower, and Scene.Pick
	// returns nil rather than wrongly hitting backdrop behind hero-tower!
	_, err = s.TryPick(cam, f, 32, 32, 2)
	assertNamesHero("Scene.TryPick", err)
	if wrongHit := s.Pick(cam, f, 32, 32, 2); wrongHit != nil {
		t.Fatalf("Scene.Pick returned wrong hit %+v behind released node hero-tower", wrongHit)
	}

	// GPU RequestPick on session1 still picks hero-tower accurately from GPU buffers!
	_, targetView := createHostTarget(t, dev, 64, 64, gputypes.TextureFormatRGBA8Unorm)
	tgt := GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: 64, Height: 64}
	ticket, err := session1.RequestPick(tgt, 32, 32)
	if err != nil {
		t.Fatal(err)
	}
	if err := session1.Render(f, tgt); err != nil {
		t.Fatalf("session1 Render with RequestPick failed: %v", err)
	}
	dev.Poll(wgpu.PollWait)
	hits := session1.PollPick()
	if len(hits) != 1 || hits[0].Ticket != ticket || !hits[0].Hit || hits[0].Node != heroID {
		t.Fatalf("GPU RequestPick after CPU release got hits=%+v, want ticket=%v heroID=%d", hits, ticket, heroID)
	}

	// 6. Simulated device loss / cleared GPU caches on session1: re-upload
	// returns ErrCPUReleased naming hero-tower.
	session1.g.releaseResources()
	if err := session1.g.setupDevice(dev); err != nil {
		t.Fatal(err)
	}
	session1.SetReleaseCPU(true)
	_, err = session1.RenderToImage(f)
	assertNamesHero("re-upload after simulated device loss", err)
}

// GPUSession.Upload with SetReleaseCPU(true) pre-uploads static creased-outline
// geometry and releases its CPU slices immediately, shares static creases across
// NewView, exposes typed *CPUReleasedError on unrelated sessions, and supports
// SetSkipReleasedCPU opt-in recovery.
func TestGPUReleaseCPUCreasedOutlineUploadAndSkipMode(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 20, G: 22, B: 28, A: 255}, Lighting: DefaultLighting()})
	creasedCube, err := BuildCuboid(Cuboid{
		Size:  nt3dmath.Vec3{X: 1.4, Y: 1.4, Z: 1.4},
		Color: color.RGBA{R: 220, G: 180, B: 90, A: 255},
	})
	check(t, err)
	creasedCube.Outline = OutlineStyle{Width: 2, Crease: 30, Color: color.RGBA{R: 15, G: 15, B: 20, A: 255}}

	refCube := creasedCube
	refScene := NewScene()
	refScene.SetLook(s.Look())
	_, err = refScene.SetGeometry("creased", refCube)
	check(t, err)

	creasedID, err := s.SetGeometry("creased", creasedCube)
	check(t, err)
	if s.HeldCPUBytes() <= 0 {
		t.Fatalf("expected positive HeldCPUBytes before Upload, got %d", s.HeldCPUBytes())
	}

	uf, err := s.UploadFrame(nil)
	check(t, err)
	_, rem, err := session.Upload(uf, 0)
	check(t, err)
	if rem != 0 {
		t.Fatalf("Upload remaining = %d, want 0", rem)
	}
	if s.HeldCPUBytes() != 0 || session.ReleasedCPUBytes() <= 0 {
		t.Fatalf("expected creased-outline CPU data released during Upload: held=%d released=%d", s.HeldCPUBytes(), session.ReleasedCPUBytes())
	}

	cam := DefaultCamera()
	f, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	gotImg, err := session.RenderToImage(f)
	check(t, err)

	view, err := session.NewView()
	check(t, err)
	defer view.Close()
	viewImg, err := view.RenderToImage(f)
	check(t, err)
	if !sameImage(gotImg, viewImg) {
		t.Fatal("NewView creased-outline render differs after Upload CPU release")
	}

	refSession, err := NewGPUSession(dev)
	check(t, err)
	defer refSession.Close()
	refFrame, err := refScene.StillFrame(cam, 64, 64)
	check(t, err)
	wantImg, err := refSession.RenderToImage(refFrame)
	check(t, err)
	if !sameImage(gotImg, wantImg) {
		t.Fatal("creased-outline render after Upload CPU release differs from reference")
	}

	// Add a KeepCPU companion node and verify CPUReleasedError + SetSkipReleasedCPU on refSession.
	keptCube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Color: color.RGBA{R: 50, G: 200, B: 100, A: 255}})
	check(t, err)
	keptCube.KeepCPU = true
	_, err = s.SetGeometry("kept", keptCube)
	check(t, err)

	fMixed, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	_, err = refSession.RenderToImage(fMixed)
	var ce *CPUReleasedError
	if !errors.As(err, &ce) || ce.Node != creasedID || ce.Name != "creased" {
		t.Fatalf("expected *CPUReleasedError for node %d ('creased'), got %v (%+v)", creasedID, err, ce)
	}

	refSession.SetSkipReleasedCPU(true)
	if !refSession.SkipReleasedCPU() {
		t.Fatal("expected SkipReleasedCPU() == true")
	}
	if _, err := refSession.RenderToImage(fMixed); err != nil {
		t.Fatalf("RenderToImage with SetSkipReleasedCPU(true) failed: %v", err)
	}
	if refSession.UploadStats().SkippedReleasedCPU == 0 {
		t.Fatal("expected UploadStats().SkippedReleasedCPU > 0 after skipping released draw")
	}
}

// Under SetReleaseCPU(true), textures and SharedGeometries temporarily removed
// from a Scene stay resident on the GPU while reachable in Go so re-adding them
// later succeeds without ErrCPUReleased, and SetNodePoints + dynamic vertex
// updates continue working after upload.
func TestGPUReleaseCPUReturningAssetsAndInPlacePointAndVertexUpdates(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 10, G: 12, B: 16, A: 255}, Lighting: Lighting{Ambient: Ambient{Sky: color.RGBA{R: 255, G: 255, B: 255, A: 255}, Intensity: 1}}})

	tileTex := makeReleaseCPUTestTexture(t, color.NRGBA{R: 210, G: 60, B: 180, A: 255})
	cube, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 1.5},
		Material: &Material{Shading: ShadeUnlit, Texture: tileTex},
	})
	check(t, err)
	tileSG, err := NewSharedGeometry(cube)
	check(t, err)

	tileID, err := s.SetShared("tile-a", tileSG)
	check(t, err)

	cam := DefaultCamera()
	f1, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	img1, err := session.RenderToImage(f1)
	check(t, err)
	if tileTex.HasCPU() {
		t.Fatal("expected tileTex.HasCPU() == false after GPU upload with SetReleaseCPU(true)")
	}

	// Stream tile-a out of the scene and render an empty frame so scene eviction runs.
	check(t, s.Remove(tileID))
	fEmpty, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	_, err = session.RenderToImage(fEmpty)
	check(t, err)

	// Stream tile-a back in using the same Go *SharedGeometry and *Texture references:
	// must render identically without ErrCPUReleased!
	_, err = s.SetShared("tile-a-returned", tileSG)
	check(t, err)
	fReturned, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	imgReturned, err := session.RenderToImage(fReturned)
	check(t, err)
	if !sameImage(img1, imgReturned) {
		t.Fatal("re-added CPU-released SharedGeometry + Texture rendered differently")
	}

	// Dynamic SetNodePoints after CPU release:
	pts1 := []Point{
		{Position: nt3dmath.Vec3{X: -0.2}, Radius: 6, Color: color.RGBA{R: 255, G: 50, B: 50, A: 255}},
		{Position: nt3dmath.Vec3{X: 0.2}, Radius: 6, Color: color.RGBA{R: 50, G: 255, B: 50, A: 255}},
	}
	ptID, err := s.SetGeometry("particles", Geometry{Points: pts1})
	check(t, err)
	fPt1, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	_, err = session.RenderToImage(fPt1)
	check(t, err)

	var ptBounds nt3dmath.AABB
	ptBounds.Include(nt3dmath.Vec3{X: -1, Y: -1, Z: -1})
	ptBounds.Include(nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	pts2 := []Point{
		{Position: nt3dmath.Vec3{Y: -0.2}, Radius: 6, Color: color.RGBA{R: 50, G: 120, B: 255, A: 255}},
		{Position: nt3dmath.Vec3{Y: 0.2}, Radius: 6, Color: color.RGBA{R: 255, G: 220, B: 50, A: 255}},
	}
	if err := s.SetNodePoints(ptID, pts2, ptBounds); err != nil {
		t.Fatalf("SetNodePoints after CPU release failed: %v", err)
	}
	fPt2, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	if _, err := session.RenderToImage(fPt2); err != nil {
		t.Fatalf("rendering updated points after CPU release failed: %v", err)
	}

	// Dynamic SetNodeVertices after initial SetNodeVertices before first upload:
	grid, err := BuildHeightfield(Heightfield{
		NX: 5, NY: 5, MinX: -1, MaxX: 1, MinY: -1, MaxY: 1,
		Sampler: func(x, y float32) float32 { return 0 },
		Color:   color.RGBA{R: 40, G: 150, B: 220, A: 255},
	})
	check(t, err)
	gridID, err := s.SetGeometry("wave", grid)
	check(t, err)
	check(t, s.SetNodeVertices(gridID, grid.Vertices, grid.Bounds))
	fWave1, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	_, err = session.RenderToImage(fWave1)
	check(t, err)
	// Even after GPU upload with SetReleaseCPU(true), topology stays retained on meshUpdate nodes!
	if err := s.SetNodeVertices(gridID, grid.Vertices, grid.Bounds); err != nil {
		t.Fatalf("second SetNodeVertices after CPU release failed: %v", err)
	}
	fWave2, err := s.StillFrame(cam, 48, 48)
	check(t, err)
	if _, err := session.RenderToImage(fWave2); err != nil {
		t.Fatalf("rendering second SetNodeVertices after CPU release failed: %v", err)
	}
}

// GPUSession.HasGPUTiming, SetGPUTiming, and GPUTimes run cleanly across Encode,
// MarkSubmitted, Render, and Close whether or not the adapter advertises
// FeatureTimestampQuery.
func TestGPUSessionTimingLifecycle(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	_ = session.HasGPUTiming()
	check(t, session.SetGPUTiming(true))

	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{R: 200, G: 90, B: 60, A: 255}})
	check(t, err)
	_, err = s.SetGeometry("cube", cube)
	check(t, err)

	const w, h = 48, 48
	const format = gputypes.TextureFormatRGBA8Unorm
	_, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	f, err := s.StillFrame(DefaultCamera(), w, h)
	check(t, err)

	for range 3 {
		check(t, session.Render(f, target))
	}
	times := session.GPUTimes()
	if session.HasGPUTiming() && times.Total <= 0 {
		t.Fatalf("expected positive GPUTimes().Total when HasGPUTiming() is true, got %+v", times)
	}
	if !session.HasGPUTiming() && times != (GPUPassTimes{}) {
		t.Fatalf("expected zero GPUTimes() when HasGPUTiming() is false, got %+v", times)
	}
	check(t, session.SetGPUTiming(false))
	if session.GPUTimes() != (GPUPassTimes{}) {
		t.Fatalf("expected zero GPUTimes() after SetGPUTiming(false), got %+v", session.GPUTimes())
	}
}

// SharedGeometry.SetKeepCPU(true) retains CPU mesh slices on a GPUSession with
// SetReleaseCPU(true) even when set after NewSharedGeometry, while unkept
// SharedGeometries release their CPU copy and report CPUReleasedError.Shared on
// an unrelated GPUSession.
func TestGPUSharedGeometrySetKeepCPUAndCPUReleasedErrorShared(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{R: 210, G: 90, B: 60, A: 255}})
	check(t, err)
	keptSG, err := NewSharedGeometry(cube)
	check(t, err)
	keptSG.SetKeepCPU(true) // Called after creation, as on assets returned by nt3dmesh.Decode.

	releasedSG, err := NewSharedGeometry(cube)
	check(t, err)

	s := NewScene()
	keptID, err := s.SetShared("kept-shared", keptSG)
	check(t, err)
	check(t, s.SetTransform(keptID, nt3dmath.Translation(nt3dmath.Vec3{X: -0.8})))
	relID, err := s.SetShared("released-shared", releasedSG)
	check(t, err)
	check(t, s.SetTransform(relID, nt3dmath.Translation(nt3dmath.Vec3{X: 0.8})))

	cam := DefaultCamera()
	f, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	if _, err := session.RenderToImage(f); err != nil {
		t.Fatalf("session.RenderToImage failed: %v", err)
	}
	if !keptSG.HasCPU() {
		t.Fatal("keptSG lost CPU mesh slices despite SetKeepCPU(true)")
	}
	if releasedSG.HasCPU() {
		t.Fatal("releasedSG retained CPU mesh slices despite KeepCPU() == false")
	}

	// Unrelated GPUSession can upload keptSG, and fails on releasedSG with ce.Shared == releasedSG!
	other, err := NewGPUSession(dev)
	check(t, err)
	defer other.Close()
	if _, err := other.UploadSharedGeometry(keptSG); err != nil {
		t.Fatalf("other.UploadSharedGeometry(keptSG) failed: %v", err)
	}
	_, upErr := other.UploadSharedGeometry(releasedSG)
	var ce *CPUReleasedError
	if !errors.As(upErr, &ce) || ce.Shared != releasedSG {
		t.Fatalf("other.UploadSharedGeometry(releasedSG) = %v (%+v), want *CPUReleasedError with Shared == releasedSG", upErr, ce)
	}
	fAfter, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	_, renErr := other.RenderToImage(fAfter)
	ce = nil
	if !errors.As(renErr, &ce) || ce.Node != relID || ce.Shared != releasedSG {
		t.Fatalf("other.RenderToImage = %v (%+v), want *CPUReleasedError with Node=%d Shared=releasedSG", renErr, ce, relID)
	}
}
