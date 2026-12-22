// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The occlusion depth buffer and its pyramids of the farthest and nearest
// depth, and the test of a box against them.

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
