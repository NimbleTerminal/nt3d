// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"cmp"
	"errors"
	"math"
	"slices"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	occW    = 128
	occH    = 72
	occMips = 6 // 128x72, 64x36, 32x18, 16x9, 8x4, 4x2

	clusterMaxTris   = 128
	clusterMinSplit  = 16
	clusterSplitDiag = 96.0 // Split merged-tile clusters early when AABB diagonal jumps past 96 world units.
	superClusterSize = 8

	maxCoarseOccluders = 64
	maxAutoOccluders   = 48
	maxSpansPerDraw    = 4
	uncoveredHiZDepth  = float32(2.0)
)

// Occluder describes a conservative solid convex volume enclosed inside or on
// an opaque Geometry, used to hide farther geometry when FrameOptions.Occlude
// is enabled.
//
// Set either Box (an axis-aligned local-space box with Box.Min <= Box.Max) or
// Footprint (a simple convex 2D XY polygon of at least 3 vertices extruded
// along local Z from MinZ to MaxZ). Every point of an Occluder must lie inside
// or on an opaque surface of its Geometry; cutout, edge-on, transparent,
// transmissive, and holdout geometries cannot carry occluders.
type Occluder struct {
	Box       nt3dmath.AABB
	Footprint [][2]float32
	MinZ      float32
	MaxZ      float32
}

// OcclusionScratch holds reusable hierarchical depth buffers and candidate
// lists for Scene.FrameInto and Scene.StillFrameInto when FrameOptions.Occlude
// is enabled, eliminating per-frame heap allocations after warmup. Do not share
// one OcclusionScratch concurrently across goroutines.
type OcclusionScratch struct {
	maxMip [occMips][]float32
	minMip [occMips][]float32
	mipW   [occMips]int
	mipH   [occMips]int
	inited bool

	stampGen uint32
	cStamp   [(occW + 1) * (occH + 1)]uint32
	cDepth   [(occW + 1) * (occH + 1)]float32
	cMinD    [(occW + 1) * (occH + 1)]float32

	silGen     uint32
	silStamp   [occW * occH]uint32
	autoCovGen [occW * occH]uint32
	autoMaxD   [occW * occH]float32
	autoMinD   [occW * occH]float32
	triSign    [clusterMaxTris]int8
	triClipped [clusterMaxTris]bool
	triProj    [clusterMaxTris][9]float32 // gx0,gy0,z0, gx1,gy1,z1, gx2,gy2,z2
	vertClip   [256]occClipVert
	vertScreen [256][3]float32
	vertBehind [256]bool

	coarseCands   []occluderCand
	autoCands     []occluderCand
	autoDrawOrder []autoDrawCand
	sharedCount   map[uint64]int
	drawInfo      []occDrawState
	spanArena     []triSpan
	tempSpans     []triSpan

	prismCV        []occClipVert
	prismBotIn     []occClipVert
	prismProj      [][3]float32
	prismSideFront []bool
	prismCapPts    [][3]float32
	prismCapExt    []bool
	polyNX         []float32
	polyNY         []float32
	polyC          []float32
}

type triSpan struct {
	firstTri uint32
	triCount uint32
}

type occlusionStats struct {
	occlusionTested   int
	occludedDraws     int
	occludedClusters  int
	occludedTriangles int
}

type omittedShadowFit struct {
	active     bool
	kind       LightKind
	dir        nt3dmath.Vec3
	pos        nt3dmath.Vec3
	dirBounds  nt3dmath.AABB
	spotMaxZ   float32
	spotFound  bool
	pointFar   float32
	pointFound bool
}

func (sf *omittedShadowFit) matches(l Light) bool {
	return sf.active && sf.kind == l.Kind && sf.dir == l.Direction && sf.pos == l.Position
}

type storedOccluder struct {
	bounds    nt3dmath.AABB
	footprint [][2]float32 // Normalized to CCW XY order when !isBox.
	minZ      float32
	maxZ      float32
	isBox     bool
}

type meshCluster struct {
	bounds   nt3dmath.AABB
	projArea nt3dmath.Vec3 // Half sum of |cross.X|, |cross.Y|, |cross.Z| across cluster triangles.
	firstTri uint32
	triCount uint32
	posOff   uint32
	triOff   uint32
	posCount uint8
}

type meshClusterSet struct {
	clusters      []meshCluster
	superClusters []nt3dmath.AABB
	superMaxProj  []nt3dmath.Vec3 // Componentwise max of cl.projArea in each superCluster.
	maxProj       nt3dmath.Vec3   // Componentwise max of cl.projArea across all clusters.
	positions     []nt3dmath.Vec3 // Welded cluster-local unique 3D vertex positions (nil when explicit Occluders exist).
	triVerts      []uint8         // 3 * cluster triangles: cluster-local position indices 0..posCount-1.
	oppTri        []uint8         // 3 * cluster triangles: precomputed partner local triangle index 0..127, or 0xFF.
}

type autoDrawCand struct {
	drawIdx   int
	nearZ     float32
	maxScore  float32
	straddles bool
	coeffs    clipAreaCoeffs
}

type clipAreaCoeffs struct {
	c01, c31, c03 nt3dmath.Vec3
	maxCr         nt3dmath.Vec3
}

type occluderCand struct {
	drawIdx   int
	occIdx    int // Index into st.occluders, Box index, or cluster index.
	kind      uint8
	nearZ     float32
	score     float32
	straddles bool
}

const (
	occKindStored  uint8 = 1
	occKindBox     uint8 = 2
	occKindCluster uint8 = 3
)

type occDrawState struct {
	clip           nt3dmath.Mat4
	inFrustum      bool
	cameraOccluded bool
	worldBounds    nt3dmath.AABB
	hasWorldBounds bool
}

func materialForbidsOccluders(m *Material) bool {
	if m == nil {
		return false
	}
	return m.cutout() || m.edgeOn() || m.blended() || m.holdout() || m.Transmission.Amount > 0
}

func validateOccludersMaterial(hasOccluders bool, m *Material) error {
	if hasOccluders && materialForbidsOccluders(m) {
		return errors.New("nt3d: cutout, transparent, transmissive, and holdout geometries cannot carry occluders")
	}
	return nil
}

func occluderHasBox(o Occluder) bool {
	return o.Box.IsValid() || o.Box.Min != (nt3dmath.Vec3{}) || o.Box.Max != (nt3dmath.Vec3{})
}

func validateOccluders(occs []Occluder, m *Material) error {
	if len(occs) == 0 {
		return nil
	}
	if err := validateOccludersMaterial(true, m); err != nil {
		return err
	}
	for _, o := range occs {
		hasBox := occluderHasBox(o)
		hasFP := len(o.Footprint) > 0
		if hasBox && hasFP {
			return errors.New("nt3d: occluder cannot set both Box and Footprint")
		}
		if !hasBox && !hasFP {
			return errors.New("nt3d: empty occluder")
		}
		if hasBox {
			if o.MinZ != 0 || o.MaxZ != 0 {
				return errors.New("nt3d: box occluder cannot set MinZ or MaxZ")
			}
			b := o.Box
			if !validFloat(b.Min.X, b.Min.Y, b.Min.Z, b.Max.X, b.Max.Y, b.Max.Z) ||
				b.Max.X < b.Min.X || b.Max.Y < b.Min.Y || b.Max.Z < b.Min.Z ||
				(b.Max.X-b.Min.X <= 1e-6 && b.Max.Y-b.Min.Y <= 1e-6) {
				return errors.New("nt3d: invalid occluder box")
			}
			continue
		}
		if len(o.Footprint) < 3 || len(o.Footprint) > 256 {
			return errors.New("nt3d: occluder footprint requires 3..256 vertices")
		}
		if !validFloat(o.MinZ, o.MaxZ) || o.MaxZ < o.MinZ {
			return errors.New("nt3d: invalid occluder prism Z range")
		}
		for _, p := range o.Footprint {
			if !validFloat(p[0], p[1]) {
				return errors.New("nt3d: non-finite occluder footprint vertex")
			}
		}
		if _, ok := cleanConvexFootprintCCW(o.Footprint); !ok {
			return errors.New("nt3d: occluder footprint must be a non-degenerate simple convex polygon")
		}
	}
	return nil
}

// cleanConvexFootprintCCW removes adjacent duplicate vertices, verifies that fp
// encloses positive area and has monotonic turning with winding number ±1
// (rejecting collinear, concave, and self-intersecting star polygons), and
// returns the vertices in CCW order.
func cleanConvexFootprintCCW(fp [][2]float32) ([][2]float32, bool) {
	if len(fp) < 3 {
		return nil, false
	}
	cleaned := make([][2]float32, 0, len(fp))
	for _, p := range fp {
		if len(cleaned) > 0 {
			prev := cleaned[len(cleaned)-1]
			dx, dy := float64(p[0])-float64(prev[0]), float64(p[1])-float64(prev[1])
			if dx*dx+dy*dy <= 1e-12 {
				continue
			}
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) >= 2 {
		first, last := cleaned[0], cleaned[len(cleaned)-1]
		dx, dy := float64(first[0])-float64(last[0]), float64(first[1])-float64(last[1])
		if dx*dx+dy*dy <= 1e-12 {
			cleaned = cleaned[:len(cleaned)-1]
		}
	}
	n := len(cleaned)
	if n < 3 {
		return nil, false
	}
	ox, oy := float64(cleaned[0][0]), float64(cleaned[0][1])
	var area2 float64
	for i := range n {
		ax, ay := float64(cleaned[i][0])-ox, float64(cleaned[i][1])-oy
		bx, by := float64(cleaned[(i+1)%n][0])-ox, float64(cleaned[(i+1)%n][1])-oy
		area2 += ax*by - bx*ay
	}
	if !(math.Abs(area2) > 1e-7) {
		return nil, false
	}
	orient := 1.0
	if area2 < 0 {
		orient = -1.0
	}
	var turnSum float64
	for i := range n {
		a := cleaned[i]
		b := cleaned[(i+1)%n]
		c := cleaned[(i+2)%n]
		e1x, e1y := float64(b[0])-float64(a[0]), float64(b[1])-float64(a[1])
		e2x, e2y := float64(c[0])-float64(b[0]), float64(c[1])-float64(b[1])
		l1 := math.Hypot(e1x, e1y)
		l2 := math.Hypot(e2x, e2y)
		if l1 <= 1e-6 || l2 <= 1e-6 {
			return nil, false
		}
		cross := (e1x*e2y - e1y*e2x) * orient
		dot := e1x*e2x + e1y*e2y
		if cross < -1e-5*l1*l2 {
			return nil, false
		}
		theta := math.Atan2(cross, dot)
		if theta > math.Pi-1e-4 {
			return nil, false // 180-degree fold-back spike.
		}
		turnSum += theta
	}
	if math.Abs(turnSum-2*math.Pi) > 1e-2 {
		return nil, false // Rejects self-intersecting star polygons (winding > 1).
	}
	if area2 < 0 {
		slices.Reverse(cleaned)
	}
	return cleaned, true
}

func cloneOccluders(in []Occluder) []Occluder {
	if in == nil {
		return nil
	}
	out := make([]Occluder, len(in))
	for i, o := range in {
		o.Footprint = slices.Clone(o.Footprint)
		out[i] = o
	}
	return out
}

// transformOccluders transforms local occluders by affine matrix m.
// Axis-aligned scales/translations preserve Box occluders; Z-axis rotations
// (yaw, reflection, XY shear/scale + Z scale/translation) convert Box occluders
// into exact 4-corner convex Footprint prisms and transform Footprint prisms
// directly; transforms that tilt local Z off the vertical axis conservatively
// drop occluders (returning nil).
func transformOccluders(in []Occluder, m nt3dmath.Mat4) []Occluder {
	if len(in) == 0 {
		return nil
	}
	// Local Z stays parallel to world Z iff m maps (0,0,1) to (0,0,mz) and
	// maps (1,0,0), (0,1,0) into the XY plane (m[2]==0, m[6]==0, m[8]==0, m[9]==0).
	if m[2] != 0 || m[6] != 0 || m[8] != 0 || m[9] != 0 {
		return nil
	}
	pureScaleTrans := m[1] == 0 && m[4] == 0
	out := make([]Occluder, 0, len(in))
	for _, o := range in {
		if occluderHasBox(o) {
			b := o.Box
			if pureScaleTrans {
				var tb nt3dmath.AABB
				tb.Include(m.Point(b.Min))
				tb.Include(m.Point(b.Max))
				out = append(out, Occluder{Box: tb})
				continue
			}
			z0 := m[10]*b.Min.Z + m[14]
			z1 := m[10]*b.Max.Z + m[14]
			if z0 > z1 {
				z0, z1 = z1, z0
			}
			raw := [4][2]float32{
				{b.Min.X, b.Min.Y},
				{b.Max.X, b.Min.Y},
				{b.Max.X, b.Max.Y},
				{b.Min.X, b.Max.Y},
			}
			fp := make([][2]float32, 4)
			for k, p := range raw {
				tp := m.Point(nt3dmath.Vec3{X: p[0], Y: p[1], Z: 0})
				fp[k] = [2]float32{tp.X, tp.Y}
			}
			if ccw, ok := cleanConvexFootprintCCW(fp); ok {
				out = append(out, Occluder{Footprint: ccw, MinZ: z0, MaxZ: z1})
			}
			continue
		}
		z0 := m[10]*o.MinZ + m[14]
		z1 := m[10]*o.MaxZ + m[14]
		if z0 > z1 {
			z0, z1 = z1, z0
		}
		fp := make([][2]float32, len(o.Footprint))
		for k, p := range o.Footprint {
			tp := m.Point(nt3dmath.Vec3{X: p[0], Y: p[1], Z: 0})
			fp[k] = [2]float32{tp.X, tp.Y}
		}
		if ccw, ok := cleanConvexFootprintCCW(fp); ok {
			out = append(out, Occluder{Footprint: ccw, MinZ: z0, MaxZ: z1})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func compileOccluders(in []Occluder) []storedOccluder {
	if len(in) == 0 {
		return nil
	}
	out := make([]storedOccluder, 0, len(in))
	for _, o := range in {
		if occluderHasBox(o) {
			var b nt3dmath.AABB
			b.Include(o.Box.Min)
			b.Include(o.Box.Max)
			out = append(out, storedOccluder{
				bounds: b,
				minZ:   b.Min.Z,
				maxZ:   b.Max.Z,
				isBox:  true,
			})
			continue
		}
		ccw, ok := cleanConvexFootprintCCW(o.Footprint)
		if !ok {
			continue
		}
		var b nt3dmath.AABB
		for _, p := range ccw {
			b.Include(nt3dmath.Vec3{X: p[0], Y: p[1], Z: o.MinZ})
			b.Include(nt3dmath.Vec3{X: p[0], Y: p[1], Z: o.MaxZ})
		}
		out = append(out, storedOccluder{
			bounds:    b,
			footprint: ccw,
			minZ:      o.MinZ,
			maxZ:      o.MaxZ,
			isBox:     false,
		})
	}
	return out
}

// buildMeshClusters partitions g.Indices in place (without reordering caller
// indices or perturbing Hit.Primitive triangle numbers) into contiguous
// clusters of up to 128 triangles, splitting early above 16 triangles whenever
// adding the next triangle jumps the cluster's AABB diagonal past 96 units or
// jumps > 2 units horizontally, and retains compact welded 3D positions + uint8
// local indices on pointer-free slices so automatic occluders keep working
// after GPUSession.SetReleaseCPU(true) frees g.Vertices and g.Indices.
func buildMeshClusters(g *Geometry) *meshClusterSet {
	nTris := len(g.Indices) / 3
	if nTris == 0 || len(g.Vertices) == 0 {
		return nil
	}
	const maxDiag2 = float32(clusterSplitDiag * clusterSplitDiag)

	keepAutoGeom := len(g.Occluders) == 0
	var positions []nt3dmath.Vec3
	var triVerts []uint8
	if keepAutoGeom {
		positions = make([]nt3dmath.Vec3, 0, min(len(g.Vertices), nTris*2))
		triVerts = make([]uint8, 0, nTris*3)
	}

	const weldSlots = 512 // Power of 2, > 2 * 255 max unique positions per cluster.
	var weldGen [weldSlots]uint32
	var weldPos [weldSlots]nt3dmath.Vec3
	var weldIdx [weldSlots]uint8
	curWeldGen := uint32(1)
	nextWeldGen := func() {
		curWeldGen++
		if curWeldGen == 0 {
			clear(weldGen[:])
			curWeldGen = 1
		}
	}

	clusters := make([]meshCluster, 0, (nTris+clusterMaxTris-1)/clusterMaxTris)
	var cur nt3dmath.AABB
	var curArea nt3dmath.Vec3
	start := 0
	count := 0
	posStart := uint32(0)
	triStart := uint32(0)
	curPosCount := 0

	weldVertex := func(p nt3dmath.Vec3) uint8 {
		hx := math.Float32bits(p.X)
		hy := math.Float32bits(p.Y)
		hz := math.Float32bits(p.Z)
		if hx == 0x80000000 {
			hx = 0
		}
		if hy == 0x80000000 {
			hy = 0
		}
		if hz == 0x80000000 {
			hz = 0
		}
		slot := ((hx*0x9E3779B1 ^ hy*0x85EBCA77 ^ hz*0xC2B2AE3D) >> 23) & (weldSlots - 1)
		for {
			if weldGen[slot] != curWeldGen {
				id := uint8(curPosCount)
				curPosCount++
				weldGen[slot] = curWeldGen
				weldPos[slot] = p
				weldIdx[slot] = id
				positions = append(positions, p)
				return id
			}
			if weldPos[slot] == p {
				return weldIdx[slot]
			}
			slot = (slot + 1) & (weldSlots - 1)
		}
	}

	flush := func() {
		if count == 0 {
			return
		}
		clusters = append(clusters, meshCluster{
			bounds:   cur,
			projArea: curArea,
			firstTri: uint32(start),
			triCount: uint32(count),
			posOff:   posStart,
			triOff:   triStart,
			posCount: uint8(curPosCount),
		})
		count = 0
		curPosCount = 0
		posStart = uint32(len(positions))
		triStart = uint32(len(triVerts))
		nextWeldGen()
	}

	verts := g.Vertices
	inds := g.Indices
	for t := range nTris {
		i0, i1, i2 := inds[t*3], inds[t*3+1], inds[t*3+2]
		if int(i0) >= len(verts) || int(i1) >= len(verts) || int(i2) >= len(verts) {
			flush()
			continue
		}
		p0, p1, p2 := verts[i0].Position, verts[i1].Position, verts[i2].Position
		cr := p1.Sub(p0).Cross(p2.Sub(p0))
		triArea := nt3dmath.Vec3{X: 0.5 * abs(cr.X), Y: 0.5 * abs(cr.Y), Z: 0.5 * abs(cr.Z)}
		var tb nt3dmath.AABB
		tb.Include(p0)
		tb.Include(p1)
		tb.Include(p2)

		if count == 0 {
			cur = tb
			curArea = triArea
			start = t
			count = 1
			if keepAutoGeom {
				triVerts = append(triVerts, weldVertex(p0), weldVertex(p1), weldVertex(p2))
			}
			continue
		}
		// Detect horizontal XY jumps between separate buildings merged into one tile
		// mesh without shattering individual multi-face buildings into micro-clusters.
		const jumpGap = float32(4.0)
		disjointXY := count >= 32 && (tb.Min.X > cur.Max.X+jumpGap || tb.Max.X < cur.Min.X-jumpGap ||
			tb.Min.Y > cur.Max.Y+jumpGap || tb.Max.Y < cur.Min.Y-jumpGap)

		cand := cur
		cand.Include(tb.Min)
		cand.Include(tb.Max)
		dx := cand.Max.X - cand.Min.X
		dy := cand.Max.Y - cand.Min.Y
		dz := cand.Max.Z - cand.Min.Z
		diag2 := dx*dx + dy*dy + dz*dz
		if count >= clusterMaxTris || (keepAutoGeom && curPosCount > 252) || disjointXY || (count >= clusterMinSplit && diag2 > maxDiag2) {
			flush()
			cur = tb
			curArea = triArea
			start = t
			count = 1
		} else {
			cur = cand
			curArea = curArea.Add(triArea)
			count++
		}
		if keepAutoGeom {
			triVerts = append(triVerts, weldVertex(p0), weldVertex(p1), weldVertex(p2))
		}
	}
	flush()
	if len(clusters) == 0 {
		return nil
	}
	nSuper := (len(clusters) + superClusterSize - 1) / superClusterSize
	supers := make([]nt3dmath.AABB, nSuper)
	superMaxProj := make([]nt3dmath.Vec3, nSuper)
	var maxProj nt3dmath.Vec3
	for i := range clusters {
		si := i / superClusterSize
		supers[si].Include(clusters[i].bounds.Min)
		supers[si].Include(clusters[i].bounds.Max)
		pa := clusters[i].projArea
		if pa.X > superMaxProj[si].X {
			superMaxProj[si].X = pa.X
		}
		if pa.Y > superMaxProj[si].Y {
			superMaxProj[si].Y = pa.Y
		}
		if pa.Z > superMaxProj[si].Z {
			superMaxProj[si].Z = pa.Z
		}
		if pa.X > maxProj.X {
			maxProj.X = pa.X
		}
		if pa.Y > maxProj.Y {
			maxProj.Y = pa.Y
		}
		if pa.Z > maxProj.Z {
			maxProj.Z = pa.Z
		}
	}
	var oppTri []uint8
	if keepAutoGeom && len(triVerts) > 0 {
		oppTri = make([]uint8, len(triVerts))
		var edgeStamp [1024]uint32
		var edgeKey [1024]uint16
		var edgeHE [1024]uint16
		edgeGen := uint32(0)
		for i := range clusters {
			cl := &clusters[i]
			n := int(cl.triCount)
			off := int(cl.triOff)
			buildClusterAdjacencyInto(
				triVerts[off:off+n*3],
				oppTri[off:off+n*3],
				n,
				&edgeGen,
				&edgeStamp,
				&edgeKey,
				&edgeHE,
			)
		}
	}
	return &meshClusterSet{
		clusters:      clusters,
		superClusters: supers,
		superMaxProj:  superMaxProj,
		maxProj:       maxProj,
		positions:     positions,
		triVerts:      triVerts,
		oppTri:        oppTri,
	}
}

func buildClusterAdjacencyInto(
	tv, opp []uint8,
	n int,
	edgeGen *uint32,
	edgeStamp *[1024]uint32,
	edgeKey *[1024]uint16,
	edgeHE *[1024]uint16,
) {
	for i := range opp {
		opp[i] = 0xFF
	}
	*edgeGen++
	if *edgeGen == 0 {
		clear(edgeStamp[:])
		*edgeGen = 1
	}
	gen := *edgeGen
	const mask = uint32(len(edgeStamp) - 1)
	for lt := range n {
		v := [3]uint8{tv[lt*3], tv[lt*3+1], tv[lt*3+2]}
		for e := range 3 {
			ia, ib := v[e], v[(e+1)%3]
			if ia == ib {
				continue
			}
			// Look for opposite directed edge (ib -> ia) already seen in this cluster.
			rev := uint16(ib)<<8 | uint16(ia)
			rs := ((uint32(rev) * 0x9E3779B1) >> 22) & mask
			matched := false
			for {
				if edgeStamp[rs] != gen {
					break
				}
				if edgeKey[rs] == rev {
					matched = true
					partnerHE := edgeHE[rs]
					if partnerHE != 0xFFFF {
						partnerTri := int(partnerHE) / 3
						if opp[partnerHE] == 0xFF && partnerTri != lt {
							opp[lt*3+e] = uint8(partnerTri)
							opp[partnerHE] = uint8(lt)
						} else {
							// Non-manifold triple edge: neither is interior!
							opp[partnerHE] = 0xFF
							opp[lt*3+e] = 0xFF
							edgeHE[rs] = 0xFFFF
						}
					}
					break
				}
				rs = (rs + 1) & mask
			}
			if matched {
				continue
			}
			fwd := uint16(ia)<<8 | uint16(ib)
			fs := ((uint32(fwd) * 0x9E3779B1) >> 22) & mask
			for {
				if edgeStamp[fs] != gen {
					edgeStamp[fs] = gen
					edgeKey[fs] = fwd
					edgeHE[fs] = uint16(lt*3 + e)
					break
				}
				if edgeKey[fs] == fwd {
					prevHE := edgeHE[fs]
					if prevHE != 0xFFFF {
						if partner := opp[prevHE]; partner != 0xFF {
							for pe := range 3 {
								if opp[int(partner)*3+pe] == uint8(prevHE/3) {
									opp[int(partner)*3+pe] = 0xFF
								}
							}
						}
						opp[prevHE] = 0xFF
						edgeHE[fs] = 0xFFFF
					}
					break
				}
				fs = (fs + 1) & mask
			}
		}
	}
}

func (sc *OcclusionScratch) ensureInit() {
	if sc.inited {
		return
	}
	w, h := occW, occH
	for l := range occMips {
		sc.mipW[l] = w
		sc.mipH[l] = h
		sc.maxMip[l] = make([]float32, w*h)
		sc.minMip[l] = make([]float32, w*h)
		w = max(1, (w+1)>>1)
		h = max(1, (h+1)>>1)
	}
	sc.inited = true
}

var uncoveredHiZInit = func() [occW * occH]float32 {
	var a [occW * occH]float32
	for i := range a {
		a[i] = uncoveredHiZDepth
	}
	return a
}()

// fmin32 and fmax32 avoid Go's float32 min/max builtins, which emit multi-block
// IEEE-754 NaN/-0.0 dispatch ladders on GOARCH=wasm.
func fmin32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func fmax32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (sc *OcclusionScratch) resetHiZ() {
	sc.ensureInit()
	copy(sc.maxMip[0], uncoveredHiZInit[:])
	copy(sc.minMip[0], uncoveredHiZInit[:])
}

func (sc *OcclusionScratch) buildHiZMips() {
	for l := 1; l < occMips; l++ {
		pw, ph := sc.mipW[l-1], sc.mipH[l-1]
		cw, ch := sc.mipW[l], sc.mipH[l]
		pMax, pMin := sc.maxMip[l-1], sc.minMip[l-1]
		cMax, cMin := sc.maxMip[l], sc.minMip[l]
		evenW := pw == cw*2
		for y := range ch {
			py0 := y * 2
			py1 := py0 + 1
			if py1 >= ph {
				py1 = ph - 1
			}
			r0 := py0 * pw
			r1 := py1 * pw
			cr := y * cw
			pMax0 := pMax[r0 : r0+pw]
			pMax1 := pMax[r1 : r1+pw]
			pMin0 := pMin[r0 : r0+pw]
			pMin1 := pMin[r1 : r1+pw]
			cMaxRow := cMax[cr : cr+cw]
			cMinRow := cMin[cr : cr+cw]
			if evenW {
				for x := range cw {
					px0 := x * 2
					px1 := px0 + 1
					a := pMax0[px0]
					if v := pMax0[px1]; v > a {
						a = v
					}
					if v := pMax1[px0]; v > a {
						a = v
					}
					if v := pMax1[px1]; v > a {
						a = v
					}
					cMaxRow[x] = a
					b := pMin0[px0]
					if v := pMin0[px1]; v < b {
						b = v
					}
					if v := pMin1[px0]; v < b {
						b = v
					}
					if v := pMin1[px1]; v < b {
						b = v
					}
					cMinRow[x] = b
				}
			} else {
				for x := range cw {
					px0 := x * 2
					px1 := px0 + 1
					if px1 >= pw {
						px1 = pw - 1
					}
					a := pMax0[px0]
					if v := pMax0[px1]; v > a {
						a = v
					}
					if v := pMax1[px0]; v > a {
						a = v
					}
					if v := pMax1[px1]; v > a {
						a = v
					}
					cMaxRow[x] = a
					b := pMin0[px0]
					if v := pMin0[px1]; v < b {
						b = v
					}
					if v := pMin1[px0]; v < b {
						b = v
					}
					if v := pMin1[px1]; v < b {
						b = v
					}
					cMinRow[x] = b
				}
			}
		}
	}
}

func (sc *OcclusionScratch) nextStamp() uint32 {
	sc.stampGen++
	if sc.stampGen == 0 {
		clear(sc.cStamp[:])
		sc.stampGen = 1
	}
	return sc.stampGen
}

func (sc *OcclusionScratch) nextSilStamp() uint32 {
	sc.silGen++
	if sc.silGen == 0 {
		clear(sc.silStamp[:])
		clear(sc.autoCovGen[:])
		sc.silGen = 1
	}
	return sc.silGen
}

type occClipVert struct {
	x, y, z, w float32
}

func clipPolygonNearZ(in []occClipVert, dst []occClipVert) []occClipVert {
	const epsW = float32(1e-4)
	if len(in) < 3 {
		return dst[:0]
	}
	// Stage 1: z >= 0
	var buf1 [24]occClipVert
	s1 := buf1[:0]
	prev := in[len(in)-1]
	prevIn := prev.z >= 0
	for _, cur := range in {
		curIn := cur.z >= 0
		if curIn != prevIn {
			denom := prev.z - cur.z
			if denom != 0 {
				t := prev.z / denom
				s1 = append(s1, occClipVert{
					x: prev.x + t*(cur.x-prev.x),
					y: prev.y + t*(cur.y-prev.y),
					z: 0,
					w: prev.w + t*(cur.w-prev.w),
				})
			}
		}
		if curIn {
			s1 = append(s1, cur)
		}
		prev, prevIn = cur, curIn
	}
	if len(s1) < 3 {
		return dst[:0]
	}
	// Stage 2: w >= epsW
	out := dst[:0]
	prev = s1[len(s1)-1]
	prevIn = prev.w >= epsW
	for _, cur := range s1 {
		curIn := cur.w >= epsW
		if curIn != prevIn {
			denom := prev.w - cur.w
			if denom != 0 {
				t := (prev.w - epsW) / denom
				out = append(out, occClipVert{
					x: prev.x + t*(cur.x-prev.x),
					y: prev.y + t*(cur.y-prev.y),
					z: fmax32(0, prev.z+t*(cur.z-prev.z)),
					w: epsW,
				})
			}
		}
		if curIn {
			out = append(out, cur)
		}
		prev, prevIn = cur, curIn
	}
	return out
}

// stampConvexPolyCorners stamps grid corners (gx, gy) covered by a projected
// screen-space convex polygon poly (with screen area of sign wantSign, < 0 for
// front-facing CCW in Y-down screen coords). Each outer edge i..(i+1)%n uses a
// strict inward margin (+1e-4*edgeLen) when edgeExternal[i] is true, and a
// crack-free (-1e-4*edgeLen) margin when edgeExternal[i] is false (shared with
// an adjacent front-facing face of the same unclipped convex polyhedron).
func (sc *OcclusionScratch) stampConvexPolyCorners(
	pts [][3]float32,
	edgeExternal []bool,
	wantSign float32,
	stamp uint32,
	gxMin, gxMax, gyMin, gyMax *int,
) bool {
	n := len(pts)
	if n < 3 {
		return false
	}
	// Compute signed area of polygon fan around pts[0] and bounding box.
	x0, y0, z0 := pts[0][0], pts[0][1], pts[0][2]
	minX, maxX := x0, x0
	minY, maxY := y0, y0
	var area float32
	for i := 1; i < n; i++ {
		px, py := pts[i][0], pts[i][1]
		if px < minX {
			minX = px
		}
		if px > maxX {
			maxX = px
		}
		if py < minY {
			minY = py
		}
		if py > maxY {
			maxY = py
		}
		if i+1 < n {
			qx, qy := pts[i+1][0], pts[i+1][1]
			area += (px-x0)*(qy-y0) - (py-y0)*(qx-x0)
		}
	}
	if area*wantSign <= 1e-4 {
		return false
	}
	ix0 := max(0, int(math.Ceil(float64(minX))))
	ix1 := min(occW, int(math.Floor(float64(maxX))))
	iy0 := max(0, int(math.Ceil(float64(minY))))
	iy1 := min(occH, int(math.Floor(float64(maxY))))
	if ix0 > ix1 || iy0 > iy1 {
		return false
	}

	// Plane equation z(x, y) from largest-area fan triangle for stable depth interpolation.
	bestTri := 1
	bestAbs := float32(0)
	for i := 1; i+1 < n; i++ {
		ax, ay := pts[i][0]-x0, pts[i][1]-y0
		bx, by := pts[i+1][0]-x0, pts[i+1][1]-y0
		a := abs(ax*by - ay*bx)
		if a > bestAbs {
			bestAbs = a
			bestTri = i
		}
	}
	if bestAbs <= 1e-5 {
		return false
	}
	p1, p2 := pts[bestTri], pts[bestTri+1]
	ux, uy, uz := p1[0]-x0, p1[1]-y0, p1[2]-z0
	vx, vy, vz := p2[0]-x0, p2[1]-y0, p2[2]-z0
	invDet := 1.0 / (ux*vy - uy*vx)
	dzdx := (uz*vy - uy*vz) * invDet
	dzdy := (ux*vz - uz*vx) * invDet

	// Precompute half-plane equations e_i(x, y) = nx_i*(x - ax_i) + ny_i*(y - ay_i) >= thresh_i.
	// For wantSign < 0 (area < 0, Y-down screen space, CW on screen):
	// edge vector d = (bx - ax, by - ay); interior normal is (-dy, dx)*(-wantSign) = (dy, -dx) when wantSign = -1?
	// Check: p0=(0,0), p1=(1,0), p2=(0,-1) -> area = 1*(-1) - 0*0 = -1 (wantSign = -1).
	// Edge p0->p1: d=(1,0). Interior point (0.2, -0.2) has (p - p0) = (0.2, -0.2).
	// (x - ax)*dy - (y - ay)*dx = 0.2*0 - (-0.2)*1 = +0.2 > 0!
	// Wait: for edge a->b, (bx-ax)*(py-ay) - (by-ay)*(px-ax) has the SAME sign as area!
	// Check: a=(0,0), b=(1,0), p=(0.2,-0.2): (1)*( -0.2 ) - (0)*(0.2) = -0.2, times wantSign(-1) = +0.2 > 0!
	if cap(sc.polyNX) < n {
		sc.polyNX = make([]float32, n)
		sc.polyNY = make([]float32, n)
		sc.polyC = make([]float32, n)
	}
	stackNX, stackNY, stackC := sc.polyNX[:n], sc.polyNY[:n], sc.polyC[:n]
	for i := range n {
		ax, ay := pts[i][0], pts[i][1]
		bx, by := pts[(i+1)%n][0], pts[(i+1)%n][1]
		dx, dy := bx-ax, by-ay
		// val = ((px - ax)*dy - (py - ay)*dx) * (-wantSign)
		nx := -dy * wantSign
		ny := dx * wantSign
		length := float32(math.Sqrt(float64(nx*nx + ny*ny)))
		margin := float32(-1.5e-4) * length
		if edgeExternal[i] {
			margin = float32(1.5e-4) * length
		}
		stackNX[i] = nx
		stackNY[i] = ny
		stackC[i] = nx*ax + ny*ay + margin
	}

	const stride = occW + 1
	stamped := false
	if n == 4 {
		nx0, ny0, c0 := stackNX[0], stackNY[0], stackC[0]
		nx1, ny1, c1 := stackNX[1], stackNY[1], stackC[1]
		nx2, ny2, c2 := stackNX[2], stackNY[2], stackC[2]
		nx3, ny3, c3 := stackNX[3], stackNY[3], stackC[3]
		for gy := iy0; gy <= iy1; gy++ {
			fy := float32(gy)
			r0 := c0 - ny0*fy
			r1 := c1 - ny1*fy
			r2 := c2 - ny2*fy
			r3 := c3 - ny3*fy
			zRow := z0 + dzdy*(fy-y0) - dzdx*x0
			row := gy * stride
			for gx := ix0; gx <= ix1; gx++ {
				fx := float32(gx)
				if nx0*fx < r0 || nx1*fx < r1 || nx2*fx < r2 || nx3*fx < r3 {
					continue
				}
				z := zRow + dzdx*fx
				zMax := clamp01(z + 2.5e-5)
				zMin := clamp01(z - 2.5e-5)
				idx := row + gx
				if sc.cStamp[idx] != stamp {
					sc.cStamp[idx] = stamp
					sc.cDepth[idx] = zMax
					sc.cMinD[idx] = zMin
				} else {
					if zMax > sc.cDepth[idx] {
						sc.cDepth[idx] = zMax
					}
					if zMin < sc.cMinD[idx] {
						sc.cMinD[idx] = zMin
					}
				}
				stamped = true
			}
		}
	} else {
		for gy := iy0; gy <= iy1; gy++ {
			fy := float32(gy)
			zRow := z0 + dzdy*(fy-y0) - dzdx*x0
			row := gy * stride
			for gx := ix0; gx <= ix1; gx++ {
				fx := float32(gx)
				inside := true
				for i := range n {
					if stackNX[i]*fx+stackNY[i]*fy < stackC[i] {
						inside = false
						break
					}
				}
				if !inside {
					continue
				}
				z := zRow + dzdx*fx
				zMax := clamp01(z + 2.5e-5)
				zMin := clamp01(z - 2.5e-5)
				idx := row + gx
				if sc.cStamp[idx] != stamp {
					sc.cStamp[idx] = stamp
					sc.cDepth[idx] = zMax
					sc.cMinD[idx] = zMin
				} else {
					if zMax > sc.cDepth[idx] {
						sc.cDepth[idx] = zMax
					}
					if zMin < sc.cMinD[idx] {
						sc.cMinD[idx] = zMin
					}
				}
				stamped = true
			}
		}
	}
	if stamped {
		if ix0 < *gxMin {
			*gxMin = ix0
		}
		if ix1 > *gxMax {
			*gxMax = ix1
		}
		if iy0 < *gyMin {
			*gyMin = iy0
		}
		if iy1 > *gyMax {
			*gyMax = iy1
		}
	}
	return stamped
}

func (sc *OcclusionScratch) commitStampedCells(stamp uint32, gxMin, gxMax, gyMin, gyMax int) int {
	if gxMin >= gxMax || gyMin >= gyMax {
		return 0
	}
	const stride = occW + 1
	m0Max := sc.maxMip[0]
	m0Min := sc.minMip[0]
	txStart := gxMin
	if txStart < 0 {
		txStart = 0
	}
	tyStart := gyMin
	if tyStart < 0 {
		tyStart = 0
	}
	txEnd := gxMax
	if txEnd > occW {
		txEnd = occW
	}
	tyEnd := gyMax
	if tyEnd > occH {
		tyEnd = occH
	}
	committed := 0
	for ty := tyStart; ty < tyEnd; ty++ {
		r0 := ty * stride
		r1 := (ty + 1) * stride
		dRow := ty * occW
		for tx := txStart; tx < txEnd; tx++ {
			i00, i10 := r0+tx, r0+tx+1
			i01, i11 := r1+tx, r1+tx+1
			if sc.cStamp[i00] == stamp && sc.cStamp[i10] == stamp && sc.cStamp[i01] == stamp && sc.cStamp[i11] == stamp {
				dMax := sc.cDepth[i00]
				if v := sc.cDepth[i10]; v > dMax {
					dMax = v
				}
				if v := sc.cDepth[i01]; v > dMax {
					dMax = v
				}
				if v := sc.cDepth[i11]; v > dMax {
					dMax = v
				}
				cell := dRow + tx
				if dMax < m0Max[cell] {
					m0Max[cell] = dMax
					committed++
				}
				dMin := sc.cMinD[i00]
				if v := sc.cMinD[i10]; v < dMin {
					dMin = v
				}
				if v := sc.cMinD[i01]; v < dMin {
					dMin = v
				}
				if v := sc.cMinD[i11]; v < dMin {
					dMin = v
				}
				if dMin < m0Min[cell] {
					m0Min[cell] = dMin
				}
			}
		}
	}
	return committed
}

var boxFaceVerts = [6][4]uint8{
	{0, 3, 2, 1}, // -Z
	{4, 5, 6, 7}, // +Z
	{0, 1, 5, 4}, // -Y
	{2, 3, 7, 6}, // +Y
	{3, 0, 4, 7}, // -X
	{1, 2, 6, 5}, // +X
}

// Neighbor face across each of the 4 edges (0->1, 1->2, 2->3, 3->0) of boxFaceVerts[f].
var boxFaceNeighbors = [6][4]uint8{
	{4, 3, 5, 2}, // -Z: (0->3:-X, 3->2:+Y, 2->1:+X, 1->0:-Y)
	{2, 5, 3, 4}, // +Z: (4->5:-Y, 5->6:+X, 6->7:+Y, 7->4:-X)
	{0, 5, 1, 4}, // -Y: (0->1:-Z, 1->5:+X, 5->4:+Z, 4->0:-X)
	{0, 4, 1, 5}, // +Y: (2->3:-Z, 3->7:-X, 7->6:+Z, 6->2:+X)
	{0, 2, 1, 3}, // -X: (3->0:-Z, 0->4:-Y, 4->7:+Z, 7->3:+Y)
	{0, 3, 1, 2}, // +X: (1->2:-Z, 2->6:+Y, 6->5:+Z, 5->1:-Y)
}

func (sc *OcclusionScratch) rasterConvexBox(clip nt3dmath.Mat4, b nt3dmath.AABB, wantSign float32) int {
	corners := [8]nt3dmath.Vec3{
		{X: b.Min.X, Y: b.Min.Y, Z: b.Min.Z},
		{X: b.Max.X, Y: b.Min.Y, Z: b.Min.Z},
		{X: b.Max.X, Y: b.Max.Y, Z: b.Min.Z},
		{X: b.Min.X, Y: b.Max.Y, Z: b.Min.Z},
		{X: b.Min.X, Y: b.Min.Y, Z: b.Max.Z},
		{X: b.Max.X, Y: b.Min.Y, Z: b.Max.Z},
		{X: b.Max.X, Y: b.Max.Y, Z: b.Max.Z},
		{X: b.Min.X, Y: b.Max.Y, Z: b.Max.Z},
	}
	var cv [8]occClipVert
	allFrontOfNear := true
	for i, p := range corners {
		x, y, z, w := clip.Transform(p)
		cv[i] = occClipVert{x: x, y: y, z: z, w: w}
		if z < 0 || w < 1e-4 {
			allFrontOfNear = false
		}
	}

	if allFrontOfNear {
		var proj [8][3]float32
		for i, c := range cv {
			invW := 1.0 / c.w
			proj[i] = [3]float32{
				(c.x*invW + 1.0) * 0.5 * occW,
				(1.0 - c.y*invW) * 0.5 * occH,
				c.z * invW,
			}
		}
		var faceFront [6]bool
		for f := range 6 {
			fv := boxFaceVerts[f]
			p0, p1, p2, p3 := proj[fv[0]], proj[fv[1]], proj[fv[2]], proj[fv[3]]
			area := (p1[0]-p0[0])*(p2[1]-p0[1]) - (p1[1]-p0[1])*(p2[0]-p0[0]) +
				(p2[0]-p0[0])*(p3[1]-p0[1]) - (p2[1]-p0[1])*(p3[0]-p0[0])
			faceFront[f] = area*wantSign > 1e-4
		}
		stamp := sc.nextStamp()
		gxMin, gxMax := occW+1, -1
		gyMin, gyMax := occH+1, -1
		for f := range 6 {
			if !faceFront[f] {
				continue
			}
			fv := boxFaceVerts[f]
			nb := boxFaceNeighbors[f]
			pts := [4][3]float32{proj[fv[0]], proj[fv[1]], proj[fv[2]], proj[fv[3]]}
			ext := [4]bool{!faceFront[nb[0]], !faceFront[nb[1]], !faceFront[nb[2]], !faceFront[nb[3]]}
			sc.stampConvexPolyCorners(pts[:], ext[:], wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax)
		}
		return sc.commitStampedCells(stamp, gxMin, gxMax, gyMin, gyMax)
	}

	// Near-plane straddling fallback: clip and commit each front face independently
	// so any near-plane V-notch can never merge across two faces.
	var inBuf [4]occClipVert
	var clipBuf [12]occClipVert
	var ptsBuf [12][3]float32
	var extBuf [12]bool
	for i := range extBuf {
		extBuf[i] = true
	}
	committed := 0
	for f := range 6 {
		fv := boxFaceVerts[f]
		inBuf = [4]occClipVert{cv[fv[0]], cv[fv[1]], cv[fv[2]], cv[fv[3]]}
		poly := clipPolygonNearZ(inBuf[:], clipBuf[:0])
		if len(poly) < 3 {
			continue
		}
		pts := ptsBuf[:len(poly)]
		for i, c := range poly {
			invW := 1.0 / c.w
			pts[i] = [3]float32{
				(c.x*invW + 1.0) * 0.5 * occW,
				(1.0 - c.y*invW) * 0.5 * occH,
				c.z * invW,
			}
		}
		stamp := sc.nextStamp()
		gxMin, gxMax := occW+1, -1
		gyMin, gyMax := occH+1, -1
		if sc.stampConvexPolyCorners(pts, extBuf[:len(poly)], wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax) {
			committed += sc.commitStampedCells(stamp, gxMin, gxMax, gyMin, gyMax)
		}
	}
	return committed
}

func (sc *OcclusionScratch) rasterConvexPrism(clip nt3dmath.Mat4, fp [][2]float32, z0, z1, wantSign float32) int {
	n := len(fp)
	if n < 3 {
		return 0
	}
	if cap(sc.prismCV) < 2*n {
		sc.prismCV = make([]occClipVert, 2*n)
	}
	cv := sc.prismCV[:2*n]
	allFrontOfNear := true
	for i, p := range fp {
		x, y, z, w := clip.Transform(nt3dmath.Vec3{X: p[0], Y: p[1], Z: z0})
		cv[i] = occClipVert{x: x, y: y, z: z, w: w}
		if z < 0 || w < 1e-4 {
			allFrontOfNear = false
		}
		tx, ty, tz, tw := clip.Transform(nt3dmath.Vec3{X: p[0], Y: p[1], Z: z1})
		cv[n+i] = occClipVert{x: tx, y: ty, z: tz, w: tw}
		if tz < 0 || tw < 1e-4 {
			allFrontOfNear = false
		}
	}

	if allFrontOfNear {
		if cap(sc.prismProj) < 2*n {
			sc.prismProj = make([][3]float32, 2*n)
		}
		proj := sc.prismProj[:2*n]
		for i, c := range cv {
			invW := 1.0 / c.w
			proj[i] = [3]float32{
				(c.x*invW + 1.0) * 0.5 * occW,
				(1.0 - c.y*invW) * 0.5 * occH,
				c.z * invW,
			}
		}

		if cap(sc.prismSideFront) < n {
			sc.prismSideFront = make([]bool, n)
		}
		sideFront := sc.prismSideFront[:n]
		// Side quad i has CCW outward vertices (i, (i+1)%n, n+(i+1)%n, n+i).
		for i := range n {
			nx := (i + 1) % n
			p0, p1, p2, p3 := proj[i], proj[nx], proj[n+nx], proj[n+i]
			area := (p1[0]-p0[0])*(p2[1]-p0[1]) - (p1[1]-p0[1])*(p2[0]-p0[0]) +
				(p2[0]-p0[0])*(p3[1]-p0[1]) - (p2[1]-p0[1])*(p3[0]-p0[0])
			sideFront[i] = area*wantSign > 1e-4
		}
		// Top roof (n..2n-1 in CCW order: n, n+1, ..., 2n-1).
		var topArea, botArea float32
		t0 := proj[n]
		b0 := proj[0]
		for i := 1; i+1 < n; i++ {
			t1, t2 := proj[n+i], proj[n+i+1]
			topArea += (t1[0]-t0[0])*(t2[1]-t0[1]) - (t1[1]-t0[1])*(t2[0]-t0[0])
			// Bottom floor outward (-Z) order is reversed: 0, n-1, n-2, ..., 1.
			b1, b2 := proj[n-i], proj[n-1-i]
			botArea += (b1[0]-b0[0])*(b2[1]-b0[1]) - (b1[1]-b0[1])*(b2[0]-b0[0])
		}
		topFront := topArea*wantSign > 1e-4
		botFront := botArea*wantSign > 1e-4

		stamp := sc.nextStamp()
		gxMin, gxMax := occW+1, -1
		gyMin, gyMax := occH+1, -1

		for i := range n {
			if !sideFront[i] {
				continue
			}
			nx := (i + 1) % n
			prev := (i + n - 1) % n
			pts := [4][3]float32{proj[i], proj[nx], proj[n+nx], proj[n+i]}
			// Edges: 0(i->nx: bot), 1(nx->n+nx: side[nx]), 2(n+nx->n+i: top), 3(n+i->i: side[prev]).
			ext := [4]bool{!botFront, !sideFront[nx], !topFront, !sideFront[prev]}
			sc.stampConvexPolyCorners(pts[:], ext[:], wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax)
		}
		if topFront || botFront {
			if cap(sc.prismCapPts) < n {
				sc.prismCapPts = make([][3]float32, n)
				sc.prismCapExt = make([]bool, n)
			}
		}
		if topFront {
			capPts := sc.prismCapPts[:n]
			capExt := sc.prismCapExt[:n]
			for i := range n {
				capPts[i] = proj[n+i]
				capExt[i] = !sideFront[i]
			}
			sc.stampConvexPolyCorners(capPts, capExt, wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax)
		}
		if botFront {
			capPts := sc.prismCapPts[:n]
			capExt := sc.prismCapExt[:n]
			// Outward floor order: 0, n-1, n-2, ..., 1.
			// Edge 0->n-1 borders side[n-1]; edge k->k-1 borders side[k-1].
			capPts[0] = proj[0]
			capExt[0] = !sideFront[n-1]
			for i := 1; i < n; i++ {
				vIdx := n - i
				capPts[i] = proj[vIdx]
				capExt[i] = !sideFront[vIdx-1]
			}
			sc.stampConvexPolyCorners(capPts, capExt, wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax)
		}
		return sc.commitStampedCells(stamp, gxMin, gxMax, gyMin, gyMax)
	}

	// Near-plane straddling fallback: clip and commit each face individually.
	var quadIn [4]occClipVert
	var clipBuf [24]occClipVert
	committed := 0
	commitFace := func(faceIn []occClipVert) {
		poly := clipPolygonNearZ(faceIn, clipBuf[:0])
		if len(poly) < 3 {
			return
		}
		if cap(sc.prismCapPts) < len(poly) {
			sc.prismCapPts = make([][3]float32, len(poly))
			sc.prismCapExt = make([]bool, len(poly))
		}
		pts := sc.prismCapPts[:len(poly)]
		ext := sc.prismCapExt[:len(poly)]
		for i := range ext {
			ext[i] = true
		}
		for i, c := range poly {
			invW := 1.0 / c.w
			pts[i] = [3]float32{
				(c.x*invW + 1.0) * 0.5 * occW,
				(1.0 - c.y*invW) * 0.5 * occH,
				c.z * invW,
			}
		}
		stamp := sc.nextStamp()
		gxMin, gxMax := occW+1, -1
		gyMin, gyMax := occH+1, -1
		if sc.stampConvexPolyCorners(pts, ext, wantSign, stamp, &gxMin, &gxMax, &gyMin, &gyMax) {
			committed += sc.commitStampedCells(stamp, gxMin, gxMax, gyMin, gyMax)
		}
	}
	for i := range n {
		nx := (i + 1) % n
		quadIn = [4]occClipVert{cv[i], cv[nx], cv[n+nx], cv[n+i]}
		commitFace(quadIn[:])
	}
	commitFace(cv[n : 2*n])
	if cap(sc.prismBotIn) < n {
		sc.prismBotIn = make([]occClipVert, n)
	}
	botIn := sc.prismBotIn[:n]
	botIn[0] = cv[0]
	for i := 1; i < n; i++ {
		botIn[i] = cv[n-i]
	}
	commitFace(botIn)
	return committed
}

func clampFloorMin0(v float32) int {
	if !(v > 0) {
		return 0
	}
	return int(v)
}

func clampFloorMax(v float32, hi int) int {
	if !(v >= 0) {
		return -1
	}
	i := int(v)
	if i > hi {
		return hi
	}
	return i
}

func poisonSegmentCells(silStamp *[occW * occH]uint32, silGen uint32, ax, ay, bx, by float32) {
	const pad = float32(2e-3)
	minX := fmin32(ax, bx) - pad
	maxX := fmax32(ax, bx) + pad
	minY := fmin32(ay, by) - pad
	maxY := fmax32(ay, by) + pad
	x0 := clampFloorMin0(minX)
	x1 := clampFloorMax(maxX, occW-1)
	y0 := clampFloorMin0(minY)
	y1 := clampFloorMax(maxY, occH-1)
	if x0 > x1 || y0 > y1 {
		return
	}
	dx, dy := bx-ax, by-ay
	nx, ny := -dy, dx
	halfSpan := (abs(nx)+abs(ny))*(0.5+pad) + 1e-5
	c0 := nx*ax + ny*ay
	narrowRow := x1-x0 >= 6 && abs(nx) > 1e-5
	var invNX float32
	if narrowRow {
		invNX = 1.0 / nx
	}
	cx0 := float32(x0) + 0.5
	for ty := y0; ty <= y1; ty++ {
		cy := float32(ty) + 0.5
		row := ty * occW
		rx0, rx1 := x0, x1
		if narrowRow {
			// Solve |nx*(tx+0.5) + ny*cy - c0| <= halfSpan for tx with a 1-cell guard.
			base := c0 - ny*cy
			tA := (base-halfSpan)*invNX - 0.5
			tB := (base+halfSpan)*invNX - 0.5
			if tA > tB {
				tA, tB = tB, tA
			}
			if lo := clampFloorMin0(tA) - 1; lo > rx0 {
				rx0 = lo
			}
			if hi := clampFloorMax(tB, occW-1) + 1; hi < rx1 {
				rx1 = hi
			}
			if rx0 > rx1 {
				continue
			}
			d := nx*(float32(rx0)+0.5) + ny*cy - c0
			for tx := rx0; tx <= rx1; tx++ {
				if abs(d) <= halfSpan {
					silStamp[row+tx] = silGen
				}
				d += nx
			}
			continue
		}
		d := nx*cx0 + ny*cy - c0
		for tx := x0; tx <= x1; tx++ {
			if abs(d) <= halfSpan {
				silStamp[row+tx] = silGen
			}
			d += nx
		}
	}
}

// rasterAutoCluster conservatively rasterizes an opaque triangle cluster when
// caller Occluders are absent, committing cell (tx, ty) only when:
//  1. No open boundary, near-clipped, or front/back silhouette edge of the
//     cluster intersects [tx, tx+1] x [ty, ty+1], AND
//  2. At least one drawn triangle of the cluster covers the cell center
//     (tx + 0.5, ty + 0.5),
//
// taking the maximum upper-bound plane depth across all drawn triangles of the
// cluster overlapping that cell.
func (sc *OcclusionScratch) rasterAutoCluster(clip *nt3dmath.Mat4, cset *meshClusterSet, cl *meshCluster, doubleSided bool, flipSign float32) int {
	n := int(cl.triCount)
	pCount := int(cl.posCount)
	if n <= 0 || n > clusterMaxTris || pCount == 0 || cset == nil ||
		int(cl.posOff)+pCount > len(cset.positions) || int(cl.triOff)+n*3 > len(cset.triVerts) ||
		int(cl.triOff)+n*3 > len(cset.oppTri) {
		return 0
	}
	pts := cset.positions[cl.posOff : int(cl.posOff)+pCount]
	tv := cset.triVerts[cl.triOff : int(cl.triOff)+n*3]
	opp := cset.oppTri[cl.triOff : int(cl.triOff)+n*3]
	silGen := sc.nextSilStamp()

	// Transform each unique cluster vertex position once.
	for vi, p := range pts {
		x, y, z, w := clip.Transform(p)
		sc.vertClip[vi] = occClipVert{x: x, y: y, z: z, w: w}
		if z < 0 || w < 1e-4 {
			sc.vertBehind[vi] = true
		} else {
			sc.vertBehind[vi] = false
			iw := 1.0 / w
			sc.vertScreen[vi] = [3]float32{
				(x*iw + 1.0) * 0.5 * occW,
				(1.0 - y*iw) * 0.5 * occH,
				z * iw,
			}
		}
	}

	// Pass 1: classify front/back orientation and near-clip straddling triangles.
	anyDrawn := false
	for lt := range n {
		sc.triSign[lt] = 0
		sc.triClipped[lt] = false
		i0, i1, i2 := tv[lt*3], tv[lt*3+1], tv[lt*3+2]
		if sc.vertBehind[i0] || sc.vertBehind[i1] || sc.vertBehind[i2] {
			sc.triClipped[lt] = true
			// If any vertex is in front of near plane, clip and poison its screen edges
			// so cells straddling a near-clipped triangle are never committed.
			inTri := [3]occClipVert{sc.vertClip[i0], sc.vertClip[i1], sc.vertClip[i2]}
			var clipBuf [8]occClipVert
			poly := clipPolygonNearZ(inTri[:], clipBuf[:0])
			for k := range len(poly) {
				ca, cb := poly[k], poly[(k+1)%len(poly)]
				ax := (ca.x/ca.w + 1.0) * 0.5 * occW
				ay := (1.0 - ca.y/ca.w) * 0.5 * occH
				bx := (cb.x/cb.w + 1.0) * 0.5 * occW
				by := (1.0 - cb.y/cb.w) * 0.5 * occH
				poisonSegmentCells(&sc.silStamp, silGen, ax, ay, bx, by)
			}
			continue
		}
		s0, s1, s2 := sc.vertScreen[i0], sc.vertScreen[i1], sc.vertScreen[i2]
		gx0, gy0, gz0 := s0[0], s0[1], s0[2]
		gx1, gy1, gz1 := s1[0], s1[1], s1[2]
		gx2, gy2, gz2 := s2[0], s2[1], s2[2]
		area := ((gx1-gx0)*(gy2-gy0) - (gy1-gy0)*(gx2-gx0)) * (-flipSign)
		if area < -1e-4 {
			sc.triSign[lt] = -1
			anyDrawn = true
		} else if doubleSided && area > 1e-4 {
			sc.triSign[lt] = 1
			anyDrawn = true
		}
		sc.triProj[lt] = [9]float32{gx0, gy0, gz0, gx1, gy1, gz1, gx2, gy2, gz2}
	}
	if !anyDrawn {
		return 0
	}

	// Pass 2: poison cells touched by any open boundary or front/back silhouette edge.
	for lt := range n {
		sign := sc.triSign[lt]
		if sign == 0 {
			continue
		}
		pr := sc.triProj[lt]
		coords := [3][2]float32{{pr[0], pr[1]}, {pr[3], pr[4]}, {pr[6], pr[7]}}
		for e := range 3 {
			partner := opp[lt*3+e]
			if partner != 0xFF && !sc.triClipped[partner] && sc.triSign[partner] == sign {
				continue // Interior manifold edge with matching screen orientation on both sides.
			}
			a, b := coords[e], coords[(e+1)%3]
			poisonSegmentCells(&sc.silStamp, silGen, a[0], a[1], b[0], b[1])
		}
	}

	// Pass 3: accumulate upper-bound depth on unpoisoned cells covered by drawn triangles,
	// using hoisted edge constants and incremental edge/depth stepping.
	touchTag := silGen * 2
	covTag := touchTag + 1
	gxMin, gxMax := occW, -1
	gyMin, gyMax := occH, -1
	for lt := range n {
		sign := sc.triSign[lt]
		if sign == 0 {
			continue
		}
		pr := sc.triProj[lt]
		x0, y0, z0 := pr[0], pr[1], pr[2]
		x1, y1, z1 := pr[3], pr[4], pr[5]
		x2, y2, z2 := pr[6], pr[7], pr[8]
		rawArea := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
		if abs(rawArea) <= 1e-4 {
			continue
		}
		minTriX, maxTriX := x0, x0
		if x1 < minTriX {
			minTriX = x1
		} else if x1 > maxTriX {
			maxTriX = x1
		}
		if x2 < minTriX {
			minTriX = x2
		} else if x2 > maxTriX {
			maxTriX = x2
		}
		minTriY, maxTriY := y0, y0
		if y1 < minTriY {
			minTriY = y1
		} else if y1 > maxTriY {
			maxTriY = y1
		}
		if y2 < minTriY {
			minTriY = y2
		} else if y2 > maxTriY {
			maxTriY = y2
		}
		tx0 := clampFloorMin0(minTriX)
		tx1 := clampFloorMax(maxTriX, occW-1)
		ty0 := clampFloorMin0(minTriY)
		ty1 := clampFloorMax(maxTriY, occH-1)
		if tx0 > tx1 || ty0 > ty1 {
			continue
		}

		invArea := 1.0 / rawArea
		dzdx := ((z1-z0)*(y2-y0) - (y1-y0)*(z2-z0)) * invArea
		dzdy := ((x1-x0)*(z2-z0) - (z1-z0)*(x2-x0)) * invArea
		halfCellSlope := 0.5*(abs(dzdx)+abs(dzdy)) + 3e-5
		triMaxZ := z0
		if z1 > triMaxZ {
			triMaxZ = z1
		}
		if z2 > triMaxZ {
			triMaxZ = z2
		}
		triMaxZ += 3e-5
		if triMaxZ > 1.0 {
			triMaxZ = 1.0
		}
		triMinZ := z0
		if z1 < triMinZ {
			triMinZ = z1
		}
		if z2 < triMinZ {
			triMinZ = z2
		}
		triMinZ -= 3e-5
		if triMinZ < 0 {
			triMinZ = 0
		}

		s := float32(sign) * (-flipSign) // Matches sign(rawArea).
		de0dx, de0dy := -(y2-y1)*s, (x2-x1)*s
		de1dx, de1dy := -(y0-y2)*s, (x0-x2)*s
		de2dx, de2dy := -(y1-y0)*s, (x1-x0)*s
		thr0 := -0.5*(abs(de0dx)+abs(de0dy)) - 1e-4
		thr1 := -0.5*(abs(de1dx)+abs(de1dy)) - 1e-4
		thr2 := -0.5*(abs(de2dx)+abs(de2dy)) - 1e-4

		cx0 := float32(tx0) + 0.5
		cy0 := float32(ty0) + 0.5
		e0Row := de0dy*(cy0-y1) + de0dx*(cx0-x1)
		e1Row := de1dy*(cy0-y2) + de1dx*(cx0-x2)
		e2Row := de2dy*(cy0-y0) + de2dx*(cx0-x0)
		zRow := z0 + dzdx*(cx0-x0) + dzdy*(cy0-y0)

		clipWide := tx1-tx0 >= 6
		var inv0, inv1, inv2 float32
		if clipWide {
			if abs(de0dx) > 1e-5 {
				inv0 = 1.0 / de0dx
			}
			if abs(de1dx) > 1e-5 {
				inv1 = 1.0 / de1dx
			}
			if abs(de2dx) > 1e-5 {
				inv2 = 1.0 / de2dx
			}
		}

		if tx0 < gxMin {
			gxMin = tx0
		}
		if tx1 > gxMax {
			gxMax = tx1
		}
		if ty0 < gyMin {
			gyMin = ty0
		}
		if ty1 > gyMax {
			gyMax = ty1
		}

		for ty := ty0; ty <= ty1; ty++ {
			row := ty * occW
			rx0, rx1 := tx0, tx1
			e0, e1, e2, zc := e0Row, e1Row, e2Row, zRow
			if clipWide {
				// Tighten horizontal span [rx0, rx1] to cells where all three edge
				// functions can exceed thr0/thr1/thr2 (with 1-cell safety margin).
				emptyRow := false
				if inv0 != 0 {
					t := (thr0 - e0Row) * inv0
					if de0dx > 0 {
						if lo := tx0 + int(t) - 1; lo > rx0 {
							rx0 = lo
						}
					} else {
						if hi := tx0 + int(t) + 1; hi < rx1 {
							rx1 = hi
						}
					}
				} else if e0Row < thr0 {
					emptyRow = true
				}
				if !emptyRow && inv1 != 0 {
					t := (thr1 - e1Row) * inv1
					if de1dx > 0 {
						if lo := tx0 + int(t) - 1; lo > rx0 {
							rx0 = lo
						}
					} else {
						if hi := tx0 + int(t) + 1; hi < rx1 {
							rx1 = hi
						}
					}
				} else if e1Row < thr1 {
					emptyRow = true
				}
				if !emptyRow && inv2 != 0 {
					t := (thr2 - e2Row) * inv2
					if de2dx > 0 {
						if lo := tx0 + int(t) - 1; lo > rx0 {
							rx0 = lo
						}
					} else {
						if hi := tx0 + int(t) + 1; hi < rx1 {
							rx1 = hi
						}
					}
				} else if e2Row < thr2 {
					emptyRow = true
				}
				if emptyRow || rx0 > rx1 {
					e0Row += de0dy
					e1Row += de1dy
					e2Row += de2dy
					zRow += dzdy
					continue
				}
				if rx0 > tx0 {
					step := float32(rx0 - tx0)
					e0 += de0dx * step
					e1 += de1dx * step
					e2 += de2dx * step
					zc += dzdx * step
				}
			}

			for tx := rx0; tx <= rx1; tx++ {
				if e0 >= thr0 && e1 >= thr1 && e2 >= thr2 {
					cell := row + tx
					if sc.silStamp[cell] != silGen {
						upperZ := zc + halfCellSlope
						if upperZ > triMaxZ {
							upperZ = triMaxZ
						}
						if upperZ < 0 {
							upperZ = 0
						}
						lowerZ := zc - halfCellSlope
						if lowerZ < triMinZ {
							lowerZ = triMinZ
						}
						if lowerZ > 1.0 {
							lowerZ = 1.0
						}
						coversCenter := e0 >= -1e-4 && e1 >= -1e-4 && e2 >= -1e-4
						if sc.autoCovGen[cell] < touchTag {
							sc.autoMaxD[cell] = upperZ
							sc.autoMinD[cell] = lowerZ
							if coversCenter {
								sc.autoCovGen[cell] = covTag
							} else {
								sc.autoCovGen[cell] = touchTag
							}
						} else {
							if upperZ > sc.autoMaxD[cell] {
								sc.autoMaxD[cell] = upperZ
							}
							if lowerZ < sc.autoMinD[cell] {
								sc.autoMinD[cell] = lowerZ
							}
							if coversCenter {
								sc.autoCovGen[cell] = covTag
							}
						}
					}
				}
				e0 += de0dx
				e1 += de1dx
				e2 += de2dx
				zc += dzdx
			}
			e0Row += de0dy
			e1Row += de1dy
			e2Row += de2dy
			zRow += dzdy
		}
	}
	if gxMin > gxMax || gyMin > gyMax {
		return 0
	}
	m0Max := sc.maxMip[0]
	m0Min := sc.minMip[0]
	committed := 0
	for ty := gyMin; ty <= gyMax; ty++ {
		row := ty * occW
		silRow := sc.silStamp[row : row+occW]
		covRow := sc.autoCovGen[row : row+occW]
		aMaxRow := sc.autoMaxD[row : row+occW]
		aMinRow := sc.autoMinD[row : row+occW]
		mMaxRow := m0Max[row : row+occW]
		mMinRow := m0Min[row : row+occW]
		for tx := gxMin; tx <= gxMax; tx++ {
			if covRow[tx] == covTag && silRow[tx] != silGen {
				if aMaxRow[tx] < mMaxRow[tx] {
					mMaxRow[tx] = aMaxRow[tx]
					committed++
				}
				if aMinRow[tx] < mMinRow[tx] {
					mMinRow[tx] = aMinRow[tx]
				}
			}
		}
	}
	return committed
}

func (sc *OcclusionScratch) nextSilStampSafe() uint32 {
	if sc.silGen >= 0x3FFFFFFF {
		clear(sc.silStamp[:])
		clear(sc.autoCovGen[:])
		sc.silGen = 0
	}
	return sc.nextSilStamp()
}

// queryBoxHiZ projects local AABB [bMin, bMax] through clip, widens its screen
// footprint by padNDCX/padNDCY, and returns:
//   - occluded: true iff the box is strictly behind the conservative Hi-Z surface across every cell it overlaps
//   - skipChildren: true iff no sub-volume inside this box can be occluded (either
//     strictly in front of every occluder in its cells, or completely outside the
//     padded screen frustum)
func (sc *OcclusionScratch) queryBoxHiZ(clip *nt3dmath.Mat4, bMin, bMax nt3dmath.Vec3, padNDCX, padNDCY float32) (occluded, skipChildren bool) {
	dx := bMax.X - bMin.X
	dy := bMax.Y - bMin.Y
	dz := bMax.Z - bMin.Z

	// Unrolled 8-corner clip-space projection with early outcode reject before division.
	c0x := clip[0]*bMin.X + clip[4]*bMin.Y + clip[8]*bMin.Z + clip[12]
	c0y := clip[1]*bMin.X + clip[5]*bMin.Y + clip[9]*bMin.Z + clip[13]
	c0z := clip[2]*bMin.X + clip[6]*bMin.Y + clip[10]*bMin.Z + clip[14]
	c0w := clip[3]*bMin.X + clip[7]*bMin.Y + clip[11]*bMin.Z + clip[15]

	ux, uy, uz, uw := clip[0]*dx, clip[1]*dx, clip[2]*dx, clip[3]*dx
	vx, vy, vz, vw := clip[4]*dy, clip[5]*dy, clip[6]*dy, clip[7]*dy
	wx, wy, wz, ww := clip[8]*dz, clip[9]*dz, clip[10]*dz, clip[11]*dz

	c1x, c1y, c1z, c1w := c0x+ux, c0y+uy, c0z+uz, c0w+uw
	c2x, c2y, c2z, c2w := c0x+vx, c0y+vy, c0z+vz, c0w+vw
	c3x, c3y, c3z, c3w := c1x+vx, c1y+vy, c1z+vz, c1w+vw
	c4x, c4y, c4z, c4w := c0x+wx, c0y+wy, c0z+wz, c0w+ww
	c5x, c5y, c5z, c5w := c1x+wx, c1y+wy, c1z+wz, c1w+ww
	c6x, c6y, c6z, c6w := c2x+wx, c2y+wy, c2z+wz, c2w+ww
	c7x, c7y, c7z, c7w := c3x+wx, c3y+wy, c3z+wz, c3w+ww

	if c0w <= 1e-4 || c0z < 0 || c1w <= 1e-4 || c1z < 0 ||
		c2w <= 1e-4 || c2z < 0 || c3w <= 1e-4 || c3z < 0 ||
		c4w <= 1e-4 || c4z < 0 || c5w <= 1e-4 || c5z < 0 ||
		c6w <= 1e-4 || c6z < 0 || c7w <= 1e-4 || c7z < 0 {
		return false, false
	}

	// Quick clip-space frustum rejection before performing 8 perspective divisions:
	// an off-screen box cannot be occluded and neither can any cluster inside it.
	limX := 1.0 + padNDCX
	limY := 1.0 + padNDCY
	if (c0z > c0w && c1z > c1w && c2z > c2w && c3z > c3w && c4z > c4w && c5z > c5w && c6z > c6w && c7z > c7w) ||
		(c0x < -limX*c0w && c1x < -limX*c1w && c2x < -limX*c2w && c3x < -limX*c3w && c4x < -limX*c4w && c5x < -limX*c5w && c6x < -limX*c6w && c7x < -limX*c7w) ||
		(c0x > limX*c0w && c1x > limX*c1w && c2x > limX*c2w && c3x > limX*c3w && c4x > limX*c4w && c5x > limX*c5w && c6x > limX*c6w && c7x > limX*c7w) ||
		(c0y < -limY*c0w && c1y < -limY*c1w && c2y < -limY*c2w && c3y < -limY*c3w && c4y < -limY*c4w && c5y < -limY*c5w && c6y < -limY*c6w && c7y < -limY*c7w) ||
		(c0y > limY*c0w && c1y > limY*c1w && c2y > limY*c2w && c3y > limY*c3w && c4y > limY*c4w && c5y > limY*c5w && c6y > limY*c6w && c7y > limY*c7w) {
		return false, true
	}

	iw0 := 1.0 / c0w
	minX, minY, minZ := c0x*iw0, c0y*iw0, c0z*iw0
	maxX, maxY, maxZ := minX, minY, minZ

	iw1 := 1.0 / c1w
	if nx := c1x * iw1; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c1y * iw1; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c1z * iw1; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw2 := 1.0 / c2w
	if nx := c2x * iw2; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c2y * iw2; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c2z * iw2; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw3 := 1.0 / c3w
	if nx := c3x * iw3; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c3y * iw3; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c3z * iw3; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw4 := 1.0 / c4w
	if nx := c4x * iw4; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c4y * iw4; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c4z * iw4; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw5 := 1.0 / c5w
	if nx := c5x * iw5; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c5y * iw5; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c5z * iw5; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw6 := 1.0 / c6w
	if nx := c6x * iw6; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c6y * iw6; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c6z * iw6; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	iw7 := 1.0 / c7w
	if nx := c7x * iw7; nx < minX {
		minX = nx
	} else if nx > maxX {
		maxX = nx
	}
	if ny := c7y * iw7; ny < minY {
		minY = ny
	} else if ny > maxY {
		maxY = ny
	}
	if nz := c7z * iw7; nz < minZ {
		minZ = nz
	} else if nz > maxZ {
		maxZ = nz
	}

	testMinZ := minZ - 2.5e-5
	if testMinZ <= 0 {
		return false, false
	}

	fx0 := ((minX-padNDCX)+1.0)*0.5*occW - 1e-3
	fx1 := ((maxX+padNDCX)+1.0)*0.5*occW + 1e-3
	fy0 := (1.0-(maxY+padNDCY))*0.5*occH - 1e-3
	fy1 := (1.0-(minY-padNDCY))*0.5*occH + 1e-3

	tx0 := clampFloorMin0(fx0)
	tx1 := clampFloorMax(fx1, occW-1)
	ty0 := clampFloorMin0(fy0)
	ty1 := clampFloorMax(fy1, occH-1)
	if tx0 > tx1 || ty0 > ty1 {
		return false, true
	}

	span := tx1 - tx0 + 1
	if hSpan := ty1 - ty0 + 1; hSpan > span {
		span = hSpan
	}
	lvl := 0
	for lvl+1 < occMips && (span>>(lvl+1)) >= 4 {
		lvl++
	}

	occ, front := sc.queryHiZLevel(lvl, tx0, tx1, ty0, ty1, testMinZ, maxZ)
	if !occ && !front && lvl > 0 {
		fineL := lvl - 1
		if ((tx1>>fineL)-(tx0>>fineL)+1)*((ty1>>fineL)-(ty0>>fineL)+1) <= 36 {
			occ2, front2 := sc.queryHiZLevel(fineL, tx0, tx1, ty0, ty1, testMinZ, maxZ)
			occ = occ2
			front = front || front2
		}
	}
	return occ, front
}

func (sc *OcclusionScratch) queryHiZLevel(l, tx0, tx1, ty0, ty1 int, testMinZ, maxZ float32) (occ, front bool) {
	mx0, mx1 := tx0>>l, tx1>>l
	my0, my1 := ty0>>l, ty1>>l
	mw := sc.mipW[l]
	mMax := sc.maxMip[l]
	mMin := sc.minMip[l]
	occ = true
	front = maxZ <= 1.0
	for y := my0; y <= my1; y++ {
		row := y * mw
		for x := mx0; x <= mx1; x++ {
			if testMinZ <= mMax[row+x] {
				occ = false
			}
			if front && maxZ > mMin[row+x] {
				front = false
			}
			if !occ && !front {
				return false, false
			}
		}
	}
	return occ, front
}

func outlineOverhangPixels(g *Geometry) float32 {
	r := g.maxOutlineWidth()
	if r <= 0 {
		return 0
	}
	if g.Outline.Units == WorldUnits {
		r = 32
	}
	return r + 1
}

func drawCanOcclude(d *Draw) bool {
	if d.Hidden || len(d.Clip) > 0 {
		return false
	}
	g := &d.Geometry
	if g.Billboard != nil || g.Volume != nil || g.GPUBoxes != nil || g.GPUPoints != nil {
		return false
	}
	return !materialForbidsOccluders(g.Material)
}

func drawCanAutoClusterOcclude(d *Draw) bool {
	if !drawCanOcclude(d) {
		return false
	}
	g := &d.Geometry
	if g.Displacement != nil || d.state.posed != nil || d.indexCount() < 3 {
		return false
	}
	if d.state.meshClusters == nil && len(g.Vertices) > 0 && len(g.Indices) >= 3 {
		// Manual Draw constructed without Scene.SetGeometry / NewSharedGeometry.
		d.state.meshClusters = buildMeshClusters(g)
	}
	cset := d.state.meshClusters
	return cset != nil && len(cset.positions) > 0 && len(cset.triVerts) >= 3
}

func drawNeverOccludee(d *Draw) bool {
	if d.OnTop && (d.lineCount() > 0 || d.arrowCount() > 0 || (d.pointCount() > 0 && d.Geometry.PointStyle.Shape != GaussianPoint)) {
		return true
	}
	if m := d.Geometry.Material; m != nil && m.holdout() && m.Holdout.DepthOffset > 0 {
		return true
	}
	return false
}

func drawCanCastShadow(d *Draw) bool {
	if d.boxCount() > 0 || d.Geometry.GPUBoxes != nil {
		return true
	}
	return d.indexCount() >= 3 && !d.transparent() && !d.transmitting()
}

type clippedScreenBox struct {
	cx0, cy0, cx1, cy1 float32
	minZ               float32
	wMin, wMax         float32
	frontFrac          float32
	straddles          bool
}

func clipPolyPlane(in []occClipVert, dst []occClipVert, eval func(occClipVert) float32) []occClipVert {
	if len(in) < 3 {
		return dst[:0]
	}
	out := dst[:0]
	prev := in[len(in)-1]
	prevVal := eval(prev)
	prevIn := prevVal >= 0
	for _, cur := range in {
		curVal := eval(cur)
		curIn := curVal >= 0
		if curIn != prevIn {
			denom := prevVal - curVal
			if denom != 0 {
				t := prevVal / denom
				out = append(out, occClipVert{
					x: prev.x + t*(cur.x-prev.x),
					y: prev.y + t*(cur.y-prev.y),
					z: prev.z + t*(cur.z-prev.z),
					w: prev.w + t*(cur.w-prev.w),
				})
			}
		}
		if curIn {
			out = append(out, cur)
		}
		prev, prevVal, prevIn = cur, curVal, curIn
	}
	return out
}

// occluderScreenBox projects b through clip and, when b crosses the near plane,
// clips b's faces against the active frustum planes (z >= 0, w >= 1e-3,
// -w <= x <= w, -w <= y <= w) so behind-camera and off-screen parts (such as
// terrain strips running underneath a street camera) never inflate its screen
// area, nearZ, or depth range.
func occluderScreenBox(clip *nt3dmath.Mat4, b nt3dmath.AABB) (res clippedScreenBox, ok bool) {
	dx, dy, dz := b.Max.X-b.Min.X, b.Max.Y-b.Min.Y, b.Max.Z-b.Min.Z
	c0x := clip[0]*b.Min.X + clip[4]*b.Min.Y + clip[8]*b.Min.Z + clip[12]
	c0y := clip[1]*b.Min.X + clip[5]*b.Min.Y + clip[9]*b.Min.Z + clip[13]
	c0z := clip[2]*b.Min.X + clip[6]*b.Min.Y + clip[10]*b.Min.Z + clip[14]
	c0w := clip[3]*b.Min.X + clip[7]*b.Min.Y + clip[11]*b.Min.Z + clip[15]
	ux, uy, uz, uw := clip[0]*dx, clip[1]*dx, clip[2]*dx, clip[3]*dx
	vx, vy, vz, vw := clip[4]*dy, clip[5]*dy, clip[6]*dy, clip[7]*dy
	wx, wy, wz, ww := clip[8]*dz, clip[9]*dz, clip[10]*dz, clip[11]*dz

	var cv [8]occClipVert
	cv[0] = occClipVert{c0x, c0y, c0z, c0w}
	cv[1] = occClipVert{c0x + ux, c0y + uy, c0z + uz, c0w + uw}
	cv[2] = occClipVert{c0x + vx, c0y + vy, c0z + vz, c0w + vw}
	cv[3] = occClipVert{cv[1].x + vx, cv[1].y + vy, cv[1].z + vz, cv[1].w + vw}
	cv[4] = occClipVert{c0x + wx, c0y + wy, c0z + wz, c0w + ww}
	cv[5] = occClipVert{cv[1].x + wx, cv[1].y + wy, cv[1].z + wz, cv[1].w + ww}
	cv[6] = occClipVert{cv[2].x + wx, cv[2].y + wy, cv[2].z + wz, cv[2].w + ww}
	cv[7] = occClipVert{cv[3].x + wx, cv[3].y + wy, cv[3].z + wz, cv[3].w + ww}

	allOut := uint8(0x7F) // bits: 0:z<0, 1:w<1e-3, 2:x<-w, 3:x>w, 4:y<-w, 5:y>w, 6:z>w
	anyOut := uint8(0)
	rawMinW, rawMaxW := c0w, c0w
	for i := range 8 {
		c := cv[i]
		if c.w < rawMinW {
			rawMinW = c.w
		} else if c.w > rawMaxW {
			rawMaxW = c.w
		}
		var out uint8
		if c.z < 0 {
			out |= 1 << 0
		}
		if c.w < 1e-3 {
			out |= 1 << 1
		}
		if c.x < -c.w {
			out |= 1 << 2
		}
		if c.x > c.w {
			out |= 1 << 3
		}
		if c.y < -c.w {
			out |= 1 << 4
		}
		if c.y > c.w {
			out |= 1 << 5
		}
		if c.z > c.w {
			out |= 1 << 6
		}
		allOut &= out
		anyOut |= out
	}
	if allOut != 0 {
		return res, false
	}

	if anyOut&0x03 == 0 {
		// Fast path: all 8 corners lie in front of the near plane (w >= 1e-3, z >= 0),
		// so perspective division is convex and clamping NDC to [-1, 1] needs no face clipping.
		iw0 := 1.0 / cv[0].w
		minX, minY, minZ := cv[0].x*iw0, cv[0].y*iw0, cv[0].z*iw0
		maxX, maxY := minX, minY
		for i := 1; i < 8; i++ {
			c := cv[i]
			invW := 1.0 / c.w
			if nx := c.x * invW; nx < minX {
				minX = nx
			} else if nx > maxX {
				maxX = nx
			}
			if ny := c.y * invW; ny < minY {
				minY = ny
			} else if ny > maxY {
				maxY = ny
			}
			if nz := c.z * invW; nz < minZ {
				minZ = nz
			}
		}
		cx0, cx1 := fmax32(-1.0, minX), fmin32(1.0, maxX)
		cy0, cy1 := fmax32(-1.0, minY), fmin32(1.0, maxY)
		if cx1 <= cx0 || cy1 <= cy0 {
			return res, false
		}
		frontFrac := float32(1.0)
		if anyOut&0x3C != 0 {
			rawArea := fmax32(1e-5, (maxX-minX)*(maxY-minY))
			visArea := (cx1 - cx0) * (cy1 - cy0)
			frontFrac = fmin32(1.0, fmax32(0.05, visArea/rawArea))
		}
		return clippedScreenBox{
			cx0: cx0, cy0: cy0, cx1: cx1, cy1: cy1,
			minZ: fmax32(0.0, minZ), wMin: fmax32(1e-3, rawMinW), wMax: fmax32(1e-3, rawMaxW),
			frontFrac: frontFrac, straddles: false,
		}, true
	}

	return occluderScreenBoxStraddling(&cv, anyOut, rawMinW, rawMaxW)
}

func occluderScreenBoxStraddling(cv *[8]occClipVert, anyOut uint8, rawMinW, rawMaxW float32) (res clippedScreenBox, ok bool) {
	minX, maxX := float32(1.0), float32(-1.0)
	minY, maxY := float32(1.0), float32(-1.0)
	minZ := float32(1.0)
	wMin, wMax := float32(1e30), float32(0)
	anyVert := false

	var bufA, bufB [16]occClipVert
	for f := range 6 {
		fv := boxFaceVerts[f]
		poly := append(bufA[:0], cv[fv[0]], cv[fv[1]], cv[fv[2]], cv[fv[3]])
		dst := bufB[:]
		nextDst := func(next []occClipVert) ([]occClipVert, []occClipVert) {
			if len(next) > 0 && &next[0] == &bufB[0] {
				return next, bufA[:]
			}
			return next, bufB[:]
		}
		if anyOut&(1<<0) != 0 {
			poly, dst = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.z }))
		}
		if anyOut&(1<<1) != 0 {
			poly, dst = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.w - 1e-3 }))
		}
		if anyOut&(1<<2) != 0 {
			poly, dst = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.x + v.w }))
		}
		if anyOut&(1<<3) != 0 {
			poly, dst = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.w - v.x }))
		}
		if anyOut&(1<<4) != 0 {
			poly, dst = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.y + v.w }))
		}
		if anyOut&(1<<5) != 0 {
			poly, _ = nextDst(clipPolyPlane(poly, dst, func(v occClipVert) float32 { return v.w - v.y }))
		}
		for _, c := range poly {
			if c.w <= 1e-4 {
				continue
			}
			anyVert = true
			invW := 1.0 / c.w
			nx := fmin32(1.0, fmax32(-1.0, c.x*invW))
			ny := fmin32(1.0, fmax32(-1.0, c.y*invW))
			nz := fmax32(0.0, c.z*invW)
			if nx < minX {
				minX = nx
			}
			if nx > maxX {
				maxX = nx
			}
			if ny < minY {
				minY = ny
			}
			if ny > maxY {
				maxY = ny
			}
			if nz < minZ {
				minZ = nz
			}
			if c.w < wMin {
				wMin = c.w
			}
			if c.w > wMax {
				wMax = c.w
			}
		}
	}
	if !anyVert || maxX <= minX || maxY <= minY {
		return res, false
	}
	frontFrac := float32(1.0)
	if rawSpan := rawMaxW - rawMinW; rawSpan > 1e-3 {
		visSpan := fmax32(0.0, fmin32(wMax, rawMaxW)-fmax32(wMin, rawMinW))
		frontFrac = fmin32(1.0, fmax32(0.05, visSpan/rawSpan))
	}
	return clippedScreenBox{
		cx0: minX, cy0: minY, cx1: maxX, cy1: maxY,
		minZ: minZ, wMin: fmax32(1e-3, wMin), wMax: fmax32(1e-3, wMax),
		frontFrac: frontFrac, straddles: true,
	}, true
}

func occluderScreenScore(clip *nt3dmath.Mat4, b nt3dmath.AABB) (nearZ, score float32, straddles, ok bool) {
	sb, ok := occluderScreenBox(clip, b)
	if !ok {
		return 0, 0, false, false
	}
	area := (sb.cx1 - sb.cx0) * (sb.cy1 - sb.cy0) // Max screen NDC area is 4.0.
	// Require each occluder to cover at least ~3x3 cells of the 128x72 grid (~0.004 of NDC area 4.0),
	// so high wide views (1,700 m up, where individual buildings are tiny) exit in microseconds!
	if area < 0.0045 {
		return 0, 0, false, false
	}
	return sb.minZ, area / (0.04 + sb.minZ), sb.straddles, true
}

func computeClipAreaCoeffs(clip *nt3dmath.Mat4) clipAreaCoeffs {
	r0 := nt3dmath.Vec3{X: clip[0], Y: clip[4], Z: clip[8]}
	r1 := nt3dmath.Vec3{X: clip[1], Y: clip[5], Z: clip[9]}
	r3 := nt3dmath.Vec3{X: clip[3], Y: clip[7], Z: clip[11]}
	c01 := r0.Cross(r1)
	c31 := r3.Cross(r1)
	c03 := r0.Cross(r3)
	return clipAreaCoeffs{
		c01: c01,
		c31: c31,
		c03: c03,
		maxCr: nt3dmath.Vec3{
			X: abs(c01.X) + abs(c31.X) + abs(c03.X),
			Y: abs(c01.Y) + abs(c31.Y) + abs(c03.Y),
			Z: abs(c01.Z) + abs(c31.Z) + abs(c03.Z),
		},
	}
}

// autoClusterScreenScore scores an automatic mesh cluster using both its
// frustum-clipped screen box and its Cauchy-Binet view-projected 3D surface
// area, filtering out grazing horizontal ground strips and narrow open ribbons
// (< ~1.6 Hi-Z cells thick) whose boundary edges poison all cells they touch.
func autoClusterScreenScore(clip *nt3dmath.Mat4, coeffs *clipAreaCoeffs, cl *meshCluster) (nearZ, score float32, straddles, ok bool) {
	sb, ok := occluderScreenBox(clip, cl.bounds)
	if !ok {
		return 0, 0, false, false
	}
	cellsW := (sb.cx1 - sb.cx0) * (0.5 * occW)
	cellsH := (sb.cy1 - sb.cy0) * (0.5 * occH)
	if cellsW < 2.1 || cellsH < 2.1 {
		return 0, 0, false, false
	}
	xm := 0.5 * (sb.cx0 + sb.cx1)
	ym := 0.5 * (sb.cy0 + sb.cy1)
	crX := coeffs.c01.X - xm*coeffs.c31.X - ym*coeffs.c03.X
	crY := coeffs.c01.Y - xm*coeffs.c31.Y - ym*coeffs.c03.Y
	crZ := coeffs.c01.Z - xm*coeffs.c31.Z - ym*coeffs.c03.Z
	denom := fmax32(1e-4, sb.wMin*sb.wMax)
	ndcSurf := sb.frontFrac * (abs(crX)*cl.projArea.X + abs(crY)*cl.projArea.Y + abs(crZ)*cl.projArea.Z) / denom

	boxCells := cellsW * cellsH
	effCells := fmin32(boxCells, ndcSurf*(occW*occH*0.25))
	if effCells < 8.0 {
		return 0, 0, false, false
	}
	diagCells := float32(math.Sqrt(float64(cellsW*cellsW + cellsH*cellsH)))
	if effCells < 1.55*diagCells {
		return 0, 0, false, false
	}
	interiorCells := effCells - 1.4*diagCells
	if interiorCells <= 2.0 {
		return 0, 0, false, false
	}
	areaNDC := interiorCells * (4.0 / (occW * occH))
	score = areaNDC / (0.05 + sb.minZ)
	if sb.straddles {
		score *= 0.45
	}
	return sb.minZ, score, sb.straddles, true
}

func includeLightSpaceBox(dst *nt3dmath.AABB, b nt3dmath.AABB, right, up, forward nt3dmath.Vec3) {
	for _, x := range [2]float32{b.Min.X, b.Max.X} {
		for _, y := range [2]float32{b.Min.Y, b.Max.Y} {
			for _, z := range [2]float32{b.Min.Z, b.Max.Z} {
				p := nt3dmath.Vec3{X: x, Y: y, Z: z}
				dst.Include(nt3dmath.Vec3{X: p.Dot(right), Y: p.Dot(up), Z: p.Dot(forward)})
			}
		}
	}
}

// applyFrameOcclusion culls draws and sub-mesh triangle clusters hidden behind
// nearer opaque occluders from f.Matrix, preserving shadow casters that can
// shadow visible receivers and recording exact fitShadow bounds for omitted
// camera-occluded draws.
func applyFrameOcclusion(f *Frame, opts FrameOptions) {
	if len(f.Draws) < 2 || f.Width < 1 || f.Height < 1 {
		return
	}
	sc := opts.OcclusionScratch
	if sc == nil {
		sc = &OcclusionScratch{}
	}
	invW, invH := 2/float32(f.Width), 2/float32(f.Height)

	// Step 1: Collect candidate coarse occluders (and automatic mesh-cluster / box
	// occluders for draws without explicit Occluders) from in-frustum visible draws.
	sc.coarseCands = sc.coarseCands[:0]
	sc.autoCands = sc.autoCands[:0]
	if cap(sc.drawInfo) < len(f.Draws) {
		sc.drawInfo = make([]occDrawState, len(f.Draws))
	} else {
		sc.drawInfo = sc.drawInfo[:len(f.Draws)]
		clear(sc.drawInfo)
	}

	hasExplicitOccluderDraws := false
	hasAutoClusterDraws := false
	for i := range f.Draws {
		d := &f.Draws[i]
		if d.Hidden {
			continue
		}
		g := &d.Geometry
		world := d.world()
		clip := f.Matrix.Mul(world)
		if g.Bounds.IsValid() && !opts.SkipCulled {
			pad := overhang(g, &d.state)
			if clip.Outside(g.Bounds.Min, g.Bounds.Max, pad*invW, pad*invH) {
				continue
			}
		}
		sc.drawInfo[i].clip = clip
		sc.drawInfo[i].inFrustum = true
		if !drawCanOcclude(d) {
			continue
		}
		if occs := d.state.occluders; len(occs) > 0 {
			hasExplicitOccluderDraws = true
			for oi := range occs {
				nearZ, score, straddles, ok := occluderScreenScore(&clip, occs[oi].bounds)
				if ok {
					sc.coarseCands = append(sc.coarseCands, occluderCand{
						drawIdx:   i,
						occIdx:    oi,
						kind:      occKindStored,
						nearZ:     nearZ,
						score:     score,
						straddles: straddles,
					})
				}
			}
			continue
		}
		if len(g.Occluders) > 0 {
			hasExplicitOccluderDraws = true
			// Manual Draw without prepared geometryState.occluders.
			d.state.occluders = compileOccluders(g.Occluders)
			for oi := range d.state.occluders {
				nearZ, score, straddles, ok := occluderScreenScore(&clip, d.state.occluders[oi].bounds)
				if ok {
					sc.coarseCands = append(sc.coarseCands, occluderCand{
						drawIdx:   i,
						occIdx:    oi,
						kind:      occKindStored,
						nearZ:     nearZ,
						score:     score,
						straddles: straddles,
					})
				}
			}
			continue
		}
		for bi, box := range g.Boxes {
			var bb nt3dmath.AABB
			bb.Include(box.Min)
			bb.Include(box.Min.Add(box.Size))
			nearZ, score, straddles, ok := occluderScreenScore(&clip, bb)
			if ok {
				sc.coarseCands = append(sc.coarseCands, occluderCand{
					drawIdx:   i,
					occIdx:    bi,
					kind:      occKindBox,
					nearZ:     nearZ,
					score:     score,
					straddles: straddles,
				})
			}
		}
		if drawCanAutoClusterOcclude(d) {
			hasAutoClusterDraws = true
		}
	}

	// When explicit Occluders are present on scene geometry and none is large/near
	// enough to pass the solid-angle screen filter (e.g. a 1,700 m high wide view),
	// skip falling back to an unannotated ground plane.
	if hasExplicitOccluderDraws && len(sc.coarseCands) == 0 {
		return
	}
	if len(sc.coarseCands) == 0 && !hasAutoClusterDraws {
		return
	}

	collectAutoCandidates := func() (earlyExit bool) {
		const minEffNDC = 8.0 / (occW * occH * 0.25)
		sc.autoDrawOrder = sc.autoDrawOrder[:0]
		for i := range f.Draws {
			if !sc.drawInfo[i].inFrustum {
				continue
			}
			d := &f.Draws[i]
			if len(d.state.occluders) > 0 || !drawCanAutoClusterOcclude(d) {
				continue
			}
			cset := d.state.meshClusters
			clip := sc.drawInfo[i].clip
			coeffs := computeClipAreaCoeffs(&clip)
			nearZ := float32(0)
			maxScore := float32(1e9)
			straddles := true
			if g := &d.Geometry; g.Bounds.IsValid() {
				dsb, ok := occluderScreenBox(&clip, g.Bounds)
				if !ok {
					continue
				}
				if (dsb.cx1-dsb.cx0)*(0.5*occW) < 2.1 || (dsb.cy1-dsb.cy0)*(0.5*occH) < 2.1 {
					continue
				}
				nearZ = dsb.minZ
				straddles = dsb.straddles
				if !dsb.straddles {
					maxSurf := (coeffs.maxCr.X*cset.maxProj.X + coeffs.maxCr.Y*cset.maxProj.Y + coeffs.maxCr.Z*cset.maxProj.Z) / fmax32(1e-4, dsb.wMin*dsb.wMin)
					if maxSurf < minEffNDC {
						continue
					}
					maxScore = fmin32(4.0, maxSurf) / (0.05 + dsb.minZ)
					if maxScore < 0.015 {
						continue
					}
				}
			}
			sc.autoDrawOrder = append(sc.autoDrawOrder, autoDrawCand{
				drawIdx:   i,
				nearZ:     nearZ,
				maxScore:  maxScore,
				straddles: straddles,
				coeffs:    coeffs,
			})
		}
		if len(sc.autoDrawOrder) > 1 {
			slices.SortFunc(sc.autoDrawOrder, func(a, b autoDrawCand) int {
				return cmp.Compare(a.nearZ, b.nearZ)
			})
		}

		// Track the 48th-highest non-straddling candidate score so distant draws and
		// superClusters whose theoretical maximum score cannot enter the top batch
		// are skipped without projecting their individual clusters.
		var topScores [maxAutoOccluders]float32
		topCount := 0
		minTopIdx := 0
		minTopScore := float32(0)
		recordNonStradScore := func(score float32) {
			if topCount < maxAutoOccluders {
				topScores[topCount] = score
				if topCount == 0 || score < minTopScore {
					minTopScore = score
					minTopIdx = topCount
				}
				topCount++
				return
			}
			if score <= minTopScore {
				return
			}
			topScores[minTopIdx] = score
			minTopScore = topScores[0]
			minTopIdx = 0
			for k := 1; k < maxAutoOccluders; k++ {
				if topScores[k] < minTopScore {
					minTopScore = topScores[k]
					minTopIdx = k
				}
			}
		}

		for di := range sc.autoDrawOrder {
			dr := &sc.autoDrawOrder[di]
			if !dr.straddles && topCount >= maxAutoOccluders && dr.maxScore <= minTopScore {
				continue
			}
			i := dr.drawIdx
			d := &f.Draws[i]
			clip := sc.drawInfo[i].clip
			cset := d.state.meshClusters
			nClusters := len(cset.clusters)
			if len(cset.superClusters) == 0 {
				continue
			}
			for si, sb := range cset.superClusters {
				cStart := si * superClusterSize
				cEnd := min(nClusters, cStart+superClusterSize)
				if cEnd-cStart > 1 {
					ssb, ok := occluderScreenBox(&clip, sb)
					if !ok {
						continue
					}
					if (ssb.cx1-ssb.cx0)*(0.5*occW) < 2.1 || (ssb.cy1-ssb.cy0)*(0.5*occH) < 2.1 {
						continue
					}
					if !ssb.straddles {
						smp := cset.superMaxProj[si]
						maxSurf := (dr.coeffs.maxCr.X*smp.X + dr.coeffs.maxCr.Y*smp.Y + dr.coeffs.maxCr.Z*smp.Z) / fmax32(1e-4, ssb.wMin*ssb.wMin)
						if maxSurf < minEffNDC {
							continue
						}
						maxScore := fmin32(4.0, maxSurf) / (0.05 + ssb.minZ)
						if maxScore < 0.015 || (topCount >= maxAutoOccluders && maxScore <= minTopScore) {
							continue
						}
					}
				}
				for ci := cStart; ci < cEnd; ci++ {
					nearZ, score, straddles, ok := autoClusterScreenScore(&clip, &dr.coeffs, &cset.clusters[ci])
					if ok && score >= 0.015 {
						sc.autoCands = append(sc.autoCands, occluderCand{
							drawIdx:   i,
							occIdx:    ci,
							kind:      occKindCluster,
							nearZ:     nearZ,
							score:     score,
							straddles: straddles,
						})
						if !straddles {
							recordNonStradScore(score)
						}
					}
				}
			}
		}
		// If only a single draw contributed automatic cluster candidates (such as a
		// flat ground slab beneath an aerial view), check whether any other draw in
		// view actually lies below that ground slab away from f.Eye; if not, nothing
		// can be occluded by it.
		if len(sc.coarseCands) == 0 && len(sc.autoCands) > 0 && len(sc.autoCands) <= 4 {
			onlyDraw := sc.autoCands[0].drawIdx
			sameDraw := true
			for k := 1; k < len(sc.autoCands); k++ {
				if sc.autoCands[k].drawIdx != onlyDraw {
					sameDraw = false
					break
				}
			}
			if sameDraw && f.Draws[onlyDraw].Geometry.Bounds.IsValid() {
				gb := f.Draws[onlyDraw].Geometry.Bounds.Transformed(f.Draws[onlyDraw].world())
				if f.Eye.Z > gb.Max.Z {
					anythingBelow := false
					for i := range f.Draws {
						if i == onlyDraw || !sc.drawInfo[i].inFrustum || !f.Draws[i].Geometry.Bounds.IsValid() {
							continue
						}
						ob := f.Draws[i].Geometry.Bounds.Transformed(f.Draws[i].world())
						if ob.Min.Z < gb.Max.Z-0.05 {
							anythingBelow = true
							break
						}
					}
					if !anythingBelow {
						return true
					}
				}
			}
		}
		return len(sc.coarseCands) == 0 && len(sc.autoCands) == 0
	}

	// Step 2: Select top occluders by screen solid-angle/proximity score, then
	// rasterize front-to-back into the 128x72 Dual-Hi-Z buffer (skipping occluders
	// already hidden behind nearer rasterized occluders!).
	hiZReady := false
	ensureHiZ := func() {
		if !hiZReady {
			sc.resetHiZ()
			sc.silGen = sc.nextSilStampSafe() - 1 // Ensure silGen will not overflow 31 bits during this frame.
			hiZReady = true
		}
	}

	rasterBatch := func(batch []occluderCand, maxUseful int, startUseful, startCells int) (useful, cells int) {
		useful, cells = startUseful, startCells
		lastMipCells := startCells
		slices.SortFunc(batch, func(a, b occluderCand) int {
			return cmp.Compare(a.nearZ, b.nearZ)
		})
		for idx, cand := range batch {
			if useful >= maxUseful || (useful >= 24 && cells >= 4800) {
				break
			}
			d := &f.Draws[cand.drawIdx]
			world := d.world()
			clip := sc.drawInfo[cand.drawIdx].clip
			flipSign := float32(-1.0)
			if world.Determinant3() < 0 {
				flipSign = 1.0
			}
			if idx > 0 && idx%16 == 0 && cells > lastMipCells+64 {
				sc.buildHiZMips()
				lastMipCells = cells
			}
			committed := 0
			switch cand.kind {
			case occKindStored:
				occ := &d.state.occluders[cand.occIdx]
				if lastMipCells > 0 && !cand.straddles {
					if hidden, _ := sc.queryBoxHiZ(&clip, occ.bounds.Min, occ.bounds.Max, 0, 0); hidden {
						continue
					}
				}
				if occ.isBox {
					committed = sc.rasterConvexBox(clip, occ.bounds, flipSign)
				} else {
					committed = sc.rasterConvexPrism(clip, occ.footprint, occ.minZ, occ.maxZ, flipSign)
				}
			case occKindBox:
				box := d.Geometry.Boxes[cand.occIdx]
				var bb nt3dmath.AABB
				bb.Include(box.Min)
				bb.Include(box.Min.Add(box.Size))
				if lastMipCells > 0 && !cand.straddles {
					if hidden, _ := sc.queryBoxHiZ(&clip, bb.Min, bb.Max, 0, 0); hidden {
						continue
					}
				}
				committed = sc.rasterConvexBox(clip, bb, flipSign)
			case occKindCluster:
				cset := d.state.meshClusters
				cl := &cset.clusters[cand.occIdx]
				if lastMipCells > 0 && !cand.straddles {
					if hidden, _ := sc.queryBoxHiZ(&clip, cl.bounds.Min, cl.bounds.Max, 0, 0); hidden {
						continue
					}
				}
				committed = sc.rasterAutoCluster(&clip, cset, cl, d.Geometry.Material.doubleSided(), flipSign)
			}
			cells += committed
			if committed >= 2 {
				useful++
			}
		}
		return useful, cells
	}

	rasterList := func(list []occluderCand, capCount int, capStraddlers bool) (useful, cells int) {
		if len(list) == 0 || capCount <= 0 {
			return 0, 0
		}
		if len(list) > capCount {
			slices.SortFunc(list, func(a, b occluderCand) int {
				return cmp.Compare(b.score, a.score)
			})
			// Prevent near-plane straddlers from monopolizing the first batch ahead
			// of clean foreground wall clusters.
			if capStraddlers {
				maxStrad := max(4, capCount/4)
				stradSeen := 0
				for i := 0; i < capCount; i++ {
					if !list[i].straddles {
						continue
					}
					stradSeen++
					if stradSeen <= maxStrad {
						continue
					}
					// Swap excess straddler with the highest-scoring non-straddler past capCount.
					swapped := false
					for j := capCount; j < len(list); j++ {
						if !list[j].straddles {
							list[i], list[j] = list[j], list[i]
							swapped = true
							break
						}
					}
					if !swapped {
						break
					}
				}
			}
		}
		firstEnd := min(len(list), capCount)
		useful, cells = rasterBatch(list[:firstEnd], capCount, 0, 0)
		// Fall through to a second batch when the primary batch committed few cells
		// (for example, open-edged ribbons or overlapping fragments).
		if useful < capCount/2 && cells < 3200 && len(list) > firstEnd {
			sc.buildHiZMips()
			secondEnd := min(len(list), firstEnd+capCount)
			useful, cells = rasterBatch(list[firstEnd:secondEnd], capCount, useful, cells)
		}
		return useful, cells
	}

	usefulWritten, totalCommitted := 0, 0
	if len(sc.coarseCands) > 0 {
		ensureHiZ()
		usefulWritten, totalCommitted = rasterList(sc.coarseCands, maxCoarseOccluders, false)
	}
	if usefulWritten < 4 && hasAutoClusterDraws {
		if collectAutoCandidates() {
			return
		}
		if len(sc.autoCands) > 0 {
			ensureHiZ()
			u2, c2 := rasterList(sc.autoCands, maxAutoOccluders-usefulWritten, true)
			usefulWritten += u2
			totalCommitted += c2
		}
	}
	if totalCommitted == 0 {
		return
	}
	sc.buildHiZMips()

	// Step 3: Count visible SharedGeometry occurrences so multi-instance
	// SharedGeometry draws preserve hardware instancing (whole-instance culled,
	// never shattered into separate per-instance span buffers).
	if sc.sharedCount == nil {
		sc.sharedCount = make(map[uint64]int, 32)
	} else {
		clear(sc.sharedCount)
	}
	for i := range f.Draws {
		if sc.drawInfo[i].inFrustum && f.Draws[i].Shared != 0 {
			sc.sharedCount[f.Draws[i].Shared]++
		}
	}

	// Step 4: Test every in-frustum occludee draw (whole-draw bounds first, then
	// 2-level superCluster -> meshCluster hierarchy on multi-cluster meshes).
	sc.spanArena = sc.spanArena[:0]
	var stats occlusionStats
	anyDrawOccluded := false

	for i := range f.Draws {
		if !sc.drawInfo[i].inFrustum {
			continue
		}
		d := &f.Draws[i]
		g := &d.Geometry
		if !g.Bounds.IsValid() || !d.hasPrimitives() || drawNeverOccludee(d) {
			continue
		}
		clip := sc.drawInfo[i].clip
		pad := overhang(g, &d.state)
		padX, padY := pad*invW, pad*invH

		stats.occlusionTested++
		wholeOcc, wholeFront := sc.queryBoxHiZ(&clip, g.Bounds.Min, g.Bounds.Max, padX, padY)
		if wholeOcc {
			sc.drawInfo[i].cameraOccluded = true
			d.state.cameraOccluded = true
			anyDrawOccluded = true
			stats.occludedDraws++
			stats.occludedTriangles += d.triangles()
			if cset := d.state.meshClusters; cset != nil {
				stats.occludedClusters += len(cset.clusters)
			} else {
				stats.occludedClusters++
			}
			continue
		}
		if wholeFront {
			continue // Whole draw lies strictly in front of all occluders in its screen footprint!
		}

		// Sub-node cluster test for unposed indexed meshes with >= 2 clusters,
		// skipping multi-instance SharedGeometry so hardware instancing stays 1 draw call.
		cset := d.state.meshClusters
		if cset == nil || len(cset.clusters) < 2 || d.state.posed != nil || (d.Shared != 0 && sc.sharedCount[d.Shared] > 1) {
			continue
		}
		outPad := outlineOverhangPixels(g)
		cPadX, cPadY := outPad*invW, outPad*invH
		dispPad := g.Displacement.MaxDisplacement()

		sc.tempSpans = sc.tempSpans[:0]
		culledInDraw := 0
		culledTrisInDraw := 0
		nClusters := len(cset.clusters)

		for si, sb := range cset.superClusters {
			if dispPad > 0 {
				sb = padGeometryBounds(sb, true, dispPad)
			}
			cStart := si * superClusterSize
			cEnd := min(nClusters, cStart+superClusterSize)
			stats.occlusionTested++
			sOcc, sFront := sc.queryBoxHiZ(&clip, sb.Min, sb.Max, cPadX, cPadY)
			if sOcc {
				culledInDraw += cEnd - cStart
				for ci := cStart; ci < cEnd; ci++ {
					culledTrisInDraw += int(cset.clusters[ci].triCount)
				}
				continue
			}
			if sFront {
				first := cset.clusters[cStart].firstTri
				last := &cset.clusters[cEnd-1]
				sc.tempSpans = appendMergedClusterSpan(sc.tempSpans, first, (last.firstTri+last.triCount)-first)
				continue
			}
			for ci := cStart; ci < cEnd; ci++ {
				cl := &cset.clusters[ci]
				cb := cl.bounds
				if dispPad > 0 {
					cb = padGeometryBounds(cb, true, dispPad)
				}
				stats.occlusionTested++
				cOcc, _ := sc.queryBoxHiZ(&clip, cb.Min, cb.Max, cPadX, cPadY)
				if cOcc {
					culledInDraw++
					culledTrisInDraw += int(cl.triCount)
				} else {
					sc.tempSpans = appendMergedClusterSpan(sc.tempSpans, cl.firstTri, cl.triCount)
				}
			}
		}

		if culledInDraw == 0 {
			continue
		}
		// If every cluster in an indexed-only mesh was occluded and the draw holds
		// no non-triangle primitives, promote it to a wholly camera-occluded draw!
		if len(sc.tempSpans) == 0 && d.boxCount() == 0 && d.lineCount() == 0 && d.arrowCount() == 0 && d.pointCount() == 0 && g.DropShadow.Strength <= 0 {
			sc.drawInfo[i].cameraOccluded = true
			d.state.cameraOccluded = true
			anyDrawOccluded = true
			stats.occludedDraws++
			stats.occludedClusters += culledInDraw
			stats.occludedTriangles += d.triangles()
			continue
		}
		if len(sc.tempSpans) == 0 {
			// Mesh triangles are all occluded, while non-mesh primitives on the same Draw remain visible.
			// Keep a zero-count sentinel? No: leave mesh empty by recording a single 0-triangle span?
			// Better: a non-nil empty slice cannot distinguish from nil, so hasVisSpans bool on geometryState handles 0-triangle mesh cleanly!
			d.state.hasVisSpans = true
			d.state.visSpans = nil
			d.state.visTriangles = 0
			stats.occludedClusters += culledInDraw
			stats.occludedTriangles += culledTrisInDraw
			continue
		}

		totalMeshTris := d.indexCount() / 3
		merged, visTris := coalesceDrawSpans(sc.tempSpans, totalMeshTris)
		savedTris := totalMeshTris - visTris
		if savedTris <= 0 || (len(merged) > 1 && savedTris < 256 && savedTris*20 < totalMeshTris) {
			continue
		}
		arenaStart := len(sc.spanArena)
		sc.spanArena = append(sc.spanArena, merged...)
		d.state.hasVisSpans = true
		d.state.visSpans = sc.spanArena[arenaStart:len(sc.spanArena):len(sc.spanArena)]
		d.state.visTriangles = visTris
		stats.occludedClusters += culledInDraw
		stats.occludedTriangles += savedTris
	}

	f.occludedStats = stats
	if !anyDrawOccluded {
		return
	}

	// Step 5: Filter wholly camera-occluded draws:
	//   - When no shadow-casting light is active, omit all camera-occluded draws from f.Draws.
	//   - When a shadow-casting light is active, keep camera-occluded shadow casters whose
	//     world bounds can cast onto visible shadow receivers (marked d.state.cameraOccluded = true
	//     so renderers draw them in shadow maps only), and omit all other camera-occluded draws
	//     while recording their exact light-space fit in f.shadowFit so fitShadow stays bit-for-bit identical!
	shIdx := shadowCaster(f.Lighting)
	if shIdx < 0 {
		write := 0
		for i := range f.Draws {
			if sc.drawInfo[i].cameraOccluded {
				continue
			}
			if write != i {
				f.Draws[write] = f.Draws[i]
			}
			write++
		}
		clear(f.Draws[write:])
		f.Draws = f.Draws[:write]
		return
	}

	light := f.Lighting.Lights[shIdx]
	var right, up, forward nt3dmath.Vec3
	var visRecLightBounds nt3dmath.AABB
	var allLightBounds nt3dmath.AABB

	if light.Kind == DirectionalLight {
		forward = light.Direction.Normalize().Scale(-1)
		up = nt3dmath.Vec3{Z: 1}
		if forward.Z > .99 || forward.Z < -.99 {
			up = nt3dmath.Vec3{Y: 1}
		}
		right = forward.Cross(up).Normalize()
		up = right.Cross(forward)
		for i := range f.Draws {
			if !sc.drawInfo[i].inFrustum || !f.Draws[i].Geometry.Bounds.IsValid() {
				continue
			}
			wb := f.Draws[i].Geometry.Bounds.Transformed(f.Draws[i].world())
			sc.drawInfo[i].worldBounds = wb
			sc.drawInfo[i].hasWorldBounds = true
			includeLightSpaceBox(&allLightBounds, wb, right, up, forward)
			if !sc.drawInfo[i].cameraOccluded {
				includeLightSpaceBox(&visRecLightBounds, wb, right, up, forward)
			}
		}
	} else {
		for i := range f.Draws {
			if sc.drawInfo[i].inFrustum && f.Draws[i].Geometry.Bounds.IsValid() {
				sc.drawInfo[i].worldBounds = f.Draws[i].Geometry.Bounds.Transformed(f.Draws[i].world())
				sc.drawInfo[i].hasWorldBounds = true
			}
		}
	}

	// PCF kernel padding in directional light space (~6 shadow texels).
	var padXY, padZ float32
	if light.Kind == DirectionalLight && allLightBounds.IsValid() {
		extent := max(allLightBounds.Max.X-allLightBounds.Min.X, allLightBounds.Max.Y-allLightBounds.Min.Y, float32(1e-3))
		padXY = extent * (8.0 / 512.0)
		padZ = max((allLightBounds.Max.Z-allLightBounds.Min.Z)*0.02, 0.5)
	}
	spotForward := light.Direction.Normalize()

	sf := omittedShadowFit{
		kind: light.Kind,
		dir:  light.Direction,
		pos:  light.Position,
	}

	write := 0
	for i := range f.Draws {
		if !sc.drawInfo[i].cameraOccluded {
			if write != i {
				f.Draws[write] = f.Draws[i]
			}
			write++
			continue
		}
		d := &f.Draws[i]
		keepForShadow := false
		if drawCanCastShadow(d) {
			if !sc.drawInfo[i].hasWorldBounds {
				keepForShadow = true
			} else {
				wb := sc.drawInfo[i].worldBounds
				switch light.Kind {
				case DirectionalLight:
					if visRecLightBounds.IsValid() {
						var cb nt3dmath.AABB
						includeLightSpaceBox(&cb, wb, right, up, forward)
						// Caster can shadow a visible receiver only if its XY overlaps visible
						// receivers (within PCF kernel padding) AND its minimum light-Z is not
						// strictly downwind past every visible receiver's maximum light-Z!
						keepForShadow = cb.Min.X <= visRecLightBounds.Max.X+padXY &&
							cb.Max.X >= visRecLightBounds.Min.X-padXY &&
							cb.Min.Y <= visRecLightBounds.Max.Y+padXY &&
							cb.Max.Y >= visRecLightBounds.Min.Y-padXY &&
							cb.Min.Z <= visRecLightBounds.Max.Z+padZ
					}
				case SpotLight, PointLight:
					if light.Range <= 0 || aabbDistance(wb, light.Position) <= light.Range {
						keepForShadow = true
					}
				}
			}
		}
		if keepForShadow {
			if write != i {
				f.Draws[write] = f.Draws[i]
			}
			write++
			continue
		}
		// Omitting this camera-occluded draw: fold its world bounds into sf so
		// fitShadow / fitSpotShadow / fitShadows produces the exact bit-for-bit view!
		if sc.drawInfo[i].hasWorldBounds {
			sf.active = true
			wb := sc.drawInfo[i].worldBounds
			switch light.Kind {
			case DirectionalLight:
				includeLightSpaceBox(&sf.dirBounds, wb, right, up, forward)
			case SpotLight:
				if spotForward != (nt3dmath.Vec3{}) {
					for _, x := range [2]float32{wb.Min.X, wb.Max.X} {
						for _, y := range [2]float32{wb.Min.Y, wb.Max.Y} {
							for _, z := range [2]float32{wb.Min.Z, wb.Max.Z} {
								dz := nt3dmath.Vec3{X: x, Y: y, Z: z}.Sub(light.Position).Dot(spotForward)
								if dz > sf.spotMaxZ {
									sf.spotMaxZ = dz
									sf.spotFound = true
								}
							}
						}
					}
				}
			case PointLight:
				sf.pointFound = true
				for _, x := range [2]float32{wb.Min.X, wb.Max.X} {
					for _, y := range [2]float32{wb.Min.Y, wb.Max.Y} {
						for _, z := range [2]float32{wb.Min.Z, wb.Max.Z} {
							delta := nt3dmath.Vec3{X: x, Y: y, Z: z}.Sub(light.Position)
							sf.pointFar = max(sf.pointFar, float32(math.Sqrt(float64(delta.Dot(delta)))))
						}
					}
				}
			}
		}
	}
	clear(f.Draws[write:])
	f.Draws = f.Draws[:write]
	f.shadowFit = sf
}

func appendMergedClusterSpan(spans []triSpan, first, count uint32) []triSpan {
	if count == 0 {
		return spans
	}
	if n := len(spans); n > 0 {
		last := &spans[n-1]
		if last.firstTri+last.triCount == first {
			last.triCount += count
			return spans
		}
	}
	return append(spans, triSpan{firstTri: first, triCount: count})
}

// coalesceDrawSpans bridges small triangle gaps and caps total spans per draw
// to maxSpansPerDraw by merging the smallest remaining gaps, preventing
// partially visible merged tiles from multiplying WebGPU/JS draw calls.
func coalesceDrawSpans(spans []triSpan, totalMeshTris int) ([]triSpan, int) {
	if len(spans) == 0 {
		return nil, 0
	}
	// Scale the minimum worthwhile gap with mesh size (16 on small meshes, up to
	// 256 triangles on large merged tiles) so we never pay extra JS/GPU draw
	// calls to skip tiny hidden slivers.
	minGap := uint32(min(256, max(16, totalMeshTris/32)))
	w := 1
	for i := 1; i < len(spans); i++ {
		prev := &spans[w-1]
		prevEnd := prev.firstTri + prev.triCount
		gap := spans[i].firstTri - prevEnd
		if gap <= minGap {
			prev.triCount = (spans[i].firstTri + spans[i].triCount) - prev.firstTri
		} else {
			spans[w] = spans[i]
			w++
		}
	}
	spans = spans[:w]

	// Second pass: cap to maxSpansPerDraw by repeatedly bridging the smallest gap.
	for len(spans) > maxSpansPerDraw {
		bestIdx := 0
		bestGap := uint32(math.MaxUint32)
		for i := 0; i+1 < len(spans); i++ {
			gap := spans[i+1].firstTri - (spans[i].firstTri + spans[i].triCount)
			if gap < bestGap {
				bestGap = gap
				bestIdx = i
			}
		}
		spans[bestIdx].triCount = (spans[bestIdx+1].firstTri + spans[bestIdx+1].triCount) - spans[bestIdx].firstTri
		copy(spans[bestIdx+1:], spans[bestIdx+2:])
		spans = spans[:len(spans)-1]
	}

	visTris := 0
	for _, s := range spans {
		visTris += int(s.triCount)
	}
	return spans, visTris
}
