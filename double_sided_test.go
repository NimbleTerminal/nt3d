// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// doubleSidedSheet builds a 2-triangle quad in the XZ plane at Y = y whose
// front face winds toward -Y (normal (0, -1, 0)). Viewed from -Y looking +Y it
// is front-facing; viewed from +Y looking -Y it is back-facing. When flipped is
// true, it instead builds the explicitly reversed twin facing +Y with negated
// normals and negated tangent handedness, giving the ground-truth appearance
// of the sheet's back side.
func doubleSidedSheet(half, y float32, c color.RGBA, mat *Material, withTangents, flipped bool) Geometry {
	n := nt3dmath.Vec3{Y: -1}
	tw := float32(-1)
	indices := []uint32{0, 1, 2, 0, 2, 3}
	if flipped {
		n = nt3dmath.Vec3{Y: 1}
		tw = 1
		indices = []uint32{0, 2, 1, 0, 3, 2}
	}
	g := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -half, Y: y, Z: -half}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: half, Y: y, Z: -half}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: half, Y: y, Z: half}, Normal: n, Color: c},
			{Position: nt3dmath.Vec3{X: -half, Y: y, Z: half}, Normal: n, Color: c},
		},
		Indices:  indices,
		UV:       []UV{{0, 1}, {1, 1}, {1, 0}, {0, 0}},
		Material: mat,
	}
	if withTangents {
		g.Tangents = []Tangent{
			{Direction: nt3dmath.Vec3{X: 1}, W: tw},
			{Direction: nt3dmath.Vec3{X: 1}, W: tw},
			{Direction: nt3dmath.Vec3{X: 1}, W: tw},
			{Direction: nt3dmath.Vec3{X: 1}, W: tw},
		}
	}
	g.Bounds = GeometryBounds(g)
	return g
}

func backViewCamera(dist float64) Camera {
	cam := DefaultCamera()
	cam.Projection = Perspective
	cam.Target = nt3dmath.Vec3{}
	cam.Distance = dist
	cam.Elevation = 0
	cam.Azimuth = 90 // Camera at +Y looking toward -Y (into the sheet's back face).
	return cam
}

func frontViewCamera(dist float64) Camera {
	cam := DefaultCamera()
	cam.Projection = Perspective
	cam.Target = nt3dmath.Vec3{}
	cam.Distance = dist
	cam.Elevation = 0
	cam.Azimuth = -90 // Camera at -Y looking toward +Y (into the sheet's front face).
	return cam
}

func makeAsymmetricNormalMap(t *testing.T) *Texture {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			// Left half tilts +X, top half tilts +Y so any wrong tangent or
			// bitangent sign shifts lighting noticeably.
			nx, ny := uint8(185), uint8(90)
			if x < 8 {
				nx = 70
			}
			if y < 8 {
				ny = 190
			}
			img.SetNRGBA(x, y, color.NRGBA{R: nx, G: ny, B: 235, A: 255})
		}
	}
	nm, err := NewNormalMap(img)
	check(t, err)
	return nm
}

func makeCheckerCutoutTexture(t *testing.T) *Texture {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			a := uint8(255)
			if ((x/4)+(y/4))%2 == 1 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 150, B: 70, A: a})
		}
	}
	tex, err := NewTexture(img)
	check(t, err)
	return tex
}

func testFacingCutoutHook(t *testing.T) *MaterialShader {
	t.Helper()
	const wgsl = `
fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> {
	if in.uv.x > 0.72 {
		return vec4<f32>(in.color.rgb, 0.0);
	}
	let facing = clamp(dot(in.normal, in.view), 0.0, 1.0);
	return vec4<f32>(in.color.rgb * (0.2 + 0.8 * facing), in.color.a);
}
`
	s, err := NewMaterialShader(wgsl, func(in MaterialColorInput) [4]float32 {
		if in.UV.U > 0.72 {
			return [4]float32{in.Color[0], in.Color[1], in.Color[2], 0}
		}
		facing := min(float32(1), max(float32(0), in.Normal.Dot(in.View)))
		scale := 0.2 + 0.8*facing
		return [4]float32{in.Color[0] * scale, in.Color[1] * scale, in.Color[2] * scale, in.Color[3]}
	})
	check(t, err)
	return s
}

func assertImagesMatch(t *testing.T, label string, got, want image.Image, tol int) {
	t.Helper()
	b := want.Bounds()
	if got.Bounds() != b {
		t.Fatalf("%s: bounds %v != %v", label, got.Bounds(), b)
	}
	bad := 0
	var sample string
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			gc, wc := at(got, x, y), at(want, x, y)
			if !closeRGB(gc, wc, tol) || absDiffInt(int(gc.A), int(wc.A)) > tol {
				if bad == 0 {
					sample = fmt.Sprintf("(%d,%d) got %v want %v", x, y, gc, wc)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%s: %d pixels differ beyond %d (first: %s)", label, bad, tol, sample)
	}
}

func absDiffInt(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// DoubleSided composes with every valid shading model, alpha mode, and group,
// while leaving model and holdout validation rules intact.
func TestDoubleSidedMaterialValidation(t *testing.T) {
	cutTex := makeCheckerCutoutTexture(t)
	nm := makeAsymmetricNormalMap(t)
	for name, m := range map[string]Material{
		"Phong opaque": {DoubleSided: true, Phong: PhongStyle{Specular: .5, Shininess: 32}},
		"PBR normal+coat": {
			Shading:     ShadePBR,
			DoubleSided: true,
			PBR:         PBRStyle{Roughness: .4, Metallic: .2, Clearcoat: ClearcoatStyle{Amount: .6, Roughness: .1}},
			Normal:      NormalStyle{Map: nm},
		},
		"unlit":       {Shading: ShadeUnlit, DoubleSided: true, Texture: cutTex},
		"cutout":      {Alpha: AlphaCutout, Threshold: .5, DoubleSided: true, Texture: cutTex},
		"edge-on":     {Alpha: AlphaEdgeOn, DoubleSided: true, Texture: cutTex},
		"transparent": {Alpha: AlphaTransparent, DoubleSided: true},
		"holdout":     {Shading: ShadeUnlit, Alpha: AlphaHoldout, DoubleSided: true, Holdout: HoldoutStyle{DepthOffset: .05}},
		"transmission": {
			Shading:      ShadePBR,
			DoubleSided:  true,
			PBR:          PBRStyle{Roughness: .1},
			Transmission: TransmissionStyle{Amount: .8, Refraction: .15},
		},
		"toon": {DoubleSided: true, Toon: ToonStyle{Bands: 3}},
	} {
		if err := m.Validate(); err != nil {
			t.Errorf("%s: Validate failed: %v", name, err)
		}
	}
	for name, m := range map[string]Material{
		"PBR group on Phong": {DoubleSided: true, PBR: PBRStyle{Roughness: .5}},
		"lit holdout":        {DoubleSided: true, Alpha: AlphaHoldout},
	} {
		if err := m.Validate(); err == nil {
			t.Errorf("%s: invalid double-sided material was accepted", name)
		}
	}
}

// A double-sided surface viewed from behind draws and lights identically to a
// front-facing surface facing the viewer with negated normals and tangent
// handedness, across Phong, PBR, normal maps, unlit textures, cutouts,
// holdouts, transmission, toon, shader hooks, and near-plane clipping.
func TestSoftwareDoubleSidedDrawsAndLightsBackFaces(t *testing.T) {
	bg := color.RGBA{18, 22, 30, 255}
	nm := makeAsymmetricNormalMap(t)
	cutTex := makeCheckerCutoutTexture(t)
	hook := testFacingCutoutHook(t)

	lighting := Lighting{
		Ambient: Ambient{Sky: color.RGBA{70, 80, 95, 255}, Ground: color.RGBA{25, 25, 30, 255}},
		Lights: []Light{
			{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -0.45, Y: -0.75, Z: -0.48}, Color: color.RGBA{255, 245, 230, 255}, Intensity: 1.1},
		},
	}

	renderSheet := func(mat *Material, withTangents, flipped, linear bool) image.Image {
		s := NewScene()
		s.SetLook(Look{Background: bg, Lighting: lighting})
		// Backdrop behind the sheet (at Y = -1.2, facing +Y toward the back-view camera)
		// so holdout and transmission have visible content to occlude or refract.
		backdrop := doubleSidedSheet(1.4, -1.2, color.RGBA{230, 70, 50, 255}, &Material{Shading: ShadeUnlit}, false, true)
		_, err := s.SetGeometry("backdrop", backdrop)
		check(t, err)
		sheet := doubleSidedSheet(0.85, 0, color.RGBA{190, 215, 245, 255}, mat, withTangents, flipped)
		_, err = s.SetGeometry("sheet", sheet)
		check(t, err)
		f, err := s.Frame(backViewCamera(2.6), 72, 72)
		check(t, err)
		f.Linear = linear
		f.Complete = true
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		return img
	}

	// Single-sided sheet viewed from behind is culled completely, leaving only the red backdrop.
	single := renderSheet(&Material{Phong: PhongStyle{Specular: .4}}, false, false, false)
	if c := at(single, 36, 36); c.R < 200 || c.B > 80 {
		t.Fatalf("single-sided back face was not culled: center pixel %v", c)
	}

	cases := []struct {
		name         string
		mat          Material
		withTangents bool
		linear       bool
	}{
		{
			name:   "Phong specular",
			mat:    Material{Phong: PhongStyle{Specular: .6, Shininess: 48}},
			linear: true,
		},
		{
			name:   "PBR clearcoat+sheen",
			mat:    Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .35, Metallic: .25, Clearcoat: ClearcoatStyle{Amount: .7, Roughness: .1}, Sheen: SheenStyle{Color: color.RGBA{220, 180, 255, 255}, Roughness: .4}}},
			linear: true,
		},
		{
			name:         "PBR framed normal map",
			mat:          Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .3}, Normal: NormalStyle{Map: nm}},
			withTangents: true,
			linear:       true,
		},
		{
			name:         "PBR derivative normal map",
			mat:          Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .3}, Normal: NormalStyle{Map: nm}},
			withTangents: false,
			linear:       true,
		},
		{
			name:   "unlit direct texture",
			mat:    Material{Shading: ShadeUnlit, Texture: cutTex},
			linear: false,
		},
		{
			name:   "cutout",
			mat:    Material{Alpha: AlphaCutout, Threshold: .5, Texture: cutTex, Phong: PhongStyle{Specular: .3}},
			linear: true,
		},
		{
			name:   "holdout",
			mat:    Material{Shading: ShadeUnlit, Alpha: AlphaHoldout},
			linear: false,
		},
		{
			name:   "transmission",
			mat:    Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .15}, Transmission: TransmissionStyle{Amount: .75, Refraction: .12}},
			linear: true,
		},
		{
			name:   "toon+hook cutout",
			mat:    Material{Alpha: AlphaCutout, Threshold: .5, Texture: cutTex, Toon: ToonStyle{Bands: 3, Rim: .25}, Shader: hook},
			linear: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := tc.mat
			ds.DoubleSided = true
			got := renderSheet(&ds, tc.withTangents, false, tc.linear)

			refMat := tc.mat
			refMat.DoubleSided = false
			want := renderSheet(&refMat, tc.withTangents, true, tc.linear)

			if tc.mat.Alpha != AlphaHoldout {
				drewAny := false
				for y := 18; y < 54 && !drewAny; y += 3 {
					for x := 18; x < 54; x += 3 {
						if !closeRGB(at(got, x, y), at(single, x, y), 4) {
							drewAny = true
							break
						}
					}
				}
				if !drewAny {
					t.Fatalf("%s: double-sided back face did not draw over backdrop", tc.name)
				}
			}
			assertImagesMatch(t, tc.name, got, want, 1)
		})
	}

	// Specifically verify AlphaHoldout occludes geometry drawn AFTER it when viewed from behind.
	t.Run("holdout occludes from behind", func(t *testing.T) {
		renderHoldout := func(doubleSided bool) color.RGBA {
			s := NewScene()
			s.SetLook(Look{Background: bg, Lighting: DefaultLighting()})
			_, err := s.SetGeometry("occluder", doubleSidedSheet(0.9, 0, white, &Material{Shading: ShadeUnlit, Alpha: AlphaHoldout, DoubleSided: doubleSided}, false, false))
			check(t, err)
			_, err = s.SetGeometry("behind", doubleSidedSheet(0.9, -1.0, color.RGBA{40, 230, 90, 255}, &Material{Shading: ShadeUnlit}, false, true))
			check(t, err)
			f, err := s.Frame(backViewCamera(2.5), 48, 48)
			check(t, err)
			img, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			return at(img, 24, 24)
		}
		if c := renderHoldout(false); c.G < 200 {
			t.Fatalf("single-sided holdout occluded from behind: %v", c)
		}
		if c := renderHoldout(true); c != bg {
			t.Fatalf("double-sided holdout did not occlude behind mesh: got %v, want %v", c, bg)
		}
	})

	// Near-plane clipping splits a back-facing quad into two sub-triangles sharing
	// clipped vertices; verify shared clipped corners are never double-negated.
	t.Run("near-plane clipped back face", func(t *testing.T) {
		cam := backViewCamera(0.6)
		cam.Near = 0.4
		cam.Far = 10
		makeClipped := func(doubleSided, flipped bool) image.Image {
			s := NewScene()
			s.SetLook(Look{Background: bg, Lighting: lighting})
			mat := &Material{Shading: ShadePBR, DoubleSided: doubleSided, PBR: PBRStyle{Roughness: .35}, Normal: NormalStyle{Map: nm}}
			// Tilt sheet along Y so it straddles cam.Near (Y = 0.2).
			g := doubleSidedSheet(1.2, 0, color.RGBA{220, 200, 170, 255}, mat, true, flipped)
			id, err := s.SetGeometry("tilted", g)
			check(t, err)
			check(t, s.SetTransform(id, nt3dmath.RotationX(0.95)))
			f, err := s.Frame(cam, 64, 64)
			check(t, err)
			f.Linear = true
			img, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			return img
		}
		got := makeClipped(true, false)
		want := makeClipped(false, true)
		assertImagesMatch(t, "near-clipped back face", got, want, 1)
	})
}

// Double-sided opaque and cutout meshes cast shadows when lit on their back
// faces, without self-shadowing acne on the lit side.
func TestSoftwareDoubleSidedShadowCasting(t *testing.T) {
	cutTex := makeCheckerCutoutTexture(t)
	hook := testFacingCutoutHook(t)

	for _, light := range []struct {
		name string
		l    Light
	}{
		{
			name: "directional",
			l:    Light{Kind: DirectionalLight, Direction: nt3dmath.Vec3{Y: 1, Z: 0.15}, Color: white, Intensity: 1.2, Shadows: true},
		},
		{
			name: "spot",
			l:    Light{Kind: SpotLight, Position: nt3dmath.Vec3{Y: 2.5, Z: 0.2}, Direction: nt3dmath.Vec3{Y: -1, Z: -0.08}, Color: white, Intensity: 6, InnerAngle: 25, OuterAngle: 45, Shadows: true},
		},
		{
			name: "point",
			l:    Light{Kind: PointLight, Position: nt3dmath.Vec3{Y: 2.2, Z: 0.2}, Color: white, Intensity: 5, Shadows: true},
		},
	} {
		for _, matKind := range []string{"opaque", "cutout+hook"} {
			t.Run(light.name+"/"+matKind, func(t *testing.T) {
				render := func(doubleSided bool) (floorShadowed color.RGBA, casterFace color.RGBA) {
					s := NewScene()
					s.SetLook(Look{
						Background: color.RGBA{10, 10, 14, 255},
						Lighting: Lighting{
							Ambient: Ambient{Sky: color.RGBA{30, 30, 35, 255}, Ground: color.RGBA{20, 20, 25, 255}},
							Lights:  []Light{light.l},
						},
					})
					// Receiver wall at Y = -1.0 facing +Y toward the light at +Y.
					wall := doubleSidedSheet(1.6, -1.0, white, &Material{Phong: PhongStyle{}}, false, true)
					_, err := s.SetGeometry("wall", wall)
					check(t, err)

					// Caster at Y = 0 whose front faces -Y (away from the light at +Y!).
					var casterMat *Material
					if matKind == "opaque" {
						casterMat = &Material{DoubleSided: doubleSided}
					} else {
						casterMat = &Material{Alpha: AlphaCutout, Threshold: .5, DoubleSided: doubleSided, Texture: cutTex, Shader: hook}
					}
					caster := doubleSidedSheet(0.65, 0, color.RGBA{220, 180, 120, 255}, casterMat, false, false)
					id, err := s.SetGeometry("caster", caster)
					check(t, err)
					check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: -0.35})))

					// Sample onto the wall behind the caster from +Y offset toward +X.
					cam2 := DefaultCamera()
					cam2.Projection = Perspective
					cam2.Target = nt3dmath.Vec3{X: 0.1, Y: -1.0, Z: 0}
					cam2.Distance = 2.6
					cam2.Azimuth = 62
					cam2.Elevation = 0
					f2, err := s.Frame(cam2, 80, 80)
					check(t, err)
					f2.Complete = true
					img2, err := NewSoftwareRenderer().Render(f2)
					check(t, err)

					// Also view caster back face head-on from +Y to verify it is lit (not self-shadowed).
					fCaster, err := s.Frame(Camera{Projection: Perspective, Target: nt3dmath.Vec3{X: -0.35}, Distance: 2.0, Azimuth: 90, FOV: 45}, 48, 48)
					check(t, err)
					fCaster.Complete = true
					imgCaster, err := NewSoftwareRenderer().Render(fCaster)
					check(t, err)
					return minWallPixel(img2), at(imgCaster, 18, 18)
				}

				singleWall, _ := render(false)
				doubleWall, casterLit := render(true)
				if int(doubleWall.R)+int(doubleWall.G)+int(doubleWall.B) >= int(singleWall.R)+int(singleWall.G)+int(singleWall.B)-40 {
					t.Fatalf("double-sided caster did not darken receiver wall: single=%v double=%v", singleWall, doubleWall)
				}
				if casterLit.R < 90 {
					t.Fatalf("double-sided caster self-shadowed its own lit back face: %v", casterLit)
				}
			})
		}
	}
}

func minWallPixel(img image.Image) color.RGBA {
	b := img.Bounds()
	best := color.RGBA{255, 255, 255, 255}
	bestSum := 255 * 3
	for y := b.Min.Y + 12; y < b.Max.Y-12; y++ {
		for x := b.Min.X + 12; x < b.Max.X-12; x++ {
			c := at(img, x, y)
			// Wall is neutral gray/white (R == G == B within 5), unlike dark background or warm caster.
			if absDiffInt(int(c.R), int(c.B)) <= 6 && int(c.R) > 18 {
				if sum := int(c.R) + int(c.G) + int(c.B); sum < bestSum {
					bestSum = sum
					best = c
				}
			}
		}
	}
	return best
}

// Toggling DoubleSided via ApplyMaterial preserves SharedGeometry identity and
// splits single-sided and double-sided shared instances into separate batches.
func TestDoubleSidedSharedInstancingAndApplyMaterial(t *testing.T) {
	sheet := doubleSidedSheet(0.5, 0, white, &Material{Shading: ShadePBR, PBR: PBRStyle{Roughness: .5}}, false, false)
	sg, err := NewSharedGeometry(sheet)
	check(t, err)

	s := NewScene()
	a, err := s.SetShared("a", sg)
	check(t, err)
	b, err := s.SetShared("b", sg)
	check(t, err)
	c, err := s.SetShared("c", sg)
	check(t, err)
	check(t, s.SetTransform(a, nt3dmath.Translation(nt3dmath.Vec3{X: -1})))
	check(t, s.SetTransform(c, nt3dmath.Translation(nt3dmath.Vec3{X: 1})))

	fAllSingle, err := s.Frame(frontViewCamera(4), 64, 64)
	check(t, err)
	if st := fAllSingle.Stats(); st.Batches != 1 || st.Triangles != 6 {
		t.Fatalf("all single-sided stats = %+v, want 1 batch and 6 triangles", st)
	}

	// Make node b double-sided; Shared identity stays intact on all 3 nodes, while
	// FrameStats.Batches splits into 2 batches (single-sided {a,c} and double-sided {b}).
	check(t, s.ApplyMaterial(b, &Material{Shading: ShadePBR, DoubleSided: true, PBR: PBRStyle{Roughness: .5}}))
	fMixed, err := s.Frame(frontViewCamera(4), 64, 64)
	check(t, err)
	for i, d := range fMixed.Draws {
		if d.Shared == 0 || d.Shared != fAllSingle.Draws[0].Shared {
			t.Fatalf("draw %d lost SharedGeometry identity after ApplyMaterial(DoubleSided): %d", i, d.Shared)
		}
	}
	if st := fMixed.Stats(); st.Batches != 2 || st.Triangles != 6 {
		t.Fatalf("mixed single/double-sided stats = %+v, want 2 batches and 6 triangles", st)
	}
}

// CPU picking (both linear and BVH-indexed, including cutouts) and wireframe
// rendering honor Material.DoubleSided on back-facing triangles.
func TestPickAndWireframeHonorDoubleSided(t *testing.T) {
	cutTex := makeCheckerCutoutTexture(t)
	cam := backViewCamera(2.5)

	// 1. Small mesh (linear pick) + cutout pass-through.
	for _, doubleSided := range []bool{false, true} {
		s := NewScene()
		farWall := doubleSidedSheet(1.5, -1.0, color.RGBA{220, 30, 30, 255}, &Material{Shading: ShadeUnlit}, false, true)
		farID, err := s.SetGeometry("far", farWall)
		check(t, err)
		nearSheet := doubleSidedSheet(1.0, 0, white, &Material{Shading: ShadeUnlit, Alpha: AlphaCutout, Threshold: .5, DoubleSided: doubleSided, Texture: cutTex}, false, false)
		nearID, err := s.SetGeometry("near", nearSheet)
		check(t, err)

		f, err := s.Frame(cam, 80, 80)
		check(t, err)
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)

		hitOpaque, hitHole := false, false
		for y := 20; y < 60; y += 3 {
			for x := 20; x < 60; x += 3 {
				if x == y {
					continue // Skip exact diagonal shared by the two triangles.
				}
				c := at(img, x, y)
				hit := s.Pick(cam, f, float32(x)+.5, float32(y)+.5, 0)
				if hit == nil {
					t.Fatalf("doubleSided=%v at (%d,%d): unexpected nil pick", doubleSided, x, y)
				}
				if !doubleSided {
					if hit.Node != farID {
						t.Fatalf("single-sided back face was picked at (%d,%d): %+v", x, y, hit)
					}
					continue
				}
				// On double-sided cutout, red wall pixels must pick farID and tan cutout pixels must pick nearID.
				if c.R > 200 && c.G < 40 {
					if hit.Node == farID {
						hitHole = true
					}
				} else if c.G > 80 {
					if hit.Node == nearID {
						hitOpaque = true
					}
				}
			}
		}
		if doubleSided && (!hitOpaque || !hitHole) {
			t.Fatalf("double-sided cutout pick did not hit both opaque texels (%v) and holes (%v)", hitOpaque, hitHole)
		}
	}

	// 2. Large mesh (>= bvhLinear triangles) indexed by WarmPickIndices, picked from behind.
	grid, err := BuildHeightfield(Heightfield{
		NX: 20, NY: 20, MinX: -1, MaxX: 1, MinY: -1, MaxY: 1,
		Heights: make([]float32, 400),
		Color:   white,
	})
	check(t, err)
	// Heightfield faces +Z; view from -Z looking +Z (into its back face).
	underCam := DefaultCamera()
	underCam.Distance = 2.5
	underCam.Elevation = -89

	sSingle := NewScene()
	_, err = sSingle.SetGeometry("grid", grid)
	check(t, err)
	<-sSingle.WarmPickIndices()
	fSingle, err := sSingle.Frame(underCam, 64, 64)
	check(t, err)
	if h := sSingle.Pick(underCam, fSingle, 32.5, 32.5, 0); h != nil {
		t.Fatalf("BVH picked back face of single-sided mesh: %+v", h)
	}

	gridDouble := grid
	gridDouble.Material = &Material{DoubleSided: true}
	sDouble := NewScene()
	gridID, err := sDouble.SetGeometry("grid", gridDouble)
	check(t, err)
	<-sDouble.WarmPickIndices()
	fDouble, err := sDouble.Frame(underCam, 64, 64)
	check(t, err)
	if h := sDouble.Pick(underCam, fDouble, 32.5, 32.5, 0); h == nil || h.Node != gridID || math.IsNaN(float64(h.Depth)) {
		t.Fatalf("BVH failed to pick back face of double-sided mesh: %+v", h)
	}

	// 3. Wireframe draws a double-sided sheet viewed from behind and occludes a mesh edge behind it.
	sWire := NewScene()
	_, err = sWire.SetGeometry("sheet", doubleSidedSheet(0.9, 0, white, nil, false, false))
	check(t, err)
	wfSingle, err := sWire.Frame(cam, 40, 20)
	check(t, err)
	outSingle := wireRender(wfSingle, 40, 20)

	check(t, sWire.ApplyMaterial(Root, &Material{DoubleSided: true}))
	wfDouble, err := sWire.Frame(cam, 40, 20)
	check(t, err)
	outDouble := wireRender(wfDouble, 40, 20)
	if strings.Contains(outSingle, "·") {
		t.Fatalf("wireframe drew single-sided back face:\n%s", outSingle)
	}
	if !strings.Contains(outDouble, "·") {
		t.Fatalf("wireframe omitted double-sided back face:\n%s", outDouble)
	}
}

// A double-sided surface seen from behind is lit by each corner's own normal,
// negated: a sheet whose four corners lean four different ways draws as its
// explicitly reversed twin does, whose normals are already turned around.
func TestSoftwareDoubleSidedBackFaceKeepsEachCornersNormal(t *testing.T) {
	lean := []nt3dmath.Vec3{
		nt3dmath.Vec3{X: -.7, Y: -1}.Normalize(),
		nt3dmath.Vec3{X: .7, Y: -1}.Normalize(),
		nt3dmath.Vec3{Y: -1, Z: .7}.Normalize(),
		nt3dmath.Vec3{Y: -1, Z: -.7}.Normalize(),
	}
	render := func(flipped bool) image.Image {
		g := doubleSidedSheet(.85, 0, color.RGBA{190, 215, 245, 255}, &Material{DoubleSided: true}, false, flipped)
		for i := range g.Vertices {
			g.Vertices[i].Normal = lean[i]
			if flipped {
				g.Vertices[i].Normal = lean[i].Scale(-1)
			}
		}
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{18, 22, 30, 255}, Lighting: Lighting{
			Ambient: Ambient{Sky: color.RGBA{40, 40, 40, 255}, Ground: color.RGBA{40, 40, 40, 255}},
			Lights:  []Light{{Kind: DirectionalLight, Direction: nt3dmath.Vec3{X: -.45, Y: .75, Z: -.48}, Color: color.RGBA{255, 255, 255, 255}, Intensity: 1}},
		}})
		_, err := s.SetGeometry("sheet", g)
		check(t, err)
		f, err := s.Frame(backViewCamera(2.6), 72, 72)
		check(t, err)
		f.Complete = true
		img, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		return img
	}
	assertImagesMatch(t, "back face against its reversed twin", render(false), render(true), 2)
}
