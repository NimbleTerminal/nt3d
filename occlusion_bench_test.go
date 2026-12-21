// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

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

func BenchmarkOcclusionCityStreetAutoStrips(b *testing.B) {
	s := NewScene()
	arrayTex, layerTable := makeCityLayerTextures(b)
	tileMat := &Material{
		Shading: ShadePBR,
		Texture: arrayTex,
		Repeat:  true,
		Layers:  layerTable,
		PBR:     PBRStyle{Roughness: 0.78},
	}
	const grid = 6
	const tileSpan = float32(96.0)
	halfSpan := float32(grid) * tileSpan * 0.5
	for gy := range grid {
		for gx := range grid {
			tx0 := -halfSpan + float32(gx)*tileSpan
			ty0 := -halfSpan + float32(gy)*tileSpan
			terrain := Geometry{Material: tileMat}
			for st := range 48 {
				if (gx+gy)%2 == 0 {
					appendTerrainStrip94(&terrain, tx0+float32(st)*2.0, ty0, 0, tileSpan, 2.0, 0, 0, 0.35, 2, white)
				} else {
					appendTerrainStrip94(&terrain, tx0, ty0+float32(st)*2.0, tileSpan, 0, 0, 2.0, 0, 0.35, 2, white)
				}
			}
			if _, err := s.SetGeometry("t-"+string(rune('a'+gx))+string(rune('a'+gy)), terrain); err != nil {
				b.Fatal(err)
			}
			bx0, by0 := tx0+11.0, ty0+11.0
			bw := tileSpan - 22.0
			ribbons := Geometry{Material: tileMat}
			appendTerrainStrip94(&ribbons, bx0-1.8, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0+bw, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0, by0-1.8, bw, 0, 0, 1.8, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0, by0+bw, bw, 0, 0, 1.8, 0.22, 0.05, 0, white)
			if _, err := s.SetGeometry("r-"+string(rune('a'+gx))+string(rune('a'+gy)), ribbons); err != nil {
				b.Fatal(err)
			}
			walls := Geometry{Material: tileMat}
			for ly := range 2 {
				for lx := range 2 {
					seed := uint32(gx*59 + gy*113 + lx*17 + ly*29 + 7)
					lotX := bx0 + float32(lx)*38.0
					lotY := by0 + float32(ly)*38.0
					w := float32(32.0 + float32(seed%4))
					d := float32(32.0 + float32((seed>>2)%4))
					h := float32(42.0 + float32((seed*13)%68))
					appendLBuildingMesh(&walls, lotX, lotY, w, d, w*0.62, d*0.62, 0, h, 8, uint16((int(seed)+lx+ly)%3), white, (lx+ly)%2 == 0)
				}
			}
			if _, err := s.SetGeometry("b-"+string(rune('a'+gx))+string(rune('a'+gy)), walls); err != nil {
				b.Fatal(err)
			}
		}
	}
	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 35, Y: 18, Z: 21},
		Distance:   75,
		Azimuth:    -164,
		Elevation:  12,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}
	var dst []Draw
	var scratch OcclusionScratch
	f0, err := s.FrameInto(dst, cam, 640, 360, FrameOptions{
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
		f, err := s.FrameInto(dst[:0], cam, 640, 360, FrameOptions{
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
