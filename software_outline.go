// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"slices"

	"nimbleterminal.dev/nt3d/math"
)

// drawOutline draws a draw's outline hull, on the side asked for. Opaque
// hulls share the surface depth buffer, and are drawn after all opaque
// geometry so that nearer surfaces hide them whatever the scene's order.
func (sd *softwareDrawing) drawOutline(gi int, side int) {
	f, mesh := sd.f, &sd.mesh
	g := &f.Draws[gi].Geometry
	if !sd.seen(gi) || !g.hasOutline() {
		return
	}
	world := f.Draws[gi].world()
	m := f.Matrix.Mul(world)
	inverse, _ := world.InverseAffine()
	normals := inverse.Transpose()
	// Hulls keep alpha sampling, but never lighting or normal-map detail.
	material := Material{Shading: ShadeUnlit}
	if g.Material != nil {
		material = *g.Material
		material.Shading = ShadeUnlit
		material.Shader = nil
	}
	verts := displacedVertices(g, world)
	if f.Draws[gi].state.posed == nil && g.Displacement == nil {
		if codes := outlineNormalsWithLayers(verts, g.Layer); codes != nil {
			verts = slices.Clone(verts)
			for i, code := range codes {
				if code != 0 {
					verts[i].Normal = unpackOutlineNormal(code)
				}
			}
		}
	}

	mesh.clip = f.Draws[gi].Clip
	mesh.drawMeshSpans(&m, &world, &normals, &f.Draws[gi], g, verts, &material, side)
}

// drawCrease draws a draw's crease lines: strokes in the outline's color and
// width along the sharp edges inside a silhouette, depth tested as lines
// are. Opaque and cutout creases are drawn after the opaque hulls;
// transmissive ones after transmissive surfaces have written front-face
// depth; transparent ones blend with their mesh, in the order-independent
// pass or in sorted slice order.
func (sd *softwareDrawing) drawCrease(gi int) {
	f, dst, mesh := sd.f, &sd.dst, &sd.mesh
	g := &f.Draws[gi].Geometry
	if !sd.seen(gi) || !creased(g) {
		return
	}
	world := f.Draws[gi].world()
	verts := displacedVertices(g, world)
	segments := cachedCreaseSegments(g, verts)
	if len(segments) == 0 {
		return
	}
	local := *f
	local.Matrix = f.Matrix.Mul(world)
	m := &local.Matrix
	isTrans := transparent(g)
	_, creaseBaseAlpha, _ := baseColorFactors(g.Material, false)
	hasTex := g.Material != nil && g.Material.Texture != nil
	hasMatShader := g.Material != nil && g.Material.Shader != nil
	isCutout := !isTrans && g.Material != nil && g.Material.cutout() && (hasTex || hasMatShader)
	for i := 0; i+1 < len(segments); i += 2 {
		a, b := segments[i], segments[i+1]
		segStyle := g.Material.resolveOutline(g.Outline, int(a.layer))
		if segStyle.Width <= 0 {
			continue
		}
		width := segStyle.Width * sd.px
		if segStyle.Units == WorldUnits {
			mid := a.pos.Add(b.pos).Scale(.5)
			width = f.outlineWidth(segStyle, m[3]*mid.X+m[7]*mid.Y+m[11]*mid.Z+m[15], sd.px)
		}
		if width <= 0 {
			continue
		}
		ink := color.RGBA{segStyle.Color.R, segStyle.Color.G, segStyle.Color.B, 255}
		wa, wb := world.Point(a.pos), world.Point(b.pos)
		from, to, kept := clipSpan(f.Draws[gi].Clip, &world, a.pos, b.pos)
		if !isTrans && !isCutout {
			if kept {
				rasterStroke(local, Vertex{Position: a.pos, Color: ink}, Vertex{Position: b.pos, Color: ink}, from, to, width, 0, lineBias, dst.put, sd.strokeFog(wa, wb))
			}
			continue
		}
		if !kept {
			continue
		}
		inkWork := [3]float32{dst.fromPixel(ink.R), dst.fromPixel(ink.G), dst.fromPixel(ink.B)}
		rasterCreaseStroke(local, a.pos, b.pos, width, lineBias, func(x, y int, z, wt float32) {
			if from > 0 && wt < from || to < 1 && wt > to {
				return
			}
			uv := materialUV(g.Material, UV{a.uv.U*(1-wt) + b.uv.U*wt, a.uv.V*(1-wt) + b.uv.V*wt})
			wp := wa.Add(wb.Sub(wa).Scale(wt))
			texAlpha := float32(1)
			if hasTex {
				texAlpha = g.Material.Texture.sampleLinearLayer(int(a.layer), uv, g.Material.Repeat, 0, false)[3]
			}
			if isCutout {
				alpha := texAlpha
				if hasMatShader {
					alpha = evalMaterialColor(g.Material.Shader, wp, nt3dmath.Vec3{}, f.viewAt(wp), uv, UV{}, UV{}, [4]float32{1, 1, 1, alpha}, 1)[3]
				}
				if alpha < g.Material.threshold() {
					return
				}
				c := ink
				if sd.fogged {
					c = sd.fogColor(c, f.eyeDistance(wp))
				}
				dst.put(x, y, z, c)
				return
			}
			alpha := (a.opacity*(1-wt) + b.opacity*wt) * creaseBaseAlpha * texAlpha
			if hasMatShader {
				alpha = evalMaterialColor(g.Material.Shader, wp, nt3dmath.Vec3{}, f.viewAt(wp), uv, UV{}, UV{}, [4]float32{1, 1, 1, alpha}, 1)[3]
			}
			rgb := inkWork
			if sd.fogged {
				mesh.fogRGB(&rgb, f.eyeDistance(wp))
			}
			dst.blend(x, y, z, rgb, alpha)
		})
	}
}
