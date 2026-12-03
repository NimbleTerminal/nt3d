// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	cityDistricts        = 20
	cityNodesPerDistrict = 204
	cityTotalNodes       = cityDistricts*cityNodesPerDistrict + 1 // 4,081 geometry nodes
	cityNX               = 32
	cityNY               = 32
	cityTrisPerNode      = (cityNX - 1) * (cityNY - 1) * 2 // 1,922 triangles per node
)

// setCity replaces the scene with a 4,081-node streaming city workload:
//   - 20 district groups of 204 normal-mapped + textured nodes each, plus 1 central plaza
//   - ~8% of nodes inside the flight camera's view (~150 textured + normal-mapped batches)
//   - half of the surrounding districts hidden via SetVisible(false), half off-screen
//   - one hidden district held in view to un-hide mid-flight (measuring first-shown cost)
//   - a 2048×1024 panorama sky with EnvironmentBackgroundOnly: true
func (w *world) setCity() error {
	began := time.Now()
	if err := w.clear(); err != nil {
		return err
	}

	const texSide = 128
	const nTexPairs = 160
	baseTexs := make([]*nt3d.Texture, nTexPairs)
	normTexs := make([]*nt3d.Texture, nTexPairs)
	baseImg := image.NewNRGBA(image.Rect(0, 0, texSide, texSide))
	normImg := image.NewNRGBA(image.Rect(0, 0, texSide, texSide))
	for ti := range nTexPairs {
		rBase := uint8(60 + (ti*37)%160)
		gBase := uint8(70 + (ti*53)%150)
		bBase := uint8(80 + (ti*71)%140)
		for y := 0; y < texSide; y++ {
			row := y * baseImg.Stride
			for x := 0; x < texSide; x++ {
				off := row + x*4
				checker := uint8(((x>>3)+(y>>3)+ti)&1) * 28
				baseImg.Pix[off+0] = rBase + checker
				baseImg.Pix[off+1] = gBase + checker
				baseImg.Pix[off+2] = bBase + checker
				baseImg.Pix[off+3] = 255

				normImg.Pix[off+0] = uint8(128 + int((x*7+ti*13)&31) - 16)
				normImg.Pix[off+1] = uint8(128 + int((y*7+ti*19)&31) - 16)
				normImg.Pix[off+2] = 245
				normImg.Pix[off+3] = 255
			}
		}
		var err error
		if baseTexs[ti], err = nt3d.NewTexture(baseImg); err != nil {
			return err
		}
		if normTexs[ti], err = nt3d.NewNormalMap(normImg); err != nil {
			return err
		}
	}

	const templatesCount = 8
	templates := make([]nt3d.Geometry, templatesCount)
	for k := range templatesCount {
		amp := float32(0.15 + 0.05*float64(k))
		g, err := nt3d.BuildHeightfield(nt3d.Heightfield{
			NX: cityNX, NY: cityNY,
			MinX: -4.2, MaxX: 4.2,
			MinY: -4.2, MaxY: 4.2,
			Sampler: func(x, y float32) float32 {
				return amp * float32(math.Sin(float64(x)*0.8+float64(k))*math.Cos(float64(y)*0.8))
			},
			Material: &nt3d.Material{
				Texture: baseTexs[k%len(baseTexs)],
				Repeat:  true,
				Normal:  nt3d.NormalStyle{Map: normTexs[k%len(normTexs)], Repeat: true, Strength: 0.8},
			},
		})
		if err != nil {
			return err
		}
		if g, err = nt3d.GenerateTangents(g); err != nil {
			return err
		}
		templates[k] = g
	}

	const sharedCount = 96
	sharedPool := make([]*nt3d.SharedGeometry, sharedCount)
	for i := range sharedCount {
		tpl := templates[i%templatesCount]
		mat := *tpl.Material
		mat.Texture = baseTexs[i%len(baseTexs)]
		mat.Normal.Map = normTexs[i%len(normTexs)]
		tpl.Material = &mat
		sg, err := nt3d.NewSharedGeometry(tpl)
		if err != nil {
			return err
		}
		sharedPool[i] = sg
	}

	const envW, envH = 2048, 1024
	envImg := image.NewNRGBA(image.Rect(0, 0, envW, envH))
	for y := 0; y < envH; y++ {
		t := float64(y) / float64(envH-1)
		r := uint8(40 + 140*t)
		g := uint8(80 + 120*t)
		b := uint8(170 + 60*t)
		row := y * envImg.Stride
		for x := 0; x < envW; x++ {
			off := row + x*4
			envImg.Pix[off+0] = r
			envImg.Pix[off+1] = g
			envImg.Pix[off+2] = b
			envImg.Pix[off+3] = 255
		}
	}
	env, err := nt3d.NewEnvironment(envImg)
	if err != nil {
		return err
	}

	root, err := w.scene.Add(nt3d.Root, "city")
	if err != nil {
		return err
	}
	w.scene.SetLook(nt3d.Look{
		Background:                color.RGBA{R: 16, G: 18, B: 24, A: 255},
		Environment:               env,
		EnvironmentBackgroundOnly: true,
		Lighting: nt3d.Lighting{
			Ambient: nt3d.Ambient{Sky: color.RGBA{R: 120, G: 135, B: 160, A: 255}, Ground: color.RGBA{R: 55, G: 58, B: 65, A: 255}},
			Lights: []nt3d.Light{{
				Kind:      nt3d.DirectionalLight,
				Direction: nt3dmath.Vec3{X: -0.5, Y: -0.4, Z: 0.76},
				Color:     color.RGBA{R: 255, G: 246, B: 230, A: 255},
				Intensity: 1.0,
			}},
		},
	})

	districts := make([]nt3d.NodeID, cityDistricts)
	nodeIdx := 0
	for d := range cityDistricts {
		dID, err := w.scene.Add(root, fmt.Sprintf("district-%02d", d))
		if err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		districts[d] = dID
		var baseX, baseY float32
		switch d {
		case 0:
			baseX, baseY = -68, 45
		case 1:
			baseX, baseY = 58, 62
		case 2:
			// Held hidden in view so mid-flight SetVisible(true) measures first-shown cost.
			baseX, baseY = -28, 62
		default:
			ang := float64(d-3) * (2 * math.Pi / 17.0)
			baseX = float32(math.Cos(ang)*520.0) - 80
			baseY = -180.0 - float32(math.Abs(math.Sin(ang))*480.0)
		}
		if err := w.scene.SetTransform(dID, nt3dmath.Translation(nt3dmath.Vec3{X: baseX, Y: baseY, Z: 0})); err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		// Hide preload district 2 and half of surrounding districts (districts 10..19).
		if d == 2 || d >= 10 {
			if err := w.scene.SetVisible(dID, false); err != nil {
				_ = w.scene.Remove(root)
				return err
			}
		}

		for j := range cityNodesPerDistrict {
			col, row := j%17, j/17
			lx := float32(col-8) * 9.5
			ly := float32(row) * 9.5
			id, err := w.scene.Add(dID, fmt.Sprintf("bldg-%02d-%03d", d, j))
			if err != nil {
				_ = w.scene.Remove(root)
				return err
			}
			if err := w.scene.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: lx, Y: ly, Z: 0})); err != nil {
				_ = w.scene.Remove(root)
				return err
			}
			if nodeIdx%9 < 4 {
				tpl := templates[nodeIdx%templatesCount]
				mat := *tpl.Material
				mat.Texture = baseTexs[nodeIdx%len(baseTexs)]
				mat.Normal.Map = normTexs[(nodeIdx*3)%len(normTexs)]
				tpl.Material = &mat
				if err := w.scene.SetNodeGeometry(id, tpl); err != nil {
					_ = w.scene.Remove(root)
					return err
				}
			} else {
				sg := sharedPool[nodeIdx%len(sharedPool)]
				if err := w.scene.SetNodeShared(id, sg); err != nil {
					_ = w.scene.Remove(root)
					return err
				}
				if err := w.scene.SetNodeTexture(id, baseTexs[nodeIdx%len(baseTexs)]); err != nil {
					_ = w.scene.Remove(root)
					return err
				}
			}
			nodeIdx++
		}
	}

	plazaID, err := w.scene.Add(root, "plaza-ground")
	if err != nil {
		_ = w.scene.Remove(root)
		return err
	}
	if err := w.scene.SetNodeGeometry(plazaID, templates[0]); err != nil {
		_ = w.scene.Remove(root)
		return err
	}

	// Orbit around the downtown core (districts 0 & 1) rather than the 500-unit outer ring.
	flight, err := newFlight(nt3dmath.AABB{
		Min: nt3dmath.Vec3{X: -75, Y: 35, Z: -2},
		Max: nt3dmath.Vec3{X: 35, Y: 115, Z: 12},
	})
	if err != nil {
		_ = w.scene.Remove(root)
		return err
	}

	w.node = root
	w.held = true
	w.cityMode = true
	w.cityPreload = districts[2]
	w.batches = cityTotalNodes
	w.triangles = cityTotalNodes * cityTrisPerNode
	w.loaded = 0
	w.flight = flight
	w.name = fmt.Sprintf("city %d nodes", cityTotalNodes)
	w.madeMs = float64(time.Since(began).Microseconds()) / 1000
	return nil
}
