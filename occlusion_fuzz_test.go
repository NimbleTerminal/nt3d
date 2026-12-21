// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// FuzzOcclusion builds arbitrary scenes of valid convex box and convex prism
// occluders (enclosed inside opaque meshes), automatic-occluder opaque meshes,
// cutout/transparent/outlined/clipped occludees, directional shadows, and
// perspective or orthographic cameras, asserting that FrameOptions.Occlude
// never panics and never alters a single visible pixel on the software depth
// and color reference.
func FuzzOcclusion(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 4, 9, 16, 25, 36, 49, 64, 81, 100, 121, 144})
	f.Add([]byte{255, 128, 64, 32, 16, 8, 4, 2, 1, 0, 77, 199, 45, 210})
	f.Add([]byte{7, 3, 200, 15, 88, 120, 19, 240, 33, 66, 99, 132, 165, 198, 231})

	cutTex := makeCityCutoutTexture(f)
	sw := NewSoftwareRenderer()
	f.Cleanup(func() { sw.Close() })

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}
		s := NewScene()
		look := DefaultLook()
		look.Background = color.RGBA{R: 25, G: 30, B: 38, A: 255}
		if r.bit() {
			dx := float32(int(r.u8())-128)/128.0 + 0.1
			dy := float32(int(r.u8())-128)/128.0 + 0.2
			dz := 0.35 + float32(r.u8())/255.0
			look.Lighting = Lighting{
				Ambient: Ambient{Sky: color.RGBA{R: 90, G: 100, B: 115, A: 255}, Ground: color.RGBA{R: 40, G: 40, B: 42, A: 255}},
				Lights: []Light{{
					Kind:      DirectionalLight,
					Direction: nt3dmath.Vec3{X: dx, Y: dy, Z: dz},
					Color:     white,
					Intensity: 1.1,
					Shadows:   r.bit(),
				}},
			}
		}
		s.SetLook(look)

		nTiles := int(r.u8()%6) + 2
		for ti := range nTiles {
			kind := r.u8() % 6
			tx := (float32(r.u8())/255.0 - 0.5) * 40.0
			ty := (float32(r.u8())/255.0 - 0.5) * 40.0
			tz := (float32(r.u8())/255.0 - 0.5) * 10.0
			col := color.RGBA{R: 60 + r.u8()%180, G: 60 + r.u8()%180, B: 60 + r.u8()%180, A: 255}

			var g Geometry
			switch kind {
			case 0, 1:
				// Merged multi-building opaque mesh carrying exact enclosed Box or convex polygon Footprint occluders.
				g.Material = &Material{Shading: ShadePBR, DoubleSided: r.bit(), PBR: PBRStyle{Roughness: 0.7}}
				if r.bit() {
					g.Outline = OutlineStyle{Width: 1.5, Color: color.RGBA{R: 15, G: 15, B: 18, A: 255}}
				}
				nParts := int(r.u8()%3) + 1
				useOcc := r.bit()
				for p := range nParts {
					ox := (float32(r.u8())/255.0 - 0.5) * 16.0
					oy := (float32(r.u8())/255.0 - 0.5) * 16.0
					z0 := float32(p) * 1.5
					h := 2.0 + float32(r.u8()%18)
					if r.bit() {
						w := 2.0 + float32(r.u8()%10)
						d := 2.0 + float32(r.u8()%10)
						fp := [][2]float32{{ox, oy}, {ox + w, oy}, {ox + w, oy + d}, {ox, oy + d}}
						appendExtrudedFootprintMesh(&g, fp, z0, z0+h, 2, 2, 0, col)
						if useOcc {
							var box nt3dmath.AABB
							box.Include(nt3dmath.Vec3{X: ox, Y: oy, Z: z0})
							box.Include(nt3dmath.Vec3{X: ox + w, Y: oy + d, Z: z0 + h})
							g.Occluders = append(g.Occluders, Occluder{Box: box})
						}
					} else {
						sides := 3 + int(r.u8()%5) // 3..7-sided regular/elliptical convex polygon.
						rx := 2.0 + float32(r.u8()%7)
						ry := 2.0 + float32(r.u8()%7)
						rot := float64(r.u8()) * (2 * math.Pi / 256.0)
						fp := make([][2]float32, sides)
						for k := range sides {
							ang := rot + float64(k)*2*math.Pi/float64(sides)
							fp[k] = [2]float32{
								ox + rx*float32(math.Cos(ang)),
								oy + ry*float32(math.Sin(ang)),
							}
						}
						appendExtrudedFootprintMesh(&g, fp, z0, z0+h, 1, 2, 0, col)
						if useOcc {
							g.Occluders = append(g.Occluders, Occluder{Footprint: fp, MinZ: z0, MaxZ: z0 + h})
						}
					}
				}
				g.Layer = nil // Single-layer material here.
			case 2:
				// Cutout quad/box (never an occluder).
				var err error
				g, err = BuildCuboid(Cuboid{
					Size:  nt3dmath.Vec3{X: 3 + float32(r.u8()%6), Y: 3 + float32(r.u8()%6), Z: 4 + float32(r.u8()%8)},
					Color: col,
					Material: &Material{
						Shading:     ShadePBR,
						Alpha:       AlphaCutout,
						Texture:     cutTex,
						DoubleSided: r.bit(),
					},
				})
				if err != nil {
					continue
				}
			case 3:
				// Transparent mesh (never an occluder).
				col.A = 80 + r.u8()%120
				var err error
				g, err = BuildCuboid(Cuboid{
					Size:     nt3dmath.Vec3{X: 3 + float32(r.u8()%6), Y: 3 + float32(r.u8()%6), Z: 3 + float32(r.u8()%8)},
					Color:    col,
					Material: &Material{Shading: ShadePBR, Alpha: AlphaTransparent, PBR: PBRStyle{Roughness: 0.3}},
				})
				if err != nil {
					continue
				}
			case 4:
				// Narrow straddling ground strip + concave L-building walls (auto-cluster mode).
				g.Material = &Material{Shading: ShadePBR, DoubleSided: r.bit(), PBR: PBRStyle{Roughness: 0.75}}
				if r.bit() {
					appendTerrainStrip94(&g, -20, -2, 40, 0, 0, 1.8, -1.5, 0.3, 0, col)
				} else {
					w := 4.0 + float32(r.u8()%8)
					d := 4.0 + float32(r.u8()%8)
					h := 4.0 + float32(r.u8()%14)
					appendLBuildingMesh(&g, -w*0.5, -d*0.5, w, d, w*0.6, d*0.6, 0, h, 3, 0, col, r.bit())
				}
				g.UV = nil
				g.Layer = nil
			default:
				// Box primitives + points/lines.
				g.Boxes = []Box{{
					Min:   nt3dmath.Vec3{X: -2, Y: -2, Z: -2},
					Size:  nt3dmath.Vec3{X: 2 + float32(r.u8()%5), Y: 2 + float32(r.u8()%5), Z: 2 + float32(r.u8()%6)},
					Color: col,
				}}
				if r.bit() {
					g.Lines = []Vertex{
						{Position: nt3dmath.Vec3{X: -3, Y: -3, Z: 0}, Color: white},
						{Position: nt3dmath.Vec3{X: 3, Y: 3, Z: 5}, Color: white},
					}
				}
			}

			id, err := s.SetGeometry(fmt.Sprintf("n-%d", ti), g)
			if err != nil {
				continue
			}
			yaw := (float64(r.u8()) / 255.0) * 6.2831853
			_ = s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: tx, Y: ty, Z: tz}).Mul(nt3dmath.RotationZ(yaw)))
			if r.u8() < 32 {
				_ = s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1, Y: 0.2}, Offset: tx}})
			}
			if kind == 5 && r.u8() < 32 {
				_ = s.SetNodeOnTop(id, true)
			}
		}

		cam := Camera{
			Projection: Perspective,
			Target:     nt3dmath.Vec3{X: (float32(r.u8())/255.0 - 0.5) * 12, Y: (float32(r.u8())/255.0 - 0.5) * 12, Z: (float32(r.u8())/255.0 - 0.5) * 6},
			Distance:   4.0 + float64(r.u8()%45),
			Azimuth:    (float64(r.u8())/255.0)*360.0 - 180.0,
			Elevation:  (float64(r.u8())/255.0)*140.0 - 70.0,
			FOV:        35.0 + float64(r.u8()%55),
			Near:       0.3,
			Far:        300,
		}
		if r.u8() < 40 {
			cam.Projection = Orthographic
		}
		if err := cam.Validate(); err != nil {
			return
		}

		const w, h = 80, 56
		skipCulled := r.bit()
		fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{
			SkipHidden: true,
			SkipCulled: skipCulled,
			Occlude:    false,
		})
		if err != nil {
			return
		}
		var scratch OcclusionScratch
		fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       skipCulled,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		if err != nil {
			t.Fatalf("StillFrameInto(Occlude: true) failed where Occlude: false succeeded: %v", err)
		}

		imgOff, err := sw.Render(fOff)
		if err != nil {
			t.Fatalf("Render(off): %v", err)
		}
		imgOn, err := sw.Render(fOn)
		if err != nil {
			t.Fatalf("Render(on): %v", err)
		}
		if diffPx, maxDelta := countDiffPixels(imgOff, imgOn); diffPx != 0 {
			t.Fatalf("FuzzOcclusion false cull: %d pixels differed (max channel delta %d), statsOff=%+v statsOn=%+v",
				diffPx, maxDelta, fOff.Stats(), fOn.Stats())
		}
	})
}
