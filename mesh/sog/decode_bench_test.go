// Copyright (c) 2026 Neomantra Corp.

package nt3dsog

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/mesh"
	"nimbleterminal.dev/nt3d/sh"
)

// decodeBenchSink keeps the benchmark's last model alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the decode.
var decodeBenchSink *nt3dmesh.Model

// benchCloud is count random Gaussian splats, the same on every run, whose
// degree-1 bands are a palette of 256 centroids, as SOG keeps them.
func benchCloud(b *testing.B, count int) nt3d.Geometry {
	b.Helper()
	r := rand.New(rand.NewPCG(7, 11))
	g := nt3d.Geometry{PointStyle: nt3d.PointStyle{Shape: nt3d.GaussianPoint, Units: nt3d.WorldUnits, Blend: nt3d.AlphaBlend}}
	for range count {
		q := [4]float64{r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64()}
		n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3])
		for k := range q {
			q[k] /= n
		}
		dc := [3]float64{r.Float64()*2 - 1, r.Float64()*2 - 1, r.Float64()*2 - 1}
		p, err := nt3dmesh.GaussianPoint(nt3dmath.Vec3{X: float32(r.Float64()*20 - 10), Y: float32(r.Float64()*20 - 10), Z: float32(r.Float64()*20 - 10)},
			q, [3]float64{r.Float64()*3 - 6, r.Float64()*3 - 6, r.Float64()*3 - 6}, dc, .05+.9*r.Float64())
		if err != nil {
			b.Fatal(err)
		}
		g.Points = append(g.Points, p)
		g.GaussianSH = append(g.GaussianSH, nt3dsh.RGB{float32(dc[0]), float32(dc[1]), float32(dc[2])})
		g.GaussianSHLabels = append(g.GaussianSHLabels, uint16(r.IntN(256)))
	}
	palette := &nt3d.SHPalette{Degree: 1, Coefficients: make([]nt3dsh.RGB, 256*3)}
	for i := range palette.Coefficients {
		palette.Coefficients[i] = nt3dsh.RGB{float32(r.Float64() - .5), float32(r.Float64() - .5), float32(r.Float64() - .5)}
	}
	g.GaussianSHPalette = palette
	g.Bounds = nt3d.GeometryBounds(g)
	return g
}

// BenchmarkDecode measures Decode on a SOG v2 bundle of 250,000 splats with a
// 256-centroid degree-1 palette, written by Encode as lossless PNGs (about
// 5 MB): the zip, the PNG decodes, the unpacking, and the default
// clustering for level of detail.
func BenchmarkDecode(b *testing.B) {
	const count = 250_000
	var buf bytes.Buffer
	if err := Encode(&buf, []nt3dmesh.Object{{Geometry: benchCloud(b, count)}}); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	m, err := Decode(data, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		m, err = Decode(data, nil)
		if err != nil {
			b.Fatal(err)
		}
	}
	decodeBenchSink = m
	b.ReportMetric(count, "splats/op")
}
