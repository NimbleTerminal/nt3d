// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3dglobe

import (
	"context"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	gpuimage "nimbleterminal.dev/ntgpuimage"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func withGPUDevice(t *testing.T, fn func(dev *wgpu.Device) error) {
	t.Helper()
	r, err := gpuimage.New(context.Background(), gpuimage.Options{Width: 1, Height: 1, Label: "nt3dglobe gpu test"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Do(fn); err != nil {
		t.Fatal(err)
	}
}

// Hardware WebGPU rendering of the globe (including Warm pipeline pre-compilation,
// tile pyramid fallback, dusk terminator + night lights, date line, polar caps,
// atmosphere rim, and ground fade-out) matches the software renderer and
// reference pictures.
func TestGPUGlobeMatchesSoftwareAndReference(t *testing.T) {
	withGPUDevice(t, func(dev *wgpu.Device) error {
		sess, err := nt3d.NewGPUSession(dev)
		if err != nil {
			return err
		}
		defer sess.Close()

		for _, tc := range globeReferenceCases {
			t.Run(tc.name, func(t *testing.T) {
				sc, g, cam, _ := buildReferenceFrame(t, tc)
				defer g.Close()

				if err := g.Warm(sess, cam, gputypes.TextureFormatRGBA8Unorm); err != nil {
					t.Fatalf("Warm: %v", err)
				}
				if err := g.Update(cam, referenceWidth, referenceHeight); err != nil {
					t.Fatalf("Update after Warm: %v", err)
				}
				frame, err := sc.Frame(cam, referenceWidth, referenceHeight)
				if err != nil {
					t.Fatalf("Scene.Frame: %v", err)
				}

				gpuImg, err := sess.RenderToImage(frame)
				if err != nil {
					t.Fatalf("RenderToImage: %v", err)
				}
				swImg := renderSoftwareImage(t, frame)

				// Compare GPU vs Software (allowing up to 1.5% edge rasterization /
				// trilinear mip filter rounding differences).
				diffPx, _ := compareImages(swImg, gpuImg, 12)
				total := referenceWidth * referenceHeight
				if float64(diffPx) > 0.015*float64(total) {
					t.Fatalf("%s: GPU vs Software differed on %d/%d pixels (%.2f%%)",
						tc.name, diffPx, total, 100*float64(diffPx)/float64(total))
				}

				// Compare GPU against reference picture.
				checkAgainstReferencePNG(t, "reference", tc.name, gpuImg, 0.015)
			})
		}

		// Also verify mid-fade ground handoff on GPU after Warm (ensuring
		// AlphaTransparent fade draws cleanly with zero errors).
		fix := getReferenceFixture()
		enu := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 24.0, Lon: -12.0}}
		sc := nt3d.NewScene()
		sc.SetLook(nt3d.Look{Background: color.RGBA{R: 15, G: 22, B: 35, A: 255}})
		g, err := New(sc, Options{
			Frame:     enu,
			Overview:  fix.overview,
			FadeStart: 2_500,
			FadeEnd:   800,
		})
		if err != nil {
			return err
		}
		defer g.Close()

		camMid := lookDownCamera(nt3dmath.Vec3d{Z: 1_500}, 100, 250_000)
		if err := g.Warm(sess, camMid, gputypes.TextureFormatRGBA8Unorm); err != nil {
			return err
		}
		if err := g.Update(camMid, 120, 80); err != nil {
			return err
		}
		fMid, err := sc.Frame(camMid, 120, 80)
		if err != nil {
			return err
		}
		gpuMid, err := sess.RenderToImage(fMid)
		if err != nil {
			return err
		}
		swMid := renderSoftwareImage(t, fMid)
		if diffPx, _ := compareImages(swMid, gpuMid, 12); float64(diffPx) > 0.02*float64(120*80) {
			t.Fatalf("mid-fade GPU vs Software differed on %d pixels", diffPx)
		}
		return nil
	})
}
