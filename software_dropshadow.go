// Copyright (c) 2026 Neomantra Corp.

package nt3d

import "nimbleterminal.dev/nt3d/math"

// drawDropShadows draws each draw's drop shadow: a soft dark disc beneath it,
// blended over what is there without writing depth.
func (sd *softwareDrawing) drawDropShadows() {
	f := sd.f
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if !sd.seen(gi) {
			continue
		}
		center, radius, strength, ok := dropDisc(&f.Draws[gi].Geometry, &f.Draws[gi].state, f.Draws[gi].world())
		if !ok {
			continue
		}
		var corners [4]clipCorner
		for k, uv := range []UV{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
			p := center.Add(nt3dmath.Vec3{X: uv.U * radius, Y: uv.V * radius})
			corners[k].x, corners[k].y, corners[k].z, corners[k].w = f.Matrix.Transform(p)
			corners[k].world, corners[k].uv, corners[k].cut = p, uv, strength
		}
		for _, ids := range [][3]int{{0, 1, 2}, {0, 2, 3}} {
			var storage [4]clipCorner
			polygon := clipNear([3]clipCorner{corners[ids[0]], corners[ids[1]], corners[ids[2]]}, &storage)
			for k := 1; k+1 < len(polygon); k++ {
				if polygon[0].w > 0 && polygon[k].w > 0 && polygon[k+1].w > 0 {
					sd.rasterDropShadow(&polygon[0], &polygon[k], &polygon[k+1])
				}
			}
		}
	}
}

// rasterDropShadow draws a clipped shadow triangle without writing depth.
func (sd *softwareDrawing) rasterDropShadow(a, b, c *clipCorner) {
	f, dst, mesh := sd.f, &sd.dst, &sd.mesh
	screen := projectTriangle(a, b, c, f.Width, f.Height)
	if screen.area > -.000001 && screen.area < .000001 {
		return
	}
	for y := screen.loY; y <= screen.hiY; y++ {
		for x := screen.loX; x <= screen.hiX; x++ {
			w, ok := screen.coverage(float32(x)+.5, float32(y)+.5)
			if !ok {
				continue
			}
			q := w.perspective(a.w, b.w, c.w)
			uv := q.uv(a.uv, b.uv, c.uv)
			d2 := uv.U*uv.U + uv.V*uv.V
			if d2 > 1 {
				continue
			}
			rgb := [3]float32{}
			if sd.fogged {
				p := a.world.Scale(q.a).Add(b.world.Scale(q.b)).Add(c.world.Scale(q.c))
				mesh.fogRGB(&rgb, f.eyeDistance(p))
			}
			dst.blend(x, y, screen.depth(w)+lineBias, rgb, a.cut*(1-d2)*(1-d2))
		}
	}
}
