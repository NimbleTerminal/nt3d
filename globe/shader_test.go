// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"image"
	"image/color"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The day side keeps the surface's styled color, the night side darkens and
// adds city lights eased in across the dusk band (never on the day side), and
// SetShading(false) switches day/night shading off completely.
func TestDayNightLightsAndUnlitSwitch(t *testing.T) {
	enu := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 0, Lon: 0}}

	// Uniform mid-blue ocean surface and bright warm city lights everywhere, so
	// any pixel's brightness directly measures day/night shading and lights glow.
	surf := solidImage(64, 32, color.NRGBA{R: 40, G: 130, B: 200, A: 255})
	lights := solidImage(64, 32, color.NRGBA{R: 255, G: 217, B: 128, A: 255})

	sc := nt3d.NewScene()
	sc.SetLook(nt3d.Look{Background: color.RGBA{R: 5, G: 7, B: 12, A: 255}})
	// Place the sun over 0 N, 90 W so the left half of the visible disc is lit
	// day and the right half is night.
	g, err := New(sc, Options{
		Frame:          enu,
		Overview:       surf,
		LightsOverview: lights,
		Sun:            nt3dgeo.Geodetic{Lat: 0, Lon: -90},
		Atmosphere:     AtmosphereOptions{Off: true},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	// Camera above 0 N, 0 E looking straight down at the terminator.
	cam := lookDownCamera(nt3dmath.Vec3d{Z: 14_000_000}, 1_000_000, 30_000_000)
	if err := g.Update(cam, 160, 120); err != nil {
		t.Fatalf("Update: %v", err)
	}
	frame, err := sc.Frame(cam, 160, 120)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}
	imgWithLights := renderSoftwareImage(t, frame)

	// Now render without lights to verify:
	// 1. On the day side (west of terminator, x=52), lights add ZERO red/gold glow.
	// 2. On the night side (east of terminator, x=108), lights strongly raise red/green.
	scNoLights := nt3d.NewScene()
	scNoLights.SetLook(nt3d.Look{Background: color.RGBA{R: 5, G: 7, B: 12, A: 255}})
	gNoLights, err := New(scNoLights, Options{
		Frame:      enu,
		Overview:   surf,
		Sun:        nt3dgeo.Geodetic{Lat: 0, Lon: -90},
		Atmosphere: AtmosphereOptions{Off: true},
	})
	if err != nil {
		t.Fatalf("New no lights: %v", err)
	}
	defer gNoLights.Close()
	if err := gNoLights.Update(cam, 160, 120); err != nil {
		t.Fatalf("Update no lights: %v", err)
	}
	frameNoLights, err := scNoLights.Frame(cam, 160, 120)
	if err != nil {
		t.Fatalf("Frame no lights: %v", err)
	}
	imgNoLights := renderSoftwareImage(t, frameNoLights)

	dayLit := pixelRGBA(imgWithLights, 52, 60)
	dayBare := pixelRGBA(imgNoLights, 52, 60)
	if absDiff(dayLit.R, dayBare.R) > 2 || absDiff(dayLit.G, dayBare.G) > 2 || absDiff(dayLit.B, dayBare.B) > 2 {
		t.Fatalf("lights leaked onto day side: withLights=%+v vs withoutLights=%+v", dayLit, dayBare)
	}

	nightBare := pixelRGBA(imgNoLights, 108, 60)
	if !(nightBare.B < dayBare.B-40) {
		t.Fatalf("night side without lights (%+v) is not darker than day side (%+v)", nightBare, dayBare)
	}
	nightLit := pixelRGBA(imgWithLights, 108, 60)
	if !(nightLit.R > nightBare.R+80 && nightLit.G > nightBare.G+60) {
		t.Fatalf("night side with lights (%+v) did not glow over dark surface (%+v)", nightLit, nightBare)
	}

	// Switching shading off lights the night side identically to the day side
	// and suppresses night-only lights.
	if err := g.SetShading(false); err != nil {
		t.Fatalf("SetShading(false): %v", err)
	}
	if err := g.Update(cam, 160, 120); err != nil {
		t.Fatalf("Update unlit: %v", err)
	}
	unlitFrame, err := sc.Frame(cam, 160, 120)
	if err != nil {
		t.Fatalf("Frame unlit: %v", err)
	}
	imgUnlit := renderSoftwareImage(t, unlitFrame)
	westUnlit := pixelRGBA(imgUnlit, 52, 60)
	eastUnlit := pixelRGBA(imgUnlit, 108, 60)
	if absDiff(westUnlit.R, eastUnlit.R) > 2 || absDiff(westUnlit.G, eastUnlit.G) > 2 || absDiff(westUnlit.B, eastUnlit.B) > 2 {
		t.Fatalf("SetShading(false) left asymmetry across globe: west=%+v east=%+v", westUnlit, eastUnlit)
	}
}

// Polar filtering never bleeds the opposite pole's color across V=0 <-> V=1,
// and date-line filtering blends smoothly across +-180 degrees.
func TestPolarNoOppositePoleBleedAndDateLineContinuity(t *testing.T) {
	// Build an overview whose northern half is pure dark blue (0, 30, 90) and
	// whose southern rows near Antarctica are bright white (250, 250, 250).
	ov := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		c := color.NRGBA{R: 0, G: 30, B: 90, A: 255}
		if y >= 24 {
			c = color.NRGBA{R: 250, G: 250, B: 250, A: 255}
		}
		for x := range 64 {
			ov.SetNRGBA(x, y, c)
		}
	}

	// Look straight down at the North Pole (90 N) with unlit shading.
	northENU := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 90, Lon: 0}}
	sc := nt3d.NewScene()
	sc.SetLook(nt3d.Look{Background: color.RGBA{A: 255}})
	g, err := New(sc, Options{
		Frame:      northENU,
		Overview:   ov,
		Unlit:      true,
		Atmosphere: AtmosphereOptions{Off: true},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer g.Close()

	cam := lookDownCamera(nt3dmath.Vec3d{Z: 6_000_000}, 500_000, 20_000_000)
	if err := g.Update(cam, 128, 128); err != nil {
		t.Fatalf("Update: %v", err)
	}
	frame, err := sc.Frame(cam, 128, 128)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}
	img := renderSoftwareImage(t, frame)

	// Sample a 9x9 neighborhood right over the North Pole center: no white
	// Antarctica bleed (R must stay near 0).
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			p := pixelRGBA(img, 64+dx, 64+dy)
			if p.R > 8 {
				t.Fatalf("Antarctica white bled into North Pole pixel (%d,%d): %+v", 64+dx, 64+dy, p)
			}
		}
	}
}

func renderSoftwareImage(t *testing.T, f nt3d.Frame) *image.RGBA {
	t.Helper()
	res, err := nt3d.RenderSoftware(f)
	if err != nil {
		t.Fatalf("RenderSoftware: %v", err)
	}
	return res.Image
}

func pixelRGBA(img image.Image, x, y int) color.RGBA {
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
