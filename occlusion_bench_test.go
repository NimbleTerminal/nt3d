// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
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

// buildBenchDenseAutoCity builds an 8x8-tile merged-mesh city (192 draws,
// ~900k triangles across ~12,000+ mesh clusters, zero Geometry.Occluders and
// zero Boxes, directional sun shadows on) modeling a dense street-level view
// with 48 narrow terrain strips, sidewalk ribbons, and merged concave buildings
// per tile.
func buildBenchDenseAutoCity(b *testing.B) (*Scene, Camera) {
	b.Helper()
	s := NewScene()
	look := DefaultLook()
	look.Lighting = Lighting{
		Ambient: Ambient{
			Sky:    color.RGBA{R: 78, G: 92, B: 112, A: 255},
			Ground: color.RGBA{R: 40, G: 38, B: 36, A: 255},
		},
		Lights: []Light{{
			Kind:      DirectionalLight,
			Direction: nt3dmath.Vec3{X: 0.55, Y: 0.62, Z: 0.56},
			Color:     color.RGBA{R: 255, G: 247, B: 232, A: 255},
			Intensity: 1.35,
			Shadows:   true,
		}},
	}
	s.SetLook(look)
	arrayTex, layerTable := makeCityLayerTextures(b)
	tileMat := &Material{
		Shading: ShadePBR,
		Texture: arrayTex,
		Repeat:  true,
		Layers:  layerTable,
		PBR:     PBRStyle{Roughness: 0.78},
	}
	const grid = 9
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
			if _, err := s.SetGeometry("dt-"+string(rune('a'+gx))+string(rune('a'+gy)), terrain); err != nil {
				b.Fatal(err)
			}
			bx0, by0 := tx0+9.0, ty0+9.0
			bw := tileSpan - 18.0
			ribbons := Geometry{Material: tileMat}
			appendTerrainStrip94(&ribbons, bx0-1.8, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0+bw, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0, by0-1.8, bw, 0, 0, 1.8, 0.22, 0.05, 0, white)
			appendTerrainStrip94(&ribbons, bx0, by0+bw, bw, 0, 0, 1.8, 0.22, 0.05, 0, white)
			if _, err := s.SetGeometry("dr-"+string(rune('a'+gx))+string(rune('a'+gy)), ribbons); err != nil {
				b.Fatal(err)
			}
			walls := Geometry{
				Material: tileMat,
				Outline:  OutlineStyle{Width: 1.5, Crease: 35, Color: color.RGBA{R: 20, G: 22, B: 28, A: 255}},
			}
			// 9 concave L-shaped buildings per tile (729 buildings across 81 tiles)
			// subdivided into realistic street-level facade triangle density.
			for ly := range 3 {
				for lx := range 3 {
					seed := uint32(gx*59 + gy*113 + lx*17 + ly*29 + 7)
					lotX := bx0 + float32(lx)*26.0
					lotY := by0 + float32(ly)*26.0
					w := float32(21.0 + float32(seed%3))
					d := float32(21.0 + float32((seed>>2)%3))
					h := float32(38.0 + float32((seed*13)%76))
					appendLBuildingMesh(&walls, lotX, lotY, w, d, w*0.62, d*0.62, 0, h, 48, uint16((int(seed)+lx+ly)%3), white, (lx+ly)%2 == 0)
				}
			}
			if _, err := s.SetGeometry("db-"+string(rune('a'+gx))+string(rune('a'+gy)), walls); err != nil {
				b.Fatal(err)
			}
		}
	}
	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 25, Y: 10, Z: 24},
		Distance:   95,
		Azimuth:    -158,
		Elevation:  10,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}
	return s, cam
}

func BenchmarkOcclusionCityDenseAutoOff(b *testing.B) {
	s, cam := buildBenchDenseAutoCity(b)
	var dst []Draw
	f0, err := s.FrameInto(dst, cam, 1280, 720, FrameOptions{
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
		f, err := s.FrameInto(dst[:0], cam, 1280, 720, FrameOptions{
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

func BenchmarkOcclusionCityDenseAutoOn(b *testing.B) {
	s, cam := buildBenchDenseAutoCity(b)
	var dst []Draw
	var scratch OcclusionScratch
	f0, err := s.FrameInto(dst, cam, 1280, 720, FrameOptions{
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
		f, err := s.FrameInto(dst[:0], cam, 1280, 720, FrameOptions{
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
