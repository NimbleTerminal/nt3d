// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
)

// EdgeFeather outside [0, 1] or NaN is rejected by New.
func TestInvalidEdgeFeatherReturnsValidationError(t *testing.T) {
	ov := solidImage(16, 8, color.NRGBA{R: 20, G: 40, B: 80, A: 255})
	for _, bad := range []float64{-0.05, 1.05, math.NaN(), math.Inf(1)} {
		sc := nt3d.NewScene()
		_, err := New(sc, Options{
			Overview:    ov,
			EdgeFeather: bad,
		})
		if err == nil {
			t.Fatalf("expected error for invalid EdgeFeather=%v, got nil", bad)
		}
	}
}

// Transparent and semi-transparent pixels in a SurfaceLayer tile composite
// cleanly over the finest available coarser SurfaceLayer ancestor (and fall
// back to Overview when no coarser tile exists), never leaking white RGB stored
// under alpha=0.
func TestTransparentSurfaceTileCompositesOverCoarserAncestorAndOverview(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 0, Lon: 0}
	enu := nt3dgeo.ENU{Origin: focus}
	target4, ok := TileForGeodetic(focus, 4)
	if !ok {
		t.Fatal("TileForGeodetic failed")
	}
	anc2 := target4.Ancestor(2)

	// Fine z=4 tile: left half opaque coral (220, 70, 40, 255), right half
	// transparent with white RGB (255, 255, 255, 0) to catch unmasked RGB leaks.
	fineImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			if x < 32 {
				fineImg.SetNRGBA(x, y, color.NRGBA{R: 220, G: 70, B: 40, A: 255})
			} else {
				fineImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
			}
		}
	}
	var fineBuf bytes.Buffer
	if err := png.Encode(&fineBuf, fineImg); err != nil {
		t.Fatal(err)
	}
	finePNG := fineBuf.Bytes()
	coarseGreenPNG := solidPNG(t, 64, 64, color.NRGBA{R: 35, G: 185, B: 85, A: 255})
	blueOverview := solidImage(64, 32, color.NRGBA{R: 20, G: 65, B: 195, A: 255})

	// 1. With coarse green z=2 ancestor present: transparent right half of z=4
	// must show green (not white and not overview blue).
	srcWithAnc := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if layer != SurfaceLayer {
			return nil, ErrNoTile
		}
		c := Coord{Z: z, X: x, Y: y}
		switch c {
		case target4:
			return finePNG, nil
		case anc2:
			return coarseGreenPNG, nil
		default:
			return nil, ErrNoTile
		}
	})

	westLon, eastLon := target4.LonBounds()
	southLat, northLat := target4.LatBounds()
	midLat := 0.5 * (southLat + northLat)
	leftLon := westLon + 0.25*(eastLon-westLon)
	rightLon := westLon + 0.75*(eastLon-westLon)

	check := func(name string, src Source, wantRight color.RGBA) {
		t.Helper()
		sc := nt3d.NewScene()
		sc.SetLook(nt3d.Look{Background: color.RGBA{A: 255}})
		g, err := New(sc, Options{
			Frame:              enu,
			Overview:           blueOverview,
			Source:             src,
			MaxZoom:            4,
			Unlit:              true,
			Atmosphere:         AtmosphereOptions{Off: true},
			MaxDecodesPerFrame: 32,
		})
		if err != nil {
			t.Fatalf("%s: New: %v", name, err)
		}
		defer g.Close()

		// Look straight down at the left (opaque coral) quarter of target4.
		leftEye := enu.Point(nt3dgeo.Geodetic{Lat: midLat, Lon: leftLon, Height: 250_000})
		leftTgt := enu.Point(nt3dgeo.Geodetic{Lat: midLat, Lon: leftLon, Height: 0})
		camL := cameraLookingAt(leftEye, leftTgt, 20_000, 3_000_000)
		for range 6 {
			if err := g.Update(camL, 64, 64); err != nil {
				t.Fatalf("%s: Update left: %v", name, err)
			}
		}
		fL, err := sc.Frame(camL, 64, 64)
		if err != nil {
			t.Fatalf("%s: Frame left: %v", name, err)
		}
		gotL := pixelRGBA(renderSoftwareImage(t, fL), 32, 32)
		if absDiff(gotL.R, 220) > 10 || absDiff(gotL.G, 70) > 10 || absDiff(gotL.B, 40) > 10 {
			t.Fatalf("%s: opaque half pixel = %+v, want coral ~(220,70,40)", name, gotL)
		}

		// Look straight down at the right (alpha=0) quarter of target4.
		rightEye := enu.Point(nt3dgeo.Geodetic{Lat: midLat, Lon: rightLon, Height: 250_000})
		rightTgt := enu.Point(nt3dgeo.Geodetic{Lat: midLat, Lon: rightLon, Height: 0})
		camR := cameraLookingAt(rightEye, rightTgt, 20_000, 3_000_000)
		for range 6 {
			if err := g.Update(camR, 64, 64); err != nil {
				t.Fatalf("%s: Update right: %v", name, err)
			}
		}
		fR, err := sc.Frame(camR, 64, 64)
		if err != nil {
			t.Fatalf("%s: Frame right: %v", name, err)
		}
		gotR := pixelRGBA(renderSoftwareImage(t, fR), 32, 32)
		if absDiff(gotR.R, wantRight.R) > 12 || absDiff(gotR.G, wantRight.G) > 12 || absDiff(gotR.B, wantRight.B) > 12 {
			t.Fatalf("%s: transparent half pixel = %+v, want background ~%+v", name, gotR, wantRight)
		}
	}

	check("over-ancestor", srcWithAnc, color.RGBA{R: 35, G: 185, B: 85, A: 255})

	// 2. With no coarser tile in Source: transparent right half falls back to Overview blue.
	srcOverviewOnly := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if layer == SurfaceLayer && (Coord{Z: z, X: x, Y: y}) == target4 {
			return finePNG, nil
		}
		return nil, ErrNoTile
	})
	check("over-overview", srcOverviewOnly, color.RGBA{R: 20, G: 65, B: 195, A: 255})
}

// Options.EdgeFeather smoothly feathers the outer perimeter of a sparse block
// of SurfaceLayer tiles into the coarser fallback where neighbors return
// ErrNoTile, while keeping the interior seam between adjacent present tiles at
// full strength.
func TestEdgeFeatherBlendsSparseFocusBlockContinuouslyIntoFallback(t *testing.T) {
	// 2x2 block of gold z=4 tiles (x=7..8, y=7..8) centered on (0 N, 0 E) over
	// a dark blue overview, with EdgeFeather = 0.5.
	focus := nt3dgeo.Geodetic{Lat: 0, Lon: 0}
	enu := nt3dgeo.ENU{Origin: focus}

	goldPNG := solidPNG(t, 64, 64, color.NRGBA{R: 240, G: 200, B: 50, A: 255})
	blueOverview := solidImage(64, 32, color.NRGBA{R: 20, G: 50, B: 150, A: 255})

	src := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if layer == SurfaceLayer && z == 4 && (x == 7 || x == 8) && (y == 7 || y == 8) {
			return goldPNG, nil
		}
		return nil, ErrNoTile
	})

	sc := nt3d.NewScene()
	sc.SetLook(nt3d.Look{Background: color.RGBA{A: 255}})
	g, err := New(sc, Options{
		Frame:              enu,
		Overview:           blueOverview,
		Source:             src,
		MaxZoom:            4,
		EdgeFeather:        0.5,
		Unlit:              true,
		Atmosphere:         AtmosphereOptions{Off: true},
		MaxDecodesPerFrame: 32,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	sampleAtLon := func(lonDeg float64) color.RGBA {
		eye := enu.Point(nt3dgeo.Geodetic{Lat: 2.0, Lon: lonDeg, Height: 220_000})
		tgt := enu.Point(nt3dgeo.Geodetic{Lat: 2.0, Lon: lonDeg, Height: 0})
		cam := cameraLookingAt(eye, tgt, 20_000, 3_000_000)
		for range 6 {
			if err := g.Update(cam, 64, 64); err != nil {
				t.Fatalf("Update at lon=%g: %v", lonDeg, err)
			}
		}
		f, err := sc.Frame(cam, 64, 64)
		if err != nil {
			t.Fatalf("Frame at lon=%g: %v", lonDeg, err)
		}
		return pixelRGBA(renderSoftwareImage(t, f), 32, 32)
	}

	// Tile (4, 8, 7) spans longitude [0, +22.5 deg] and latitude [0, ~21.94 deg].
	// At lat=2 deg (near its southern interior edge shared with (4, 8, 8)):
	// - lon = +2.0 deg (near shared interior edge x=7|8, far from missing East x=9): full gold!
	// - lon = +16.875 deg (u=0.75, halfway across the 0.5 East feather band): mid blend!
	// - lon = +22.2 deg (u~0.987, right at the East border next to missing x=9): near overview blue!
	inner := sampleAtLon(2.0)
	mid := sampleAtLon(16.875)
	outer := sampleAtLon(22.2)

	if inner.R < 225 || inner.B > 70 {
		t.Fatalf("interior of 2x2 block was unexpectedly feathered: %+v, want gold ~(240,200,50)", inner)
	}
	if !(mid.R > outer.R+40 && mid.R < inner.R-40) {
		t.Fatalf("mid-feather pixel %+v is not smoothly between outer %+v and inner %+v", mid, outer, inner)
	}
	if outer.R > 60 || outer.B < 125 {
		t.Fatalf("outer perimeter pixel %+v did not feather to overview blue ~(20,50,150)", outer)
	}
}
