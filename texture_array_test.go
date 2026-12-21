// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func solidLayerImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func patternLayerImage(w, h int, a, b color.NRGBA, periodX, periodY int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := a
			if ((x/periodX)+(y/periodY))%2 == 1 {
				c = b
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Ordinary textures have one layer, layered constructors build stacks of equal-sized
// layers with independent per-layer data, and UpdateLayer replaces one layer in
// place without disturbing any other layer.
func TestTextureArrayLayersAndUpdateLayer(t *testing.T) {
	var nilTex *Texture
	if got := nilTex.Layers(); got != 0 {
		t.Fatalf("nil Texture.Layers() = %d, want 0", got)
	}

	single, err := NewTexture(solidLayerImage(8, 8, color.NRGBA{200, 40, 40, 255}))
	check(t, err)
	if single.Layers() != 1 {
		t.Fatalf("single Texture.Layers() = %d, want 1", single.Layers())
	}
	singleNorm, err := NewNormalMap(solidLayerImage(8, 8, color.NRGBA{128, 128, 255, 10}))
	check(t, err)
	if singleNorm.Layers() != 1 {
		t.Fatalf("single NormalMap.Layers() = %d, want 1", singleNorm.Layers())
	}
	singleORM, err := NewORMMap(solidLayerImage(8, 8, color.NRGBA{255, 128, 0, 10}))
	check(t, err)
	if singleORM.Layers() != 1 {
		t.Fatalf("single ORMMap.Layers() = %d, want 1", singleORM.Layers())
	}

	layers := []image.Image{
		solidLayerImage(16, 16, color.NRGBA{220, 30, 30, 255}),
		solidLayerImage(16, 16, color.NRGBA{30, 210, 40, 255}),
		solidLayerImage(16, 16, color.NRGBA{40, 60, 230, 255}),
		solidLayerImage(16, 16, color.NRGBA{230, 200, 35, 255}),
	}
	arr, err := NewTextureArray(layers, TextureOptions{KeepCPU: true})
	check(t, err)
	if arr.Layers() != 4 || !arr.KeepCPU() || !arr.HasCPU() {
		t.Fatalf("NewTextureArray: Layers=%d KeepCPU=%v HasCPU=%v", arr.Layers(), arr.KeepCPU(), arr.HasCPU())
	}
	if arr.Bounds() != image.Rect(0, 0, 16, 16) {
		t.Fatalf("NewTextureArray Bounds = %v, want 16x16", arr.Bounds())
	}

	normArr, err := NewNormalMapArray([]image.Image{
		solidLayerImage(8, 8, color.NRGBA{128, 128, 255, 0}),
		solidLayerImage(8, 8, color.NRGBA{180, 128, 220, 0}),
	}, TextureOptions{})
	check(t, err)
	if normArr.Layers() != 2 || !normArr.data || normArr.orm {
		t.Fatalf("NewNormalMapArray flags: Layers=%d data=%v orm=%v", normArr.Layers(), normArr.data, normArr.orm)
	}
	ormArr, err := NewORMMapArray([]image.Image{
		solidLayerImage(8, 8, color.NRGBA{255, 100, 0, 0}),
		solidLayerImage(8, 8, color.NRGBA{200, 220, 255, 0}),
	}, TextureOptions{})
	check(t, err)
	if ormArr.Layers() != 2 || !ormArr.data || !ormArr.orm {
		t.Fatalf("NewORMMapArray flags: Layers=%d data=%v orm=%v", ormArr.Layers(), ormArr.data, ormArr.orm)
	}

	// Render all 4 layers before and after UpdateLayer(2, ...) to verify only layer 2 changes.
	renderFourQuads := func() [4]color.RGBA {
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
		var g Geometry
		g.Material = &Material{Shading: ShadeUnlit, Texture: arr}
		for i := range 4 {
			x0 := -1.5 + float32(i)*0.8
			x1 := x0 + 0.6
			base := uint32(len(g.Vertices))
			c := color.RGBA{255, 255, 255, 255}
			n := nt3dmath.Vec3{Z: 1}
			g.Vertices = append(g.Vertices,
				Vertex{Position: nt3dmath.Vec3{X: x0, Y: -0.5}, Normal: n, Color: c},
				Vertex{Position: nt3dmath.Vec3{X: x1, Y: -0.5}, Normal: n, Color: c},
				Vertex{Position: nt3dmath.Vec3{X: x1, Y: 0.5}, Normal: n, Color: c},
				Vertex{Position: nt3dmath.Vec3{X: x0, Y: 0.5}, Normal: n, Color: c},
			)
			g.UV = append(g.UV, UV{0, 1}, UV{1, 1}, UV{1, 0}, UV{0, 0})
			l := uint16(i)
			g.Layer = append(g.Layer, l, l, l, l)
			g.Indices = append(g.Indices, base, base+1, base+2, base, base+2, base+3)
		}
		_, err := s.SetGeometry("quads", g)
		check(t, err)
		cam := Camera{Pose: nt3dmath.Translation(nt3dmath.Vec3{Z: 4}), Xmag: 1.7, Ymag: 0.85}
		f, err := s.StillFrame(cam, 128, 64)
		check(t, err)
		img := softwareRender(f)
		var out [4]color.RGBA
		for i := range 4 {
			cx := (-1.2 + float64(i)*0.8) / 3.4
			px := int(math.Round((0.5 + cx) * 128))
			out[i] = at(img, px, 32)
		}
		return out
	}

	before := renderFourQuads()
	if before[0].R < 200 || before[1].G < 190 || before[2].B < 200 || before[3].R < 200 {
		t.Fatalf("unexpected initial layer colors: %v", before)
	}

	if err := arr.Update(solidLayerImage(16, 16, color.NRGBA{255, 255, 255, 255})); err == nil {
		t.Fatal("Update on a multi-layer texture was accepted; want error directing to UpdateLayer")
	}
	if err := arr.UpdateLayer(-1, solidLayerImage(16, 16, color.NRGBA{})); err == nil {
		t.Fatal("UpdateLayer(-1) was accepted")
	}
	if err := arr.UpdateLayer(4, solidLayerImage(16, 16, color.NRGBA{})); err == nil {
		t.Fatal("UpdateLayer(4) on 4-layer texture was accepted")
	}
	if err := arr.UpdateLayer(2, solidLayerImage(8, 16, color.NRGBA{})); err == nil {
		t.Fatal("UpdateLayer with wrong size was accepted")
	}

	cyan := color.NRGBA{20, 225, 235, 255}
	check(t, arr.UpdateLayer(2, solidLayerImage(16, 16, cyan)))
	after := renderFourQuads()
	if after[0] != before[0] || after[1] != before[1] || after[3] != before[3] {
		t.Fatalf("UpdateLayer(2) altered other layers: before=%v after=%v", before, after)
	}
	if !closeRGB(after[2], color.RGBA(cyan), 2) {
		t.Fatalf("UpdateLayer(2) pixel = %v, want ~%v", after[2], cyan)
	}

	// UpdateLayer(0, ...) also works on an ordinary 1-layer texture.
	check(t, single.UpdateLayer(0, solidLayerImage(8, 8, cyan)))
	if got := single.NRGBAAt(3, 3); got != cyan {
		t.Fatalf("single.UpdateLayer(0) texel = %v, want %v", got, cyan)
	}
}

// Wrong sizes, mismatched map layer counts, invalid per-layer scalar tables, and
// out-of-range vertex layer indices are reported as errors rather than clamped
// or sampled arbitrarily.
func TestLayeredTextureAndMaterialValidationErrors(t *testing.T) {
	img8 := solidLayerImage(8, 8, color.NRGBA{255, 255, 255, 255})
	img16 := solidLayerImage(16, 8, color.NRGBA{255, 255, 255, 255})

	if _, err := NewTextureArray(nil, TextureOptions{}); err == nil {
		t.Error("empty NewTextureArray accepted")
	}
	if _, err := NewTextureArray([]image.Image{img8, nil}, TextureOptions{}); err == nil || !strings.Contains(err.Error(), "1") {
		t.Errorf("nil layer 1 error = %v, want mention of layer 1", err)
	}
	// First differing layer is index 2 (not 3); error must name layer 2.
	if _, err := NewTextureArray([]image.Image{img8, img8, img16, solidLayerImage(4, 4, color.NRGBA{})}, TextureOptions{}); err == nil || !strings.Contains(err.Error(), "layer 2") {
		t.Errorf("mismatched size error = %v, want mention of layer 2", err)
	}
	if _, err := NewNormalMapArray([]image.Image{img8, img16}, TextureOptions{}); err == nil || !strings.Contains(err.Error(), "layer 1") {
		t.Errorf("mismatched normal array error = %v, want mention of layer 1", err)
	}
	if _, err := NewORMMapArray([]image.Image{img8, img8, img8, img16}, TextureOptions{}); err == nil || !strings.Contains(err.Error(), "layer 3") {
		t.Errorf("mismatched ORM array error = %v, want mention of layer 3", err)
	}
	if _, err := NewTextureArray([]image.Image{img8}, TextureOptions{NoMipmaps: true, GPUMipmaps: true}); err == nil {
		t.Error("NoMipmaps+GPUMipmaps accepted")
	}

	tex3, err := NewTextureArray([]image.Image{img8, img8, img8}, TextureOptions{})
	check(t, err)
	tex2, err := NewTextureArray([]image.Image{img8, img8}, TextureOptions{})
	check(t, err)
	tex1, err := NewTexture(img8)
	check(t, err)
	norm3, err := NewNormalMapArray([]image.Image{img8, img8, img8}, TextureOptions{})
	check(t, err)
	norm2, err := NewNormalMapArray([]image.Image{img8, img8}, TextureOptions{})
	check(t, err)
	norm1, err := NewNormalMap(img8)
	check(t, err)
	orm3, err := NewORMMapArray([]image.Image{img8, img8, img8}, TextureOptions{})
	check(t, err)
	orm2, err := NewORMMapArray([]image.Image{img8, img8}, TextureOptions{})
	check(t, err)

	if _, err := NewLayerTable(nil); err == nil {
		t.Error("empty NewLayerTable accepted")
	}
	if _, err := NewLayerTable([]LayerStyle{{OcclusionStrength: 1.5}}); err == nil {
		t.Error("OcclusionStrength > 1 accepted in NewLayerTable")
	}
	if _, err := NewLayerTable([]LayerStyle{{Roughness: -0.1}}); err == nil {
		t.Error("negative Roughness accepted in NewLayerTable")
	}
	if _, err := NewLayerTable([]LayerStyle{{EmissionIntensity: float32(math.NaN())}}); err == nil {
		t.Error("NaN EmissionIntensity accepted in NewLayerTable")
	}

	table3, err := NewLayerTable([]LayerStyle{{NormalStrength: 1}, {NormalStrength: 0.5}, {NoNormal: true}})
	check(t, err)
	table2, err := NewLayerTable([]LayerStyle{{NormalStrength: 1}, {NormalStrength: 0.5}})
	check(t, err)
	pbrTable3, err := NewLayerTable([]LayerStyle{{Roughness: 0.5}, {Metallic: 1}, {NoOcclusion: true}})
	check(t, err)

	// Mixing 3-layer and 1-layer maps is valid.
	validMix := Material{
		Shading:  ShadePBR,
		Texture:  tex3,
		Normal:   NormalStyle{Map: norm1},
		PBR:      PBRStyle{ORMMap: orm3},
		Emission: EmissionStyle{Map: tex1},
		Layers:   pbrTable3,
	}
	if err := validMix.Validate(); err != nil {
		t.Fatalf("valid mixed 3-layer and 1-layer material rejected: %v", err)
	}

	for name, m := range map[string]Material{
		"texture 3 vs normal 2":   {Texture: tex3, Normal: NormalStyle{Map: norm2}},
		"texture 3 vs ORM 2":      {Shading: ShadePBR, Texture: tex3, PBR: PBRStyle{ORMMap: orm2}},
		"texture 3 vs emission 2": {Texture: tex3, Emission: EmissionStyle{Map: tex2}},
		"normal 3 vs emission 2":  {Normal: NormalStyle{Map: norm3}, Emission: EmissionStyle{Map: tex2}},
		"texture 3 vs table 2":    {Texture: tex3, Layers: table2},
		"PBR table on Phong":      {Texture: tex3, Layers: pbrTable3},
		"PBR table on unlit":      {Shading: ShadeUnlit, Texture: tex3, Layers: pbrTable3},
		"layers on holdout":       {Shading: ShadeUnlit, Alpha: AlphaHoldout, Layers: table3},
	} {
		if err := m.Validate(); err == nil {
			t.Errorf("%s: accepted invalid Material", name)
		}
	}

	// Point sprites and MaterialShader secondary textures remain 2D single-layer textures.
	spriteGeom := Geometry{
		Points:     []Point{{Position: nt3dmath.Vec3{}, Radius: 4, Color: color.RGBA{255, 255, 255, 255}}},
		PointStyle: PointStyle{Texture: tex2},
	}
	if err := spriteGeom.Validate(); err == nil {
		t.Error("PointStyle.Texture accepted a multi-layer texture")
	}
	hook, err := NewMaterialShader(`fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> { return in.color; }`, func(in MaterialColorInput) [4]float32 { return in.Color })
	check(t, err)
	if _, err := hook.WithTexture(tex2, false); err == nil {
		t.Error("MaterialShader.WithTexture accepted a multi-layer texture")
	}

	quad, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Material: &Material{Texture: tex3, Normal: NormalStyle{Map: norm3}, Shading: ShadePBR, PBR: PBRStyle{ORMMap: orm3}, Emission: EmissionStyle{Map: tex3}}})
	check(t, err)

	badLen := quad.Clone()
	badLen.Layer = []uint16{0, 1}
	if err := badLen.Validate(); err == nil {
		t.Error("Geometry.Layer length mismatch accepted")
	}

	outOfRange := quad.Clone()
	outOfRange.Layer = make([]uint16, len(outOfRange.Vertices))
	outOfRange.Layer[len(outOfRange.Layer)-1] = 3 // Valid indices are 0..2.
	if err := outOfRange.Validate(); err == nil {
		t.Error("Geometry.Layer index 3 for 3-layer material accepted")
	}
	s := NewScene()
	if _, err := s.SetGeometry("bad", outOfRange); err == nil {
		t.Error("Scene.SetGeometry accepted out-of-range Geometry.Layer")
	}

	singleMatQuad := quad.Clone()
	singleMatQuad.Material = &Material{Texture: tex1}
	singleMatQuad.Layer = make([]uint16, len(singleMatQuad.Vertices))
	singleMatQuad.Layer[0] = 1
	if err := singleMatQuad.Validate(); err == nil {
		t.Error("Geometry.Layer index 1 for 1-layer material accepted")
	}

	// Once a valid 3-layer geometry using layer 2 is in the scene, replacing one map
	// with a 2-layer map or applying a 1-layer material must fail atomically.
	good := quad.Clone()
	good.Layer = make([]uint16, len(good.Vertices))
	for i := range good.Layer {
		good.Layer[i] = uint16(i % 3)
	}
	id, err := s.SetGeometry("good", good)
	check(t, err)
	if err := s.SetNodeTexture(id, tex2); err == nil {
		t.Error("SetNodeTexture accepted mismatched 2-layer texture on 3-layer material")
	}
	if err := s.SetNodeNormalMap(id, norm2); err == nil {
		t.Error("SetNodeNormalMap accepted mismatched 2-layer normal map")
	}
	if err := s.SetNodeORMMap(id, orm2); err == nil {
		t.Error("SetNodeORMMap accepted mismatched 2-layer ORM map")
	}
	if err := s.SetNodeEmissiveMap(id, tex2); err == nil {
		t.Error("SetNodeEmissiveMap accepted mismatched 2-layer emissive map")
	}
	if err := s.ApplyMaterial(Root, &Material{Texture: tex1}); err == nil {
		t.Error("ApplyMaterial accepted 1-layer material on mesh with vertex layer 2")
	}
	// Replacing Normal.Map with a 1-layer shared normal map while other maps stay 3-layer is valid!
	if err := s.SetNodeNormalMap(id, norm1); err != nil {
		t.Fatalf("SetNodeNormalMap rejected valid 1-layer normal map mixed onto 3-layer material: %v", err)
	}
}

type layeredSurfaceFixture struct {
	separateScene *Scene
	layeredScene  *Scene
	camera        Camera
}

func buildLayeredEquivalenceFixture(t *testing.T, alpha AlphaMode, withOutline bool) layeredSurfaceFixture {
	t.Helper()
	const n = 4
	const size = 32

	albedoImgs := make([]image.Image, n)
	normalImgs := make([]image.Image, n)
	ormImgs := make([]image.Image, n)
	emissiveImgs := make([]image.Image, n)

	baseA := [n]color.NRGBA{
		{215, 75, 65, 255},
		{65, 185, 105, 255},
		{75, 115, 220, 255},
		{210, 175, 70, 255},
	}
	baseB := [n]color.NRGBA{
		{130, 40, 35, 255},
		{35, 110, 60, 255},
		{40, 60, 140, 255},
		{135, 105, 35, 255},
	}
	if alpha == AlphaCutout {
		// Punched tiling facade/grille holes at different periods per layer.
		for i := range n {
			baseB[i].A = 0
		}
	}
	normColors := [n][2]color.NRGBA{
		{{175, 128, 235, 255}, {90, 128, 235, 255}},
		{{128, 180, 230, 255}, {128, 85, 230, 255}},
		{{165, 165, 225, 255}, {95, 95, 225, 255}},
		{{190, 110, 220, 255}, {80, 150, 220, 255}},
	}
	ormColors := [n]color.NRGBA{
		{220, 180, 40, 255},
		{160, 90, 230, 255},
		{255, 220, 20, 255},
		{140, 130, 200, 255},
	}
	emissiveColors := [n]color.NRGBA{
		{80, 20, 10, 255},
		{10, 70, 30, 255},
		{20, 30, 95, 255},
		{90, 70, 15, 255},
	}
	periods := [n][2]int{{4, 4}, {8, 4}, {4, 8}, {8, 8}}

	for i := range n {
		albedoImgs[i] = patternLayerImage(size, size, baseA[i], baseB[i], periods[i][0], periods[i][1])
		normalImgs[i] = patternLayerImage(size, size, normColors[i][0], normColors[i][1], periods[i][0], periods[i][1])
		ormImgs[i] = solidLayerImage(size, size, ormColors[i])
		emissiveImgs[i] = patternLayerImage(size, size, emissiveColors[i], color.NRGBA{0, 0, 0, 255}, 8, 8)
	}

	styles := [n]LayerStyle{
		{NormalStrength: 1.2, OcclusionStrength: 0.8, Roughness: 0.9, Metallic: 0.5, EmissionIntensity: 1.4},
		{NoNormal: true, NoOcclusion: true, Roughness: 0.5, NoMetallic: true, NoEmission: true},
		{NormalStrength: 0.6, OcclusionStrength: 0.5, NoRoughness: true, Metallic: 1.0, EmissionIntensity: 0.7},
		{}, // Zero LayerStyle leaves all material scalars unchanged (multiplier 1).
	}
	table, err := NewLayerTable(styles[:])
	check(t, err)

	baseNormalStrength := float32(0.8)
	baseOccStrength := float32(0.9)
	baseRoughness := float32(0.7)
	baseMetallic := float32(0.8)
	baseEmissiveIntensity := float32(0.6)
	uvTransform := UVStyle{OffsetU: 0.15, OffsetV: -0.25, ScaleU: 1.25, ScaleV: 1.25}
	outline := OutlineStyle{}
	if withOutline {
		outline = OutlineStyle{Width: 2, Color: color.RGBA{20, 20, 25, 255}, Crease: 35}
	}

	albedoArr, err := NewTextureArray(albedoImgs, TextureOptions{KeepCPU: true})
	check(t, err)
	normalArr, err := NewNormalMapArray(normalImgs, TextureOptions{KeepCPU: true})
	check(t, err)
	ormArr, err := NewORMMapArray(ormImgs, TextureOptions{KeepCPU: true})
	check(t, err)
	emissiveArr, err := NewTextureArray(emissiveImgs, TextureOptions{KeepCPU: true})
	check(t, err)

	layeredMat := &Material{
		Shading:   ShadePBR,
		Alpha:     alpha,
		Threshold: 0.5,
		Texture:   albedoArr,
		Repeat:    true,
		Tint:      true,
		UV:        uvTransform,
		Normal:    NormalStyle{Map: normalArr, Strength: baseNormalStrength, Repeat: true},
		PBR: PBRStyle{
			Roughness:         baseRoughness,
			Metallic:          baseMetallic,
			ORMMap:            ormArr,
			ORMRepeat:         true,
			OcclusionStrength: baseOccStrength,
		},
		Emission: EmissionStyle{
			Color:     color.RGBA{255, 240, 220, 255},
			Intensity: baseEmissiveIntensity,
			Map:       emissiveArr,
			Repeat:    true,
		},
		Layers: table,
	}

	look := Look{
		Background: color.RGBA{18, 22, 28, 255},
		Lighting: Lighting{
			Ambient: Ambient{Sky: color.RGBA{170, 190, 220, 255}, Ground: color.RGBA{70, 65, 60, 255}, Intensity: 0.45},
			Lights: []Light{
				{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.5, Y: -0.4, Z: -0.75}, Color: color.RGBA{255, 250, 240, 255}, Intensity: 1.35},
				{Kind: PointLight, Position: nt3dmath.Vec3{X: 0.5, Y: 1.2, Z: 2.4}, Color: color.RGBA{210, 225, 255, 255}, Intensity: 1.1, Range: 10},
			},
		},
	}

	sepScene := NewScene()
	sepScene.SetLook(look)
	layScene := NewScene()
	layScene.SetLook(look)

	// Build 4 tiled panels (each an angled 2-face roof/wall corner so Crease & normal basis work,
	// with UVs spanning [-2.75, 4.25] well outside [0, 1] and distinct vertex tint colors).
	makeTilePanel := func(i int) Geometry {
		cx := -1.65 + float32(i)*1.1
		x0, xm, x1 := cx-0.44, cx, cx+0.44
		y0, y1 := float32(-0.85), float32(0.85)
		zSide, zPeak := float32(-0.15), float32(0.22)
		tint := [4]color.RGBA{
			{255, 235, 235, 255},
			{235, 255, 235, 255},
			{235, 240, 255, 255},
			{255, 250, 225, 255},
		}[i]
		nL := nt3dmath.Vec3{X: -zPeak, Z: xm - x0}.Normalize()
		nR := nt3dmath.Vec3{X: zPeak, Z: x1 - xm}.Normalize()
		verts := []Vertex{
			// Left slope
			{Position: nt3dmath.Vec3{X: x0, Y: y0, Z: zSide}, Normal: nL, Color: tint},
			{Position: nt3dmath.Vec3{X: xm, Y: y0, Z: zPeak}, Normal: nL, Color: tint},
			{Position: nt3dmath.Vec3{X: xm, Y: y1, Z: zPeak}, Normal: nL, Color: tint},
			{Position: nt3dmath.Vec3{X: x0, Y: y1, Z: zSide}, Normal: nL, Color: tint},
			// Right slope
			{Position: nt3dmath.Vec3{X: xm, Y: y0, Z: zPeak}, Normal: nR, Color: tint},
			{Position: nt3dmath.Vec3{X: x1, Y: y0, Z: zSide}, Normal: nR, Color: tint},
			{Position: nt3dmath.Vec3{X: x1, Y: y1, Z: zSide}, Normal: nR, Color: tint},
			{Position: nt3dmath.Vec3{X: xm, Y: y1, Z: zPeak}, Normal: nR, Color: tint},
		}
		uvs := []UV{
			{-2.75, 4.25}, {0.75, 4.25}, {0.75, -2.5}, {-2.75, -2.5},
			{0.75, 4.25}, {4.25, 4.25}, {4.25, -2.5}, {0.75, -2.5},
		}
		nuvs := []UV{
			{-1.5, 3.5}, {1.25, 3.5}, {1.25, -1.75}, {-1.5, -1.75},
			{1.25, 3.5}, {3.75, 3.5}, {3.75, -1.75}, {1.25, -1.75},
		}
		indices := []uint32{
			0, 1, 2, 0, 2, 3,
			4, 5, 6, 4, 6, 7,
		}
		g := Geometry{
			Vertices: verts,
			UV:       uvs,
			NormalUV: nuvs,
			Indices:  indices,
			Outline:  outline,
		}
		var err error
		g, err = GenerateTangents(g)
		check(t, err)
		return g
	}

	resolveMul := func(v float32, zeroFlag bool) float32 {
		if zeroFlag {
			return 0
		}
		if v == 0 {
			return 1
		}
		return v
	}

	var mergedParts []Geometry
	for i := range n {
		albedo1, err := NewTextureWithOptions(albedoImgs[i], TextureOptions{KeepCPU: true})
		check(t, err)
		norm1, err := NewNormalMapWithOptions(normalImgs[i], TextureOptions{KeepCPU: true})
		check(t, err)
		orm1, err := NewORMMapWithOptions(ormImgs[i], TextureOptions{KeepCPU: true})
		check(t, err)
		emit1, err := NewTextureWithOptions(emissiveImgs[i], TextureOptions{KeepCPU: true})
		check(t, err)

		st := styles[i]
		nMul := resolveMul(st.NormalStrength, st.NoNormal)
		oMul := resolveMul(st.OcclusionStrength, st.NoOcclusion)
		rMul := resolveMul(st.Roughness, st.NoRoughness)
		mMul := resolveMul(st.Metallic, st.NoMetallic)
		eMul := resolveMul(st.EmissionIntensity, st.NoEmission)

		normStyle := NormalStyle{Map: norm1, Strength: baseNormalStrength * nMul, Repeat: true}
		if nMul == 0 {
			normStyle = NormalStyle{}
		}
		pbrStyle := PBRStyle{
			Roughness:         baseRoughness * rMul,
			Metallic:          baseMetallic * mMul,
			ORMMap:            orm1,
			ORMRepeat:         true,
			OcclusionStrength: baseOccStrength * oMul,
			NoOcclusion:       oMul == 0,
		}
		emitStyle := EmissionStyle{
			Color:     color.RGBA{255, 240, 220, 255},
			Intensity: baseEmissiveIntensity * eMul,
			Map:       emit1,
			Repeat:    true,
		}
		if eMul == 0 {
			emitStyle = EmissionStyle{}
		}

		singleMat := &Material{
			Shading:   ShadePBR,
			Alpha:     alpha,
			Threshold: 0.5,
			Texture:   albedo1,
			Repeat:    true,
			Tint:      true,
			UV:        uvTransform,
			Normal:    normStyle,
			PBR:       pbrStyle,
			Emission:  emitStyle,
		}

		part := makeTilePanel(i)
		sepPart := part.Clone()
		sepPart.Material = singleMat
		_, err = sepScene.SetGeometry("surface-"+string(rune('a'+i)), sepPart)
		check(t, err)

		layPart := part.Clone()
		layPart.Material = layeredMat
		if i > 0 {
			// Leave i == 0 with nil Layer to exercise MergeGeometry mixing nil (layer 0) and explicit Layer slices!
			layPart.Layer = make([]uint16, len(layPart.Vertices))
			for v := range layPart.Layer {
				layPart.Layer[v] = uint16(i)
			}
		}
		mergedParts = append(mergedParts, layPart)
	}

	merged, err := MergeGeometry(mergedParts...)
	check(t, err)
	_, err = layScene.SetGeometry("tile", merged)
	check(t, err)

	cam := Camera{
		Projection: Perspective,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Z: 4.4}),
		FOV:        48,
	}
	return layeredSurfaceFixture{separateScene: sepScene, layeredScene: layScene, camera: cam}
}

// Drawing N tiling surfaces as one merged geometry with Geometry.Layer and one
// layered material produces the same pixels as N separate geometries with N
// single-layer materials while collapsing Frame.Stats().Batches from N to 1,
// and preserves SharedGeometry instancing, LOD tiers, normal rebuilding, and picking.
func TestLayeredMaterialEquivalenceAndSingleBatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		alpha   AlphaMode
		outline bool
	}{
		{name: "opaque_pbr_maps_and_scalars", alpha: AlphaOpaque, outline: false},
		{name: "cutout_and_crease_outlines", alpha: AlphaCutout, outline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := buildLayeredEquivalenceFixture(t, tc.alpha, tc.outline)
			const w, h = 160, 96
			fSep, err := fx.separateScene.StillFrame(fx.camera, w, h)
			check(t, err)
			fLay, err := fx.layeredScene.StillFrame(fx.camera, w, h)
			check(t, err)

			wantBatches := 4
			gotSepBatches := fSep.Stats().Batches
			gotLayBatches := fLay.Stats().Batches
			// Outline adds 1 outline pass batch per material group if outlined; without outline it is strictly 4 vs 1.
			if !tc.outline {
				if gotSepBatches != wantBatches || gotLayBatches != 1 {
					t.Fatalf("Stats.Batches: separate=%d (want %d), layered=%d (want 1)", gotSepBatches, wantBatches, gotLayBatches)
				}
			} else if gotLayBatches != 1 || gotSepBatches != wantBatches {
				t.Fatalf("Stats.Batches with outline: separate=%d (want %d), layered=%d (want 1)", gotSepBatches, wantBatches, gotLayBatches)
			}

			imgSep := softwareRender(fSep)
			imgLay := softwareRender(fLay)

			maxDiff := 0
			for y := range h {
				for x := range w {
					a, b := at(imgSep, x, y), at(imgLay, x, y)
					for _, d := range []int{
						int(a.R) - int(b.R),
						int(a.G) - int(b.G),
						int(a.B) - int(b.B),
						int(a.A) - int(b.A),
					} {
						if d < 0 {
							d = -d
						}
						if d > maxDiff {
							maxDiff = d
						}
					}
				}
			}
			// Software equivalence is exact down to every channel of every pixel.
			if maxDiff != 0 {
				t.Fatalf("layered software image differs from separate materials by %d LSB (want 0)", maxDiff)
			}

			// CPU picking on cutout layered triangles matches separate-material picking at every pixel grid sample!
			for py := 12; py < h-12; py += 8 {
				for px := 12; px < w-12; px += 10 {
					hitSep := fx.separateScene.Pick(fx.camera, fSep, float32(px)+0.5, float32(py)+0.5, 0)
					hitLay := fx.layeredScene.Pick(fx.camera, fLay, float32(px)+0.5, float32(py)+0.5, 0)
					if (hitSep != nil) != (hitLay != nil) {
						t.Fatalf("Pick(%d,%d) hit mismatch: separate=%v layered=%v", px, py, hitSep != nil, hitLay != nil)
					}
				}
			}
		})
	}

	// Verify SharedGeometry instancing, LOD tiers, and FlatNormals/SmoothNormals preserve Layer and draw as 1 batch.
	fx := buildLayeredEquivalenceFixture(t, AlphaOpaque, false)
	tileID, ok := fx.layeredScene.Find("tile")
	if !ok {
		t.Fatal("missing tile node")
	}
	f, err := fx.layeredScene.StillFrame(fx.camera, 64, 64)
	check(t, err)
	mergedGeom := f.Draws[0].Geometry.Clone()

	flat, err := FlatNormals(mergedGeom)
	check(t, err)
	if len(flat.Layer) != len(flat.Vertices) {
		t.Fatalf("FlatNormals dropped Layer: got %d, want %d", len(flat.Layer), len(flat.Vertices))
	}
	smooth, err := SmoothNormals(mergedGeom, 45)
	check(t, err)
	if len(smooth.Layer) != len(smooth.Vertices) {
		t.Fatalf("SmoothNormals dropped Layer: got %d, want %d", len(smooth.Layer), len(smooth.Vertices))
	}

	sg, err := NewSharedGeometry(mergedGeom)
	check(t, err)
	sInst := NewScene()
	n1, err := sInst.SetShared("inst-1", sg)
	check(t, err)
	n2, err := sInst.SetShared("inst-2", sg)
	check(t, err)
	check(t, sInst.SetTransform(n1, nt3dmath.Translation(nt3dmath.Vec3{Y: -1.1})))
	check(t, sInst.SetTransform(n2, nt3dmath.Translation(nt3dmath.Vec3{Y: 1.1})))
	fInst, err := sInst.StillFrame(fx.camera, 64, 64)
	check(t, err)
	if got := fInst.Stats().Batches; got != 1 {
		t.Fatalf("2 instances of layered SharedGeometry Stats.Batches = %d, want 1", got)
	}
	_ = tileID

	// LOD tiers with layered geometry validate and switch cleanly.
	sLOD := NewScene()
	lodNode, err := sLOD.Add(Root, "lod-tile")
	check(t, err)
	check(t, sLOD.SetLOD(lodNode, []LODLevel{
		{MaxDistance: 10, Geometry: mergedGeom},
		{MaxDistance: 50, Geometry: flat},
	}))
	fLOD, err := sLOD.StillFrame(fx.camera, 64, 64)
	check(t, err)
	if fLOD.Stats().Batches != 1 {
		t.Fatalf("LOD layered geometry Stats.Batches = %d, want 1", fLOD.Stats().Batches)
	}
}

// Each layer's mipmap chain is built and filtered independently: a far, steeply
// slanted surface reading layer 1 shows zero color bleed from layers 0 and 2.
func TestLayeredTextureMipmapsDoNotBleedAcrossLayers(t *testing.T) {
	green := solidLayerImage(64, 64, color.NRGBA{0, 255, 0, 255})
	magenta := patternLayerImage(64, 64, color.NRGBA{255, 0, 255, 255}, color.NRGBA{180, 0, 180, 255}, 2, 2)
	arr, err := NewTextureArray([]image.Image{green, magenta, green}, TextureOptions{})
	check(t, err)

	n := nt3dmath.Vec3{Y: 1}
	c := color.RGBA{255, 255, 255, 255}
	floor := Geometry{
		Material: &Material{Shading: ShadeUnlit, Texture: arr, Repeat: true},
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -20, Y: -1.2, Z: 2}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: 20, Y: -1.2, Z: 2}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: 20, Y: -1.2, Z: -80}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: -20, Y: -1.2, Z: -80}, Normal: n, Color: c},
		},
		UV:      []UV{{-12, 16}, {12, 16}, {12, -32}, {-12, -32}},
		Layer:   []uint16{1, 1, 1, 1},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{0, 0, 0, 255}})
	_, err = s.SetGeometry("floor", floor)
	check(t, err)

	cam := Camera{
		Projection: Perspective,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Y: 0.9, Z: 4}),
		FOV:        55,
	}
	f, err := s.StillFrame(cam, 128, 96)
	check(t, err)
	img := softwareRender(f)

	litPixels := 0
	for y := range 96 {
		for x := range 128 {
			px := at(img, x, y)
			if px.R == 0 && px.G == 0 && px.B == 0 {
				continue
			}
			litPixels++
			if px.G != 0 {
				t.Fatalf("pixel (%d,%d) = %v bled green from a neighboring layer", x, y, px)
			}
		}
	}
	if litPixels < 500 {
		t.Fatalf("slanted floor covered only %d pixels; camera missed surface", litPixels)
	}
}
