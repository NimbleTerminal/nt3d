// Copyright (c) 2026 Neomantra Corp.

package nt3dgltf

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"nimbleterminal.dev/nt3d/mesh"
)

// decodeBenchSink keeps each benchmark's last model alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the decode.
var decodeBenchSink *nt3dmesh.Model

// packGLB wraps a glTF JSON document and its binary buffer as a GLB: the
// header, the JSON chunk padded with spaces, and the BIN chunk padded with
// zeros, each to four bytes.
func packGLB(document string, buffer []byte) []byte {
	for len(document)%4 != 0 {
		document += " "
	}
	for len(buffer)%4 != 0 {
		buffer = append(buffer, 0)
	}
	out := make([]byte, 0, 12+8+len(document)+8+len(buffer))
	out = append(out, "glTF"...)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(12+8+len(document)+8+len(buffer)))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(document)))
	out = append(out, "JSON"...)
	out = append(out, document...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(buffer)))
	out = append(out, "BIN\x00"...)
	return append(out, buffer...)
}

// benchGridGLB is a GLB of one mesh: a side×side grid of quads, two
// triangles each, with float POSITION, NORMAL, and TEXCOORD_0 and uint32
// indices, the layout an exporter writes for a textured terrain or scan.
func benchGridGLB(side int) (data []byte, triangles int) {
	n := side + 1
	var buffer []byte
	f32 := func(v float32) { buffer = binary.LittleEndian.AppendUint32(buffer, math.Float32bits(v)) }
	for j := range n {
		for i := range n {
			x, z := float32(i)/float32(side), float32(j)/float32(side)
			f32(x)
			f32(0.05 * float32(math.Sin(float64(9*x))*math.Cos(float64(7*z))))
			f32(z)
		}
	}
	normals := len(buffer)
	for range n * n {
		f32(0)
		f32(1)
		f32(0)
	}
	uvs := len(buffer)
	for j := range n {
		for i := range n {
			f32(float32(i) / float32(side))
			f32(float32(j) / float32(side))
		}
	}
	indices := len(buffer)
	for j := range side {
		for i := range side {
			a := uint32(j*n + i)
			b, c, d := a+1, a+uint32(n), a+uint32(n)+1
			for _, k := range []uint32{a, c, b, b, c, d} {
				buffer = binary.LittleEndian.AppendUint32(buffer, k)
			}
		}
	}
	triangles = 2 * side * side
	document := fmt.Sprintf(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":%d}],`+
		`"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":%d,"target":34962},{"buffer":0,"byteOffset":%d,"byteLength":%d,"target":34962},{"buffer":0,"byteOffset":%d,"byteLength":%d,"target":34962},{"buffer":0,"byteOffset":%d,"byteLength":%d,"target":34963}],`+
		`"accessors":[{"bufferView":0,"componentType":5126,"count":%d,"type":"VEC3","min":[0,-0.05,0],"max":[1,0.05,1]},{"bufferView":1,"componentType":5126,"count":%d,"type":"VEC3"},{"bufferView":2,"componentType":5126,"count":%d,"type":"VEC2"},{"bufferView":3,"componentType":5125,"count":%d,"type":"SCALAR"}],`+
		`"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0}`,
		len(buffer), normals, normals, uvs-normals, uvs, indices-uvs, indices, len(buffer)-indices,
		n*n, n*n, n*n, 3*triangles)
	return packGLB(document, buffer), triangles
}

// BenchmarkDecodeGLB measures Decode on a GLB of one indexed mesh of 204,800
// triangles with normals and texture coordinates (about 5.8 MB): the buffer
// reads, the placed flat objects, and the scene asset.
func BenchmarkDecodeGLB(b *testing.B) {
	data, triangles := benchGridGLB(320)
	benchDecode(b, data, triangles, "tris/op")
}

// BenchmarkDecodeGLBGaussianSplatting measures Decode on a GLB of one
// KHR_gaussian_splatting primitive of 250,000 float splats with degree-1
// harmonics (about 23 MB), including the default clustering for level of
// detail.
func BenchmarkDecodeGLBGaussianSplatting(b *testing.B) {
	const count = 250_000
	r := rand.New(rand.NewPCG(7, 11))
	attrs := []splatAttr{
		{name: "POSITION", kind: "VEC3", component: 5126},
		{name: "KHR_gaussian_splatting:ROTATION", kind: "VEC4", component: 5126},
		{name: "KHR_gaussian_splatting:SCALE", kind: "VEC3", component: 5126},
		{name: "KHR_gaussian_splatting:OPACITY", kind: "SCALAR", component: 5126},
	}
	for m := range 4 {
		l := min(m, 1)
		attrs = append(attrs, splatAttr{name: fmt.Sprintf("KHR_gaussian_splatting:SH_DEGREE_%d_COEF_%d", l, m-l), kind: "VEC3", component: 5126})
	}
	for range count {
		q := []float64{r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64()}
		n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3])
		for k := range q {
			q[k] /= n
		}
		rows := [][]float64{
			{r.Float64()*20 - 10, r.Float64()*20 - 10, r.Float64()*20 - 10},
			q,
			{math.Exp(r.Float64()*3 - 6), math.Exp(r.Float64()*3 - 6), math.Exp(r.Float64()*3 - 6)},
			{.05 + .9*r.Float64()},
		}
		for range 4 {
			rows = append(rows, []float64{r.Float64() - .5, r.Float64() - .5, r.Float64() - .5})
		}
		for k := range attrs {
			attrs[k].rows = append(attrs[k].rows, rows[k])
		}
	}
	document, files := splatDoc(b, attrs, ellipse, "")
	text := strings.Replace(string(document), `{"uri":"side.bin",`, `{`, 1)
	benchDecode(b, packGLB(text, files["side.bin"]), count, "splats/op")
}

// benchDecode times Decode over data, reporting bytes a second and count
// units (triangles or splats) an operation.
func benchDecode(b *testing.B, data []byte, count int, unit string) {
	b.Helper()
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
	b.ReportMetric(float64(count), unit)
}
