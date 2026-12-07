// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Bundled 1,024 x 512 whole-Earth equirectangular overviews (180 W at left,
// 90 N at top), so examples/globe runs out of the box with no external files.
// Both images are derived solely from Natural Earth public-domain vector data
// (https://www.naturalearthdata.com, "Made with Natural Earth", which allows
// unrestricted redistribution); see earth/SOURCE.md for provenance and SHA-256
// checksums.
var (
	//go:embed earth/toon-dusk.png
	bundledSurfacePNG []byte
	//go:embed earth/toon-lights.png
	bundledLightsPNG []byte
)

func decodeOverviewImage(name string, raw []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: decode overview config: %w", name, err)
	}
	if cfg.Width < 2 || cfg.Height < 1 || cfg.Width > nt3d.MaxTextureSide || cfg.Height > nt3d.MaxTextureSide {
		return nil, fmt.Errorf("%s: overview size %dx%d outside 2..%d", name, cfg.Width, cfg.Height, nt3d.MaxTextureSide)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: decode overview: %w", name, err)
	}
	return img, nil
}

// buildLocalGroundScene populates the flat local East-North-Up scene around
// (0, 0, 0) onto which the camera lands once the globe fades out below 800 m:
// a ground apron, street boulevards, and a small block of architectural boxes.
func buildLocalGroundScene(scene *nt3d.Scene) (nt3d.NodeID, int, error) {
	root, err := scene.Add(nt3d.Root, "local-ground")
	if err != nil {
		return 0, 0, err
	}
	// Draw local opaque ground scene with standard lighting.
	scene.SetLook(nt3d.Look{
		Background: color.RGBA{R: 0x05, G: 0x07, B: 0x0c, A: 0xff},
		Lighting: nt3d.Lighting{
			Ambient: nt3d.Ambient{
				Sky:    color.RGBA{R: 110, G: 140, B: 185, A: 255},
				Ground: color.RGBA{R: 35, G: 42, B: 52, A: 255},
			},
			Lights: []nt3d.Light{{
				Kind:      nt3d.DirectionalLight,
				Direction: nt3dmath.Vec3{X: -0.48, Y: -0.36, Z: -0.80},
				Color:     color.RGBA{R: 255, G: 242, B: 218, A: 255},
				Intensity: 1.15,
			}},
		},
	})

	var boxes []nt3d.Box
	// Ground apron (1,800 m x 1,800 m slab whose top sits at Z = 0).
	boxes = append(boxes, nt3d.Box{
		Min:   nt3dmath.Vec3{X: -900, Y: -900, Z: -2.0},
		Size:  nt3dmath.Vec3{X: 1800, Y: 1800, Z: 2.0},
		Color: color.RGBA{R: 0x26, G: 0x33, B: 0x3c, A: 0xff},
	})
	// Cross avenues and central plaza slab slightly raised at Z = 0.06 m.
	boxes = append(boxes,
		nt3d.Box{
			Min:   nt3dmath.Vec3{X: -14, Y: -700, Z: 0.0},
			Size:  nt3dmath.Vec3{X: 28, Y: 1400, Z: 0.08},
			Color: color.RGBA{R: 0x19, G: 0x21, B: 0x2a, A: 0xff},
		},
		nt3d.Box{
			Min:   nt3dmath.Vec3{X: -700, Y: -12, Z: 0.0},
			Size:  nt3dmath.Vec3{X: 1400, Y: 24, Z: 0.08},
			Color: color.RGBA{R: 0x19, G: 0x21, B: 0x2a, A: 0xff},
		},
		nt3d.Box{
			Min:   nt3dmath.Vec3{X: -36, Y: -36, Z: 0.0},
			Size:  nt3dmath.Vec3{X: 72, Y: 72, Z: 0.12},
			Color: color.RGBA{R: 0x38, G: 0x4b, B: 0x56, A: 0xff},
		},
	)

	// Stylized city block massing around the central avenue and plaza.
	type blockSpec struct {
		x, y, w, d, h float32
		col           color.RGBA
	}
	paletteA := color.RGBA{R: 0x5c, G: 0x76, B: 0x8d, A: 0xff}
	paletteB := color.RGBA{R: 0x79, G: 0x91, B: 0x9e, A: 0xff}
	paletteC := color.RGBA{R: 0xd4, G: 0xa7, B: 0x6a, A: 0xff}
	paletteD := color.RGBA{R: 0x45, G: 0x5a, B: 0x6b, A: 0xff}

	buildings := []blockSpec{
		{-72, 42, 34, 28, 56, paletteA},
		{38, 44, 30, 32, 74, paletteB},
		{-76, -78, 36, 30, 42, paletteD},
		{42, -74, 32, 28, 62, paletteA},
		{-135, 36, 40, 36, 32, paletteD},
		{95, 40, 38, 34, 46, paletteB},
		{-130, -82, 38, 34, 28, paletteB},
		{98, -80, 36, 36, 38, paletteD},
		{-24, 92, 48, 28, 88, paletteC},
		{-64, 152, 36, 36, 48, paletteA},
		{32, 156, 38, 34, 52, paletteB},
		{-220, 110, 52, 44, 26, paletteD},
		{180, 120, 48, 42, 34, paletteA},
		{-210, -165, 50, 46, 24, paletteD},
		{175, -160, 46, 44, 30, paletteB},
	}
	for _, b := range buildings {
		boxes = append(boxes, nt3d.Box{
			Min:   nt3dmath.Vec3{X: b.x, Y: b.y, Z: 0},
			Size:  nt3dmath.Vec3{X: b.w, Y: b.d, Z: b.h},
			Color: b.col,
		})
	}

	id, err := scene.Add(root, "local-ground/blocks")
	if err != nil {
		return 0, 0, err
	}
	if err := scene.SetNodeGeometry(id, nt3d.Geometry{Boxes: boxes}); err != nil {
		return 0, 0, err
	}
	return root, len(boxes) * 12, nil
}
