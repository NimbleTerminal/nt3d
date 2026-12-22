// Copyright (c) 2026 Neomantra Corp.

package nt3d

import "nimbleterminal.dev/nt3d/math"

// drawTransparentMesh draws a transparent mesh: its outline, its back faces,
// its front faces, and its crease lines.
func (sd *softwareDrawing) drawTransparentMesh(gi int) {
	f, mesh := sd.f, &sd.mesh
	g, world := &f.Draws[gi].Geometry, f.Draws[gi].world()
	sd.drawOutline(gi, outlineTransparent)
	verts := displacedVertices(g, world)
	m := f.Matrix.Mul(world)
	inverse, _ := world.InverseAffine()
	normals := inverse.Transpose()
	for _, side := range []int{backFaces, frontFaces} {
		mesh.clip = f.Draws[gi].Clip
		mesh.drawMeshSpans(&m, &world, &normals, &f.Draws[gi], g, verts, g.Material, side)
	}
	sd.drawCrease(gi)
}

// drawOIT draws the frame's transparent meshes in one unsorted pass, each
// fragment weighted by its depth and opacity, and resolves them over the
// opaque picture.
func (sd *softwareDrawing) drawOIT() {
	f, dst := sd.f, &sd.dst
	dst.accumulate()
	dst.oitAccum = make([]float32, len(sd.depth)*4)
	dst.oitReveal = make([]float32, len(sd.depth))
	for i := range dst.oitReveal {
		dst.oitReveal[i] = 1
	}
	dst.oitMode = true
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := &f.Draws[gi].Geometry
		if !sd.seen(gi) || !transparent(g) {
			continue
		}
		sd.drawTransparentMesh(gi)
	}
	dst.oitMode = false
	for i, rev := range dst.oitReveal {
		if rev >= .99999 {
			continue
		}
		wSum := max(dst.oitAccum[i*4+3], 1e-5)
		cov := 1 - rev
		off, a := i*4, dst.acc[i*3:i*3+3]
		for k := range 3 {
			avg := dst.oitAccum[i*4+k] / wSum
			a[k] = avg*cov + a[k]*(1-cov)
			sd.img.Pix[off+k] = dst.toPixel(a[k])
		}
	}
}

// drawBlended draws the frame's blended work over everything opaque, far to
// near in depth slices: each slice's transparent meshes, additive points and
// volumes, then its alpha points, ordered across geometries by the plan's
// keys, as the GPU does.
func (sd *softwareDrawing) drawBlended() {
	f, dst := sd.f, &sd.dst
	// validateFrame refuses a frame with too many alpha geometries, but it
	// plans at scale 1 and a supersampled culling frame draws a padded mask,
	// so the plan can still run over: the slots beyond the limit then draw
	// unsorted at the slice of their center, rather than overflowing a key.
	plan, err := f.planBlend(sd.drawn)
	overflow := make([][]int, blendSlices)
	if err != nil {
		for _, gi := range plan.slots[maxBlendSlots:] {
			b := blendBounds(&f.Draws[gi].Geometry)
			_, _, z, _ := f.Matrix.Mul(f.Draws[gi].world()).Transform(b.Min.Add(b.Max).Scale(.5))
			s := plan.sliceOf(z)
			overflow[s] = append(overflow[s], gi)
		}
		plan.slots = plan.slots[:maxBlendSlots]
	}
	lod := f.planLODScaled(&plan, sd.dst.scale)
	type slotDraw struct {
		g           *Geometry
		world       nt3dmath.Mat4
		m           nt3dmath.Mat4
		shFromWorld nt3dmath.Mat4
		step        int
		clip        []ClipPlane
		onTop       bool
	}
	slots := make([]slotDraw, len(plan.slots))
	// owners is each key's own slot: a shared slot's keys do not say which
	// cloud a splat is of.
	keys, indices, owners := make([]uint32, 0, plan.points), make([]uint32, 0, plan.points), make([]uint32, 0, plan.points)
	for slot, gi := range plan.slots {
		g, world := &f.Draws[gi].Geometry, f.Draws[gi].world()
		m := f.Matrix.Mul(world)
		inverse, _ := world.InverseAffine()
		slots[slot] = slotDraw{g, world, m, gaussianSHMatrix(g).Mul(inverse), sd.pointStep(g), f.Draws[gi].Clip, f.Draws[gi].OnTop}
		key := func(i uint32, f8 uint8) {
			_, _, z, w := m.Transform(g.Points[i].Position)
			if w <= 0 || z < 0 || z > w {
				return
			}
			keys, indices, owners = append(keys, plan.key(slot, z)), append(indices, packLOD(i, f8)), append(owners, uint32(slot))
		}
		if ranges := lod.slots[slot].ranges; ranges != nil {
			for _, r := range ranges {
				for _, i := range g.Clusters.Order[r.first : r.first+r.count] {
					key(i, r.f8)
				}
			}
			continue
		}
		for i := 0; i < len(g.Points); i += slots[slot].step {
			key(uint32(i), 255)
		}
	}
	var sorter pointSorter
	order := sorter.sortKeys(keys)
	next := 0 // The first sorted point not yet drawn.
	for slice, list := range plan.bySlice {
		for _, gi := range list {
			g, world := &f.Draws[gi].Geometry, f.Draws[gi].world()
			if g.Volume != nil {
				dst.drawVolume(f, &f.Draws[gi])
				continue
			}
			m := f.Matrix.Mul(world)
			// Under order-independent transparency the mesh is already
			// drawn: the geometry is here for its additive points.
			if transparent(g) && !f.OIT {
				sd.drawTransparentMesh(gi)
			}
			if blendedPoints(g) && g.PointStyle.Blend == AdditiveBlend {
				sd.drawPointsUnsorted(g, world, &m, f.Draws[gi].Clip, f.Draws[gi].OnTop)
			}
		}
		for _, gi := range overflow[slice] {
			g, world := &f.Draws[gi].Geometry, f.Draws[gi].world()
			m := f.Matrix.Mul(world)
			sd.drawPointsUnsorted(g, world, &m, f.Draws[gi].Clip, f.Draws[gi].OnTop)
		}
		for ; next < len(order) && int(keys[order[next]]>>22) == slice; next++ {
			s := &slots[owners[order[next]]]
			i, scale := unpackLOD(indices[order[next]])
			sd.drawPoint(s.g, s.world, &s.m, int(i), s.step, s.shFromWorld, scale, s.clip, s.onTop)
		}
	}
	for _, gi := range plan.onTop {
		g, world := &f.Draws[gi].Geometry, f.Draws[gi].world()
		m := f.Matrix.Mul(world)
		sd.drawPointsUnsorted(g, world, &m, f.Draws[gi].Clip, true)
	}
}
