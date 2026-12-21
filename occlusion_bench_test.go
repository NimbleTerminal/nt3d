// Copyright (c) 2026 Neomantra Corp.

package nt3d

import "testing"

var benchOcclusionSink int

func buildBenchOcclusionCity(b *testing.B, withOccluders bool) syntheticCityFixture {
	b.Helper()
	// 8x8 blocks = 128 merged tile draws (~360k triangles across ~3,100 clusters),
	// fitting comfortably in browser/WASI WebAssembly memory across all 5 toolchains.
	return buildSyntheticCity(b, syntheticCityOptions{
		gridBlocks:    8,
		subdivWall:    2,
		withOccluders: withOccluders,
	})
}

func BenchmarkOcclusionCityStreetOff(b *testing.B) {
	city := buildBenchOcclusionCity(b, true)
	var dst []Draw
	f0, err := city.scene.FrameInto(dst, city.flightCam, 1280, 720, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
		Occlude:    false,
	})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	total := 0
	for b.Loop() {
		f, err := city.scene.FrameInto(dst[:0], city.flightCam, 1280, 720, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
		total += len(f.Draws)
	}
	benchOcclusionSink = total
}

func BenchmarkOcclusionCityStreetOn(b *testing.B) {
	city := buildBenchOcclusionCity(b, true)
	var dst []Draw
	var scratch OcclusionScratch
	f0, err := city.scene.FrameInto(dst, city.flightCam, 1280, 720, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	total := 0
	for b.Loop() {
		f, err := city.scene.FrameInto(dst[:0], city.flightCam, 1280, 720, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
		total += len(f.Draws) + f.Occluded()
	}
	benchOcclusionSink = total
}

func BenchmarkOcclusionCityStreetAuto(b *testing.B) {
	city := buildBenchOcclusionCity(b, false)
	var dst []Draw
	var scratch OcclusionScratch
	f0, err := city.scene.FrameInto(dst, city.flightCam, 1280, 720, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	total := 0
	for b.Loop() {
		f, err := city.scene.FrameInto(dst[:0], city.flightCam, 1280, 720, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
		total += len(f.Draws) + f.Occluded()
	}
	benchOcclusionSink = total
}

func BenchmarkOcclusionCityHighViewOn(b *testing.B) {
	city := buildBenchOcclusionCity(b, true)
	var dst []Draw
	var scratch OcclusionScratch
	f0, err := city.scene.FrameInto(dst, city.highCam, 1280, 720, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	total := 0
	for b.Loop() {
		f, err := city.scene.FrameInto(dst[:0], city.highCam, 1280, 720, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
		total += len(f.Draws) + f.Occluded()
	}
	benchOcclusionSink = total
}
