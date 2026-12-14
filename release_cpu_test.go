// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"runtime"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Swapping a node's texture, normal map, material, outline, or geometry
// thousands of times never accumulates dead sceneGeometry copies or textures in
// cpuGeometryStore.targets, keeping live heap memory flat with or without
// SetReleaseCPU or KeepCPU.
func TestSceneRepeatedTextureMaterialAndGeometrySwapsKeepHeapFlat(t *testing.T) {
	s := NewScene()

	makeColorTex := func(i int) *Texture {
		img := image.NewNRGBA(image.Rect(0, 0, 128, 128)) // 64 KiB pixels per texture
		img.Pix[0] = byte(i)
		img.Pix[3] = 255
		tex, err := NewTexture(img)
		if err != nil {
			t.Fatal(err)
		}
		return tex
	}
	makeNormTex := func(i int) *Texture {
		img := image.NewNRGBA(image.Rect(0, 0, 64, 64)) // 16 KiB pixels per normal map
		img.Pix[0] = byte(120 + i%16)
		img.Pix[1] = 128
		img.Pix[2] = 255
		img.Pix[3] = 255
		nm, err := NewNormalMap(img)
		if err != nil {
			t.Fatal(err)
		}
		return nm
	}

	initTex := makeColorTex(0)
	initNorm := makeNormTex(0)
	baseMesh, err := BuildHeightfield(Heightfield{
		NX: 33, NY: 33,
		MinX: -2, MaxX: 2, MinY: -2, MaxY: 2,
		Sampler: func(x, y float32) float32 { return 0 },
		Material: &Material{
			Shading: ShadePBR,
			Texture: initTex,
			Normal:  NormalStyle{Map: initNorm, Strength: 1, Repeat: true},
			PBR:     PBRStyle{Roughness: 0.4},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	videoNode, err := s.SetGeometry("video-screen", baseMesh)
	if err != nil {
		t.Fatal(err)
	}
	sharedMesh, err := NewSharedGeometry(baseMesh)
	if err != nil {
		t.Fatal(err)
	}
	sharedNode, err := s.SetShared("shared-screen", sharedMesh)
	if err != nil {
		t.Fatal(err)
	}
	waterNode, err := s.SetGeometry("water-tile", baseMesh)
	if err != nil {
		t.Fatal(err)
	}

	// Warm up allocator steady state over a few iterations, then measure live heap.
	for i := range 20 {
		if err := s.SetNodeTexture(videoNode, makeColorTex(i)); err != nil {
			t.Fatal(err)
		}
		if err := s.SetNodeNormalMap(videoNode, makeNormTex(i)); err != nil {
			t.Fatal(err)
		}
		if err := s.SetNodeTexture(sharedNode, makeColorTex(i)); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	// 2,000 texture + normal-map + material + outline + geometry swaps:
	// without the fix, 2,000 * (64 KiB + 16 KiB + 64 KiB) > 280 MiB of textures
	// stay pinned in cpuGeometryStore.targets!
	const iterations = 2000
	for i := 1; i <= iterations; i++ {
		ct := makeColorTex(i)
		nt := makeNormTex(i)
		if err := s.SetNodeTexture(videoNode, ct); err != nil {
			t.Fatal(err)
		}
		if err := s.SetNodeNormalMap(videoNode, nt); err != nil {
			t.Fatal(err)
		}
		if err := s.SetNodeTexture(sharedNode, ct); err != nil {
			t.Fatal(err)
		}
		if i%4 == 0 {
			mat := &Material{
				Shading: ShadePBR,
				Texture: ct,
				Normal:  NormalStyle{Map: nt, Strength: 0.8, Repeat: true},
				PBR:     PBRStyle{Roughness: 0.5},
			}
			if err := s.ApplyMaterial(videoNode, mat); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyOutline(videoNode, OutlineStyle{Width: float32(1 + i%2)}); err != nil {
				t.Fatal(err)
			}
		}
		if i%2 == 0 {
			rebuilt := baseMesh
			rebuilt.Material = &Material{
				Shading: ShadePBR,
				Texture: ct,
				Normal:  NormalStyle{Map: nt, Strength: 1, Repeat: true},
				PBR:     PBRStyle{Roughness: 0.3},
			}
			if err := s.SetNodeGeometry(waterNode, rebuilt); err != nil {
				t.Fatal(err)
			}
		}
	}

	if got := len(s.nodes[videoNode].geometry.cpu.targets); got != 1 {
		t.Fatalf("videoNode cpu.targets len = %d, want 1", got)
	}
	// sharedMesh holds &sharedMesh.geometry plus the 1 active clone on sharedNode.
	if got := len(sharedMesh.geometry.cpu.targets); got != 2 {
		t.Fatalf("sharedMesh cpu.targets len = %d, want 2", got)
	}

	// Removing sharedNode detaches its clone from sharedMesh.geometry.cpu.targets.
	if err := s.Remove(sharedNode); err != nil {
		t.Fatal(err)
	}
	if got := len(sharedMesh.geometry.cpu.targets); got != 1 {
		t.Fatalf("sharedMesh cpu.targets len after Remove = %d, want 1", got)
	}

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	var growth int64
	if after.HeapAlloc > before.HeapAlloc {
		growth = int64(after.HeapAlloc - before.HeapAlloc)
	}
	// 2,000 iterations allocated > 280 MiB of transient textures and meshes;
	// live HeapAlloc after GC must remain flat (well under 4 MiB).
	const maxGrowth = 4 << 20
	if growth > maxGrowth {
		t.Fatalf("live HeapAlloc grew by %d bytes (%.2f MiB: %d -> %d) across %d swaps; want <= %d",
			growth, float64(growth)/(1<<20), before.HeapAlloc, after.HeapAlloc, iterations, maxGrowth)
	}
}

// Scene.HeldCPUBytes reports the unique unreleased CPU geometry and texture
// byte count across scene nodes, and CPUReleasedError unwraps to ErrCPUReleased
// while exposing the affected NodeID, Name, Resource, and Texture via errors.As.
func TestSceneHeldCPUBytesAndTypedCPUReleasedError(t *testing.T) {
	s := NewScene()
	if s.HeldCPUBytes() != 0 {
		t.Fatalf("empty Scene.HeldCPUBytes() = %d, want 0", s.HeldCPUBytes())
	}

	img := image.NewNRGBA(image.Rect(0, 0, 32, 32)) // 4,096 B pixels
	tex, err := NewTexture(img)
	if err != nil {
		t.Fatal(err)
	}
	cube, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 1, Y: 1, Z: 1},
		Material: &Material{Shading: ShadePBR, Texture: tex},
	})
	if err != nil {
		t.Fatal(err)
	}
	sg, err := NewSharedGeometry(cube)
	if err != nil {
		t.Fatal(err)
	}

	aID, err := s.SetShared("a", sg)
	if err != nil {
		t.Fatal(err)
	}
	heldOne := s.HeldCPUBytes()
	if heldOne <= 32*32*4 {
		t.Fatalf("HeldCPUBytes after SetShared = %d, want > %d", heldOne, 32*32*4)
	}

	// Second node sharing sg and tex must not double-count shared CPU storage.
	bID, err := s.SetShared("b", sg)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.HeldCPUBytes(); got != heldOne {
		t.Fatalf("HeldCPUBytes with 2 shared nodes = %d, want %d (no double count)", got, heldOne)
	}
	_ = aID
	if err := s.Remove(bID); err != nil {
		t.Fatal(err)
	}
	s.Clear()
	if got := s.HeldCPUBytes(); got != 0 {
		t.Fatalf("HeldCPUBytes after Clear = %d, want 0", got)
	}

	// Verify typed CPUReleasedError satisfies both errors.Is and errors.As.
	typedErr := cpuReleasedTextureError(42, "billboard-7", tex)
	if !errors.Is(typedErr, ErrCPUReleased) {
		t.Fatalf("CPUReleasedError does not unwrap to ErrCPUReleased: %v", typedErr)
	}
	var ce *CPUReleasedError
	if !errors.As(typedErr, &ce) {
		t.Fatalf("errors.As(*CPUReleasedError) failed on %T", typedErr)
	}
	if ce.Node != 42 || ce.Name != "billboard-7" || ce.Resource != "texture" || ce.Texture != tex {
		t.Fatalf("unexpected CPUReleasedError fields: %+v", ce)
	}
	_ = color.RGBA{}
}

// A crease rebuild rereads the vertices of a displaced mesh. Releasing the
// CPU copy of every other uploaded mesh must leave those vertices in place.
func TestReleaseUploadedCPUKeepsDisplacedMeshVertices(t *testing.T) {
	shared := &gpuShared{}
	shared.releaseCPU.Store(true)
	g := &gpuRenderer{shared: shared}

	kept := &sceneGeometry{Geometry: Geometry{Vertices: []Vertex{{}}}}
	keptStore := &cpuGeometryStore{bytes: 64, targets: []*sceneGeometry{kept}}
	displaced := Frame{Draws: []Draw{{
		Geometry: Geometry{Displacement: &VertexDisplacement{}},
		state:    geometryState{cpu: keptStore},
	}}}
	g.releaseUploadedCPU(displaced, []int{0})
	if kept.Vertices == nil || keptStore.released.Load() {
		t.Fatal("a displaced mesh lost the vertices a crease rereads")
	}

	freed := &sceneGeometry{Geometry: Geometry{Vertices: []Vertex{{}}}}
	freedStore := &cpuGeometryStore{bytes: 64, targets: []*sceneGeometry{freed}}
	plain := Frame{Draws: []Draw{{state: geometryState{cpu: freedStore}}}}
	g.releaseUploadedCPU(plain, []int{0})
	if freed.Vertices != nil || !freedStore.released.Load() {
		t.Fatal("a mesh without displacement kept its CPU copy")
	}
}

// The last scene wrapper of a CPU-released texture must drop the *Texture
// map key, or the value stays reachable and its cleanup never runs. Another
// live wrapper keeps the key.
func TestReleasedTextureDropsTheTextureKeyWhenOnlyTheRetainRemains(t *testing.T) {
	src := &Texture{}
	id := src.ensureID()
	td := &sharedTexData{key: sharedTexDataKey{src: src}, refs: 1}
	shared := &gpuShared{texData: map[sharedTexDataKey]*sharedTexData{td.key: td}}
	shared.retainReleasedTexture(src, id)
	if td.refs != 2 {
		t.Fatalf("refs = %d after retain, want 2", td.refs)
	}
	(&sharedTexture{shared: shared, data: td, key: textureKey{src: src}, refs: 1}).release()
	if _, ok := shared.texData[sharedTexDataKey{src: src}]; ok {
		t.Fatal("texData still keys the texture, so it cannot be collected")
	}
	if td.key.src != nil {
		t.Fatal("shared data still points at the texture")
	}
	if td.refs != 1 {
		t.Fatalf("refs = %d, want the retain left", td.refs)
	}
	held := false
	for _, h := range shared.releasedTexData {
		if h == td {
			held = true
		}
	}
	if !held {
		t.Fatal("the retain was dropped with the wrapper")
	}

	src2 := &Texture{}
	td2 := &sharedTexData{key: sharedTexDataKey{src: src2}, refs: 2}
	shared2 := &gpuShared{texData: map[sharedTexDataKey]*sharedTexData{td2.key: td2}}
	(&sharedTexture{shared: shared2, data: td2, key: textureKey{src: src2}, refs: 1}).release()
	if shared2.texData[td2.key] != td2 || td2.key.src != src2 {
		t.Fatal("a remaining wrapper lost the texture")
	}
}

// SharedGeometry.SetKeepCPU(true) retains CPU mesh slices even when called after
// NewSharedGeometry (and after SetShared / per-node clones), SetKeepCPU(false)
// allows subsequent release, and CPUReleasedError.Shared identifies a released
// SharedGeometry when CPU-only operations fail later.
func TestSharedGeometrySetKeepCPUAfterCreationAndCPUReleasedErrorShared(t *testing.T) {
	var nilSG *SharedGeometry
	nilSG.SetKeepCPU(true)
	if nilSG.KeepCPU() || nilSG.HasCPU() {
		t.Fatal("nil *SharedGeometry reported KeepCPU or HasCPU")
	}

	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: white})
	if err != nil {
		t.Fatal(err)
	}
	sg, err := NewSharedGeometry(cube) // Created with Geometry.KeepCPU == false, as nt3dmesh.Decode does.
	if err != nil {
		t.Fatal(err)
	}
	if sg.KeepCPU() {
		t.Fatal("expected initial sg.KeepCPU() == false")
	}
	if !sg.HasCPU() {
		t.Fatal("expected initial sg.HasCPU() == true")
	}

	s := NewScene()
	idA, err := s.SetShared("a", sg)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := s.SetShared("b", sg)
	if err != nil {
		t.Fatal(err)
	}
	// Branch node B onto a node-private sceneGeometry clone via ApplyMaterial.
	if err := s.ApplyMaterial(idB, &Material{BaseColor: color.RGBA{R: 200, G: 100, B: 80, A: 255}}); err != nil {
		t.Fatal(err)
	}

	// Mark sg KeepCPU AFTER creation and scene insertion: releaseUploadedCPU must retain it!
	sg.SetKeepCPU(true)
	if !sg.KeepCPU() || !sg.Geometry().KeepCPU {
		t.Fatal("sg.SetKeepCPU(true) did not update KeepCPU() and Geometry().KeepCPU")
	}

	shared := &gpuShared{}
	shared.releaseCPU.Store(true)
	g := &gpuRenderer{shared: shared}

	cam := DefaultCamera()
	fKept, err := s.StillFrame(cam, 48, 48)
	if err != nil {
		t.Fatal(err)
	}
	g.releaseUploadedCPU(fKept, []int{0, 1})
	if !sg.HasCPU() {
		t.Fatal("releaseUploadedCPU freed sg while sg.KeepCPU() == true")
	}
	if hit, err := s.TryPick(cam, fKept, 24, 24, 0); err != nil || hit == nil {
		t.Fatalf("TryPick after releaseUploadedCPU with sg.SetKeepCPU(true): hit=%v err=%v", hit, err)
	}
	sw := NewSoftwareRenderer()
	defer sw.Close()
	if _, err := sw.Render(fKept); err != nil {
		t.Fatalf("SoftwareRenderer.Render after releaseUploadedCPU with sg.SetKeepCPU(true): %v", err)
	}

	// Clearing KeepCPU allows subsequent release of both sg and node-private clones,
	// and CPUReleasedError.Shared points back to sg.
	sg.SetKeepCPU(false)
	if sg.KeepCPU() || sg.Geometry().KeepCPU {
		t.Fatal("sg.SetKeepCPU(false) left KeepCPU true")
	}
	g.releaseUploadedCPU(fKept, []int{0, 1})
	if sg.HasCPU() {
		t.Fatal("expected sg.HasCPU() == false after release")
	}

	fReleased, err := s.StillFrame(cam, 48, 48)
	if err != nil {
		t.Fatal(err)
	}
	_, pickErr := s.TryPick(cam, fReleased, 24, 24, 0)
	var ce *CPUReleasedError
	if !errors.As(pickErr, &ce) || ce.Shared != sg {
		t.Fatalf("TryPick error = %v (%+v), want *CPUReleasedError with Shared == sg", pickErr, ce)
	}
	_, swErr := sw.Render(fReleased)
	ce = nil
	if !errors.As(swErr, &ce) || ce.Shared != sg {
		t.Fatalf("SoftwareRenderer.Render error = %v (%+v), want *CPUReleasedError with Shared == sg", swErr, ce)
	}
	_ = idA
}
