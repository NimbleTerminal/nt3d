// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"image/color"
	"math"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Every boundary edge between adjacent patches—across zoom jumps, the +-180
// degree date line, the +-85.0511 degree polar cap ring, and the pole vertices
// themselves—produces bit-identical float32 vertex positions and world
// transforms with zero T-junctions or cracks.
func TestWatertightSeamsAcrossZoomsDateLineAndPoles(t *testing.T) {
	// Place camera near the date line at high northern latitude so one view
	// exercises: (a) zoom transitions, (b) the +-180 deg date line, and
	// (c) the +85.0511 deg North Polar Cap boundary + North Pole vertex.
	focus := nt3dgeo.Geodetic{Lat: 78.0, Lon: 179.5}
	enu := nt3dgeo.ENU{Origin: focus}

	sc := nt3d.NewScene()
	g, err := New(sc, Options{
		Frame:    enu,
		Overview: solidImage(64, 32, color.NRGBA{R: 40, G: 80, B: 140, A: 255}),
		Atmosphere: AtmosphereOptions{
			Off: true, // Inspect surface mesh topology alone.
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	// Camera at 2,500 km up seeing the North Pole, the 85.0511 deg cap seam,
	// the +-180 deg date line, and multiple quadtree zoom levels at once.
	eye := enu.Point(nt3dgeo.Geodetic{Lat: 75.0, Lon: 180.0, Height: 2_500_000})
	target := enu.Point(nt3dgeo.Geodetic{Lat: 80.0, Lon: 180.0, Height: 0})
	cam := cameraLookingAt(eye, target, 200_000, 15_000_000)

	if err := g.Update(cam, 800, 600); err != nil {
		t.Fatalf("Update: %v", err)
	}
	frame, err := sc.Frame(cam, 800, 600)
	if err != nil {
		t.Fatalf("Scene.Frame: %v", err)
	}
	if len(frame.Draws) < 6 {
		t.Fatalf("expected multiple globe patch draws, got %d", len(frame.Draws))
	}

	// Build a full planet mesh (cull nothing) by also checking that a closed
	// full-globe triangulation has zero unmatched boundary edges!
	fullLeaves := buildClosedTestQuadtree()
	assertClosedManifoldGlobe(t, enu, fullLeaves)

	// Also check that every drawn patch in frame shares the exact same d.World
	// matrix so shared float32 local vertices transform to bit-identical clip
	// coordinates.
	refWorld := frame.Draws[0].World
	for i, d := range frame.Draws {
		if d.Hidden {
			continue
		}
		if d.World != refWorld {
			t.Fatalf("draw %d (%s) World %v != draw 0 World %v", i, d.Name, d.World, refWorld)
		}
	}
}

// EllipsoidDrop reports how far the WGS84 ellipsoid falls below a local ENU
// tangent plane with horizontal distance, and FadeStart/FadeEnd smoothly fades
// the globe to zero opacity and hides all globe draws below FadeEnd.
func TestGlobeFadeAndEllipsoidDeparture(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}

	// Check departure d^2 / (2R) at 0 m, 1 km, 5 km, and 14 km.
	if d0 := EllipsoidDrop(enu, 0, 0); math.Abs(d0) > 1e-6 {
		t.Fatalf("EllipsoidDrop(0, 0) = %g, want 0", d0)
	}
	drop1km := EllipsoidDrop(enu, 1_000, 0)
	if drop1km > -0.07 || drop1km < -0.09 {
		t.Fatalf("EllipsoidDrop(1 km) = %.4f m, want ~ -0.0785 m", drop1km)
	}
	drop5km := EllipsoidDrop(enu, 0, 5_000)
	if drop5km > -1.85 || drop5km < -2.10 {
		t.Fatalf("EllipsoidDrop(5 km) = %.4f m, want ~ -1.96 m", drop5km)
	}
	drop14km := EllipsoidDrop(enu, 14_000, 0)
	if drop14km > -14.5 || drop14km < -16.5 {
		t.Fatalf("EllipsoidDrop(14 km) = %.4f m, want ~ -15.4 m", drop14km)
	}

	sc := nt3d.NewScene()
	g, err := New(sc, Options{
		Frame:     enu,
		Overview:  solidImage(64, 32, color.NRGBA{R: 40, G: 80, B: 140, A: 255}),
		FadeStart: 2_500,
		FadeEnd:   800,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	// Above FadeStart (3,000 m): full opacity (1.0), opaque draws.
	if err := g.Update(lookDownCamera(nt3dmath.Vec3d{Z: 3_000}, 200, 300_000), 640, 480); err != nil {
		t.Fatalf("Update 3000m: %v", err)
	}
	if op := g.Stats().Opacity; math.Abs(op-1.0) > 1e-6 {
		t.Fatalf("opacity at 3000 m = %g, want 1", op)
	}

	// Mid-fade (1,650 m): partial opacity in (0.2, 0.8), transparent draws.
	camMid := lookDownCamera(nt3dmath.Vec3d{Z: 1_650}, 100, 250_000)
	if err := g.Update(camMid, 640, 480); err != nil {
		t.Fatalf("Update 1650m: %v", err)
	}
	if op := g.Stats().Opacity; !(op > 0.2 && op < 0.8) {
		t.Fatalf("opacity at 1650 m = %g, want in (0.2, 0.8)", op)
	}
	midFrame, err := sc.Frame(camMid, 640, 480)
	if err != nil {
		t.Fatalf("Frame 1650m: %v", err)
	}
	for _, d := range midFrame.Draws {
		if d.Hidden {
			continue
		}
		if d.Geometry.Material == nil || d.Geometry.Material.Alpha != nt3d.AlphaTransparent {
			t.Fatalf("expected fading draw %s to use AlphaTransparent, got %+v", d.Name, d.Geometry.Material)
		}
	}

	// Below FadeEnd (400 m): opacity 0, 0 visible globe draws.
	camLow := lookDownCamera(nt3dmath.Vec3d{Z: 400}, 10, 50_000)
	if err := g.Update(camLow, 640, 480); err != nil {
		t.Fatalf("Update 400m: %v", err)
	}
	if g.Stats().Opacity != 0 || g.Stats().PatchesDrawn != 0 {
		t.Fatalf("at 400 m: stats = %+v, want Opacity=0 and PatchesDrawn=0", g.Stats())
	}
	lowFrame, err := sc.Frame(camLow, 640, 480)
	if err != nil {
		t.Fatalf("Frame 400m: %v", err)
	}
	for _, d := range lowFrame.Draws {
		if !d.Hidden {
			t.Fatalf("expected all globe draws hidden below FadeEnd, found visible draw %s", d.Name)
		}
	}

	// Rising back above FadeStart (4,000 m): globe reappears at opacity 1.
	if err := g.Update(lookDownCamera(nt3dmath.Vec3d{Z: 4_000}, 300, 400_000), 640, 480); err != nil {
		t.Fatalf("Update 4000m: %v", err)
	}
	if g.Stats().Opacity != 1 || g.Stats().PatchesDrawn == 0 {
		t.Fatalf("after rising to 4000 m: stats = %+v, want Opacity=1 and PatchesDrawn>0", g.Stats())
	}
}

// buildClosedTestQuadtree builds a complete, balanced planet quadtree covering
// the entire Mercator band at z=2 with one z=3 split sitting right on the
// +-180 deg date line and +85.0511 deg polar cap border (`(z=2, x=3, y=0)`
// split into four z=3 children!), testing all three seam types simultaneously!
func buildClosedTestQuadtree() []quadLeaf {
	var raw []Coord
	for y := range 4 {
		for x := range 4 {
			if x == 3 && y == 0 {
				for dy := range 2 {
					for dx := range 2 {
						raw = append(raw, Coord{Z: 3, X: x*2 + dx, Y: y*2 + dy})
					}
				}
				continue
			}
			raw = append(raw, Coord{Z: 2, X: x, Y: y})
		}
	}
	return annotateNeighborMasks(raw)
}

// assertClosedManifoldGlobe verifies that all Mercator patches plus the North
// and South Polar Caps form a closed watertight 2-manifold in float32 vertex
// space: every directed triangle edge (A -> B) has an exact opposite directed
// edge (B -> A) with bit-identical float32 Vec3 endpoints!
func assertClosedManifoldGlobe(t *testing.T, enu nt3dgeo.ENU, leaves []quadLeaf) {
	t.Helper()
	type edgeKey struct {
		ax, ay, az uint32
		bx, by, bz uint32
	}
	vecBits := func(v nt3dmath.Vec3) (uint32, uint32, uint32) {
		// Normalize -0.0 to +0.0 so bit keys match IEEE equality.
		norm := func(f float32) uint32 {
			if f == 0 {
				return 0
			}
			return math.Float32bits(f)
		}
		return norm(v.X), norm(v.Y), norm(v.Z)
	}
	edges := make(map[edgeKey]int)
	addMesh := func(g nt3d.Geometry) {
		for i := 0; i+2 < len(g.Indices); i += 3 {
			v0 := g.Vertices[g.Indices[i]].Position
			v1 := g.Vertices[g.Indices[i+1]].Position
			v2 := g.Vertices[g.Indices[i+2]].Position
			// Skip zero-area degenerate triangles if any.
			if v0 == v1 || v1 == v2 || v2 == v0 {
				continue
			}
			tris := [3][2]nt3dmath.Vec3{{v0, v1}, {v1, v2}, {v2, v0}}
			for _, e := range tris {
				ax, ay, az := vecBits(e[0])
				bx, by, bz := vecBits(e[1])
				fwd := edgeKey{ax, ay, az, bx, by, bz}
				rev := edgeKey{bx, by, bz, ax, ay, az}
				if edges[rev] > 0 {
					edges[rev]--
					if edges[rev] == 0 {
						delete(edges, rev)
					}
				} else {
					edges[fwd]++
				}
			}
		}
	}

	for _, leaf := range leaves {
		addMesh(buildMercatorPatchGeometry(enu, leaf.Coord, leaf.CoarseMask, true))
	}
	addMesh(buildPolarCapGeometry(enu, true, leaves))
	addMesh(buildPolarCapGeometry(enu, false, leaves))

	if len(edges) != 0 {
		t.Fatalf("globe surface mesh is not watertight: %d unmatched directed float32 boundary edges remain", len(edges))
	}
}

func cameraLookingAt(eye, target nt3dmath.Vec3d, near, far float64) nt3d.Camera {
	fwd := target.Sub(eye).Normalize()
	worldUp := nt3dmath.Vec3d{Z: 1}
	if math.Abs(fwd.Dot(worldUp)) > 0.99 {
		worldUp = nt3dmath.Vec3d{Y: 1}
	}
	right := fwd.Cross(worldUp).Normalize()
	up := right.Cross(fwd).Normalize()
	// Pose columns: +X=right, +Y=up, +Z=-forward.
	pose := nt3dmath.Mat4{
		float32(right.X), float32(right.Y), float32(right.Z), 0,
		float32(up.X), float32(up.Y), float32(up.Z), 0,
		float32(-fwd.X), float32(-fwd.Y), float32(-fwd.Z), 0,
		0, 0, 0, 1,
	}
	return nt3d.Camera{
		Projection: nt3d.Perspective,
		FOV:        45,
		Near:       near,
		Far:        far,
		Origin:     [3]float64{eye.X, eye.Y, eye.Z},
		Pose:       pose,
	}
}

// buildMercatorPatchGeometry builds a single Mercator patch Geometry (used
// directly by manifold topology tests and patch cache initialization).
func buildMercatorPatchGeometry(enu nt3dgeo.ENU, c Coord, coarseMask uint8, overviewUV bool) nt3d.Geometry {
	verts, bounds := buildMercatorPatchVertices(enu, c, 0)
	uv := canonicalMercatorUV
	if overviewUV {
		uv = buildMercatorOverviewUV(c, overviewMapping{uOffset: 0, uScale: 1})
	}
	return nt3d.Geometry{
		Vertices: verts,
		UV:       uv,
		Indices:  stitchedIndexTables[coarseMask&0x0F],
		Bounds:   bounds,
	}
}

// buildPolarCapGeometry is a cap whose overview picture is not shifted.
func buildPolarCapGeometry(enu nt3dgeo.ENU, north bool, leaves []quadLeaf) nt3d.Geometry {
	return buildPolarCapGeometryMapped(enu, north, leaves, overviewMapping{uOffset: 0, uScale: 1}, 0)
}
