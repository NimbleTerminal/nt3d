// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type layeredOutlineFixture struct {
	separateScene *Scene
	layeredScene  *Scene
	camera        Camera
}

// buildLayeredOutlineBuildingFixture constructs a four-part building (an
// unoutlined ground slab, a lower wall tier, a coplanar upper wall shaft, and a
// pitched roof) both as 4 separate meshes with per-mesh OutlineStyle and as 1
// merged mesh with Geometry.Layer and per-layer LayerStyle outlines.
func buildLayeredOutlineBuildingFixture(t *testing.T, units PointUnits, alpha AlphaMode) layeredOutlineFixture {
	t.Helper()

	albedoImgs := []image.Image{
		patternLayerImage(16, 16, color.NRGBA{150, 152, 148, 255}, color.NRGBA{138, 140, 136, 255}, 4, 4),
		patternLayerImage(16, 16, color.NRGBA{175, 110, 88, 255}, color.NRGBA{155, 95, 75, 255}, 4, 2),
		patternLayerImage(16, 16, color.NRGBA{212, 196, 168, 255}, color.NRGBA{194, 178, 150, 255}, 4, 4),
		patternLayerImage(16, 16, color.NRGBA{78, 96, 124, 255}, color.NRGBA{64, 82, 108, 255}, 2, 4),
	}
	if alpha == AlphaCutout {
		// Punch a window cutout hole in the upper shaft (layer 2) and lower wall (layer 1).
		for _, li := range []int{1, 2} {
			img := albedoImgs[li].(*image.NRGBA)
			for y := 5; y < 11; y++ {
				for x := 5; x < 11; x++ {
					img.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0})
				}
			}
		}
	}
	if alpha == AlphaTransparent {
		for li := range albedoImgs {
			img := albedoImgs[li].(*image.NRGBA)
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = 175
			}
		}
	}

	w1, w2, w3 := float32(1.5), float32(2.2), float32(3.0)
	if units == WorldUnits {
		w1, w2, w3 = 0.03, 0.048, 0.068
	}
	c1 := color.RGBA{32, 36, 44, 255}
	c2 := color.RGBA{88, 46, 26, 255} // Inherited from Geometry.Outline on layer 2.
	c3 := color.RGBA{18, 52, 86, 255}

	layerStyles := []LayerStyle{
		{Roughness: 0.95, NoOutline: true},
		{Roughness: 0.85, OutlineWidth: w1, OutlineColor: c1},
		{Roughness: 0.70}, // Inherits Geometry.Outline (w2, c2).
		{Roughness: 0.45, OutlineWidth: w3, OutlineColor: c3},
	}
	perPartOutlines := [4]OutlineStyle{
		{},
		{Width: w1, Color: c1, Units: units, Crease: 35},
		{Width: w2, Color: c2, Units: units, Crease: 35},
		{Width: w3, Color: c3, Units: units, Crease: 35},
	}
	mergedOutline := OutlineStyle{Width: w2, Color: c2, Units: units, Crease: 35}

	albedoArr, err := NewTextureArray(albedoImgs, TextureOptions{KeepCPU: true})
	check(t, err)
	table, err := NewLayerTable(layerStyles)
	check(t, err)

	layeredMat := &Material{
		Shading:   ShadePBR,
		Alpha:     alpha,
		Threshold: 0.5,
		Texture:   albedoArr,
		Repeat:    true,
		PBR:       PBRStyle{Roughness: 1},
		Layers:    table,
	}

	quadFace := func(dst *Geometry, p0, p1, p2, p3 nt3dmath.Vec3, uScale, vScale float32) {
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Normalize()
		base := uint32(len(dst.Vertices))
		c := color.RGBA{255, 255, 255, 255}
		dst.Vertices = append(dst.Vertices,
			Vertex{Position: p0, Normal: n, Color: c},
			Vertex{Position: p1, Normal: n, Color: c},
			Vertex{Position: p2, Normal: n, Color: c},
			Vertex{Position: p3, Normal: n, Color: c},
		)
		dst.UV = append(dst.UV,
			UV{U: 0, V: vScale},
			UV{U: uScale, V: vScale},
			UV{U: uScale, V: 0},
			UV{U: 0, V: 0},
		)
		dst.Indices = append(dst.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	triFace := func(dst *Geometry, p0, p1, p2 nt3dmath.Vec3) {
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Normalize()
		base := uint32(len(dst.Vertices))
		c := color.RGBA{255, 255, 255, 255}
		dst.Vertices = append(dst.Vertices,
			Vertex{Position: p0, Normal: n, Color: c},
			Vertex{Position: p1, Normal: n, Color: c},
			Vertex{Position: p2, Normal: n, Color: c},
		)
		dst.UV = append(dst.UV, UV{U: 0, V: 1}, UV{U: 1, V: 1}, UV{U: 0.5, V: 0})
		dst.Indices = append(dst.Indices, base, base+1, base+2)
	}
	wallRing := func(z0, z1 float32) Geometry {
		var g Geometry
		const hx, hy = float32(0.55), float32(0.45)
		// Front (-Y), Right (+X), Back (+Y), Left (-X)
		quadFace(&g, nt3dmath.Vec3{X: -hx, Y: -hy, Z: z0}, nt3dmath.Vec3{X: hx, Y: -hy, Z: z0}, nt3dmath.Vec3{X: hx, Y: -hy, Z: z1}, nt3dmath.Vec3{X: -hx, Y: -hy, Z: z1}, 2, 1)
		quadFace(&g, nt3dmath.Vec3{X: hx, Y: -hy, Z: z0}, nt3dmath.Vec3{X: hx, Y: hy, Z: z0}, nt3dmath.Vec3{X: hx, Y: hy, Z: z1}, nt3dmath.Vec3{X: hx, Y: -hy, Z: z1}, 2, 1)
		quadFace(&g, nt3dmath.Vec3{X: hx, Y: hy, Z: z0}, nt3dmath.Vec3{X: -hx, Y: hy, Z: z0}, nt3dmath.Vec3{X: -hx, Y: hy, Z: z1}, nt3dmath.Vec3{X: hx, Y: hy, Z: z1}, 2, 1)
		quadFace(&g, nt3dmath.Vec3{X: -hx, Y: hy, Z: z0}, nt3dmath.Vec3{X: -hx, Y: -hy, Z: z0}, nt3dmath.Vec3{X: -hx, Y: -hy, Z: z1}, nt3dmath.Vec3{X: -hx, Y: hy, Z: z1}, 2, 1)
		return g
	}

	// Part 0: unoutlined plaza apron surrounding the base at z = -0.5.
	var part0 Geometry
	quadFace(&part0,
		nt3dmath.Vec3{X: -0.95, Y: -0.85, Z: -0.5},
		nt3dmath.Vec3{X: 0.95, Y: -0.85, Z: -0.5},
		nt3dmath.Vec3{X: 0.95, Y: 0.85, Z: -0.5},
		nt3dmath.Vec3{X: -0.95, Y: 0.85, Z: -0.5},
		3, 3,
	)
	// Part 1: lower wall ring z = -0.5 .. -0.05.
	part1 := wallRing(-0.5, -0.05)
	// Part 2: upper wall shaft z = -0.05 .. 0.45, coplanar with Part 1 along z = -0.05.
	part2 := wallRing(-0.05, 0.45)
	// Part 3: gabled roof z = 0.45 .. 0.82 meeting Part 2 along z = 0.45.
	var part3 Geometry
	const hx, hy, zBase, zPeak = float32(0.55), float32(0.45), float32(0.45), float32(0.82)
	// Front slope, back slope, left gable, right gable.
	quadFace(&part3,
		nt3dmath.Vec3{X: -hx, Y: -hy, Z: zBase},
		nt3dmath.Vec3{X: hx, Y: -hy, Z: zBase},
		nt3dmath.Vec3{X: hx, Y: 0, Z: zPeak},
		nt3dmath.Vec3{X: -hx, Y: 0, Z: zPeak},
		2, 1,
	)
	quadFace(&part3,
		nt3dmath.Vec3{X: hx, Y: hy, Z: zBase},
		nt3dmath.Vec3{X: -hx, Y: hy, Z: zBase},
		nt3dmath.Vec3{X: -hx, Y: 0, Z: zPeak},
		nt3dmath.Vec3{X: hx, Y: 0, Z: zPeak},
		2, 1,
	)
	triFace(&part3,
		nt3dmath.Vec3{X: -hx, Y: hy, Z: zBase},
		nt3dmath.Vec3{X: -hx, Y: -hy, Z: zBase},
		nt3dmath.Vec3{X: -hx, Y: 0, Z: zPeak},
	)
	triFace(&part3,
		nt3dmath.Vec3{X: hx, Y: -hy, Z: zBase},
		nt3dmath.Vec3{X: hx, Y: hy, Z: zBase},
		nt3dmath.Vec3{X: hx, Y: 0, Z: zPeak},
	)

	rawParts := [4]Geometry{part0, part1, part2, part3}

	look := Look{
		Background: color.RGBA{226, 232, 240, 255},
		Lighting: Lighting{
			Ambient: Ambient{Sky: color.RGBA{210, 220, 235, 255}, Ground: color.RGBA{110, 105, 100, 255}, Intensity: 0.65},
			Lights: []Light{
				{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.5, Y: 0.6, Z: -0.62}, Color: color.RGBA{255, 250, 242, 255}, Intensity: 1.15},
			},
		},
	}

	sepScene := NewScene()
	sepScene.SetLook(look)
	layScene := NewScene()
	layScene.SetLook(look)

	var mergedParts []Geometry
	for i := range 4 {
		tex1, err := NewTextureWithOptions(albedoImgs[i], TextureOptions{KeepCPU: true})
		check(t, err)
		sepG := rawParts[i].Clone()
		sepG.Outline = perPartOutlines[i]
		sepG.Material = &Material{
			Shading:   ShadePBR,
			Alpha:     alpha,
			Threshold: 0.5,
			Texture:   tex1,
			Repeat:    true,
			PBR:       PBRStyle{Roughness: layerStyles[i].Roughness},
		}
		_, err = sepScene.SetGeometry("part_"+string(rune('0'+i)), sepG)
		check(t, err)

		layG := rawParts[i].Clone()
		layG.Outline = mergedOutline
		layG.Material = layeredMat
		layG.Layer = make([]uint16, len(layG.Vertices))
		for v := range layG.Layer {
			layG.Layer[v] = uint16(i)
		}
		mergedParts = append(mergedParts, layG)
	}

	merged, err := MergeGeometry(mergedParts...)
	check(t, err)
	_, err = layScene.SetGeometry("building", merged)
	check(t, err)

	cam := DefaultCamera()
	cam.Projection = Perspective
	cam.FOV = 42
	cam.Azimuth = -52
	cam.Elevation = 24
	cam.Distance = 3.1
	cam.Target = nt3dmath.Vec3{Z: 0.12}

	return layeredOutlineFixture{separateScene: sepScene, layeredScene: layScene, camera: cam}
}

// Separate meshes with distinct OutlineStyles (different colors, widths, crease
// lines, and an unoutlined surface) draw the exact same software image when
// merged into one Geometry with Geometry.Layer and per-layer LayerStyle
// outlines, including the flat seam where coplanar wall tiers meet.
func TestLayeredOutlinesMatchSeparateMeshes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		units PointUnits
		alpha AlphaMode
	}{
		{name: "pixel_units_opaque", units: PixelUnits, alpha: AlphaOpaque},
		{name: "world_units_opaque", units: WorldUnits, alpha: AlphaOpaque},
		{name: "pixel_units_cutout", units: PixelUnits, alpha: AlphaCutout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := buildLayeredOutlineBuildingFixture(t, tc.units, tc.alpha)
			const w, h = 180, 140
			fSep, err := fx.separateScene.StillFrame(fx.camera, w, h)
			check(t, err)
			fLay, err := fx.layeredScene.StillFrame(fx.camera, w, h)
			check(t, err)

			if got := fSep.Stats().Batches; got != 4 {
				t.Fatalf("separate scene batches = %d, want 4", got)
			}
			if got := fLay.Stats().Batches; got != 1 {
				t.Fatalf("merged layered scene batches = %d, want 1", got)
			}

			imgSep := softwareRender(fSep).(*image.RGBA)
			imgLay := softwareRender(fLay).(*image.RGBA)
			if !bytes.Equal(imgSep.Pix, imgLay.Pix) {
				var diffCount, maxDiff int
				for i := range imgSep.Pix {
					d := int(imgSep.Pix[i]) - int(imgLay.Pix[i])
					if d < 0 {
						d = -d
					}
					if d > 0 {
						diffCount++
						if d > maxDiff {
							maxDiff = d
						}
					}
				}
				t.Fatalf("merged layered outlines differed from separate meshes on %d channels (max LSB diff %d)", diffCount, maxDiff)
			}
		})
	}
}

// Two coplanar quads sharing an edge draw a crease line along their seam when
// their vertices are on different layers and Outline.Crease > 0, taking the
// higher layer's outline color and width regardless of triangle order; on one
// layer or with Crease == 0, no interior seam line is drawn.
func TestLayeredSeamCreaseLine(t *testing.T) {
	seamInkLow := color.RGBA{220, 40, 40, 255}
	seamInkHigh := color.RGBA{20, 80, 230, 255}
	surfGray := color.RGBA{235, 235, 235, 255}
	bg := color.RGBA{250, 250, 250, 255}

	table, err := NewLayerTable([]LayerStyle{
		{OutlineWidth: 1.5, OutlineColor: seamInkLow},
		{OutlineWidth: 3.0, OutlineColor: seamInkHigh},
	})
	check(t, err)

	makeCoplanarQuads := func(layers []uint16, reverseOrder bool, crease float32) Frame {
		n := nt3dmath.Vec3{Z: 1}
		verts := []Vertex{
			// Left quad: X in [-0.7, 0]
			{Position: nt3dmath.Vec3{X: -0.7, Y: -0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: 0, Y: -0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: 0, Y: 0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: -0.7, Y: 0.6}, Normal: n, Color: surfGray},
			// Right quad: X in [0, 0.7]
			{Position: nt3dmath.Vec3{X: 0, Y: -0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: 0.7, Y: -0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: 0.7, Y: 0.6}, Normal: n, Color: surfGray},
			{Position: nt3dmath.Vec3{X: 0, Y: 0.6}, Normal: n, Color: surfGray},
		}
		indices := []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7}
		if reverseOrder {
			indices = []uint32{4, 5, 6, 4, 6, 7, 0, 1, 2, 0, 2, 3}
		}
		g := Geometry{
			Vertices: verts,
			Indices:  indices,
			Layer:    slices.Clone(layers),
			Material: &Material{Shading: ShadeUnlit, Layers: table},
			Outline:  OutlineStyle{Width: 1, Color: outlineInk, Crease: crease},
		}
		s := NewScene()
		s.SetLook(Look{Background: bg})
		_, err := s.SetGeometry("sheet", g)
		check(t, err)
		cam := Camera{
			Projection: Orthographic,
			Pose:       nt3dmath.Translation(nt3dmath.Vec3{Z: 3}),
			Xmag:       1,
			Ymag:       1,
			Near:       0.1,
			Far:        10,
		}
		f, err := s.StillFrame(cam, 96, 96)
		check(t, err)
		f.Linear = false
		return f
	}

	// 1. Different layers (0 and 1) with Crease > 0: seam at X=0 (pixel x=48) draws seamInkHigh,
	// and reversing the triangle order produces the exact same pixels.
	diffFwd := softwareRender(makeCoplanarQuads([]uint16{0, 0, 0, 0, 1, 1, 1, 1}, false, 30)).(*image.RGBA)
	diffRev := softwareRender(makeCoplanarQuads([]uint16{0, 0, 0, 0, 1, 1, 1, 1}, true, 30)).(*image.RGBA)
	if !bytes.Equal(diffFwd.Pix, diffRev.Pix) {
		t.Fatal("reversing triangle order changed seam crease rendering")
	}
	if got := at(diffFwd, 48, 48); got != seamInkHigh {
		t.Fatalf("seam center pixel = %v, want higher layer color %v", got, seamInkHigh)
	}
	// Left outer border (layer 0) draws seamInkLow; right outer border (layer 1) draws seamInkHigh.
	if coloredPixels(diffFwd, seamInkLow) == 0 {
		t.Fatal("expected layer 0 outer boundary crease in seamInkLow")
	}

	// 2. Same layer ([0..0] and nil Layer) with Crease > 0: no interior line at X=0.
	sameLayer := softwareRender(makeCoplanarQuads([]uint16{0, 0, 0, 0, 0, 0, 0, 0}, false, 30))
	nilLayer := softwareRender(makeCoplanarQuads(nil, false, 30))
	if got := at(sameLayer, 48, 48); got != surfGray {
		t.Fatalf("coplanar quads on one layer drew interior pixel %v, want %v", got, surfGray)
	}
	if got := at(nilLayer, 48, 48); got != surfGray {
		t.Fatalf("coplanar quads with nil Layer drew interior pixel %v, want %v", got, surfGray)
	}

	// 3. Crease == 0: no crease line even when layers differ.
	creaseOff := softwareRender(makeCoplanarQuads([]uint16{0, 0, 0, 0, 1, 1, 1, 1}, false, 0))
	if got := at(creaseOff, 48, 48); got != surfGray {
		t.Fatalf("Crease == 0 drew seam pixel %v, want %v", got, surfGray)
	}
}

// Each layer draws its own silhouette width and color (even when
// Geometry.Outline.Width is 0), and a NoOutline layer draws no hull or back
// face when an open sheet is seen from behind.
func TestLayeredSilhouetteWidthsAndNoOutline(t *testing.T) {
	inkThin := color.RGBA{210, 35, 60, 255}
	inkWide := color.RGBA{25, 160, 80, 255}
	bg := color.RGBA{245, 245, 248, 255}

	table, err := NewLayerTable([]LayerStyle{
		{OutlineWidth: 2, OutlineColor: inkThin},
		{OutlineWidth: 7, OutlineColor: inkWide},
		{NoOutline: true},
	})
	check(t, err)

	leftSphere, err := BuildSphere(Sphere{Radius: 0.38, Segments: 28, Rings: 18, Color: white})
	check(t, err)
	leftSphere, err = TransformGeometry(leftSphere, nt3dmath.Translation(nt3dmath.Vec3{X: -0.95}))
	check(t, err)
	leftSphere.Layer = make([]uint16, len(leftSphere.Vertices)) // Layer 0: width 2

	midSphere, err := BuildSphere(Sphere{Radius: 0.38, Segments: 28, Rings: 18, Color: white})
	check(t, err)
	midSphere.Layer = make([]uint16, len(midSphere.Vertices))
	for i := range midSphere.Layer {
		midSphere.Layer[i] = 1 // Layer 1: width 7
	}

	// Open sheet on Layer 2 (NoOutline: true) facing away from the camera (-Z normal)
	// so its back face faces the camera in the outline pass.
	backSheet := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: 0.65, Y: -0.35}, Normal: nt3dmath.Vec3{Z: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1.25, Y: -0.35}, Normal: nt3dmath.Vec3{Z: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 1.25, Y: 0.35}, Normal: nt3dmath.Vec3{Z: -1}, Color: white},
			{Position: nt3dmath.Vec3{X: 0.65, Y: 0.35}, Normal: nt3dmath.Vec3{Z: -1}, Color: white},
		},
		Indices: []uint32{0, 2, 1, 0, 3, 2},
		Layer:   []uint16{2, 2, 2, 2},
	}

	sharedMat := &Material{Shading: ShadeUnlit, Layers: table}
	// Geometry.Outline.Width is 0; per-layer OutlineWidth > 0 still activates outlines.
	leftSphere.Material, midSphere.Material, backSheet.Material = sharedMat, sharedMat, sharedMat
	merged, err := MergeGeometry(leftSphere, midSphere, backSheet)
	check(t, err)

	s := NewScene()
	s.SetLook(Look{Background: bg})
	_, err = s.SetGeometry("row", merged)
	check(t, err)
	cam := Camera{
		Projection: Orthographic,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Z: 3}),
		Xmag:       1.6,
		Ymag:       0.8,
		Near:       0.1,
		Far:        10,
	}
	f, err := s.StillFrame(cam, 192, 96)
	check(t, err)
	f.Linear = false
	img := softwareRender(f)

	// Measure horizontal extent of inkThin on the left sphere and inkWide on the center sphere.
	spanWidth := func(target color.RGBA) (count, minX, maxX int) {
		minX, maxX = 192, -1
		for y := range 96 {
			for x := range 192 {
				if at(img, x, y) == target {
					count++
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
				}
			}
		}
		return count, minX, maxX
	}
	thinCount, thinMinX, thinMaxX := spanWidth(inkThin)
	wideCount, wideMinX, wideMaxX := spanWidth(inkWide)
	if thinCount < 80 || wideCount <= thinCount*2 {
		t.Fatalf("expected wide layer silhouette (%d px) > 2x thin layer silhouette (%d px)", wideCount, thinCount)
	}
	if (wideMaxX - wideMinX) <= (thinMaxX-thinMinX)+6 {
		t.Fatalf("expected wide sphere span (%d) noticeably wider than thin sphere span (%d)", wideMaxX-wideMinX, thinMaxX-thinMinX)
	}
	// Right third (x >= 136, where backSheet sits) must remain pure background.
	for y := range 96 {
		for x := 136; x < 192; x++ {
			if got := at(img, x, y); got != bg {
				t.Fatalf("NoOutline back-facing open sheet drew pixel %v at (%d,%d), want bg %v", got, x, y, bg)
			}
		}
	}
}

// Validation enforces OutlineStyle's width rules on LayerStyle.OutlineWidth
// (including PixelUnits <= 32 and WorldUnits > 32 across Geometry.Validate,
// Scene.ApplyOutline, and Scene.ApplyMaterial) and layer-count agreement.
func TestLayeredOutlineValidation(t *testing.T) {
	for _, bad := range []float32{-0.1, float32(math.NaN()), float32(math.Inf(1))} {
		if _, err := NewLayerTable([]LayerStyle{{OutlineWidth: bad}}); err == nil {
			t.Fatalf("NewLayerTable accepted invalid OutlineWidth %v", bad)
		}
	}

	wideTable, err := NewLayerTable([]LayerStyle{{OutlineWidth: 40}})
	check(t, err)

	cube := creaseCube(t)
	cube.Material = &Material{Shading: ShadeUnlit, Layers: wideTable}
	cube.Outline = OutlineStyle{Units: PixelUnits}
	if err := cube.Validate(); err == nil {
		t.Fatal("PixelUnits geometry accepted LayerStyle.OutlineWidth > 32")
	}

	cube.Outline = OutlineStyle{Units: WorldUnits}
	if err := cube.Validate(); err != nil {
		t.Fatalf("WorldUnits geometry rejected LayerStyle.OutlineWidth 40: %v", err)
	}

	s := NewScene()
	id, err := s.SetGeometry("cube", cube)
	check(t, err)
	// Switching Units back to PixelUnits via ApplyOutline while wideTable is bound must fail.
	if err := s.ApplyOutline(id, OutlineStyle{Width: 2, Units: PixelUnits}); err == nil {
		t.Fatal("ApplyOutline switched to PixelUnits while LayerStyle.OutlineWidth > 32")
	}

	// Conversely, ApplyMaterial with wideTable onto a PixelUnits mesh must fail without mutating.
	plainCube := creaseCube(t)
	plainCube.Outline = OutlineStyle{Width: 2, Units: PixelUnits}
	id2, err := s.SetGeometry("plain", plainCube)
	check(t, err)
	if err := s.ApplyMaterial(id2, &Material{Shading: ShadeUnlit, Layers: wideTable}); err == nil {
		t.Fatal("ApplyMaterial accepted LayerStyle.OutlineWidth > 32 on PixelUnits mesh")
	}

	// LayerTable length must agree with multi-layer texture maps and Geometry.Layer.
	tex2, err := NewTextureArray([]image.Image{
		solidLayerImage(4, 4, color.NRGBA{255, 0, 0, 255}),
		solidLayerImage(4, 4, color.NRGBA{0, 255, 0, 255}),
	}, TextureOptions{})
	check(t, err)
	table3, err := NewLayerTable([]LayerStyle{
		{OutlineWidth: 1},
		{OutlineWidth: 2},
		{OutlineWidth: 3},
	})
	check(t, err)
	mismatchMat := &Material{Shading: ShadeUnlit, Texture: tex2, Layers: table3}
	if err := validateMaterial(mismatchMat); err == nil {
		t.Fatal("accepted 3-entry LayerTable with 2-layer Texture")
	}

	badVertLayer := creaseCube(t)
	badVertLayer.Material = &Material{Shading: ShadeUnlit, Layers: wideTable}
	badVertLayer.Outline = OutlineStyle{Units: WorldUnits}
	badVertLayer.Layer = make([]uint16, len(badVertLayer.Vertices))
	badVertLayer.Layer[0] = 1 // wideTable has only 1 layer
	if err := badVertLayer.Validate(); err == nil {
		t.Fatal("accepted vertex Layer index >= LayerTable.Len()")
	}
}
