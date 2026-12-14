// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"slices"
	"testing"

	nt3dclod "nimbleterminal.dev/nt3d/clod"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dsh "nimbleterminal.dev/nt3d/sh"
)

// FuzzGaussianCloud drives NewGaussianCloud, Insert, Remove, ClearPatches,
// BuildFlatGaussians, and Geometry across unclustered, clustered, per-point SH,
// and SHPalette base clouds, asserting every snapshot validates and remains
// immutable across later Remove and Insert operations.
func FuzzGaussianCloud(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 2, 0, 3, 1, 2, 0, 4, 1, 0, 2})
	f.Add([]byte{3, 1, 5, 10, 20, 30, 2, 0, 1, 4, 8, 12, 3, 1})
	f.Add([]byte("00007210000000010121"))

	mark := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	mark.SetNRGBA(0, 0, color.NRGBA{R: 240, G: 80, B: 160, A: 255})
	mark.SetNRGBA(1, 1, color.NRGBA{R: 80, G: 200, B: 240, A: 200})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}

		baseCount := int(r.u8() % 6)
		base := Geometry{
			PointStyle: PointStyle{
				Shape:   GaussianPoint,
				Units:   WorldUnits,
				Blend:   AlphaBlend,
				Precise: r.bit(),
			},
		}
		positions := make([]nt3dmath.Vec3, 0, baseCount)
		for i := range baseCount {
			pos := nt3dmath.Vec3{X: float32(i) * 0.5, Y: float32(i%3) * 0.25, Z: 0}
			base.Points = append(base.Points, Point{
				Position: pos,
				Radius:   0.2,
				Color:    r.rgba(),
				Datum:    i,
				GaussianAxes: [3]nt3dmath.Vec3{
					{X: 0.1},
					{Y: 0.1},
					{Z: 0.1},
				},
			})
			positions = append(positions, pos)
		}

		switch r.u8() % 3 {
		case 1:
			if baseCount > 0 {
				base.GaussianSH = make([]nt3dsh.RGB, baseCount*4)
				for i := range baseCount {
					base.GaussianSH[i*4] = nt3dsh.RGB{0.1, -0.05, 0.08}
				}
			}
		case 2:
			if baseCount > 0 {
				base.GaussianSHPalette = &SHPalette{
					Degree:       1,
					Coefficients: []nt3dsh.RGB{{0.1, 0, 0}, {0, 0.1, 0}, {0, 0, 0.1}},
				}
				base.GaussianSH = make([]nt3dsh.RGB, baseCount)
				base.GaussianSHLabels = make([]uint16, baseCount)
			}
		}

		if r.bit() && baseCount > 0 {
			if set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 2}); err == nil {
				base.Clusters = set
			}
		}

		cloud, err := NewGaussianCloud(base)
		if err != nil {
			return
		}

		type savedSnap struct {
			pts []Point
			sh  []nt3dsh.RGB
			g   Geometry
		}
		var liveIDs []GaussianPatchID
		var saved []savedSnap

		steps := int(r.u8()%12) + 1
		for range steps {
			switch r.u8() % 5 {
			case 0:
				n := int(r.u8() % 4)
				pts := make([]Point, n)
				for i := range pts {
					if r.u8() < 200 {
						pts[i] = Point{
							Position: nt3dmath.Vec3{X: float32(int8(r.u8())) * 0.1, Y: float32(int8(r.u8())) * 0.1, Z: float32(int8(r.u8())) * 0.1},
							Radius:   0.15,
							Color:    r.rgba(),
							GaussianAxes: [3]nt3dmath.Vec3{
								{X: 0.08},
								{Y: 0.08},
								{Z: 0.08},
							},
						}
					} else {
						// Occasionally feed arbitrary/invalid Gaussian fields.
						pts[i] = Point{Position: r.vec(), Radius: r.f32(), Color: r.rgba()}
					}
				}
				if id, err := cloud.Insert(pts); err == nil {
					liveIDs = append(liveIDs, id)
				}
			case 1:
				if flat, err := BuildFlatGaussians(FlatGaussians{
					Image:        mark,
					Center:       r.vec(),
					Normal:       r.vec(),
					Up:           r.vec(),
					Width:        r.f32(),
					Height:       r.f32(),
					NormalOffset: r.f32(),
				}); err == nil {
					if id, err := cloud.Insert(flat); err == nil {
						liveIDs = append(liveIDs, id)
					}
				}
			case 2:
				if len(liveIDs) > 0 {
					pick := int(r.u8()) % len(liveIDs)
					id := liveIDs[pick]
					liveIDs = slices.Delete(liveIDs, pick, pick+1)
					if !cloud.Remove(id) {
						t.Fatalf("Remove(%d) returned false for live patch", id)
					}
				} else {
					_ = cloud.Remove(GaussianPatchID(r.u8()))
				}
			case 3:
				cloud.ClearPatches()
				liveIDs = liveIDs[:0]
			case 4:
				g := cloud.Geometry()
				if len(g.Points) != cloud.Count() {
					t.Fatalf("Geometry() has %d points, Count() = %d", len(g.Points), cloud.Count())
				}
				if err := g.Validate(); err != nil {
					t.Fatalf("GaussianCloud.Geometry() produced invalid Geometry: %v", err)
				}
				if len(saved) < 4 {
					saved = append(saved, savedSnap{
						pts: slices.Clone(g.Points),
						sh:  slices.Clone(g.GaussianSH),
						g:   g,
					})
				}
			}
		}

		finalG := cloud.Geometry()
		if err := finalG.Validate(); err != nil {
			t.Fatalf("final GaussianCloud.Geometry() invalid: %v", err)
		}
		for i, snap := range saved {
			if !slices.Equal(snap.g.Points, snap.pts) {
				t.Fatalf("snapshot %d Points mutated by later GaussianCloud edits", i)
			}
			if !slices.Equal(snap.g.GaussianSH, snap.sh) {
				t.Fatalf("snapshot %d GaussianSH mutated by later GaussianCloud edits", i)
			}
		}
	})
}
