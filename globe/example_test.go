// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe_test

import (
	"context"
	"fmt"
	"image"
	"image/color"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dglobe "nimbleterminal.dev/nt3d/globe"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// New attaches a WGS84 globe backed by an equirectangular overview and a tile
// source, fading out near the ground so a local East-North-Up scene can take over.
func ExampleNew() {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
	enu := nt3dgeo.ENU{Origin: focus}

	overview := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			overview.SetNRGBA(x, y, color.NRGBA{R: 18, G: 41, B: 63, A: 255})
		}
	}

	scene := nt3d.NewScene()
	globe, err := nt3dglobe.New(scene, nt3dglobe.Options{
		Frame:     enu,
		Overview:  overview,
		Sun:       nt3dgeo.Geodetic{Lat: 23.4, Lon: -45.0},
		FadeStart: 2_500,
		FadeEnd:   800,
		Source: nt3dglobe.SourceFunc(func(_ context.Context, _ nt3dglobe.Layer, _, _, _ int) ([]byte, error) {
			return nil, nt3dglobe.ErrNoTile
		}),
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer globe.Close()

	orbitCam := nt3d.Camera{
		Projection: nt3d.Perspective,
		FOV:        45,
		Near:       1_000_000,
		Far:        25_000_000,
		Origin:     [3]float64{0, 0, 12_000_000},
		Pose:       nt3dmath.Identity(),
	}
	_ = globe.Update(orbitCam, 640, 480)
	fmt.Printf("orbit drawn: %v, opacity: %.1f\n", globe.Stats().PatchesDrawn > 0, globe.Stats().Opacity)

	streetCam := nt3d.Camera{
		Projection: nt3d.Perspective,
		FOV:        45,
		Near:       0.25,
		Far:        15_000,
		Origin:     [3]float64{0, 0, 2},
		Pose:       nt3dmath.Identity(),
	}
	_ = globe.Update(streetCam, 640, 480)
	fmt.Printf("street drawn: %v, opacity: %.1f\n", globe.Stats().PatchesDrawn > 0, globe.Stats().Opacity)
	// Output:
	// orbit drawn: true, opacity: 1.0
	// street drawn: false, opacity: 0.0
}

// EllipsoidDrop measures how far the curved WGS84 ellipsoid falls below a local
// East-North-Up tangent plane with horizontal distance.
func ExampleEllipsoidDrop() {
	enu := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}}
	fmt.Printf("1 km: %.2f m, 5 km: %.2f m\n",
		nt3dglobe.EllipsoidDrop(enu, 1_000, 0),
		nt3dglobe.EllipsoidDrop(enu, 5_000, 0),
	)
	// Output:
	// 1 km: -0.08 m, 5 km: -1.96 m
}
