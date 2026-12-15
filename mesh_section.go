// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"math"
	"slices"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A plane cuts a mesh's triangles in line segments. Each is given the
// direction of the plane's normal crossed with the triangle's own, so that
// around a closed surface whose faces point outward the segments run
// counterclockwise as seen from the side the plane's normal points to: the
// solid is on their left, and around a cavity they run clockwise. A point
// where the plane crosses an edge is found from the edge's two ends in an
// order that does not depend on which triangle asks, so that two triangles
// that share the edge find the same point exactly, and the segments join
// end to end.

// sectionPoint is a point of a section, by the bits of its coordinates.
type sectionPoint [3]uint32

func sectionKey(p nt3dmath.Vec3) sectionPoint {
	// Add zero so that -0 and 0 are one point.
	return sectionPoint{math.Float32bits(p.X + 0), math.Float32bits(p.Y + 0), math.Float32bits(p.Z + 0)}
}

// sectionSegments calls visit with each segment in which the plane cuts a
// triangle of g, in the geometry's local coordinates.
func sectionSegments(g *Geometry, plane ClipPlane, visit func(a, b nt3dmath.Vec3)) {
	if plane.Facing || !finiteVec(plane.Normal) || !validFloat(plane.Offset) {
		return
	}
	less := func(p, q nt3dmath.Vec3) bool {
		if p.X != q.X {
			return p.X < q.X
		}
		if p.Y != q.Y {
			return p.Y < q.Y
		}
		return p.Z < q.Z
	}
	cross := func(p, q nt3dmath.Vec3, dp, dq float32) nt3dmath.Vec3 {
		if less(q, p) {
			p, q, dp, dq = q, p, dq, dp
		}
		return p.Add(q.Sub(p).Scale(dp / (dp - dq)))
	}
	for i := 0; i+2 < len(g.Indices); i += 3 {
		ia, ib, ic := int(g.Indices[i]), int(g.Indices[i+1]), int(g.Indices[i+2])
		if ia >= len(g.Vertices) || ib >= len(g.Vertices) || ic >= len(g.Vertices) {
			continue
		}
		p := [3]nt3dmath.Vec3{g.Vertices[ia].Position, g.Vertices[ib].Position, g.Vertices[ic].Position}
		var d [3]float32
		above := 0
		for k := range p {
			d[k] = plane.Normal.Dot(p[k]) - plane.Offset
			if d[k] >= 0 {
				above++
			}
		}
		if above == 0 || above == 3 || !validFloat(d[:]...) {
			continue
		}
		// One corner is alone on its side of the plane. The segment runs
		// between the two edges at that corner: from the edge leaving it to
		// the edge arriving, when it is the one above, and the other way
		// when it is the one below. That is the plane's normal crossed with
		// the triangle's, found from the corners' order alone, so that a
		// triangle the plane barely nicks is not left to rounding.
		lone := 0
		for k := range 3 {
			if (d[k] >= 0) == (above == 1) {
				lone = k
			}
		}
		following, before := (lone+1)%3, (lone+2)%3
		leaving := cross(p[lone], p[following], d[lone], d[following])
		arriving := cross(p[before], p[lone], d[before], d[lone])
		if above != 1 {
			leaving, arriving = arriving, leaving
		}
		if leaving != arriving {
			visit(leaving, arriving)
		}
	}
}

// SectionContour is where a plane cuts a geometry's triangles: line
// segments, two vertices each as Geometry.Lines holds them, in the
// geometry's local coordinates and of one color. The plane is in those
// coordinates too, as a node's clip planes are in the node's. It finds
// nothing for a geometry without triangles, or a Facing plane.
//
// It reads every triangle, so its cost is the mesh's size. Draw the lines
// on a node that the plane itself does not cut: they lie on the plane.
func SectionContour(g Geometry, plane ClipPlane, c color.RGBA) []Vertex {
	var out []Vertex
	sectionSegments(&g, plane, func(a, b nt3dmath.Vec3) {
		if len(out)+2 <= MeshIndexLimit() {
			out = append(out, Vertex{Position: a, Color: c}, Vertex{Position: b, Color: c})
		}
	})
	return out
}

// sectionCapLimit is the most corners a section's loops are capped with:
// capping takes time quadratic in them.
const sectionCapLimit = 1 << 15

// SectionCap closes a mesh where a plane cuts it: a flat surface of one
// color filling the loops in which the plane cuts g's triangles, in the
// geometry's local coordinates, facing the side that is cut away. It
// suits a closed surface whose faces point outward, around which every
// loop closes and holes are told from solid by the way they turn: a
// cavity, or a shell's inner wall, is left open, and one solid inside
// another's cavity is filled. Triangles the plane cuts in a line that does
// not close add nothing.
//
// It reads every triangle and then works on the loops' corners, in time
// that grows with their square; past sectionCapLimit corners it is ErrClip.
// Draw the cap on a node that the plane itself does not cut.
func SectionCap(g Geometry, plane ClipPlane, c color.RGBA) (Geometry, error) {
	var out Geometry
	n := plane.Normal.Normalize()
	if n == (nt3dmath.Vec3{}) {
		return out, nil
	}
	// A basis of the plane: u × v = n.
	u := n.Cross(nt3dmath.Vec3{X: 1})
	if abs(n.X) >= .7 {
		u = n.Cross(nt3dmath.Vec3{Y: 1})
	}
	u = u.Normalize()
	v := n.Cross(u)
	next := make(map[sectionPoint]int)
	type segment struct {
		a, b nt3dmath.Vec3
		used bool
	}
	var segments []segment
	count := 0
	sectionSegments(&g, plane, func(a, b nt3dmath.Vec3) {
		if count++; count > sectionCapLimit {
			return
		}
		next[sectionKey(a)] = len(segments)
		segments = append(segments, segment{a: a, b: b})
	})
	if count > sectionCapLimit {
		return out, fmt.Errorf("%w: a section of more than %d corners is not capped", ErrClip, sectionCapLimit)
	}
	var loops []capLoop
	for i := range segments {
		if segments[i].used {
			continue
		}
		var loop capLoop
		at, closed := i, false
		for {
			s := &segments[at]
			s.used = true
			loop.add(s.a, u, v)
			j, ok := next[sectionKey(s.b)]
			if !ok {
				break
			}
			if j == i {
				closed = true
				break
			}
			if segments[j].used {
				break
			}
			at = j
		}
		if loop.simplify(); closed && len(loop.at) >= 3 {
			loops = append(loops, loop)
		}
	}
	// Each hole joins the smallest solid loop around it.
	solid := make([]int, 0, len(loops))
	for i := range loops {
		if loops[i].area > 0 {
			solid = append(solid, i)
		}
	}
	holes := make([][]int, len(loops))
	for i := range loops {
		if loops[i].area >= 0 {
			continue
		}
		best := -1
		for _, s := range solid {
			if loops[s].area > -loops[i].area && loops[s].contains(loops[i].at[0]) && (best < 0 || loops[s].area < loops[best].area) {
				best = s
			}
		}
		if best >= 0 {
			holes[best] = append(holes[best], i)
		}
	}
	for _, s := range solid {
		polygon := loops[s]
		// The holes from the right, so that a bridge to one never crosses
		// another still to join.
		slices.SortFunc(holes[s], func(a, b int) int {
			pa, pb := loops[a].rightmost(), loops[b].rightmost()
			switch {
			case loops[a].at[pa][0] > loops[b].at[pb][0]:
				return -1
			case loops[a].at[pa][0] < loops[b].at[pb][0]:
				return 1
			}
			return a - b
		})
		for _, h := range holes[s] {
			polygon.join(&loops[h])
		}
		for _, tri := range polygon.triangles() {
			if len(out.Indices)+3 > MeshIndexLimit() {
				return Geometry{}, fmt.Errorf("%w: a section's cap is larger than a mesh may be", ErrClip)
			}
			// Facing the side cut away: clockwise about the plane's normal.
			for _, k := range [3]int{tri[0], tri[2], tri[1]} {
				out.Indices = append(out.Indices, uint32(len(out.Vertices)))
				out.Vertices = append(out.Vertices, Vertex{Position: polygon.points[k], Normal: n.Scale(-1), Color: c})
			}
		}
	}
	return out, nil
}

// capLoop is a closed loop of a section in the plane's own two coordinates:
// its corners there and in space, and twice its signed area, positive when
// it turns counterclockwise.
type capLoop struct {
	at     [][2]float64
	points []nt3dmath.Vec3
	area   float64
}

func (l *capLoop) add(p, u, v nt3dmath.Vec3) {
	l.at = append(l.at, [2]float64{float64(p.Dot(u)), float64(p.Dot(v))})
	l.points = append(l.points, p)
}

func turn(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

// simplify drops the corners that lie on the line between their neighbors,
// of which a surface made of cubes has many, and measures the loop.
func (l *capLoop) simplify() {
	for changed := true; changed && len(l.at) > 3; {
		changed = false
		keptAt, kept := l.at[:0], l.points[:0]
		n := len(l.at)
		for i := range n {
			a, b, c := l.at[(i+n-1)%n], l.at[i], l.at[(i+1)%n]
			if len(keptAt) > 0 {
				a = keptAt[len(keptAt)-1]
			}
			span := math.Abs(b[0]-a[0]) + math.Abs(b[1]-a[1]) + math.Abs(c[0]-b[0]) + math.Abs(c[1]-b[1])
			if math.Abs(turn(a, b, c)) <= 1e-9*span*span && (b[0]-a[0])*(c[0]-b[0])+(b[1]-a[1])*(c[1]-b[1]) >= 0 {
				changed = true
				continue
			}
			keptAt, kept = append(keptAt, b), append(kept, l.points[i])
		}
		l.at, l.points = keptAt, kept
	}
	l.area = 0
	for i := range l.at {
		a, b := l.at[i], l.at[(i+1)%len(l.at)]
		l.area += a[0]*b[1] - a[1]*b[0]
	}
}

// contains reports whether a point is inside the loop.
func (l *capLoop) contains(p [2]float64) bool {
	in := false
	for i := range l.at {
		a, b := l.at[i], l.at[(i+1)%len(l.at)]
		if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < a[0]+(b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1]) {
			in = !in
		}
	}
	return in
}

func (l *capLoop) rightmost() int {
	best := 0
	for i := range l.at {
		if l.at[i][0] > l.at[best][0] {
			best = i
		}
	}
	return best
}

// join makes a hole part of the loop: a bridge from the hole's rightmost
// corner to a corner of the loop it can see, there and back, so that one
// loop runs around both.
func (l *capLoop) join(hole *capLoop) {
	m := hole.rightmost()
	p := hole.at[m]
	// The loop's edge nearest to the right of p, and where a ray from p
	// meets it.
	n := len(l.at)
	bridge, hit := -1, math.Inf(1)
	for i := range n {
		a, b := l.at[i], l.at[(i+1)%n]
		if (a[1] > p[1]) == (b[1] > p[1]) {
			continue
		}
		x := a[0] + (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])
		if x >= p[0] && x < hit {
			hit = x
			bridge = i
			if b[0] > a[0] {
				bridge = (i + 1) % n
			}
		}
	}
	if bridge < 0 {
		// A corner level with p, then: the nearest to its right.
		for i := range n {
			if a := l.at[i]; a[1] == p[1] && a[0] >= p[0] && a[0] < hit {
				hit, bridge = a[0], i
			}
		}
		if bridge < 0 {
			return
		}
	}
	// A corner of the loop inside the triangle from p to the ray's end to
	// the bridge hides the bridge: the one nearest the ray takes its place.
	q, far := l.at[bridge], [2]float64{hit, p[1]}
	best := math.Inf(1)
	for i := range n {
		c := l.at[i]
		if i == bridge || c[0] < p[0] || c == q {
			continue
		}
		t1, t2, t3 := turn(p, far, c), turn(far, q, c), turn(q, p, c)
		if (t1 >= 0 && t2 >= 0 && t3 >= 0) || (t1 <= 0 && t2 <= 0 && t3 <= 0) {
			if slope := math.Abs(c[1]-p[1]) / (c[0] - p[0] + 1e-300); slope < best {
				best, bridge = slope, i
			}
		}
	}
	at := make([][2]float64, 0, n+len(hole.at)+2)
	points := make([]nt3dmath.Vec3, 0, n+len(hole.at)+2)
	at, points = append(at, l.at[:bridge+1]...), append(points, l.points[:bridge+1]...)
	for k := range len(hole.at) + 1 {
		i := (m + k) % len(hole.at)
		at, points = append(at, hole.at[i]), append(points, hole.points[i])
	}
	at, points = append(at, l.at[bridge:]...), append(points, l.points[bridge:]...)
	l.at, l.points = at, points
}

// triangles cuts the loop into triangles, corner by corner: an ear is a
// corner that turns the loop's way with no other corner inside its
// triangle.
func (l *capLoop) triangles() [][3]int {
	n := len(l.at)
	if n < 3 {
		return nil
	}
	left := make([]int, n)
	for i := range left {
		left[i] = i
	}
	out := make([][3]int, 0, n-2)
	inside := func(a, b, c, p [2]float64) bool {
		return turn(a, b, p) >= 0 && turn(b, c, p) >= 0 && turn(c, a, p) >= 0
	}
	for len(left) > 3 {
		clipped := false
		for i := range left {
			ia, ib, ic := left[(i+len(left)-1)%len(left)], left[i], left[(i+1)%len(left)]
			a, b, c := l.at[ia], l.at[ib], l.at[ic]
			if turn(a, b, c) <= 0 {
				continue
			}
			ear := true
			for _, k := range left {
				if p := l.at[k]; k != ia && k != ib && k != ic && p != a && p != b && p != c && inside(a, b, c, p) {
					ear = false
					break
				}
			}
			if ear {
				out = append(out, [3]int{ia, ib, ic})
				left = slices.Delete(left, i, i+1)
				clipped = true
				break
			}
		}
		if !clipped {
			// A loop that crosses itself, or is all on one line: no ear is
			// left, and what remains is dropped.
			return out
		}
	}
	if turn(l.at[left[0]], l.at[left[1]], l.at[left[2]]) > 0 {
		out = append(out, [3]int{left[0], left[1], left[2]})
	}
	return out
}
