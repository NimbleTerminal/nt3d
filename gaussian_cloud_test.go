// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"slices"
	"sync"
	"testing"

	"nimbleterminal.dev/nt3d/clod"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/sh"
)

// A clustered GaussianCloud keeps its base clusters verbatim and appends each
// non-empty patch as clusters of its own, so budgeted splat LOD remains active
// across Insert, Remove, and ClearPatches without mutating earlier snapshots.
func TestGaussianCloudKeepsBaseClustersAndClustersPatches(t *testing.T) {
	base, positions := clusteredGaussians(t, 400)
	set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 32})
	check(t, err)
	origClusters := slices.Clone(set.Clusters)
	origOrder := slices.Clone(set.Order)
	base.Clusters = set

	pal := &SHPalette{
		Degree:       1,
		Coefficients: []nt3dsh.RGB{{0.1, -0.05, 0.08}, {-0.04, 0.12, -0.02}, {0.03, 0.01, -0.06}},
	}
	base.GaussianSH = make([]nt3dsh.RGB, len(base.Points))
	base.GaussianSHLabels = make([]uint16, len(base.Points))
	for i := range base.Points {
		base.GaussianSH[i] = nt3dsh.RGB{-0.1, 0.05, 0.1}
	}
	base.GaussianSHPalette = pal

	cloud, err := NewGaussianCloud(base)
	check(t, err)

	// Empty 0-point patches add no clusters and keep the base Set pointer.
	emptyID, err := cloud.Insert(nil)
	check(t, err)
	if got := cloud.Geometry().Clusters; got != set {
		t.Fatalf("cloud with only an empty patch has clusters %p, want base %p", got, set)
	}

	makePatch := func(cx, cz float32, n int, col color.NRGBA) []Point {
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				img.SetNRGBA(x, y, col)
			}
		}
		pts, err := BuildFlatGaussians(FlatGaussians{
			Image:        img,
			Center:       nt3dmath.Vec3{X: cx, Y: -0.4, Z: cz},
			Normal:       nt3dmath.Vec3{Y: -1},
			Up:           nt3dmath.Vec3{Z: 1},
			Width:        0.5,
			Height:       0.5,
			NormalOffset: 0.02,
			Columns:      n,
			Rows:         n,
		})
		check(t, err)
		return pts
	}

	patchA := makePatch(-0.3, 0.1, 18, color.NRGBA{R: 250, G: 60, B: 80, A: 255}) // 324 > DefaultClusterSize (256) -> 2 clusters
	patchB := makePatch(0.3, -0.1, 6, color.NRGBA{R: 40, G: 210, B: 250, A: 255}) // 36 -> 1 cluster

	idA, err := cloud.Insert(patchA)
	check(t, err)
	g1 := cloud.Geometry()
	check(t, g1.Validate())
	if g1.Clusters == nil {
		t.Fatal("patched cloud dropped Clusters")
	}
	if !slices.Equal(g1.Clusters.Clusters[:len(origClusters)], origClusters) {
		t.Fatal("base clusters changed after Insert")
	}
	if !slices.Equal(g1.Clusters.Order[:len(origOrder)], origOrder) {
		t.Fatal("base cluster order changed after Insert")
	}
	if len(g1.Clusters.Clusters) <= len(origClusters)+1 {
		t.Fatalf("324-splat patch produced %d extra clusters, want >= 2", len(g1.Clusters.Clusters)-len(origClusters))
	}
	if want := GeometryBounds(g1); g1.Bounds != want {
		t.Fatalf("g1.Bounds = %v, want %v", g1.Bounds, want)
	}

	// Budgeted LOD thins the patched cloud instead of paying all resident splats as fixed.
	scene := NewScene()
	scene.SetSplatBudget(120)
	nodeID, err := scene.SetGeometry("tile", g1)
	check(t, err)
	cam := DefaultCamera()
	cam.Distance = 8
	f1, err := scene.Frame(cam, 96, 80)
	check(t, err)
	drawn, resident := f1.SplatSelection()
	if resident != len(base.Points)+len(patchA) {
		t.Fatalf("resident = %d, want %d", resident, len(base.Points)+len(patchA))
	}
	// Each visible cluster rounds up (math.Ceil, min 1), so drawn stays near
	// 120 (+ at most one splat per cluster) rather than all 724 resident splats.
	maxRounded := 120 + len(g1.Clusters.Clusters)
	if drawn == 0 || drawn > maxRounded {
		t.Fatalf("drawn = %d under budget 120 (resident %d), want 1..%d", drawn, resident, maxRounded)
	}

	// Concurrent Frame rendering of g1 while inserting patchB and removing patchA must be race-free.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 8 {
			_ = softwareRender(f1)
		}
	}()

	idB, err := cloud.Insert(patchB)
	check(t, err)
	g2 := cloud.Geometry()
	check(t, g2.Validate())
	check(t, scene.SetNodeGeometry(nodeID, g2))

	if !cloud.Remove(idA) {
		t.Fatal("Remove(idA) = false")
	}
	g3 := cloud.Geometry()
	check(t, g3.Validate())
	if len(g3.Points) != len(base.Points)+len(patchB) {
		t.Fatalf("after removing patchA, point count = %d, want %d", len(g3.Points), len(base.Points)+len(patchB))
	}
	if g3.Clusters == nil || !slices.Equal(g3.Clusters.Clusters[:len(origClusters)], origClusters) {
		t.Fatal("base clusters not preserved after removing middle patch")
	}
	if want := GeometryBounds(g3); g3.Bounds != want {
		t.Fatalf("g3.Bounds = %v, want %v", g3.Bounds, want)
	}
	check(t, scene.SetNodeGeometry(nodeID, g3))

	wg.Wait()

	// Removing the last non-empty patch (leaving emptyID) restores the base Set pointer.
	if !cloud.Remove(idB) {
		t.Fatal("Remove(idB) = false")
	}
	if got := cloud.Geometry().Clusters; got != set {
		t.Fatalf("with only empty patch remaining, clusters = %p, want base %p", got, set)
	}
	if !cloud.Remove(emptyID) {
		t.Fatal("Remove(emptyID) = false")
	}
	if !slices.Equal(set.Clusters, origClusters) || !slices.Equal(set.Order, origOrder) {
		t.Fatal("caller's base clod.Set was mutated")
	}
}

// Incremental patch insertions reuse the cloud's working buffers without
// re-cloning the base splat array on each new patch, and cached Geometry()
// calls allocate zero bytes.
func TestGaussianCloudIncrementalInsertAvoidsBaseClone(t *testing.T) {
	base, positions := clusteredGaussians(t, 4096)
	set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 256})
	check(t, err)
	base.Clusters = set

	cloud, err := NewGaussianCloud(base)
	check(t, err)
	if allocs := testing.AllocsPerRun(20, func() { _ = cloud.Geometry() }); allocs != 0 {
		t.Fatalf("cached unpatched Geometry() allocated %v times, want 0", allocs)
	}

	one := base.Points[:4]
	_, err = cloud.Insert(one)
	check(t, err)
	first := cloud.Geometry()

	// A second small patch must fit in the reserved patch tail without reallocating Points.
	_, err = cloud.Insert(one)
	check(t, err)
	second := cloud.Geometry()
	if &first.Points[0] != &second.Points[0] {
		t.Fatal("second small patch reallocated the base+patch Points backing array")
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = cloud.Geometry() }); allocs != 0 {
		t.Fatalf("cached patched Geometry() allocated %v times, want 0", allocs)
	}

	cloud.ClearPatches()
	if allocs := testing.AllocsPerRun(20, func() { _ = cloud.Geometry() }); allocs != 0 {
		t.Fatalf("Geometry() after ClearPatches allocated %v times, want 0", allocs)
	}
}

// Removing an empty patch that sits in the already-copied prefix must not
// make the next patch look resident. The buffer tail still holds a patch
// that was removed, and that must not be what Geometry returns.
func TestGaussianCloudRemoveEmptyPatchKeepsLaterPoints(t *testing.T) {
	base, _ := clusteredGaussians(t, 4)
	cloud, err := NewGaussianCloud(base)
	check(t, err)

	removed := base.Points[0]
	removed.Position.X = 3
	id, err := cloud.Insert([]Point{removed})
	check(t, err)
	_ = cloud.Geometry()
	if !cloud.Remove(id) {
		t.Fatal("the first patch was not removed")
	}
	_ = cloud.Geometry()

	empty, err := cloud.Insert(nil)
	check(t, err)
	later := base.Points[0]
	later.Position = nt3dmath.Vec3{X: 9, Y: 8, Z: 7}
	_, err = cloud.Insert([]Point{later})
	check(t, err)
	if !cloud.Remove(empty) {
		t.Fatal("the empty patch was not removed")
	}
	g := cloud.Geometry()
	if len(g.Points) != len(base.Points)+1 {
		t.Fatalf("points %d, want the base plus the later patch", len(g.Points))
	}
	if got := g.Points[len(g.Points)-1].Position; got != later.Position {
		t.Fatalf("last point %v, want %v", got, later.Position)
	}
}

// An unclustered base cloud stays unclustered when patched, and NewGaussianCloud
// validates 0-point base geometries just like populated ones.
func TestGaussianCloudUnclusteredBaseAndEmptyValidation(t *testing.T) {
	base, _ := clusteredGaussians(t, 32)
	base.Clusters = nil
	cloud, err := NewGaussianCloud(base)
	check(t, err)
	_, err = cloud.Insert(base.Points[:4])
	check(t, err)
	g := cloud.Geometry()
	check(t, g.Validate())
	if g.Clusters != nil {
		t.Fatal("unclustered base cloud gained Clusters after Insert")
	}

	// A 0-point base carrying stray SH or mismatched Clusters is rejected up front.
	bad := Geometry{
		PointStyle: PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend},
		GaussianSH: []nt3dsh.RGB{{0.1, 0.2, 0.3}},
	}
	if _, err := NewGaussianCloud(bad); err == nil {
		t.Fatal("NewGaussianCloud accepted 0-point base with stray GaussianSH")
	}
}

// Removing a patch and inserting another must never overwrite the Points,
// GaussianSH, or GaussianSHLabels slices of an earlier Geometry() snapshot.
func TestGaussianCloudRemoveDoesNotOverwriteEarlierGeometrySnapshot(t *testing.T) {
	base, _ := clusteredGaussians(t, 4)
	base.GaussianSH = make([]nt3dsh.RGB, len(base.Points)*4)
	cloud, err := NewGaussianCloud(base)
	check(t, err)

	p1 := base.Points[0]
	p1.Position = nt3dmath.Vec3{X: 11, Y: 22, Z: 33}
	p1.Color = color.RGBA{R: 250, G: 10, B: 20, A: 255}
	id1, err := cloud.Insert([]Point{p1})
	check(t, err)

	snap1 := cloud.Geometry()
	wantPos := snap1.Points[len(snap1.Points)-1].Position
	wantSH := snap1.GaussianSH[len(snap1.GaussianSH)-cloud.shStride]

	if !cloud.Remove(id1) {
		t.Fatal("Remove(id1) returned false")
	}
	p2 := base.Points[0]
	p2.Position = nt3dmath.Vec3{X: -99, Y: -88, Z: -77}
	p2.Color = color.RGBA{R: 10, G: 20, B: 250, A: 255}
	_, err = cloud.Insert([]Point{p2})
	check(t, err)
	snap2 := cloud.Geometry()

	if got := snap1.Points[len(snap1.Points)-1].Position; got != wantPos {
		t.Fatalf("Remove + Insert overwrote earlier Geometry() Points: got %v, want %v", got, wantPos)
	}
	if got := snap1.GaussianSH[len(snap1.GaussianSH)-cloud.shStride]; got != wantSH {
		t.Fatalf("Remove + Insert overwrote earlier Geometry() GaussianSH: got %v, want %v", got, wantSH)
	}
	if got := snap2.Points[len(snap2.Points)-1].Position; got != p2.Position {
		t.Fatalf("new Geometry() Points = %v, want %v", got, p2.Position)
	}

	// Emptying all patches, calling Geometry() at 0 patch points, and inserting
	// again must also preserve snap2's slices.
	cloud.ClearPatches()
	_ = cloud.Geometry()
	p3 := base.Points[0]
	p3.Position = nt3dmath.Vec3{X: 55, Y: 66, Z: 77}
	_, err = cloud.Insert([]Point{p3})
	check(t, err)
	_ = cloud.Geometry()
	if got := snap2.Points[len(snap2.Points)-1].Position; got != p2.Position {
		t.Fatalf("ClearPatches + Geometry() + Insert overwrote snap2 Points: got %v, want %v", got, p2.Position)
	}
}
