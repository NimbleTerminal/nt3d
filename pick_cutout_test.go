// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

// Picks pass through a cutout's gaps to what the renderer shows behind
// them, whether triangles are tested one by one or through the index.
func TestPickThroughCutout(t *testing.T) {
	// Vertical stripes, solid and clear, repeated four times across.
	stripes := image.NewNRGBA(image.Rect(0, 0, 8, 1))
	for x := range 8 {
		a := uint8(255)
		if x%2 == 1 {
			a = 0
		}
		stripes.SetNRGBA(x, 0, color.NRGBA{128, 128, 128, a})
	}
	tex, err := NewTexture(stripes)
	check(t, err)
	red := color.RGBA{220, 30, 30, 255}
	for _, n := range []int{2, 17} { // 2 triangles, then 512: indexed.
		t.Run(fmt.Sprint(n, "x", n), func(t *testing.T) {
			s := NewScene()
			front, err := BuildHeightfield(Heightfield{NX: n, NY: n, MinX: -1.5, MaxX: 1.5, MinY: -1.5, MaxY: 1.5, Heights: make([]float32, n*n), Material: &Material{Texture: tex, Alpha: AlphaCutout, Repeat: true}})
			check(t, err)
			for i := range front.UV {
				front.UV[i].U *= 4
			}
			back, err := BuildHeightfield(Heightfield{NX: 2, NY: 2, MinX: -3, MaxX: 3, MinY: -3, MaxY: 3, Heights: make([]float32, 4), Color: red})
			check(t, err)
			frontID, err := s.SetGeometry("front", front)
			check(t, err)
			check(t, s.SetTransform(frontID, nt3dmath.Translation(nt3dmath.Vec3{Z: .3})))
			backID, err := s.SetGeometry("back", back)
			check(t, err)
			camera := DefaultCamera()
			camera.Projection, camera.Elevation = Perspective, 89
			f, err := s.Frame(camera, 120, 120)
			check(t, err)
			f.Lighting = even
			if n > 2 {
				s.Pick(camera, f, 60, 60, 1) // Starts the index; wait for it.
				<-s.nodes[frontID].pickIndex.done
				if s.pickIndex(f, 0) == nil {
					t.Fatal("the front was not indexed")
				}
			}
			img := softwareRender(f)
			agree, through, cases := 0, 0, 0
			for y := 20; y < 100; y += 3 {
				for x := 20; x < 100; x++ {
					hit := s.Pick(camera, f, float32(x)+.5, float32(y)+.5, 1)
					if hit == nil {
						t.Fatalf("pick at %d,%d hit nothing", x, y)
					}
					shown := frontID
					if color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) == red {
						shown = backID
					}
					cases++
					if hit.Node == shown {
						agree++
					}
					if hit.Node == backID {
						through++
					}
				}
			}
			if through < cases/3 || through > cases*2/3 {
				t.Fatalf("%d of %d picks went through the gaps", through, cases)
			}
			// Texels at the stripes' edges blend; the picture and the pick
			// sample them a hair apart.
			if agree < cases*97/100 {
				t.Fatalf("picks agree with the picture at %d of %d pixels", agree, cases)
			}
		})
	}
}

// Picks go through a cutout exactly where the picture does, near the
// threshold too: both sample the texture filtered, at full size.
func TestPickCutoutMatchesPixels(t *testing.T) {
	// Alpha falls across three texels; the middle one is under the
	// threshold, so filtering moves the cut from where texels change.
	fade := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	for x, a := range []uint8{255, 100, 0} {
		fade.SetNRGBA(x, 0, color.NRGBA{128, 128, 128, a})
	}
	tex, err := NewTexture(fade)
	check(t, err)
	red := color.RGBA{220, 30, 30, 255}
	s := NewScene()
	front, err := BuildHeightfield(Heightfield{NX: 2, NY: 2, MinX: -1.5, MaxX: 1.5, MinY: -1.5, MaxY: 1.5, Heights: make([]float32, 4), Material: &Material{Texture: tex, Alpha: AlphaCutout, Threshold: .4}})
	check(t, err)
	// Across the fade, a pick cuts where the renderers' sample does: the
	// same filtered alpha against the same threshold, not rounded to 8 bits.
	for i := range 3000 {
		u := float32(i) / 3000
		g := Geometry{Indices: []uint32{0, 1, 2}, UV: []UV{{U: u}, {U: u}, {U: u}}, Material: front.Material}
		if cut, drawn := cutAt(&g, 0, 0, 0), tex.sampleLinear(UV{U: u}, false, 0, false)[3] >= .4; cut == drawn {
			t.Fatalf("at u=%v the pick cuts %v, the renderers draw %v", u, cut, drawn)
		}
	}
	back, err := BuildHeightfield(Heightfield{NX: 2, NY: 2, MinX: -3, MaxX: 3, MinY: -3, MaxY: 3, Heights: make([]float32, 4), Color: red})
	check(t, err)
	frontID, err := s.SetGeometry("front", front)
	check(t, err)
	check(t, s.SetTransform(frontID, nt3dmath.Translation(nt3dmath.Vec3{Z: .3})))
	backID, err := s.SetGeometry("back", back)
	check(t, err)
	camera := DefaultCamera()
	camera.Projection, camera.Elevation = Perspective, 89
	f, err := s.Frame(camera, 120, 120)
	check(t, err)
	f.Lighting = even
	img := softwareRender(f)
	for y := 20; y < 100; y += 2 {
		for x := 20; x < 100; x++ {
			hit := s.Pick(camera, f, float32(x)+.5, float32(y)+.5, 0)
			shown := frontID
			if at(img, x, y) == red {
				shown = backID
			}
			if hit == nil || hit.Node != shown {
				t.Fatalf("pixel (%d, %d) shows node %d; the pick hit %+v", x, y, shown, hit)
			}
		}
	}
}

// A pick skips the points of a draw whose bounds, grown by how far its
// points reach on screen and by the tolerance, do not come near the pixel:
// a frame of many clouds tests only the ones under the cursor. Skipping
// changes no answer: every pixel picks what it picks with bounds unknown,
// where every point is tested.
func TestPickSkipsFarCloudsWithoutChangingTheAnswer(t *testing.T) {
	s := NewScene()
	rng := rand.New(rand.NewSource(5))
	for i := range 30 {
		var g Geometry
		g.PointStyle = PointStyle{Shape: HardPoint}
		if i%3 == 1 {
			g.PointStyle = PointStyle{Shape: SoftPoint, Units: WorldUnits, Blend: AlphaBlend}
		}
		for range 40 {
			p := Point{Position: nt3dmath.Vec3{X: rng.Float32() - .5, Y: rng.Float32() - .5, Z: rng.Float32() - .5}, Radius: 1 + 3*rng.Float32(), Color: color.RGBA{255, 255, 255, 255}, Datum: rng.Intn(1000)}
			if g.PointStyle.Units == WorldUnits {
				p.Radius = .02 + .05*rng.Float32()
			}
			g.Points = append(g.Points, p)
		}
		id, err := s.SetGeometry(fmt.Sprintf("cloud %d", i), g)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i%6-3) * 1.5, Y: float32(i/6-2) * 1.5})))
	}
	for _, perspective := range []bool{false, true} {
		c := DefaultCamera()
		c.Distance = 12
		if perspective {
			c.Projection = Perspective
		}
		f, err := s.Frame(c, 200, 150)
		check(t, err)
		unbounded := f
		unbounded.Draws = append([]Draw(nil), f.Draws...)
		for i := range unbounded.Draws {
			unbounded.Draws[i].Geometry.Bounds = nt3dmath.AABB{Min: nt3dmath.Vec3{X: 1}, Max: nt3dmath.Vec3{}} // Not valid: nothing is skipped.
		}
		// The clouds are 1.5 apart: from the middle of one, most are out of
		// reach, and the one under the pixel is not.
		reached := 0
		for i := range f.Draws {
			if !f.pointsOutOfReach(&f.Draws[i], 100, 75, 3) {
				reached++
			}
		}
		if reached == 0 || reached > 12 {
			t.Fatalf("perspective %v: %d of 30 clouds are in reach of the middle pixel", perspective, reached)
		}
		hits := 0
		for _, tolerance := range []float32{0, 3} {
			for y := float32(1); y < 150; y += 7 {
				for x := float32(1); x < 200; x += 7 {
					got, want := s.Pick(c, f, x, y, tolerance), s.Pick(c, unbounded, x, y, tolerance)
					if (got == nil) != (want == nil) || got != nil && (got.Node != want.Node || got.Index != want.Index || got.Datum != want.Datum) {
						t.Fatalf("perspective %v tolerance %g at %g,%g: picked %+v, and with every point tested %+v", perspective, tolerance, x, y, got, want)
					}
					if got != nil {
						hits++
					}
				}
			}
		}
		if hits < 20 {
			t.Fatalf("perspective %v: only %d picks hit anything; the test compares too little", perspective, hits)
		}
	}
}
