// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"context"
	"image/color"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// MaxDecodesPerFrame bounds how many tiles are decoded and uploaded on a single
// Update call so a browser frame thread never stalls, showing coarser tiles
// until finer levels arrive on subsequent frames.
func TestDecodeCapSpreadsTileWorkAcrossFrames(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}
	tileBytes := solidPNG(t, 64, 64, color.NRGBA{R: 50, G: 120, B: 190, A: 255})

	src := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if layer != SurfaceLayer || z > 6 {
			return nil, ErrNoTile
		}
		return tileBytes, nil
	})

	sc := nt3d.NewScene()
	g, err := New(sc, Options{
		Frame:              enu,
		Overview:           solidImage(64, 32, color.NRGBA{R: 20, G: 40, B: 80, A: 255}),
		Source:             src,
		MaxZoom:            6,
		MaxDecodesPerFrame: 2,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	cam := lookDownCamera(nt3dmath.Vec3d{Z: 80_000}, 8_000, 2_500_000)

	// Frame 1: must decode at most 2 tiles and still produce a valid, complete
	// globe frame immediately using overview/coarse fallbacks.
	if err := g.Update(cam, 800, 600); err != nil {
		t.Fatalf("Update 1: %v", err)
	}
	st1 := g.Stats()
	if st1.DecodesThisFrame > 2 {
		t.Fatalf("frame 1 decoded %d tiles, want <= 2", st1.DecodesThisFrame)
	}
	if st1.TilesResident > 2 {
		t.Fatalf("frame 1 resident tiles = %d, want <= 2", st1.TilesResident)
	}
	if st1.PatchesDrawn == 0 {
		t.Fatal("expected globe patches drawn on frame 1 using coarse fallback")
	}

	// Step through subsequent frames: each frame respects the cap of 2 and
	// resident count climbs monotonically until pending work settles.
	prevResident := st1.TilesResident
	settled := false
	for frame := 2; frame <= 40; frame++ {
		if err := g.Update(cam, 800, 600); err != nil {
			t.Fatalf("Update %d: %v", frame, err)
		}
		st := g.Stats()
		if st.DecodesThisFrame > 2 {
			t.Fatalf("frame %d decoded %d tiles, want <= 2", frame, st.DecodesThisFrame)
		}
		if st.TilesResident < prevResident {
			t.Fatalf("resident tiles dropped unexpectedly without budget pressure: %d -> %d", prevResident, st.TilesResident)
		}
		prevResident = st.TilesResident
		if st.PendingRequests == 0 && st.DecodesThisFrame == 0 {
			settled = true
			break
		}
	}
	if !settled {
		t.Fatalf("tile requests did not settle within 40 frames (pending=%d)", g.Stats().PendingRequests)
	}
	if prevResident <= 2 {
		t.Fatalf("expected > 2 resident tiles after settling, got %d", prevResident)
	}
}

// MaxTileBytes enforces an upper bound on GPU tile memory, evicting unused
// tiles from zoom levels the camera has left while tracking PeakTileGPUBytes.
func TestMemoryCapReleasesLevelsCameraHasLeft(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}
	// Each 256x256 RGBA8 mipmapped tile accounts for ~349,524 bytes (~341 KiB).
	tileBytes := solidPNG(t, 256, 256, color.NRGBA{R: 70, G: 130, B: 180, A: 255})

	src := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if layer != SurfaceLayer || z > 12 {
			return nil, ErrNoTile
		}
		return tileBytes, nil
	})

	// Budget of 8 MiB (~24 mipmapped 256x256 tiles). Without eviction, visiting
	// 8 altitude bands would accumulate > 60 tiles (> 20 MiB).
	const budgetBytes = 8 << 20

	sc := nt3d.NewScene()
	g, err := New(sc, Options{
		Frame:              enu,
		Overview:           solidImage(64, 32, color.NRGBA{R: 15, G: 30, B: 60, A: 255}),
		Source:             src,
		MaxZoom:            12,
		MaxDecodesPerFrame: 16,
		MaxTileBytes:       budgetBytes,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	heights := []float64{6_000_000, 1_500_000, 400_000, 100_000, 25_000, 6_000, 1_500}
	var totalDecoded int
	for _, h := range heights {
		cam := lookDownCamera(nt3dmath.Vec3d{Z: h}, max(100, h*0.1), max(250_000, h*3))
		for range 4 {
			if err := g.Update(cam, 640, 480); err != nil {
				t.Fatalf("Update at h=%g: %v", h, err)
			}
			st := g.Stats()
			totalDecoded += st.DecodesThisFrame
			if st.TileGPUBytes > budgetBytes {
				t.Fatalf("h=%g: TileGPUBytes=%d exceeds MaxTileBytes=%d", h, st.TileGPUBytes, budgetBytes)
			}
		}
	}
	st := g.Stats()
	if totalDecoded <= st.TilesResident {
		t.Fatalf("expected departed zoom levels to be evicted (totalDecoded=%d, resident=%d)", totalDecoded, st.TilesResident)
	}
	if st.PeakTileGPUBytes > budgetBytes || st.PeakTileGPUBytes < st.TileGPUBytes {
		t.Fatalf("invalid PeakTileGPUBytes=%d (current=%d, budget=%d)", st.PeakTileGPUBytes, st.TileGPUBytes, budgetBytes)
	}
}
