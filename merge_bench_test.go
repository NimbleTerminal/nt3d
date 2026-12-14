// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"math/rand/v2"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// mergeBenchSink holds BenchmarkMergeGeometry's result once its loop ends,
// so no compiler can drop the merge as unused.
var mergeBenchSink Geometry

// BenchmarkMergeGeometry measures merging 1,000 small textured meshes,
// alternately cuboids (24 vertices) and low-poly spheres, each placed by
// its own transform, into one geometry: the copying and index rebasing a
// scene does when it batches many small parts into one draw.
func BenchmarkMergeGeometry(b *testing.B) {
	const parts = 1000
	r := rand.New(rand.NewPCG(11, 12))
	f := func(lo, hi float64) float32 { return float32(lo + r.Float64()*(hi-lo)) }
	gs := make([]Geometry, parts)
	vertices := 0
	for i := range gs {
		c := color.RGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255}
		var g Geometry
		var err error
		if i%2 == 0 {
			g, err = BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: f(.5, 2), Y: f(.5, 2), Z: f(.5, 4)}, Color: c})
		} else {
			g, err = BuildSphere(Sphere{Radius: f(.3, 1.5), Segments: 8, Rings: 6, Color: c})
		}
		if err != nil {
			b.Fatal(err)
		}
		place := nt3dmath.Translation(nt3dmath.Vec3{X: f(-100, 100), Y: f(-100, 100), Z: f(0, 10)}).
			Mul(nt3dmath.RotationZ(r.Float64() * 6.28))
		if gs[i], err = TransformGeometry(g, place); err != nil {
			b.Fatal(err)
		}
		vertices += len(gs[i].Vertices)
	}
	var out Geometry
	b.ReportAllocs()
	for b.Loop() {
		var err error
		if out, err = MergeGeometry(gs...); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(parts, "items/op")
	b.ReportMetric(float64(vertices), "vertices/op")
	mergeBenchSink = out
}
