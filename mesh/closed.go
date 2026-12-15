// Copyright (c) 2026 Neomantra Corp.

package nt3dmesh

import (
	"errors"
	"nimbleterminal.dev/nt3d"
	m "nimbleterminal.dev/nt3d/math"
)

// ClosedSurface copies the indexed triangles of g, welding exact positions
// and keeping the first vertex at each position. Other primitives and
// materials are omitted. Each edge must occur twice in opposite directions
// and the triangles around each vertex must form one fan. This checks
// topology, not self-intersection, outward orientation or wall thickness.
func ClosedSurface(g nt3d.Geometry) (nt3d.Geometry, error) {
	var out nt3d.Geometry
	if err := g.Validate(); err != nil {
		return out, err
	}
	bad := errors.New("mesh needs a closed, consistently wound manifold surface")
	if len(g.Indices) == 0 {
		return out, bad
	}
	ids := make(map[m.Vec3]uint32)
	out.Indices = make([]uint32, len(g.Indices))
	for i, k := range g.Indices {
		v := g.Vertices[k]
		id, ok := ids[v.Position]
		if !ok {
			id = uint32(len(out.Vertices))
			ids[v.Position] = id
			out.Vertices = append(out.Vertices, v)
		}
		out.Indices[i] = id
	}
	idx := out.Indices
	next := func(i int) int { return i - i%3 + (i+1)%3 }
	type edge struct{ a, b uint32 }
	corners := make(map[edge]int, len(idx))
	for i, a := range idx {
		b := idx[next(i)]
		if i%3 == 0 {
			p := out.Vertices[a].Position
			normal := out.Vertices[b].Position.Sub(p).Cross(out.Vertices[idx[i+2]].Position.Sub(p))
			if normal == (m.Vec3{}) {
				return nt3d.Geometry{}, bad
			}
		}
		e := edge{a, b}
		if _, ok := corners[e]; ok {
			return nt3d.Geometry{}, bad
		}
		corners[e] = i
	}
	// Crossing the opposite half-edge then advancing one corner walks
	// around the same vertex. A second cycle there means a pinch.
	seen := make([]bool, len(out.Vertices))
	visited := make([]bool, len(idx))
	for i, a := range idx {
		if visited[i] {
			continue
		}
		if seen[a] {
			return nt3d.Geometry{}, bad
		}
		seen[a] = true
		j := i
		for degree := 1; ; degree++ {
			visited[j] = true
			opposite, ok := corners[edge{idx[next(j)], a}]
			if !ok {
				return nt3d.Geometry{}, bad
			}
			j = next(opposite)
			if visited[j] {
				if j != i || degree < 3 {
					return nt3d.Geometry{}, bad
				}
				break
			}
		}
	}
	return out, nil
}
