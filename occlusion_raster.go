// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The occluder rasterizers: boxes, prisms and mesh clusters drawn into the
// occlusion depth buffer, covering only cells they cover whole.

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

	// Each edge a->b is a half-plane: a point p is inside where
	// ((px - ax)*dy - (py - ay)*dx) * -wantSign is at least the edge's margin,
	// with (dx, dy) = b - a. The cross product of an edge with a point of the
	// polygon has the sign of the polygon's area, which wantSign is, so the
	// product is positive inside whichever way the polygon winds on screen.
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
