// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	"nimbleterminal.dev/nt3d/math"
)

// Patched GaussianClouds keep their base and patch clusters through both
// WebGPU (resolved shared slot and per-cloud slot) and software budgeted LOD.
func TestGPUGaussianCloudPatchedClustersMatchSoftware(t *testing.T) {
	baseA := lodCloud(t, 500, 32)
	cloudA, err := NewGaussianCloud(baseA)
	check(t, err)

	baseB := lodCloud(t, 400, 32)
	cloudB, err := NewGaussianCloud(baseB)
	check(t, err)

	makeStamp := func(col color.NRGBA, cx, cy, cz float32) []Point {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				img.SetNRGBA(x, y, col)
			}
		}
		pts, err := BuildFlatGaussians(FlatGaussians{
			Image:        img,
			Center:       nt3dmath.Vec3{X: cx, Y: cy, Z: cz},
			Normal:       nt3dmath.Vec3{Y: -1},
			Up:           nt3dmath.Vec3{Z: 1},
			Width:        0.55,
			Height:       0.55,
			NormalOffset: 0.03,
			Columns:      8,
			Rows:         8,
		})
		check(t, err)
		return pts
	}

	patchA, err := cloudA.Insert(makeStamp(color.NRGBA{R: 250, G: 50, B: 140, A: 255}, -0.15, -0.45, 0.05))
	check(t, err)
	_, err = cloudB.Insert(makeStamp(color.NRGBA{R: 40, G: 220, B: 250, A: 255}, 0.2, -0.4, -0.05))
	check(t, err)

	s := NewScene()
	s.SetSplatBudget(350) // Thins both patched clouds across base and patch clusters.
	idA, err := s.SetGeometry("cloud-a", cloudA.Geometry())
	check(t, err)
	_, err = s.SetGeometry("cloud-b", cloudB.Geometry())
	check(t, err)
	check(t, s.SetTransform(idA, nt3dmath.Translation(nt3dmath.Vec3{X: -0.1, Z: 0.05})))

	r := &gpuRenderer{}
	defer r.Close()

	cam := DefaultCamera()
	cam.Projection = Perspective

	checkStep := func(label string) {
		t.Helper()
		f, err := s.Frame(cam, 96, 80)
		check(t, err)
		f.Linear = true
		gpu, err := r.Render(f)
		check(t, err)
		sw := softwareRender(f)
		off := 0
		for y := range f.Height {
			for x := range f.Width {
				if !closeRGB(at(gpu, x, y), at(sw, x, y), 4) {
					off++
				}
			}
		}
		if off > 14 {
			t.Fatalf("%s: %d pixels differ between GPU and software", label, off)
		}
	}

	checkStep("with both patches")
	if !cloudA.Remove(patchA) {
		t.Fatal("Remove(patchA) = false")
	}
	check(t, s.SetNodeGeometry(idA, cloudA.Geometry()))
	checkStep("after removing patchA")
}
