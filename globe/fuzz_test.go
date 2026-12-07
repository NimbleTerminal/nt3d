// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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
