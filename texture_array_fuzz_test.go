// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// FuzzLayeredMaterial feeds arbitrary layer counts, vertex layer indices, UVs
// (including negative, huge, and non-finite coordinates), and per-layer scalars
// into layered materials and geometries: invalid inputs return errors without
// panicking, and every accepted scene renders and answers picks without error.
func FuzzLayeredMaterial(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{3, 1, 0, 1, 2, 0, 4, 5, 1, 1, 2, 3})
	f.Add([]byte{4, 2, 3, 2, 1, 0, 10, 19, 18, 0, 255, 128})
	f.Add([]byte{2, 0, 99, 0, 1, 1, 15, 16, 17, 18, 19, 20})

	baseImgs := [5]image.Image{
		solidLayerImage(4, 4, color.NRGBA{220, 60, 50, 255}),
		patternLayerImage(4, 4, color.NRGBA{50, 200, 80, 255}, color.NRGBA{50, 200, 80, 0}, 2, 2),
		solidLayerImage(4, 4, color.NRGBA{60, 100, 230, 180}),
		solidLayerImage(4, 4, color.NRGBA{230, 200, 50, 255}),
		solidLayerImage(4, 4, color.NRGBA{180, 70, 210, 255}),
	}
	normImgs := [5]image.Image{
		solidLayerImage(4, 4, color.NRGBA{128, 128, 255, 255}),
		solidLayerImage(4, 4, color.NRGBA{170, 128, 230, 255}),
		solidLayerImage(4, 4, color.NRGBA{128, 170, 230, 255}),
		solidLayerImage(4, 4, color.NRGBA{90, 150, 220, 255}),
		solidLayerImage(4, 4, color.NRGBA{160, 90, 220, 255}),
	}
	ormImgs := [5]image.Image{
		solidLayerImage(4, 4, color.NRGBA{255, 128, 0, 255}),
		solidLayerImage(4, 4, color.NRGBA{180, 200, 255, 255}),
		solidLayerImage(4, 4, color.NRGBA{220, 60, 128, 255}),
		solidLayerImage(4, 4, color.NRGBA{140, 240, 30, 255}),
		solidLayerImage(4, 4, color.NRGBA{255, 255, 255, 255}),
	}

	var albedoStacks, normStacks, ormStacks [6]*Texture
	for k := 1; k <= 5; k++ {
		var err error
		albedoStacks[k], err = NewTextureArray(baseImgs[:k], TextureOptions{KeepCPU: true})
		if err != nil {
			f.Fatal(err)
		}
		normStacks[k], err = NewNormalMapArray(normImgs[:k], TextureOptions{KeepCPU: true})
		if err != nil {
			f.Fatal(err)
		}
		ormStacks[k], err = NewORMMapArray(ormImgs[:k], TextureOptions{KeepCPU: true})
		if err != nil {
			f.Fatal(err)
		}
	}

	renderer := NewSoftwareRenderer()
	f.Cleanup(func() { renderer.Close() })

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}
		nAlbedo := int(r.u8()%5) + 1
		nNorm := int(r.u8()%5) + 1
		nORM := int(r.u8()%5) + 1

		m := &Material{
			Shading:   ShadingModel(r.u8() % 4),
			Alpha:     AlphaMode(r.u8() % 5),
			Threshold: r.f32(),
			Repeat:    r.bit(),
			Tint:      r.bit(),
			Texture:   albedoStacks[nAlbedo],
		}
		if r.bit() {
			m.Normal = NormalStyle{Map: normStacks[nNorm], Strength: r.f32(), Repeat: r.bit()}
		}
		if m.Shading == ShadePBR || r.u8() < 16 {
			m.PBR = PBRStyle{
				Roughness:         r.f32(),
				Metallic:          r.f32(),
				ORMMap:            ormStacks[nORM],
				ORMRepeat:         r.bit(),
				OcclusionStrength: r.f32(),
				NoOcclusion:       r.bit(),
			}
		}
		if r.bit() {
			m.Emission = EmissionStyle{
				Color:     r.rgba(),
				Intensity: r.f32(),
				Map:       albedoStacks[int(r.u8()%5)+1],
				Repeat:    r.bit(),
			}
		}
		if r.bit() {
			nTable := int(r.u8() % 6)
			entries := make([]LayerStyle, nTable)
			for i := range entries {
				entries[i] = LayerStyle{
					NormalStrength:    r.f32(),
					NoNormal:          r.bit(),
					EmissionIntensity: r.f32(),
					NoEmission:        r.bit(),
				}
				if m.Shading == ShadePBR || r.u8() < 24 {
					entries[i].OcclusionStrength = r.f32()
					entries[i].NoOcclusion = r.bit()
					entries[i].Roughness = r.f32()
					entries[i].NoRoughness = r.bit()
					entries[i].Metallic = r.f32()
					entries[i].NoMetallic = r.bit()
				}
			}
			if tbl, err := NewLayerTable(entries); err == nil {
				m.Layers = tbl
			}
		}

		n := nt3dmath.Vec3{Z: 1}
		g := Geometry{
			Material: m,
			Vertices: []Vertex{
				{Position: nt3dmath.Vec3{X: -1, Y: -1}, Normal: n, Color: r.rgba()},
				{Position: nt3dmath.Vec3{X: 1, Y: -1}, Normal: n, Color: r.rgba()},
				{Position: nt3dmath.Vec3{X: 1, Y: 1}, Normal: n, Color: r.rgba()},
				{Position: nt3dmath.Vec3{X: -1, Y: 1}, Normal: n, Color: r.rgba()},
				{Position: nt3dmath.Vec3{X: -0.5, Y: -0.5, Z: 0.2}, Normal: n, Color: r.rgba()},
				{Position: nt3dmath.Vec3{X: 0.5, Y: -0.5, Z: 0.2}, Normal: n, Color: r.rgba()},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3, 0, 4, 5},
		}
		if r.u8() > 16 {
			g.UV = make([]UV, len(g.Vertices))
			for i := range g.UV {
				g.UV[i] = UV{U: r.f32(), V: r.f32()}
			}
		}
		switch r.u8() % 4 {
		case 0:
			// nil Layer -> defaults to layer 0
		case 1:
			// Valid-range or slightly out-of-range layer indices
			g.Layer = make([]uint16, len(g.Vertices))
			for i := range g.Layer {
				g.Layer[i] = uint16(r.u8() % 7)
			}
		case 2:
			// Arbitrary uint16 indices including 65535
			g.Layer = make([]uint16, len(g.Vertices))
			for i := range g.Layer {
				g.Layer[i] = uint16(r.u8()) | uint16(r.u8())<<8
			}
		case 3:
			// Mismatched slice length
			g.Layer = make([]uint16, int(r.u8()%8))
		}

		s := NewScene()
		s.SetLook(Look{
			Background: color.RGBA{10, 12, 16, 255},
			Lighting: Lighting{
				Ambient: Ambient{Sky: color.RGBA{200, 200, 200, 255}, Intensity: 0.5},
				Lights:  []Light{{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.3, Y: -0.4, Z: -1}, Color: color.RGBA{255, 255, 255, 255}, Intensity: 1}},
			},
		})
		if _, err := s.SetGeometry("mesh", g); err != nil {
			return
		}
		cam := DefaultCamera()
		frame, err := s.StillFrame(cam, 16, 12)
		if err != nil {
			t.Fatalf("StillFrame failed on accepted layered geometry: %v", err)
		}
		_ = frame.Stats()
		_ = s.Pick(cam, frame, 8, 6, 0)
		if _, err := renderer.Render(frame); err != nil {
			t.Fatalf("software renderer failed on accepted layered frame: %v", err)
		}
	})
}
