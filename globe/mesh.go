// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"image/color"
	"math"
	"sort"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	minQuadtreeZoom     = 2  // 4x4 Mercator root grid (90 deg wide; no triangle spans > 90 deg).
	maxQuadtreeZoom     = 18 // Sub-meter patch cells down to street hand-off.
	minCurvatureMaxZoom = 12 // Floor for geometric curvature refinement even with overview-only data.

	patchGrid    = 16 // Even number of cells per patch side (8x8 macro-blocks of 2x2 cells).
	patchSide    = patchGrid + 1
	patchVerts   = patchSide * patchSide
	polarRings   = 6
	atmoSegments = 128

	// Canonical integer coordinate domain so shared edge vertices across zoom
	// levels, the +-180 degree date line, and the +-MaxMercatorLat polar rings
	// evaluate identical (lat, lon) inputs and produce bit-identical float32
	// positions and normals.
	canonicalMaxZoom = 22
	canonicalDomain  = patchGrid << canonicalMaxZoom
)

// Neighbor coarse-edge bitmask flags on a quadLeaf.
const (
	coarseNorth uint8 = 1 << iota
	coarseEast
	coarseSouth
	coarseWest
)

type quadLeaf struct {
	Coord      Coord
	CoarseMask uint8
	DistM      float64
}

// EllipsoidDrop returns the vertical Z coordinate (in meters, <= 0 on the
// ellipsoid near the origin) of the WGS84 ellipsoid surface in frame at the
// horizontal offset (eastMeters, northMeters). At (0, 0) it is 0; 1 km out it
// is about -0.0785 m, 5 km out about -1.96 m, and 14 km out about -15.4 m.
func EllipsoidDrop(frame nt3dgeo.ENU, eastMeters, northMeters float64) float64 {
	if eastMeters == 0 && northMeters == 0 {
		return 0
	}
	// Walk one Bowring geodetic step from the tangent point (east, north, 0)
	// down onto Height = 0 directly beneath in the local frame: project onto
	// the ellipsoid and transform back to ENU. Because ellipsoid normal tilts
	// slightly with distance d (~d/R), refine horizontal (X, Y) once so the
	// returned Z is the exact ellipsoid surface height at (X=east, Y=north).
	z := 0.0
	for range 3 {
		g, err := frame.Geodetic(nt3dmath.Vec3d{X: eastMeters, Y: northMeters, Z: z})
		if err != nil {
			break
		}
		g.Height = 0
		p := frame.Point(g)
		z += p.Z - z
		// Adjust slightly along local vertical using surface slope (-X/R, -Y/R).
		dx := eastMeters - p.X
		dy := northMeters - p.Y
		z -= (dx*eastMeters + dy*northMeters) / nt3dgeo.SemiMajorAxis
		if math.Abs(dx) < 1e-6 && math.Abs(dy) < 1e-6 {
			return p.Z
		}
	}
	g, err := frame.Geodetic(nt3dmath.Vec3d{X: eastMeters, Y: northMeters, Z: z})
	if err != nil {
		d2 := eastMeters*eastMeters + northMeters*northMeters
		return -d2 / (2 * nt3dgeo.SemiMajorAxis)
	}
	g.Height = 0
	return frame.Point(g).Z
}

// stitchedIndexTables holds the 16 precomputed triangle index buffers for a
// patchGrid x patchGrid patch under each 4-bit coarse-neighbor mask.
var stitchedIndexTables = func() [16][]uint32 {
	var tables [16][]uint32
	idx := func(i, j int) uint32 {
		return uint32(j*patchSide + i)
	}
	const blocks = patchGrid / 2
	for mask := range 16 {
		m := uint8(mask)
		out := make([]uint32, 0, patchGrid*patchGrid*6)
		for by := range blocks {
			j0, j1, j2 := by*2, by*2+1, by*2+2
			for bx := range blocks {
				i0, i1, i2 := bx*2, bx*2+1, bx*2+2
				center := idx(i1, j1)

				// West edge (i = i0): (i0, j0) -> (i0, j2)
				if bx == 0 && (m&coarseWest) != 0 {
					out = append(out, center, idx(i0, j0), idx(i0, j2))
				} else {
					out = append(out,
						center, idx(i0, j0), idx(i0, j1),
						center, idx(i0, j1), idx(i0, j2),
					)
				}

				// South edge (j = j2): (i0, j2) -> (i2, j2)
				if by == blocks-1 && (m&coarseSouth) != 0 {
					out = append(out, center, idx(i0, j2), idx(i2, j2))
				} else {
					out = append(out,
						center, idx(i0, j2), idx(i1, j2),
						center, idx(i1, j2), idx(i2, j2),
					)
				}

				// East edge (i = i2): (i2, j2) -> (i2, j0)
				if bx == blocks-1 && (m&coarseEast) != 0 {
					out = append(out, center, idx(i2, j2), idx(i2, j0))
				} else {
					out = append(out,
						center, idx(i2, j2), idx(i2, j1),
						center, idx(i2, j1), idx(i2, j0),
					)
				}

				// North edge (j = j0): (i2, j0) -> (i0, j0)
				if by == 0 && (m&coarseNorth) != 0 {
					out = append(out, center, idx(i2, j0), idx(i0, j0))
				} else {
					out = append(out,
						center, idx(i2, j0), idx(i1, j0),
						center, idx(i1, j0), idx(i0, j0),
					)
				}
			}
		}
		tables[mask] = out
	}
	return tables
}()

// canonicalMercatorUV is the shared [0, 1]^2 UV table for patches bound to a
// Web Mercator surface tile.
var canonicalMercatorUV = func() []nt3d.UV {
	uv := make([]nt3d.UV, patchVerts)
	const inv = 1.0 / float32(patchGrid)
	for j := range patchSide {
		v := float32(j) * inv
		for i := range patchSide {
			uv[j*patchSide+i] = nt3d.UV{U: float32(i) * inv, V: v}
		}
	}
	return uv
}()

func canonicalGeodetic(gx, gy int) nt3dgeo.Geodetic {
	var lon float64
	if gx <= 0 || gx >= canonicalDomain {
		// Normalize both -180 and +180 to +180 so Geodetic.ECEF receives
		// identical floating-point arguments across the antimeridian.
		lon = 180.0
	} else if gx*2 == canonicalDomain {
		lon = 0.0
	} else {
		lon = -180.0 + 360.0*(float64(gx)/float64(canonicalDomain))
	}

	var lat float64
	switch {
	case gy <= 0:
		lat = MaxMercatorLat
	case gy >= canonicalDomain:
		lat = -MaxMercatorLat
	case gy*2 == canonicalDomain:
		lat = 0.0
	default:
		lat = MercatorYToLat(float64(gy) / float64(canonicalDomain))
	}
	return nt3dgeo.Geodetic{Lat: lat, Lon: lon, Height: 0}
}

func geodeticVertex(enu nt3dgeo.ENU, origin [3]float64, fromECEF nt3dmath.Mat4d, g nt3dgeo.Geodetic, radialBiasM float64) nt3d.Vertex {
	g.Height = radialBiasM
	ecef := g.ECEF()
	p := fromECEF.Point(ecef)

	// Outward WGS84 surface normal in ECEF: gradient of (x^2+y^2)/a^2 + z^2/b^2 = 1.
	const invA2 = 1.0 / (nt3dgeo.SemiMajorAxis * nt3dgeo.SemiMajorAxis)
	const invB2 = 1.0 / (nt3dgeo.SemiMinorAxis * nt3dgeo.SemiMinorAxis)
	nECEF := nt3dmath.Vec3d{
		X: ecef.X * invA2,
		Y: ecef.Y * invA2,
		Z: ecef.Z * invB2,
	}.Normalize()
	nENU := fromECEF.Direction(nECEF).Normalize()

	return nt3d.Vertex{
		Position: nt3dmath.Vec3{
			X: float32(p.X - origin[0]),
			Y: float32(p.Y - origin[1]),
			Z: float32(p.Z - origin[2]),
		},
		Normal: nt3dmath.Vec3{
			X: float32(nENU.X),
			Y: float32(nENU.Y),
			Z: float32(nENU.Z),
		},
		Color: color.RGBA{R: 255, G: 255, B: 255, A: 255},
	}
}

func buildMercatorPatchVertices(enu nt3dgeo.ENU, origin [3]float64, c Coord, radialBiasM float64) ([]nt3d.Vertex, nt3dmath.AABB) {
	fromECEF := enu.FromECEF()
	shift := canonicalMaxZoom - c.Z
	verts := make([]nt3d.Vertex, patchVerts)
	var bounds nt3dmath.AABB
	for j := range patchSide {
		gy := (c.Y*patchGrid + j) << shift
		for i := range patchSide {
			gx := (c.X*patchGrid + i) << shift
			v := geodeticVertex(enu, origin, fromECEF, canonicalGeodetic(gx, gy), radialBiasM)
			verts[j*patchSide+i] = v
			bounds.Include(v.Position)
		}
	}
	return verts, bounds
}

func buildMercatorOverviewUV(c Coord, ovMap overviewMapping) []nt3d.UV {
	shift := canonicalMaxZoom - c.Z
	uv := make([]nt3d.UV, patchVerts)
	inv := 1.0 / float64(canonicalDomain)
	for j := range patchSide {
		gy := (c.Y*patchGrid + j) << shift
		var lat float64
		switch {
		case gy <= 0:
			lat = MaxMercatorLat
		case gy >= canonicalDomain:
			lat = -MaxMercatorLat
		case gy*2 == canonicalDomain:
			lat = 0
		default:
			lat = MercatorYToLat(float64(gy) * inv)
		}
		vEq := float32((90.0 - lat) / 180.0)
		for i := range patchSide {
			gx := (c.X*patchGrid + i) << shift
			uEq := float64(gx) * inv
			uv[j*patchSide+i] = nt3d.UV{U: ovMap.mapU(uEq), V: vEq}
		}
	}
	return uv
}

// buildMercatorPatchGeometry builds a single Mercator patch Geometry (used
// directly by manifold topology tests and patch cache initialization).
func buildMercatorPatchGeometry(enu nt3dgeo.ENU, origin [3]float64, c Coord, coarseMask uint8, overviewUV bool) nt3d.Geometry {
	verts, bounds := buildMercatorPatchVertices(enu, origin, c, 0)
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

// buildPolarCapGeometry builds the North (north=true) or South (north=false)
// polar cap mesh covering [+-MaxMercatorLat, +-90 deg], matching the exact
// canonical boundary subdivisions of the active top/bottom row of Mercator
// leaves so the seam along +-MaxMercatorLat is bit-for-bit watertight.
func buildPolarCapGeometry(enu nt3dgeo.ENU, origin [3]float64, north bool, leaves []quadLeaf) nt3d.Geometry {
	return buildPolarCapGeometryMapped(enu, origin, north, leaves, overviewMapping{uOffset: 0, uScale: 1}, 0)
}

func buildPolarCapGeometryMapped(enu nt3dgeo.ENU, origin [3]float64, north bool, leaves []quadLeaf, ovMap overviewMapping, radialBiasM float64) nt3d.Geometry {
	// Collect canonical gx steps along the +-MaxMercatorLat ring from leaves touching it.
	var borderLeaves []Coord
	for _, lf := range leaves {
		if north && lf.Coord.Y == 0 {
			borderLeaves = append(borderLeaves, lf.Coord)
		} else if !north && lf.Coord.Y == (1<<lf.Coord.Z)-1 {
			borderLeaves = append(borderLeaves, lf.Coord)
		}
	}

	var gxRing []int
	if len(borderLeaves) == 0 {
		// Fallback to z=2 (64 segments around the cap) when all Mercator leaves
		// were frustum-culled in a tight polar zoom.
		step := canonicalDomain / (4 * patchGrid)
		gxRing = make([]int, 4*patchGrid+1)
		for k := range gxRing {
			gxRing[k] = k * step
		}
	} else {
		sort.Slice(borderLeaves, func(i, j int) bool {
			li := borderLeaves[i].X << (canonicalMaxZoom - borderLeaves[i].Z)
			lj := borderLeaves[j].X << (canonicalMaxZoom - borderLeaves[j].Z)
			return li < lj
		})
		gxSet := make([]int, 0, len(borderLeaves)*patchGrid+1)
		for _, c := range borderLeaves {
			shift := canonicalMaxZoom - c.Z
			for i := range patchSide {
				gx := (c.X*patchGrid + i) << shift
				if len(gxSet) == 0 || gx > gxSet[len(gxSet)-1] {
					gxSet = append(gxSet, gx)
				}
			}
		}
		gxRing = gxSet
	}
	if len(gxRing) < 4 {
		step := canonicalDomain / (4 * patchGrid)
		gxRing = make([]int, 4*patchGrid+1)
		for k := range gxRing {
			gxRing[k] = k * step
		}
	}

	m := len(gxRing) - 1 // Number of azimuthal segments around the cap.
	fromECEF := enu.FromECEF()
	invDomain := 1.0 / float64(canonicalDomain)

	// Rings r = 0 .. polarRings-1 are full rings of m+1 vertices;
	// the innermost ring to the pole is a fan of m split-UV pole vertices that
	// all share one bit-identical pole Position and Normal.
	quadRings := polarRings - 1
	totalVerts := (quadRings+1)*(m+1) + m
	verts := make([]nt3d.Vertex, 0, totalVerts)
	uvs := make([]nt3d.UV, 0, totalVerts)
	var bounds nt3dmath.AABB

	borderGY := 0
	poleLat := 90.0
	if !north {
		borderGY = canonicalDomain
		poleLat = -90.0
	}

	for r := 0; r <= quadRings; r++ {
		t := float64(r) / float64(polarRings)
		var lat float64
		if r == 0 {
			if north {
				lat = MaxMercatorLat
			} else {
				lat = -MaxMercatorLat
			}
		} else {
			baseLat := MaxMercatorLat + t*(90.0-MaxMercatorLat)
			if north {
				lat = baseLat
			} else {
				lat = -baseLat
			}
		}
		vEq := float32((90.0 - lat) / 180.0)

		for k := 0; k <= m; k++ {
			gx := gxRing[k]
			var g nt3dgeo.Geodetic
			if r == 0 {
				g = canonicalGeodetic(gx, borderGY)
			} else {
				g = canonicalGeodetic(gx, canonicalDomain/2)
				g.Lat = lat
			}
			v := geodeticVertex(enu, origin, fromECEF, g, radialBiasM)
			verts = append(verts, v)
			bounds.Include(v.Position)
			uvs = append(uvs, nt3d.UV{U: ovMap.mapU(float64(gx) * invDomain), V: vEq})
		}
	}

	// Single shared pole vertex position & normal for bit-identical convergence.
	poleBase := geodeticVertex(enu, origin, fromECEF, nt3dgeo.Geodetic{Lat: poleLat, Lon: 0}, radialBiasM)
	bounds.Include(poleBase.Position)
	poleVEq := float32(0.0)
	if !north {
		poleVEq = 1.0
	}
	poleStart := uint32(len(verts))
	for k := range m {
		uMid := 0.5 * float64(gxRing[k]+gxRing[k+1]) * invDomain
		verts = append(verts, poleBase)
		uvs = append(uvs, nt3d.UV{U: ovMap.mapU(uMid), V: poleVEq})
	}

	indices := make([]uint32, 0, quadRings*m*6+m*3)
	stride := uint32(m + 1)
	for r := range quadRings {
		row0 := uint32(r) * stride
		row1 := uint32(r+1) * stride
		for k := range m {
			uk := uint32(k)
			a0, b0 := row0+uk, row0+uk+1
			a1, b1 := row1+uk, row1+uk+1
			if north {
				// Outer ring edge (a0 -> b0) goes West -> East (+E), r0 -> r1 goes North (+N), (+E)x(+N) = +Up.
				indices = append(indices, a0, b0, b1, a0, b1, a1)
			} else {
				// Outer ring edge (b0 -> a0) goes East -> West (-E), r0 -> r1 goes South (-N), (-E)x(-N) = +Up.
				indices = append(indices, b0, a0, a1, b0, a1, b1)
			}
		}
	}

	lastRing := uint32(quadRings) * stride
	for k := range m {
		uk := uint32(k)
		a := lastRing + uk
		b := lastRing + uk + 1
		p := poleStart + uk
		if north {
			indices = append(indices, a, b, p)
		} else {
			indices = append(indices, b, a, p)
		}
	}

	return nt3d.Geometry{
		Vertices: verts,
		UV:       uvs,
		Indices:  indices,
		Bounds:   bounds,
	}
}

// selectQuadtree chooses a balanced Web Mercator quadtree for the current camera
// and viewport, enforcing <= 1 zoom difference across every shared edge. It
// returns both the visible in-frustum leaves and all top/bottom border leaves of
// the balanced tree so polar caps always stitch cleanly around the full circle.
func selectQuadtree(enu nt3dgeo.ENU, cam nt3d.Camera, width, height, maxRasterZoom int, maxSSE float64) []quadLeaf {
	visible, _ := selectQuadtreeWithBorder(enu, cam, width, height, maxRasterZoom, maxSSE)
	return visible
}

func selectQuadtreeWithBorder(enu nt3dgeo.ENU, cam nt3d.Camera, width, height, maxRasterZoom int, maxSSE float64) (visible []quadLeaf, allBorder []quadLeaf) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if maxSSE <= 0 {
		maxSSE = 1.5
	}
	maxGeoZoom := max(maxRasterZoom, minCurvatureMaxZoom)
	if maxGeoZoom > maxQuadtreeZoom {
		maxGeoZoom = maxQuadtreeZoom
	}

	eyeENU := cameraWorldEye(cam)
	toECEF := enu.ToECEF()
	fromECEF := enu.FromECEF()
	eyeECEF := toECEF.Point(eyeENU)
	eyeGeo, _ := nt3dgeo.FromECEF(eyeECEF)
	altM := max(0.0, eyeGeo.Height)

	fovDeg := cam.FOV
	if !(fovDeg > 0 && fovDeg < 180) {
		fovDeg = 45.0
	}
	pxPerRad := float64(height) / (2.0 * math.Tan(fovDeg*math.Pi/360.0))

	// Camera-relative clip matrix for exact view-frustum culling via nt3dmath.Mat4.Outside.
	relCam := cam
	relCam.Origin = [3]float64{}
	clip := relCam.Matrix(float32(width) / float32(height))

	// Horizon culling: from eyeECEF outside the ellipsoid, a point P on the
	// unit-rescaled sphere (X/a, Y/a, Z/b) is visible only if dot(P_s, E_s) >= 1.
	const invA = 1.0 / nt3dgeo.SemiMajorAxis
	const invB = 1.0 / nt3dgeo.SemiMinorAxis
	es := nt3dmath.Vec3d{X: eyeECEF.X * invA, Y: eyeECEF.Y * invA, Z: eyeECEF.Z * invB}
	esLen2 := es.Dot(es)

	// Start from the 4x4 root cells at z = 2 so the globe always has a closed
	// balanced topology and refine cells inside the camera frustum & horizon.
	leavesMap := make(map[Coord]struct{}, 128)
	var visit func(c Coord)
	visit = func(c Coord) {
		dist, inView := patchDistanceAndVisible(c, fromECEF, cam.Origin, &clip, eyeECEF, es, esLen2)
		if !inView && c.Z > minQuadtreeZoom {
			leavesMap[c] = struct{}{}
			return
		}
		if c.Z < maxGeoZoom && inView && wantsSplit(c, dist, altM, pxPerRad, maxRasterZoom, maxSSE) {
			for dy := range 2 {
				for dx := range 2 {
					visit(Coord{Z: c.Z + 1, X: c.X*2 + dx, Y: c.Y*2 + dy})
				}
			}
			return
		}
		leavesMap[c] = struct{}{}
	}

	for y := range 1 << minQuadtreeZoom {
		for x := range 1 << minQuadtreeZoom {
			visit(Coord{Z: minQuadtreeZoom, X: x, Y: y})
		}
	}

	// Enforce 1-level restricted quadtree balance across all N/E/S/W edges
	// (including wrapping X across 0 <-> 2^Z - 1).
	balanceQuadtree(leavesMap)

	allCoords := make([]Coord, 0, len(leavesMap))
	for c := range leavesMap {
		allCoords = append(allCoords, c)
	}
	sort.Slice(allCoords, func(i, j int) bool {
		if allCoords[i].Z != allCoords[j].Z {
			return allCoords[i].Z < allCoords[j].Z
		}
		if allCoords[i].Y != allCoords[j].Y {
			return allCoords[i].Y < allCoords[j].Y
		}
		return allCoords[i].X < allCoords[j].X
	})

	allAnnotated := annotateNeighborMasks(allCoords)
	visible = make([]quadLeaf, 0, len(allAnnotated))
	allBorder = make([]quadLeaf, 0, 16)
	for _, lf := range allAnnotated {
		if lf.Coord.Y == 0 || lf.Coord.Y == (1<<lf.Coord.Z)-1 {
			allBorder = append(allBorder, lf)
		}
		dist, inView := patchDistanceAndVisible(lf.Coord, fromECEF, cam.Origin, &clip, eyeECEF, es, esLen2)
		if !inView {
			continue
		}
		lf.DistM = dist
		visible = append(visible, lf)
	}
	return visible, allBorder
}

func patchDistanceAndVisible(
	c Coord,
	fromECEF nt3dmath.Mat4d,
	camOrigin [3]float64,
	clip *nt3dmath.Mat4,
	eyeECEF, es nt3dmath.Vec3d,
	esLen2 float64,
) (dist float64, visible bool) {
	west, east := c.LonBounds()
	south, north := c.LatBounds()
	midLon := 0.5 * (west + east)
	midLat := 0.5 * (south + north)

	const invA = 1.0 / nt3dgeo.SemiMajorAxis
	const invB = 1.0 / nt3dgeo.SemiMinorAxis

	// Sample 9 points (4 corners, 4 edge midpoints, center) on the curved patch
	// and pad the camera-relative AABB by the maximum arc sagitta between sample
	// chords (matching nt3dgeo.Region.Box) so curved bulges never false-cull.
	lats := [3]float64{south, midLat, north}
	lons := [3]float64{west, midLon, east}
	minDist := math.Inf(1)
	maxDot := -math.Inf(1)
	loX, loY, loZ := math.Inf(1), math.Inf(1), math.Inf(1)
	hiX, hiY, hiZ := -math.Inf(1), -math.Inf(1), -math.Inf(1)

	for _, lat := range lats {
		for _, lon := range lons {
			pECEF := (nt3dgeo.Geodetic{Lat: lat, Lon: lon}).ECEF()
			d := pECEF.Dist(eyeECEF)
			if d < minDist {
				minDist = d
			}
			ps := nt3dmath.Vec3d{X: pECEF.X * invA, Y: pECEF.Y * invA, Z: pECEF.Z * invB}
			if dot := ps.Dot(es); dot > maxDot {
				maxDot = dot
			}
			pENU := fromECEF.Point(pECEF)
			rx := pENU.X - camOrigin[0]
			ry := pENU.Y - camOrigin[1]
			rz := pENU.Z - camOrigin[2]
			loX, hiX = min(loX, rx), max(hiX, rx)
			loY, hiY = min(loY, ry), max(hiY, ry)
			loZ, hiZ = min(loZ, rz), max(hiZ, rz)
		}
	}

	const maxMeridianRadius = nt3dgeo.SemiMajorAxis * nt3dgeo.SemiMajorAxis / nt3dgeo.SemiMinorAxis
	sagitta := func(spanDeg float64) float64 {
		// 2 spans across the 3x3 sample grid -> half-span angle is (spanDeg/2)/2 = spanDeg/4.
		s := math.Sin(spanDeg * (math.Pi / 180.0) / 8.0)
		return maxMeridianRadius * 2.0 * s * s
	}
	pad := sagitta(north-south) + sagitta(east-west) + 4.0
	lower := nt3dmath.Vec3{X: float32(loX - pad), Y: float32(loY - pad), Z: float32(loZ - pad)}
	upper := nt3dmath.Vec3{X: float32(hiX + pad), Y: float32(hiY + pad), Z: float32(hiZ + pad)}
	if clip.Outside(lower, upper, 0.04, 0.04) {
		return max(1.0, minDist-pad), false
	}

	halfWidthM := (east - west) * (math.Pi / 180.0) * nt3dgeo.SemiMajorAxis * 0.75
	minDist = max(1.0, minDist-pad-halfWidthM*0.15)
	if esLen2 <= 1.0002 {
		return minDist, minDist < 150_000
	}
	angSlack := (halfWidthM * invA) * math.Sqrt(esLen2) * 1.6
	return minDist, maxDot+angSlack >= 0.98
}

func wantsSplit(c Coord, distM, altM, pxPerRad float64, maxRasterZoom int, maxSSE float64) bool {
	south, north := c.LatBounds()
	// Use minimum abs(lat) in the band (closest to equator -> widest meters!).
	minAbsLat := min(math.Abs(south), math.Abs(north))
	if south < 0 && north > 0 {
		minAbsLat = 0
	}
	cosLat := max(0.08, math.Cos(minAbsLat*math.Pi/180.0))
	patchWidthM := (2.0 * math.Pi * nt3dgeo.SemiMajorAxis * cosLat) / math.Ldexp(1, c.Z)

	d := max(10.0, distM)
	// 1. Raster texel screen size (256 texels across patchWidthM).
	if c.Z < maxRasterZoom {
		texelM := patchWidthM / 256.0
		texelPx := (texelM / d) * pxPerRad
		if texelPx > maxSSE {
			return true
		}
	}

	// 2. Geometric ellipsoid chord sagitta s = (cellW)^2 / (8 R), keeping
	// silhouette and ground under the camera smooth (< 0.45 px sagitta).
	cellW := patchWidthM / float64(patchGrid)
	sagittaM := (cellW * cellW) / (8.0 * nt3dgeo.SemiMajorAxis)
	sagittaPx := (sagittaM / d) * pxPerRad
	if sagittaPx > 0.45 {
		return true
	}
	// Ensure patches directly beneath the camera refine smoothly with altitude.
	if altM < patchWidthM*0.65 && distM < patchWidthM*1.2 && c.Z < minCurvatureMaxZoom {
		return true
	}
	return false
}

// balanceQuadtree splits any leaf in leavesMap that borders a descendant deeper
// than z+1 across its N, E, S, or W edge (wrapping X around 2^z).
func balanceQuadtree(leavesMap map[Coord]struct{}) {
	findCoveringLeaf := func(z, x, y int) (Coord, bool) {
		n := 1 << z
		if y < 0 || y >= n {
			return Coord{}, false
		}
		x = ((x % n) + n) % n
		for cz := z; cz >= minQuadtreeZoom; cz-- {
			shift := z - cz
			cand := Coord{Z: cz, X: x >> shift, Y: y >> shift}
			if _, ok := leavesMap[cand]; ok {
				return cand, true
			}
		}
		return Coord{}, false
	}

	// Process leaves from finest zoom downward using a queue so cascading splits
	// finish in O(len(leaves)) operations.
	var maxZ int
	for c := range leavesMap {
		if c.Z > maxZ {
			maxZ = c.Z
		}
	}
	buckets := make([][]Coord, maxZ+1)
	for c := range leavesMap {
		buckets[c.Z] = append(buckets[c.Z], c)
	}

	dirs := [4][2]int{{0, -1}, {1, 0}, {0, 1}, {-1, 0}}
	for z := maxZ; z > minQuadtreeZoom+1; z-- {
		for idx := 0; idx < len(buckets[z]); idx++ {
			c := buckets[z][idx]
			if _, stillLeaf := leavesMap[c]; !stillLeaf {
				continue
			}
			for _, d := range dirs {
				nb, ok := findCoveringLeaf(c.Z, c.X+d[0], c.Y+d[1])
				for ok && c.Z-nb.Z > 1 {
					delete(leavesMap, nb)
					for dy := range 2 {
						for dx := range 2 {
							child := Coord{Z: nb.Z + 1, X: nb.X*2 + dx, Y: nb.Y*2 + dy}
							leavesMap[child] = struct{}{}
							buckets[child.Z] = append(buckets[child.Z], child)
						}
					}
					nb, ok = findCoveringLeaf(c.Z, c.X+d[0], c.Y+d[1])
				}
			}
		}
	}
}

func annotateNeighborMasks(coords []Coord) []quadLeaf {
	set := make(map[Coord]struct{}, len(coords))
	for _, c := range coords {
		set[c] = struct{}{}
	}
	isCoarser := func(c Coord, dx, dy int) bool {
		if c.Z <= minQuadtreeZoom {
			return false
		}
		n := 1 << c.Z
		ny := c.Y + dy
		if ny < 0 || ny >= n {
			return false
		}
		nx := ((c.X+dx)%n + n) % n
		parent := Coord{Z: c.Z - 1, X: nx >> 1, Y: ny >> 1}
		_, ok := set[parent]
		return ok
	}

	out := make([]quadLeaf, len(coords))
	for i, c := range coords {
		var mask uint8
		if isCoarser(c, 0, -1) {
			mask |= coarseNorth
		}
		if isCoarser(c, 1, 0) {
			mask |= coarseEast
		}
		if isCoarser(c, 0, 1) {
			mask |= coarseSouth
		}
		if isCoarser(c, -1, 0) {
			mask |= coarseWest
		}
		out[i] = quadLeaf{Coord: c, CoarseMask: mask}
	}
	return out
}

func cameraWorldEye(cam nt3d.Camera) nt3dmath.Vec3d {
	e := cam.WorldEye()
	return nt3dmath.Vec3d{X: e[0], Y: e[1], Z: e[2]}
}

// buildAtmosphereAnnulus constructs a 128-segment (256-triangle) camera-facing
// 3D horizon limb ring around the WGS84 tangent horizon cone from eyeECEF.
// Its inner ring tucks slightly inside the solid ellipsoid horizon so hardware
// Depth32Float testing clips cleanly against the true WGS84 silhouette without
// gaps, while its outer ring extends to R + atmoHeightM, shading only ~2-4% of
// screen pixels at full retina resolution.
func buildAtmosphereAnnulus(enu nt3dgeo.ENU, origin [3]float64, eyeECEF nt3dmath.Vec3d, atmoHeightM float64) (nt3d.Geometry, bool) {
	const a = nt3dgeo.SemiMajorAxis
	const b = nt3dgeo.SemiMinorAxis
	es := nt3dmath.Vec3d{X: eyeECEF.X / a, Y: eyeECEF.Y / a, Z: eyeECEF.Z / b}
	d := es.Len()
	if !(d > 1.0005) || atmoHeightM <= 0 {
		return nt3d.Geometry{}, false
	}

	uAxis := es.Scale(1.0 / d)
	ref := nt3dmath.Vec3d{Z: 1}
	if math.Abs(uAxis.Dot(ref)) > 0.9 {
		ref = nt3dmath.Vec3d{X: 1}
	}
	e1 := ref.Cross(uAxis).Normalize()
	e2 := uAxis.Cross(e1).Normalize()

	// Inner tangent circle on unit-scaled ellipsoid: center tIn * uAxis, radius rIn.
	tIn := 1.0 / d
	rIn := math.Sqrt(max(0.0, 1.0-tIn*tIn)) * 0.988 // Tuck 1.2% behind solid horizon.

	// Outer tangent circle on atmosphere shell of scaled radius rShell.
	rShell := 1.0 + atmoHeightM/a
	var tOut, rOut float64
	if d > rShell*1.001 {
		tOut = (rShell * rShell) / d
		rOut = rShell * math.Sqrt(max(0.0, 1.0-(rShell*rShell)/(d*d))) * 1.015
	} else {
		// Inside or just entering upper atmosphere shell: project outer rim onto
		// the horizon plane just outside rIn.
		tOut = tIn
		rOut = rIn + (atmoHeightM/a)*1.25
	}

	fromECEF := enu.FromECEF()
	verts := make([]nt3d.Vertex, (atmoSegments+1)*2)
	uvs := make([]nt3d.UV, (atmoSegments+1)*2)
	var bounds nt3dmath.AABB

	for k := 0; k <= atmoSegments; k++ {
		ang := (2.0 * math.Pi * float64(k)) / float64(atmoSegments)
		sinA, cosA := math.Sincos(ang)
		radial := e1.Scale(cosA).Add(e2.Scale(sinA))

		pInS := uAxis.Scale(tIn).Add(radial.Scale(rIn))
		pOutS := uAxis.Scale(tOut).Add(radial.Scale(rOut))

		pInENU := fromECEF.Point(nt3dmath.Vec3d{X: pInS.X * a, Y: pInS.Y * a, Z: pInS.Z * b})
		pOutENU := fromECEF.Point(nt3dmath.Vec3d{X: pOutS.X * a, Y: pOutS.Y * a, Z: pOutS.Z * b})
		nENU := fromECEF.Direction(radial).Normalize()

		vIn := nt3d.Vertex{
			Position: nt3dmath.Vec3{
				X: float32(pInENU.X - origin[0]),
				Y: float32(pInENU.Y - origin[1]),
				Z: float32(pInENU.Z - origin[2]),
			},
			Normal: nt3dmath.Vec3{X: float32(nENU.X), Y: float32(nENU.Y), Z: float32(nENU.Z)},
			Color:  color.RGBA{R: 255, G: 255, B: 255, A: 255},
		}
		vOut := nt3d.Vertex{
			Position: nt3dmath.Vec3{
				X: float32(pOutENU.X - origin[0]),
				Y: float32(pOutENU.Y - origin[1]),
				Z: float32(pOutENU.Z - origin[2]),
			},
			Normal: nt3dmath.Vec3{X: float32(nENU.X), Y: float32(nENU.Y), Z: float32(nENU.Z)},
			Color:  color.RGBA{R: 255, G: 255, B: 255, A: 255},
		}
		verts[2*k] = vIn
		verts[2*k+1] = vOut
		// UV.V = 0 at inner planet limb -> 1 at outer space edge of atmosphere.
		u := float32(k) / float32(atmoSegments)
		uvs[2*k] = nt3d.UV{U: u, V: 0}
		uvs[2*k+1] = nt3d.UV{U: u, V: 1}
		bounds.Include(vIn.Position)
		bounds.Include(vOut.Position)
	}

	indices := make([]uint32, 0, atmoSegments*6)
	for k := range atmoSegments {
		i0 := uint32(2 * k)
		i1 := uint32(2*k + 1)
		i2 := uint32(2 * (k + 1))
		i3 := uint32(2*(k+1) + 1)
		// e1 x e2 = uAxis (pointing toward camera eye), so (in_k, out_k, out_k+1) faces camera.
		indices = append(indices, i0, i1, i3, i0, i3, i2)
	}

	return nt3d.Geometry{
		Vertices: verts,
		UV:       uvs,
		Indices:  indices,
		Bounds:   bounds,
	}, true
}
