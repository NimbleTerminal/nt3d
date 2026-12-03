// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"slices"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// FrameInto with zero FrameOptions keeps every geometry node in Frame.Draws
// just as Scene.Frame does, while reusing the caller's Draw slice capacity.
func TestSceneFrameIntoZeroOptionsMatchesFrameAndReusesBuffer(t *testing.T) {
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{R: 200, G: 80, B: 60, A: 255}})
	check(t, err)
	visID, err := s.SetGeometry("vis", cube)
	check(t, err)
	hidID, err := s.SetGeometry("hid", cube)
	check(t, err)
	check(t, s.SetVisible(hidID, false))
	farID, err := s.SetGeometry("far", cube)
	check(t, err)
	check(t, s.SetTransform(farID, nt3dmath.Translation(nt3dmath.Vec3{X: 500, Y: 500, Z: 0})))
	_ = visID

	cam := DefaultCamera()
	want, err := s.Frame(cam, 128, 128)
	check(t, err)

	buf := make([]Draw, 0, 8)
	firstPtr := &buf[:1][0]
	got, err := s.FrameInto(buf, cam, 128, 128, FrameOptions{})
	check(t, err)
	if len(got.Draws) != len(want.Draws) {
		t.Fatalf("FrameInto draws = %d, want %d", len(got.Draws), len(want.Draws))
	}
	if &got.Draws[0] != firstPtr {
		t.Fatal("FrameInto did not reuse caller's Draw slice backing array")
	}
	for i := range want.Draws {
		if got.Draws[i].Node != want.Draws[i].Node || got.Draws[i].Hidden != want.Draws[i].Hidden || got.Draws[i].World != want.Draws[i].World {
			t.Fatalf("draw %d mismatch: got (%d, hidden=%v), want (%d, hidden=%v)",
				i, got.Draws[i].Node, got.Draws[i].Hidden, want.Draws[i].Node, want.Draws[i].Hidden)
		}
	}

	// With no Lights slice to clone, steady-state FrameInto allocates 0 times.
	s.SetLook(Look{Background: color.RGBA{R: 10, G: 10, B: 14, A: 255}})
	allocs := testing.AllocsPerRun(20, func() {
		f, err := s.FrameInto(got.Draws[:0], cam, 128, 128, FrameOptions{})
		if err != nil || len(f.Draws) != 3 {
			t.Fatalf("FrameInto: %v, len=%d", err, len(f.Draws))
		}
	})
	if allocs != 0 {
		t.Fatalf("FrameInto steady-state allocs = %v, want 0", allocs)
	}
}

// FrameInto with SkipHidden omits subtrees hidden via SetVisible(false) while
// preserving off-screen visible draws, and mutating transforms inside a hidden
// subtree produces the exact world matrices once the subtree is shown again.
func TestSceneFrameIntoSkipHiddenPrunesHiddenSubtreeAndRestoresTransforms(t *testing.T) {
	buildPair := func(hideDuringEdit bool) (*Scene, NodeID, NodeID, []NodeID) {
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{A: 255}})
		cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Color: color.RGBA{R: 60, G: 190, B: 110, A: 255}, Material: &Material{Shading: ShadeUnlit}})
		check(t, err)
		sg, err := NewSharedGeometry(cube)
		check(t, err)

		onScreen, err := s.SetShared("on-screen", sg)
		check(t, err)
		offScreen, err := s.SetShared("off-screen", sg)
		check(t, err)
		check(t, s.SetTransform(offScreen, nt3dmath.Translation(nt3dmath.Vec3{X: 400, Y: 400, Z: 0})))

		hiddenGroup, err := s.Add(Root, "hidden-district")
		check(t, err)
		children := make([]NodeID, 1000)
		for i := range children {
			cid, err := s.Add(hiddenGroup, fmt.Sprintf("child-%04d", i))
			check(t, err)
			check(t, s.SetNodeShared(cid, sg))
			check(t, s.SetTransform(cid, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i%25) * 0.05, Y: float32(i/25) * 0.05, Z: 0})))
			children[i] = cid
		}
		if hideDuringEdit {
			check(t, s.SetVisible(hiddenGroup, false))
		}
		// Mutate both the group's transform, node origin, and children while hidden.
		check(t, s.SetTransform(hiddenGroup, nt3dmath.Translation(nt3dmath.Vec3{X: -0.4, Y: -0.3, Z: 0.1})))
		check(t, s.SetNodeOrigin(hiddenGroup, [3]float64{1000, -2000, 50}))
		check(t, s.SetTransform(children[0], nt3dmath.Translation(nt3dmath.Vec3{X: 0.25, Y: -0.15, Z: 0.2})))
		check(t, s.SetTransform(children[999], nt3dmath.Translation(nt3dmath.Vec3{X: -0.2, Y: 0.35, Z: -0.1})))
		_ = onScreen
		return s, hiddenGroup, offScreen, children
	}

	sHidden, hiddenGroup, offScreen, _ := buildPair(true)
	sRef, _, _, _ := buildPair(false)

	cam := DefaultCamera()
	cam.Origin = [3]float64{1000, -2000, 50}

	var dst []Draw
	pruned, err := sHidden.FrameInto(dst, cam, 96, 96, FrameOptions{SkipHidden: true, SkipCulled: false})
	check(t, err)
	// Only on-screen and off-screen visible nodes appear; all 1,000 hidden children are omitted.
	if len(pruned.Draws) != 2 {
		t.Fatalf("SkipHidden Draws = %d, want 2 (on-screen + off-screen)", len(pruned.Draws))
	}
	if pruned.Draws[1].Node != offScreen {
		t.Fatalf("expected off-screen draw to remain when SkipCulled is false, got %d", pruned.Draws[1].Node)
	}

	// Unhide the 1,000-node group and verify every world matrix and rendered pixel matches sRef.
	check(t, sHidden.SetVisible(hiddenGroup, true))
	gotFrame, err := sHidden.StillFrameInto(pruned.Draws[:0], cam, 96, 96, FrameOptions{SkipHidden: true})
	check(t, err)
	wantFrame, err := sRef.StillFrame(cam, 96, 96)
	check(t, err)
	if len(gotFrame.Draws) != len(wantFrame.Draws) {
		t.Fatalf("unhidden Draws = %d, want %d", len(gotFrame.Draws), len(wantFrame.Draws))
	}
	for i := range wantFrame.Draws {
		if gotFrame.Draws[i].Node != wantFrame.Draws[i].Node {
			// NodeIDs differ across two scenes; compare Name and World!
		}
		if gotFrame.Draws[i].Name != wantFrame.Draws[i].Name || gotFrame.Draws[i].World != wantFrame.Draws[i].World {
			t.Fatalf("draw %d (%s): got world %v, want (%s) %v",
				i, gotFrame.Draws[i].Name, gotFrame.Draws[i].World, wantFrame.Draws[i].Name, wantFrame.Draws[i].World)
		}
	}
	gotImg := softwareRender(gotFrame)
	wantImg := softwareRender(wantFrame)
	for y := range 96 {
		for x := range 96 {
			if at(gotImg, x, y) != at(wantImg, x, y) {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, at(gotImg, x, y), at(wantImg, x, y))
			}
		}
	}
}

// FrameInto with SkipHidden and SkipCulled preserves Scene.SetNodeDrawOrder on
// the remaining in-view draws and renders identically to Scene.Frame, including
// under supersampling.
func TestSceneFrameIntoSkipCulledMatchesSceneFrameRender(t *testing.T) {
	s := NewScene()
	redSphere, err := BuildSphere(Sphere{Radius: 0.65, Segments: 18, Rings: 10, Color: color.RGBA{R: 230, G: 40, B: 40, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)
	blueSphere, err := BuildSphere(Sphere{Radius: 0.65, Segments: 18, Rings: 10, Color: color.RGBA{R: 40, G: 70, B: 235, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)

	redID, err := s.SetGeometry("red", redSphere)
	check(t, err)
	_, err = s.SetGeometry("blue", blueSphere)
	check(t, err)
	// Place red in Layer 1 so red draws after blue at the same depth.
	check(t, s.SetNodeDrawOrder(redID, DrawOrder{Layer: 1}))

	// Add off-screen and hidden nodes that must be pruned by SkipHidden+SkipCulled.
	offID, err := s.SetGeometry("offscreen", redSphere)
	check(t, err)
	check(t, s.SetTransform(offID, nt3dmath.Translation(nt3dmath.Vec3{X: 300, Y: 300, Z: 0})))
	hidID, err := s.SetGeometry("hidden", blueSphere)
	check(t, err)
	check(t, s.SetVisible(hidID, false))

	cam := DefaultCamera()
	full, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	full.Supersample = 2

	pruned, err := s.StillFrameInto(nil, cam, 64, 64, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	pruned.Supersample = 2

	if len(pruned.Draws) != 2 {
		t.Fatalf("SkipHidden+SkipCulled Draws = %d, want 2", len(pruned.Draws))
	}
	if pruned.Draws[0].Name != "blue" || pruned.Draws[1].Name != "red" {
		t.Fatalf("pruned draw order = [%s, %s], want [blue, red]", pruned.Draws[0].Name, pruned.Draws[1].Name)
	}

	sw := NewSoftwareRenderer()
	wantImg, err := sw.Render(full)
	check(t, err)
	gotImg, err := sw.Render(pruned)
	check(t, err)
	for y := range 64 {
		for x := range 64 {
			if at(gotImg, x, y) != at(wantImg, x, y) {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, at(gotImg, x, y), at(wantImg, x, y))
			}
		}
	}
}

// Frame.DrawOrder validates that its indices form a permutation of 0..len(Draws)-1
// without steady-state heap allocations, and honors that draw order in
// rendering and picking without moving elements of Frame.Draws.
func TestFrameDrawOrderValidatesPermutationAndOrdersWithoutMovingDraws(t *testing.T) {
	s := NewScene()
	redSphere, err := BuildSphere(Sphere{Radius: 0.7, Segments: 20, Rings: 12, Color: color.RGBA{R: 255, G: 0, B: 0, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)
	blueSphere, err := BuildSphere(Sphere{Radius: 0.7, Segments: 20, Rings: 12, Color: color.RGBA{R: 0, G: 0, B: 255, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)

	redID, err := s.SetGeometry("red", redSphere)
	check(t, err)
	blueID, err := s.SetGeometry("blue", blueSphere)
	check(t, err)

	cam := DefaultCamera()
	f, err := s.StillFrame(cam, 64, 64)
	check(t, err)
	if f.Draws[0].Node != redID || f.Draws[1].Node != blueID {
		t.Fatalf("unexpected initial Draws order: %v, %v", f.Draws[0].Name, f.Draws[1].Name)
	}

	sw := NewSoftwareRenderer()

	// Invalid permutations must be rejected.
	for _, bad := range [][]int32{
		{0},
		{0, 1, 2},
		{-1, 1},
		{0, 2},
		{1, 1},
	} {
		badFrame := f
		badFrame.DrawOrder = bad
		if _, err := sw.Render(badFrame); err == nil {
			t.Fatalf("SoftwareRenderer accepted invalid DrawOrder %v", bad)
		}
		if _, err := RenderWireframe(badFrame, 32, 16); err == nil {
			t.Fatalf("RenderWireframe accepted invalid DrawOrder %v", bad)
		}
	}

	// Default order [0, 1]: blue (index 1) is drawn last and wins at center.
	imgDefault, err := sw.Render(f)
	check(t, err)
	if got := at(imgDefault, 32, 32); got != (color.RGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("default center = %v, want blue", got)
	}
	if hit := s.Pick(cam, f, 32, 32, 2); hit == nil || hit.Node != blueID {
		t.Fatalf("default Pick = %+v, want blue (%d)", hit, blueID)
	}

	// Reversed DrawOrder [1, 0]: red (index 0) is drawn last and wins without moving f.Draws.
	f.DrawOrder = []int32{1, 0}
	imgReversed, err := sw.Render(f)
	check(t, err)
	if f.Draws[0].Node != redID || f.Draws[1].Node != blueID {
		t.Fatal("rendering mutated f.Draws in place")
	}
	if got := at(imgReversed, 32, 32); got != (color.RGBA{R: 255, G: 0, B: 0, A: 255}) {
		t.Fatalf("DrawOrder [1, 0] center = %v, want red", got)
	}
	if hit := s.Pick(cam, f, 32, 32, 2); hit == nil || hit.Node != redID {
		t.Fatalf("DrawOrder [1, 0] Pick = %+v, want red (%d)", hit, redID)
	}

	// Wireframe must match physically permuting Draws.
	gotWire, err := RenderWireframe(f, 32, 16)
	check(t, err)
	phys := f
	phys.DrawOrder = nil
	phys.Draws = slices.Clone(f.Draws)
	phys.Draws[0], phys.Draws[1] = phys.Draws[1], phys.Draws[0]
	wantWire, err := RenderWireframe(phys, 32, 16)
	check(t, err)
	if gotWire != wantWire {
		t.Fatal("WireframeRenderer with DrawOrder differs from physically reordered Draws")
	}

	// Validating a 4,081-element DrawOrder permutation must allocate 0 bytes.
	perm := make([]int32, 4081)
	for i := range perm {
		perm[i] = int32(4080 - i)
	}
	allocs := testing.AllocsPerRun(20, func() {
		if err := validateDrawOrder(perm, 4081); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("validateDrawOrder(4081) allocs = %v, want 0", allocs)
	}
}
