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
