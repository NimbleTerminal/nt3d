// Copyright (c) 2026 Neomantra Corp.

package nt3dsh

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

// These benchmarks time spherical-harmonic evaluation, projection and
// rotation per degree, to compare compilers (gc native and WebAssembly,
// TinyGo) on the float code a Gaussian splat's colour and an environment's
// lighting run through. Results go to benchSink after each loop, so no
// compiler can drop the work as unused.

// benchBatch is how many directions or coefficient sets one op works through.
const benchBatch = 4096

// benchSink holds each benchmark's results once its loop ends.
var benchSink any

// benchInputs returns fixed random directions, not of unit length, and
// count coefficient sets of the given degree.
func benchInputs(degree, count int) ([]nt3dmath.Vec3, [][]RGB) {
	r := rand.New(rand.NewPCG(3, 4))
	f := func() float32 { return float32(r.Float64()*2 - 1) }
	dirs := make([]nt3dmath.Vec3, benchBatch)
	for i := range dirs {
		dirs[i] = nt3dmath.Vec3{X: f(), Y: f(), Z: f()}
	}
	sets := make([][]RGB, count)
	for i := range sets {
		sets[i] = make([]RGB, Count(degree))
		for k := range sets[i] {
			sets[i][k] = RGB{f(), f(), f()}
		}
	}
	return dirs, sets
}

// BenchmarkEvaluate measures evaluating 4,096 colours, each from its own
// set of coefficients in its own direction, as a splat renderer does per
// point, at degrees 1, 2 and 3.
func BenchmarkEvaluate(b *testing.B) {
	for degree := 1; degree <= MaxDegree; degree++ {
		b.Run(fmt.Sprintf("degree%d", degree), func(b *testing.B) {
			dirs, sets := benchInputs(degree, benchBatch)
			out := make([]RGB, len(dirs))
			b.ReportAllocs()
			for b.Loop() {
				for i, d := range dirs {
					out[i] = Evaluate(sets[i], d)
				}
			}
			b.ReportMetric(float64(len(out)), "items/op")
			benchSink = out
		})
	}
}

// BenchmarkBasisUnit measures computing the basis for 4,096 unit
// directions at degrees 1, 2 and 3, the part of Evaluate that does not
// depend on the coefficients.
func BenchmarkBasisUnit(b *testing.B) {
	for degree := 1; degree <= MaxDegree; degree++ {
		b.Run(fmt.Sprintf("degree%d", degree), func(b *testing.B) {
			dirs, _ := benchInputs(degree, 0)
			for i, d := range dirs {
				dirs[i] = d.Normalize()
			}
			out := make([][16]float32, len(dirs))
			b.ReportAllocs()
			for b.Loop() {
				for i, d := range dirs {
					out[i] = BasisUnit(degree, d)
				}
			}
			b.ReportMetric(float64(len(out)), "items/op")
			benchSink = out
		})
	}
}

// BenchmarkProject measures projecting a smooth directional function onto
// the basis at degrees 1, 2 and 3: one op is one projection, which takes
// 2,048 samples.
func BenchmarkProject(b *testing.B) {
	sky := func(d nt3dmath.Vec3) RGB {
		up := max(0, d.Z)
		return RGB{.2 + up, .3 + up*up, .5 + float32(math.Abs(float64(d.X)))}
	}
	for degree := 1; degree <= MaxDegree; degree++ {
		b.Run(fmt.Sprintf("degree%d", degree), func(b *testing.B) {
			var out []RGB
			b.ReportAllocs()
			for b.Loop() {
				var err error
				if out, err = Project(degree, sky); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(2048, "samples/op")
			benchSink = out
		})
	}
}

// BenchmarkRotate measures rotating 256 coefficient sets by one rotation at
// degrees 1, 2 and 3, as a scene does when an environment or a splat cloud
// is turned.
func BenchmarkRotate(b *testing.B) {
	const sets = 256
	rot := nt3dmath.RotationZ(.7).Mul(nt3dmath.RotationX(.3))
	for degree := 1; degree <= MaxDegree; degree++ {
		b.Run(fmt.Sprintf("degree%d", degree), func(b *testing.B) {
			_, in := benchInputs(degree, sets)
			out := make([][]RGB, len(in))
			b.ReportAllocs()
			for b.Loop() {
				for i, c := range in {
					var err error
					if out[i], err = Rotate(c, rot); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(sets, "items/op")
			benchSink = out
		})
	}
}
