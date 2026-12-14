// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Scene.FrameInto reuses the caller's Draw buffer while giving each returned
// Frame detached Lighting.Lights and ReflectionProbes snapshots so moving
// Camera.Origin or scene light nodes never mutates frames already handed out.
func TestSceneFrameIntoDetachesLightsAndProbesWhileReusingDraws(t *testing.T) {
	s := NewScene() // DefaultLook has directional + fill lights.
	env, err := NewEnvironment(image.NewNRGBA(image.Rect(0, 0, 8, 4)))
	check(t, err)
	var probeBounds nt3dmath.AABB
	probeBounds.Include(nt3dmath.Vec3{X: 990, Y: -2010, Z: -10})
	probeBounds.Include(nt3dmath.Vec3{X: 1010, Y: -1990, Z: 10})
	check(t, s.SetReflectionProbes([]ReflectionProbe{{
		Environment: env,
		Position:    nt3dmath.Vec3{X: 1000, Y: -2000, Z: 0},
		Bounds:      probeBounds,
	}}))

	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.6, Y: 0.6, Z: 0.6}, Color: color.RGBA{R: 200, G: 90, B: 60, A: 255}})
	check(t, err)
	sg, err := NewSharedGeometry(cube)
	check(t, err)

	visID, err := s.SetShared("vis", sg)
	check(t, err)
	check(t, s.SetNodeOrigin(visID, [3]float64{1000, -2000, 0}))
	hidID, err := s.SetShared("hid", sg)
	check(t, err)
	check(t, s.SetVisible(hidID, false))
	farID, err := s.SetShared("far", sg)
	check(t, err)
	check(t, s.SetNodeOrigin(farID, [3]float64{1500, -1500, 0}))

	cam := DefaultCamera()
	cam.Origin = [3]float64{1000, -2000, 0}

	dst := make([]Draw, 0, 8)
	opts := FrameOptions{SkipHidden: true, SkipCulled: true}
	f, err := s.FrameInto(dst, cam, 128, 128, opts)
	check(t, err)
	if len(f.Draws) != 1 || len(f.Lighting.Lights) == 0 || len(f.ReflectionProbes) != 1 {
		t.Fatalf("unexpected initial FrameInto result: draws=%d lights=%d probes=%d", len(f.Draws), len(f.Lighting.Lights), len(f.ReflectionProbes))
	}

	// Draws slice is reused (0 Draw allocations); only the 1 Lights slice and
	// 1 ReflectionProbes slice are allocated so each Frame owns its snapshot.
	step := 0.0
	allocs := testing.AllocsPerRun(50, func() {
		step += 0.01
		cam.Origin = [3]float64{1000 + step, -2000, 0}
		var fErr error
		f, fErr = s.FrameInto(f.Draws[:0], cam, 128, 128, opts)
		if fErr != nil || len(f.Draws) != 1 {
			t.Fatalf("FrameInto: %v, draws=%d", fErr, len(f.Draws))
		}
	})
	if allocs != 2 {
		t.Fatalf("FrameInto with DefaultLook + probes + moving Origin allocs = %v, want 2 (detached Lights + Probes)", allocs)
	}

	// Scene light nodes also allocate only their detached Lights slice (+ Probes) while reusing Draws.
	lightID, err := s.Add(Root, "key-light")
	check(t, err)
	check(t, s.SetNodeOrigin(lightID, [3]float64{1002, -1998, 4}))
	check(t, s.SetNodeLight(lightID, Light{Kind: PointLight, Color: color.RGBA{R: 255, G: 240, B: 220, A: 255}, Intensity: 2}))
	f, err = s.FrameInto(f.Draws[:0], cam, 128, 128, opts)
	check(t, err)
	allocsSceneLights := testing.AllocsPerRun(50, func() {
		var fErr error
		f, fErr = s.FrameInto(f.Draws[:0], cam, 128, 128, opts)
		if fErr != nil || len(f.Lighting.Lights) != 1 {
			t.Fatalf("FrameInto with scene light: %v, lights=%d", fErr, len(f.Lighting.Lights))
		}
	})
	if allocsSceneLights != 2 {
		t.Fatalf("FrameInto with scene light node + probes allocs = %v, want 2", allocsSceneLights)
	}
}

// Frame.StatsInto and Frame.SplatSelectionInto match Frame.Stats and
// Frame.SplatSelection across shared batches, LOD tiers, and budgeted Gaussian
// splats with zero steady-state allocations when reusing StatsScratch.
func TestStatsIntoAndSplatSelectionIntoMatchAndAllocateZero(t *testing.T) {
	s := NewScene()
	tex, err := NewTexture(image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	check(t, err)
	mesh, err := BuildSphere(Sphere{Radius: 0.4, Segments: 8, Rings: 4, Material: &Material{Texture: tex}})
	check(t, err)
	sg, err := NewSharedGeometry(mesh)
	check(t, err)

	_, err = s.SetShared("a", sg)
	check(t, err)
	bID, err := s.SetShared("b", sg)
	check(t, err)
	check(t, s.SetTransform(bID, nt3dmath.Translation(nt3dmath.Vec3{X: 0.5})))

	lodID, err := s.Add(Root, "lod-item")
	check(t, err)
	check(t, s.SetLOD(lodID, []LODLevel{
		{MaxDistance: 20, Shared: sg},
		{MaxDistance: 100, Shared: sg},
	}))

	splats := lodCloud(t, 200, 64)
	_, err = s.SetGeometry("splats", splats)
	check(t, err)

	cam := DefaultCamera()
	cam.Distance = 8
	f, err := s.Frame(cam, 96, 96)
	check(t, err)
	f.SplatBudget = 30
	f.DynamicLines = []Vertex{
		{Position: nt3dmath.Vec3{X: -0.5}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
		{Position: nt3dmath.Vec3{X: 0.5}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
	}

	wantStats := f.Stats()
	wantDrawn, wantResident := f.SplatSelection()

	if gotNil := f.StatsInto(nil); gotNil != wantStats {
		t.Fatalf("StatsInto(nil) = %+v, want %+v", gotNil, wantStats)
	}
	if d, r := f.SplatSelectionInto(nil); d != wantDrawn || r != wantResident {
		t.Fatalf("SplatSelectionInto(nil) = (%d, %d), want (%d, %d)", d, r, wantDrawn, wantResident)
	}

	var scratch StatsScratch
	if got := f.StatsInto(&scratch); got != wantStats {
		t.Fatalf("StatsInto(&scratch) = %+v, want %+v", got, wantStats)
	}
	if d, r := f.SplatSelectionInto(&scratch); d != wantDrawn || r != wantResident {
		t.Fatalf("SplatSelectionInto(&scratch) = (%d, %d), want (%d, %d)", d, r, wantDrawn, wantResident)
	}

	statsAllocs := testing.AllocsPerRun(50, func() {
		if got := f.StatsInto(&scratch); got != wantStats {
			t.Fatalf("StatsInto mismatch: %+v", got)
		}
	})
	if statsAllocs != 0 {
		t.Fatalf("Frame.StatsInto AllocsPerRun = %v, want 0", statsAllocs)
	}

	splatAllocs := testing.AllocsPerRun(50, func() {
		if d, r := f.SplatSelectionInto(&scratch); d != wantDrawn || r != wantResident {
			t.Fatalf("SplatSelectionInto mismatch: (%d, %d)", d, r)
		}
	})
	if splatAllocs != 0 {
		t.Fatalf("Frame.SplatSelectionInto AllocsPerRun = %v, want 0", splatAllocs)
	}
}

// Scene.GeometryCount tracks geometry-bearing nodes in O(1) across add, replace,
// LOD, subtree removal, and Clear, and Frame.Omitted reports the hidden and
// frustum-culled draws pruned by FrameInto / StillFrameInto.
func TestSceneGeometryCountAndFrameOmittedTrackPruningInConstantTime(t *testing.T) {
	s := NewScene()
	if s.GeometryCount() != 0 {
		t.Fatalf("empty Scene.GeometryCount() = %d, want 0", s.GeometryCount())
	}

	group, err := s.Add(Root, "district")
	check(t, err)
	if s.GeometryCount() != 0 {
		t.Fatalf("group-only Scene.GeometryCount() = %d, want 0", s.GeometryCount())
	}

	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Color: color.RGBA{R: 180, G: 180, B: 200, A: 255}})
	check(t, err)
	sg, err := NewSharedGeometry(cube)
	check(t, err)

	// 1. Visible in-view node (set geometry, then replace with shared -> count stays 1).
	visID, err := s.SetGeometry("in-view", cube)
	check(t, err)
	if s.GeometryCount() != 1 {
		t.Fatalf("GeometryCount after SetGeometry = %d, want 1", s.GeometryCount())
	}
	check(t, s.SetNodeShared(visID, sg))
	if s.GeometryCount() != 1 {
		t.Fatalf("GeometryCount after SetNodeShared replace = %d, want 1", s.GeometryCount())
	}

	// 2. Visible off-screen node (frustum culled).
	culledID, err := s.SetShared("culled", sg)
	check(t, err)
	check(t, s.SetTransform(culledID, nt3dmath.Translation(nt3dmath.Vec3{X: 400, Y: 400, Z: 0})))

	// 3. Hidden subtree containing 2 geometry nodes + 1 empty child group.
	hidGroup, err := s.Add(group, "hidden-sub")
	check(t, err)
	hidA, err := s.Add(hidGroup, "hid-a")
	check(t, err)
	check(t, s.SetNodeGeometry(hidA, cube))
	hidB, err := s.Add(hidGroup, "hid-b")
	check(t, err)
	check(t, s.SetNodeShared(hidB, sg))
	_, err = s.Add(hidGroup, "hid-empty")
	check(t, err)
	check(t, s.SetVisible(hidGroup, false))

	// 4. Visible LOD node beyond its final MaxDistance (hidden by LOD range).
	lodFarID, err := s.Add(Root, "lod-beyond-range")
	check(t, err)
	check(t, s.SetTransform(lodFarID, nt3dmath.Translation(nt3dmath.Vec3{Z: -80})))
	check(t, s.SetLOD(lodFarID, []LODLevel{{MaxDistance: 10, Shared: sg}}))

	if s.GeometryCount() != 5 {
		t.Fatalf("GeometryCount = %d, want 5", s.GeometryCount())
	}

	cam := DefaultCamera()

	full, err := s.Frame(cam, 96, 96)
	check(t, err)
	if h, c := full.Omitted(); h != 0 || c != 0 || len(full.Draws) != 5 {
		t.Fatalf("Scene.Frame: draws=%d omitted=(%d,%d), want draws=5 omitted=(0,0)", len(full.Draws), h, c)
	}

	fSkipHid, err := s.FrameInto(nil, cam, 96, 96, FrameOptions{SkipHidden: true})
	check(t, err)
	if h, c := fSkipHid.Omitted(); h != 3 || c != 0 || len(fSkipHid.Draws) != 2 {
		t.Fatalf("SkipHidden: draws=%d omitted=(%d,%d), want draws=2 omitted=(3,0)", len(fSkipHid.Draws), h, c)
	}

	fSkipBoth, err := s.StillFrameInto(nil, cam, 96, 96, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	if h, c := fSkipBoth.Omitted(); h != 3 || c != 1 || len(fSkipBoth.Draws) != 1 {
		t.Fatalf("SkipHidden+SkipCulled: draws=%d omitted=(%d,%d), want draws=1 omitted=(3,1)", len(fSkipBoth.Draws), h, c)
	}

	fSkipCullOnly, err := s.FrameInto(nil, cam, 96, 96, FrameOptions{SkipHidden: false, SkipCulled: true})
	check(t, err)
	if h, c := fSkipCullOnly.Omitted(); h != 0 || c != 1 || len(fSkipCullOnly.Draws) != 4 {
		t.Fatalf("SkipCulled only: draws=%d omitted=(%d,%d), want draws=4 omitted=(0,1)", len(fSkipCullOnly.Draws), h, c)
	}

	// Removing group removes hidGroup's 2 geometry nodes (leaving 3).
	check(t, s.Remove(group))
	if s.GeometryCount() != 3 {
		t.Fatalf("GeometryCount after Remove(group) = %d, want 3", s.GeometryCount())
	}
	s.Clear()
	if s.GeometryCount() != 0 {
		t.Fatalf("GeometryCount after Clear() = %d, want 0", s.GeometryCount())
	}
}
