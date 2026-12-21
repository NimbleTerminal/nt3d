// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"image/color"
	"math"
	"slices"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func FuzzLayeredOutline(f *testing.F) {
	f.Add([]byte{2, 6, 30, 0, 10, 20, 30, 1, 0, 1, 2, 0, 2, 3, 1, 4, 5, 1, 5, 2})
	f.Add([]byte{3, 8, 45, 1, 0, 50, 80, 2, 0, 1, 2, 2, 3, 0, 4, 5, 6, 6, 7, 4})
	f.Add([]byte{4, 5, 0, 0, 255, 128, 64, 0, 0, 1, 2, 1, 3, 4})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 8 {
			return
		}
		p := 0
		nextByte := func() byte {
			b := data[p%len(data)]
			p++
			return b
		}
		nextFloat := func() float32 {
			if p+4 <= len(data) {
				bits := binary.LittleEndian.Uint32(data[p : p+4])
				p += 4
				return math.Float32frombits(bits)
			}
			return (float32(nextByte()) - 128) / 32
		}

		nLayers := int(nextByte()%5) + 1
		nVerts := int(nextByte()%14) + 3
		creaseDeg := float32(nextByte()) // 0..255 (tests validation > 180 too)
		units := PointUnits(nextByte() % 3)

		styles := make([]LayerStyle, nLayers)
		for i := range styles {
			mode := nextByte() % 4
			switch mode {
			case 0:
				// Inherit geometry outline.
			case 1:
				styles[i].NoOutline = true
			case 2:
				styles[i].OutlineWidth = float32(nextByte()%40) * 0.5
			case 3:
				styles[i].OutlineWidth = nextFloat()
			}
			if nextByte()&1 != 0 {
				styles[i].OutlineColor = color.RGBA{R: nextByte(), G: nextByte(), B: nextByte(), A: nextByte()}
			}
		}
		table, err := NewLayerTable(styles)
		if err != nil {
			return
		}

		// Quantize vertex positions onto a small grid so shared edges and seams occur frequently.
		verts := make([]Vertex, nVerts)
		layers := make([]uint16, nVerts)
		for i := range verts {
			verts[i] = Vertex{
				Position: nt3dmath.Vec3{
					X: float32(int(nextByte()%5)-2) * 0.4,
					Y: float32(int(nextByte()%5)-2) * 0.4,
					Z: float32(int(nextByte()%5)-2) * 0.4,
				},
				Normal: nt3dmath.Vec3{
					X: float32(int(nextByte()%3) - 1),
					Y: float32(int(nextByte()%3) - 1),
					Z: 1,
				}.Normalize(),
				Color: color.RGBA{R: nextByte(), G: nextByte(), B: nextByte(), A: 128 + nextByte()%128},
			}
			layers[i] = uint16(int(nextByte()) % (nLayers + 1)) // Occasionally out-of-range for Validate.
		}
		if nextByte()%5 == 0 {
			layers = nil
		}

		nTris := int(nextByte()%10) + 1
		indices := make([]uint32, nTris*3)
		for i := range indices {
			indices[i] = uint32(int(nextByte()) % nVerts)
		}

		// Crease and outline normal extraction must never panic and must be deterministic.
		degClamped := float32(int(creaseDeg) % 181)
		segA := creaseSegmentsWithLayers(verts, indices, nil, layers, degClamped)
		segB := creaseSegmentsWithLayers(verts, indices, nil, layers, degClamped)
		if !slices.Equal(segA, segB) {
			t.Fatalf("non-deterministic creaseSegmentsWithLayers: %v vs %v", segA, segB)
		}
		codesA := outlineNormalsWithLayers(verts, layers)
		codesB := outlineNormalsWithLayers(verts, layers)
		if !slices.Equal(codesA, codesB) {
			t.Fatalf("non-deterministic outlineNormalsWithLayers")
		}

		alpha := AlphaOpaque
		if nextByte()%3 == 1 {
			alpha = AlphaTransparent
		}
		g := Geometry{
			Vertices: verts,
			Indices:  indices,
			Layer:    layers,
			Material: &Material{Shading: ShadeUnlit, Alpha: alpha, Layers: table},
			Outline: OutlineStyle{
				Width:  float32(nextByte()%20) * 0.25,
				Color:  color.RGBA{R: nextByte(), G: nextByte(), B: nextByte(), A: 255},
				Units:  units,
				Crease: creaseDeg,
			},
		}

		s := NewScene()
		if _, err := s.SetGeometry("fuzz", g); err != nil {
			return
		}
		frame, err := s.StillFrame(DefaultCamera(), 32, 32)
		if err != nil {
			return
		}
		sw := NewSoftwareRenderer()
		defer sw.Close()
		if _, err := sw.Render(frame); err != nil {
			t.Fatalf("software render failed on valid layered outline geometry: %v", err)
		}
	})
}
