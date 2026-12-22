// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"
	"nimbleterminal.dev/nt3d/math"
)

const shadowMapSize = 2048

// shadowView is a shadow map's view of the world: matrix takes world points
// to x, y in -1..1 across the map and z in 0..1 through its depth; texel is
// a texel's width in world units; size is texels a side; light indexes
// Lighting.Lights.
type shadowView struct {
	matrix      nt3dmath.Mat4
	texel       float32
	size        int
	light       int
	perspective bool
}

// shadowCaster is the index of the first light with Shadows that is on, or -1.
func shadowCaster(l Lighting) int {
	for i, light := range l.Lights {
		if light.Shadows && !light.Off {
			return i
		}
	}
	return -1
}

// fitShadow fits the map of size to the world bounds of drawn geometry with
// valid Bounds, seen along the light; ok is false when nothing has bounds or
// no light casts.
func fitShadow(f *Frame, drawn []bool, size int) (v shadowView, ok bool) {
	light := shadowCaster(f.Lighting)
	if light < 0 || size <= 0 || f.Lighting.Lights[light].Kind != DirectionalLight {
		return v, false
	}
	forward := f.Lighting.Lights[light].Direction.Normalize().Scale(-1)
	up := nt3dmath.Vec3{Z: 1}
	if forward.Z > .99 || forward.Z < -.99 {
		up = nt3dmath.Vec3{Y: 1}
	}
	right := forward.Cross(up).Normalize()
	up = right.Cross(forward)
	var bounds nt3dmath.AABB
	for i := range f.Draws {
		g := f.Draws[i].Geometry
		if !drawn[i] || !g.Bounds.IsValid() {
			continue
		}
		b := g.Bounds.Transformed(f.Draws[i].world())
		for _, x := range []float32{b.Min.X, b.Max.X} {
			for _, y := range []float32{b.Min.Y, b.Max.Y} {
				for _, z := range []float32{b.Min.Z, b.Max.Z} {
					p := nt3dmath.Vec3{X: x, Y: y, Z: z}
					bounds.Include(nt3dmath.Vec3{X: p.Dot(right), Y: p.Dot(up), Z: p.Dot(forward)})
				}
			}
		}
	}
	if f.shadowFit.matches(f.Lighting.Lights[light]) && f.shadowFit.dirBounds.IsValid() {
		bounds.Include(f.shadowFit.dirBounds.Min)
		bounds.Include(f.shadowFit.dirBounds.Max)
	}
	if !bounds.IsValid() {
		return v, false
	}
	lo, hi := bounds.Min, bounds.Max
	extent := max(hi.X-lo.X, hi.Y-lo.Y, float32(1e-3))
	w := extent + 2*extent/float32(size)
	x0, y0 := (lo.X+hi.X-w)*.5, (lo.Y+hi.Y-w)*.5
	depth := max(hi.Z-lo.Z, float32(1e-3))
	z0, d := lo.Z-depth*.01, depth*1.02
	v = shadowView{texel: w / float32(size), size: size, light: light}
	v.matrix = nt3dmath.Mat4{
		2 * right.X / w, 2 * up.X / w, forward.X / d, 0,
		2 * right.Y / w, 2 * up.Y / w, forward.Y / d, 0,
		2 * right.Z / w, 2 * up.Z / w, forward.Z / d, 0,
		-2*x0/w - 1, -2*y0/w - 1, -z0 / d, 1,
	}
	return v, true
}

// mapCoords takes a world point to map texel coordinates (x right, y down,
// 0..size) and normalized depth.
func (v *shadowView) mapCoords(p nt3dmath.Vec3) (x, y, z float32) {
	var w float32
	x, y, z, w = v.matrix.Transform(p)
	x, y, z = x/w, y/w, z/w
	return (x*.5 + .5) * float32(v.size), (.5 - y*.5) * float32(v.size), z
}

// shadowMap stores nearest caster depth, in row-major order with y down.
type shadowMap struct {
	shadowView
	depth    []float32
	faces    []*shadowMap
	position nt3dmath.Vec3
}

// softwareShadowSize is the map's texels a side for a software frame.
func softwareShadowSize(f *Frame) int {
	limit := shadowMapSize
	if i := shadowCaster(f.Lighting); i >= 0 && f.Lighting.Lights[i].Kind == PointLight {
		limit = pointShadowMapSize
	}
	if f.Complete {
		return limit
	}
	return min(limit, 1024, 4*max(f.Width, f.Height))
}

// buildShadowMap rasterizes drawn opaque meshes and boxes from the light.
func buildShadowMap(f *Frame, drawn []bool, size int) *shadowMap {
	views := fitShadows(f, drawn, size)
	if len(views) == 0 {
		return nil
	}
	if len(views) == 1 {
		return buildShadowFace(f, drawn, views[0])
	}
	m := &shadowMap{position: f.Lighting.Lights[views[0].light].Position}
	for _, view := range views {
		m.faces = append(m.faces, buildShadowFace(f, drawn, view))
	}
	return m
}

func buildShadowFace(f *Frame, drawn []bool, view shadowView) *shadowMap {
	size := view.size
	m := &shadowMap{shadowView: view, depth: make([]float32, size*size)}
	for i := range m.depth {
		m.depth[i] = 1
	}
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := f.Draws[gi].Geometry
		if !drawn[gi] {
			continue
		}
		world, hooked := f.Draws[gi].world(), hasShaderHook(g)
		var normals nt3dmath.Mat4
		if g.Material != nil && g.Material.cutout() && g.Material.Shader != nil {
			inv, _ := world.InverseAffine()
			normals = inv.Transpose()
		}
		tri := func(vertices []Vertex, indices [3]uint32, uv []UV, material *Material, layer int) {
			shaderCut := material != nil && material.cutout() && material.Shader != nil
			var corners [3]clipCorner
			for k, i := range indices {
				c := &corners[k]
				wp := world.Point(vertices[i].Position)
				c.x, c.y, c.z, c.w = m.matrix.Transform(wp)
				if len(uv) > 0 {
					c.uv = materialUV(material, uv[i])
				}
				c.world = wp
				if shaderCut {
					if dir := normals.Direction(vertices[i].Normal); dir.Dot(dir) != 0 {
						c.normal = dir.Normalize()
					}
					vc := vertices[i].Color
					if material.Texture != nil && !material.Tint {
						vc.R, vc.G, vc.B = 255, 255, 255
					}
					bm, _, _ := baseColorFactors(material, true)
					c.shade = [3]float32{srgbDecode[vc.R] * bm[0], srgbDecode[vc.G] * bm[1], srgbDecode[vc.B] * bm[2]}
				}
			}
			var storage [4]clipCorner
			polygon := clipNear(corners, &storage)
			if clip := f.Draws[gi].Clip; len(clip) > 0 && !hooked {
				// What the node's planes cut away casts no shadow, but for a
				// geometry with a shader hook, which casts all of its own.
				polygon = clipCorners(polygon, clip)
			}
			for k := 1; k+1 < len(polygon); k++ {
				rasterShadowTriangle(f, m, [3]clipCorner{polygon[0], polygon[k], polygon[k+1]}, material, layer)
			}
		}
		if !transparent(&g) && !transmitting(&g) {
			verts := displacedVertices(&g, world)
			for i := 0; i+2 < len(g.Indices); i += 3 {
				tri(verts, [3]uint32{g.Indices[i], g.Indices[i+1], g.Indices[i+2]}, g.UV, g.Material, vertexLayer(g.Layer, g.Indices[i]))
			}
		}
		for _, box := range g.Boxes {
			v := boxVertices(box)
			for i := 0; i < len(v); i += 3 {
				tri(v, [3]uint32{uint32(i), uint32(i + 1), uint32(i + 2)}, nil, nil, 0)
			}
		}
	}
	return m
}

// visibility applies normal offset, slope bias, and a clamped 3x3 PCF kernel.
func (m *shadowMap) visibility(p, n, l nt3dmath.Vec3) float32 {
	if len(m.faces) > 0 {
		d := p.Sub(m.position)
		texel := 2 * max(abs(d.X), abs(d.Y), abs(d.Z)) / float32(m.faces[0].size)
		p = p.Add(n.Scale(1.5 * texel))
		return m.faces[pointShadowFace(p.Sub(m.position))].visibilityFace(p, n, l, true)
	}
	var pos nt3dmath.Vec3
	if m.perspective {
		_, _, _, w0 := m.matrix.Transform(p)
		if w0 <= 0 {
			return 1
		}
		pos = p.Add(n.Scale(1.5 * w0 * m.texel))
	} else {
		pos = p.Add(n.Scale(1.5 * m.texel))
	}
	return m.visibilityFace(pos, n, l, false)
}

func (m *shadowMap) visibilityFace(pos, n, l nt3dmath.Vec3, clampEdge bool) float32 {
	_, _, _, w := m.matrix.Transform(pos)
	if w <= 0 {
		return 1
	}
	x, y, z := m.mapCoords(pos)
	if clampEdge {
		x = min(float32(m.size)-.001, max(float32(0), x))
		y = min(float32(m.size)-.001, max(float32(0), y))
	}
	if x < 0 || y < 0 || x >= float32(m.size) || y >= float32(m.size) || z < 0 || z > 1 {
		return 1
	}
	cx, cy := int(math.Floor(float64(x))), int(math.Floor(float64(y)))
	bias := (1 + 2*(1-max(float32(0), n.Dot(l)))) / float32(m.size)
	if m.perspective {
		bias *= max(1-z, 1e-6)
	}
	var lit float32
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			sx, sy := max(0, min(m.size-1, cx+dx)), max(0, min(m.size-1, cy+dy))
			if m.depth[sy*m.size+sx] >= z-bias {
				lit++
			}
		}
	}
	return lit / 9
}

// visibilityToon samples cast-shadow visibility with a continuous separable
// tent PCF kernel whose half-width grows from 1.5 texels at shadowSoftness 0
// to 4.0 texels at shadowSoftness 1, eliminating texel-grid stair-steps before
// toon shadow quantization.
func (m *shadowMap) visibilityToon(p, n, l nt3dmath.Vec3, shadowSoftness float32) float32 {
	radius := 1.5 + 2.5*shadowSoftness
	if len(m.faces) > 0 {
		d := p.Sub(m.position)
		texel := 2 * max(abs(d.X), abs(d.Y), abs(d.Z)) / float32(m.faces[0].size)
		p = p.Add(n.Scale(radius * texel))
		return m.faces[pointShadowFace(p.Sub(m.position))].visibilityFaceToon(p, n, l, true, radius)
	}
	var pos nt3dmath.Vec3
	if m.perspective {
		_, _, _, w0 := m.matrix.Transform(p)
		if w0 <= 0 {
			return 1
		}
		pos = p.Add(n.Scale(radius * w0 * m.texel))
	} else {
		pos = p.Add(n.Scale(radius * m.texel))
	}
	return m.visibilityFaceToon(pos, n, l, false, radius)
}

func (m *shadowMap) visibilityFaceToon(pos, n, l nt3dmath.Vec3, clampEdge bool, radius float32) float32 {
	_, _, _, w := m.matrix.Transform(pos)
	if w <= 0 {
		return 1
	}
	x, y, z := m.mapCoords(pos)
	if clampEdge {
		x = min(float32(m.size)-.001, max(float32(0), x))
		y = min(float32(m.size)-.001, max(float32(0), y))
	}
	if x < 0 || y < 0 || x >= float32(m.size) || y >= float32(m.size) || z < 0 || z > 1 {
		return 1
	}
	bias := (1 + 2*(1-max(float32(0), n.Dot(l)))) * (radius / 1.5) / float32(m.size)
	if m.perspective {
		bias *= max(1-z, 1e-6)
	}
	loX, hiX := int(math.Floor(float64(x-radius+.5))), int(math.Floor(float64(x+radius-.5)))
	loY, hiY := int(math.Floor(float64(y-radius+.5))), int(math.Floor(float64(y+radius-.5)))
	var lit, total float32
	for iy := loY; iy <= hiY; iy++ {
		wy := max(0, radius-abs(float32(iy)+.5-y))
		if wy <= 0 {
			continue
		}
		sy := max(0, min(m.size-1, iy))
		row := sy * m.size
		for ix := loX; ix <= hiX; ix++ {
			wx := max(0, radius-abs(float32(ix)+.5-x))
			if wx <= 0 {
				continue
			}
			wt := wx * wy
			total += wt
			sx := max(0, min(m.size-1, ix))
			if m.depth[row+sx] >= z-bias {
				lit += wt
			}
		}
	}
	if total <= 0 {
		return 1
	}
	return lit / total
}

func dropShadowBounds(g *Geometry, st *geometryState) nt3dmath.AABB {
	if !g.Bounds.IsValid() {
		return g.Bounds
	}
	if st.restBounds.IsValid() {
		return st.restBounds
	}
	return g.Bounds
}

// dropDisc derives a geometry instance's drop shadow from its world bounds.
func dropDisc(g *Geometry, st *geometryState, world nt3dmath.Mat4) (center nt3dmath.Vec3, radius, strength float32, ok bool) {
	bounds := dropShadowBounds(g, st)
	if g.DropShadow.Strength <= 0 || !bounds.IsValid() {
		return
	}
	b := bounds.Transformed(world)
	center = nt3dmath.Vec3{X: (b.Min.X + b.Max.X) * .5, Y: (b.Min.Y + b.Max.Y) * .5, Z: b.Min.Z}
	if g.DropShadow.FixedFloor {
		center.Z = g.DropShadow.FloorZ
	}
	radius = g.DropShadow.Radius
	if radius == 0 {
		radius = max(b.Max.X-b.Min.X, b.Max.Y-b.Min.Y) * .5
	}
	strength = g.DropShadow.Strength
	ok = radius > 0
	return
}

const pointShadowMapSize = 1024

// Cube faces share the same convention in software and WGSL: +X,-X,+Y,-Y,+Z,-Z.
func pointShadowFace(v nt3dmath.Vec3) int {
	a := nt3dmath.Vec3{X: abs(v.X), Y: abs(v.Y), Z: abs(v.Z)}
	if a.X >= a.Y && a.X >= a.Z {
		if v.X < 0 {
			return 1
		}
		return 0
	}
	if a.Y >= a.Z {
		if v.Y < 0 {
			return 3
		}
		return 2
	}
	if v.Z < 0 {
		return 5
	}
	return 4
}

func fitSpotShadow(f *Frame, drawn []bool, index, size int) (v shadowView, ok bool) {
	light := f.Lighting.Lights[index]
	forward := light.Direction.Normalize()
	if forward == (nt3dmath.Vec3{}) {
		return v, false
	}
	maxZ := float32(0)
	found := false
	for i := range f.Draws {
		g := f.Draws[i].Geometry
		if !drawn[i] || !g.Bounds.IsValid() {
			continue
		}
		b := g.Bounds.Transformed(f.Draws[i].world())
		for _, x := range []float32{b.Min.X, b.Max.X} {
			for _, y := range []float32{b.Min.Y, b.Max.Y} {
				for _, z := range []float32{b.Min.Z, b.Max.Z} {
					dz := nt3dmath.Vec3{X: x, Y: y, Z: z}.Sub(light.Position).Dot(forward)
					if dz > maxZ {
						maxZ = dz
						found = true
					}
				}
			}
		}
	}
	if f.shadowFit.matches(light) && f.shadowFit.spotFound && f.shadowFit.spotMaxZ > maxZ {
		maxZ = f.shadowFit.spotMaxZ
		found = true
	}
	if !found || maxZ <= 1e-4 {
		return v, false
	}
	far := max(maxZ*1.01, 1e-3)
	if light.Range > 0 {
		far = min(far, light.Range)
	}
	near := far * 1e-4
	outer := min(light.outerRadians(), math.Pi*.495)
	tanHalf := float32(math.Tan(outer)) * (1 + 2/float32(size))
	cot := 1 / max(tanHalf, 1e-4)
	up := nt3dmath.Vec3{Z: 1}
	if forward.Z > .99 || forward.Z < -.99 {
		up = nt3dmath.Vec3{Y: 1}
	}
	right := forward.Cross(up).Normalize()
	up = right.Cross(forward)
	eye := light.Position
	k := far / (far - near)
	v = shadowView{
		texel:       2 * tanHalf / float32(size),
		size:        size,
		light:       index,
		perspective: true,
		matrix: nt3dmath.Mat4{
			cot * right.X, cot * up.X, k * forward.X, forward.X,
			cot * right.Y, cot * up.Y, k * forward.Y, forward.Y,
			cot * right.Z, cot * up.Z, k * forward.Z, forward.Z,
			-cot * right.Dot(eye), -cot * up.Dot(eye), -k * (forward.Dot(eye) + near), -forward.Dot(eye),
		},
	}
	return v, true
}

// fitShadows returns one orthographic view, one perspective spot view, or six
// 90-degree perspective cubemap views. Bounds include all drawn receivers,
// while Range can shorten positional-light depth.
func fitShadows(f *Frame, drawn []bool, size int) []shadowView {
	index := shadowCaster(f.Lighting)
	if index < 0 || size <= 0 {
		return nil
	}
	light := f.Lighting.Lights[index]
	switch light.Kind {
	case DirectionalLight:
		v, ok := fitShadow(f, drawn, size)
		if !ok {
			return nil
		}
		return []shadowView{v}
	case SpotLight:
		v, ok := fitSpotShadow(f, drawn, index, size)
		if !ok {
			return nil
		}
		return []shadowView{v}
	}
	far := float32(0)
	found := false
	for i := range f.Draws {
		g := f.Draws[i].Geometry
		if !drawn[i] || !g.Bounds.IsValid() {
			continue
		}
		found = true
		b := g.Bounds.Transformed(f.Draws[i].world())
		for _, x := range []float32{b.Min.X, b.Max.X} {
			for _, y := range []float32{b.Min.Y, b.Max.Y} {
				for _, z := range []float32{b.Min.Z, b.Max.Z} {
					delta := nt3dmath.Vec3{X: x, Y: y, Z: z}.Sub(light.Position)
					far = max(far, float32(math.Sqrt(float64(delta.Dot(delta)))))
				}
			}
		}
	}
	if f.shadowFit.matches(light) && f.shadowFit.pointFound {
		found = true
		far = max(far, f.shadowFit.pointFar)
	}
	if !found {
		return nil
	}
	far = max(far*1.01, 1e-3)
	if light.Range > 0 {
		far = min(far, light.Range)
	}
	near := far * 1e-4
	views := make([]shadowView, 6)
	for i, forward := range []nt3dmath.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}} {
		up := nt3dmath.Vec3{Z: 1}
		if i >= 4 {
			up = nt3dmath.Vec3{Y: 1}
		}
		right := forward.Cross(up).Normalize()
		up = right.Cross(forward)
		eye := light.Position
		k := far / (far - near)
		views[i] = shadowView{size: size, light: index, perspective: true, matrix: nt3dmath.Mat4{
			right.X, up.X, k * forward.X, forward.X,
			right.Y, up.Y, k * forward.Y, forward.Y,
			right.Z, up.Z, k * forward.Z, forward.Z,
			-right.Dot(eye), -up.Dot(eye), -k * (forward.Dot(eye) + near), -forward.Dot(eye),
		}}
	}
	return views
}

func rasterShadowTriangle(f *Frame, m *shadowMap, corners [3]clipCorner, material *Material, layer int) {
	var x, y, z [3]float32
	for k, c := range corners {
		if c.w <= 0 {
			return
		}
		x[k] = (c.x/c.w*.5 + .5) * float32(m.size)
		y[k] = (.5 - c.y/c.w*.5) * float32(m.size)
		z[k] = c.z / c.w
	}
	area := edge(x[0], y[0], x[1], y[1], x[2], y[2])
	sign := float32(-1)
	if material.doubleSided() && area > .000001 {
		sign = 1
	} else if area >= -.000001 {
		return
	}
	owns := func(a, b int) bool { dx, dy := (x[b]-x[a])*sign, (y[b]-y[a])*sign; return dy < 0 || dy == 0 && dx > 0 }
	own0, own1, own2 := owns(1, 2), owns(2, 0), owns(0, 1)
	loX, hiX := max(0, int(math.Floor(float64(min(x[0], x[1], x[2]))))), min(m.size-1, int(math.Ceil(float64(max(x[0], x[1], x[2])))))
	loY, hiY := max(0, int(math.Floor(float64(min(y[0], y[1], y[2]))))), min(m.size-1, int(math.Ceil(float64(max(y[0], y[1], y[2])))))
	for py := loY; py <= hiY; py++ {
		for px := loX; px <= hiX; px++ {
			cx, cy := float32(px)+.5, float32(py)+.5
			e0, e1, e2 := edge(x[1], y[1], x[2], y[2], cx, cy)*sign, edge(x[2], y[2], x[0], y[0], cx, cy)*sign, edge(x[0], y[0], x[1], y[1], cx, cy)*sign
			if e0 < 0 || e1 < 0 || e2 < 0 || e0 == 0 && !own0 || e1 == 0 && !own1 || e2 == 0 && !own2 {
				continue
			}
			a, b := e0*sign/area, e1*sign/area
			c := 1 - a - b
			d := a*z[0] + b*z[1] + c*z[2]
			if d < 0 || d > 1 {
				continue
			}
			if material != nil && material.cutout() && (material.Texture != nil || material.Shader != nil) {
				qa, qb, qc := a/corners[0].w, b/corners[1].w, c/corners[2].w
				sum := qa + qb + qc
				qa, qb, qc = qa/sum, qb/sum, qc/sum
				u, v, w := corners[0].uv, corners[1].uv, corners[2].uv
				uv := UV{qa*u.U + qb*v.U + qc*w.U, qa*u.V + qb*v.V + qc*w.V}
				tex := [4]float32{1, 1, 1, 1}
				if material.Texture != nil {
					tex = material.Texture.sampleLinearLayer(layer, uv, material.Repeat, 0, false)
				}
				alpha := tex[3]
				if material.Shader != nil {
					p := corners[0].world.Scale(qa).Add(corners[1].world.Scale(qb)).Add(corners[2].world.Scale(qc))
					n := corners[0].normal.Scale(qa).Add(corners[1].normal.Scale(qb)).Add(corners[2].normal.Scale(qc))
					if n.Dot(n) != 0 {
						n = n.Normalize()
						if sign > 0 {
							n = n.Scale(-1)
						}
					}
					var base [4]float32
					base[3] = alpha
					for k := range 3 {
						base[k] = tex[k] * (qa*corners[0].shade[k] + qb*corners[1].shade[k] + qc*corners[2].shade[k])
					}
					alpha = evalMaterialColor(material.Shader, p, n, f.viewAt(p), uv, UV{}, UV{}, base, 1)[3]
				}
				if alpha < material.threshold() {
					continue
				}
			}
			i := py*m.size + px
			m.depth[i] = min(m.depth[i], d)
		}
	}
}
