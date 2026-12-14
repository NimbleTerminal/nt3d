// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"testing"
)

// decodeBenchSink keeps each benchmark's last tile alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the decode.
var decodeBenchSink *image.NRGBA

// benchTile is a 256×256 opaque tile, the same on every run, that compresses
// about as imagery does: smooth bands of color with per-pixel noise.
func benchTile() *image.NRGBA {
	r := rand.New(rand.NewPCG(7, 11))
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			s := math.Sin(float64(x)/23) + math.Cos(float64(y)/17) + math.Sin(float64(x+y)/41)
			noise := func() uint8 { return uint8(r.IntN(24)) }
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(60+30*s) + noise(), G: uint8(110+35*s) + noise(), B: uint8(80+20*s) + noise(), A: 255})
		}
	}
	return img
}

// benchDecodeTile times decodeTileImage over data, as Globe.Update decodes
// each tile a source returns.
func benchDecodeTile(b *testing.B, data []byte) {
	b.Helper()
	img, err := decodeTileImage(data)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		img, err = decodeTileImage(data)
		if err != nil {
			b.Fatal(err)
		}
	}
	decodeBenchSink = img
	b.ReportMetric(256*256, "pixels/op")
}

// BenchmarkDecodeTilePNG measures decodeTileImage on a 256×256 opaque PNG
// tile: the config read, the inflate and unfiltering, and the conversion of
// the RGBA image it gives to NRGBA.
func BenchmarkDecodeTilePNG(b *testing.B) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, benchTile()); err != nil {
		b.Fatal(err)
	}
	benchDecodeTile(b, buf.Bytes())
}

// BenchmarkDecodeTileJPEG measures decodeTileImage on a 256×256 JPEG tile at
// quality 85: the config read, the baseline decode, and the conversion of the
// YCbCr image it gives to NRGBA.
func BenchmarkDecodeTileJPEG(b *testing.B) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, benchTile(), &jpeg.Options{Quality: 85}); err != nil {
		b.Fatal(err)
	}
	benchDecodeTile(b, buf.Bytes())
}
