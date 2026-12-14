// Copyright (c) 2026 Neomantra Corp.

package nt3dfur

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type furFuzzReader struct{ data []byte }

func (r *furFuzzReader) u8() uint8 {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

var furFloats = [...]float32{0, 0.05, 0.1, 0.5, 1, -1, 2, 10, 1e-6, 1e6, 3e38, float32(math.Inf(1)), float32(math.NaN())}

func (r *furFuzzReader) f32() float32 {
	b := r.u8()
	if b < 210 {
		return furFloats[int(b)%len(furFloats)]
	}
	var raw [4]byte
	for i := range raw {
		raw[i] = r.u8()
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(raw[:]))
}

func (r *furFuzzReader) vec() nt3dmath.Vec3 {
	return nt3dmath.Vec3{X: r.f32(), Y: r.f32(), Z: r.f32()}
}

// FuzzFur exercises New, Coat.Shells, Coat.Fins, and Coat.Sway across arbitrary
// fur configurations and base meshes (mapped, unmapped, flat-shaded, degenerate,
// and textured/normal-mapped), asserting every accepted shell and fin validates.
func FuzzFur(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 4, 0, 8, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Add([]byte{2, 3, 1, 16, 0, 0, 0, 0, 0, 0, 1, 2})

	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	tex, err := nt3d.NewTexture(img)
	if err != nil {
		f.Fatal(err)
	}
	nmap, err := nt3d.NewNormalMap(img)
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &furFuzzReader{data}

		cfg := Config{
			Length:  r.f32(),
			Shells:  int(r.u8() % 8),
			Spacing: r.f32(),
			Density: int(r.u8()%32) * 4,
			Root:    color.RGBA{R: r.u8(), G: r.u8(), B: r.u8(), A: 255},
			Tip:     color.RGBA{R: r.u8(), G: r.u8(), B: r.u8(), A: 255},
			Seed:    uint64(r.u8()),
		}
		if r.u8()&1 == 0 {
			cfg.Spacing = 0
		}
		coat, err := New(cfg)
		if err != nil {
			return
		}

		var base nt3d.Geometry
		if r.u8()&1 == 0 {
			nV := int(r.u8()%6) + 3
			base.Vertices = make([]nt3d.Vertex, nV)
			for i := range base.Vertices {
				base.Vertices[i] = nt3d.Vertex{
					Position: r.vec(),
					Normal:   r.vec(),
					Color:    color.RGBA{R: r.u8(), G: r.u8(), B: r.u8(), A: 255},
				}
			}
			nTri := int(r.u8()%4) + 1
			base.Indices = make([]uint32, nTri*3)
			for i := range base.Indices {
				base.Indices[i] = uint32(int(r.u8()) % nV)
			}
			if r.u8()&1 == 1 {
				base.UV = make([]nt3d.UV, nV)
				for i := range base.UV {
					base.UV[i] = nt3d.UV{U: r.f32(), V: r.f32()}
				}
			}
		} else {
			cb, err := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}})
			if err != nil {
				return
			}
			base = cb
			switch r.u8() % 3 {
			case 0:
				base.UV = nil
			case 1:
				base.Material = &nt3d.Material{Texture: tex, Repeat: r.u8()&1 == 1, Tint: r.u8()&1 == 1}
			case 2:
				base.Material = &nt3d.Material{
					Shading: nt3d.ShadePBR,
					Texture: tex,
					Normal:  nt3d.NormalStyle{Map: nmap},
					PBR:     nt3d.PBRStyle{Roughness: 0.5},
				}
				if withTan, err := nt3d.GenerateTangents(base); err == nil {
					base = withTan
				}
			}
		}

		if shells, err := coat.Shells(base); err == nil {
			for i, sh := range shells {
				if err := sh.Validate(); err != nil {
					t.Fatalf("Coat.Shells returned invalid geometry at shell %d: %v", i, err)
				}
			}
		}
		if fins, err := coat.Fins(base); err == nil {
			if err := fins.Validate(); err != nil {
				t.Fatalf("Coat.Fins returned invalid geometry: %v", err)
			}
		}
		_ = coat.Sway(int(int8(r.u8())), r.vec())
	})
}
