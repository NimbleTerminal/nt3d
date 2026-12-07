// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
)

var updateReference = flag.Bool("update-reference", false, "rewrite testdata/reference from what the globe draws now")

const (
	referenceWidth  = 240
	referenceHeight = 160
	referenceLevels = 8
	referenceShare  = 0.008
)

type referenceFixture struct {
	overview       *image.NRGBA
	lightsOverview *image.NRGBA
	tiles          map[tileKey][]byte
}

var (
	refFixtureOnce sync.Once
	refFixtureData *referenceFixture
)

// evaluateCartoonEarth evaluates a deterministic cartoon-Earth surface color
// and city-lights color at (latDeg, lonDeg), matching the toon-dusk palette
// (#0b1d2e / #12293f / #1b3a55 ocean bands, #465f4f land, #e6ebe8 polar ice,
// #04070b coastline ink, and #ffd980 night city lights) with landmasses
// crossing the +-180 deg date line and surrounding the Arctic and Antarctic.
func evaluateCartoonEarth(latDeg, lonDeg float64, fineDetail bool) (surf, light color.NRGBA) {
	lat := latDeg * math.Pi / 180.0
	lon := lonDeg * math.Pi / 180.0

	// Smooth harmonic continent field (periodic in lon so -180 and +180 match
	// analytically to machine precision).
	h := 0.36*math.Sin(lon-0.4)*math.Cos(lat) +
		0.28*math.Cos(2*lon+0.9)*math.Cos(1.3*lat) +
		0.22*math.Sin(3*lon-1.1)*math.Sin(2*lat) +
		0.18*math.Cos(lon+2.7)*math.Cos(lat)*math.Cos(lat) -
		0.05
	if fineDetail {
		// Finer archipelago islands and bays present in z>=3 pyramid tiles.
		h += 0.055 * math.Sin(12*lon+0.5) * math.Cos(10*lat)
	}

	// Antarctic continent cap below -70 deg; open Arctic basin above +81 deg.
	if latDeg < -68.0 {
		t := min(1.0, (-68.0-latDeg)/8.0)
		h = h*(1-t) + 0.45*t
	}
	if latDeg > 79.0 {
		t := min(1.0, (latDeg-79.0)/6.0)
		h = h*(1-t) - 0.38*t
	}

	// Palette tones from ntmaps recipes/earth toon-dusk.
	switch {
	case math.Abs(h) < 0.018:
		// Dark ink coastline.
		surf = color.NRGBA{R: 0x04, G: 0x07, B: 0x0b, A: 0xff}
	case h >= 0.018:
		if latDeg < -66.0 || (latDeg > 70.0 && h > 0.22) {
			surf = color.NRGBA{R: 0xe6, G: 0xeb, B: 0xe8, A: 0xff}
		} else {
			surf = color.NRGBA{R: 0x46, G: 0x5f, B: 0x4f, A: 0xff}
		}
	case h > -0.10:
		surf = color.NRGBA{R: 0x1b, G: 0x3a, B: 0x55, A: 0xff}
	case h > -0.26:
		surf = color.NRGBA{R: 0x12, G: 0x29, B: 0x3f, A: 0xff}
	default:
		surf = color.NRGBA{R: 0x0b, G: 0x1d, B: 0x2e, A: 0xff}
	}

	// City lights on land between -58 and +68 latitude, including coastal hubs
	// along the terminator and across the +-180 deg date line.
	if h > 0.025 && latDeg > -58.0 && latDeg < 68.0 {
		cityField := math.Sin(9*lon)*math.Cos(8*lat) + 0.5*math.Cos(17*lon+1.3)*math.Sin(13*lat)
		threshold := 0.88
		if fineDetail {
			threshold = 0.80
		}
		if cityField > threshold {
			alpha := min(1.0, (cityField-threshold)/(1.35-threshold))
			light = color.NRGBA{
				R: 0xff,
				G: 0xd9,
				B: 0x80,
				A: uint8(math.Round(alpha * 245)),
			}
		}
	}
	return surf, light
}

func getReferenceFixture() *referenceFixture {
	refFixtureOnce.Do(func() {
		const ovW, ovH = 512, 256
		ov := image.NewNRGBA(image.Rect(0, 0, ovW, ovH))
		lov := image.NewNRGBA(image.Rect(0, 0, ovW, ovH))
		for y := range ovH {
			lat := 90.0 - (float64(y)+0.5)/float64(ovH)*180.0
			for x := range ovW {
				lon := -180.0 + (float64(x)+0.5)/float64(ovW)*360.0
				s, l := evaluateCartoonEarth(lat, lon, false)
				ov.SetNRGBA(x, y, s)
				lov.SetNRGBA(x, y, l)
			}
		}

		// Pre-bake deterministic 128x128 Web Mercator tiles for two focus regions:
		// 1) around (25 N, -10 E) for orbit/dusk views (z = 2..4)
		// 2) around (10 N, 180 E) straddling both sides of the date line (z = 2..4)
		tiles := make(map[tileKey][]byte, 64)
		bakeTile := func(c Coord) {
			if _, exists := tiles[tileKey{Layer: SurfaceLayer, Coord: c}]; exists {
				return
			}
			const side = 128
			sImg := image.NewNRGBA(image.Rect(0, 0, side, side))
			lImg := image.NewNRGBA(image.Rect(0, 0, side, side))
			west, east := c.LonBounds()
			invN := 1.0 / math.Ldexp(1, c.Z)
			fine := c.Z >= 3
			for py := range side {
				yMerc := (float64(c.Y) + (float64(py)+0.5)/float64(side)) * invN
				lat := MercatorYToLat(yMerc)
				for px := range side {
					lon := west + (east-west)*(float64(px)+0.5)/float64(side)
					s, l := evaluateCartoonEarth(lat, lon, fine)
					sImg.SetNRGBA(px, py, s)
					lImg.SetNRGBA(px, py, l)
				}
			}
			var sBuf, lBuf bytes.Buffer
			_ = png.Encode(&sBuf, sImg)
			_ = png.Encode(&lBuf, lImg)
			tiles[tileKey{Layer: SurfaceLayer, Coord: c}] = sBuf.Bytes()
			tiles[tileKey{Layer: LightsLayer, Coord: c}] = lBuf.Bytes()
		}

		foci := []nt3dgeo.Geodetic{
			{Lat: 36.0, Lon: 55.0},
			{Lat: 34.0, Lon: 179.0},
			{Lat: 34.0, Lon: -179.0},
		}
		for z := 2; z <= 4; z++ {
			n := 1 << z
			for _, f := range foci {
				center, ok := TileForGeodetic(f, z)
				if !ok {
					continue
				}
				for dy := -1; dy <= 1; dy++ {
					ny := center.Y + dy
					if ny < 0 || ny >= n {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := ((center.X+dx)%n + n) % n
						bakeTile(Coord{Z: z, X: nx, Y: ny})
					}
				}
			}
		}

		refFixtureData = &referenceFixture{
			overview:       ov,
			lightsOverview: lov,
			tiles:          tiles,
		}
	})
	return refFixtureData
}

func (f *referenceFixture) source() Source {
	return SourceFunc(func(_ context.Context, layer Layer, z, x, y int) ([]byte, error) {
		if data, ok := f.tiles[tileKey{Layer: layer, Coord: Coord{Z: z, X: x, Y: y}}]; ok {
			return data, nil
		}
		return nil, ErrNoTile
	})
}

type referenceCase struct {
	name   string
	focus  nt3dgeo.Geodetic
	sun    nt3dgeo.Geodetic
	eyeGeo nt3dgeo.Geodetic
	tgtGeo nt3dgeo.Geodetic
	near   float64
	far    float64
}

var globeReferenceCases = []referenceCase{
	{
		// Whole Earth from high orbit: lit day continents/oceans on left, dark
		// night side with glowing city lights on right, and lit atmosphere rim.
		name:   "orbit",
		focus:  nt3dgeo.Geodetic{Lat: 24.0, Lon: 48.0},
		sun:    nt3dgeo.Geodetic{Lat: 20.0, Lon: -25.0},
		eyeGeo: nt3dgeo.Geodetic{Lat: 24.0, Lon: 48.0, Height: 14_500_000},
		tgtGeo: nt3dgeo.Geodetic{Lat: 24.0, Lon: 48.0, Height: 0},
		near:   1_000_000,
		far:    30_000_000,
	},
	{
		// Oblique view along the dusk terminator with draped z=4 pyramid tiles,
		// inked coastlines, twilight gradient, emerging night lights, and rim.
		name:   "dusk",
		focus:  nt3dgeo.Geodetic{Lat: 36.0, Lon: 55.0},
		sun:    nt3dgeo.Geodetic{Lat: 18.0, Lon: -28.0},
		eyeGeo: nt3dgeo.Geodetic{Lat: 18.0, Lon: 48.0, Height: 3_400_000},
		tgtGeo: nt3dgeo.Geodetic{Lat: 40.0, Lon: 58.0, Height: 0},
		near:   250_000,
		far:    16_000_000,
	},
	{
		// Centered across the +-180 degree date line where inked coastlines,
		// ocean bands, city lights, and mixed tile zooms cross the antimeridian.
		name:   "dateline",
		focus:  nt3dgeo.Geodetic{Lat: 34.0, Lon: 180.0},
		sun:    nt3dgeo.Geodetic{Lat: 18.0, Lon: 108.0},
		eyeGeo: nt3dgeo.Geodetic{Lat: 18.0, Lon: 180.0, Height: 4_500_000},
		tgtGeo: nt3dgeo.Geodetic{Lat: 38.0, Lon: 180.0, Height: 0},
		near:   300_000,
		far:    18_000_000,
	},
	{
		// Over the North Pole across the +85.0511 deg Mercator-to-overview cap
		// ring, showing polar terminator and zero opposite-pole bleed.
		name:   "pole",
		focus:  nt3dgeo.Geodetic{Lat: 88.0, Lon: 0.0},
		sun:    nt3dgeo.Geodetic{Lat: 22.0, Lon: -70.0},
		eyeGeo: nt3dgeo.Geodetic{Lat: 76.0, Lon: 20.0, Height: 4_600_000},
		tgtGeo: nt3dgeo.Geodetic{Lat: 89.0, Lon: 0.0, Height: 0},
		near:   300_000,
		far:    18_000_000,
	},
}

func buildReferenceFrame(t *testing.T, tc referenceCase) (*nt3d.Scene, *Globe, nt3d.Camera, nt3d.Frame) {
	t.Helper()
	fix := getReferenceFixture()
	enu := nt3dgeo.ENU{Origin: tc.focus}
	sc := nt3d.NewScene()
	sc.SetLook(nt3d.Look{Background: color.RGBA{R: 5, G: 7, B: 12, A: 255}})

	g, err := New(sc, Options{
		Frame:              enu,
		Overview:           fix.overview,
		LightsOverview:     fix.lightsOverview,
		Source:             fix.source(),
		MaxZoom:            4,
		Sun:                tc.sun,
		MaxDecodesPerFrame: 64,
	})
	if err != nil {
		t.Fatalf("%s: New: %v", tc.name, err)
	}

	cam := cameraLookingAt(enu.Point(tc.eyeGeo), enu.Point(tc.tgtGeo), tc.near, tc.far)
	for range 6 {
		if err := g.Update(cam, referenceWidth, referenceHeight); err != nil {
			t.Fatalf("%s: Update: %v", tc.name, err)
		}
		if g.Stats().PendingRequests == 0 {
			break
		}
	}
	frame, err := sc.Frame(cam, referenceWidth, referenceHeight)
	if err != nil {
		t.Fatalf("%s: Scene.Frame: %v", tc.name, err)
	}
	return sc, g, cam, frame
}

func compareImages(a, b image.Image, maxLevelDiff int) (int, *image.RGBA) {
	r := a.Bounds()
	where := image.NewRGBA(r)
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := color.RGBAModel.Convert(a.At(x, y)).(color.RGBA)
			q := color.RGBAModel.Convert(b.At(x, y)).(color.RGBA)
			worst := max(
				absDiff(p.R, q.R),
				max(absDiff(p.G, q.G), absDiff(p.B, q.B)),
			)
			where.SetRGBA(x, y, color.RGBA{R: p.R / 4, G: p.G / 4, B: p.B / 4, A: 255})
			if worst > maxLevelDiff {
				n++
				where.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 255, A: 255})
			}
		}
	}
	return n, where
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func checkAgainstReferencePNG(t *testing.T, dir, name string, got image.Image, allowedShare float64) {
	t.Helper()
	path := filepath.Join("testdata", dir, name+".png")
	if *updateReference {
		savePNG(t, path, got)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("no reference picture %s (record with -update-reference): %v", path, err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s: got bounds %v, want %v", name, got.Bounds(), want.Bounds())
	}
	n, where := compareImages(want, got, referenceLevels)
	total := got.Bounds().Dx() * got.Bounds().Dy()
	if float64(n) <= allowedShare*float64(total) {
		return
	}
	out := filepath.Join(os.TempDir(), "nt3d-globe-"+dir)
	savePNG(t, filepath.Join(out, name+".png"), got)
	savePNG(t, filepath.Join(out, name+".changed.png"), where)
	t.Errorf("%s: %d of %d pixels changed (%.2f%% > %.2f%%); see %s",
		name, n, total, 100*float64(n)/float64(total), 100*allowedShare,
		fmt.Sprintf("%s/%s.png and .changed.png", out, name))
}

// Each globe reference view draws deterministically on repeated runs.
func TestGlobeDrawsTheSamePictureTwice(t *testing.T) {
	for _, tc := range globeReferenceCases {
		t.Run(tc.name, func(t *testing.T) {
			_, g1, _, f1 := buildReferenceFrame(t, tc)
			defer g1.Close()
			_, g2, _, f2 := buildReferenceFrame(t, tc)
			defer g2.Close()

			a := renderSoftwareImage(t, f1)
			b := renderSoftwareImage(t, f2)
			if n, _ := compareImages(a, b, 0); n > 0 {
				t.Fatalf("%s: %d pixels differ between two identical software renders", tc.name, n)
			}
		})
	}
}

// The globe matches its recorded reference pictures from orbit, at the dusk
// line, across the date line, and over the North Pole.
func TestGlobeMatchesReference(t *testing.T) {
	for _, tc := range globeReferenceCases {
		t.Run(tc.name, func(t *testing.T) {
			_, g, _, frame := buildReferenceFrame(t, tc)
			defer g.Close()
			got := renderSoftwareImage(t, frame)
			checkAgainstReferencePNG(t, "reference", tc.name, got, referenceShare)
		})
	}
}
