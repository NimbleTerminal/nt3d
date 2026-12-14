// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// SetNodeBaseColor, NodeBaseColor, and ApplyBaseColor tint and fade triangle
// meshes (including untextured nil-material meshes, SharedGeometry instances,
// LOD tiers, and deformed meshes) without detaching SharedGeometry instancing
// or bumping mesh revisions, allocate nothing per steady-state call, and
// preserve detached Frame snapshots across concurrent rendering.
func TestSetNodeBaseColorAndApplyBaseColorFadeAllocateNothingAndPreserveSnapshots(t *testing.T) {
	cam := Camera{
		Projection: Orthographic,
		Target:     nt3dmath.Vec3{},
		Distance:   4,
		Azimuth:    -90,
		Xmag:       1.0,
		Ymag:       1.0,
	}

	fadeQuad := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -0.8, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.8, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.8, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: -0.8, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
		},
		Indices: []uint32{0, 3, 1, 1, 3, 2},
		Material: &Material{
			Shading: ShadeUnlit,
			Alpha:   AlphaTransparent,
		},
	}
	sg, err := NewSharedGeometry(fadeQuad)
	check(t, err)

	s := NewScene()
	bg := color.RGBA{R: 20, G: 30, B: 50, A: 255}
	s.SetLook(Look{Background: bg})

	group, err := s.Add(Root, "cards")
	check(t, err)

	cardA, err := s.Add(group, "card-a")
	check(t, err)
	check(t, s.SetNodeShared(cardA, sg))

	cardB, err := s.SetShared("card-b", sg)
	check(t, err)

	// Nil-material untextured mesh also accepts SetNodeBaseColor.
	nilMatQuad := fadeQuad
	nilMatQuad.Material = nil
	untexID, err := s.Add(group, "untex")
	check(t, err)
	check(t, s.SetNodeGeometry(untexID, nilMatQuad))

	lodID, err := s.Add(group, "lod")
	check(t, err)
	check(t, s.SetLOD(lodID, []LODLevel{
		{MaxDistance: 10, Shared: sg},
		{MaxDistance: 0, Geometry: fadeQuad},
	}))

	defID, err := s.Add(group, "deformed")
	check(t, err)
	check(t, s.SetNodeGeometry(defID, fadeQuad))
	jointID, err := s.Add(Root, "joint")
	check(t, err)
	check(t, s.SetDeformation(defID, Deformation{
		Skeleton: &Skeleton{Joints: []NodeID{jointID}},
		Influences: []Influence{
			{Weights: [4]float32{1}},
			{Weights: [4]float32{1}},
			{Weights: [4]float32{1}},
			{Weights: [4]float32{1}},
		},
	}))

	// Non-mesh point node under group is ignored by ApplyBaseColor and rejected by SetNodeBaseColor.
	ptsID, err := s.Add(group, "pts")
	check(t, err)
	check(t, s.SetNodeGeometry(ptsID, Geometry{Points: []Point{{Radius: 2, Color: white}}}))

	got0, err := s.NodeBaseColor(cardA)
	check(t, err)
	if got0 != (color.RGBA{}) {
		t.Fatalf("initial NodeBaseColor = %v, want zero", got0)
	}

	before, err := s.StillFrame(cam, 32, 32)
	check(t, err)
	var revA, sharedID uint64
	for _, d := range before.Draws {
		if d.Node == cardA {
			revA, sharedID = d.Revision, d.Shared
		}
	}
	if sharedID == 0 {
		t.Fatal("expected non-zero Shared ID on card-a")
	}

	tintA := color.RGBA{R: 255, G: 64, B: 32, A: 128}
	tintB := color.RGBA{R: 32, G: 180, B: 255, A: 255}
	check(t, s.SetNodeBaseColor(cardA, tintA))
	check(t, s.SetNodeBaseColor(cardB, tintB))
	check(t, s.SetNodeBaseColor(untexID, color.RGBA{R: 80, G: 220, B: 90, A: 255}))

	gotA, err := s.NodeBaseColor(cardA)
	check(t, err)
	if gotA != tintA {
		t.Fatalf("NodeBaseColor(cardA) = %v, want %v", gotA, tintA)
	}

	after, err := s.StillFrame(cam, 32, 32)
	check(t, err)
	for _, d := range after.Draws {
		if d.Node == cardA || d.Node == cardB {
			if d.Shared != sharedID || d.Revision != revA {
				t.Fatalf("SetNodeBaseColor detached SharedGeometry or bumped mesh revision on %s: shared=%d (want %d) rev=%d (want %d)",
					d.Name, d.Shared, sharedID, d.Revision, revA)
			}
		}
	}

	// Subtree ApplyBaseColor updates all triangle meshes in group without touching cardB outside group.
	subTint := color.RGBA{R: 240, G: 200, B: 40, A: 96}
	check(t, s.ApplyBaseColor(group, subTint))
	for _, id := range []NodeID{cardA, untexID, lodID, defID} {
		got, err := s.NodeBaseColor(id)
		check(t, err)
		if got != subTint {
			t.Fatalf("ApplyBaseColor node %d = %v, want %v", id, got, subTint)
		}
	}
	gotB, err := s.NodeBaseColor(cardB)
	check(t, err)
	if gotB != tintB {
		t.Fatalf("ApplyBaseColor modified node outside subtree: cardB = %v, want %v", gotB, tintB)
	}

	// Software fade check: fading alpha from 255 -> 128 -> 0 blends smoothly to background,
	// and zero color.RGBA{} restores full unchanged color.
	sFade := NewScene()
	sFade.SetLook(Look{Background: bg})
	fadeID, err := sFade.SetShared("fade", sg)
	check(t, err)
	sw := NewSoftwareRenderer()
	defer sw.Close()

	renderCenter := func() color.RGBA {
		f, err := sFade.StillFrame(cam, 32, 32)
		check(t, err)
		img, err := sw.Render(f)
		check(t, err)
		return at(img, 16, 16)
	}

	full := renderCenter()
	if !closeRGB(full, white, 2) {
		t.Fatalf("initial unmodulated quad = %v, want white", full)
	}
	check(t, sFade.SetNodeBaseColor(fadeID, color.RGBA{R: 255, G: 255, B: 255, A: 128}))
	half := renderCenter()
	if !(half.R > bg.R+40 && half.R < full.R-20) {
		t.Fatalf("half-faded quad = %v, want between background %v and white %v", half, bg, full)
	}
	check(t, sFade.SetNodeBaseColor(fadeID, color.RGBA{R: 255, G: 255, B: 255, A: 0}))
	gone := renderCenter()
	if !closeRGB(gone, bg, 1) {
		t.Fatalf("zero-alpha faded quad = %v, want background %v", gone, bg)
	}
	check(t, sFade.SetNodeBaseColor(fadeID, color.RGBA{}))
	restored := renderCenter()
	if !closeRGB(restored, white, 2) {
		t.Fatalf("reset BaseColor quad = %v, want white", restored)
	}

	// Zero-allocation verification across all node shapes (and 1 copy-on-write Material clone per FrameInto fade step).
	alpha := uint8(0)
	for _, tc := range []struct {
		name string
		id   NodeID
	}{
		{"shared", cardA},
		{"untex", untexID},
		{"lod", lodID},
		{"deformed", defID},
	} {
		allocs := testing.AllocsPerRun(100, func() {
			alpha++
			if err := s.SetNodeBaseColor(tc.id, color.RGBA{R: 255, G: 255, B: 255, A: alpha}); err != nil {
				t.Fatal(err)
			}
		})
		if allocs != 0 {
			t.Fatalf("SetNodeBaseColor(%s) AllocsPerRun = %v, want 0", tc.name, allocs)
		}
	}

	applyAllocs := testing.AllocsPerRun(100, func() {
		alpha++
		if err := s.ApplyBaseColor(group, color.RGBA{R: 255, G: 255, B: 255, A: alpha}); err != nil {
			t.Fatal(err)
		}
	})
	if applyAllocs != 0 {
		t.Fatalf("ApplyBaseColor AllocsPerRun = %v, want 0", applyAllocs)
	}

	check(t, s.Remove(defID))
	s.SetLook(Look{Background: color.RGBA{R: 12, G: 12, B: 16, A: 255}})
	draws := make([]Draw, 0, 8)
	_, err = s.FrameInto(draws, cam, 32, 32, FrameOptions{})
	check(t, err)
	loopAllocs := testing.AllocsPerRun(50, func() {
		alpha++
		if err := s.SetNodeBaseColor(cardA, color.RGBA{R: 255, G: 255, B: 255, A: alpha}); err != nil {
			t.Fatal(err)
		}
		f, err := s.FrameInto(draws[:0], cam, 32, 32, FrameOptions{})
		if err != nil {
			t.Fatal(err)
		}
		draws = f.Draws
	})
	if loopAllocs != 1 {
		t.Fatalf("SetNodeBaseColor + FrameInto loop AllocsPerRun = %v, want 1 (copy-on-write Material)", loopAllocs)
	}

	// Detached Frame snapshot remains immutable under concurrent SetNodeBaseColor edits.
	check(t, sFade.SetNodeBaseColor(fadeID, color.RGBA{R: 230, G: 30, B: 30, A: 255}))
	fRed, err := sFade.Frame(cam, 32, 32)
	check(t, err)
	done := make(chan color.RGBA, 1)
	go func() {
		swBg := NewSoftwareRenderer()
		defer swBg.Close()
		var last color.RGBA
		for range 8 {
			img, err := swBg.Render(fRed)
			if err != nil {
				panic(err)
			}
			last = at(img, 16, 16)
		}
		done <- last
	}()
	for i := range 32 {
		check(t, sFade.SetNodeBaseColor(fadeID, color.RGBA{R: 20, G: 220, B: uint8(i * 7), A: uint8(i * 5)}))
	}
	gotSnap := <-done
	if !closeRGB(gotSnap, color.RGBA{R: 230, G: 30, B: 30, A: 255}, 3) {
		t.Fatalf("detached Frame snapshot mutated by concurrent SetNodeBaseColor: got %v, want red", gotSnap)
	}

	// Validation errors: unknown nodes, empty groups, non-triangle nodes, and AlphaHoldout.
	emptyGroup, err := s.Add(Root, "empty")
	check(t, err)
	holdoutQuad := fadeQuad
	holdoutQuad.Material = &Material{Shading: ShadeUnlit, Alpha: AlphaHoldout}
	holdoutID, err := s.SetGeometry("holdout", holdoutQuad)
	check(t, err)

	for _, bad := range []NodeID{NodeID(999999), emptyGroup, ptsID, holdoutID} {
		if s.SetNodeBaseColor(bad, tintA) == nil {
			t.Fatalf("SetNodeBaseColor accepted invalid node %d", bad)
		}
	}
	if _, err := s.NodeBaseColor(NodeID(999999)); err == nil {
		t.Fatal("NodeBaseColor accepted unknown node")
	}
	if s.ApplyBaseColor(NodeID(999999), tintA) == nil {
		t.Fatal("ApplyBaseColor accepted unknown root")
	}
}
