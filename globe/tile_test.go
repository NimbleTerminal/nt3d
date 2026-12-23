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
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Web Mercator coordinates cover [-180, 180] in longitude and
// [-MaxMercatorLat, +MaxMercatorLat] in latitude, round-tripping cleanly and
// mapping descendant patches onto exact power-of-two UV sub-rectangles of any
// ancestor tile.
func TestMercatorBoundsAndAncestorUV(t *testing.T) {
	if math.Abs(MaxMercatorLat-85.05112877980659) > 1e-9 {
		t.Fatalf("MaxMercatorLat = %.12f, want ~85.05112877980659", MaxMercatorLat)
	}

	for _, lat := range []float64{-85.0, -60.0, -40.757, 0.0, 40.757, 66.5, 85.0} {
		y := LatToMercatorY(lat)
		got := MercatorYToLat(y)
		if math.Abs(got-lat) > 1e-9 {
			t.Fatalf("MercatorYToLat(LatToMercatorY(%g)) = %.12f, diff=%g", lat, got, math.Abs(got-lat))
		}
	}
	if yNorth := LatToMercatorY(MaxMercatorLat); math.Abs(yNorth) > 1e-12 {
		t.Fatalf("LatToMercatorY(+MaxMercatorLat) = %g, want 0", yNorth)
	}
	if ySouth := LatToMercatorY(-MaxMercatorLat); math.Abs(ySouth-1.0) > 1e-12 {
		t.Fatalf("LatToMercatorY(-MaxMercatorLat) = %g, want 1", ySouth)
	}

	// Polar coordinates outside Web Mercator report ok=false.
	if _, ok := TileForGeodetic(nt3dgeo.Geodetic{Lat: 87.0, Lon: 10.0}, 4); ok {
		t.Fatal("expected TileForGeodetic above MaxMercatorLat to return ok=false")
	}

	// Ancestor UV mapping: child (z=5, x=9, y=12) inside ancestor (z=3, x=2, y=3).
	// dx = 9 - 2*4 = 1, dy = 12 - 3*4 = 0, scale = 0.25.
	uv := AncestorUV(Coord{Z: 5, X: 9, Y: 12}, Coord{Z: 3, X: 2, Y: 3})
	if math.Abs(float64(uv.ScaleU-0.25)) > 1e-6 || math.Abs(float64(uv.ScaleV-0.25)) > 1e-6 {
		t.Fatalf("AncestorUV scale = (%g, %g), want (0.25, 0.25)", uv.ScaleU, uv.ScaleV)
	}
	if math.Abs(float64(uv.OffsetU-0.25)) > 1e-6 || math.Abs(float64(uv.OffsetV-0.0)) > 1e-6 {
		t.Fatalf("AncestorUV offset = (%g, %g), want (0.25, 0)", uv.OffsetU, uv.OffsetV)
	}
}

// Quadtree selection stays coarse in high orbit, refines under the camera down
// to 1 km altitude (keeping ellipsoid chord sagitta smooth even when raster
// MaxZoom is lower), and balances neighbors to within 1 zoom level across
// interior edges and the +-180 degree date line.
func TestTileSelectionRefinesNearCameraAndBalancesNeighbors(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}

	// 1. High orbit (12,000 km up): coarse patches only.
	orbitEye := enu.Point(nt3dgeo.Geodetic{Lat: focus.Lat, Lon: focus.Lon, Height: 12_000_000})
	orbitCam := lookDownCamera(orbitEye, 1_000_000, 25_000_000)
	orbitLeaves, _ := selectQuadtreeWithBorder(enu, orbitCam, 1280, 720, 14, 1.5)
	if len(orbitLeaves) == 0 {
		t.Fatal("expected non-empty quadtree leaves from orbit")
	}
	maxOrbitZ := 0
	for _, leaf := range orbitLeaves {
		if leaf.Coord.Z > maxOrbitZ {
			maxOrbitZ = leaf.Coord.Z
		}
	}
	if maxOrbitZ > 5 {
		t.Fatalf("high orbit max zoom = %d, want <= 5", maxOrbitZ)
	}
	assertBalancedQuadtree(t, orbitLeaves)

	// 2. Low altitude (1.2 km up): refines finely under the camera so curvature
	// sagitta is sub-meter, while staying balanced across all neighbor edges.
	lowEye := nt3dmath.Vec3d{X: 0, Y: 0, Z: 1_200}
	lowCam := lookDownCamera(lowEye, 100, 250_000)
	lowLeaves, _ := selectQuadtreeWithBorder(enu, lowCam, 1280, 720, 14, 1.5)
	maxLowZ := 0
	for _, leaf := range lowLeaves {
		if leaf.Coord.Z > maxLowZ {
			maxLowZ = leaf.Coord.Z
		}
	}
	if maxLowZ < 11 {
		t.Fatalf("1.2 km altitude max zoom = %d, want >= 11 for smooth ground curvature", maxLowZ)
	}
	assertBalancedQuadtree(t, lowLeaves)

	// 3. Date-line focus (Lon = 179.95 deg, 20 km up): balancing wraps cleanly
	// across x = 2^z - 1 <-> x = 0.
	dlFocus := nt3dgeo.Geodetic{Lat: 15.0, Lon: 179.95}
	dlENU := nt3dgeo.ENU{Origin: dlFocus}
	dlCam := lookDownCamera(nt3dmath.Vec3d{Z: 20_000}, 2_000, 1_000_000)
	dlLeaves, _ := selectQuadtreeWithBorder(dlENU, dlCam, 1280, 720, 12, 1.5)
	assertBalancedQuadtree(t, dlLeaves)
}

// Surface and lights layers resolve independently to the finest resident tile
// covering each patch, falling back through coarser ancestors and finally to
// the overview when tiles are absent (ErrNoTile) or still queued.
func TestFallbackChoosesFinestResidentTileThenOverview(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}
	target6, ok := TileForGeodetic(focus, 6)
	if !ok {
		t.Fatal("TileForGeodetic failed at focus")
	}
	anc4 := Coord{Z: 4, X: target6.X >> 2, Y: target6.Y >> 2}
	anc2 := Coord{Z: 2, X: target6.X >> 4, Y: target6.Y >> 4}

	tilePNG := solidPNG(t, 16, 16, color.NRGBA{R: 60, G: 140, B: 200, A: 255})
	lightsPNG := solidPNG(t, 16, 16, color.NRGBA{R: 255, G: 215, B: 128, A: 200})

	// Surface has anc4, Lights only has anc2; finer tiles return ErrNoTile.
	src := SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		c := Coord{Z: z, X: x, Y: y}
		if layer == SurfaceLayer && c == anc4 {
			return tilePNG, nil
		}
		if layer == LightsLayer && c == anc2 {
			return lightsPNG, nil
		}
		return nil, ErrNoTile
	})

	sc := nt3d.NewScene()
	g, err := New(sc, Options{
		Frame:          enu,
		Overview:       solidImage(32, 16, color.NRGBA{R: 10, G: 20, B: 40, A: 255}),
		LightsOverview: solidImage(32, 16, color.NRGBA{R: 255, G: 200, B: 100, A: 64}),
		Source:         src,
		MaxZoom:        6,
		// Plenty of decode budget to settle in a few updates.
		MaxDecodesPerFrame: 64,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	cam := lookDownCamera(nt3dmath.Vec3d{Z: 120_000}, 10_000, 3_000_000)
	for range 6 {
		if err := g.Update(cam, 800, 600); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}

	surfBound, lightsBound := g.cache.resolve(SurfaceLayer, target6), g.cache.resolve(LightsLayer, target6)
	if !surfBound.hasTile || surfBound.coord != anc4 {
		t.Fatalf("surface resolved = %+v, want tile %+v", surfBound, anc4)
	}
	if !lightsBound.hasTile || lightsBound.coord != anc2 {
		t.Fatalf("lights resolved = %+v, want tile %+v", lightsBound, anc2)
	}

	wantSurfUV := AncestorUV(target6, anc4)
	if surfBound.uv != wantSurfUV {
		t.Fatalf("surface UV = %+v, want %+v", surfBound.uv, wantSurfUV)
	}
	wantLightsUV := AncestorUV(target6, anc2)
	if lightsBound.uv != wantLightsUV {
		t.Fatalf("lights UV = %+v, want %+v", lightsBound.uv, wantLightsUV)
	}
}

func assertBalancedQuadtree(t *testing.T, leaves []quadLeaf) {
	t.Helper()
	// Verify that for every leaf, no adjacent leaf across N/S/E/W differs in
	// zoom by more than 1 level, and the leaves partition their covered area
	// without overlap.
	for i, a := range leaves {
		for j, b := range leaves {
			if i == j {
				continue
			}
			if coordsOverlap(a.Coord, b.Coord) {
				t.Fatalf("overlapping quadtree leaves %+v and %+v", a.Coord, b.Coord)
			}
			if coordsTouchEdge(a.Coord, b.Coord) {
				diff := a.Coord.Z - b.Coord.Z
				if diff < -1 || diff > 1 {
					t.Fatalf("adjacent leaves %+v and %+v differ by %d zoom levels (> 1)", a.Coord, b.Coord, diff)
				}
			}
		}
	}
}

// coordsOverlap reports whether Web Mercator cells a and b overlap in interior area.
func coordsOverlap(a, b Coord) bool {
	z := max(a.Z, b.Z)
	ax0, ax1 := a.X<<(z-a.Z), (a.X+1)<<(z-a.Z)
	ay0, ay1 := a.Y<<(z-a.Z), (a.Y+1)<<(z-a.Z)
	bx0, bx1 := b.X<<(z-b.Z), (b.X+1)<<(z-b.Z)
	by0, by1 := b.Y<<(z-b.Z), (b.Y+1)<<(z-b.Z)
	return max(ax0, bx0) < min(ax1, bx1) && max(ay0, by0) < min(ay1, by1)
}

// coordsTouchEdge reports whether Web Mercator cells a and b share a positive-length
// N/S/E/W edge (including wrapping across x = 0 <-> x = 2^z).
func coordsTouchEdge(a, b Coord) bool {
	z := max(a.Z, b.Z)
	n := 1 << z
	ax0, ax1 := a.X<<(z-a.Z), (a.X+1)<<(z-a.Z)
	ay0, ay1 := a.Y<<(z-a.Z), (a.Y+1)<<(z-a.Z)
	bx0, bx1 := b.X<<(z-b.Z), (b.X+1)<<(z-b.Z)
	by0, by1 := b.Y<<(z-b.Z), (b.Y+1)<<(z-b.Z)

	yOverlap := max(ay0, by0) < min(ay1, by1)
	xOverlap := max(ax0, bx0) < min(ax1, bx1)
	if yOverlap {
		if ax1%n == bx0%n || bx1%n == ax0%n {
			return true
		}
	}
	if xOverlap {
		if ay1 == by0 || by1 == ay0 {
			return true
		}
	}
	return false
}

func lookDownCamera(eye nt3dmath.Vec3d, near, far float64) nt3d.Camera {
	// Camera looking straight down -Z (+X right, +Y north/up on screen, -Z forward).
	return nt3d.Camera{
		Projection: nt3d.Perspective,
		FOV:        45,
		Near:       near,
		Far:        far,
		Origin:     [3]float64{eye.X, eye.Y, eye.Z},
		Pose:       nt3dmath.Identity(),
	}
}

func solidImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func solidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, solidImage(w, h, c)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
