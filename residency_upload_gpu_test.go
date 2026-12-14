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

// GPUSession.Upload never panics when a hidden or visible node's material or
// point style holds a GPU-made texture (procedural shader texture or external
// texture view not yet drawn to); it uploads the CPU geometry and CPU textures
// ahead and leaves the GPU-made texture binding for the first Encode.
func TestGPUUploadSkipsGPUMadeTexturesWithoutPanic(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	fallback := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	albedoImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			fallback.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
			albedoImg.SetNRGBA(x, y, color.NRGBA{R: 200, G: 90, B: 40, A: 255})
		}
	}
	rippleMap, err := NewShaderNormalMapWithParameters(
		`fn nt3dTexture(uv: vec2<f32>) -> vec4<f32> { return vec4<f32>(0.5, 0.5, 1.0, 1.0); }`,
		[4]float32{0.25},
		fallback,
	)
	check(t, err)
	cpuAlbedo, err := NewTexture(albedoImg)
	check(t, err)

	_, extView := createHostTarget(t, dev, 16, 16, gputypes.TextureFormatRGBA8UnormSrgb)
	extTex, err := NewExternalTexture(extView, gputypes.TextureFormatRGBA8UnormSrgb, albedoImg)
	check(t, err)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 16, G: 18, B: 24, A: 255}, Lighting: DefaultLighting()})

	waterGeom, err := BuildCuboid(Cuboid{
		Size: nt3dmath.Vec3{X: 1.2, Y: 1.2, Z: 1.2},
		Material: &Material{
			Texture: cpuAlbedo,
			Normal:  NormalStyle{Map: rippleMap, Strength: 0.8, Repeat: true},
		},
	})
	check(t, err)
	waterID, err := s.SetGeometry("water-node", waterGeom)
	check(t, err)
	check(t, s.SetVisible(waterID, false))

	extGeom, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Material: &Material{Texture: extTex},
	})
	check(t, err)
	extID, err := s.SetGeometry("external-node", extGeom)
	check(t, err)
	check(t, s.SetTransform(extID, nt3dmath.Translation(nt3dmath.Vec3{X: 2.0})))
	check(t, s.SetVisible(extID, false))

	uf, err := s.UploadFrame(nil)
	check(t, err)

	// Budgeted loop must converge to remaining == 0 without panicking.
	for step := range 8 {
		_, rem, err := session.Upload(uf, 1024)
		check(t, err)
		if rem == 0 {
			break
		}
		if step == 7 {
			t.Fatalf("Upload did not converge to remaining == 0 on GPU-made textures (rem=%d)", rem)
		}
	}

	uploadsAfterPreload := session.g.uploads
	texUploadsAfterPreload := session.g.textureUploads
	if uploadsAfterPreload != 2 {
		t.Fatalf("geometry uploads after Upload = %d, want 2", uploadsAfterPreload)
	}

	// Reveal water-node and render: geometry and cpuAlbedo are already uploaded!
	check(t, s.SetVisible(waterID, true))
	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	f, err := s.StillFrameInto(nil, DefaultCamera(), w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(f, target))

	if session.g.uploads != uploadsAfterPreload || session.g.textureUploads != texUploadsAfterPreload {
		t.Fatalf("first Render re-uploaded preloaded assets: geom %d->%d, tex %d->%d",
			uploadsAfterPreload, session.g.uploads, texUploadsAfterPreload, session.g.textureUploads)
	}
	gotImg := readHostTarget(t, dev, texTarget, w, h, format, f.Linear)
	wantImg := softwareRender(f)
	if !closeRGB(at(gotImg, w/2, h/2), at(wantImg, w/2, h/2), 6) {
		t.Fatalf("center pixel = %v, want near software %v", at(gotImg, w/2, h/2), at(wantImg, w/2, h/2))
	}
}

// Feeding an older UploadFrame across several frames while Encode draws newer
// Scene mutations never evicts newer geometries or textures, never re-uploads
// retired textures, and never triggers ErrCPUReleased when SetReleaseCPU is on.
func TestGPUUploadOlderSnapshotDoesNotEvictNewerSceneAssets(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	session.SetReleaseCPU(true)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 12, G: 14, B: 18, A: 255}, Lighting: DefaultLighting()})

	g1, _, _ := makeDistinctTexturedCuboid(t, 10)
	node1, err := s.SetGeometry("node-1", g1)
	check(t, err)

	preloadRoot, err := s.Add(Root, "preload")
	check(t, err)
	check(t, s.SetVisible(preloadRoot, false))
	var preloadIDs []NodeID
	for i := range 6 {
		pg, _, _ := makeDistinctTexturedCuboid(t, 40+i)
		pid, err := s.Add(preloadRoot, fmt.Sprintf("pre-%d", i))
		check(t, err)
		check(t, s.SetNodeGeometry(pid, pg))
		preloadIDs = append(preloadIDs, pid)
	}

	// Snapshot UploadFrame BEFORE scene mutations.
	ufOld, err := s.UploadFrame(nil)
	check(t, err)

	// Mutate scene: swap node-1's texture, add visible node-2, remove pre-0.
	_, texB, _ := makeDistinctTexturedCuboid(t, 91)
	check(t, s.SetNodeTexture(node1, texB))
	g2, _, _ := makeDistinctTexturedCuboid(t, 92)
	node2, err := s.SetGeometry("node-2", g2)
	check(t, err)
	check(t, s.SetTransform(node2, nt3dmath.Translation(nt3dmath.Vec3{X: 0.7})))
	check(t, s.Remove(preloadIDs[0]))

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	_, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	cam := DefaultCamera()

	// Draw fresh frame first: uploads node-1 (texB) and node-2 and releases their CPU data.
	fFresh, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, session.Render(fFresh, target))

	// Interleave budgeted Upload(ufOld) with fresh Render calls.
	for step := range 12 {
		_, rem, err := session.Upload(ufOld, 16*1024)
		check(t, err)

		geomBefore := session.g.uploads
		texBefore := session.g.textureUploads
		fNow, err := s.StillFrameInto(fFresh.Draws[:0], cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
		check(t, err)
		fFresh = fNow
		check(t, session.Render(fNow, target))
		if session.g.uploads != geomBefore || session.g.textureUploads != texBefore {
			t.Fatalf("step %d: fresh Render re-uploaded assets after Upload(ufOld): geom %d->%d, tex %d->%d",
				step, geomBefore, session.g.uploads, texBefore, session.g.textureUploads)
		}
		if rem == 0 {
			break
		}
	}

	// Reveal the remaining 5 preloaded nodes: they must already be on the GPU with 0 uploads!
	check(t, s.SetVisible(preloadRoot, true))
	geomBeforeShow := session.g.uploads
	texBeforeShow := session.g.textureUploads
	fRevealed, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(fRevealed, target))
	if session.g.uploads != geomBeforeShow || session.g.textureUploads != texBeforeShow {
		t.Fatalf("revealing preloaded nodes triggered uploads: geom %d->%d, tex %d->%d",
			geomBeforeShow, session.g.uploads, texBeforeShow, session.g.textureUploads)
	}
}

// UploadRemaining sizes unuploaded items and bytes without side effects, and
// UploadStats separates Upload staging from Encode uploads.
func TestGPUUploadRemainingAndUploadStatsTrackEncodeVsUpload(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	s := NewScene()
	preload, err := s.Add(Root, "preload")
	check(t, err)
	check(t, s.SetVisible(preload, false))

	for i := range 4 {
		g, _, _ := makeDistinctTexturedCuboid(t, 500+i)
		id, err := s.Add(preload, fmt.Sprintf("item-%d", i))
		check(t, err)
		check(t, s.SetNodeGeometry(id, g))
	}

	uf, err := s.UploadFrame(nil, preload)
	check(t, err)

	// UploadRemaining has no side effects and matches what Upload(uf, 0) uploads.
	remBytes, remItems, err := session.UploadRemaining(uf)
	check(t, err)
	if remItems != 4 || remBytes <= 0 {
		t.Fatalf("UploadRemaining before upload = (%d, %d), want (>0, 4)", remBytes, remItems)
	}
	if st := session.UploadStats(); st.UploadBytes != 0 || st.EncodeBytes != 0 || st.UploadGeometries != 0 {
		t.Fatalf("UploadRemaining mutated UploadStats: %+v", st)
	}

	upBytes, remAfter, err := session.Upload(uf, 0)
	check(t, err)
	if remAfter != 0 || upBytes != remBytes {
		t.Fatalf("Upload(uf, 0) = (%d, %d), want (%d, 0)", upBytes, remAfter, remBytes)
	}

	remBytes2, remItems2, err := session.UploadRemaining(uf)
	check(t, err)
	if remBytes2 != 0 || remItems2 != 0 {
		t.Fatalf("UploadRemaining after full upload = (%d, %d), want (0, 0)", remBytes2, remItems2)
	}

	st := session.UploadStats()
	if st.UploadBytes != upBytes || st.UploadGeometries != 4 || st.UploadTextures < 8 || st.UploadDuration <= 0 {
		t.Fatalf("unexpected UploadStats after Upload: %+v", st)
	}
	if st.EncodeBytes != 0 || st.EncodeGeometries != 0 || st.EncodeTextures != 0 {
		t.Fatalf("unexpected Encode stats after Upload: %+v", st)
	}

	// Steady Upload on an already-uploaded frame allocates nothing.
	if allocs := testing.AllocsPerRun(50, func() {
		_, _, err := session.Upload(uf, 8192)
		check(t, err)
	}); allocs != 0 {
		t.Fatalf("steady GPUSession.Upload AllocsPerRun = %v, want 0", allocs)
	}

	// Rendering the revealed preload group incurs zero Encode uploads.
	check(t, s.SetVisible(preload, true))
	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	_, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}
	f, err := s.StillFrameInto(nil, DefaultCamera(), w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(f, target))

	stAfterShow := session.UploadStats()
	if stAfterShow.EncodeBytes != 0 || stAfterShow.EncodeGeometries != 0 || stAfterShow.EncodeTextures != 0 {
		t.Fatalf("showing pre-uploaded nodes caused Encode uploads: %+v", stAfterShow)
	}

	// Adding an unpreloaded visible node increments Encode counters only.
	liveGeom, _, _ := makeDistinctTexturedCuboid(t, 599)
	_, err = s.SetGeometry("unpreloaded", liveGeom)
	check(t, err)
	f2, err := s.StillFrameInto(f.Draws[:0], DefaultCamera(), w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(f2, target))

	stAfterLive := session.UploadStats()
	if stAfterLive.EncodeBytes <= 0 || stAfterLive.EncodeGeometries != 1 || stAfterLive.EncodeTextures < 2 {
		t.Fatalf("expected Encode counters for unpreloaded node, got %+v", stAfterLive)
	}
	if stAfterLive.UploadBytes != st.UploadBytes {
		t.Fatalf("Encode mutated UploadBytes: %d -> %d", st.UploadBytes, stAfterLive.UploadBytes)
	}

	session.ResetUploadStats()
	if zero := session.UploadStats(); zero != (GPUUploadStats{}) {
		t.Fatalf("ResetUploadStats left non-zero stats: %+v", zero)
	}
}

// UploadTexture and UploadSharedGeometry stage and pin GPU resources without a
// scene node, keep them resident across empty-scene eviction and node removal,
// and release them when ReleaseTexture / ReleaseSharedGeometry is called.
func TestGPUUploadTextureAndSharedGeometryStayResidentWithoutSceneNode(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	baseMesh, tex, _ := makeDistinctTexturedCuboid(t, 701)
	sg, err := NewSharedGeometry(baseMesh)
	check(t, err)

	tb, err := session.UploadTexture(tex)
	check(t, err)
	gb, err := session.UploadSharedGeometry(sg)
	check(t, err)
	if tb <= 0 || gb <= 0 {
		t.Fatalf("expected positive uploaded bytes: tex=%d geom=%d", tb, gb)
	}

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	_, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}

	s := NewScene()
	// Render empty scene: pinned tex and sg must NOT be evicted.
	fEmpty, err := s.StillFrameInto(nil, DefaultCamera(), w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(fEmpty, target))
	session.ResetUploadStats()

	// Attach sg + tex to a node and render: zero Encode uploads!
	id, err := s.SetShared("pinned-mesh", sg)
	check(t, err)
	check(t, s.SetNodeTexture(id, tex))
	fUsed, err := s.StillFrameInto(nil, DefaultCamera(), w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(fUsed, target))
	if st := session.UploadStats(); st.EncodeBytes != 0 || st.EncodeGeometries != 0 || st.EncodeTextures != 0 {
		t.Fatalf("expected 0 Encode uploads for pinned texture & shared geometry, got %+v", st)
	}

	// Remove node and render empty scene: still resident while pinned!
	check(t, s.Remove(id))
	fAfterRemove, err := s.StillFrameInto(nil, DefaultCamera(), w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	check(t, session.Render(fAfterRemove, target))
	if got := gpuSessionBufferBytes(session); got == 0 {
		t.Fatal("pinned SharedGeometry was evicted on Scene.Remove")
	}

	// Unpinning releases both immediately since no Scene references them.
	session.ReleaseTexture(tex)
	session.ReleaseSharedGeometry(sg)
	if got := gpuSessionBufferBytes(session); got != 0 {
		t.Fatalf("buffer bytes after ReleaseSharedGeometry = %d, want 0", got)
	}
	for key := range session.g.textures {
		if key.src == tex {
			t.Fatal("texture remained in cache after ReleaseTexture")
		}
	}
}

// Retiring a texture on a Scene (via SetNodeTexture or Remove) or dropping it
// from a manual Frame releases its per-view bind groups, per-view cache entry,
// and shared GPU texture/sampler across primary and every view created by
// NewView, not just the first view to encode after retirement.
func TestGPUNewViewEvictsRetiredTexturesAcrossAllViews(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	primary, err := NewGPUSession(dev)
	check(t, err)
	defer primary.Close()

	view1, err := primary.NewView()
	check(t, err)
	defer view1.Close()

	view2, err := view1.NewView()
	check(t, err)
	defer view2.Close()

	views := []*GPUSession{primary, view1, view2}

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	_, targetView := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: targetView, Format: format, Width: w, Height: h}
	cam := DefaultCamera()

	mesh1, tex1, _ := makeDistinctTexturedCuboid(t, 801)
	_, tex2, _ := makeDistinctTexturedCuboid(t, 802)

	s := NewScene()
	id, err := s.SetGeometry("box", mesh1)
	check(t, err)

	renderAll := func(f Frame) {
		t.Helper()
		for i, v := range views {
			if err := v.Render(f, target); err != nil {
				t.Fatalf("view %d Render: %v", i, err)
			}
		}
	}

	assertRetiredEverywhere := func(label string, retired *Texture) {
		t.Helper()
		for i, v := range views {
			for key := range v.g.textures {
				if key.src == retired {
					t.Fatalf("%s: retired texture leaked in view %d g.textures", label, i)
				}
			}
		}
		primary.g.shared.mu.Lock()
		defer primary.g.shared.mu.Unlock()
		for key := range primary.g.shared.textures {
			if key.src == retired {
				t.Fatalf("%s: retired texture leaked in shared.textures", label)
			}
		}
		for dk := range primary.g.shared.texData {
			if dk.src == retired {
				t.Fatalf("%s: retired texture data leaked in shared.texData", label)
			}
		}
	}

	// 1. All three views draw tex1.
	f1, err := s.StillFrame(cam, w, h)
	check(t, err)
	renderAll(f1)

	// 2. Replace tex1 with tex2 on the Scene; all three views render f2.
	check(t, s.SetNodeTexture(id, tex2))
	f2, err := s.StillFrame(cam, w, h)
	check(t, err)
	renderAll(f2)
	assertRetiredEverywhere("after SetNodeTexture", tex1)

	// 3. Remove the node completely; all three views render empty f3.
	check(t, s.Remove(id))
	f3, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true})
	check(t, err)
	renderAll(f3)
	assertRetiredEverywhere("after Scene.Remove", tex2)

	// 4. Manual frames (no Scene / sceneLive == nil) across all three views.
	manualMesh, texManual, _ := makeDistinctTexturedCuboid(t, 803)
	fManual := Frame{
		Width: w, Height: h, Matrix: cam.Valid().Matrix(1), Perspective: true,
		Draws: []Draw{{Geometry: manualMesh, World: nt3dmath.Identity()}},
	}
	renderAll(fManual)
	fManualEmpty := Frame{
		Width: w, Height: h, Matrix: cam.Valid().Matrix(1), Perspective: true,
	}
	renderAll(fManualEmpty)
	assertRetiredEverywhere("after manual frame eviction", texManual)
}
