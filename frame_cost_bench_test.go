// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type cityMeasureScene struct {
	scene       *Scene
	camera      Camera
	districts   []NodeID // 20 parent groups (~204 nodes each)
	preloadDist NodeID   // One hidden district (~204 nodes) held ready to unhide mid-flight
	env         *Environment
}

// buildCityMeasureScene constructs a deterministic 4,081-node city scene:
//   - 20 district parent groups (~204 building/block nodes each) + 1 plaza node = 4,081 geometry nodes
//   - ~248 nodes (~476k triangles across ~152 textured + normal-mapped batches) inside camera view
//   - ~380 distinct 256×256 base + normal textures (~130 MB with mip chains)
//   - ~1,800 distinct unshared SetNodeGeometry nodes + ~2,281 SharedGeometry instances
//   - 2048×1024 Environment with EnvironmentBackgroundOnly: true
func buildCityMeasureScene(tb testing.TB, fullTextures bool) *cityMeasureScene {
	tb.Helper()

	texSide := 128
	nTexPairs := 160
	if fullTextures {
		texSide = 256
		nTexPairs = 380
	}

	baseTexs := make([]*Texture, nTexPairs)
	normTexs := make([]*Texture, nTexPairs)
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

				nx := uint8(128 + int((x*7+ti*13)&31) - 16)
				ny := uint8(128 + int((y*7+ti*19)&31) - 16)
				normImg.Pix[off+0] = nx
				normImg.Pix[off+1] = ny
				normImg.Pix[off+2] = 245
				normImg.Pix[off+3] = 255
			}
		}
		var err error
		baseTexs[ti], err = NewTexture(baseImg)
		if err != nil {
			tb.Fatal(err)
		}
		normTexs[ti], err = NewNormalMap(normImg)
		if err != nil {
			tb.Fatal(err)
		}
	}

	// Build 8 template meshes (~1,922 triangles = 32×32 grid each) with precomputed
	// tangents so constructing 4,081 nodes in tests takes ~200 ms.
	const templatesCount = 8
	templates := make([]Geometry, templatesCount)
	for k := range templatesCount {
		amp := float32(0.15 + 0.05*float64(k))
		g, err := BuildHeightfield(Heightfield{
			NX: 32, NY: 32,
			MinX: -4.2, MaxX: 4.2,
			MinY: -4.2, MaxY: 4.2,
			Sampler: func(x, y float32) float32 {
				return amp * float32(math.Sin(float64(x)*0.8+float64(k))*math.Cos(float64(y)*0.8))
			},
			Material: &Material{
				Texture: baseTexs[k%len(baseTexs)],
				Repeat:  true,
				Normal:  NormalStyle{Map: normTexs[k%len(normTexs)], Repeat: true, Strength: 0.8},
			},
		})
		if err != nil {
			tb.Fatal(err)
		}
		g, err = GenerateTangents(g)
		if err != nil {
			tb.Fatal(err)
		}
		templates[k] = g
	}

	const sharedCount = 96
	sharedPool := make([]*SharedGeometry, sharedCount)
	for i := range sharedCount {
		tpl := templates[i%templatesCount]
		mat := *tpl.Material
		mat.Texture = baseTexs[i%len(baseTexs)]
		mat.Normal.Map = normTexs[i%len(normTexs)]
		tpl.Material = &mat
		sg, err := NewSharedGeometry(tpl)
		if err != nil {
			tb.Fatal(err)
		}
		sharedPool[i] = sg
	}

	// 2048×1024 panorama environment set to EnvironmentBackgroundOnly: true.
	envW, envH := 2048, 1024
	if !fullTextures {
		envW, envH = 512, 256
	}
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
	env, err := NewEnvironment(envImg)
	if err != nil {
		tb.Fatal(err)
	}

	s := NewScene()
	s.SetLook(Look{
		Background:                color.RGBA{R: 18, G: 22, B: 30, A: 255},
		Environment:               env,
		EnvironmentBackgroundOnly: true,
		Lighting: Lighting{
			Ambient: Ambient{Sky: color.RGBA{R: 120, G: 135, B: 160, A: 255}, Ground: color.RGBA{R: 55, G: 58, B: 65, A: 255}},
			Lights: []Light{{
				Kind:      DirectionalLight,
				Direction: nt3dmath.Vec3{X: -0.5, Y: -0.4, Z: 0.76},
				Color:     color.RGBA{R: 255, G: 246, B: 230, A: 255},
				Intensity: 1.0,
			}},
		},
	})

	// Place 20 districts: districts 0 and 1 sit in front of the camera (~248 nodes
	// in frustum); districts 2..19 surround the city outside the camera frustum.
	const numDistricts = 20
	const nodesPerDistrict = 204 // 20 * 204 = 4,080 + 1 plaza = 4,081 geometry nodes
	districts := make([]NodeID, numDistricts)
	nodeIdx := 0
	for d := range numDistricts {
		dID, err := s.Add(Root, fmt.Sprintf("district-%02d", d))
		if err != nil {
			tb.Fatal(err)
		}
		districts[d] = dID

		var baseX, baseY float32
		switch d {
		case 0:
			baseX, baseY = -68, 45
		case 1:
			baseX, baseY = 58, 62
		default:
			// Ring of off-screen districts behind and around the camera:
			ang := float64(d-2) * (2 * math.Pi / 18.0)
			// Keep angles out of the forward (+Y) cone:
			baseX = float32(math.Cos(ang)*520.0) - 80
			baseY = -180.0 - float32(math.Abs(math.Sin(ang))*480.0)
		}
		if err := s.SetTransform(dID, nt3dmath.Translation(nt3dmath.Vec3{X: baseX, Y: baseY, Z: 0})); err != nil {
			tb.Fatal(err)
		}

		for j := range nodesPerDistrict {
			col := j % 17
			row := j / 17
			lx := float32(col-8) * 9.5
			ly := float32(row) * 9.5
			id, err := s.Add(dID, fmt.Sprintf("bldg-%02d-%03d", d, j))
			if err != nil {
				tb.Fatal(err)
			}
			if err := s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: lx, Y: ly, Z: 0})); err != nil {
				tb.Fatal(err)
			}
			// Mix ~44% distinct SetNodeGeometry nodes (~1,800 across scene) and
			// ~56% SharedGeometry nodes so total batches in view ≈ 150.
			if nodeIdx%9 < 4 {
				tpl := templates[nodeIdx%templatesCount]
				mat := *tpl.Material
				mat.Texture = baseTexs[nodeIdx%len(baseTexs)]
				mat.Normal.Map = normTexs[(nodeIdx*3)%len(normTexs)]
				tpl.Material = &mat
				if err := s.SetNodeGeometry(id, tpl); err != nil {
					tb.Fatal(err)
				}
			} else {
				sg := sharedPool[nodeIdx%len(sharedPool)]
				if err := s.SetNodeShared(id, sg); err != nil {
					tb.Fatal(err)
				}
				if err := s.SetNodeTexture(id, baseTexs[nodeIdx%len(baseTexs)]); err != nil {
					tb.Fatal(err)
				}
			}
			nodeIdx++
		}
	}

	// 4,081st geometry node: central plaza slab in view.
	plazaMesh := templates[0]
	if _, err := s.SetGeometry("plaza-ground", plazaMesh); err != nil {
		tb.Fatal(err)
	}

	cam := DefaultCamera().LookAt(
		nt3dmath.Vec3{X: -25, Y: -18, Z: 38},
		nt3dmath.Vec3{X: -25, Y: 95, Z: 0},
	)
	cam.Projection = Perspective
	cam.FOV = 52
	cam.Near = 0.5
	cam.Far = 260

	return &cityMeasureScene{
		scene:       s,
		camera:      cam,
		districts:   districts,
		preloadDist: districts[2],
		env:         env,
	}
}

func (cm *cityMeasureScene) districtsTransformInView() nt3dmath.Mat4 {
	return nt3dmath.Translation(nt3dmath.Vec3{X: -28, Y: 62, Z: 0})
}

func TestCityMeasureSceneShape(t *testing.T) {
	cm := buildCityMeasureScene(t, false)
	f, err := cm.scene.Frame(cm.camera, 1280, 720)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}
	if len(f.Draws) != 4081 {
		t.Fatalf("Draws = %d, want 4081", len(f.Draws))
	}
	drawn := f.drawn(1)
	visCount := 0
	triCount := 0
	for i, ok := range drawn {
		if ok {
			visCount++
			triCount += len(f.Draws[i].Geometry.Indices) / 3
		}
	}
	t.Logf("City measure scene: total=%d, drawn=%d, drawnTriangles=%d", len(f.Draws), visCount, triCount)
	if visCount < 180 || visCount > 340 {
		t.Fatalf("drawn count = %d, want ~250 (180..340)", visCount)
	}
}

func BenchmarkCitySceneFrameBaseline(b *testing.B) {
	cm := buildCityMeasureScene(b, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f, err := cm.scene.Frame(cm.camera, 1280, 720)
		if err != nil {
			b.Fatal(err)
		}
		if len(f.Draws) == 0 {
			b.Fatal("empty draws")
		}
	}
}

func BenchmarkCitySceneFrameIntoPruned(b *testing.B) {
	cm := buildCityMeasureScene(b, false)
	var dst []Draw
	f0, err := cm.scene.FrameInto(dst, cm.camera, 1280, 720, FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f, err := cm.scene.FrameInto(dst[:0], cm.camera, 1280, 720, FrameOptions{SkipHidden: true, SkipCulled: true})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
	}
}

func BenchmarkCitySceneFrameInto90PctHidden(b *testing.B) {
	cm := buildCityMeasureScene(b, false)
	for i := 2; i < len(cm.districts); i++ {
		if err := cm.scene.SetVisible(cm.districts[i], false); err != nil {
			b.Fatal(err)
		}
	}
	var dst []Draw
	f0, err := cm.scene.FrameInto(dst, cm.camera, 1280, 720, FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		b.Fatal(err)
	}
	dst = f0.Draws
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f, err := cm.scene.FrameInto(dst[:0], cm.camera, 1280, 720, FrameOptions{SkipHidden: true, SkipCulled: true})
		if err != nil {
			b.Fatal(err)
		}
		dst = f.Draws
	}
}

func BenchmarkCitySceneFrame90PctHiddenBaseline(b *testing.B) {
	cm := buildCityMeasureScene(b, false)
	for i := 2; i < len(cm.districts); i++ {
		if err := cm.scene.SetVisible(cm.districts[i], false); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f, err := cm.scene.Frame(cm.camera, 1280, 720)
		if err != nil {
			b.Fatal(err)
		}
		if len(f.Draws) == 0 {
			b.Fatal("empty draws")
		}
	}
}

// build250kTriangleTile builds an indexed normal-mapped mesh of 250,624
// triangles (355×355 grid, with UV seam splits every 16 columns so both smooth
// shared corners and UV-split corners are exercised) with Tangents left empty.
// Four tiles total 1,002,496 triangles while staying within MaxMeshTriangles/2
// per single Geometry.
func build250kTriangleTile(tb testing.TB) Geometry {
	tb.Helper()
	const nx, ny = 355, 355
	// Duplicate every 16th column as a UV seam so cornerTangents exercises both
	// shared corners and split UV seams (~530k vertices, 999,698 triangles).
	seamCols := (nx - 2) / 16
	strideX := nx + seamCols
	totalVerts := strideX * ny
	verts := make([]Vertex, totalVerts)
	uvs := make([]UV, totalVerts)

	colLeft := make([]int, nx)
	colRight := make([]int, nx)
	vx := 0
	for x := 0; x < nx; x++ {
		colLeft[x] = vx
		if x > 0 && x < nx-1 && x%16 == 0 {
			vx++
		}
		colRight[x] = vx
		vx++
	}

	for y := 0; y < ny; y++ {
		fy := -50 + 100*float32(y)/float32(ny-1)
		vCoord := float32(y) / 16.0
		for x := 0; x < nx; x++ {
			fx := -50 + 100*float32(x)/float32(nx-1)
			fz := float32(math.Sin(float64(fx)*0.2) * math.Cos(float64(fy)*0.2))
			dx := float32(0.2 * math.Cos(float64(fx)*0.2) * math.Cos(float64(fy)*0.2))
			dy := float32(-0.2 * math.Sin(float64(fx)*0.2) * math.Sin(float64(fy)*0.2))
			n := (nt3dmath.Vec3{X: -dx, Y: -dy, Z: 1}).Normalize()
			pos := nt3dmath.Vec3{X: fx, Y: fy, Z: fz}

			idxL := y*strideX + colLeft[x]
			verts[idxL] = Vertex{Position: pos, Normal: n, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}}
			uvs[idxL] = UV{U: float32(x%16) / 16.0, V: vCoord}
			if colLeft[x] != colRight[x] {
				// Left side of seam closes previous panel at U=1; right side starts next at U=0.
				uvs[idxL] = UV{U: 1.0, V: vCoord}
				idxR := y*strideX + colRight[x]
				verts[idxR] = Vertex{Position: pos, Normal: n, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}}
				uvs[idxR] = UV{U: 0.0, V: vCoord}
			}
		}
	}

	indices := make([]uint32, 0, (nx-1)*(ny-1)*6)
	for y := 0; y < ny-1; y++ {
		row0 := y * strideX
		row1 := (y + 1) * strideX
		for x := 0; x < nx-1; x++ {
			i00 := uint32(row0 + colRight[x])
			i10 := uint32(row0 + colLeft[x+1])
			i01 := uint32(row1 + colRight[x])
			i11 := uint32(row1 + colLeft[x+1])
			indices = append(indices, i00, i10, i11, i00, i11, i01)
		}
	}

	return Geometry{
		Vertices: verts,
		UV:       uvs,
		Indices:  indices,
		Bounds: nt3dmath.AABB{
			Min: nt3dmath.Vec3{X: -50, Y: -50, Z: -1},
			Max: nt3dmath.Vec3{X: 50, Y: 50, Z: 1},
		},
	}
}

func BenchmarkGenerateTangents1MTriangles(b *testing.B) {
	tile := build250kTriangleTile(b)
	runtime.GC()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for range 4 {
			out, err := GenerateTangents(tile)
			if err != nil || len(out.Tangents) != len(tile.Vertices) {
				b.Fatalf("GenerateTangents: err=%v len=%d", err, len(out.Tangents))
			}
		}
	}
}
