// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"testing"

	"nimbleterminal.dev/nt3d"
)

// A synthetic cloud holds the splats asked for, is a geometry the engine
// accepts, and is the same cloud each time it is made: two runs on a phone
// measure the same thing.
func TestSyntheticCloudIsValidAndTheSameEachTime(t *testing.T) {
	a := synthetic(5000)
	if len(a.Points) != 5000 {
		t.Fatalf("%d points, want 5000", len(a.Points))
	}
	if a.PointStyle.Shape != nt3d.GaussianPoint || a.PointStyle.Blend != nt3d.AlphaBlend {
		t.Fatalf("style %+v is not a blended Gaussian cloud", a.PointStyle)
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	b := synthetic(5000)
	for i := range a.Points {
		if a.Points[i] != b.Points[i] {
			t.Fatalf("point %d differs between two builds", i)
		}
	}
}

// A larger cloud fills the same shape with smaller splats, so the picture
// stays a cloud of about the same density at every size.
func TestSyntheticCloudKeepsItsShapeAsItGrows(t *testing.T) {
	small, large := synthetic(1000), synthetic(64000)
	sb, lb := nt3d.GeometryBounds(small), nt3d.GeometryBounds(large)
	if d := lb.Max.Sub(lb.Min).D().Len() / sb.Max.Sub(sb.Min).D().Len(); d < 0.8 || d > 1.25 {
		t.Fatalf("the cloud's extent changed by %v with its size", d)
	}
	size := func(g nt3d.Geometry) float64 { return g.Points[0].GaussianAxes[0].D().Len() }
	if r := size(small) / size(large); r < 3.5 || r > 4.5 {
		t.Fatalf("64 times the splats are %v times smaller, want 4", r)
	}
}

// The scene the app draws holds the cloud, clustered so a splat budget
// draws fewer of them, and a tap on it finds a splat.
func TestWorldDrawsTheCloudUnderABudgetAndPicksASplat(t *testing.T) {
	w := newWorld()
	if err := w.setSynthetic(20000); err != nil {
		t.Fatal(err)
	}
	if w.loaded != 20000 {
		t.Fatalf("%d splats loaded, want 20000", w.loaded)
	}
	camera := w.flight.camera()
	frame, err := w.scene.Frame(camera, 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	if drawn, resident := frame.SplatSelection(); drawn != 20000 || resident != 20000 {
		t.Fatalf("with no budget %d of %d splats are drawn", drawn, resident)
	}
	// Somewhere along the middle row a tap lands on the cloud.
	hits := 0
	for x := 0; x < 320; x += 8 {
		if hit := w.scene.Pick(camera, frame, float32(x), 120, 4); hit != nil {
			hits++
			if hit.Primitive != nt3d.PointPrimitive || hit.Datum < 0 || hit.Datum >= 20000 {
				t.Fatalf("picked %+v, not one of the cloud's splats", hit)
			}
		}
	}
	if hits == 0 {
		t.Fatal("no tap along the middle row picked a splat")
	}
	w.setBudget(5000)
	frame, err = w.scene.Frame(camera, 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	if drawn, _ := frame.SplatSelection(); drawn > 6000 || drawn < 2500 {
		t.Fatalf("a budget of 5000 draws %d; it is held only roughly", drawn)
	}
	// A second cloud replaces the first.
	if err := w.setSynthetic(3000); err != nil {
		t.Fatal(err)
	}
	if frame, err = w.scene.Frame(w.flight.camera(), 320, 240); err != nil {
		t.Fatal(err)
	}
	if _, resident := frame.SplatSelection(); resident != 3000 {
		t.Fatalf("after replacing the cloud %d splats are resident, want 3000", resident)
	}
}

// The bundled cloud decodes: it is what a page with no address draws.
func TestWorldLoadsTheBundledCloud(t *testing.T) {
	w := newWorld()
	if err := w.setFile("ring.sog", ring, ""); err != nil {
		t.Fatal(err)
	}
	if w.loaded == 0 {
		t.Fatal("no splats loaded")
	}
	if _, err := w.scene.Frame(w.flight.camera(), 320, 240); err != nil {
		t.Fatal(err)
	}
	if err := newWorld().setFile("cloud.sog", []byte("not a cloud"), ""); err == nil {
		t.Fatal("a file that is no cloud loaded")
	}
}

// Synthetic clouds with spherical harmonics attach deterministic bands 0..deg
// (16 coefficients per splat at degree 3) and support both full and paletted SH.
func TestSyntheticSHCloudDegreeThreeAndPalette(t *testing.T) {
	g := syntheticSH(256, 3)
	if len(g.GaussianSH) != 256*16 {
		t.Fatalf("len(GaussianSH) = %d, want %d", len(g.GaussianSH), 256*16)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	w := newWorld()
	if err := w.setSyntheticSH(256, 3, true); err != nil {
		t.Fatalf("setSyntheticSH(palette=true): %v", err)
	}
	frame, err := w.scene.Frame(w.flight.camera(), 160, 120)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}
	if len(frame.Draws) == 0 || frame.Draws[0].Geometry.GaussianSHPalette == nil {
		t.Fatal("expected paletted GaussianSHPalette on drawn cloud")
	}
}
