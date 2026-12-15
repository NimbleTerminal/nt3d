// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The volume shader lights a volume by its gradient as the software ray
// marcher does: with the light at the camera and fixed in the scene, with
// a highlight, with gradient opacity, with opacity stops apart from color
// and a section transfer function, on a turned and unevenly scaled node,
// for every kind of texture, whole and in bricks. Lighting multiplies
// what the two renderers already differ by, so the mean may reach half a
// level; the far pixels are as in TestGPUVolumeMatchesSoftware.
func TestGPUVolumeLightingMatchesSoftware(t *testing.T) {
	for _, bricked := range []bool{false, true} {
		_, _, dev := newTestHostDevice(t)
		sess, err := NewGPUSession(dev)
		check(t, err)
		if bricked {
			real := volumeTextureLimit
			volumeTextureLimit = func(*wgpu.Device) uint32 { return 100 }
			defer func() { volumeTextureLimit = real }()
		}
		for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeFloat32} {
			v := testPhantom(t, format, [3]int{105, 40, 36}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
			center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
			opacity := []VolumeOpacityStop{{.05, 0}, {.3, .15}, {.7, .5}, {1, 1}}
			plane := VolumeClip{Normal: nt3dmath.Vec3{X: 1, Y: .2}, Offset: center.X - 6}
			for name, c := range map[string]struct {
				style     VolumeStyle
				transform nt3dmath.Mat4
			}{
				"headlight": {VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, Lighting: VolumeLighting{Ambient: .25, Diffuse: .75, Edge: .05}}, nt3dmath.Identity()},
				"a fixed light and a highlight": {VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, Opacity: opacity,
					Lighting: VolumeLighting{Ambient: .2, Diffuse: .7, Specular: .4, Shininess: 20, Direction: nt3dmath.Vec3{X: -1, Y: .5, Z: 1}, Edge: .08}}, nt3dmath.Identity()},
				"gradient opacity, turned and stretched": {VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, OpacityLength: 2,
					Lighting: VolumeLighting{Ambient: .3, Diffuse: .7, GradientOpacity: .8, Edge: .04}},
					nt3dmath.Translation(center).Mul(nt3dmath.RotationZ(.6)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1, Y: 1.4, Z: .8})).Mul(nt3dmath.Translation(center.Scale(-1)))},
				"clipped, with a section of its own colors": {VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, Opacity: opacity, Clip: []VolumeClip{plane},
					Sections:        []VolumeSection{{Plane: plane, Transfer: true}},
					SectionTransfer: []VolumeStop{{0, color.RGBA{0, 0, 40, 255}}, {.5, color.RGBA{40, 200, 120, 255}}, {1, color.RGBA{255, 255, 200, 255}}},
					Lighting:        VolumeLighting{Ambient: .3, Diffuse: .7, Specular: .2}}, nt3dmath.Identity()},
			} {
				s, id := phantomScene(t, v, c.style)
				check(t, s.SetTransform(id, c.transform))
				f, err := s.Frame(Camera{Projection: Perspective, Elevation: 30, Azimuth: 55}.Fit(v.Bounds(), 1), 128, 128)
				check(t, err)
				got, err := sess.RenderToImage(f)
				check(t, err)
				if res, _ := sess.VolumeResidency(v); res.Whole == bricked || !res.Complete() {
					t.Fatalf("the volume is held as %+v; want bricked %v", res, bricked)
				}
				want, err := NewSoftwareRenderer().Render(f)
				check(t, err)
				mean, far := volumeDiff(want, got)
				if mean > .5 || far > .005 {
					t.Errorf("bricked %v, %s, %s: differs from software by a mean of %.3f, %.2f%% far", bricked, format, name, mean, far*100)
				}
				unlit := c.style
				unlit.Lighting = VolumeLighting{}
				check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: unlit}))
				f, err = s.Frame(Camera{Projection: Perspective, Elevation: 30, Azimuth: 55}.Fit(v.Bounds(), 1), 128, 128)
				check(t, err)
				plain, err := sess.RenderToImage(f)
				check(t, err)
				if mean, _ := volumeDiff(plain, got); mean < .1 {
					t.Errorf("bricked %v, %s, %s: lighting changed the picture by only %.3f", bricked, format, name, mean)
				}
			}
		}
		check(t, sess.Close())
	}
}
