// Copyright (c) 2026 Neomantra Corp.

package nt3dmath

import (
	"math"
	"math/rand/v2"
	"testing"
)

// These benchmarks time the package's small kernels over a batch of inputs
// per op, so that a run compares compilers (gc native and WebAssembly,
// TinyGo) on inlining, bounds checks and float code rather than on loop
// overhead. Each writes its results into a slice that is handed to
// benchSink after the loop, so no compiler can drop the work as unused.
// Where the package has a float64 twin, the f64 sub-benchmark times it on
// the same inputs.

// benchBatch is how many items one op works through.
const benchBatch = 4096

// benchSink holds each benchmark's results once its loop ends.
var benchSink any

// benchRand returns the fixed random source every benchmark draws from.
func benchRand() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func benchFloat(r *rand.Rand, lo, hi float64) float32 {
	return float32(lo + r.Float64()*(hi-lo))
}

func benchVec3(r *rand.Rand, lo, hi float64) Vec3 {
	return Vec3{benchFloat(r, lo, hi), benchFloat(r, lo, hi), benchFloat(r, lo, hi)}
}

func benchQuat(r *rand.Rand) Quat {
	return Quat{benchFloat(r, -1, 1), benchFloat(r, -1, 1), benchFloat(r, -1, 1), benchFloat(r, -1, 1)}.Normalize()
}

// benchTransforms returns n affine transforms with a rotation, a positive
// scale and a translation each.
func benchTransforms(r *rand.Rand, n int) []Mat4 {
	ms := make([]Mat4, n)
	for i := range ms {
		ms[i] = TRS(benchVec3(r, -100, 100), benchQuat(r), benchVec3(r, .5, 2))
	}
	return ms
}

func benchTransformsD(ms []Mat4) []Mat4d {
	out := make([]Mat4d, len(ms))
	for i, m := range ms {
		out[i] = m.D()
	}
	return out
}

// reportBatch reports how many items each op covered.
func reportBatch(b *testing.B, n int) {
	b.ReportMetric(float64(n), "items/op")
}

// BenchmarkMat4Mul measures multiplying 4,096 pairs of 4×4 transforms.
func BenchmarkMat4Mul(b *testing.B) {
	ms := benchTransforms(benchRand(), benchBatch+1)
	b.Run("f32", func(b *testing.B) {
		out := make([]Mat4, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = ms[i].Mul(ms[i+1])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
	b.Run("f64", func(b *testing.B) {
		md := benchTransformsD(ms)
		out := make([]Mat4d, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = md[i].Mul(md[i+1])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkMat4Inverse measures the general 4×4 inverse, by elimination in
// float64, of 4,096 projection-times-view matrices. It has no float64 twin.
func BenchmarkMat4Inverse(b *testing.B) {
	r := benchRand()
	proj := benchPerspective(60, 16.0/9, .1, 1000)
	ms := benchTransforms(r, benchBatch)
	for i := range ms {
		ms[i] = proj.Mul(ms[i])
	}
	b.Run("f32", func(b *testing.B) {
		out := make([]Mat4, len(ms))
		b.ReportAllocs()
		for b.Loop() {
			for i, m := range ms {
				out[i], _ = m.Inverse()
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkMat4InverseAffine measures inverting 4,096 affine transforms
// (rotation, scale and translation) by their 3×3 cofactors.
func BenchmarkMat4InverseAffine(b *testing.B) {
	ms := benchTransforms(benchRand(), benchBatch)
	b.Run("f32", func(b *testing.B) {
		out := make([]Mat4, len(ms))
		b.ReportAllocs()
		for b.Loop() {
			for i, m := range ms {
				out[i], _ = m.InverseAffine()
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
	b.Run("f64", func(b *testing.B) {
		md := benchTransformsD(ms)
		out := make([]Mat4d, len(md))
		b.ReportAllocs()
		for b.Loop() {
			for i, m := range md {
				out[i], _ = m.InverseAffine()
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkMat4Point measures transforming 4,096 points by one affine
// transform, as a mesh's vertices are carried to world space.
func BenchmarkMat4Point(b *testing.B) {
	r := benchRand()
	m := benchTransforms(r, 1)[0]
	ps := make([]Vec3, benchBatch)
	for i := range ps {
		ps[i] = benchVec3(r, -10, 10)
	}
	b.Run("f32", func(b *testing.B) {
		out := make([]Vec3, len(ps))
		b.ReportAllocs()
		for b.Loop() {
			for i, p := range ps {
				out[i] = m.Point(p)
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
	b.Run("f64", func(b *testing.B) {
		md := m.D()
		pd := make([]Vec3d, len(ps))
		for i, p := range ps {
			pd[i] = p.D()
		}
		out := make([]Vec3d, len(pd))
		b.ReportAllocs()
		for b.Loop() {
			for i, p := range pd {
				out[i] = md.Point(p)
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkQuatMul measures composing 4,096 pairs of rotations. Only the
// float64 Quatd has Mul.
func BenchmarkQuatMul(b *testing.B) {
	r := benchRand()
	qs := make([]Quatd, benchBatch+1)
	for i := range qs {
		qs[i] = benchQuat(r).D()
	}
	b.Run("f64", func(b *testing.B) {
		out := make([]Quatd, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = qs[i].Mul(qs[i+1])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkQuatSlerp measures 4,096 spherical interpolations between
// random rotations at random fractions, as an animation track samples.
func BenchmarkQuatSlerp(b *testing.B) {
	r := benchRand()
	qs := make([]Quat, benchBatch+1)
	for i := range qs {
		qs[i] = benchQuat(r)
	}
	ts := make([]float32, benchBatch)
	for i := range ts {
		ts[i] = benchFloat(r, 0, 1)
	}
	b.Run("f32", func(b *testing.B) {
		out := make([]Quat, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = qs[i].Slerp(qs[i+1], ts[i])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
	b.Run("f64", func(b *testing.B) {
		qd := make([]Quatd, len(qs))
		for i, q := range qs {
			qd[i] = q.D()
		}
		out := make([]Quatd, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = qd[i].Slerp(qd[i+1], float64(ts[i]))
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkQuatToMatrix measures composing 4,096 transforms from a
// translation, a rotation and a scale (TRS and TRSd), the rotation's
// conversion to a matrix being most of the work.
func BenchmarkQuatToMatrix(b *testing.B) {
	r := benchRand()
	ts, ss := make([]Vec3, benchBatch), make([]Vec3, benchBatch)
	qs := make([]Quat, benchBatch)
	for i := range qs {
		ts[i], qs[i], ss[i] = benchVec3(r, -100, 100), benchQuat(r), benchVec3(r, .5, 2)
	}
	b.Run("f32", func(b *testing.B) {
		out := make([]Mat4, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = TRS(ts[i], qs[i], ss[i])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
	b.Run("f64", func(b *testing.B) {
		td, qd, sd := make([]Vec3d, benchBatch), make([]Quatd, benchBatch), make([]Vec3d, benchBatch)
		for i := range qd {
			td[i], qd[i], sd[i] = ts[i].D(), qs[i].D(), ss[i].D()
		}
		out := make([]Mat4d, benchBatch)
		b.ReportAllocs()
		for b.Loop() {
			for i := range out {
				out[i] = TRSd(td[i], qd[i], sd[i])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// benchPerspective is a right-handed perspective projection with WebGPU's
// [0, 1] depth range, looking down -Z, in column-major order.
func benchPerspective(fovDegrees, aspect, near, far float32) Mat4 {
	f := float32(1 / math.Tan(float64(fovDegrees)*math.Pi/360))
	return Mat4{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, far / (near - far), -1,
		0, 0, near * far / (near - far), 0,
	}
}

// benchBoxes returns n boxes up to size across, their corners within
// [-spread, spread] on each axis.
func benchBoxes(r *rand.Rand, n int, spread, size float64) []AABB {
	bs := make([]AABB, n)
	for i := range bs {
		lo := benchVec3(r, -spread, spread)
		bs[i].Include(lo)
		bs[i].Include(lo.Add(benchVec3(r, .1, size)))
	}
	return bs
}

// BenchmarkFrustumOutside measures culling 4,096 boxes against a
// perspective view volume (Mat4.Outside), under a third of them kept. It
// has no float64 twin.
func BenchmarkFrustumOutside(b *testing.B) {
	r := benchRand()
	m := benchPerspective(60, 16.0/9, .1, 200).Mul(Translation(Vec3{Z: -50}))
	bs := benchBoxes(r, benchBatch, 100, 8)
	b.Run("f32", func(b *testing.B) {
		out := make([]bool, len(bs))
		b.ReportAllocs()
		for b.Loop() {
			for i := range bs {
				out[i] = m.Outside(bs[i].Min, bs[i].Max, 0, 0)
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// benchRayBoxes returns n boxes within [-spread, spread] and a ray for
// each, from a point in the same cube aimed near the box's centre, so that
// about half the rays hit their box.
func benchRayBoxes(r *rand.Rand, n int, spread float64) ([]Ray, []AABB) {
	bs := benchBoxes(r, n, spread, 10)
	rays := make([]Ray, n)
	for i, b := range bs {
		o := benchVec3(r, -spread, spread)
		aim := b.Min.Add(b.Max).Scale(.5).Add(benchVec3(r, -4, 4))
		rays[i] = Ray{Origin: o, Direction: aim.Sub(o)}
	}
	return rays, bs
}

// BenchmarkRayProbeEnter measures 4,096 ray–box slab tests with the rays
// prepared beforehand, as a tree walk does (RayProbe.Enter). It has no
// float64 twin.
func BenchmarkRayProbeEnter(b *testing.B) {
	r := benchRand()
	rays, bs := benchRayBoxes(r, benchBatch, 50)
	probes := make([]RayProbe, len(rays))
	for i, ray := range rays {
		probes[i] = ray.Probe()
	}
	far := float32(math.Inf(1))
	b.Run("f32", func(b *testing.B) {
		out := make([]float32, len(bs))
		b.ReportAllocs()
		for b.Loop() {
			for i := range bs {
				t, ok := probes[i].Enter(bs[i].Min, bs[i].Max, 0, far)
				if !ok {
					t = -1
				}
				out[i] = t
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkAABBHits measures 4,096 one-off ray–box tests (AABB.Hits),
// each preparing its ray. It has no float64 twin.
func BenchmarkAABBHits(b *testing.B) {
	r := benchRand()
	rays, bs := benchRayBoxes(r, benchBatch, 50)
	b.Run("f32", func(b *testing.B) {
		out := make([]bool, len(bs))
		b.ReportAllocs()
		for b.Loop() {
			for i := range bs {
				out[i] = bs[i].Hits(rays[i])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}

// BenchmarkTriangleBarycentrics measures projecting 4,096 points onto
// triangles for their clamped barycentric weights. It has no float64 twin.
func BenchmarkTriangleBarycentrics(b *testing.B) {
	r := benchRand()
	tris := make([][4]Vec3, benchBatch)
	for i := range tris {
		a := benchVec3(r, -10, 10)
		tris[i] = [4]Vec3{a, a.Add(benchVec3(r, -2, 2)), a.Add(benchVec3(r, -2, 2)), a.Add(benchVec3(r, -2, 2))}
	}
	b.Run("f32", func(b *testing.B) {
		out := make([][3]float32, len(tris))
		b.ReportAllocs()
		for b.Loop() {
			for i, t := range tris {
				out[i] = TriangleBarycentrics(t[3], t[0], t[1], t[2])
			}
		}
		reportBatch(b, len(out))
		benchSink = out
	})
}
