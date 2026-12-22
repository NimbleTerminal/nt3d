// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type syntheticCityOptions struct {
	gridBlocks     int // Number of 3x3-lot blocks along X and Y (e.g. 6 -> 36 tile blocks).
	subdivWall     int // Subdivisions along each facade floor band.
	withOccluders  bool
	withOutlines   bool
	withExtras     bool // Cutout signs, transparent canopies, and shared roof props.
	withSunShadows bool
}

type syntheticCityFixture struct {
	scene      *Scene
	streetCam  Camera
	flightCam  Camera
	turnCam    Camera
	highCam    Camera
	sharedProp *SharedGeometry
}

func makeCityLayerTextures(tb testing.TB) (*Texture, *LayerTable) {
	tb.Helper()
	const layers = 3
	const side = 16
	imgs := make([]image.Image, layers)
	palettes := [layers][2]color.NRGBA{
		{{R: 185, G: 165, B: 145, A: 255}, {R: 120, G: 105, B: 92, A: 255}},
		{{R: 140, G: 160, B: 182, A: 255}, {R: 78, G: 96, B: 118, A: 255}},
		{{R: 168, G: 122, B: 104, A: 255}, {R: 104, G: 72, B: 60, A: 255}},
	}
	for l := range layers {
		im := image.NewNRGBA(image.Rect(0, 0, side, side))
		for y := range side {
			for x := range side {
				c := palettes[l][0]
				if (x/4+y/4)%2 == 1 {
					c = palettes[l][1]
				}
				im.SetNRGBA(x, y, c)
			}
		}
		imgs[l] = im
	}
	tex, err := NewTextureArray(imgs, TextureOptions{})
	if err != nil {
		tb.Fatal(err)
	}
	lt, err := NewLayerTable([]LayerStyle{
		{Roughness: 0.85, OutlineColor: color.RGBA{R: 30, G: 26, B: 24, A: 255}, OutlineWidth: 1.5},
		{Roughness: 0.45, Metallic: 0.25, OutlineColor: color.RGBA{R: 20, G: 32, B: 46, A: 255}, OutlineWidth: 1.5},
		{Roughness: 0.75, NoOutline: true},
	})
	if err != nil {
		tb.Fatal(err)
	}
	return tex, lt
}

func makeCityCutoutTexture(tb testing.TB) *Texture {
	tb.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			a := uint8(255)
			if x >= 2 && x <= 5 && y >= 2 && y <= 5 {
				a = 0
			}
			im.SetNRGBA(x, y, color.NRGBA{R: 235, G: 185, B: 55, A: a})
		}
	}
	tex, err := NewTexture(im)
	if err != nil {
		tb.Fatal(err)
	}
	return tex
}

// appendExtrudedFootprintMesh appends a closed outward-facing prism with nx
// subdivisions per wall edge and floorBands vertical subdivisions so each
// building contributes realistic triangle density inside a merged tile mesh.
func appendExtrudedFootprintMesh(g *Geometry, footprint [][2]float32, z0, z1 float32, subdivX, floorBands int, layer uint16, col color.RGBA) {
	n := len(footprint)
	if subdivX < 1 {
		subdivX = 1
	}
	if floorBands < 1 {
		floorBands = 1
	}
	for e := range n {
		ax, ay := footprint[e][0], footprint[e][1]
		bx, by := footprint[(e+1)%n][0], footprint[(e+1)%n][1]
		dx, dy := bx-ax, by-ay
		// Outward normal for CCW XY footprint is (dy, -dx).
		nrm := nt3dmath.Vec3{X: dy, Y: -dx, Z: 0}.Normalize()
		for fb := range floorBands {
			fz0 := z0 + (z1-z0)*float32(fb)/float32(floorBands)
			fz1 := z0 + (z1-z0)*float32(fb+1)/float32(floorBands)
			v0 := float32(fb)
			v1 := float32(fb + 1)
			for sx := range subdivX {
				t0 := float32(sx) / float32(subdivX)
				t1 := float32(sx+1) / float32(subdivX)
				x0, y0 := ax+dx*t0, ay+dy*t0
				x1, y1 := ax+dx*t1, ay+dy*t1
				base := uint32(len(g.Vertices))
				g.Vertices = append(g.Vertices,
					Vertex{Position: nt3dmath.Vec3{X: x0, Y: y0, Z: fz0}, Normal: nrm, Color: col},
					Vertex{Position: nt3dmath.Vec3{X: x1, Y: y1, Z: fz0}, Normal: nrm, Color: col},
					Vertex{Position: nt3dmath.Vec3{X: x1, Y: y1, Z: fz1}, Normal: nrm, Color: col},
					Vertex{Position: nt3dmath.Vec3{X: x0, Y: y0, Z: fz1}, Normal: nrm, Color: col},
				)
				g.UV = append(g.UV,
					UV{U: t0 * 2, V: v0},
					UV{U: t1 * 2, V: v0},
					UV{U: t1 * 2, V: v1},
					UV{U: t0 * 2, V: v1},
				)
				g.Layer = append(g.Layer, layer, layer, layer, layer)
				g.Indices = append(g.Indices, base, base+1, base+2, base, base+2, base+3)
			}
		}
	}
	// Flat roof fan (CCW from above, normal +Z) and bottom cap (normal -Z).
	roofBase := uint32(len(g.Vertices))
	up := nt3dmath.Vec3{Z: 1}
	for _, p := range footprint {
		g.Vertices = append(g.Vertices, Vertex{Position: nt3dmath.Vec3{X: p[0], Y: p[1], Z: z1}, Normal: up, Color: col})
		g.UV = append(g.UV, UV{U: p[0] * 0.05, V: p[1] * 0.05})
		g.Layer = append(g.Layer, layer)
	}
	for i := 1; i+1 < n; i++ {
		g.Indices = append(g.Indices, roofBase, roofBase+uint32(i), roofBase+uint32(i+1))
	}
	botBase := uint32(len(g.Vertices))
	down := nt3dmath.Vec3{Z: -1}
	for _, p := range footprint {
		g.Vertices = append(g.Vertices, Vertex{Position: nt3dmath.Vec3{X: p[0], Y: p[1], Z: z0}, Normal: down, Color: col})
		g.UV = append(g.UV, UV{U: p[0] * 0.05, V: p[1] * 0.05})
		g.Layer = append(g.Layer, layer)
	}
	for i := 1; i+1 < n; i++ {
		g.Indices = append(g.Indices, botBase, botBase+uint32(i+1), botBase+uint32(i))
	}
}

// buildSyntheticCity constructs a generic dense urban district of multi-building
// merged tiles separated by 26 m avenues (centered on x, y = 0, ±140, ±280, ...)
// and inner alleys, with deterministic building heights (42 m to 145 m) and both
// Box and octagonal convex Footprint prism occluders.
func buildSyntheticCity(tb testing.TB, opts syntheticCityOptions) syntheticCityFixture {
	tb.Helper()
	if opts.gridBlocks < 2 {
		opts.gridBlocks = 6
	}
	if opts.subdivWall < 1 {
		opts.subdivWall = 3
	}
	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 155, G: 185, B: 220, A: 255}
	look.Lighting = Lighting{
		Ambient: Ambient{
			Sky:    color.RGBA{R: 110, G: 125, B: 145, A: 255},
			Ground: color.RGBA{R: 48, G: 46, B: 44, A: 255},
		},
		Lights: []Light{
			{
				Kind:      DirectionalLight,
				Direction: nt3dmath.Vec3{X: 0.45, Y: 0.35, Z: 0.82},
				Color:     color.RGBA{R: 255, G: 246, B: 232, A: 255},
				Intensity: 1.15,
				Shadows:   opts.withSunShadows,
			},
		},
	}
	s.SetLook(look)

	arrayTex, layerTable := makeCityLayerTextures(tb)
	tileMat := &Material{
		Shading: ShadePBR,
		Texture: arrayTex,
		Repeat:  true,
		Layers:  layerTable,
		PBR:     PBRStyle{Roughness: 0.75},
	}
	var tileOutline OutlineStyle
	if opts.withOutlines {
		tileOutline = OutlineStyle{Width: 1.5, Color: color.RGBA{R: 24, G: 22, B: 20, A: 255}, Crease: 42}
	}

	const blockPitch = float32(140.0) // 26 m avenues between 114 m blocks (x in [13..127] mod 140)
	halfSpan := float32(opts.gridBlocks) * blockPitch * 0.5

	// Ground plane spanning the district.
	ground, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: halfSpan*2 + 200, Y: halfSpan*2 + 200, Z: 2},
		Color:    color.RGBA{R: 72, G: 74, B: 78, A: 255},
		Material: &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.92}},
	})
	if err != nil {
		tb.Fatal(err)
	}
	groundID, err := s.SetGeometry("ground", ground)
	if err != nil {
		tb.Fatal(err)
	}
	if err := s.SetTransform(groundID, nt3dmath.Translation(nt3dmath.Vec3{Z: -1})); err != nil {
		tb.Fatal(err)
	}

	var sharedProp *SharedGeometry
	var cutTex *Texture
	if opts.withExtras {
		cutTex = makeCityCutoutTexture(tb)
		propMesh, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 3.5, Y: 3.5, Z: 4.0},
			Color:    color.RGBA{R: 165, G: 170, B: 178, A: 255},
			Material: &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.6}},
		})
		if err != nil {
			tb.Fatal(err)
		}
		var propBox nt3dmath.AABB
		propBox.Include(nt3dmath.Vec3{X: -1.75, Y: -1.75, Z: -2.0})
		propBox.Include(nt3dmath.Vec3{X: 1.75, Y: 1.75, Z: 2.0})
		if opts.withOccluders {
			propMesh.Occluders = []Occluder{{Box: propBox}}
		}
		sharedProp, err = NewSharedGeometry(propMesh)
		if err != nil {
			tb.Fatal(err)
		}
	}

	for gy := range opts.gridBlocks {
		for gx := range opts.gridBlocks {
			bx0 := -halfSpan + float32(gx)*blockPitch + 13.0 // Leave 26 m avenues at multiples of 140 (including x=0, y=0).
			by0 := -halfSpan + float32(gy)*blockPitch + 13.0

			// Split each block into 2 merged tile draws (west & east halves, 4-5 buildings each)
			// spanning ~114 m in Y so whole-tile bounds stay huge while sub-node clusters separate buildings.
			for half := range 2 {
				tile := Geometry{
					Material: tileMat,
					Outline:  tileOutline,
				}
				for ly := range 3 {
					lxStart, lxEnd := 0, 2
					if half == 1 {
						lxStart, lxEnd = 2, 3
					}
					for lx := lxStart; lx < lxEnd; lx++ {
						seed := uint32(gx*73 + gy*137 + lx*19 + ly*31 + 11)
						lotX0 := bx0 + float32(lx)*39.0
						lotY0 := by0 + float32(ly)*39.0
						w := float32(30.0 + float32(seed%4))
						d := float32(30.0 + float32((seed>>3)%4))
						h := float32(46.0 + float32((seed*17)%96))
						layer := uint16((int(seed) + lx + ly) % 3)
						floors := max(4, int(h/10.0))

						if (gx+gy+lx+ly)%3 == 1 {
							// Chamfered octagon prism building -> convex Footprint occluder.
							cx, cy := lotX0+w*0.5, lotY0+d*0.5
							rx, ry := w*0.48, d*0.48
							chX, chY := rx*0.32, ry*0.32
							fp := [][2]float32{
								{cx - rx + chX, cy - ry},
								{cx + rx - chX, cy - ry},
								{cx + rx, cy - ry + chY},
								{cx + rx, cy + ry - chY},
								{cx + rx - chX, cy + ry},
								{cx - rx + chX, cy + ry},
								{cx - rx, cy + ry - chY},
								{cx - rx, cy - ry + chY},
							}
							appendExtrudedFootprintMesh(&tile, fp, 0, h, opts.subdivWall, floors, layer, color.RGBA{R: 255, G: 255, B: 255, A: 255})
							if opts.withOccluders {
								tile.Occluders = append(tile.Occluders, Occluder{
									Footprint: fp,
									MinZ:      0,
									MaxZ:      h,
								})
							}
						} else {
							// Rectangular tower -> Box occluder (inset 0 so exact on walls).
							fp := [][2]float32{
								{lotX0, lotY0},
								{lotX0 + w, lotY0},
								{lotX0 + w, lotY0 + d},
								{lotX0, lotY0 + d},
							}
							appendExtrudedFootprintMesh(&tile, fp, 0, h, opts.subdivWall, floors, layer, color.RGBA{R: 255, G: 255, B: 255, A: 255})
							if opts.withOccluders {
								var box nt3dmath.AABB
								box.Include(nt3dmath.Vec3{X: lotX0, Y: lotY0, Z: 0})
								box.Include(nt3dmath.Vec3{X: lotX0 + w, Y: lotY0 + d, Z: h})
								tile.Occluders = append(tile.Occluders, Occluder{Box: box})
							}
							// Penthouse tier on taller rectangular towers.
							if h > 80 {
								pw, pd, ph := w*0.56, d*0.56, float32(14.0)
								px0, py0 := lotX0+(w-pw)*0.5, lotY0+(d-pd)*0.5
								pfp := [][2]float32{
									{px0, py0},
									{px0 + pw, py0},
									{px0 + pw, py0 + pd},
									{px0, py0 + pd},
								}
								appendExtrudedFootprintMesh(&tile, pfp, h, h+ph, max(1, opts.subdivWall-1), 2, (layer+1)%3, color.RGBA{R: 255, G: 255, B: 255, A: 255})
								if opts.withOccluders {
									var pbox nt3dmath.AABB
									pbox.Include(nt3dmath.Vec3{X: px0, Y: py0, Z: h})
									pbox.Include(nt3dmath.Vec3{X: px0 + pw, Y: py0 + pd, Z: h + ph})
									tile.Occluders = append(tile.Occluders, Occluder{Box: pbox})
								}
							}
						}

						if opts.withExtras && lx == 0 && ly == 1 {
							propName := fmt.Sprintf("prop-%d-%d-%d", gx, gy, half)
							pid, err := s.SetShared(propName, sharedProp)
							if err != nil {
								tb.Fatal(err)
							}
							if err := s.SetTransform(pid, nt3dmath.Translation(nt3dmath.Vec3{
								X: lotX0 + w*0.5,
								Y: lotY0 + d*0.5,
								Z: h + 2.0,
							})); err != nil {
								tb.Fatal(err)
							}
						}
					}
				}
				tile.Bounds = GeometryBounds(tile)
				name := fmt.Sprintf("tile-%d-%d-%d", gx, gy, half)
				if _, err := s.SetGeometry(name, tile); err != nil {
					tb.Fatal(err)
				}
			}

			if opts.withExtras && (gx+gy)%2 == 0 {
				// Cutout street banner overhanging the avenue sidewalk — must never occlude!
				sign := Geometry{
					Vertices: []Vertex{
						{Position: nt3dmath.Vec3{X: bx0 - 3.5, Y: by0 + 18, Z: 9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
						{Position: nt3dmath.Vec3{X: bx0 - 0.5, Y: by0 + 18, Z: 9}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
						{Position: nt3dmath.Vec3{X: bx0 - 0.5, Y: by0 + 18, Z: 15}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
						{Position: nt3dmath.Vec3{X: bx0 - 3.5, Y: by0 + 18, Z: 15}, Normal: nt3dmath.Vec3{Y: -1}, Color: white},
					},
					UV:      []UV{{U: 0, V: 1}, {U: 1, V: 1}, {U: 1, V: 0}, {U: 0, V: 0}},
					Indices: []uint32{0, 1, 2, 0, 2, 3},
					Material: &Material{
						Shading:     ShadePBR,
						Alpha:       AlphaCutout,
						Texture:     cutTex,
						DoubleSided: true,
					},
				}
				if _, err := s.SetGeometry(fmt.Sprintf("sign-%d-%d", gx, gy), sign); err != nil {
					tb.Fatal(err)
				}

				// Transparent glass canopy over sidewalk — must never occlude!
				glass, err := BuildCuboid(Cuboid{
					Size:  nt3dmath.Vec3{X: 3.0, Y: 8.0, Z: 0.4},
					Color: color.RGBA{R: 120, G: 205, B: 235, A: 110},
					Material: &Material{
						Shading: ShadePBR,
						Alpha:   AlphaTransparent,
						PBR:     PBRStyle{Roughness: 0.15},
					},
				})
				if err != nil {
					tb.Fatal(err)
				}
				gid, err := s.SetGeometry(fmt.Sprintf("canopy-%d-%d", gx, gy), glass)
				if err != nil {
					tb.Fatal(err)
				}
				if err := s.SetTransform(gid, nt3dmath.Translation(nt3dmath.Vec3{X: bx0 - 1.6, Y: by0 + 10, Z: 6.5})); err != nil {
					tb.Fatal(err)
				}
			}
		}
	}

	// Avenue x = 0 is a clear 26 m corridor (buildings start at x = ±13); turning slightly
	// off-axis (Azimuth 78°) looks diagonally across near avenue walls hiding 5+ blocks behind.
	streetCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 18, Y: -15, Z: 20},
		Distance:   60,
		Azimuth:    -78, // Eye near (-4.5, -73.7, 17.9) looking northeast across near avenue facades.
		Elevation:  -2,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}
	// Low flight 70 m up looking obliquely across blocks (the downstream 70 m profile).
	flightCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 45, Y: 35, Z: 28},
		Distance:   120,
		Azimuth:    -64, // Eye at ~70 m altitude over avenue intersection looking obliquely across towers.
		Elevation:  20.5,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}
	// Mid-street intersection turn camera (50 m up).
	turnCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: -35, Y: 22, Z: 24},
		Distance:   95,
		Azimuth:    -152,
		Elevation:  16,
		FOV:        55,
		Near:       0.5,
		Far:        2500,
	}
	// High wide view 1,700 m up seeing the entire district with nothing occluding.
	highCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 0, Y: 0, Z: 20},
		Distance:   1850,
		Azimuth:    -55,
		Elevation:  68,
		FOV:        55,
		Near:       2.0,
		Far:        5000,
	}
	return syntheticCityFixture{
		scene:      s,
		streetCam:  streetCam,
		flightCam:  flightCam,
		turnCam:    turnCam,
		highCam:    highCam,
		sharedProp: sharedProp,
	}
}

func countDiffPixels(a, b image.Image) (diffPx int, maxDelta int) {
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ca, cb := at(a, x, y), at(b, x, y)
			if ca != cb {
				diffPx++
				dr := int(ca.R) - int(cb.R)
				if dr < 0 {
					dr = -dr
				}
				dg := int(ca.G) - int(cb.G)
				if dg < 0 {
					dg = -dg
				}
				db := int(ca.B) - int(cb.B)
				if db < 0 {
					db = -db
				}
				da := int(ca.A) - int(cb.A)
				if da < 0 {
					da = -da
				}
				d := max(dr, dg, db, da)
				if d > maxDelta {
					maxDelta = d
				}
			}
		}
	}
	return diffPx, maxDelta
}

// FrameOptions.Occlude is opt-in and off by default: Scene.Frame, StillFrame,
// and FrameInto without Occlude keep all existing draws, stats, and renders unchanged.
func TestOcclusionOffByDefault(t *testing.T) {
	city := buildSyntheticCity(t, syntheticCityOptions{
		gridBlocks:    4,
		subdivWall:    2,
		withOccluders: true,
	})
	const w, h = 160, 96
	fPlain, err := city.scene.StillFrame(city.streetCam, w, h)
	check(t, err)
	fPruned, err := city.scene.StillFrameInto(nil, city.streetCam, w, h, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
	})
	check(t, err)

	if fPlain.Occluded() != 0 || fPruned.Occluded() != 0 {
		t.Fatalf("Occluded() with Occlude false = (%d, %d), want (0, 0)", fPlain.Occluded(), fPruned.Occluded())
	}
	for name, st := range map[string]FrameStats{"StillFrame": fPlain.Stats(), "StillFrameInto": fPruned.Stats()} {
		if st.OcclusionTested != 0 || st.OccludedDraws != 0 || st.OccludedClusters != 0 || st.OccludedTriangles != 0 {
			t.Fatalf("%s with Occlude false reported non-zero occlusion stats: %+v", name, st)
		}
	}
	if !sameImage(softwareRender(fPlain), softwareRender(fPruned)) {
		t.Fatal("StillFrameInto without Occlude differed from StillFrame")
	}
}

// Geometry.Validate, Scene.ApplyMaterial, Clone, TransformGeometry, MergeGeometry,
// and Clip enforce convex finite occluders and forbid occluders on cutout,
// transparent, transmissive, and holdout materials.
func TestOccluderValidationAndGeometryOps(t *testing.T) {
	cube, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 4, Y: 6, Z: 10},
		Color:    white,
		Material: &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.5}},
	})
	check(t, err)
	var validBox nt3dmath.AABB
	validBox.Include(nt3dmath.Vec3{X: -2, Y: -3, Z: -5})
	validBox.Include(nt3dmath.Vec3{X: 2, Y: 3, Z: 5})
	validPrism := Occluder{
		Footprint: [][2]float32{{-2, -3}, {2, -3}, {2, 3}, {-2, 3}},
		MinZ:      -5,
		MaxZ:      5,
	}
	validCWPrism := Occluder{
		Footprint: [][2]float32{{-2, 3}, {2, 3}, {2, -3}, {-2, -3}},
		MinZ:      -5,
		MaxZ:      5,
	}

	gValid := cube.Clone()
	gValid.Occluders = []Occluder{{Box: validBox}, validPrism, validCWPrism}
	check(t, gValid.Validate())

	// Non-opaque materials cannot carry occluders.
	cutTex := makeCityCutoutTexture(t)
	uvCube := gValid.Clone()
	uvCube.UV = make([]UV, len(uvCube.Vertices))
	badMaterials := []*Material{
		{Shading: ShadePBR, Alpha: AlphaCutout, Texture: cutTex},
		{Shading: ShadePBR, Alpha: AlphaEdgeOn, Texture: cutTex},
		{Shading: ShadePBR, Alpha: AlphaTransparent},
		{Shading: ShadeUnlit, Alpha: AlphaHoldout},
		{Shading: ShadePBR, Transmission: TransmissionStyle{Amount: 0.5}},
	}
	for i, badMat := range badMaterials {
		cand := uvCube.Clone()
		cand.Material = badMat
		if err := cand.Validate(); err == nil {
			t.Fatalf("bad material %d with Occluders unexpectedly passed Validate", i)
		}
	}

	// Scene.ApplyMaterial must also reject switching a stored occluder-bearing mesh to transparent/cutout.
	s := NewScene()
	id, err := s.SetGeometry("tower", uvCube)
	check(t, err)
	for i, badMat := range badMaterials {
		if err := s.ApplyMaterial(id, badMat); err == nil {
			t.Fatalf("ApplyMaterial(%d) onto occluder-bearing node unexpectedly succeeded", i)
		}
	}

	// Malformed occluders fail Validate.
	var invertedBox nt3dmath.AABB
	invertedBox.Min = nt3dmath.Vec3{X: 2, Y: 0, Z: 0}
	invertedBox.Max = nt3dmath.Vec3{X: 1, Y: 1, Z: 1}
	nan := float32(math.NaN())
	badOccluders := []Occluder{
		{}, // Neither Box nor Footprint.
		{Box: invertedBox},
		{Box: validBox, Footprint: [][2]float32{{0, 0}, {1, 0}, {0, 1}}},                    // Both Box and Footprint set.
		{Footprint: [][2]float32{{0, 0}, {1, 0}}, MinZ: 0, MaxZ: 5},                         // Fewer than 3 vertices.
		{Footprint: [][2]float32{{0, 0}, {1, 0}, {2, 0}}, MinZ: 0, MaxZ: 5},                 // Collinear zero-area footprint.
		{Footprint: [][2]float32{{0, 0}, {4, 0}, {1, 1}, {4, 4}, {0, 4}}, MinZ: 0, MaxZ: 5}, // Concave L/dart polygon.
		{Footprint: [][2]float32{{0, 0}, {2, 0}, {1, 2}}, MinZ: 6, MaxZ: 5},                 // MaxZ < MinZ.
		{Footprint: [][2]float32{{0, 0}, {nan, 0}, {1, 2}}, MinZ: 0, MaxZ: 5},               // NaN coordinate.
	}
	for i, bad := range badOccluders {
		cand := cube.Clone()
		cand.Occluders = []Occluder{bad}
		if err := cand.Validate(); err == nil {
			t.Fatalf("malformed occluder %d (%+v) unexpectedly passed Validate", i, bad)
		}
	}

	// Clone deep-copies Footprint slices.
	cloned := gValid.Clone()
	cloned.Occluders[1].Footprint[0][0] = 99
	if gValid.Occluders[1].Footprint[0][0] == 99 {
		t.Fatal("editing cloned Occluder.Footprint mutated original Geometry")
	}

	// TransformGeometry translates/scales boxes, converts Z-rotated boxes into convex footprints,
	// and conservatively drops occluders under Z-tilting rotations.
	yaw := nt3dmath.Translation(nt3dmath.Vec3{X: 20, Y: -10, Z: 5}).Mul(nt3dmath.RotationZ(0.6))
	rotated, err := TransformGeometry(gValid, yaw)
	check(t, err)
	if len(rotated.Occluders) != len(gValid.Occluders) {
		t.Fatalf("Z-rotated TransformGeometry kept %d occluders, want %d", len(rotated.Occluders), len(gValid.Occluders))
	}
	if len(rotated.Occluders[0].Footprint) != 4 || rotated.Occluders[0].MinZ != 0 || rotated.Occluders[0].MaxZ != 10 {
		t.Fatalf("Z-rotated box occluder did not convert to [0,10] 4-corner footprint: %+v", rotated.Occluders[0])
	}

	tilted, err := TransformGeometry(gValid, nt3dmath.RotationX(0.5))
	check(t, err)
	if len(tilted.Occluders) != 0 {
		t.Fatalf("X-tilted TransformGeometry kept %d occluders, want conservative drop (0)", len(tilted.Occluders))
	}

	// MergeGeometry concatenates occluders from merged building meshes.
	merged, err := MergeGeometry(gValid, rotated)
	check(t, err)
	if len(merged.Occluders) != len(gValid.Occluders)+len(rotated.Occluders) {
		t.Fatalf("MergeGeometry kept %d occluders, want %d", len(merged.Occluders), len(gValid.Occluders)+len(rotated.Occluders))
	}

	// Clip conservatively drops occluders when clipping cuts into Geometry.Bounds.
	var halfClip nt3dmath.AABB
	halfClip.Include(nt3dmath.Vec3{X: -10, Y: -10, Z: 0})
	halfClip.Include(nt3dmath.Vec3{X: 10, Y: 10, Z: 10})
	clipped, err := Clip(gValid, halfClip)
	check(t, err)
	if len(clipped.Occluders) != 0 {
		t.Fatalf("partial Clip kept %d occluders, want conservative drop (0)", len(clipped.Occluders))
	}
}

// Street-level and 70 m low-flight views in a dense synthetic city render
// pixel-for-pixel identically in software with Occlude on and off while
// removing more than half the frustum triangles, preserving StillFrameInto
// determinism, and allocating zero heap memory in steady state when reusing
// []Draw and OcclusionScratch.
func TestOcclusionCityStreetExactParityAndSavings(t *testing.T) {
	for _, withOccShapes := range []bool{true, false} {
		modeName := "coarse-occluders"
		if !withOccShapes {
			modeName = "auto-mesh-occluders"
		}
		t.Run(modeName, func(t *testing.T) {
			city := buildSyntheticCity(t, syntheticCityOptions{
				gridBlocks:     6,
				subdivWall:     3,
				withOccluders:  withOccShapes,
				withOutlines:   true,
				withExtras:     true,
				withSunShadows: false,
			})
			const w, h = 256, 144

			views := []struct {
				name       string
				cam        Camera
				minSavePct float64
			}{
				{name: "street-18m", cam: city.streetCam, minSavePct: 50.0},
				{name: "low-flight-70m", cam: city.flightCam, minSavePct: 50.0},
				{name: "intersection-50m", cam: city.turnCam, minSavePct: 45.0},
			}
			if !withOccShapes {
				// Automatic mesh-cluster mode has no caller volumes and still must save substantial triangles with 0 pixel diffs.
				views[0].minSavePct = 40.0
				views[1].minSavePct = 30.0
				views[2].minSavePct = 35.0
			}

			var scratch OcclusionScratch
			var draws []Draw
			for _, tc := range views {
				fOff, err := city.scene.StillFrameInto(nil, tc.cam, w, h, FrameOptions{
					SkipHidden: true,
					SkipCulled: true,
					Occlude:    false,
				})
				check(t, err)
				fOn, err := city.scene.StillFrameInto(draws[:0], tc.cam, w, h, FrameOptions{
					SkipHidden:       true,
					SkipCulled:       true,
					Occlude:          true,
					OcclusionScratch: &scratch,
				})
				check(t, err)
				draws = fOn.Draws

				stOff := fOff.Stats()
				stOn := fOn.Stats()

				if stOn.Triangles+stOn.OccludedTriangles != stOff.Triangles {
					t.Fatalf("%s: Triangles (%d) + OccludedTriangles (%d) != unoccluded Triangles (%d)",
						tc.name, stOn.Triangles, stOn.OccludedTriangles, stOff.Triangles)
				}
				if stOn.DrawnInstances+stOn.OccludedDraws != stOff.DrawnInstances {
					t.Fatalf("%s: DrawnInstances (%d) + OccludedDraws (%d) != unoccluded DrawnInstances (%d)",
						tc.name, stOn.DrawnInstances, stOn.OccludedDraws, stOff.DrawnInstances)
				}
				if fOn.Occluded() != stOn.OccludedDraws {
					t.Fatalf("%s: Frame.Occluded() = %d, Stats().OccludedDraws = %d", tc.name, fOn.Occluded(), stOn.OccludedDraws)
				}
				if stOn.OcclusionTested == 0 || stOn.OccludedClusters == 0 {
					t.Fatalf("%s: expected positive OcclusionTested and OccludedClusters, got %+v", tc.name, stOn)
				}

				savedPct := 100.0 * float64(stOn.OccludedTriangles) / float64(max(1, stOff.Triangles))
				if savedPct < tc.minSavePct {
					t.Fatalf("%s: occlusion removed %.1f%% of triangles (%d / %d), want >= %.1f%%",
						tc.name, savedPct, stOn.OccludedTriangles, stOff.Triangles, tc.minSavePct)
				}

				imgOff := softwareRender(fOff)
				imgOn := softwareRender(fOn)
				if diffPx, maxDelta := countDiffPixels(imgOff, imgOn); diffPx != 0 {
					t.Fatalf("%s: Occlude true differed from Occlude false at %d pixels (max channel delta %d)",
						tc.name, diffPx, maxDelta)
				}

				// StillFrameInto determinism: a fresh call without reused scratch gives the exact same picture and stats.
				fOnFresh, err := city.scene.StillFrameInto(nil, tc.cam, w, h, FrameOptions{
					SkipHidden: true,
					SkipCulled: true,
					Occlude:    true,
				})
				check(t, err)
				if fOnFresh.Stats() != stOn {
					t.Fatalf("%s: StillFrameInto stats not deterministic: reused=%+v fresh=%+v", tc.name, stOn, fOnFresh.Stats())
				}
				if !sameImage(imgOn, softwareRender(fOnFresh)) {
					t.Fatalf("%s: StillFrameInto image not deterministic across fresh vs reused OcclusionScratch", tc.name)
				}
			}

			// Steady-state zero-allocation check on unlit FrameInto with reused Draws and OcclusionScratch.
			unlitLook := city.scene.Look()
			unlitLook.Lighting.Lights = nil
			city.scene.SetLook(unlitLook)
			var steadyDraws []Draw
			var steadyScratch OcclusionScratch
			fWarm, err := city.scene.FrameInto(steadyDraws, city.streetCam, w, h, FrameOptions{
				SkipHidden:       true,
				SkipCulled:       true,
				Occlude:          true,
				OcclusionScratch: &steadyScratch,
			})
			check(t, err)
			steadyDraws = fWarm.Draws
			allocs := testing.AllocsPerRun(20, func() {
				f, err := city.scene.FrameInto(steadyDraws[:0], city.streetCam, w, h, FrameOptions{
					SkipHidden:       true,
					SkipCulled:       true,
					Occlude:          true,
					OcclusionScratch: &steadyScratch,
				})
				if err != nil {
					t.Fatal(err)
				}
				steadyDraws = f.Draws
			})
			if allocs != 0 {
				t.Fatalf("steady-state FrameInto with Occlude + OcclusionScratch allocated %.1f allocs/op, want 0", allocs)
			}
		})
	}
}

// High wide views (1,700 m up) where nothing occludes render identically and
// early-out within a tiny CPU budget (< 2.5 ms even under -race; ~5-30 us normally).
func TestOcclusionHighWideViewBudget(t *testing.T) {
	city := buildSyntheticCity(t, syntheticCityOptions{
		gridBlocks:    6,
		subdivWall:    3,
		withOccluders: true,
	})
	const w, h = 256, 144

	fOff, err := city.scene.StillFrameInto(nil, city.highCam, w, h, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
		Occlude:    false,
	})
	check(t, err)

	var scratch OcclusionScratch
	var draws []Draw
	fWarm, err := city.scene.FrameInto(draws, city.highCam, w, h, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	draws = fWarm.Draws

	// Measure incremental cost of Occlude: true vs Occlude: false over 30 iterations.
	const iters = 30
	t0 := time.Now()
	for range iters {
		f, err := city.scene.FrameInto(draws[:0], city.highCam, w, h, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		check(t, err)
		draws = f.Draws
	}
	basePerFrame := time.Since(t0) / iters

	t1 := time.Now()
	for range iters {
		f, err := city.scene.FrameInto(draws[:0], city.highCam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		check(t, err)
		draws = f.Draws
	}
	occPerFrame := time.Since(t1) / iters
	overhead := occPerFrame - basePerFrame
	if overhead > 2500*time.Microsecond {
		t.Fatalf("1,700 m high-view occlusion overhead = %v (occ=%v, base=%v), exceeds 2.5 ms budget",
			overhead, occPerFrame, basePerFrame)
	}

	fOn, err := city.scene.StillFrameInto(nil, city.highCam, w, h, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	if !sameImage(softwareRender(fOff), softwareRender(fOn)) {
		t.Fatal("1,700 m high-view image differed with Occlude enabled")
	}
}

// A fast self-flying drone moving at 240 m/s (8 m per 30 Hz step) down a street
// canyon, rounding a sharp 90-degree intersection corner, and cutting instantly
// to another district shows zero disocclusion holes or pop-in on every frame.
func TestOcclusionFastCameraPathAndCut(t *testing.T) {
	city := buildSyntheticCity(t, syntheticCityOptions{
		gridBlocks:    6,
		subdivWall:    2,
		withOccluders: true,
		withOutlines:  true,
		withExtras:    true,
	})
	const w, h = 192, 108

	// Construct a 14-frame path:
	//   Frames 0..5: 240 m/s flight north along avenue x = 0 (8 m/step at 30 Hz), glancing across side streets.
	//   Frames 6..9: sharp 90-degree right turn into cross-avenue y = 0 at 240 m/s (25 deg/step yaw + 8 m translation).
	//   Frame 10:    instant cut to avenue x = 140 looking southwest at 65 m altitude.
	//   Frames 11..13: steep dive from 65 m down to 16 m at 240 m/s.
	var poses []Camera
	for step := range 6 {
		y := -110.0 + float32(step)*8.0
		poses = append(poses, Camera{
			Projection: Perspective,
			Target:     nt3dmath.Vec3{X: 12, Y: y + 55, Z: 18},
			Distance:   56,
			Azimuth:    -78,
			Elevation:  -1.5,
			FOV:        60,
			Near:       0.5,
			Far:        2200,
		})
	}
	for step := range 4 {
		az := -78.0 - float64(step+1)*24.0
		x := float32(step+1) * 8.0
		poses = append(poses, Camera{
			Projection: Perspective,
			Target:     nt3dmath.Vec3{X: x + 45, Y: 4, Z: 19},
			Distance:   48,
			Azimuth:    az,
			Elevation:  1.0,
			FOV:        60,
			Near:       0.5,
			Far:        2200,
		})
	}
	// Instant camera cut + dive.
	for step := range 4 {
		z := float32(55.0 - float32(step)*12.0)
		poses = append(poses, Camera{
			Projection: Perspective,
			Target:     nt3dmath.Vec3{X: 115, Y: 95 - float32(step)*8.0, Z: z * 0.45},
			Distance:   72,
			Azimuth:    128,
			Elevation:  14 - float64(step)*3.5,
			FOV:        58,
			Near:       0.5,
			Far:        2200,
		})
	}

	var draws []Draw
	var scratch OcclusionScratch
	totalOccludedTris := 0
	for idx, cam := range poses {
		fOff, err := city.scene.FrameInto(nil, cam, w, h, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		check(t, err)
		fOn, err := city.scene.FrameInto(draws[:0], cam, w, h, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		check(t, err)
		draws = fOn.Draws
		totalOccludedTris += fOn.Stats().OccludedTriangles

		imgOff := softwareRender(fOff)
		imgOn := softwareRender(fOn)
		if diffPx, maxDelta := countDiffPixels(imgOff, imgOn); diffPx != 0 {
			t.Fatalf("frame %d along 240 m/s path/cut differed at %d pixels (max delta %d)", idx, diffPx, maxDelta)
		}
	}
	if totalOccludedTris == 0 {
		t.Fatal("expected triangles to be occluded along 240 m/s street path")
	}
}

// A tall tower completely hidden from the camera behind a near street wall
// still casts its directional, spot, or point shadow onto the visible street,
// while downwind hidden geometry does not perturb fitShadow.
func TestOcclusionPreservesShadowFromOccludedTallCaster(t *testing.T) {
	buildShadowScene := func(light Light) (*Scene, Camera) {
		s := NewScene()
		look := DefaultLook()
		look.Background = color.RGBA{R: 130, G: 155, B: 190, A: 255}
		look.Lighting = Lighting{
			Ambient: Ambient{
				Sky:    color.RGBA{R: 70, G: 80, B: 95, A: 255},
				Ground: color.RGBA{R: 35, G: 35, B: 38, A: 255},
			},
			Lights: []Light{light},
		}
		s.SetLook(look)

		mat := &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.8}}
		// Street ground plane visible in front of the near wall.
		street, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 120, Y: 120, Z: 1},
			Color:    color.RGBA{R: 205, G: 202, B: 195, A: 255},
			Material: mat,
		})
		check(t, err)
		gid, err := s.SetGeometry("street", street)
		check(t, err)
		check(t, s.SetTransform(gid, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.5})))

		// Near street wall at Y = 0 (X in [-5, +19], Z in [0, 18]) blocking everything behind Y > 2 on the right
		// while leaving the left plaza (X < -5) open to receive the hidden tall tower's diagonal shadow.
		wall, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 24, Y: 3, Z: 18},
			Color:    color.RGBA{R: 175, G: 150, B: 132, A: 255},
			Material: mat,
		})
		check(t, err)
		var wallOcc nt3dmath.AABB
		wallOcc.Include(nt3dmath.Vec3{X: -12, Y: -1.5, Z: -9})
		wallOcc.Include(nt3dmath.Vec3{X: 12, Y: 1.5, Z: 9})
		wall.Occluders = []Occluder{{Box: wallOcc}}
		wid, err := s.SetGeometry("near-wall", wall)
		check(t, err)
		check(t, s.SetTransform(wid, nt3dmath.Translation(nt3dmath.Vec3{X: 7, Y: 0, Z: 9})))

		// Hidden tall tower at (X = 5, Y = 12, Z = 0..20): from Eye = (4, -16, 3), the 18 m near-wall at Y = -1.5..1.5
		// hides up to Z = 3 + 25*(18-3)/17.5 = 24.4 m > 20 m and X in [-11, +26] >> [2, 8], so the tower is 100%
		// camera-occluded, while a light from (+X, +Y, +Z) casts its shadow diagonally past X = -5 onto the visible street!
		tower, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 6, Y: 6, Z: 20},
			Color:    color.RGBA{R: 135, G: 145, B: 165, A: 255},
			Material: mat,
		})
		check(t, err)
		tid, err := s.SetGeometry("hidden-tall-caster", tower)
		check(t, err)
		check(t, s.SetTransform(tid, nt3dmath.Translation(nt3dmath.Vec3{X: 5, Y: 12, Z: 10})))

		// Also add a small bunker far behind the wall at (X = 8, Y = 26, Z = 0..5) that is completely hidden
		// and unable to shadow the visible street, exercising omitted-draw shadowFit preservation!
		bunker, err := BuildCuboid(Cuboid{
			Size:     nt3dmath.Vec3{X: 6, Y: 6, Z: 5},
			Color:    color.RGBA{R: 150, G: 120, B: 110, A: 255},
			Material: mat,
		})
		check(t, err)
		bid, err := s.SetGeometry("hidden-bunker", bunker)
		check(t, err)
		check(t, s.SetTransform(bid, nt3dmath.Translation(nt3dmath.Vec3{X: 8, Y: 26, Z: 2.5})))

		cam := Camera{
			Projection: Perspective,
			Target:     nt3dmath.Vec3{X: 0, Y: 0, Z: 4.5},
			Distance:   17,
			Azimuth:    -76, // Eye near (4.1, -16.5, 3.6) looking across both the left plaza (X < -5) and near-wall (X >= -5).
			Elevation:  -3.0,
			FOV:        68,
			Near:       0.5,
			Far:        300,
		}
		return s, cam
	}

	lights := []struct {
		name  string
		light Light
	}{
		{
			name: "directional-sun",
			light: Light{
				Kind:      DirectionalLight,
				Direction: nt3dmath.Vec3{X: 0.62, Y: 0.68, Z: 0.39},
				Color:     color.RGBA{R: 255, G: 248, B: 235, A: 255},
				Intensity: 1.4,
				Shadows:   true,
			},
		},
		{
			name: "spot-light",
			light: Light{
				Kind:       SpotLight,
				Position:   nt3dmath.Vec3{X: 21, Y: 28, Z: 25},
				Direction:  nt3dmath.Vec3{X: -0.62, Y: -0.68, Z: -0.39},
				Color:      color.RGBA{R: 255, G: 245, B: 225, A: 255},
				Intensity:  2.0,
				Range:      140,
				InnerAngle: 25,
				OuterAngle: 48,
				Shadows:    true,
			},
		},
		{
			name: "point-light",
			light: Light{
				Kind:      PointLight,
				Position:  nt3dmath.Vec3{X: 19, Y: 25, Z: 22},
				Color:     color.RGBA{R: 255, G: 242, B: 220, A: 255},
				Intensity: 2.0,
				Range:     140,
				Shadows:   true,
			},
		},
	}

	for _, tc := range lights {
		t.Run(tc.name, func(t *testing.T) {
			s, cam := buildShadowScene(tc.light)
			const w, h = 192, 128

			fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
			check(t, err)
			fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: true})
			check(t, err)

			if fOn.Occluded() < 2 {
				t.Fatalf("expected both hidden-tall-caster and hidden-bunker to be camera-occluded, got Occluded()=%d (stats=%+v)",
					fOn.Occluded(), fOn.Stats())
			}

			// Verify the hidden tall caster actually casts a visible shadow onto the foreground street
			// (removing the caster changes the street image!).
			sNoTower, _ := buildShadowScene(tc.light)
			towerID, ok := sNoTower.Find("hidden-tall-caster")
			if !ok {
				t.Fatal("missing hidden-tall-caster")
			}
			check(t, sNoTower.SetVisible(towerID, false))
			fNoTower, err := sNoTower.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
			check(t, err)

			imgOff := softwareRender(fOff)
			imgNoTower := softwareRender(fNoTower)
			if shadowPx, _ := countDiffPixels(imgOff, imgNoTower); shadowPx < 40 {
				t.Fatalf("test setup bug: hidden-tall-caster cast only %d shadow pixels onto visible street", shadowPx)
			}

			imgOn := softwareRender(fOn)
			if diffPx, maxDelta := countDiffPixels(imgOff, imgOn); diffPx != 0 {
				t.Fatalf("%s: Occlude true altered shadow picture at %d pixels (max delta %d)", tc.name, diffPx, maxDelta)
			}
		})
	}
}

// SharedGeometry instancing, SetLOD tiers, Scene.Pick, SetNodeClip, and
// SetNodeOnTop all behave identically when FrameOptions.Occlude is enabled.
func TestOcclusionFeaturesPickInstancingLODClipOnTop(t *testing.T) {
	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 30, G: 34, B: 42, A: 255}
	s.SetLook(look)

	mat := &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.7}}

	// 1. Clipped near wall: has an Occluder, EXCEPT SetNodeClip cuts off its left half (X < 0)!
	// Objects behind X < 0 show through the cut and MUST NOT be occluded by the clipped wall!
	wallMesh, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 20, Y: 2, Z: 12}, Color: color.RGBA{R: 180, G: 170, B: 160, A: 255}, Material: mat})
	check(t, err)
	var wallBox nt3dmath.AABB
	wallBox.Include(nt3dmath.Vec3{X: -10, Y: -1, Z: -6})
	wallBox.Include(nt3dmath.Vec3{X: 10, Y: 1, Z: 6})
	wallMesh.Occluders = []Occluder{{Box: wallBox}}
	clippedWall, err := s.SetGeometry("clipped-wall", wallMesh)
	check(t, err)
	check(t, s.SetNodeClip(clippedWall, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: 0}})) // Keeps only X >= 0!

	// Solid unclipped occluder wall on the right (X in [1, 11], Y = 0).
	solidWallMesh, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 10, Y: 2, Z: 12}, Color: color.RGBA{R: 140, G: 150, B: 165, A: 255}, Material: mat})
	check(t, err)
	var solidBox nt3dmath.AABB
	solidBox.Include(nt3dmath.Vec3{X: -5, Y: -1, Z: -6})
	solidBox.Include(nt3dmath.Vec3{X: 5, Y: 1, Z: 6})
	solidWallMesh.Occluders = []Occluder{{Box: solidBox}}
	solidWall, err := s.SetGeometry("solid-wall", solidWallMesh)
	check(t, err)
	check(t, s.SetTransform(solidWall, nt3dmath.Translation(nt3dmath.Vec3{X: 6, Y: 0, Z: 0})))

	// Target sphere behind the clipped-away left half (X = -4, Y = 8): MUST remain visible and pickable!
	leftBall, err := BuildSphere(Sphere{Radius: 1.8, Segments: 16, Rings: 10, Color: color.RGBA{R: 230, G: 70, B: 60, A: 255}, Material: mat})
	check(t, err)
	leftID, err := s.SetGeometry("behind-cut-visible", leftBall)
	check(t, err)
	check(t, s.SetTransform(leftID, nt3dmath.Translation(nt3dmath.Vec3{X: -4, Y: 8, Z: 0})))

	// SharedGeometry instances: two visible on the left, two hidden behind solid-wall on the right.
	pillarMesh, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1.2, Y: 1.2, Z: 3.0}, Color: color.RGBA{R: 80, G: 210, B: 120, A: 255}, Material: mat})
	check(t, err)
	sg, err := NewSharedGeometry(pillarMesh)
	check(t, err)
	for i, pos := range []nt3dmath.Vec3{
		{X: -6.5, Y: 4, Z: 0},
		{X: -2.0, Y: 4, Z: 0},
		{X: 5.0, Y: 8, Z: 0}, // Hidden behind solid-wall!
		{X: 7.0, Y: 9, Z: 0}, // Hidden behind solid-wall!
	} {
		pid, err := s.SetShared(fmt.Sprintf("shared-%d", i), sg)
		check(t, err)
		check(t, s.SetTransform(pid, nt3dmath.Translation(pos)))
	}

	// LOD node visible on the left (tier 0) and LOD node hidden behind solid-wall on the right.
	lodNear, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 2.0}, Color: color.RGBA{R: 240, G: 200, B: 60, A: 255}, Material: mat})
	check(t, err)
	lodFar, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 2.0}, Color: color.RGBA{R: 180, G: 150, B: 50, A: 255}, Material: mat})
	check(t, err)
	lodVis, err := s.Add(Root, "lod-visible")
	check(t, err)
	check(t, s.SetLOD(lodVis, []LODLevel{{MaxDistance: 40, Geometry: lodNear}, {MaxDistance: 200, Geometry: lodFar}}))
	check(t, s.SetTransform(lodVis, nt3dmath.Translation(nt3dmath.Vec3{X: -4, Y: 3, Z: -2})))

	lodHid, err := s.Add(Root, "lod-occluded")
	check(t, err)
	check(t, s.SetLOD(lodHid, []LODLevel{{MaxDistance: 40, Geometry: lodNear}, {MaxDistance: 200, Geometry: lodFar}}))
	check(t, s.SetTransform(lodHid, nt3dmath.Translation(nt3dmath.Vec3{X: 6, Y: 10, Z: 0})))

	// OnTop point marker placed behind solid-wall (X = 6, Y = 8): OnTop draws over everything, so it MUST NOT be occluded!
	marker := Geometry{
		Points:     []Point{{Position: nt3dmath.Vec3{}, Radius: 5, Color: color.RGBA{R: 255, G: 50, B: 220, A: 255}, Datum: 42}},
		PointStyle: PointStyle{Shape: HardPoint, Units: PixelUnits, Blend: OpaqueBlend},
	}
	markerID, err := s.SetGeometry("ontop-marker", marker)
	check(t, err)
	check(t, s.SetTransform(markerID, nt3dmath.Translation(nt3dmath.Vec3{X: 6, Y: 8, Z: 0})))
	check(t, s.SetNodeOnTop(markerID, true))

	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 0, Y: 0, Z: 0},
		Distance:   18,
		Azimuth:    -90,
		Elevation:  0,
		FOV:        60,
		Near:       0.5,
		Far:        200,
	}
	const w, h = 192, 128
	fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)
	fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: true})
	check(t, err)

	stOff, stOn := fOff.Stats(), fOn.Stats()
	if stOn.OccludedDraws < 3 {
		t.Fatalf("expected at least 3 occluded draws (2 shared pillars + 1 lod-occluded), got %+v", stOn)
	}
	if stOn.LODTierInstances[0] != 1 || stOff.LODTierInstances[0] != 2 {
		t.Fatalf("LODTierInstances[0]: on=%d off=%d, want 1 and 2", stOn.LODTierInstances[0], stOff.LODTierInstances[0])
	}

	if diffPx, maxDelta := countDiffPixels(softwareRender(fOff), softwareRender(fOn)); diffPx != 0 {
		t.Fatalf("feature combination picture differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}

	// Verify Scene.Pick agrees across a grid of pixels across the viewport.
	for py := 8; py < h; py += 16 {
		for px := 8; px < w; px += 16 {
			hOff := s.Pick(cam, fOff, float32(px)+0.5, float32(py)+0.5, 1.0)
			hOn := s.Pick(cam, fOn, float32(px)+0.5, float32(py)+0.5, 1.0)
			if (hOff == nil) != (hOn == nil) {
				t.Fatalf("Pick(%d,%d) mismatch: off=%+v on=%+v", px, py, hOff, hOn)
			}
			if hOff != nil && (hOff.Node != hOn.Node || hOff.Primitive != hOn.Primitive || hOff.Index != hOn.Index || hOff.Datum != hOn.Datum) {
				t.Fatalf("Pick(%d,%d) hit mismatch: off=%+v on=%+v", px, py, hOff, hOn)
			}
		}
	}
}

// appendTerrainStrip94 appends an independent 47-quad (94-triangle) narrow
// ground strip (~length x width x ~1 m undulation) with unshared boundary
// vertices so each strip forms one 94-triangle cluster with 96 open half-edges.
func appendTerrainStrip94(g *Geometry, x0, y0, dx, dy, wx, wy, zBase, zAmp float32, layer uint16, col color.RGBA) {
	const quads = 47
	up := nt3dmath.Vec3{Z: 1}
	base := uint32(len(g.Vertices))
	for i := 0; i <= quads; i++ {
		t := float32(i) / float32(quads)
		cx := x0 + dx*t
		cy := y0 + dy*t
		zL := zBase + zAmp*float32(math.Sin(float64(cx)*0.07+float64(cy)*0.05))
		zR := zBase + zAmp*float32(math.Sin(float64(cx+wx)*0.07+float64(cy+wy)*0.05))
		g.Vertices = append(g.Vertices,
			Vertex{Position: nt3dmath.Vec3{X: cx, Y: cy, Z: zL}, Normal: up, Color: col},
			Vertex{Position: nt3dmath.Vec3{X: cx + wx, Y: cy + wy, Z: zR}, Normal: up, Color: col},
		)
		g.UV = append(g.UV, UV{U: t * 12, V: 0}, UV{U: t * 12, V: 1})
		g.Layer = append(g.Layer, layer, layer)
	}
	for i := range quads {
		v := base + uint32(i*2)
		g.Indices = append(g.Indices, v, v+2, v+3, v, v+3, v+1)
	}
}

// appendLBuildingMesh appends a concave 6-corner L-shaped building with closed
// outward walls and either a 4-triangle L-roof or open top+bottom edges (12
// open half-edges, matching wall-only merged city meshes).
func appendLBuildingMesh(g *Geometry, x0, y0, w, d, wingW, wingD, z0, z1 float32, floors int, layer uint16, col color.RGBA, withRoof bool) {
	// L-shape CCW vertices:
	//   (x0, y0) -> (x0+w, y0) -> (x0+w, y0+wingD) -> (x0+wingW, y0+wingD) -> (x0+wingW, y0+d) -> (x0, y0+d)
	fp := [6][2]float32{
		{x0, y0},
		{x0 + w, y0},
		{x0 + w, y0 + wingD},
		{x0 + wingW, y0 + wingD},
		{x0 + wingW, y0 + d},
		{x0, y0 + d},
	}
	if floors < 1 {
		floors = 1
	}
	for e := range 6 {
		ax, ay := fp[e][0], fp[e][1]
		bx, by := fp[(e+1)%6][0], fp[(e+1)%6][1]
		dx, dy := bx-ax, by-ay
		nrm := nt3dmath.Vec3{X: dy, Y: -dx, Z: 0}.Normalize()
		for fb := range floors {
			fz0 := z0 + (z1-z0)*float32(fb)/float32(floors)
			fz1 := z0 + (z1-z0)*float32(fb+1)/float32(floors)
			base := uint32(len(g.Vertices))
			g.Vertices = append(g.Vertices,
				Vertex{Position: nt3dmath.Vec3{X: ax, Y: ay, Z: fz0}, Normal: nrm, Color: col},
				Vertex{Position: nt3dmath.Vec3{X: bx, Y: by, Z: fz0}, Normal: nrm, Color: col},
				Vertex{Position: nt3dmath.Vec3{X: bx, Y: by, Z: fz1}, Normal: nrm, Color: col},
				Vertex{Position: nt3dmath.Vec3{X: ax, Y: ay, Z: fz1}, Normal: nrm, Color: col},
			)
			g.UV = append(g.UV, UV{U: 0, V: float32(fb)}, UV{U: 2, V: float32(fb)}, UV{U: 2, V: float32(fb + 1)}, UV{U: 0, V: float32(fb + 1)})
			g.Layer = append(g.Layer, layer, layer, layer, layer)
			g.Indices = append(g.Indices, base, base+1, base+2, base, base+2, base+3)
		}
	}
	if !withRoof {
		return
	}
	// Roof partitioned into two rectangles: [0, 1, 2, 3] + [0, 3, 4, 5].
	roofBase := uint32(len(g.Vertices))
	up := nt3dmath.Vec3{Z: 1}
	for _, p := range fp {
		g.Vertices = append(g.Vertices, Vertex{Position: nt3dmath.Vec3{X: p[0], Y: p[1], Z: z1}, Normal: up, Color: col})
		g.UV = append(g.UV, UV{U: p[0] * 0.05, V: p[1] * 0.05})
		g.Layer = append(g.Layer, layer)
	}
	g.Indices = append(g.Indices,
		roofBase+0, roofBase+1, roofBase+2,
		roofBase+0, roofBase+2, roofBase+3,
		roofBase+0, roofBase+3, roofBase+4,
		roofBase+0, roofBase+4, roofBase+5,
	)
}

// Regression test for automatic mesh-cluster occlusion (no Geometry.Occluders,
// no Boxes) in a city whose ground is built from many separate per-tile draws
// of long, narrow triangle strips (94 triangles, ~94 m x 2 m x ~1 m, 96 open
// half-edges) and sidewalk ribbon meshes that straddle the near plane under
// street-level cameras (15-55 m up, pitched -3 to +15 deg, sun shadows on).
// Straddling terrain strips and ribbons must not crowd out foreground building
// wall clusters, street views must achieve substantial triangle savings with
// zero pixel differences, and high 1,700 m views must not waste budget on
// hundreds of narrow ground strips.
func TestOcclusionAutoClustersWithTerrainStripsAndSidewalkRibbons(t *testing.T) {
	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 150, G: 180, B: 215, A: 255}
	look.Lighting = Lighting{
		Ambient: Ambient{
			Sky:    color.RGBA{R: 105, G: 120, B: 140, A: 255},
			Ground: color.RGBA{R: 46, G: 44, B: 42, A: 255},
		},
		Lights: []Light{{
			Kind:      DirectionalLight,
			Direction: nt3dmath.Vec3{X: 0.48, Y: 0.36, Z: 0.80},
			Color:     color.RGBA{R: 255, G: 246, B: 232, A: 255},
			Intensity: 1.2,
			Shadows:   true,
		}},
	}
	s.SetLook(look)

	arrayTex, layerTable := makeCityLayerTextures(t)
	tileMat := &Material{
		Shading: ShadePBR,
		Texture: arrayTex,
		Repeat:  true,
		Layers:  layerTable,
		PBR:     PBRStyle{Roughness: 0.78},
	}
	wallOutline := OutlineStyle{Width: 1.5, Color: color.RGBA{R: 24, G: 22, B: 20, A: 255}}

	const grid = 6
	const tileSpan = float32(96.0) // 96 m tiles -> 96 m x 2 m terrain strips!
	halfSpan := float32(grid) * tileSpan * 0.5

	for gy := range grid {
		for gx := range grid {
			tx0 := -halfSpan + float32(gx)*tileSpan
			ty0 := -halfSpan + float32(gy)*tileSpan

			// 1. Separate terrain draw per tile: 48 strips of 96 m x 2 m (94 tris each)
			// running along Y (and alternating X on odd tiles) so hundreds of strips
			// straddle the near plane under/behind any street-level camera.
			terrain := Geometry{Material: tileMat}
			terrainCol := color.RGBA{R: 120, G: 124, B: 128, A: 255}
			for st := range 48 {
				if (gx+gy)%2 == 0 {
					sx := tx0 + float32(st)*2.0
					appendTerrainStrip94(&terrain, sx, ty0, 0, tileSpan, 2.0, 0, 0, 0.35, 2, terrainCol)
				} else {
					sy := ty0 + float32(st)*2.0
					appendTerrainStrip94(&terrain, tx0, sy, tileSpan, 0, 0, 2.0, 0, 0.35, 2, terrainCol)
				}
			}
			if _, err := s.SetGeometry(fmt.Sprintf("terrain-%d-%d", gx, gy), terrain); err != nil {
				t.Fatal(err)
			}

			// 2. Separate sidewalk/road ribbon draw per tile: four axis-aligned 1.8 m
			// sidewalk ribbons plus two diagonal 45-degree 2 m strips (whose local
			// AABBs span the whole 96 m x 96 m tile!).
			ribbons := Geometry{Material: tileMat}
			ribCol := color.RGBA{R: 175, G: 172, B: 166, A: 255}
			bx0, by0 := tx0+11.0, ty0+11.0
			bw := tileSpan - 22.0 // 74 m block
			appendTerrainStrip94(&ribbons, bx0-1.8, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, ribCol)
			appendTerrainStrip94(&ribbons, bx0+bw, by0, 0, bw, 1.8, 0, 0.22, 0.05, 0, ribCol)
			appendTerrainStrip94(&ribbons, bx0, by0-1.8, bw, 0, 0, 1.8, 0.22, 0.05, 0, ribCol)
			appendTerrainStrip94(&ribbons, bx0, by0+bw, bw, 0, 0, 1.8, 0.22, 0.05, 0, ribCol)
			appendTerrainStrip94(&ribbons, tx0, ty0, tileSpan, tileSpan, -1.4, 1.4, 0.12, 0.25, 0, ribCol)
			appendTerrainStrip94(&ribbons, tx0+tileSpan, ty0, -tileSpan, tileSpan, 1.4, 1.4, 0.12, 0.25, 0, ribCol)
			if _, err := s.SetGeometry(fmt.Sprintf("sidewalk-%d-%d", gx, gy), ribbons); err != nil {
				t.Fatal(err)
			}

			// 3. Merged building walls draw per tile (4 concave L-buildings per block,
			// half open-top wall-only tubes with 12 open half-edges, zero Geometry.Occluders,
			// layered materials + outlines).
			walls := Geometry{Material: tileMat, Outline: wallOutline}
			for ly := range 2 {
				for lx := range 2 {
					seed := uint32(gx*59 + gy*113 + lx*17 + ly*29 + 7)
					lotX := bx0 + float32(lx)*38.0
					lotY := by0 + float32(ly)*38.0
					w := float32(32.0 + float32(seed%4))
					d := float32(32.0 + float32((seed>>2)%4))
					h := float32(42.0 + float32((seed*13)%68))
					layer := uint16((int(seed) + lx + ly) % 3)
					withRoof := (lx+ly)%2 == 0
					appendLBuildingMesh(&walls, lotX, lotY, w, d, w*0.62, d*0.62, 0, h, 8, layer, white, withRoof)
				}
			}
			if _, err := s.SetGeometry(fmt.Sprintf("buildings-%d-%d", gx, gy), walls); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Four street-level cameras at 15-52 m altitude, pitched -3 to +14 deg,
	// positioned along the 22 m avenues (x, y multiples of 96) glancing across near facades.
	streetViews := []struct {
		name string
		cam  Camera
	}{
		{
			name: "square-south-16m",
			cam: Camera{
				Projection: Perspective,
				Target:     nt3dmath.Vec3{X: 18, Y: -30, Z: 19},
				Distance:   62,
				Azimuth:    -75, // Eye near (2, -90, 15.8), pitch +3 deg
				Elevation:  -3.0,
				FOV:        55,
				Near:       0.5,
				Far:        2500,
			},
		},
		{
			name: "square-north-24m",
			cam: Camera{
				Projection: Perspective,
				Target:     nt3dmath.Vec3{X: -22, Y: 35, Z: 18},
				Distance:   68,
				Azimuth:    106, // Eye near (-3, 100, 24), pitch -5 deg
				Elevation:  5.0,
				FOV:        55,
				Near:       0.5,
				Far:        2500,
			},
		},
		{
			name: "avenue-midblock-36m",
			cam: Camera{
				Projection: Perspective,
				Target:     nt3dmath.Vec3{X: 35, Y: 18, Z: 21},
				Distance:   75,
				Azimuth:    -164, // Eye near (-37, -3, 36.5), pitch -12 deg
				Elevation:  12.0,
				FOV:        55,
				Near:       0.5,
				Far:        2500,
			},
		},
		{
			name: "edge-looking-in-52m",
			cam: Camera{
				Projection: Perspective,
				Target:     nt3dmath.Vec3{X: 20, Y: 15, Z: 24},
				Distance:   115,
				Azimuth:    -68, // Eye near (-23, -91, 52), pitch -14 deg
				Elevation:  14.0,
				FOV:        55,
				Near:       0.5,
				Far:        2500,
			},
		},
	}

	var scratch OcclusionScratch
	var draws []Draw
	for _, tc := range streetViews {
		// Check 640x360 frame stats (matching downstream viewport) and 240x135 software exact parity.
		fOff640, err := s.StillFrameInto(nil, tc.cam, 640, 360, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		check(t, err)
		fOn640, err := s.StillFrameInto(draws[:0], tc.cam, 640, 360, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		check(t, err)
		draws = fOn640.Draws

		stOff := fOff640.Stats()
		stOn := fOn640.Stats()
		savedPct := 100.0 * float64(stOn.OccludedTriangles) / float64(max(1, stOff.Triangles))
		t.Logf("%s: tris %d -> %d (-%.1f%%), draws %d -> %d (-%d), drawSpans=%d, occludedClusters=%d, autoCands=%d",
			tc.name, stOff.Triangles, stOn.Triangles, savedPct,
			stOff.DrawnInstances, stOn.DrawnInstances, stOn.OccludedDraws,
			stOn.DrawSpans, stOn.OccludedClusters, len(scratch.autoCands))
		if stOn.DrawSpans < stOn.Batches && stOn.Triangles > 0 {
			t.Fatalf("%s: DrawSpans=%d < Batches=%d", tc.name, stOn.DrawSpans, stOn.Batches)
		}
		if stOn.DrawSpans > stOn.Batches*maxSpansPerDraw {
			t.Fatalf("%s: DrawSpans=%d exceeded Batches*maxSpansPerDraw (%d)", tc.name, stOn.DrawSpans, stOn.Batches*maxSpansPerDraw)
		}
		if stOn.OccludedClusters == 0 || savedPct < 25.0 {
			t.Fatalf("%s: auto-cluster occlusion saved only %.1f%% triangles (%d / %d, occludedClusters=%d); straddling strips crowded out wall occluders",
				tc.name, savedPct, stOn.OccludedTriangles, stOff.Triangles, stOn.OccludedClusters)
		}

		// Pixel-for-pixel exact software verification (with sun shadows enabled!).
		fOffImg, err := s.StillFrameInto(nil, tc.cam, 240, 135, FrameOptions{
			SkipHidden: true,
			SkipCulled: true,
			Occlude:    false,
		})
		check(t, err)
		fOnImg, err := s.StillFrameInto(nil, tc.cam, 240, 135, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		check(t, err)
		if diffPx, maxDelta := countDiffPixels(softwareRender(fOffImg), softwareRender(fOnImg)); diffPx != 0 {
			t.Fatalf("%s: Occlude true differed from Occlude false at %d pixels (max delta %d)", tc.name, diffPx, maxDelta)
		}
	}

	// High wide view (1,700 m up, looking down over all 36 multi-strip terrain draws):
	// narrow 2 m strips and distant buildings must not flood rasterization.
	highCam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{Z: 20},
		Distance:   1800,
		Azimuth:    -55,
		Elevation:  70,
		FOV:        55,
		Near:       2.0,
		Far:        5000,
	}
	fHighOff, err := s.StillFrameInto(nil, highCam, 240, 135, FrameOptions{
		SkipHidden: true,
		SkipCulled: true,
		Occlude:    false,
	})
	check(t, err)
	fHighOn, err := s.StillFrameInto(draws[:0], highCam, 240, 135, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	t.Logf("high-1700m: autoCands=%d, OcclusionTested=%d", len(scratch.autoCands), fHighOn.Stats().OcclusionTested)
	if len(scratch.autoCands) > 8 {
		t.Fatalf("1,700 m high view selected %d auto candidates from narrow ground strips, want <= 8", len(scratch.autoCands))
	}
	if diffPx, maxDelta := countDiffPixels(softwareRender(fHighOff), softwareRender(fHighOn)); diffPx != 0 {
		t.Fatalf("1,700 m high view differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}

	// Steady-state zero-allocation check on unlit FrameInto with straddling terrain strips.
	unlit := s.Look()
	unlit.Lighting.Lights = nil
	s.SetLook(unlit)
	fWarm, err := s.FrameInto(draws[:0], streetViews[0].cam, 640, 360, FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	check(t, err)
	draws = fWarm.Draws
	if allocs := testing.AllocsPerRun(15, func() {
		f, err := s.FrameInto(draws[:0], streetViews[0].cam, 640, 360, FrameOptions{
			SkipHidden:       true,
			SkipCulled:       true,
			Occlude:          true,
			OcclusionScratch: &scratch,
		})
		if err != nil {
			t.Fatal(err)
		}
		draws = f.Draws
	}); allocs != 0 {
		t.Fatalf("auto-cluster terrain-strip FrameInto allocated %.1f allocs/op, want 0", allocs)
	}
}

func buildPartlyOccludedMergedShadowScene(t *testing.T, includeHiddenTower bool) (*Scene, Camera) {
	t.Helper()
	s := NewScene()
	look := DefaultLook()
	look.Background = color.RGBA{R: 130, G: 155, B: 190, A: 255}
	look.Lighting = Lighting{
		Ambient: Ambient{
			Sky:    color.RGBA{R: 70, G: 80, B: 95, A: 255},
			Ground: color.RGBA{R: 35, G: 35, B: 38, A: 255},
		},
		Lights: []Light{{
			Kind:      DirectionalLight,
			Direction: nt3dmath.Vec3{X: 0.62, Y: 0.68, Z: 0.39},
			Color:     color.RGBA{R: 255, G: 248, B: 235, A: 255},
			Intensity: 1.4,
			Shadows:   true,
		}},
	}
	s.SetLook(look)

	arrayTex, layerTable := makeCityLayerTextures(t)
	mat := &Material{
		Shading: ShadePBR,
		Texture: arrayTex,
		Repeat:  true,
		Layers:  layerTable,
		PBR:     PBRStyle{Roughness: 0.8},
	}

	street, err := BuildCuboid(Cuboid{
		Size:     nt3dmath.Vec3{X: 120, Y: 120, Z: 1},
		Color:    color.RGBA{R: 205, G: 202, B: 195, A: 255},
		Material: &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: 0.8}},
	})
	check(t, err)
	gid, err := s.SetGeometry("street", street)
	check(t, err)
	check(t, s.SetTransform(gid, nt3dmath.Translation(nt3dmath.Vec3{Z: -0.5})))

	rectFP := func(x0, y0, w, d float32) [][2]float32 {
		return [][2]float32{{x0, y0}, {x0 + w, y0}, {x0 + w, y0 + d}, {x0, y0 + d}}
	}

	// Foreground wall occludes the rear tall tower at X=2..8, Y=9..15 while leaving
	// the side annex at X=-14..-9, Y=6..11 in full view.
	wall := Geometry{Material: mat}
	appendExtrudedFootprintMesh(&wall, rectFP(-5, -1.5, 28, 3), -3, 24, 2, 4, 0, white)
	_, err = s.SetGeometry("near-wall", wall)
	check(t, err)

	// Single merged textured draw holding both the visible side annex and the
	// camera-occluded tall shadow-casting tower (> 2 m XY gap so each building
	// forms its own mesh cluster).
	merged := Geometry{Material: mat}
	appendExtrudedFootprintMesh(&merged, rectFP(-14, 6, 5, 5), 0, 8, 2, 3, 1, white) // Visible side annex
	if includeHiddenTower {
		appendExtrudedFootprintMesh(&merged, rectFP(2, 9, 6, 6), 0, 22, 2, 4, 2, white) // Hidden tall shadow caster
	}
	_, err = s.SetGeometry("merged-annex-and-hidden-tower", merged)
	check(t, err)

	cam := Camera{
		Projection: Perspective,
		Target:     nt3dmath.Vec3{X: 0, Y: 0, Z: 4.5},
		Distance:   17,
		Azimuth:    -76,
		Elevation:  -3.0,
		FOV:        68,
		Near:       0.5,
		Far:        300,
	}
	return s, cam
}

// A partly occluded merged multi-building draw (hasVisSpans == true) keeps
// casting shadows from its camera-occluded clusters onto visible receivers.
func TestOcclusionPartlyOccludedMergedDrawCastsHiddenClusterShadow(t *testing.T) {
	s, cam := buildPartlyOccludedMergedShadowScene(t, true)
	sNoTower, _ := buildPartlyOccludedMergedShadowScene(t, false)
	const w, h = 192, 128

	fOff, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)
	fOn, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: true})
	check(t, err)
	fNoTower, err := sNoTower.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: false})
	check(t, err)

	foundPartial := false
	for i := range fOn.Draws {
		d := &fOn.Draws[i]
		if d.Name == "merged-annex-and-hidden-tower" && !d.state.cameraOccluded && d.state.hasVisSpans {
			foundPartial = true
		}
	}
	if !foundPartial || fOn.Stats().OccludedClusters == 0 {
		t.Fatalf("expected merged-annex-and-hidden-tower to be partly occluded, occludedClusters=%d", fOn.Stats().OccludedClusters)
	}

	imgOff := softwareRender(fOff)
	imgOn := softwareRender(fOn)
	imgNoTower := softwareRender(fNoTower)
	if diffPx, maxDelta := countDiffPixels(imgOff, imgOn); diffPx != 0 {
		t.Fatalf("partly occluded merged shadow picture differed at %d pixels (max delta %d)", diffPx, maxDelta)
	}
	if shadowPx, _ := countDiffPixels(imgOn, imgNoTower); shadowPx < 50 {
		t.Fatalf("expected hidden cluster of partly occluded merged draw to cast visible street shadow, got only %d shadowed pixels", shadowPx)
	}
}

// A deformed mesh has no clusters: they would be cut again each time its
// shape changed. Frames with occlusion on do not cut them per frame instead,
// and they do not compile its occluders per frame either.
func TestOcclusionPreparesNothingPerFrameForDeformedMeshes(t *testing.T) {
	ball, err := BuildSphere(Sphere{Radius: 1, Segments: 48, Rings: 24, Color: white})
	check(t, err)
	withOccluder := ball
	withOccluder.Occluders = []Occluder{{Footprint: [][2]float32{{-.4, -.4}, {.4, -.4}, {.4, .4}, {-.4, .4}}, MinZ: -.4, MaxZ: .4}}
	for name, g := range map[string]Geometry{"automatic": ball, "with occluders": withOccluder} {
		allocs := map[bool]float64{}
		for _, deformed := range []bool{false, true} {
			s := NewScene()
			for _, node := range []string{"front", "back"} {
				id, err := s.SetGeometry(node, g)
				check(t, err)
				if deformed {
					shift := make([]nt3dmath.Vec3, len(g.Vertices))
					check(t, s.SetDeformation(id, Deformation{Morphs: []MorphTarget{{Positions: shift}}, Weights: []float32{.5}}))
				}
			}
			opts := FrameOptions{Occlude: true, OcclusionScratch: &OcclusionScratch{}}
			var f Frame
			frame := func() {
				if f, err = s.FrameInto(f.Draws[:0], DefaultCamera(), 128, 128, opts); err != nil {
					t.Fatal(err)
				}
			}
			frame()
			allocs[deformed] = testing.AllocsPerRun(20, frame)
			if len(g.Occluders) > 0 && len(f.Draws[0].state.occluders) == 0 {
				t.Errorf("%s: deformed=%v: the mesh lost its occluders", name, deformed)
			}
		}
		if allocs[true] > allocs[false] {
			t.Errorf("%s: a frame of deformed meshes allocates %v times, and of still ones %v", name, allocs[true], allocs[false])
		}
	}
}
