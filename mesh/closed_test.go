// Copyright (c) 2026 Neomantra Corp.

package nt3dmesh

import (
	"nimbleterminal.dev/nt3d"
	m "nimbleterminal.dev/nt3d/math"
	"testing"
)

// Exact seams close, but holes, folds, zero-area faces and two shells
// pinched at just one point are not closed manifold surfaces.
func TestClosedSurface(t *testing.T) {
	g := nt3d.Geometry{Vertices: []nt3d.Vertex{{}, {Position: m.Vec3{X: 1}}, {Position: m.Vec3{Y: 1}}, {Position: m.Vec3{Z: 1}}, {}, {Position: m.Vec3{X: -1}}, {Position: m.Vec3{Y: -1}}, {Position: m.Vec3{Z: -1}}}, Indices: []uint32{4, 2, 1, 0, 1, 3, 0, 3, 2, 1, 2, 3}}
	got, err := ClosedSurface(g)
	if err != nil || len(got.Vertices) != 4 || g.Indices[0] != 4 {
		t.Fatal(err)
	}
	for _, idx := range [][]uint32{nil, g.Indices[:9], append([]uint32{0, 1, 2}, g.Indices[3:]...), {0, 1, 2, 2, 1, 0}, append(g.Indices, 0, 1, 5), append(g.Indices, 0, 6, 5, 0, 5, 7, 0, 7, 6, 5, 6, 7)} {
		g.Indices = idx
		if _, err := ClosedSurface(g); err == nil {
			t.Error(idx)
		}
	}
}
