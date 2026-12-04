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
