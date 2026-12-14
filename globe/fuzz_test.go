// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Untrusted raster tile payloads never panic decodeTileImage or Globe.Update.
func FuzzDecodeTile(f *testing.F) {
	tiny := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	tiny.SetNRGBA(0, 0, color.NRGBA{R: 30, G: 90, B: 160, A: 255})
	tiny.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 210, B: 110, A: 128})

	var pngBuf, jpgBuf bytes.Buffer
	_ = png.Encode(&pngBuf, tiny)
	_ = jpeg.Encode(&jpgBuf, tiny, &jpeg.Options{Quality: 75})

	// Minimal 1x1 lossless VP8L WebP seed (< 64 bytes).
	webp1x1 := []byte{
		'R', 'I', 'F', 'F', 0x1a, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P',
		'V', 'P', '8', 'L', 0x0d, 0x00, 0x00, 0x00,
		0x2f, 0x00, 0x00, 0x00, 0x10, 0x07, 0x10, 0x11, 0x11, 0x88, 0x88, 0xfe, 0x07, 0x00,
	}

	f.Add([]byte(nil))
	f.Add(pngBuf.Bytes())
	f.Add(jpgBuf.Bytes())
	f.Add(webp1x1)
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x7f\xff\xff\xff\x7f\xff\xff\xff"))

	ov := solidImage(8, 4, color.NRGBA{R: 20, G: 40, B: 80, A: 255})
	enu := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 0, Lon: 0}}
	cam := lookDownCamera(nt3dmath.Vec3d{Z: 8_000_000}, 500_000, 25_000_000)

	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := decodeTileImage(data)
		if err == nil {
			b := img.Bounds()
			if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxTileSide || b.Dy() > maxTileSide {
				t.Fatalf("decoded out-of-bounds tile %v", b)
			}
		}

		sc := nt3d.NewScene()
		g, err := New(sc, Options{
			Frame:    enu,
			Overview: ov,
			Source: SourceFunc(func(_ context.Context, _ Layer, _, _, _ int) ([]byte, error) {
				return data, nil
			}),
			MaxZoom:            3,
			MaxDecodesPerFrame: 1,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer g.Close()
		if err := g.Update(cam, 64, 48); err != nil {
			t.Fatalf("Update: %v", err)
		}
	})
}

type globeFuzzReader struct{ data []byte }

func (r *globeFuzzReader) u8() uint8 {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

var globeFloats = [...]float64{0, 1, -1, 10, 500, 15_000, 120_000, 1_000_000, 8_000_000, 25_000_000, -100_000, 45, 89.9, 180, -180, math.Inf(1), math.NaN()}

func (r *globeFuzzReader) f64() float64 {
	b := r.u8()
	if b < 210 {
		return globeFloats[int(b)%len(globeFloats)]
	}
	var raw [8]byte
	for i := range raw {
		raw[i] = r.u8()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(raw[:]))
}

// FuzzUpdate drives Globe.Update across arbitrary ENU origins, camera poses,
// tight MaxTileBytes budgets, AtmosphereOptions, and sparse/failing tile
// sources, asserting accepted updates keep Scene.StillFrame valid.
func FuzzUpdate(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add([]byte{8, 9, 0, 1, 2, 3, 4, 5, 255, 128, 64, 32})

	ov := solidImage(8, 4, color.NRGBA{R: 25, G: 55, B: 110, A: 255})
	lightsOv := solidImage(8, 4, color.NRGBA{R: 255, G: 200, B: 100, A: 180})
	var tilePNG bytes.Buffer
	_ = png.Encode(&tilePNG, solidImage(4, 4, color.NRGBA{R: 60, G: 130, B: 80, A: 255}))
	validPNG := tilePNG.Bytes()

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			return
		}
		r := &globeFuzzReader{data}

		lat := math.Max(-90, math.Min(90, r.f64()))
		lon := math.Max(-180, math.Min(180, r.f64()))
		if math.IsNaN(lat) || math.IsInf(lat, 0) {
			lat = 0
		}
		if math.IsNaN(lon) || math.IsInf(lon, 0) {
			lon = 0
		}

		sc := nt3d.NewScene()
		mode := r.u8()
		opts := Options{
			Frame:               nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: lat, Lon: lon}},
			Overview:            ov,
			MaxZoom:             int(r.u8()%4) + 1,
			MaxDecodesPerFrame:  int(r.u8()%4) + 1,
			MaxTileBytes:        int64(r.u8()) * 1024,
			MaxScreenSpaceError: r.f64(),
			EdgeFeather:         r.f64(),
			Atmosphere: AtmosphereOptions{
				Off:       r.u8()&1 == 1,
				Height:    r.f64(),
				FadeStart: r.f64(),
				FadeEnd:   r.f64(),
			},
			Source: SourceFunc(func(_ context.Context, _ Layer, z, x, y int) ([]byte, error) {
				switch (int(mode) + z + x + y) % 4 {
				case 0:
					return validPNG, nil
				case 1:
					return nil, ErrNoTile
				case 2:
					return []byte("corrupt"), nil
				default:
					return nil, errors.New("transient error")
				}
			}),
		}
		if r.u8()&1 == 1 {
			opts.LightsOverview = lightsOv
		}
		g, err := New(sc, opts)
		if err != nil {
			return
		}
		defer g.Close()

		steps := int(r.u8()%3) + 1
		for range steps {
			cam := nt3d.DefaultCamera()
			if r.u8()&1 == 0 {
				cam = lookDownCamera(nt3dmath.Vec3d{X: r.f64(), Y: r.f64(), Z: r.f64()}, 1_000, 30_000_000)
			} else {
				cam.Origin = [3]float64{r.f64(), r.f64(), r.f64()}
				cam.Elevation = r.f64()
				cam.Azimuth = r.f64()
				cam.Distance = r.f64()
				if r.u8()&1 == 1 {
					cam.Projection = nt3d.Perspective
				}
			}
			w := int(int8(r.u8()))
			h := int(int8(r.u8()))
			if err := g.Update(cam, w, h); err == nil && cam.Validate() == nil && w >= 1 && h >= 1 {
				if frame, err := sc.StillFrame(cam, min(w, 64), min(h, 64)); err != nil {
					t.Fatalf("Scene.StillFrame failed after accepted Globe.Update: %v", err)
				} else {
					for i := range frame.Draws {
						if err := frame.Draws[i].Geometry.Validate(); err != nil {
							t.Fatalf("Globe draw %d (%s) invalid: %v", i, frame.Draws[i].Name, err)
						}
					}
				}
			}
		}
	})
}
