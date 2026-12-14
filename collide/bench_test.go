// Copyright (c) 2026 Neomantra Corp.

package nt3dcollide

import (
	"math"
	"math/rand/v2"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// These benchmarks time ray casts and capsule moves against one static
// mesh of about 51,000 triangles, to compare compilers (gc native and
// WebAssembly, TinyGo) on the float64 BVH walk and triangle tests. Results
// go to benchSink after each loop, so no compiler can drop the work.

// benchSink holds each benchmark's results once its loop ends.
var benchSink any

const (
	benchGrid    = 156 // terrain cells along each side, 1 m apart
	benchPillars = 200 // boxes standing on the terrain
)

// benchHeight is the terrain's height at a lattice point: rolling hills.
func benchHeight(x, y float64) float64 {
	return 2*math.Sin(x*.15)*math.Cos(y*.11) + .5*math.Sin(x*.53+y*.37)
}

// benchV is a Vec3d literal.
func benchV(x, y, z float64) nt3dmath.Vec3d { return nt3dmath.Vec3d{X: x, Y: y, Z: z} }

// benchMeshOnce is the shared benchmark mesh, once built.
var benchMeshOnce *Mesh

// benchMesh returns the shared benchmark mesh, building it on first use so
// tests and fuzzing do not pay for it: a 156×156 terrain of two triangles a
// cell (48,672) and 200 boxes 1–3 m across and 2–6 m tall standing on it
// (2,400), 51,072 triangles in all.
func benchMesh() *Mesh {
	if benchMeshOnce != nil {
		return benchMeshOnce
	}
	r := rand.New(rand.NewPCG(5, 6))
	tris := make([]Triangle, 0, 2*benchGrid*benchGrid+12*benchPillars)
	for j := range benchGrid {
		for i := range benchGrid {
			x0, y0, x1, y1 := float64(i), float64(j), float64(i+1), float64(j+1)
			a, b := benchV(x0, y0, benchHeight(x0, y0)), benchV(x1, y0, benchHeight(x1, y0))
			c, d := benchV(x1, y1, benchHeight(x1, y1)), benchV(x0, y1, benchHeight(x0, y1))
			tris = append(tris, Triangle{A: a, B: b, C: c}, Triangle{A: a, B: c, C: d})
		}
	}
	for range benchPillars {
		x, y := 5+r.Float64()*(benchGrid-10), 5+r.Float64()*(benchGrid-10)
		w, h := 1+2*r.Float64(), 2+4*r.Float64()
		lo := benchV(x, y, benchHeight(x, y)-3)
		hi := benchV(x+w, y+w, benchHeight(x, y)+h)
		tris = append(tris, benchBoxTris(lo, hi)...)
	}
	benchMeshOnce = NewMeshFromTriangles(tris)
	return benchMeshOnce
}

// benchBoxTris returns the 12 triangles of the box from lo to hi.
func benchBoxTris(lo, hi nt3dmath.Vec3d) []Triangle {
	var c [8]nt3dmath.Vec3d
	for k := range c {
		c[k] = lo
		if k&1 != 0 {
			c[k].X = hi.X
		}
		if k&2 != 0 {
			c[k].Y = hi.Y
		}
		if k&4 != 0 {
			c[k].Z = hi.Z
		}
	}
	faces := [6][4]int{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}}
	out := make([]Triangle, 0, 12)
	for _, f := range faces {
		out = append(out, Triangle{A: c[f[0]], B: c[f[1]], C: c[f[2]]}, Triangle{A: c[f[0]], B: c[f[2]], C: c[f[3]]})
	}
	return out
}

// BenchmarkRayCast measures 1,024 ray casts against the benchmark mesh,
// from 1–30 m above the terrain toward random points on it, so most hit the
// ground and some a box on the way.
func BenchmarkRayCast(b *testing.B) {
	const rays = 1024
	r := rand.New(rand.NewPCG(7, 8))
	origins, dirs := make([]nt3dmath.Vec3d, rays), make([]nt3dmath.Vec3d, rays)
	for i := range origins {
		x, y := r.Float64()*benchGrid, r.Float64()*benchGrid
		origins[i] = benchV(x, y, benchHeight(x, y)+1+29*r.Float64())
		tx, ty := r.Float64()*benchGrid, r.Float64()*benchGrid
		dirs[i] = benchV(tx, ty, benchHeight(tx, ty)).Sub(origins[i])
	}
	m := benchMesh()
	out := make([]RayHit, rays)
	b.ReportAllocs()
	for b.Loop() {
		for i := range out {
			hit, _, err := m.RayCast(origins[i], dirs[i], math.Inf(1))
			if err != nil {
				b.Fatal(err)
			}
			out[i] = hit
		}
	}
	b.ReportMetric(rays, "items/op")
	benchSink = out
}

// BenchmarkMoveCapsule measures 1,024 independent capsule moves of one
// 60 Hz frame across the benchmark mesh, each starting on the ground and
// walking at 2–6 m/s in a random direction, so they climb slopes, snap to
// the ground and some slide along a box.
func BenchmarkMoveCapsule(b *testing.B) {
	const steps = 1024
	r := rand.New(rand.NewPCG(9, 10))
	body := Capsule{Radius: .4, Height: 1.8}
	cfg := MoveConfig{StepHeight: .3, GroundSnap: .3}
	pos, vel := make([]nt3dmath.Vec3d, steps), make([]nt3dmath.Vec3d, steps)
	for i := range pos {
		x, y := 2+r.Float64()*(benchGrid-4), 2+r.Float64()*(benchGrid-4)
		top := math.Inf(-1)
		for _, c := range [4][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			top = max(top, benchHeight(math.Floor(x)+c[0], math.Floor(y)+c[1]))
		}
		pos[i] = benchV(x, y, top+.01)
		a, s := 2*math.Pi*r.Float64(), 2+4*r.Float64()
		vel[i] = benchV(s*math.Cos(a), s*math.Sin(a), -.2)
	}
	m := benchMesh()
	out := make([]MoveResult, steps)
	b.ReportAllocs()
	for b.Loop() {
		for i := range out {
			res, err := MoveCapsule(m, body, pos[i], vel[i], 1.0/60, true, cfg)
			if err != nil {
				b.Fatal(err)
			}
			out[i] = res
		}
	}
	b.ReportMetric(steps, "items/op")
	benchSink = out
}
