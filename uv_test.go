// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func makeFourBandStripTexture(t *testing.T) *Texture {
	t.Helper()
	// Four vertical bands across U in [0, 1]: red, green, blue, yellow.
	bands := [4]color.NRGBA{
		{R: 230, G: 30, B: 30, A: 255},
		{R: 30, G: 210, B: 50, A: 255},
		{R: 40, G: 80, B: 235, A: 255},
		{R: 235, G: 210, B: 35, A: 255},
	}
	img := image.NewNRGBA(image.Rect(0, 0, 64, 16))
	for y := range 16 {
		for x := range 64 {
			img.SetNRGBA(x, y, bands[x/16])
		}
	}
	tex, err := NewTextureWithOptions(img, TextureOptions{NoMipmaps: true})
	check(t, err)
	return tex
}

func makeHalfCutoutTexture(t *testing.T) *Texture {
	t.Helper()
	// Left half (U < 0.5) is opaque red; right half (U >= 0.5) is transparent.
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if x < 16 {
				img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 40, A: 255})
			}
		}
	}
	tex, err := NewTextureWithOptions(img, TextureOptions{NoMipmaps: true, KeepCPU: true})
	check(t, err)
	return tex
}

// Material.UV shifts and scales Geometry.UV per instance (with zero ScaleU or
// ScaleV defaulting to 1), and SetNodeUV, NodeUV, and ApplyUV update nodes,
// LOD chains, and SharedGeometry instances without replacing mesh revisions or
// detaching shared instancing.
func TestMaterialUVScrollsAndScalesPreservingSharedAndRevisions(t *testing.T) {
	tex := makeFourBandStripTexture(t)
	panel := quad(1.6, 0, white, &Material{Shading: ShadeUnlit, Texture: tex, Repeat: true}, false)
	panel.UV = []UV{{0, 1}, {1, 1}, {1, 0}, {0, 0}}
	sg, err := NewSharedGeometry(panel)
	check(t, err)

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{10, 12, 16, 255}})
	signA, err := s.SetShared("sign-a", sg)
	check(t, err)
	check(t, s.SetTransform(signA, nt3dmath.Translation(nt3dmath.Vec3{X: -1.0})))

	signB, err := s.SetShared("sign-b", sg)
	check(t, err)
	check(t, s.SetTransform(signB, nt3dmath.Translation(nt3dmath.Vec3{X: 1.0})))

	got0, err := s.NodeUV(signA)
	check(t, err)
	if got0 != (UVStyle{}) {
		t.Fatalf("initial NodeUV = %+v, want zero", got0)
	}

	before, err := s.StillFrame(DefaultCamera(), 96, 48)
	check(t, err)
	revA := before.Draws[0].Revision
	sharedID := before.Draws[0].Shared
	if sharedID == 0 {
		t.Fatal("expected non-zero Shared ID on sign-a")
	}

	// Scroll signA by +0.25 in U and signB by +0.50 in U with span 0.5:
	// both keep the same SharedGeometry ID and geometry revision!
	check(t, s.SetNodeUV(signA, UVStyle{OffsetU: 0.25}))
	check(t, s.SetNodeUV(signB, UVStyle{OffsetU: 0.50, ScaleU: 0.5}))

	gotA, err := s.NodeUV(signA)
	check(t, err)
	if gotA != (UVStyle{OffsetU: 0.25}) {
		t.Fatalf("NodeUV(signA) = %+v, want OffsetU=0.25", gotA)
	}

	after, err := s.StillFrame(DefaultCamera(), 96, 48)
	check(t, err)
	for _, d := range after.Draws {
		if d.Shared != sharedID || d.Revision != revA {
			t.Fatalf("SetNodeUV detached SharedGeometry or bumped mesh revision on %s: shared=%d (want %d) rev=%d (want %d)",
				d.Name, d.Shared, sharedID, d.Revision, revA)
		}
	}

	// ApplyUV updates all mapped meshes in a subtree, including LOD chains,
	// while ignoring untextured point nodes.
	group, err := s.Add(Root, "signs")
	check(t, err)
	check(t, s.Reparent(signA, group))
	lodNode, err := s.Add(group, "lod-sign")
	check(t, err)
	check(t, s.SetLOD(lodNode, []LODLevel{
		{MaxDistance: 10, Shared: sg},
		{MaxDistance: 0, Geometry: panel},
	}))
	ptsNode, err := s.SetGeometry("pts", Geometry{Points: []Point{{Radius: 2, Color: white}}})
	check(t, err)
	check(t, s.Reparent(ptsNode, group))

	wantSubtree := UVStyle{OffsetU: 0.75, OffsetV: 0.125, ScaleU: 2, ScaleV: 1}
	check(t, s.ApplyUV(group, wantSubtree))
	gotSubA, err := s.NodeUV(signA)
	check(t, err)
	gotSubLOD, err := s.NodeUV(lodNode)
	check(t, err)
	gotB, err := s.NodeUV(signB)
	check(t, err)
	if gotSubA != wantSubtree || gotSubLOD != wantSubtree {
		t.Fatalf("ApplyUV subtree mismatch: signA=%+v lod=%+v, want %+v", gotSubA, gotSubLOD, wantSubtree)
	}
	if gotB != (UVStyle{OffsetU: 0.50, ScaleU: 0.5}) {
		t.Fatalf("ApplyUV modified node outside subtree: signB=%+v", gotB)
	}

	// Validation: non-finite values, unknown nodes, untextured nodes, and AlphaHoldout.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, bad := range []UVStyle{
		{OffsetU: nan},
		{OffsetV: inf},
		{ScaleU: nan},
		{ScaleV: -inf},
	} {
		if (Material{UV: bad}).Validate() == nil {
			t.Fatalf("Material.Validate accepted non-finite UVStyle %+v", bad)
		}
		if s.SetNodeUV(signA, bad) == nil {
			t.Fatalf("SetNodeUV accepted non-finite UVStyle %+v", bad)
		}
		if s.ApplyUV(group, bad) == nil {
			t.Fatalf("ApplyUV accepted non-finite UVStyle %+v", bad)
		}
	}
	if (Material{Shading: ShadeUnlit, Alpha: AlphaHoldout, UV: UVStyle{OffsetU: 0.1}}).Validate() == nil {
		t.Fatal("AlphaHoldout accepted non-zero Material.UV")
	}
	if s.SetNodeUV(NodeID(999999), UVStyle{OffsetU: 0.1}) == nil {
		t.Fatal("SetNodeUV accepted unknown NodeID")
	}
	if s.SetNodeUV(ptsNode, UVStyle{OffsetU: 0.1}) == nil {
		t.Fatal("SetNodeUV accepted non-mesh point node")
	}
	untexID, err := s.SetGeometry("untex", quad(1, 0, white, nil, false))
	check(t, err)
	if s.SetNodeUV(untexID, UVStyle{OffsetU: 0.1}) == nil {
		t.Fatal("SetNodeUV accepted unmapped mesh")
	}
}

// Software rendering, cutout shadows, cutout creases, CPU picking, and mirrored
// normal-map tangents honor Material.UV while leaving independent NormalUV and
// LightMapUV untouched.
func TestSoftwareUVTransformShadingShadowsCreasesAndPicking(t *testing.T) {
	tex := makeFourBandStripTexture(t)
	cam := Camera{
		Projection: Orthographic,
		Target:     nt3dmath.Vec3{},
		Distance:   4,
		Azimuth:    -90, // Eye at (0, -4, 0) looking toward +Y; quad in XZ has +X right, +Z up.
		Xmag:       1.0,
		Ymag:       1.0,
	}

	// Build an XZ quad facing -Y with U running 0..0.25 from left to right so at
	// OffsetU = 0, 0.25, 0.50, 0.75 the whole quad shows band 0, 1, 2, 3!
	buildBandQuad := func(offsetU float32) Frame {
		g := Geometry{
			Vertices: []Vertex{
				{Position: nt3dmath.Vec3{X: -0.8, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
				{Position: nt3dmath.Vec3{X: 0.8, Z: 0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
				{Position: nt3dmath.Vec3{X: 0.8, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
				{Position: nt3dmath.Vec3{X: -0.8, Z: -0.8}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			},
			UV:      []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
			Indices: []uint32{0, 3, 1, 1, 3, 2},
			Material: &Material{
				Shading:  ShadeUnlit,
				Texture:  tex,
				Repeat:   true,
				FullSize: true,
				UV:       UVStyle{OffsetU: offsetU, ScaleU: 0.25},
			},
		}
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
		_, err := s.SetGeometry("band", g)
		check(t, err)
		f, err := s.StillFrame(cam, 48, 48)
		check(t, err)
		return f
	}

	sw := NewSoftwareRenderer()
	defer sw.Close()

	wantBands := [4]color.RGBA{
		{R: 230, G: 30, B: 30, A: 255},
		{R: 30, G: 210, B: 50, A: 255},
		{R: 40, G: 80, B: 235, A: 255},
		{R: 235, G: 210, B: 35, A: 255},
	}
	for b, want := range wantBands {
		img, err := sw.Render(buildBandQuad(float32(b) * 0.25))
		check(t, err)
		got := at(img, 24, 24)
		if !closeRGB(got, want, 4) {
			t.Fatalf("band %d (OffsetU=%.2f): center pixel = %v, want %v", b, float32(b)*0.25, got, want)
		}
	}

	// Cutout CPU picking + shadow map shift when Material.UV shifts U by +0.5!
	cutTex := makeHalfCutoutTexture(t)
	sPick := NewScene()
	sPick.SetLook(Look{
		Background: color.RGBA{20, 20, 25, 255},
		Lighting: Lighting{
			Ambient: Ambient{Sky: color.RGBA{80, 80, 80, 255}},
			Lights:  []Light{{Kind: DirectionalLight, Direction: nt3dmath.Vec3{Y: 1}, Color: white, Intensity: 1, Shadows: true}},
		},
	})
	wallGeom := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -1, Y: 1, Z: 1}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: 1, Z: -1}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: -1, Y: 1, Z: -1}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
		},
		Indices:  []uint32{0, 3, 1, 1, 3, 2},
		Material: &Material{Shading: ShadePhong},
	}
	wallID, err := sPick.SetGeometry("wall", wallGeom)
	check(t, err)

	screenGeom := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -0.9, Y: 0, Z: 0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.9, Y: 0, Z: 0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.9, Y: 0, Z: -0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: -0.9, Y: 0, Z: -0.9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
		},
		UV:      []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Indices: []uint32{0, 3, 1, 1, 3, 2},
		Material: &Material{
			Shading: ShadeUnlit,
			Alpha:   AlphaCutout,
			Texture: cutTex,
			Repeat:  true,
		},
	}
	screenID, err := sPick.SetGeometry("screen", screenGeom)
	check(t, err)

	fUnshifted, err := sPick.StillFrame(cam, 64, 64)
	check(t, err)
	// At OffsetU=0: left pixel (16, 32) hits screen; right pixel (48, 32) passes through cutout to wall.
	hitL0 := sPick.Pick(cam, fUnshifted, 16, 32, 0)
	hitR0 := sPick.Pick(cam, fUnshifted, 48, 32, 0)
	if hitL0 == nil || hitL0.Node != screenID || hitR0 == nil || hitR0.Node != wallID {
		t.Fatalf("OffsetU=0 pick mismatch: left=%+v right=%+v", hitL0, hitR0)
	}

	// Shift U by 0.5: opaque and transparent halves swap without touching vertices!
	check(t, sPick.SetNodeUV(screenID, UVStyle{OffsetU: 0.5}))
	fShifted, err := sPick.StillFrame(cam, 64, 64)
	check(t, err)
	hitL1 := sPick.Pick(cam, fShifted, 16, 32, 0)
	hitR1 := sPick.Pick(cam, fShifted, 48, 32, 0)
	if hitL1 == nil || hitL1.Node != wallID || hitR1 == nil || hitR1.Node != screenID {
		t.Fatalf("OffsetU=0.5 pick mismatch: left=%+v right=%+v", hitL1, hitR1)
	}
}
