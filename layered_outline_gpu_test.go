// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Layered outlines and layer-change seam creases draw on the GPU in parity
// with both separate GPU meshes and the software renderer across opaque pixel
// and world units, cutouts, sorted and OIT transparency, zero Geometry.Outline.Width
// with per-layer overrides, and shader hooks.
func TestGPULayeredOutlinesMatchSeparateAndSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	const w, h = 180, 140
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}

	for _, tc := range []struct {
		name      string
		units     PointUnits
		alpha     AlphaMode
		oit       bool
		maxSepAvg float64
		maxSWAvg  float64
	}{
		// Separate GPU meshes draw both layers' boundary crease quads along a
		// shared perspective seam; where their widths differ, float32 triangle
		// depth interpolation differs by 1 ULP on a few seam pixels, whereas the
		// merged GPU mesh draws a single seam stroke without Z-fighting.
		{name: "pixel_units_opaque", units: PixelUnits, alpha: AlphaOpaque, maxSepAvg: 0.25, maxSWAvg: 3.5},
		{name: "world_units_opaque", units: WorldUnits, alpha: AlphaOpaque, maxSepAvg: 0.35, maxSWAvg: 3.5},
		{name: "pixel_units_cutout", units: PixelUnits, alpha: AlphaCutout, maxSepAvg: 0.4, maxSWAvg: 4.5},
		{name: "transparent_sorted", units: PixelUnits, alpha: AlphaTransparent, oit: false, maxSepAvg: 3.5, maxSWAvg: 4.5},
		{name: "transparent_oit", units: PixelUnits, alpha: AlphaTransparent, oit: true, maxSepAvg: 1.5, maxSWAvg: 4.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := buildLayeredOutlineBuildingFixture(t, tc.units, tc.alpha)
			fSep, err := fx.separateScene.StillFrame(fx.camera, w, h)
			check(t, err)
			fLay, err := fx.layeredScene.StillFrame(fx.camera, w, h)
			check(t, err)
			fSep.OIT = tc.oit
			fLay.OIT = tc.oit

			check(t, session.Render(fSep, target))
			gpuSep := readHostTarget(t, dev, texTarget, w, h, format, fSep.Linear)
			check(t, session.Render(fLay, target))
			gpuLay := readHostTarget(t, dev, texTarget, w, h, format, fLay.Linear)
			swLay := softwareRender(fLay)

			if tc.alpha != AlphaTransparent {
				meanSep, _ := meanChannelDiff(gpuLay, gpuSep, w, h)
				if meanSep > tc.maxSepAvg {
					t.Fatalf("GPU merged vs GPU separate mean diff = %.3f, want <= %.3f", meanSep, tc.maxSepAvg)
				}
			}
			meanSW, _ := meanChannelDiff(gpuLay, swLay, w, h)
			if meanSW > tc.maxSWAvg {
				t.Fatalf("GPU merged vs Software merged mean diff = %.3f, want <= %.3f", meanSW, tc.maxSWAvg)
			}
		})
	}

	// Zero Geometry.Outline.Width with per-layer OutlineWidth > 0, NoOutline, and a MaterialShader hook.
	t.Run("zero_base_width_and_shader_hook", func(t *testing.T) {
		ink0 := color.RGBA{210, 40, 55, 255}
		ink1 := color.RGBA{25, 95, 220, 255}
		table, err := NewLayerTable([]LayerStyle{
			{OutlineWidth: 2.5, OutlineColor: ink0},
			{OutlineWidth: 3.5, OutlineColor: ink1},
			{NoOutline: true},
		})
		check(t, err)
		hook, err := NewMaterialShader(
			`fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> { return in.color; }`,
			func(in MaterialColorInput) [4]float32 { return in.Color },
		)
		check(t, err)

		b0, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.7, Y: 0.7, Z: 0.5}, Color: color.RGBA{235, 235, 235, 255}})
		check(t, err)
		b0, err = TransformGeometry(b0, nt3dmath.Translation(nt3dmath.Vec3{X: -0.35}))
		check(t, err)
		b0.Layer = make([]uint16, len(b0.Vertices))

		b1, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.7, Y: 0.7, Z: 0.5}, Color: color.RGBA{225, 230, 240, 255}})
		check(t, err)
		b1, err = TransformGeometry(b1, nt3dmath.Translation(nt3dmath.Vec3{X: 0.35}))
		check(t, err)
		b1.Layer = make([]uint16, len(b1.Vertices))
		for i := range b1.Layer {
			b1.Layer[i] = 1
		}

		b2, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Color: color.RGBA{240, 230, 220, 255}})
		check(t, err)
		b2, err = TransformGeometry(b2, nt3dmath.Translation(nt3dmath.Vec3{Y: 0.85}))
		check(t, err)
		b2.Layer = make([]uint16, len(b2.Vertices))
		for i := range b2.Layer {
			b2.Layer[i] = 2
		}

		mat := &Material{Shading: ShadeUnlit, Layers: table, Shader: hook}
		outline := OutlineStyle{Crease: 35} // Width == 0 on Geometry.Outline
		b0.Material, b1.Material, b2.Material = mat, mat, mat
		b0.Outline, b1.Outline, b2.Outline = outline, outline, outline
		merged, err := MergeGeometry(b0, b1, b2)
		check(t, err)

		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{248, 248, 250, 255}})
		_, err = s.SetGeometry("hooked", merged)
		check(t, err)

		cam := DefaultCamera()
		cam.Projection = Perspective
		cam.Azimuth = -48
		cam.Elevation = 26
		cam.Distance = 3.2
		f, err := s.StillFrame(cam, w, h)
		check(t, err)

		check(t, session.Render(f, target))
		gpuImg := readHostTarget(t, dev, texTarget, w, h, format, f.Linear)
		swImg := softwareRender(f)

		meanSW, _ := meanChannelDiff(gpuImg, swImg, w, h)
		if meanSW > 3.5 {
			t.Fatalf("hooked zero-base-width GPU vs Software mean diff = %.3f, want <= 3.5", meanSW)
		}
	})
}
