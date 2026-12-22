// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"cmp"
	"math"
	"slices"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	occW    = 128
	occH    = 72
	occMips = 6 // 128x72, 64x36, 32x18, 16x9, 8x5, 4x3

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
			_, c2 := rasterList(sc.autoCands, maxAutoOccluders-usefulWritten, true)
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
			// Every mesh triangle is occluded, while the draw's other
			// primitives are still seen. hasVisSpans says that the spans were
			// found: no spans then means no triangles, where a nil slice
			// alone would mean all of them.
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
