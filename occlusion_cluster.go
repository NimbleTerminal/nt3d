// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"
	"sync"
	"sync/atomic"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A mesh cut into clusters of neighboring triangles, each one something the
// occlusion pass can hide on its own or draw as an occluder.

// occlusionAsked is whether any frame has yet asked for occlusion. A mesh set
// after one has is cut at once, so that one streamed in does not hold up the
// frame that first shows it.
var occlusionAsked atomic.Bool

// meshCut cuts a mesh into clusters, once, when they are first wanted: most
// programs never ask for occlusion, and the cutting takes about as long, and
// what it makes about as much memory, as the rest of setting the mesh. Copies
// of a geometry share its cut, as they share its slices, and frames of several
// scenes and a renderer releasing the slices may want it at the same time.
type meshCut struct {
	once sync.Once
	mesh Geometry // The slices to cut, let go of once they are.
	set  *meshClusterSet
}

func newMeshCut(g *Geometry) *meshCut {
	c := &meshCut{mesh: Geometry{Vertices: g.Vertices, Indices: g.Indices, Occluders: g.Occluders}}
	if occlusionAsked.Load() {
		c.clusters()
	}
	return c
}

// clusters is nil for a mesh that has none, and for a posed one, which has no
// cut.
func (c *meshCut) clusters() *meshClusterSet {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.set = buildMeshClusters(&c.mesh)
		c.mesh = Geometry{}
	})
	return c.set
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
