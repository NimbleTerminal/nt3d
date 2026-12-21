// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Hardware WebGPU rendering of a dense synthetic city with layered textures,
// per-layer outlines and seam creases, cutout and transparent geometry,
// SharedGeometry instancing, directional sun shadows, GPU RequestPick, and
// SetReleaseCPU(true) agrees between Occlude: true and Occlude: false and
// matches software within golden tolerance.
func TestGPUOcclusionCityParityShadowsPickAndReleaseCPU(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	city := buildSyntheticCity(t, syntheticCityOptions{
		gridBlocks:     6,
		subdivWall:     3,
		withOccluders:  true,
		withOutlines:   true,
		withExtras:     true,
		withSunShadows: true,
	})
	const w, h = 256, 144
	texOff, viewOff := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texOn, viewOn := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	targetOff := GPUTarget{Color: viewOff, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}
	targetOn := GPUTarget{Color: viewOn, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	var scratch OcclusionScratch
	for _, tc := range []struct {
		name string
		cam  Camera
	}{
		{name: "street-18m", cam: city.streetCam},
		{name: "low-flight-70m", cam: city.flightCam},
	} {
		fOff, err := city.scene.StillFrameInto(nil, tc.cam, w, h, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		check(t, err)
		fOn, err := city.scene.StillFrameInto(nil, tc.cam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		check(t, err)

		if fOn.Stats().OccludedTriangles < fOff.Stats().Triangles/2 {
			t.Fatalf("%s: expected >= 50%% occluded triangles, got off=%d occluded=%d",
				tc.name, fOff.Stats().Triangles, fOn.Stats().OccludedTriangles)
		}

		// Queue 4 GPU picks across the street viewport on both Occlude: false and Occlude: true
		// to verify FirstVertex triangle indexing (vi/3u) matches identically on sub-node spans.
		pickCoords := [][2]int{{64, 72}, {128, 80}, {192, 68}, {96, 110}}
		for _, pt := range pickCoords {
			_, err := sess.RequestPick(targetOff, pt[0], pt[1])
			check(t, err)
		}
		check(t, sess.Render(fOff, targetOff))
		dev.Poll(wgpu.PollWait)
		hitsOff := sess.PollPick()
		if len(hitsOff) != len(pickCoords) {
			t.Fatalf("%s: PollPick(off) returned %d hits, want %d", tc.name, len(hitsOff), len(pickCoords))
		}

		for _, pt := range pickCoords {
			_, err := sess.RequestPick(targetOn, pt[0], pt[1])
			check(t, err)
		}
		check(t, sess.Render(fOn, targetOn))
		dev.Poll(wgpu.PollWait)
		hitsOn := sess.PollPick()
		if len(hitsOn) != len(pickCoords) {
			t.Fatalf("%s: PollPick(on) returned %d hits, want %d", tc.name, len(hitsOn), len(pickCoords))
		}
		for i := range pickCoords {
			a, b := hitsOff[i], hitsOn[i]
			if a.Hit != b.Hit || a.Node != b.Node || a.Primitive != b.Primitive || a.Index != b.Index || a.Datum != b.Datum {
				t.Fatalf("%s: GPU pick %d at (%d,%d) differed: off=%+v on=%+v",
					tc.name, i, pickCoords[i][0], pickCoords[i][1], a, b)
			}
		}

		gpuOff := readHostTarget(t, dev, texOff, w, h, gputypes.TextureFormatRGBA8Unorm, false)
		gpuOn := readHostTarget(t, dev, texOn, w, h, gputypes.TextureFormatRGBA8Unorm, false)
		diffPx, maxDelta := countDiffPixels(gpuOff, gpuOn)
		if maxDelta > 2 || diffPx > (w*h)/200 {
			t.Fatalf("%s: GPU Occlude true vs false differed at %d pixels (max channel delta %d)",
				tc.name, diffPx, maxDelta)
		}

		// Compare GPU Occlude: true against software reference within standard anti-aliased edge/PCF tolerance.
		swImg := softwareRender(fOff)
		var bigDiff int
		for y := range h {
			for x := range w {
				if !closeRGB(at(gpuOn, x, y), at(swImg, x, y), 36) {
					bigDiff++
				}
			}
		}
		if float64(bigDiff)/float64(w*h) > 0.04 {
			t.Fatalf("%s: GPU Occlude true vs software had %d/%d pixels >36 apart (%.2f%%)",
				tc.name, bigDiff, w*h, 100*float64(bigDiff)/float64(w*h))
		}
	}

	// Enable SetReleaseCPU(true), upload and release all CPU vertex/index arrays across the scene,
	// then render a new camera pose with Occlude: true and verify sub-node occlusion + rendering still match!
	sess.SetReleaseCPU(true)
	fAll, err := city.scene.StillFrame(city.highCam, w, h)
	check(t, err)
	check(t, sess.Render(fAll, targetOff))
	if city.sharedProp != nil && city.sharedProp.HasCPU() {
		t.Fatal("expected SetReleaseCPU(true) to release CPU slices on sharedProp")
	}

	fTurnOff, err := city.scene.StillFrameInto(nil, city.turnCam, w, h, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
		Occlude:    false,
	})
	check(t, err)
	fTurnOn, err := city.scene.StillFrameInto(nil, city.turnCam, w, h, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	if fTurnOn.Stats().OccludedTriangles < fTurnOff.Stats().Triangles/2 {
		t.Fatalf("after SetReleaseCPU(true), occluded triangles = %d / %d, want >= 50%%",
			fTurnOn.Stats().OccludedTriangles, fTurnOff.Stats().Triangles)
	}
	check(t, sess.Render(fTurnOff, targetOff))
	check(t, sess.Render(fTurnOn, targetOn))
	gpuTurnOff := readHostTarget(t, dev, texOff, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	gpuTurnOn := readHostTarget(t, dev, texOn, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	if diffPx, maxDelta := countDiffPixels(gpuTurnOff, gpuTurnOn); maxDelta > 2 || diffPx > (w*h)/200 {
		t.Fatalf("after SetReleaseCPU(true), GPU Occlude true vs false differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}
}

// A camera-occluded tall tower behind a near wall still casts its directional
// shadow onto the visible street on hardware WebGPU, matching Occlude: false.
func TestGPUOcclusionPreservesShadowFromOccludedTallCaster(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 130, G: 155, B: 190, A: 255}
	look.Lighting = Lighting{
		Ambient: Ambient{
			Sky:    color.RGBA{R: 70, G: 80, B: 95, A: 255},
			Ground: color.RGBA{R: 35, G: 35, B: 38, A: 255},
		},
		Lights: []Light{{
			Kind:      DirectionalLight,
			Direction: nt3dmath.Vec3{X: 0.62, Y: 0.68, Z: 0.39},
			Color:     color.RGBA{R: 255, G: 248, B: 235, A: 255},
			Intensity: 1.4,
			Shadows:   true,
		}},
	}
	s.SetLook(look)

	mat := &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.8}}
	street, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 120, Y: 120, Z: 1}, Color: color.RGBA{R: 205, G: 202, B: 195, A: 255}, Material: mat})
	check(t, err)
	gid, err := s.SetGeometry("street", street)
	check(t, err)
	check(t, s.SetTransform(gid, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.5})))

	wall, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 24, Y: 3, Z: 18}, Color: color.RGBA{R: 175, G: 150, B: 132, A: 255}, Material: mat})
	check(t, err)
	var wallOcc nt3dmath.AABB
	wallOcc.Include(nt3dmath.Vec3{X: -12, Y: -1.5, Z: -9})
	wallOcc.Include(nt3dmath.Vec3{X: 12, Y: 1.5, Z: 9})
	wall.Occluders = []Occluder{{Box: wallOcc}}
	wid, err := s.SetGeometry("near-wall", wall)
	check(t, err)
	check(t, s.SetTransform(wid, nt3dmath.Translation(nt3dmath.Vec3{X: 7, Y: 0, Z: 9})))

	tower, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 6, Y: 6, Z: 20}, Color: color.RGBA{R: 135, G: 145, B: 165, A: 255}, Material: mat})
	check(t, err)
	tid, err := s.SetGeometry("hidden-tall-caster", tower)
	check(t, err)
	check(t, s.SetTransform(tid, nt3dmath.Translation(nt3dmath.Vec3{X: 5, Y: 12, Z: 10})))

	bunker, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 6, Y: 6, Z: 5}, Color: color.RGBA{R: 150, G: 120, B: 110, A: 255}, Material: mat})
	check(t, err)
	bid, err := s.SetGeometry("hidden-bunker", bunker)
	check(t, err)
	check(t, s.SetTransform(bid, nt3dmath.Translation(nt3dmath.Vec3{X: 8, Y: 26, Z: 2.5})))

	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 0, Y: 0, Z: 4.5},
		Distance:   17,
		Azimuth:    -76,
		Elevation:  -3.0,
		FOV:        68,
		Near:       0.5,
		Far:        300,
	}
	const w, h = 192, 128
	texOff, viewOff := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texOn, viewOn := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)

	fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)
	fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: true})
	check(t, err)
	if fOn.Occluded() < 2 {
		t.Fatalf("expected >= 2 camera-occluded draws, got %d", fOn.Occluded())
	}

	check(t, sess.Render(fOff, GPUTarget{Color: viewOff, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}))
	check(t, sess.Render(fOn, GPUTarget{Color: viewOn, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}))
	gpuOff := readHostTarget(t, dev, texOff, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	gpuOn := readHostTarget(t, dev, texOn, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	if diffPx, maxDelta := countDiffPixels(gpuOff, gpuOn); diffPx != 0 {
		t.Fatalf("GPU shadow picture with Occlude true differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}
}

// Automatic mesh-cluster occlusion (no Geometry.Occluders and no Boxes) keeps
// hiding street-level triangles across six consecutive frames on a GPUSession
// with SetReleaseCPU(true), matching a session that retains CPU copies.
func TestGPUOcclusionAutoClustersSurviveReleaseCPU(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sessRel, err := NewGPUSession(dev)
	check(t, err)
	defer sessRel.Close()
	sessRel.SetReleaseCPU(true)

	sessKeep, err := NewGPUSession(dev)
	check(t, err)
	defer sessKeep.Close()

	buildAutoCity := func() *Scene {
		s := NewScene()
		look := DefaultLook()
		look.Background = color.RGBA{R: 132, G: 158, B: 196, A: 255}
		look.Lighting = Lighting{
			Ambient: Ambient{
				Sky:    color.RGBA{R: 78, G: 92, B: 112, A: 255},
				Ground: color.RGBA{R: 40, G: 38, B: 36, A: 255},
			},
			Lights: []Light{{
				Kind:      DirectionalLight,
				Direction: nt3dmath.Vec3{X: 0.55, Y: 0.62, Z: 0.56},
				Color:     color.RGBA{R: 255, G: 247, B: 232, A: 255},
				Intensity: 1.35,
				Shadows:   true,
			}},
		}
		s.SetLook(look)

		arrayTex, layerTable := makeCityLayerTextures(t)
		tileMat := &Material{
			Shading: ShadePBR,
			Texture: arrayTex,
			Repeat:  true,
			Layers:  layerTable,
			PBR:     PBRStyle{Roughness: 0.78},
		}
		const grid = 5
		const tileSpan = float32(96.0)
		halfSpan := float32(grid) * tileSpan * 0.5
		for gy := range grid {
			for gx := range grid {
				tx0 := -halfSpan + float32(gx)*tileSpan
				ty0 := -halfSpan + float32(gy)*tileSpan

				terrain := Geometry{Material: tileMat}
				for st := range 48 {
					if (gx+gy)%2 == 0 {
						appendTerrainStrip94(&terrain, tx0+float32(st)*2.0, ty0, 0, tileSpan, 2.0, 0, 0, 0.35, 2, white)
					} else {
						appendTerrainStrip94(&terrain, tx0, ty0+float32(st)*2.0, tileSpan, 0, 0, 2.0, 0, 0.35, 2, white)
					}
				}
				_, err := s.SetGeometry("t-"+string(rune('a'+gx))+string(rune('a'+gy)), terrain)
				check(t, err)

				bx0, by0 := tx0+11.0, ty0+11.0
				walls := Geometry{
					Material: tileMat,
					Outline: OutlineStyle{
						Width:  1.5,
						Crease: 35,
						Color:  color.RGBA{R: 20, G: 22, B: 28, A: 255},
					},
				}
				for ly := range 2 {
					for lx := range 2 {
						seed := uint32(gx*59 + gy*113 + lx*17 + ly*29 + 7)
						lotX := bx0 + float32(lx)*38.0
						lotY := by0 + float32(ly)*38.0
						w := float32(32.0 + float32(seed%4))
						d := float32(32.0 + float32((seed>>2)%4))
						h := float32(42.0 + float32((seed*13)%68))
						appendLBuildingMesh(&walls, lotX, lotY, w, d, w*0.62, d*0.62, 0, h, 8, uint16((int(seed)+lx+ly)%3), white, (lx+ly)%2 == 0)
					}
				}
				_, err = s.SetGeometry("b-"+string(rune('a'+gx))+string(rune('a'+gy)), walls)
				check(t, err)
			}
		}
		return s
	}

	sceneRel := buildAutoCity()
	sceneKeep := buildAutoCity()

	const w, h = 320, 180
	texRel, viewRel := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texKeep, viewKeep := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texOff, viewOff := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	targetRel := GPUTarget{Color: viewRel, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}
	targetKeep := GPUTarget{Color: viewKeep, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}
	targetOff := GPUTarget{Color: viewOff, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 35, Y: 18, Z: 21},
		Distance:   75,
		Azimuth:    -164,
		Elevation:  12,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}

	var drawsRel, drawsKeep []Draw
	var scratchRel, scratchKeep OcclusionScratch
	for frameIdx := range 6 {
		// Advance slightly after frame 2 so both static and moving frames after
		// CPU release exercise freshly uncovered and already-released tiles.
		stepCam := cam
		if frameIdx >= 3 {
			stepCam.Azimuth += float64(frameIdx-2) * 3.5
		}
		fRel, err := sceneRel.FrameInto(drawsRel[:0], stepCam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratchRel,
		})
		check(t, err)
		drawsRel = fRel.Draws

		fKeep, err := sceneKeep.FrameInto(drawsKeep[:0], stepCam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratchKeep,
		})
		check(t, err)
		drawsKeep = fKeep.Draws

		occRel := fRel.Stats().OccludedTriangles
		occKeep := fKeep.Stats().OccludedTriangles
		if occKeep <= 0 {
			t.Fatalf("frame %d: reference keep-CPU session occluded 0 triangles", frameIdx)
		}
		if occRel != occKeep {
			t.Fatalf("frame %d: SetReleaseCPU(true) occluded %d triangles, want %d (drawn=%d)",
				frameIdx, occRel, occKeep, fRel.Stats().Triangles)
		}

		check(t, sessRel.Render(fRel, targetRel))
		check(t, sessKeep.Render(fKeep, targetKeep))
		if frameIdx == 0 && sessRel.ReleasedCPUBytes() <= 0 {
			t.Fatalf("frame 0: expected positive ReleasedCPUBytes, got %d", sessRel.ReleasedCPUBytes())
		}
	}

	// Verify final post-release GPU picture matches both keep-CPU and Occlude: false!
	finalCam := cam
	finalCam.Azimuth += 3 * 3.5
	fOff, err := sceneKeep.FrameInto(nil, finalCam, w, h, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
		Occlude:    false,
	})
	check(t, err)
	check(t, sessKeep.Render(fOff, targetOff))

	imgRel := readHostTarget(t, dev, texRel, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	imgKeep := readHostTarget(t, dev, texKeep, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	imgOff := readHostTarget(t, dev, texOff, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	if diffPx, maxDelta := countDiffPixels(imgRel, imgKeep); diffPx != 0 {
		t.Fatalf("post-release GPU picture differed from keep-CPU at %d pixels (max delta %d)", diffPx, maxDelta)
	}
	if diffPx, maxDelta := countDiffPixels(imgRel, imgOff); maxDelta > 2 || diffPx > (w*h)/200 {
		t.Fatalf("post-release GPU Occlude true vs false differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}
}

// A creased mesh whose first uploaded frames keep it only as a camera-occluded
// shadow caster builds and retains its static crease edges before SetReleaseCPU
// drops its CPU slices, so later frames that bring it into direct view neither
// fail with ErrCPUReleased (crease) nor lose its crease lines.
func TestGPUOcclusionShadowOnlyCreasedMeshDrawsCreasesAfterReleaseCPU(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	sess.SetReleaseCPU(true) // Default SetSkipReleasedCPU(false): missing crease would error.

	refSess, err := NewGPUSession(dev)
	check(t, err)
	defer refSess.Close()

	noCreaseSess, err := NewGPUSession(dev)
	check(t, err)
	defer noCreaseSess.Close()

	buildScene := func(withCrease bool) *Scene {
		s := NewScene()
		look := DefaultLook()
		look.Background = color.RGBA{R: 150, G: 170, B: 200, A: 255}
		look.Lighting = Lighting{
			Ambient: Ambient{
				Sky:    color.RGBA{R: 95, G: 105, B: 120, A: 255},
				Ground: color.RGBA{R: 45, G: 45, B: 48, A: 255},
			},
			Lights: []Light{{
				Kind:      DirectionalLight,
				Direction: nt3dmath.Vec3{X: 0.58, Y: 0.64, Z: 0.50},
				Color:     color.RGBA{R: 255, G: 248, B: 235, A: 255},
				Intensity: 1.35,
				Shadows:   true,
			}},
		}
		s.SetLook(look)

		mat := &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.75}}
		street, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 140, Y: 140, Z: 1}, Color: color.RGBA{R: 205, G: 202, B: 195, A: 255}, Material: mat})
		check(t, err)
		gid, err := s.SetGeometry("street", street)
		check(t, err)
		check(t, s.SetTransform(gid, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.5})))

		wall, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 28, Y: 3, Z: 20}, Color: color.RGBA{R: 175, G: 150, B: 132, A: 255}, Material: mat})
		check(t, err)
		wid, err := s.SetGeometry("near-wall", wall)
		check(t, err)
		check(t, s.SetTransform(wid, nt3dmath.Translation(nt3dmath.Vec3{X: 6, Y: 0, Z: 10})))

		tower, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 8, Y: 8, Z: 22}, Color: color.RGBA{R: 220, G: 225, B: 235, A: 255}, Material: mat})
		check(t, err)
		tower.Outline = OutlineStyle{
			Width: 2.5,
			Color: color.RGBA{R: 10, G: 12, B: 18, A: 255},
		}
		if withCrease {
			tower.Outline.Crease = 30
		}
		tid, err := s.SetGeometry("backdrop-creased-caster", tower)
		check(t, err)
		check(t, s.SetTransform(tid, nt3dmath.Translation(nt3dmath.Vec3{X: 5, Y: 14, Z: 11})))
		return s
	}

	s := buildScene(true)
	refScene := buildScene(true)
	noCreaseScene := buildScene(false)

	const w, h = 192, 128
	texGot, viewGot := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texRef, viewRef := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texNoC, viewNoC := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	tgtGot := GPUTarget{Color: viewGot, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}
	tgtRef := GPUTarget{Color: viewRef, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}
	tgtNoC := GPUTarget{Color: viewNoC, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}

	// Frame 0: camera sits in front of near-wall so backdrop-creased-caster is
	// completely camera-occluded (in auto-cluster mode!) while still kept in
	// f0.Draws as a directional shadow caster and uploaded + CPU-released.
	occludedCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 5, Y: 0, Z: 7},
		Distance:   15,
		Azimuth:    -90,
		Elevation:  -2,
		FOV:        68,
		Near:       0.5,
		Far:        300,
	}
	var scratch OcclusionScratch
	f0, err := s.FrameInto(nil, occludedCam, w, h, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)

	foundShadowOnlyCreased := false
	for i := range f0.Draws {
		d := &f0.Draws[i]
		if d.Name == "backdrop-creased-caster" && d.state.cameraOccluded && d.creased() {
			foundShadowOnlyCreased = true
		}
	}
	if !foundShadowOnlyCreased {
		t.Fatal("expected backdrop-creased-caster to be cameraOccluded shadow caster on frame 0")
	}
	check(t, sess.Render(f0, tgtGot))

	// Frame 1: move camera behind/beside near-wall looking straight at
	// backdrop-creased-caster so its crease lines are in full direct view.
	revealCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 5, Y: 14, Z: 11},
		Distance:   24,
		Azimuth:    38,
		Elevation:  22,
		FOV:        55,
		Near:       0.5,
		Far:        300,
	}
	f1, err := s.FrameInto(nil, revealCam, w, h, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	for i := range f1.Draws {
		if f1.Draws[i].Name == "backdrop-creased-caster" && !f1.Draws[i].state.cpuReleased() {
			t.Fatal("expected backdrop-creased-caster CPU copy to have been released on frame 0")
		}
	}
	if err := sess.Render(f1, tgtGot); err != nil {
		t.Fatalf("rendering revealed shadow-caster creased mesh after CPU release failed: %v", err)
	}

	fRef, err := refScene.FrameInto(nil, revealCam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, refSess.Render(fRef, tgtRef))

	fNoC, err := noCreaseScene.FrameInto(nil, revealCam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	check(t, noCreaseSess.Render(fNoC, tgtNoC))

	imgGot := readHostTarget(t, dev, texGot, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	imgRef := readHostTarget(t, dev, texRef, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	imgNoC := readHostTarget(t, dev, texNoC, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	if diffPx, maxDelta := countDiffPixels(imgGot, imgRef); diffPx != 0 {
		t.Fatalf("revealed creased mesh differed from reference at %d pixels (max delta %d)", diffPx, maxDelta)
	}
	if diffNoC, _ := countDiffPixels(imgGot, imgNoC); diffNoC < 40 {
		t.Fatalf("expected visible interior crease lines on revealed mesh, but differed from uncreased control at only %d pixels", diffNoC)
	}
}

// When a merged multi-building draw is partly occluded (hasVisSpans == true, so
// only its visible foreground clusters draw in the camera pass), its hidden
// clusters still cast shadows into the GPU shadow map onto visible receivers.
func TestGPUOcclusionPartlyOccludedMergedDrawCastsHiddenClusterShadow(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()

	s, cam := buildPartlyOccludedMergedShadowScene(t, true)
	sNoTower, _ := buildPartlyOccludedMergedShadowScene(t, false)
	const w, h = 192, 128
	texOff, viewOff := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texOn, viewOn := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
	texNoT, viewNoT := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)

	fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)
	fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: true})
	check(t, err)
	fNoT, err := sNoTower.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)

	foundPartial := false
	for i := range fOn.Draws {
		d := &fOn.Draws[i]
		if d.Name == "merged-annex-and-hidden-tower" && !d.state.cameraOccluded && d.state.hasVisSpans {
			foundPartial = true
		}
	}
	if !foundPartial || fOn.Stats().OccludedClusters == 0 {
		t.Fatalf("expected merged-annex-and-hidden-tower to be partly occluded (hasVisSpans=true), occludedClusters=%d", fOn.Stats().OccludedClusters)
	}

	check(t, sess.Render(fOff, GPUTarget{Color: viewOff, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}))
	check(t, sess.Render(fOn, GPUTarget{Color: viewOn, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}))
	check(t, sess.Render(fNoT, GPUTarget{Color: viewNoT, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h}))
	gpuOff := readHostTarget(t, dev, texOff, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	gpuOn := readHostTarget(t, dev, texOn, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	gpuNoT := readHostTarget(t, dev, texNoT, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	if diffPx, maxDelta := countDiffPixels(gpuOff, gpuOn); diffPx != 0 {
		t.Fatalf("partly occluded GPU shadow picture differed from Occlude false at %d pixels (max delta %d)", diffPx, maxDelta)
	}
	if shadowPx, _ := countDiffPixels(gpuOn, gpuNoT); shadowPx < 50 {
		t.Fatalf("expected hidden cluster of partly occluded merged draw to cast visible GPU street shadow, got only %d shadowed pixels", shadowPx)
	}
}
