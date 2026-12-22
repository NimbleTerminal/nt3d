// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// casterScene is a floor under a grid of small casters, one of every kind a
// shadow map draws with a pipeline of its own, and where each one stands.
func casterScene(t *testing.T) (s *Scene, centers map[string]nt3dmath.Vec3) {
	t.Helper()
	holes := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	holes.SetNRGBA(0, 0, color.NRGBA{255, 255, 255, 255})
	holes.SetNRGBA(1, 1, color.NRGBA{255, 255, 255, 255})
	cut, err := NewTexture(holes)
	check(t, err)
	layers, err := NewTextureArray([]image.Image{holes, holes}, TextureOptions{})
	check(t, err)
	hook, err := NewMaterialShader(`
fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> { return vec4<f32>(in.color.rgb, select(0.0, 1.0, in.uv.y < 0.5)); }`,
		func(in MaterialColorInput) [4]float32 {
			c := in.Color
			c[3] = 0
			if in.UV.V < .5 {
				c[3] = 1
			}
			return c
		})
	check(t, err)
	patch := func(m *Material) Geometry {
		g := quad(.35, 0, white, m, false)
		g.UV = []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
		if m.layered() {
			g.Layer = []uint16{1, 1, 1, 1}
		}
		return g
	}
	box := Geometry{Boxes: []Box{{Min: nt3dmath.Vec3{X: -.35, Y: -.35, Z: -.05}, Size: nt3dmath.Vec3{X: .7, Y: .7, Z: .1}, Color: white}}}
	kinds := []struct {
		name    string
		g       Geometry
		clipped bool
	}{
		{"mesh", patch(nil), false},
		{"double-sided mesh", patch(&Material{DoubleSided: true}), false},
		{"box", box, false},
		{"cutout", patch(&Material{Texture: cut, Alpha: AlphaCutout}), false},
		{"double-sided cutout", patch(&Material{Texture: cut, Alpha: AlphaCutout, DoubleSided: true}), false},
		{"layered cutout", patch(&Material{Texture: layers, Alpha: AlphaCutout}), false},
		{"hooked cutout", patch(&Material{Texture: cut, Alpha: AlphaCutout, Shader: hook}), false},
		{"clipped mesh", patch(nil), true},
		{"clipped double-sided mesh", patch(&Material{DoubleSided: true}), true},
		{"clipped box", box, true},
		{"clipped texture", patch(&Material{Texture: twoTexel(t)}), true},
		{"clipped cutout", patch(&Material{Texture: cut, Alpha: AlphaCutout}), true},
	}
	s, centers = NewScene(), map[string]nt3dmath.Vec3{}
	_, err = s.SetGeometry("floor", quad(3, -1, white, nil, false))
	check(t, err)
	for i, k := range kinds {
		at := nt3dmath.Vec3{X: -1.5 + 1.2*float32(i%4), Y: -1.2 + 1.2*float32(i/4), Z: .3}
		id, err := s.SetGeometry(k.name, k.g)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(at)))
		if k.clipped {
			check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{Y: 1}}}))
		}
		centers[k.name] = at
	}
	return s, centers
}

// Every kind of caster is drawn into one map, whichever fragment stage cuts
// it: opaque meshes and boxes beside cutouts and what clip planes cut, each
// casting on the GPU the shadow it casts in software, from a directional
// light's one face and a point light's six.
func TestGPUEveryKindOfCasterMatchesSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	s, centers := casterScene(t)
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 2.2, 60)
	ambient := Ambient{Sky: white, Ground: white, Intensity: .3}
	for name, light := range map[string]Light{
		"directional": {Direction: nt3dmath.Vec3{X: .45, Z: 1}, Intensity: .7, Shadows: true},
		"point":       {Kind: PointLight, Position: nt3dmath.Vec3{X: 1.5, Z: 4}, Intensity: .7, Range: 16, Shadows: true},
	} {
		s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: Lighting{Ambient: ambient, Lights: []Light{light}}})
		f, err := s.Frame(camera, 240, 240)
		check(t, err)
		got, err := sess.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		mean, far := volumeDiff(want, got)
		t.Logf("%s: mean %.3f, %.2f%% far", name, mean, far*100)
		if mean > 1 || far > .02 {
			t.Errorf("%s: the GPU differs from software by a mean of %.3f, %.2f%% far", name, mean, far*100)
		}
		if name == "point" {
			f.Lighting.Lights[0].Shadows = false
			unshadowed, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			if _, changed := volumeDiff(unshadowed, want); changed < .05 {
				t.Errorf("point: the casters shade only %.2f%% of the picture", changed*100)
			}
			continue
		}
		// The floor left of each caster, where its shadow falls: as dark as
		// in software, and darker somewhere than the lit floor.
		for caster, c := range centers {
			shadowed, differ, total := 0, 0, 0
			for dy := float32(-.3); dy <= .3; dy += .05 {
				for dx := float32(-.8); dx <= -.42; dx += .05 {
					x, y := pixel(f, nt3dmath.Vec3{X: c.X + dx, Y: c.Y + dy, Z: -1})
					g, w := at(got, x, y), at(want, x, y)
					total++
					if w.R < 150 {
						shadowed++
					}
					if !closeRGB(g, w, 12) {
						differ++
					}
				}
			}
			if shadowed < total/8 {
				t.Errorf("the %s shades %d of %d samples of the floor beside it in software: nothing to compare", caster, shadowed, total)
			}
			if differ > total/6 {
				t.Errorf("the %s's shadow differs from software's at %d of %d samples", caster, differ, total)
			}
		}
	}
}
