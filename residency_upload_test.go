// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// slotBinding and materialKey never panic when a material references an
// unuploaded CPU texture, a procedural shader texture that no frame has
// prepared yet, or an external GPU texture view with no prepared slot.
func TestSlotBindingNilWhenGPUMadeTextureNotYetPrepared(t *testing.T) {
	fallback := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			fallback.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	ripple, err := NewShaderNormalMap(
		`fn nt3dTexture(uv: vec2<f32>) -> vec4<f32> { return vec4<f32>(0.5, 0.5, 1.0, 1.0); }`,
		fallback,
	)
	if err != nil {
		t.Fatal(err)
	}
	cpuTex, err := NewTexture(fallback)
	if err != nil {
		t.Fatal(err)
	}
	extTex, err := NewTexture(fallback)
	if err != nil {
		t.Fatal(err)
	}
	extTex.external.Store(&externalView{})

	var g gpuRenderer
	if v, s := g.slotBinding(textureKey{src: ripple, repeat: true, aniso: 1}); v != nil || s != nil {
		t.Fatalf("unprepared procedural slotBinding = (%v, %v), want (nil, nil)", v, s)
	}
	if v, s := g.slotBinding(textureKey{src: extTex, aniso: 1}); v != nil || s != nil {
		t.Fatalf("unprepared external slotBinding = (%v, %v), want (nil, nil)", v, s)
	}
	if v, s := g.slotBinding(textureKey{src: cpuTex, aniso: 1}); v != nil || s != nil {
		t.Fatalf("unuploaded texture slotBinding = (%v, %v), want (nil, nil)", v, s)
	}

	mat := &Material{
		Texture: extTex,
		Normal:  NormalStyle{Map: ripple, Strength: 1, Repeat: true},
	}
	mk := g.materialKey(mat, MaxAnisotropy)
	if mk.baseView != nil || mk.normalView != nil {
		t.Fatalf("expected nil views for unprepared GPU textures, got %+v", mk)
	}
}

// Evicting retired assets by an older Scene snapshot never evicts geometries or
// textures added in a newer Scene snapshot, nor rewinds the retirement sequence.
func TestEvictRetiredAssetsIgnoresOlderSceneSnapshot(t *testing.T) {
	s := NewScene()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	texA, err := NewTexture(img)
	if err != nil {
		t.Fatal(err)
	}
	texB, err := NewTexture(img)
	if err != nil {
		t.Fatal(err)
	}
	cubeA, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Material: &Material{Texture: texA}})
	if err != nil {
		t.Fatal(err)
	}
	id1, err := s.SetGeometry("n1", cubeA)
	if err != nil {
		t.Fatal(err)
	}
	oldLive := s.liveAssets()

	// Advance the scene: swap n1 to texB and add n2.
	if err := s.SetNodeTexture(id1, texB); err != nil {
		t.Fatal(err)
	}
	cubeB, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Material: &Material{Texture: texB}})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.SetGeometry("n2", cubeB)
	if err != nil {
		t.Fatal(err)
	}
	newLive := s.liveAssets()
	if newLive.seq <= oldLive.seq {
		t.Fatalf("expected monotonic scene live seq: old=%d new=%d", oldLive.seq, newLive.seq)
	}

	var g gpuRenderer
	g.textures = make(map[textureKey]*gpuTexture)
	g.geometries = make(map[geometryKey]*gpuGeometry)

	tkB := textureKey{src: texB, aniso: MaxAnisotropy}
	gtB := &gpuTexture{}
	gtB.owner.addScene(s.sceneID)
	g.textures[tkB] = gtB

	gk2 := geometryKey{node: id2, revision: s.nodes[id2].geometryRevision}
	gg2 := &gpuGeometry{}
	gg2.owner.addScene(s.sceneID)
	g.geometries[gk2] = gg2

	// First observe newLive, then present oldLive (as budgeted Upload does).
	g.evictRetiredTextures(newLive, nil)
	g.evictRetiredGeometries(newLive, nil)

	g.evictRetiredTextures(oldLive, nil)
	g.evictRetiredGeometries(oldLive, nil)

	if g.textures[tkB] == nil {
		t.Fatal("older UploadFrame snapshot evicted newer scene texture texB")
	}
	if g.geometries[gk2] == nil {
		t.Fatal("older UploadFrame snapshot evicted newer scene geometry n2")
	}
}

// UploadFrameInto reuses caller-owned UploadScratch across multi-root,
// multi-LOD subtrees and default Look lights with zero heap allocations.
func TestUploadFrameIntoReusesScratchWithZeroAllocations(t *testing.T) {
	s := NewScene()
	rootA, err := s.Add(Root, "district-a")
	if err != nil {
		t.Fatal(err)
	}
	rootB, err := s.Add(Root, "district-b")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetVisible(rootB, false); err != nil {
		t.Fatal(err)
	}

	hi, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 2, Y: 2, Z: 2}})
	if err != nil {
		t.Fatal(err)
	}
	mid, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 1.5}})
	if err != nil {
		t.Fatal(err)
	}
	lo, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}})
	if err != nil {
		t.Fatal(err)
	}

	for i := range 8 {
		parent := rootA
		if i >= 4 {
			parent = rootB
		}
		id, err := s.Add(parent, "lod-"+string(rune('a'+i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLOD(id, []LODLevel{
			{MaxDistance: 20, Geometry: hi},
			{MaxDistance: 80, Geometry: mid},
			{MaxDistance: 0, Geometry: lo},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var scratch UploadScratch
	f0, err := s.UploadFrameInto(&scratch, rootA, rootB)
	if err != nil {
		t.Fatal(err)
	}
	if len(f0.Draws) != 8 || len(f0.extraUploads) != 16 {
		t.Fatalf("got Draws=%d extraUploads=%d, want 8 and 16", len(f0.Draws), len(f0.extraUploads))
	}

	allocs := testing.AllocsPerRun(100, func() {
		f, err := s.UploadFrameInto(&scratch, rootA, rootB)
		if err != nil || len(f.Draws) != 8 {
			t.Fatalf("UploadFrameInto failed: draws=%d err=%v", len(f.Draws), err)
		}
	})
	if allocs != 0 {
		t.Fatalf("UploadFrameInto AllocsPerRun = %v, want 0", allocs)
	}
}

// UploadFrameWith restricts multi-LOD nodes to only the LOD tiers selected
// along the supplied camera poses, omits nodes beyond finite cutoffs or outside
// every camera frustum when Cull is set, and leaves Scene LOD hysteresis alone.
func TestUploadFrameWithCameraPosesSelectsOnlyVisitedLODTiers(t *testing.T) {
	s := NewScene()
	s.SetLODHysteresis(0.2)

	makeTier := func(r uint8) (Geometry, *Texture) {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		img.SetNRGBA(0, 0, color.NRGBA{R: r, G: 50, B: 80, A: 255})
		tex, err := NewTexture(img)
		if err != nil {
			t.Fatal(err)
		}
		g, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 2, Y: 2, Z: 2},
			Material: &Material{Texture: tex},
		})
		if err != nil {
			t.Fatal(err)
		}
		return g, tex
	}

	lod0, tex0 := makeTier(200)
	lod1, tex1 := makeTier(120)
	lod2, tex2 := makeTier(40)

	tower, err := s.Add(Root, "tower")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLOD(tower, []LODLevel{
		{MaxDistance: 15, Geometry: lod0},
		{MaxDistance: 60, Geometry: lod1},
		{MaxDistance: 0, Geometry: lod2},
	}); err != nil {
		t.Fatal(err)
	}

	// Distant prop with finite MaxDistance=10 that no camera pose approaches.
	propGeom, propTex := makeTier(250)
	prop, err := s.Add(Root, "far-prop")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTransform(prop, nt3dmath.Translation(nt3dmath.Vec3{Z: -500})); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLOD(prop, []LODLevel{
		{MaxDistance: 10, Geometry: propGeom},
	}); err != nil {
		t.Fatal(err)
	}

	// Off-frustum building behind all cameras.
	behindGeom, behindTex := makeTier(99)
	behind, err := s.SetGeometry("behind-building", behindGeom)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTransform(behind, nt3dmath.Translation(nt3dmath.Vec3{X: -300})); err != nil {
		t.Fatal(err)
	}
	_ = behind

	// Two poses looking toward origin along -X (Azimuth=0 places eye at +X):
	// Distance 35 selects LOD1; Distance 90 selects LOD2; neither visits <15 (LOD0).
	poses := []Camera{
		{Projection: Perspective, Target: nt3dmath.Vec3{}, Distance: 35, FOV: 50, Far: 200},
		{Projection: Perspective, Target: nt3dmath.Vec3{}, Distance: 90, FOV: 50, Far: 200},
	}

	var scratch UploadScratch
	uf, err := s.UploadFrameWith(&scratch, UploadOptions{
		Cameras: poses,
		Cull:    true,
		Width:   128,
		Height:  128,
	})
	if err != nil {
		t.Fatal(err)
	}

	var textures []*Texture
	for i := range uf.Draws {
		if m := uf.Draws[i].Geometry.Material; m != nil && m.Texture != nil {
			textures = append(textures, m.Texture)
		}
	}
	for i := range uf.extraUploads {
		if m := uf.extraUploads[i].geom.Material; m != nil && m.Texture != nil {
			textures = append(textures, m.Texture)
		}
	}

	hasTex := func(want *Texture) bool {
		for _, got := range textures {
			if got == want {
				return true
			}
		}
		return false
	}
	if hasTex(tex0) {
		t.Fatal("UploadFrameWith included unvisited close tier LOD0")
	}
	if !hasTex(tex1) || !hasTex(tex2) {
		t.Fatalf("UploadFrameWith missed visited tiers LOD1 (%v) or LOD2 (%v)", hasTex(tex1), hasTex(tex2))
	}
	if hasTex(propTex) {
		t.Fatal("UploadFrameWith included prop beyond finite LOD cutoff")
	}
	if hasTex(behindTex) {
		t.Fatal("UploadFrameWith with Cull=true included off-frustum behind-building")
	}
	if s.nodes[tower].lodEpoch != 0 {
		t.Fatalf("UploadFrameWith mutated tower LOD hysteresis epoch to %d", s.nodes[tower].lodEpoch)
	}
}
