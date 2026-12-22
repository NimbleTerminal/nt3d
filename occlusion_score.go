// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// How much of the screen an occluder covers, by which candidates are ranked,
// and the light-space boxes of what a shadow fit leaves out.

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
