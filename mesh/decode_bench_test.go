// Copyright (c) 2026 Neomantra Corp.

package nt3dmesh

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"

	"nimbleterminal.dev/nt3d"
)

// decodeBenchSink keeps each benchmark's last model alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the decode.
var decodeBenchSink *Model

// benchSphere is a UV sphere of 203,776 triangles and 103,113 vertices, with
// normals, colors, and texture coordinates: a mid-sized scanned mesh.
func benchSphere(b *testing.B) nt3d.Geometry {
	b.Helper()
	g, err := nt3d.BuildSphere(nt3d.Sphere{Radius: 1, Segments: 512, Rings: 200, Color: color.RGBA{R: 180, G: 120, B: 60, A: 255}})
	if err != nil {
		b.Fatal(err)
	}
	return g
}

// benchDecode times decode over data, reporting bytes a second and count
// units (triangles or splats) an operation.
func benchDecode(b *testing.B, data []byte, count int, unit string, decode func([]byte, *Options) (*Model, error)) {
	b.Helper()
	m, err := decode(data, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		m, err = decode(data, nil)
		if err != nil {
			b.Fatal(err)
		}
	}
	decodeBenchSink = m
	b.ReportMetric(float64(count), unit)
}

// BenchmarkDecodePLY measures DecodePLY on a binary little-endian mesh PLY of
// 203,776 triangles with normals, colors, and texture coordinates (about 6 MB).
func BenchmarkDecodePLY(b *testing.B) {
	g := benchSphere(b)
	var buf bytes.Buffer
	if err := EncodePLY(&buf, g); err != nil {
		b.Fatal(err)
	}
	benchDecode(b, buf.Bytes(), len(g.Indices)/3, "tris/op", DecodePLY)
}

// BenchmarkDecodeSTL measures DecodeSTL on a binary STL of 203,776 colored
// triangles (about 10 MB), including the welding of their unshared vertices.
func BenchmarkDecodeSTL(b *testing.B) {
	g := benchSphere(b)
	var buf bytes.Buffer
	if err := EncodeSTL(&buf, g); err != nil {
		b.Fatal(err)
	}
	benchDecode(b, buf.Bytes(), len(g.Indices)/3, "tris/op", DecodeSTL)
}

// BenchmarkDecodeOBJ measures DecodeOBJ on a text OBJ of 203,776 triangles
// with vertex colors, normals, and texture coordinates: number parsing more
// than anything.
func BenchmarkDecodeOBJ(b *testing.B) {
	g := benchSphere(b)
	var buf bytes.Buffer
	if err := EncodeOBJ(&buf, g); err != nil {
		b.Fatal(err)
	}
	benchDecode(b, buf.Bytes(), len(g.Indices)/3, "tris/op", DecodeOBJ)
}

// benchSplatCount is the splats of the Gaussian benchmarks: a small capture.
const benchSplatCount = 250_000

// benchSplats is benchSplatCount random splats with degree-1 harmonics,
// the same on every run.
func benchSplats() []csplat {
	r := rand.New(rand.NewPCG(7, 11))
	splats := make([]csplat, benchSplatCount)
	for i := range splats {
		s := &splats[i]
		for k := range 3 {
			s.position[k] = r.Float64()*20 - 10
			s.logScale[k] = r.Float64()*3 - 6
			s.dc[k] = r.Float64()*2 - 1
		}
		var n float64
		for k := range 4 {
			s.rotation[k] = r.NormFloat64()
			n += s.rotation[k] * s.rotation[k]
		}
		n = math.Sqrt(n)
		for k := range 4 {
			s.rotation[k] /= n
		}
		s.opacity = .05 + .9*r.Float64()
		s.rest = make([]float64, 9)
		for k := range s.rest {
			s.rest[k] = r.Float64() - .5
		}
	}
	return splats
}

// BenchmarkDecodeGaussianPLY measures DecodeGaussianPLY on an uncompressed
// binary 3DGS PLY of 250,000 splats with degree-1 harmonics (about 23 MB),
// including the clustering for level of detail that a decode does by default.
func BenchmarkDecodeGaussianPLY(b *testing.B) {
	splats := benchSplats()
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "ply\nformat binary_little_endian 1.0\nelement vertex %d\n", len(splats))
	for _, p := range gaussianProperties {
		fmt.Fprintf(&buf, "property float %s\n", p)
	}
	for j := range 9 {
		fmt.Fprintf(&buf, "property float f_rest_%d\n", j)
	}
	buf.WriteString("end_header\n")
	row := make([]byte, 0, 4*(len(gaussianProperties)+9))
	for _, s := range splats {
		values := []float64{
			s.position[0], s.position[1], s.position[2],
			s.dc[0], s.dc[1], s.dc[2],
			math.Log(s.opacity / (1 - s.opacity)),
			s.logScale[0], s.logScale[1], s.logScale[2],
			s.rotation[0], s.rotation[1], s.rotation[2], s.rotation[3],
		}
		row = row[:0]
		for _, v := range append(values, s.rest...) {
			row = binary.LittleEndian.AppendUint32(row, math.Float32bits(float32(v)))
		}
		buf.Write(row)
	}
	benchDecode(b, buf.Bytes(), len(splats), "splats/op", DecodeGaussianPLY)
}

// BenchmarkDecodeCompressedPLY measures DecodeCompressedPLY on a
// splat-transform compressed PLY of 250,000 splats with degree-1 harmonics
// (about 6 MB), including the default clustering.
func BenchmarkDecodeCompressedPLY(b *testing.B) {
	splats := benchSplats()
	data := encodeCompressedPLY(b, splats, true)
	benchDecode(b, data, len(splats), "splats/op", DecodeCompressedPLY)
}
