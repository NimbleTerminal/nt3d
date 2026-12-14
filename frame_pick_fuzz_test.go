// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// FuzzFramePickAndStats exercises Scene.Pick, Scene.TryPick, Frame.PointsReach,
// Frame.Unproject, Frame.StatsInto, Frame.SplatSelectionInto, SoftwareRenderer,
// and RenderWireframe across scene-built FrameInto snapshots and hand-built
// Frames carrying arbitrary DrawOrder slices, geometry primitives, cutout and
// sprite textures, and camera poses. None may panic; TryPick and the renderers
// agree on malformed DrawOrder slices.
func FuzzFramePickAndStats(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add([]byte{255, 0, 1, 0, 2, 0, 3, 128, 64, 32, 16, 8, 4, 2, 1})
	f.Add([]byte{3, 1, 0, 0, 99, 250, 12, 34, 56, 78, 90, 11, 22, 33, 44})

	texImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			a := uint8(255)
			if (x+y)%2 == 1 {
				a = 0
			}
			texImg.SetNRGBA(x, y, color.NRGBA{R: 220, G: 140, B: 60, A: a})
		}
	}
	validTex, err := NewTexture(texImg)
	if err != nil {
		f.Fatal(err)
	}
	sw := NewSoftwareRenderer()
	f.Cleanup(func() { sw.Close() })

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}
		s := NewScene()

		nNodes := int(r.u8() % 5)
		for idx := range nNodes {
			var g Geometry
			switch r.u8() % 6 {
			case 0:
				nVerts := int(r.u8()%6) + 1
				g.Vertices = make([]Vertex, nVerts)
				for i := range g.Vertices {
					g.Vertices[i] = Vertex{Position: r.vec(), Normal: r.vec(), Color: r.rgba()}
				}
				nIdx := int(r.u8() % 10)
				g.Indices = make([]uint32, nIdx)
				for i := range g.Indices {
					g.Indices[i] = uint32(r.u8() % 8)
				}
				if r.bit() {
					nUV := int(r.u8() % 7)
					g.UV = make([]UV, nUV)
					for i := range g.UV {
						g.UV[i] = UV{U: r.f32(), V: r.f32()}
					}
				}
				m := r.material()
				if r.bit() {
					if r.bit() {
						m.Texture = validTex
					} else {
						m.Texture = &Texture{}
					}
				}
				m.DoubleSided = r.bit()
				g.Material = m
			case 1:
				g.PointStyle = PointStyle{
					Shape: PointShape(r.u8() % 4),
					Units: PointUnits(r.u8() % 2),
					Blend: PointBlend(r.u8() % 3),
				}
				if r.bit() {
					if r.bit() {
						g.PointStyle.Texture = validTex
					} else {
						g.PointStyle.Texture = &Texture{}
					}
					g.PointStyle.Columns = uint32(r.u8())
					g.PointStyle.Rows = uint32(r.u8())
				}
				nPts := int(r.u8()%5) + 1
				g.Points = make([]Point, nPts)
				for i := range g.Points {
					g.Points[i] = Point{Position: r.vec(), Radius: r.f32(), Color: r.rgba(), Datum: i}
				}
			case 2:
				g.Boxes = []Box{{Min: r.vec(), Size: r.vec(), Color: r.rgba(), Datum: idx}}
			case 3:
				g.LineWidth = r.f32()
				nL := int(r.u8() % 5)
				g.Lines = make([]Vertex, nL)
				for i := range g.Lines {
					g.Lines[i] = Vertex{Position: r.vec(), Color: r.rgba()}
				}
			case 4:
				g.Arrows = []Arrow{{Start: r.vec(), End: r.vec(), Width: r.f32(), HeadSize: r.f32(), Color: r.rgba()}}
			default:
				cb, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: r.rgba()})
				if err == nil {
					g = cb
					if r.bit() {
						g.Material = &Material{Alpha: AlphaCutout, Texture: validTex, Repeat: r.bit()}
					}
				}
			}

			if id, err := s.SetGeometry(string(rune('a'+idx)), g); err == nil {
				if r.bit() {
					_ = s.SetVisible(id, false)
				}
				if r.bit() {
					_ = s.SetNodeDrawOrder(id, DrawOrder{Layer: int(int8(r.u8())), Key: int64(int8(r.u8()))})
				}
				_ = s.SetTransform(id, nt3dmath.Translation(r.vec()))
			}
		}

		cam := DefaultCamera()
		cam.Elevation, cam.Azimuth, cam.Distance = r.f64(), r.f64(), r.f64()
		cam.Origin = [3]float64{r.f64(), r.f64(), r.f64()}
		if r.bit() {
			cam.Projection = Perspective
		}

		w := int(int8(r.u8())%24) + 8
		h := int(int8(r.u8())%20) + 6

		var frame Frame
		if r.bit() && cam.Validate() == nil && w >= 1 && h >= 1 {
			opts := FrameOptions{SkipHidden: r.bit(), SkipCulled: r.bit()}
			built, err := s.FrameInto(nil, cam, w, h, opts)
			if err != nil {
				return
			}
			frame = built
		} else {
			// Hand-built unvalidated Frame.
			nDraws := int(r.u8() % 4)
			draws := make([]Draw, nDraws)
			for i := range draws {
				draws[i] = Draw{
					Node:   NodeID(r.u8() % 4),
					Hidden: r.bit(),
					World:  nt3dmath.Translation(r.vec()),
					Geometry: Geometry{
						Vertices: []Vertex{
							{Position: r.vec(), Color: r.rgba()},
							{Position: r.vec(), Color: r.rgba()},
							{Position: r.vec(), Color: r.rgba()},
						},
						Indices: []uint32{uint32(r.u8() % 5), uint32(r.u8() % 5), uint32(r.u8() % 5)},
						UV:      []UV{{U: r.f32(), V: r.f32()}},
					},
				}
				if r.bit() {
					tex := validTex
					if r.bit() {
						tex = &Texture{}
					}
					draws[i].Geometry.Material = &Material{Alpha: AlphaCutout, Texture: tex}
				}
				if r.bit() {
					draws[i].Geometry.PointStyle = PointStyle{
						Shape:   PointShape(r.u8() % 4),
						Units:   PointUnits(r.u8() % 2),
						Blend:   PointBlend(r.u8() % 3),
						Texture: &Texture{},
						Columns: uint32(r.u8()),
						Rows:    uint32(r.u8()),
					}
					draws[i].Geometry.Points = []Point{{Position: r.vec(), Radius: r.f32(), Color: r.rgba()}}
				}
			}
			frame = Frame{
				Width:       w,
				Height:      h,
				Matrix:      cam.valid().Matrix(1),
				Origin:      [3]float64{r.f64(), r.f64(), r.f64()},
				Perspective: r.bit(),
				Cull:        r.bit(),
				SplatBudget: int(int8(r.u8())) * 4,
				Draws:       draws,
			}
			if r.bit() {
				nDyn := int(r.u8() % 4)
				frame.DynamicLines = make([]Vertex, nDyn)
				for i := range frame.DynamicLines {
					frame.DynamicLines[i] = Vertex{Position: r.vec(), Color: r.rgba()}
				}
			}
		}

		// Attach an arbitrary DrawOrder slice (nil, valid permutation, short, long, negative, duplicate).
		switch r.u8() % 4 {
		case 0:
			frame.DrawOrder = nil
		case 1:
			n := len(frame.Draws)
			order := make([]int32, n)
			for i := range n {
				order[i] = int32(n - 1 - i)
			}
			frame.DrawOrder = order
		default:
			m := int(r.u8() % 6)
			order := make([]int32, m)
			for i := range order {
				order[i] = int32(int8(r.u8()) % 7)
			}
			frame.DrawOrder = order
		}

		px, py, tol := r.f32(), r.f32(), r.f32()
		hit := s.Pick(cam, frame, px, py, tol)
		tryHit, tryErr := s.TryPick(cam, frame, px, py, tol)
		if validateDrawOrder(frame.DrawOrder, len(frame.Draws)) != nil {
			if tryErr == nil || hit != nil || tryHit != nil {
				t.Fatalf("malformed DrawOrder %v for %d draws accepted by Pick/TryPick: hit=%v tryHit=%v err=%v",
					frame.DrawOrder, len(frame.Draws), hit, tryHit, tryErr)
			}
		} else if (hit == nil) != (tryHit == nil) {
			t.Fatalf("Pick (%v) and TryPick (%v) disagreed", hit, tryHit)
		}

		_ = frame.PointsReach(int(int8(r.u8())), px, py, tol)
		_, _ = frame.Unproject(px, py, r.f32())

		var scratch StatsScratch
		_ = frame.StatsInto(&scratch)
		_, _ = frame.SplatSelectionInto(&scratch)

		_, _ = sw.Render(frame)
		_, _ = RenderWireframe(frame, 20, 8)
	})
}
