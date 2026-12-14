// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"context"
	"image/color"
	"sync/atomic"
	"testing"
	"time"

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

// Once visible leaves fill MaxTileBytes (as a 4K or Retina viewport does at the
// default 32 MiB budget), steady-state Update calls stop fetching and decoding
// finer tiles instead of refetching them every frame, and resume loading when
// the camera moves and frees budget from departed tiles.
func TestFullTileBudgetDoesNotRefetchEveryFrame(t *testing.T) {
	tileBytes := solidPNG(t, 256, 256, color.NRGBA{R: 70, G: 130, B: 180, A: 255})

	for _, tc := range []struct {
		name    string
		workers int
		budget  int64
	}{
		{name: "sync_4k_default_32MiB", workers: 0, budget: 0}, // 0 -> default 32 MiB
		{name: "async_4k_4MiB", workers: 2, budget: 4 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fetches atomic.Int64
			src := SourceFunc(func(_ context.Context, _ Layer, z, _, _ int) ([]byte, error) {
				fetches.Add(1)
				if z > 12 {
					return nil, ErrNoTile
				}
				return tileBytes, nil
			})

			focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
			enu := nt3dgeo.ENU{Origin: focus}
			sc := nt3d.NewScene()
			g, err := New(sc, Options{
				Frame:              enu,
				Overview:           solidImage(64, 32, color.NRGBA{R: 15, G: 30, B: 60, A: 255}),
				LightsOverview:     solidImage(64, 32, color.NRGBA{R: 10, G: 10, B: 5, A: 255}),
				Source:             src,
				MaxZoom:            12,
				MaxDecodesPerFrame: 16,
				MaxTileBytes:       tc.budget,
				Workers:            tc.workers,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer g.Close()

			// 4K viewport (3840x2160) with Surface + Lights easily exceeds 32 MiB.
			cam := lookDownCamera(nt3dmath.Vec3d{Z: 120_000}, 10_000, 3_000_000)
			settled := false
			for frame := range 40 {
				if err := g.Update(cam, 3840, 2160); err != nil {
					t.Fatalf("Update %d: %v", frame, err)
				}
				if tc.workers > 0 {
					time.Sleep(2 * time.Millisecond)
				}
				st := g.Stats()
				if frame > 2 && st.DecodesThisFrame == 0 && st.PendingRequests == 0 {
					settled = true
					break
				}
			}
			if !settled {
				t.Fatalf("4K view never settled once budget filled: stats=%+v fetches=%d", g.Stats(), fetches.Load())
			}

			fetchesAtSettle := fetches.Load()
			for frame := range 20 {
				if err := g.Update(cam, 3840, 2160); err != nil {
					t.Fatalf("steady Update %d: %v", frame, err)
				}
				if tc.workers > 0 {
					time.Sleep(time.Millisecond)
				}
				if st := g.Stats(); st.DecodesThisFrame != 0 || st.PendingRequests != 0 {
					t.Fatalf("steady frame %d still decoding/pending: %+v", frame, st)
				}
			}
			if got := fetches.Load(); got != fetchesAtSettle {
				t.Fatalf("refetched %d tiles across 20 steady frames after budget was full (before=%d, after=%d)", got-fetchesAtSettle, fetchesAtSettle, got)
			}

			// Moving the camera to another altitude/view frees departed tiles and loads new ones.
			highCam := lookDownCamera(nt3dmath.Vec3d{X: 2_500_000, Z: 4_000_000}, 100_000, 12_000_000)
			var movedDecodes int
			for range 10 {
				if err := g.Update(highCam, 1280, 720); err != nil {
					t.Fatalf("moved Update: %v", err)
				}
				if tc.workers > 0 {
					time.Sleep(2 * time.Millisecond)
				}
				movedDecodes += g.Stats().DecodesThisFrame
			}
			if movedDecodes == 0 {
				t.Fatal("expected new view to evict departed tiles and decode new ones")
			}
		})
	}
}
