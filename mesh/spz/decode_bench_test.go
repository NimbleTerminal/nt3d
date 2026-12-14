// Copyright (c) 2026 Neomantra Corp.

package nt3dspz

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/klauspost/compress/zstd"
	"nimbleterminal.dev/nt3d/mesh"
)

// decodeBenchSink keeps each benchmark's last model alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the decode.
var decodeBenchSink *nt3dmesh.Model

// benchCopies is how many times the 576-splat ring fixture is laid out in a
// grid for the benchmarks: 249,984 splats.
const benchCopies = 434

// benchFixture is the version 3 ring fixture, embedded rather than read so
// that the benchmarks also run where a test has no file system (TinyGo's
// js/wasm under Node).
//
//go:embed testdata/gaussian-ring.v3.spz
var benchFixture []byte

// benchRing reads the version 3 ring fixture and lays benchCopies of it out
// side by side, so the benchmarks need no large file in testdata. Alphas,
// colors, scales, and harmonics are jittered a step or two, the same on every
// run, so the copies compress about as a capture does rather than as repeats.
// It returns the header, with the new splat count, and the six arrays.
func benchRing(b *testing.B) (header []byte, arrays [6][]byte) {
	b.Helper()
	r, err := gzip.NewReader(bytes.NewReader(benchFixture))
	if err != nil {
		b.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		b.Fatal(err)
	}
	h, err := readHeader(raw)
	if err != nil {
		b.Fatal(err)
	}
	at := uint64(16)
	var ring [6][]byte
	for i, size := range h.sizes() {
		ring[i] = raw[at : at+size]
		at += size
	}
	n := int(h.points)
	// Each copy moves along x and z by the ring's width in fixed point.
	var lo, hi int32 = 1 << 23, -1 << 23
	for i := range n {
		b := ring[0][9*i:]
		x := int32(b[0]) | int32(b[1])<<8 | int32(int8(b[2]))<<16
		lo, hi = min(lo, x), max(hi, x)
	}
	span := hi - lo + 1
	const across = 21
	jitter := rand.New(rand.NewPCG(7, 11))
	for c := range benchCopies {
		for i, a := range ring {
			if i == 4 {
				arrays[i] = append(arrays[i], a...)
				continue
			}
			if i != 0 {
				for _, v := range a {
					arrays[i] = append(arrays[i], byte(min(255, max(0, int(v)+jitter.IntN(5)-2))))
				}
				continue
			}
			for j := range n {
				p := a[9*j : 9*j+9]
				var moved [9]byte
				copy(moved[:], p)
				for k, shift := range [3]int32{span * int32(c%across-across/2), 0, span * int32(c/across-across/2)} {
					v := int32(p[3*k]) | int32(p[3*k+1])<<8 | int32(int8(p[3*k+2]))<<16 + shift
					if v < -1<<23 || v >= 1<<23 {
						b.Fatalf("copy %d leaves the fixed-point range", c)
					}
					moved[3*k], moved[3*k+1], moved[3*k+2] = byte(v), byte(v>>8), byte(v>>16)
				}
				arrays[0] = append(arrays[0], moved[:]...)
			}
		}
	}
	header = append([]byte(nil), raw[:16]...)
	binary.LittleEndian.PutUint32(header[8:], uint32(n*benchCopies))
	return header, arrays
}

// benchDecode times Decode over data, reporting bytes a second and splats an
// operation.
func benchDecode(b *testing.B, data []byte) {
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
	b.ReportMetric(float64(576*benchCopies), "splats/op")
}

// BenchmarkDecodeV3 measures Decode on a version 3 SPZ, one gzip stream, of
// 249,984 splats with degree-1 harmonics (about 3 MB): the inflate, the
// unpacking, and the default clustering for level of detail.
func BenchmarkDecodeV3(b *testing.B) {
	header, arrays := benchRing(b)
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(header)
	for _, a := range arrays {
		w.Write(a)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	benchDecode(b, buf.Bytes())
}

// BenchmarkDecodeV4 measures Decode on a version 4 SPZ, one zstd stream an
// array behind an NGSP header, of the same 249,984 splats: the zstd decodes,
// the unpacking, and the default clustering.
func BenchmarkDecodeV4(b *testing.B) {
	header, arrays := benchRing(b)
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		b.Fatal(err)
	}
	var streams [][]byte
	for _, a := range arrays {
		if len(a) > 0 {
			streams = append(streams, enc.EncodeAll(a, nil))
		}
	}
	file := make([]byte, 32)
	copy(file, header)
	binary.LittleEndian.PutUint32(file[4:], 4)
	file[14], file[15] = 0, byte(len(streams))
	binary.LittleEndian.PutUint32(file[16:], 32)
	k := 0
	for _, a := range arrays {
		if len(a) > 0 {
			file = binary.LittleEndian.AppendUint64(file, uint64(len(streams[k])))
			file = binary.LittleEndian.AppendUint64(file, uint64(len(a)))
			k++
		}
	}
	for _, s := range streams {
		file = append(file, s...)
	}
	benchDecode(b, file)
}
