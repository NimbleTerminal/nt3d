// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"

	"nimbleterminal.dev/nt3d/math"
)

// softwareMeshPass holds the frame inputs and target shared by its triangles.
type softwareMeshPass struct {
	frame        *Frame
	dst          *softwareTarget
	rig          *lightRig
	scale        float32
	aniso        int
	prepass      bool
	ao           []float32
	fogColor     [3]float32
	right, up    nt3dmath.Vec3
	inverseScene nt3dmath.Mat4
	opaqueColor  []byte
	opaqueDepth  []float32
	// clip is the planes that cut the draw being drawn, in the frame's space.
	clip []ClipPlane
	// cap is the color of the cap a capFaces pass draws.
	cap color.RGBA
}

func (pass *softwareMeshPass) fogRGB(rgb *[3]float32, d float32) {
	if k := pass.frame.Fog.amount(d); k > 0 {
		for i := range rgb {
			rgb[i] += (pass.fogColor[i] - rgb[i]) * k
		}
	}
}

// drawMesh takes the vertex stream selected for this pass, including any
// displacement or outline normals. All map coordinates come from the mesh.
func (pass *softwareMeshPass) drawMesh(m, world, normals *nt3dmath.Mat4, g *Geometry, vertices []Vertex, material *Material, side int) {
	isMapped := mapped(*g)
	for i := 0; i+2 < len(g.Indices); i += 3 {
		index := [3]uint32(g.Indices[i : i+3])
		pass.drawTriangle(m, world, normals, vertices, index, g.UV, g.NormalUV, g.LightMapUV, g.Tangents, g.Layer, material, side, g.Outline, isMapped)
	}
}

func (pass *softwareMeshPass) drawMeshSpans(m, world, normals *nt3dmath.Mat4, d *Draw, g *Geometry, vertices []Vertex, material *Material, side int) {
	if d == nil || !d.state.hasVisSpans {
		pass.drawMesh(m, world, normals, g, vertices, material, side)
		return
	}
	isMapped := mapped(*g)
	for _, sp := range d.state.visSpans {
		start := int(sp.firstTri) * 3
		end := min(len(g.Indices), int(sp.firstTri+sp.triCount)*3)
		for i := start; i+2 < end; i += 3 {
			index := [3]uint32(g.Indices[i : i+3])
			pass.drawTriangle(m, world, normals, vertices, index, g.UV, g.NormalUV, g.LightMapUV, g.Tangents, g.Layer, material, side, g.Outline, isMapped)
		}
	}
}

// drawTriangle draws a local-space triangle: m takes it to clip space, and normals
// takes its normals to world space, where the light is. A triangle that
// crosses the near plane is cut there, as the GPU does, not discarded.
// side chooses the faces drawn, and how: opaque front faces, or a
// transparent geometry's back or front faces.
func (pass *softwareMeshPass) drawTriangle(m, world, normals *nt3dmath.Mat4, vertices []Vertex, index [3]uint32, uv, normalUV, lightMapUV []UV, tangents []Tangent, layers []uint16, material *Material, side int, outline OutlineStyle, isMapped bool) {
	layer := vertexLayer(layers, index[0])
	hull := side < 0
	var cornerOutlines [3]OutlineStyle
	if hull {
		faceOutline := material.resolveOutline(outline, layer)
		if faceOutline.Width <= 0 {
			return
		}
		for k, i := range index {
			if len(layers) > 0 {
				cornerOutlines[k] = material.resolveOutline(outline, vertexLayer(layers, i))
			} else {
				cornerOutlines[k] = faceOutline
			}
		}
	}
	back := side == backFaces || hull || side == capFaces
	blended := side == backFaces || side == frontFaces || side == outlineTransparent
	var corners [3]clipCorner
	for k, i := range index {
		if material != nil && material.holdout() && !hull {
			wp := world.Point(vertices[i].Position)
			if material.Holdout.DepthOffset > 0 {
				dir := pass.frame.Forward
				if pass.frame.Perspective {
					if v := wp.Sub(pass.frame.Eye); v.Dot(v) > 1e-10 {
						dir = v.Normalize()
					}
				}
				wp = wp.Add(dir.Scale(material.Holdout.DepthOffset))
			}
			corners[k].x, corners[k].y, corners[k].z, corners[k].w = pass.frame.Matrix.Transform(wp)
			continue
		}
		corners[k].x, corners[k].y, corners[k].z, corners[k].w = m.Transform(vertices[i].Position)
		if len(uv) > 0 {
			corners[k].uv = materialUV(material, uv[i])
			corners[k].normalUV = corners[k].uv
			corners[k].flow = materialFlow(material, uv[i])
		}
		if len(lightMapUV) > 0 {
			corners[k].lightMapUV = lightMapUV[i]
		}
		if len(normalUV) > 0 {
			corners[k].normalUV = normalUV[i]
		}
		if len(tangents) > 0 {
			// Tangents turn with positions, not as normals do; a back
			// face's negated normal turns the handedness instead.
			tDir, tW := tangents[i].Direction, tangents[i].W
			if len(normalUV) == 0 && material != nil && material.UV != (UVStyle{}) {
				su, sv := material.UV.scale()
				if su < 0 {
					tDir = tDir.Scale(-1)
				}
				if su*sv < 0 {
					tW = -tW
				}
			}
			corners[k].tangent, corners[k].tangentW = world.Direction(tDir), tW
			if side == backFaces {
				corners[k].tangentW = -corners[k].tangentW
			}
		}
		if hull && cornerOutlines[k].Width > 0 {
			expandOutline(&corners[k], normals.Direction(vertices[i].Normal), pass.frame, pass.frame.outlineWidth(cornerOutlines[k], corners[k].w, pass.scale))
		}
	}
	// Most triangles lie wholly past the near plane: cull those facing
	// away before lighting them.
	whole := corners[0].z >= 0 && corners[1].z >= 0 && corners[2].z >= 0
	if whole && (min(corners[0].w, corners[1].w, corners[2].w) <= 0 || side != bothFaces && facing(&corners[0], &corners[1], &corners[2]) == back) {
		return
	}
	unlit, textured := material.unlit(), material != nil && material.Texture != nil
	hasMatShader := material != nil && material.Shader != nil && !hull
	baseMul, baseAlpha, hasBaseColor := baseColorFactors(material, pass.frame.Linear)
	for k, i := range index {
		c, n := vertices[i].Color, vertices[i].Normal
		if side == backFaces {
			n = n.Scale(-1) // Lit as seen from behind.
		}
		if blended {
			corners[k].cut = (float32(c.A) / 255) * baseAlpha
		} else if textured && material.edgeOn() {
			corners[k].cut = edgeOnCut(material.threshold(), normals.Direction(n), pass.frame.viewAt(world.Point(vertices[i].Position)))
		} else if material != nil {
			corners[k].cut = material.threshold()
		}
		if (unlit && !hasMatShader) || hull {
			n = nt3dmath.Vec3{}
		}
		corners[k].world = world.Point(vertices[i].Position)
		if dir := normals.Direction(n); dir.Dot(dir) != 0 {
			corners[k].normal = dir.Normalize()
		}
		if textured && !material.Tint {
			c = color.RGBA{255, 255, 255, 255}
		}
		if hull {
			c = cornerOutlines[k].Color
		}
		if side == capFaces {
			// A cap's own color, and a normal to be lit by: each pixel
			// finds its own (capNormal).
			c = pass.cap
			corners[k].normal = nt3dmath.Vec3{Z: 1}
		}
		// The surface's own color, in the working space; it is lit
		// per pixel.
		if pass.frame.Linear {
			corners[k].shade = [3]float32{srgbDecode[c.R] * 255, srgbDecode[c.G] * 255, srgbDecode[c.B] * 255}
		} else {
			corners[k].shade = [3]float32{float32(c.R), float32(c.G), float32(c.B)}
		}
		if hasBaseColor && !hull {
			corners[k].shade[0] *= baseMul[0]
			corners[k].shade[1] *= baseMul[1]
			corners[k].shade[2] *= baseMul[2]
		}
	}
	if whole {
		pass.raster(&corners[0], &corners[1], &corners[2], layer, material, side, isMapped)
		return
	}
	var storage [4]clipCorner
	polygon := clipNear(corners, &storage)
	for k := 1; k+1 < len(polygon); k++ {
		if polygon[0].w > 0 && polygon[k].w > 0 && polygon[k+1].w > 0 {
			pass.raster(&polygon[0], &polygon[k], &polygon[k+1], layer, material, side, isMapped)
		}
	}
}

// softwareTriangle holds the inputs shared by all fragments of one clipped face.
type softwareTriangle struct {
	screenTriangle
	pass     *softwareMeshPass
	a, b, c  *clipCorner
	material *Material
	layer    int

	hull, holdout, blended, textured, cutout, fullSize, directTexture    bool
	perspective, mappedColor, located, needsNormal, normalMapped, framed bool
	lit, toon, pbr, reflective, specular, emissive, hasHook              bool
	cap                                                                  bool // The cap of a cut: see ClipCap.

	normalStrength             float32
	occMul, roughMul, metalMul float32
	tangent, bitangent         nt3dmath.Vec3
	emissiveMul                [3]float32
}

func (pass *softwareMeshPass) raster(a, b, c *clipCorner, layer int, material *Material, side int, mapped bool) {
	screen := projectTriangle(a, b, c, pass.frame.Width, pass.frame.Height)
	if side == bothFaces {
		if screen.area > -.000001 && screen.area < .000001 {
			return
		}
		if screen.area > 0 {
			ca, cb, cc := *a, *b, *c
			ca.normal, cb.normal, cc.normal = ca.normal.Scale(-1), cb.normal.Scale(-1), ca.normal.Scale(-1)
			ca.tangentW, cb.tangentW, cc.tangentW = -ca.tangentW, -cb.tangentW, -cc.tangentW
			a, b, c = &ca, &cb, &cc
		}
	} else {
		back := side == backFaces || side < 0 || side == capFaces
		if back && screen.area <= .000001 || !back && screen.area >= -.000001 {
			return
		}
	}
	tri := softwareTriangle{screenTriangle: screen, pass: pass, a: a, b: b, c: c, material: material, layer: layer}
	tri.prepare(side, mapped)
	for y := tri.loY; y <= tri.hiY; y++ {
		for x := tri.loX; x <= tri.hiX; x++ {
			px, py := float32(x)+.5, float32(y)+.5
			w, ok := tri.coverage(px, py)
			if !ok {
				continue
			}
			if len(pass.clip) > 0 && tri.clipped(w) {
				continue
			}
			s := surfaceSample{px: px, py: py, depth: tri.depth(w)}
			if tri.holdout {
				pass.dst.putDepth(x, y, s.depth)
				continue
			}
			if tri.perspective {
				s.q = w.perspective(a.w, b.w, c.w)
			}
			if tri.directTexture {
				tri.putUnlitTexture(x, y, &s)
				continue
			}
			if !tri.surface(w, &s) {
				continue
			}
			if tri.cap {
				// Facing out through the plane the eye's ray came in by.
				n, ok := capNormal(pass.frame, pass.clip, s.world)
				if !ok {
					continue
				}
				s.normal, s.geometric, s.hasNormal = n, n, true
			}
			if !pass.prepass {
				if tri.lit && s.hasNormal {
					tri.light(&s, x, y)
				}
				if tri.emissive {
					tri.emit(&s)
				}
				if pass.frame.Fog.on() {
					pass.fogRGB(&s.rgb, pass.frame.eyeDistance(s.world))
				}
				if tri.blended {
					pass.dst.blend(x, y, s.depth, s.rgb, s.opacity)
					continue
				}
			}
			pass.dst.putWork(x, y, s.depth, s.rgb)
		}
	}
}

// clipped reports whether the draw's clip planes cut the face away at a
// pixel: where the pixel's center lies on the face, as a GPU's fragment is.
func (tri *softwareTriangle) clipped(w barycentric) bool {
	if tri.pass.frame.Perspective {
		w = w.perspective(tri.a.w, tri.b.w, tri.c.w)
	}
	p := w.worldAt(tri.a.world, tri.b.world, tri.c.world)
	for i := range tri.pass.clip {
		if tri.pass.clip[i].cuts(p) {
			return true
		}
	}
	return false
}

// prepare selects the material features and interpolants this face uses.
func (tri *softwareTriangle) prepare(side int, mapped bool) {
	m, f := tri.material, tri.pass.frame
	a, b, c := tri.a, tri.b, tri.c
	tri.hull = side < 0
	tri.holdout = m != nil && m.holdout() && !tri.hull
	if tri.holdout {
		return
	}
	tri.blended = side == backFaces || side == frontFaces || side == outlineTransparent
	tri.textured = m != nil && m.Texture != nil
	tri.hasHook = m != nil && m.Shader != nil && (!tri.hull || m.cutout() || tri.blended)
	tri.cutout = m != nil && m.cutout() && (tri.textured || tri.hasHook)
	tri.fullSize = tri.textured && m.FullSize && m.Texture.shader == ""
	nMul, occMul, roughMul, metalMul, emitMul := float32(1), float32(1), float32(1), float32(1), float32(1)
	if m != nil && m.Layers != nil {
		nMul, occMul, roughMul, metalMul, emitMul = m.Layers.factors(tri.layer)
	}
	tri.occMul, tri.roughMul, tri.metalMul = occMul, roughMul, metalMul
	tri.pbr = pbrActive(m) && !tri.hull
	tri.emissive = emissiveActive(m) && emitMul > 0 && !tri.hull
	if tri.emissive {
		tri.emissiveMul = emissiveFactor(m, f.Linear)
		for k := range tri.emissiveMul {
			tri.emissiveMul[k] *= emitMul
		}
	}
	tri.directTexture = tri.textured && !f.Linear && m.unlit() && !m.Tint && m.BaseColor == (color.RGBA{}) &&
		!tri.hasHook && !tri.blended && !tri.hull && !tri.emissive && !f.Fog.on()
	tri.normalStrength = m.normalStrength() * nMul
	tri.normalMapped = tri.normalStrength != 0 && (!m.unlit() || tri.hasHook) && !tri.hull
	// A clipped corner can have zero handedness even on a framed mesh.
	tri.framed = tri.normalMapped && (a.tangentW != 0 || b.tangentW != 0 || c.tangentW != 0)
	if tri.normalMapped && !tri.framed {
		tri.tangent, tri.bitangent = normalBasis(a, b, c)
	}
	tri.reflective = !tri.pbr && m != nil && m.Phong.Reflectivity > 0 && !m.unlit() && (f.probesOn() || f.Environment != nil && !f.EnvironmentBackgroundOnly)
	tri.specular = !tri.pbr && m != nil && m.Phong.Specular > 0 && !m.unlit()
	hasNormals := a.normal != (nt3dmath.Vec3{}) || b.normal != (nt3dmath.Vec3{}) || c.normal != (nt3dmath.Vec3{})
	tri.lit = hasNormals && !m.unlit() && !tri.hull
	tri.needsNormal = tri.lit || tri.hasHook && !tri.hull && hasNormals
	tri.toon = m != nil && m.Toon.on() && !m.unlit()
	lightNeedsPosition := tri.pbr || tri.specular || tri.reflective || m != nil && m.Transmission.Amount > 0 ||
		tri.pass.rig.points || tri.pass.rig.shadow != nil || tri.toon && m.Toon.Rim > 0
	tri.located = f.Fog.on() || tri.hasHook || tri.lit && lightNeedsPosition
	if tri.cap = side == capFaces; tri.cap {
		tri.located = true
	}
	tri.mappedColor = mapped && !tri.textured
	tri.perspective = tri.blended || tri.textured || tri.lit || f.Fog.on() || mapped || tri.hasHook
}
