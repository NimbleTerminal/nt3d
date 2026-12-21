// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"math"
	"nimbleterminal.dev/nt3d/math"
	"sync/atomic"
)

// Primitive identifies the kind of geometry primitive hit by Pick.
type Primitive uint8

// Pickable primitive kinds.
const (
	PointPrimitive Primitive = iota
	TrianglePrimitive
	BoxPrimitive
	LinePrimitive
	ArrowPrimitive
)

// Hit identifies a primitive in its original local geometry. Position is world
// space. Datum is the application ID for points, boxes, and arrows; for meshes
// and lines it is the original triangle or segment index.
type Hit struct {
	Node          NodeID
	Name          string
	Data          any // The node's Scene.SetNodeData value.
	Primitive     Primitive
	Index, Datum  int
	Position      nt3dmath.Vec3
	WorldPosition [3]float64
	Depth         float32
}

// Pick tests visible instances against a pixel coordinate. Meshes use actual
// ray/triangle intersections; points and strokes use screen-space tolerance.
// Frame must come from this scene and camera, without an altered Matrix.
// The first pick of a large mesh starts indexing its triangles in the
// background; later picks use the index until the geometry changes. Until
// then, and for frames made elsewhere or older than the scene's geometry,
// triangles are tested one by one. Call Pick on the goroutine that edits the
// scene. GPU boxes (Geometry.GPUBoxes), whose records only the GPU holds,
// are neither picked nor occluding here; GPUSession.RequestPick covers them.
//
// When a candidate node's CPU data was released by GPUSession.SetReleaseCPU,
// Pick returns nil rather than risking a wrong hit behind it; call TryPick to
// receive the ErrCPUReleased error naming the node, set Geometry.KeepCPU (and
// Texture.SetKeepCPU) on CPU-picked nodes, or use GPUSession.RequestPick.
func (s *Scene) Pick(camera Camera, f Frame, x, y, tolerance float32) *Hit {
	hit, _ := s.TryPick(camera, f, x, y, tolerance)
	return hit
}

// TryPick performs the same CPU ray pick as Pick and returns an error wrapping
// ErrCPUReleased naming the node when any candidate draw along the pick ray had
// its CPU geometry or cutout/sprite texture released after GPU upload.
func (s *Scene) TryPick(camera Camera, f Frame, x, y, tolerance float32) (*Hit, error) {
	if err := validateDrawOrder(f.DrawOrder, len(f.Draws)); err != nil {
		return nil, err
	}
	if x < 0 || y < 0 || x >= float32(f.Width) || y >= float32(f.Height) || !validFloat(x, y, tolerance) || tolerance < 0 {
		return nil, nil
	}
	relCam := camera.relativeTo(f.Origin)
	ray := relCam.RayFromPixel(x, y, f.Width, f.Height)
	best := float32(math.Inf(1))
	var hit *Hit
	drawn := f.drawn(1)
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		g := f.Draws[i].Geometry
		inst := &f.Draws[i]
		// GPU boxes' and GPU points' records are on the GPU, out of a CPU pick's reach.
		if !drawn[i] || inst.state.cameraOccluded || g.GPUBoxes != nil || g.GPUPoints != nil || edgeOn(g) || g.Billboard != nil && (g.Billboard.NoPick || len(g.Vertices) > 0 && g.Vertices[0].Color.A == 0) {
			continue // Edge-on geometry shows only at silhouettes; the surface beneath is picked.
		}
		inv, ok := inst.world().InverseAffine()
		if !ok {
			continue
		}
		localRay := nt3dmath.Ray{Origin: inv.Point(ray.Origin), Direction: inv.Direction(ray.Direction)}
		if inst.pointCount() > 0 && !f.pointsOutOfReach(inst, x, y, tolerance) {
			if (len(g.Points) == 0 && inst.state.cpuReleased()) || g.PointStyle.Texture.isCPUReleased() {
				return nil, cpuReleasedDrawError(inst)
			}
		}
		if inst.indexCount() >= 3 && rayHitsMeshBounds(localRay, g.Bounds) {
			if (len(g.Indices) == 0 && inst.state.cpuReleased()) || (g.Material != nil && g.Material.cutout() && g.Material.Texture.isCPUReleased()) {
				return nil, cpuReleasedDrawError(inst)
			}
		}
		if inst.boxCount()+inst.lineCount()+inst.arrowCount() > 0 && len(g.Boxes)+len(g.Lines)+len(g.Arrows) == 0 && inst.state.cpuReleased() {
			return nil, cpuReleasedDrawError(inst)
		}
		// set keeps a hit at local point p if it is in front of the best,
		// as renderers keep what they draw: depth biased as the primitive is,
		// and a tie going to the later draw. The pixel is in view, so only
		// depth clips: a point's center may lie off screen.
		set := func(kind Primitive, index, datum int, p nt3dmath.Vec3, bias float32) {
			world := inst.world().Point(p)
			// What the node's clip planes cut away is not drawn, and so not
			// picked: a line where it is hit, a point by its center.
			// Gaussian splats are not cut.
			if len(inst.Clip) > 0 && !(kind == PointPrimitive && g.PointStyle.Shape == GaussianPoint) && inst.clipped(world) {
				return
			}
			_, _, z, w := f.Matrix.Transform(world)
			if w <= 0 || z < 0 || z > w {
				return
			}
			// A draw on top has its lines and points at the near plane.
			if inst.OnTop && (kind == LinePrimitive || kind == ArrowPrimitive || kind == PointPrimitive && g.PointStyle.Shape != GaussianPoint) {
				z, bias = 0, 0
			}
			if z/w+bias > best {
				return
			}
			best = z/w + bias
			wp := [3]float64{
				f.Origin[0] + float64(world.X),
				f.Origin[1] + float64(world.Y),
				f.Origin[2] + float64(world.Z),
			}
			hit = &Hit{
				Node:          inst.Node,
				Name:          inst.Name,
				Data:          inst.Data,
				Primitive:     kind,
				Index:         index,
				Datum:         datum,
				Position:      nt3dmath.Vec3{X: float32(wp[0]), Y: float32(wp[1]), Z: float32(wp[2])},
				WorldPosition: wp,
				Depth:         z / w,
			}
		}
		for j, p := range g.Points {
			if j == 0 && f.pointsOutOfReach(inst, x, y, tolerance) {
				break // None of the draw's points can reach the pixel.
			}
			cx, cy, cz, cw := f.Matrix.Transform(inst.world().Point(p.Position))
			if cw <= 0 || cz < 0 || cz > cw {
				continue
			}
			px, py := (cx/cw+1)*float32(f.Width)*.5, (1-cy/cw)*float32(f.Height)*.5
			if g.PointStyle.Texture != nil {
				if !g.PointStyle.Texture.valid() {
					continue
				}
				r := f.pointRadius(g.PointStyle, p.Radius, cw, 1)
				dx, dy := x-px, y-py
				if max(dx, -dx) <= max(tolerance, r) && max(dy, -dy) <= max(tolerance, r) {
					alpha := g.PointStyle.spriteSample(p, (dx/r+1)*.5, (dy/r+1)*.5)[3]
					if g.PointStyle.Blend == OpaqueBlend && alpha >= .5 || g.PointStyle.Blend != OpaqueBlend && alpha*float32(p.Color.A) > 0 {
						set(PointPrimitive, j, p.Datum, p.Position, 0)
					}
				}
				continue
			}
			if r := max(tolerance, f.pointRadius(g.PointStyle, p.Radius, cw, 1)); (px-x)*(px-x)+(py-y)*(py-y) <= r*r {
				set(PointPrimitive, j, p.Datum, p.Position, 0)
			}
		}
		if index := s.pickIndex(f, i); index != nil {
			if tri, t, ok := index.nearest(&g, localRay, func(tri int, u, w float32) bool { return cutAt(&g, tri, u, w) || clipCutAt(inst, &g, tri, u, w) }); ok {
				set(TrianglePrimitive, tri, tri, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
			}
		} else if len(g.Indices) >= 3 && rayHitsMeshBounds(localRay, g.Bounds) {
			verts := displacedVertices(&g, inst.world())
			twoSided := g.Material.doubleSided()
			for j := 0; j+2 < len(g.Indices); j += 3 {
				i0, i1, i2 := int(g.Indices[j]), int(g.Indices[j+1]), int(g.Indices[j+2])
				if i0 >= len(verts) || i1 >= len(verts) || i2 >= len(verts) {
					continue
				}
				a, b, c := verts[i0].Position, verts[i1].Position, verts[i2].Position
				if t, u, w, ok := rayTriangleSided(localRay, a, b, c, twoSided); ok && !cutAt(&g, j/3, u, w) && !clipCutAt(inst, &g, j/3, u, w) {
					set(TrianglePrimitive, j/3, j/3, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
				}
			}
		}
		for j, b := range g.Boxes {
			if t, ok := rayBox(localRay, b); ok {
				set(BoxPrimitive, j, b.Datum, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
			}
		}
		// Strokes end square at their ends, as they are drawn.
		stroke := func(kind Primitive, index, datum int, a, b nt3dmath.Vec3, width, head, bias float32) {
			projected, ok := projectStroke(f, inst.world().Point(a), inst.world().Point(b))
			if !ok {
				return
			}
			rx, ry := x-projected.a.x, y-projected.a.y
			along := rx*projected.dx + ry*projected.dy
			side := abs(-rx*projected.dy + ry*projected.dx)
			limit := max(tolerance, lineWidth(width)*.5)
			hl, hw := projected.head(head, lineWidth(width))
			if hl > 0 && along > projected.length-hl && along <= projected.length {
				// The head narrows to its point, the shaft ending where it begins.
				limit = max(tolerance, hw*(projected.length-along)/hl)
			}
			if projected.length < 1e-5 {
				if abs(rx) > limit || abs(ry) > limit {
					return
				}
			} else if along < 0 || along > projected.length || side > limit {
				return
			}
			t := float32(0)
			if projected.length > 1e-5 {
				t = max(0, min(1, along/projected.length))
			}
			t = projected.worldT(t)
			set(kind, index, datum, a.Scale(1-t).Add(b.Scale(t)), bias)
		}
		for j := 0; j+1 < len(g.Lines); j += 2 {
			stroke(LinePrimitive, j/2, j/2, g.Lines[j].Position, g.Lines[j+1].Position, g.LineWidth, 0, lineBias)
		}
		for j, a := range g.Arrows {
			stroke(ArrowPrimitive, j, a.Datum, a.Start, a.End, a.Width, a.HeadSize, 0)
		}
	}
	return hit, nil
}

// rayTriangle follows the renderer's counterclockwise, front-face convention.
// It returns the ray parameter of the hit and its barycentric weights toward
// b and c.
func rayTriangle(r nt3dmath.Ray, a, b, c nt3dmath.Vec3) (t, u, w float32, ok bool) {
	return rayTriangleSided(r, a, b, c, false)
}

func rayTriangleSided(r nt3dmath.Ray, a, b, c nt3dmath.Vec3, twoSided bool) (t, u, w float32, ok bool) {
	edge1, edge2 := b.Sub(a), c.Sub(a)
	p := r.Direction.Cross(edge2)
	det := edge1.Dot(p)
	if twoSided {
		if det > -1e-8 && det < 1e-8 {
			return 0, 0, 0, false
		}
	} else if det <= 1e-8 {
		return 0, 0, 0, false
	}
	invDet := 1 / det
	v := r.Origin.Sub(a)
	u = v.Dot(p) * invDet
	if u < 0 || u > 1 {
		return 0, 0, 0, false
	}
	q := v.Cross(edge1)
	w = r.Direction.Dot(q) * invDet
	if w < 0 || u+w > 1 {
		return 0, 0, 0, false
	}
	t = edge2.Dot(q) * invDet
	return t, u, w, t >= 0
}

// clipCutAt reports whether a draw's clip planes cut away the point of
// triangle tri with barycentric weights u and w toward its second and third
// corners: renderers draw nothing there, so a pick goes through.
func clipCutAt(d *Draw, g *Geometry, tri int, u, w float32) bool {
	i := 3 * tri
	if len(d.Clip) == 0 || i+2 >= len(g.Indices) {
		return false
	}
	ia, ib, ic := int(g.Indices[i]), int(g.Indices[i+1]), int(g.Indices[i+2])
	if ia >= len(g.Vertices) || ib >= len(g.Vertices) || ic >= len(g.Vertices) {
		return false
	}
	a, b, c := g.Vertices[ia].Position, g.Vertices[ib].Position, g.Vertices[ic].Position
	return d.clipped(d.world().Point(a.Add(b.Sub(a).Scale(u)).Add(c.Sub(a).Scale(w))))
}

// cutAt reports whether a cutout material cuts out the point of triangle tri
// with barycentric weights u and w toward its second and third corners: its
// texture's alpha falls below the threshold, so renderers draw nothing there.
func cutAt(g *Geometry, tri int, u, w float32) bool {
	m := g.Material
	if m == nil || !m.cutout() || m.Texture == nil || !m.Texture.valid() {
		return false
	}
	i := 3 * tri
	var layer int
	if i < len(g.Indices) {
		layer = vertexLayer(g.Layer, g.Indices[i])
	}
	var uv UV
	if len(g.UV) > 0 {
		if i+2 >= len(g.Indices) {
			return false
		}
		ia, ib, ic := int(g.Indices[i]), int(g.Indices[i+1]), int(g.Indices[i+2])
		if ia >= len(g.UV) || ib >= len(g.UV) || ic >= len(g.UV) {
			return false
		}
		a, b, c := g.UV[ia], g.UV[ib], g.UV[ic]
		s := 1 - u - w
		uv = materialUV(m, UV{s*a.U + u*b.U + w*c.U, s*a.V + u*b.V + w*c.V})
	}
	// Sampled full size and compared against the threshold itself, so a
	// click goes through where the picture does. A far-off pixel is drawn
	// from a coarser level, so a pick there can differ at a strand's edge.
	return m.Texture.sampleLinearLayer(layer, uv, m.Repeat, 0, false)[3] < m.threshold()
}
func rayBox(r nt3dmath.Ray, b Box) (float32, bool) {
	lo, hi := float32(0), float32(math.Inf(1))
	o, d, a, size := components(r.Origin), components(r.Direction), components(b.Min), components(b.Size)
	for i := range 3 {
		if d[i] == 0 {
			if o[i] < a[i] || o[i] > a[i]+size[i] {
				return 0, false
			}
			continue
		}
		x, y := (a[i]-o[i])/d[i], (a[i]+size[i]-o[i])/d[i]
		if x > y {
			x, y = y, x
		}
		lo = max(lo, x)
		hi = min(hi, y)
		if hi < lo {
			return 0, false
		}
	}
	return lo, true
}

// SetPickIndexing chooses whether Pick indexes large meshes. It does by
// default, which costs a background build of about a third of a second and
// 28 bytes a triangle (40 MB for 1.5M triangles), repaid when a mesh is
// picked often, as on hover. Turn it off where picks are rare; they then test every
// triangle, which takes milliseconds. Turning it off drops indexes already
// built, shared geometry's included; a build under way finishes and is
// discarded.
func (s *Scene) SetPickIndexing(on bool) {
	s.noPickIndex = !on
	if !on {
		for _, n := range s.nodes {
			n.pickIndex = nil
			if n.shared != nil {
				n.shared.pick = nil
			}
		}
	}
}

// SetNodePickIndexing chooses whether Pick indexes one node's mesh, as
// SetPickIndexing does for the whole scene; a node is indexed only when both
// allow it. The choice belongs to the node and outlasts its geometry, so a
// large mesh that is never picked, such as terrain or a backdrop, need not
// pay for an index while the models around it are indexed. Turning it off
// drops the node's own index, but not shared geometry's, which other nodes
// may still use.
func (s *Scene) SetNodePickIndexing(id NodeID, on bool) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	n.noPickIndex = !on
	if !on {
		n.pickIndex = nil
	}
	return nil
}

// bvhSlot receives the triangle index of one geometry, built on another
// goroutine. Geometry is immutable once set, so the build only reads it; a
// slot belongs to one geometry and is dropped with it.
type bvhSlot struct {
	index atomic.Pointer[meshBVH]
	done  chan struct{}
}

// pickIndex returns the triangle index for a frame's geometry once it is
// built, or nil. The first pick of a large mesh starts the build and is
// answered triangle by triangle meanwhile: that takes milliseconds, and the
// build far longer, which a click should not wait for. Small meshes and
// frames that do not show the node's current geometry are never indexed.
func (s *Scene) pickIndex(f Frame, i int) *meshBVH {
	g := &f.Draws[i].Geometry
	if s == nil || s.noPickIndex || g.Displacement != nil || len(g.Indices)/3 < bvhLinear || f.Draws[i].Revision == 0 {
		return nil
	}
	n := s.nodes[f.Draws[i].Node]
	if n == nil || n.noPickIndex {
		return nil
	}
	geometry, slot := n.pickTarget(f.Draws[i].Revision)
	if geometry == nil || len(g.Indices) < len(geometry.Indices) || len(g.Vertices) < len(geometry.Vertices) {
		return nil
	}
	if *slot == nil {
		built := &bvhSlot{done: make(chan struct{})}
		*slot = built
		go func() {
			built.index.Store(buildBVH(geometry))
			close(built.done)
		}()
	}
	return (*slot).index.Load()
}

// WarmPickIndices starts building triangle pick indexes in the background for
// all eligible static meshes currently in the scene, so the first interactive
// Pick uses the index without waiting for a lazy first-click trigger. It
// returns a channel that closes when all started and in-flight index builds
// have finished. Call WarmPickIndices on the goroutine that edits the scene.
func (s *Scene) WarmPickIndices() <-chan struct{} {
	closed := make(chan struct{})
	close(closed)
	if s == nil || s.noPickIndex {
		return closed
	}
	var waits []<-chan struct{}
	seen := make(map[*bvhSlot]bool)
	warm := func(g *Geometry, slot **bvhSlot) {
		if g.Displacement != nil || len(g.Indices)/3 < bvhLinear || edgeOn(*g) || g.Billboard != nil && (g.Billboard.NoPick || len(g.Vertices) > 0 && g.Vertices[0].Color.A == 0) {
			return
		}
		if *slot == nil {
			built, geometry := &bvhSlot{done: make(chan struct{})}, g
			*slot = built
			go func() {
				built.index.Store(buildBVH(geometry))
				close(built.done)
			}()
		}
		if !seen[*slot] {
			seen[*slot] = true
			if (*slot).index.Load() == nil {
				waits = append(waits, (*slot).done)
			}
		}
	}
	for _, id := range s.order {
		n := s.nodes[id]
		if n == nil || n.noPickIndex || n.deformation != nil || n.geometry == nil {
			continue
		}
		if len(n.lod) > 0 {
			for i := range n.lod {
				l := &n.lod[i]
				slot := &l.pickIndex
				if l.shared != nil {
					slot = &l.shared.pick
				}
				warm(&l.geometry.Geometry, slot)
			}
			continue
		}
		slot := &n.pickIndex
		if n.shared != nil {
			slot = &n.shared.pick
		}
		warm(&n.geometry.Geometry, slot)
	}
	if len(waits) == 0 {
		return closed
	}
	done := make(chan struct{})
	go func() {
		for _, w := range waits {
			<-w
		}
		close(done)
	}()
	return done
}

// Unproject reconstructs the world-space position of pixel (x, y) in
// [0, Width] x [0, Height] at normalized device depth in [0, 1] using the
// inverse of Frame.Matrix. It returns false if the coordinates or depth are
// out of range or Frame.Matrix is not invertible.
func (f Frame) Unproject(x, y, depth float32) (nt3dmath.Vec3, bool) {
	if f.Width <= 0 || f.Height <= 0 || x < 0 || y < 0 || x > float32(f.Width) || y > float32(f.Height) || depth < 0 || depth > 1 || !validFloat(x, y, depth) {
		return nt3dmath.Vec3{}, false
	}
	inv, ok := f.Matrix.Inverse()
	if !ok {
		return nt3dmath.Vec3{}, false
	}
	a, b, c, d := inv.Transform(nt3dmath.Vec3{
		X: 2*x/float32(f.Width) - 1,
		Y: 1 - 2*y/float32(f.Height),
		Z: depth,
	})
	if abs(d) < 1e-8 || !validFloat(a, b, c, d) {
		return nt3dmath.Vec3{}, false
	}
	return nt3dmath.Vec3{X: a / d, Y: b / d, Z: c / d}, true
}

// rayHitsMeshBounds reports whether a ray may meet a mesh: one without valid
// bounds may be anywhere.
func rayHitsMeshBounds(r nt3dmath.Ray, b nt3dmath.AABB) bool {
	return !b.IsValid() || b.Hits(r)
}

func (s *Scene) hasUnindexedLargeMesh(f Frame) bool {
	drawn := f.drawn(1)
	for i := range f.Draws {
		g := f.Draws[i].Geometry
		if !drawn[i] || len(g.Indices)/3 < bvhLinear || edgeOn(g) || g.Billboard != nil && (g.Billboard.NoPick || len(g.Vertices) > 0 && g.Vertices[0].Color.A == 0) {
			continue
		}
		if s == nil || g.Displacement != nil {
			return true
		}
		n := s.nodes[f.Draws[i].Node]
		if n == nil || n.noPickIndex || s.noPickIndex || f.Draws[i].Revision == 0 {
			return true
		}
		_, slot := n.pickTarget(f.Draws[i].Revision)
		if slot == nil || *slot == nil || (*slot).index.Load() == nil {
			return true
		}
	}
	return false
}

func (s *Scene) pickWithGPUDepth(camera Camera, f Frame, x, y, tolerance float32, gpuWorld nt3dmath.Vec3, gpuDepth float32, gpuOK bool) *Hit {
	if validateDrawOrder(f.DrawOrder, len(f.Draws)) != nil {
		return nil
	}
	if x < 0 || y < 0 || x >= float32(f.Width) || y >= float32(f.Height) || !validFloat(x, y, tolerance) || tolerance < 0 {
		return nil
	}
	relCam := camera.relativeTo(f.Origin)
	ray := relCam.RayFromPixel(x, y, f.Width, f.Height)
	best := float32(math.Inf(1))
	var hit *Hit
	drawn := f.drawn(1)
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		g := f.Draws[i].Geometry
		inst := &f.Draws[i]
		if !drawn[i] || edgeOn(g) || g.Billboard != nil && (g.Billboard.NoPick || len(g.Vertices) > 0 && g.Vertices[0].Color.A == 0) {
			continue
		}
		inv, ok := inst.world().InverseAffine()
		if !ok {
			continue
		}
		localRay := nt3dmath.Ray{Origin: inv.Point(ray.Origin), Direction: inv.Direction(ray.Direction)}
		if inst.pointCount() > 0 && !f.pointsOutOfReach(inst, x, y, tolerance) {
			if (len(g.Points) == 0 && inst.state.cpuReleased()) || g.PointStyle.Texture.isCPUReleased() {
				return nil
			}
		}
		if inst.indexCount() >= 3 && rayHitsMeshBounds(localRay, g.Bounds) {
			if (len(g.Indices) == 0 && inst.state.cpuReleased()) || (g.Material != nil && g.Material.cutout() && g.Material.Texture.isCPUReleased()) {
				return nil
			}
		}
		if inst.boxCount()+inst.lineCount()+inst.arrowCount() > 0 && len(g.Boxes)+len(g.Lines)+len(g.Arrows) == 0 && inst.state.cpuReleased() {
			return nil
		}
		set := func(kind Primitive, index, datum int, p nt3dmath.Vec3, bias float32) {
			world := inst.world().Point(p)
			// What the node's clip planes cut away is not drawn, and so not
			// picked: a line where it is hit, a point by its center.
			// Gaussian splats are not cut.
			if len(inst.Clip) > 0 && !(kind == PointPrimitive && g.PointStyle.Shape == GaussianPoint) && inst.clipped(world) {
				return
			}
			_, _, z, w := f.Matrix.Transform(world)
			if w <= 0 || z < 0 || z > w {
				return
			}
			// A draw on top has its lines and points at the near plane.
			if inst.OnTop && (kind == LinePrimitive || kind == ArrowPrimitive || kind == PointPrimitive && g.PointStyle.Shape != GaussianPoint) {
				z, bias = 0, 0
			}
			if z/w+bias > best {
				return
			}
			best = z/w + bias
			wp := [3]float64{
				f.Origin[0] + float64(world.X),
				f.Origin[1] + float64(world.Y),
				f.Origin[2] + float64(world.Z),
			}
			hit = &Hit{
				Node:          inst.Node,
				Name:          inst.Name,
				Data:          inst.Data,
				Primitive:     kind,
				Index:         index,
				Datum:         datum,
				Position:      nt3dmath.Vec3{X: float32(wp[0]), Y: float32(wp[1]), Z: float32(wp[2])},
				WorldPosition: wp,
				Depth:         z / w,
			}
		}
		for j, p := range g.Points {
			if j == 0 && f.pointsOutOfReach(inst, x, y, tolerance) {
				break // None of the draw's points can reach the pixel.
			}
			cx, cy, cz, cw := f.Matrix.Transform(inst.world().Point(p.Position))
			if cw <= 0 || cz < 0 || cz > cw {
				continue
			}
			px, py := (cx/cw+1)*float32(f.Width)*.5, (1-cy/cw)*float32(f.Height)*.5
			if g.PointStyle.Texture != nil {
				if !g.PointStyle.Texture.valid() {
					continue
				}
				r := f.pointRadius(g.PointStyle, p.Radius, cw, 1)
				dx, dy := x-px, y-py
				if max(dx, -dx) <= max(tolerance, r) && max(dy, -dy) <= max(tolerance, r) {
					alpha := g.PointStyle.spriteSample(p, (dx/r+1)*.5, (dy/r+1)*.5)[3]
					if g.PointStyle.Blend == OpaqueBlend && alpha >= .5 || g.PointStyle.Blend != OpaqueBlend && alpha*float32(p.Color.A) > 0 {
						set(PointPrimitive, j, p.Datum, p.Position, 0)
					}
				}
				continue
			}
			if r := max(tolerance, f.pointRadius(g.PointStyle, p.Radius, cw, 1)); (px-x)*(px-x)+(py-y)*(py-y) <= r*r {
				set(PointPrimitive, j, p.Datum, p.Position, 0)
			}
		}
		if index := s.pickIndex(f, i); index != nil {
			if tri, t, ok := index.nearest(&g, localRay, func(tri int, u, w float32) bool { return cutAt(&g, tri, u, w) || clipCutAt(inst, &g, tri, u, w) }); ok {
				set(TrianglePrimitive, tri, tri, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
			}
		} else if len(g.Indices) >= 3 && rayHitsMeshBounds(localRay, g.Bounds) {
			verts := displacedVertices(&g, inst.world())
			twoSided := g.Material.doubleSided()
			matchedGPU := false
			if gpuOK && len(g.Indices)/3 >= bvhLinear && !transparent(&g) {
				localHit := inv.Point(gpuWorld)
				ext := g.Bounds.Max.Sub(g.Bounds.Min)
				diag := float32(math.Sqrt(float64(ext.Dot(ext))))
				eps := max(float32(1e-2), diag*0.025)
				minX, maxX := localHit.X-eps, localHit.X+eps
				minY, maxY := localHit.Y-eps, localHit.Y+eps
				minZ, maxZ := localHit.Z-eps, localHit.Z+eps
				if !g.Bounds.IsValid() ||
					(localHit.X >= g.Bounds.Min.X-eps && localHit.X <= g.Bounds.Max.X+eps &&
						localHit.Y >= g.Bounds.Min.Y-eps && localHit.Y <= g.Bounds.Max.Y+eps &&
						localHit.Z >= g.Bounds.Min.Z-eps && localHit.Z <= g.Bounds.Max.Z+eps) {
					prevBest := best
					for j := 0; j+2 < len(g.Indices); j += 3 {
						i0, i1, i2 := int(g.Indices[j]), int(g.Indices[j+1]), int(g.Indices[j+2])
						if i0 >= len(verts) || i1 >= len(verts) || i2 >= len(verts) {
							continue
						}
						a, b, c := verts[i0].Position, verts[i1].Position, verts[i2].Position
						if max(a.X, max(b.X, c.X)) < minX || min(a.X, min(b.X, c.X)) > maxX ||
							max(a.Y, max(b.Y, c.Y)) < minY || min(a.Y, min(b.Y, c.Y)) > maxY ||
							max(a.Z, max(b.Z, c.Z)) < minZ || min(a.Z, min(b.Z, c.Z)) > maxZ {
							continue
						}
						if t, u, w, ok := rayTriangleSided(localRay, a, b, c, twoSided); ok && !cutAt(&g, j/3, u, w) && !clipCutAt(inst, &g, j/3, u, w) {
							set(TrianglePrimitive, j/3, j/3, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
						}
					}
					if best < prevBest && abs(best-gpuDepth) <= 2e-2 {
						matchedGPU = true
					}
				}
			}
			if !matchedGPU {
				for j := 0; j+2 < len(g.Indices); j += 3 {
					i0, i1, i2 := int(g.Indices[j]), int(g.Indices[j+1]), int(g.Indices[j+2])
					if i0 >= len(verts) || i1 >= len(verts) || i2 >= len(verts) {
						continue
					}
					a, b, c := verts[i0].Position, verts[i1].Position, verts[i2].Position
					if t, u, w, ok := rayTriangleSided(localRay, a, b, c, twoSided); ok && !cutAt(&g, j/3, u, w) && !clipCutAt(inst, &g, j/3, u, w) {
						set(TrianglePrimitive, j/3, j/3, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
					}
				}
			}
		}
		for j, b := range g.Boxes {
			if t, ok := rayBox(localRay, b); ok {
				set(BoxPrimitive, j, b.Datum, localRay.Origin.Add(localRay.Direction.Scale(t)), 0)
			}
		}
		stroke := func(kind Primitive, index, datum int, a, b nt3dmath.Vec3, width, head, bias float32) {
			projected, ok := projectStroke(f, inst.world().Point(a), inst.world().Point(b))
			if !ok {
				return
			}
			rx, ry := x-projected.a.x, y-projected.a.y
			along := rx*projected.dx + ry*projected.dy
			side := abs(-rx*projected.dy + ry*projected.dx)
			limit := max(tolerance, lineWidth(width)*.5)
			hl, hw := projected.head(head, lineWidth(width))
			if hl > 0 && along > projected.length-hl && along <= projected.length {
				// The head narrows to its point, the shaft ending where it begins.
				limit = max(tolerance, hw*(projected.length-along)/hl)
			}
			if projected.length < 1e-5 {
				if abs(rx) > limit || abs(ry) > limit {
					return
				}
			} else if along < 0 || along > projected.length || side > limit {
				return
			}
			t := float32(0)
			if projected.length > 1e-5 {
				t = max(0, min(1, along/projected.length))
			}
			t = projected.worldT(t)
			set(kind, index, datum, a.Scale(1-t).Add(b.Scale(t)), bias)
		}
		for j := 0; j+1 < len(g.Lines); j += 2 {
			stroke(LinePrimitive, j/2, j/2, g.Lines[j].Position, g.Lines[j+1].Position, g.LineWidth, 0, lineBias)
		}
		for j, a := range g.Arrows {
			stroke(ArrowPrimitive, j, a.Datum, a.Start, a.End, a.Width, a.HeadSize, 0)
		}
	}
	return hit
}

// PointsReach reports whether any point of the frame's draw i, f.Draws[i],
// may be picked at pixel (x, y) within tolerance, as Scene.Pick takes them:
// it is the test a pick makes before it looks at a draw's points, for a
// picker of one's own to make too. The draw's bounds, grown by as far as
// its points reach on screen (a pixel radius as it is, a world radius as
// large as it looks at the bounds' nearest depth) and by the tolerance,
// are tested against the pixel, so a large point near the pixel counts.
//
// False is certain: no point of the draw is picked there, and its points
// need not be looked at. True is not: the points may still all miss. A
// draw whose geometry has no Bounds is always in reach, as nothing says
// where its points are; a draw with no points, and an i the frame does not
// have, never are. Draw.Hidden is not consulted.
func (f Frame) PointsReach(i int, x, y, tolerance float32) bool {
	if i < 0 || i >= len(f.Draws) || f.Draws[i].pointCount() == 0 {
		return false
	}
	return !f.pointsOutOfReach(&f.Draws[i], x, y, tolerance)
}

// pointsOutOfReach reports whether none of d's points can be picked at pixel
// (x, y) within tolerance: its bounds, grown by as far as its points reach on
// screen and by the tolerance, lie wholly to one side of the pixel. A pick of
// a frame of many clouds then tests only the points of the ones under it. A
// draw without bounds is always in reach.
func (f Frame) pointsOutOfReach(d *Draw, x, y, tolerance float32) bool {
	g := &d.Geometry
	if !g.Bounds.IsValid() || f.Width < 1 || f.Height < 1 {
		return false
	}
	// How far a point may reach on screen: the largest radius the scene
	// measured, in pixels as it is or, for a world radius, as large as it
	// looks at the nearest depth of the bounds (pointRadius). Without a
	// measure, as far as any point may.
	world := f.Matrix.Mul(d.world())
	radius := float32(32) // The most a pixel radius may be.
	if g.PointStyle.Units == WorldUnits {
		radius = MaxPointPixels
	}
	if most := d.state.maxPointRadius; most > 0 {
		if g.PointStyle.Units != WorldUnits {
			radius = min(radius, most)
		} else {
			nearest := float32(math.Inf(1))
			for corner := range 8 {
				p := g.Bounds.Min
				if corner&1 != 0 {
					p.X = g.Bounds.Max.X
				}
				if corner&2 != 0 {
					p.Y = g.Bounds.Max.Y
				}
				if corner&4 != 0 {
					p.Z = g.Bounds.Max.Z
				}
				_, _, _, w := world.Transform(p)
				nearest = min(nearest, w)
			}
			if nearest > 0 {
				radius = min(radius, f.pointRadius(g.PointStyle, most, nearest, 1))
			}
		}
	}
	// The view volume narrowed to the pixel's neighborhood: clip space moved
	// so the pixel is its middle and scaled so the reach is its half width.
	reach := tolerance + radius + 1
	rx, ry := 2*reach/float32(f.Width), 2*reach/float32(f.Height)
	nx, ny := 2*x/float32(f.Width)-1, 1-2*y/float32(f.Height)
	narrow := nt3dmath.Identity()
	narrow[0], narrow[5], narrow[12], narrow[13] = 1/rx, 1/ry, -nx/rx, -ny/ry
	m := narrow.Mul(world)
	return m.Outside(g.Bounds.Min, g.Bounds.Max, 0, 0)
}
