// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The GPU lights a volume from within as the software renderer does: for
// every format, held whole and in bricks, with the light at the side, behind
// and below, on a turned node, clipped, with its gradient lighting besides,
// and from inside.
func TestGPUVolumeScatteringMatchesSoftware(t *testing.T) {
	sun := VolumeScattering{Color: color.RGBA{255, 220, 170, 255}, Intensity: 1.4, Sky: color.RGBA{120, 170, 255, 255}, SkyIntensity: .5, Ground: color.RGBA{120, 110, 60, 255}, GroundIntensity: .3, Forward: .75}
	for _, bricked := range []bool{false, true} {
		for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
			limit := uint32(2048)
			if bricked {
				limit = 100
			}
			sess, err := NewGPUSession(brickedDevice(t, limit))
			check(t, err)
			v := testPhantom(t, format, [3]int{105, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1.5, Z: 2})
			center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
			for name, c := range map[string]struct {
				toward nt3dmath.Vec3
				camera Camera
				change func(*VolumeStyle)
			}{
				"from the side": {nt3dmath.Vec3{X: 1, Y: .3, Z: .4}, Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(v.Bounds(), 1), nil},
				"from behind":   {nt3dmath.Vec3{X: -1, Y: -.9, Z: .1}, Camera{Projection: Perspective, Elevation: 5, Azimuth: 40}.Fit(v.Bounds(), 1), nil},
				"clipped and lit": {nt3dmath.Vec3{Y: 1, Z: -.4}, DefaultCamera().Fit(v.Bounds(), 1), func(s *VolumeStyle) {
					s.Lighting.Diffuse, s.Lighting.Ambient = .6, .4
					s.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: 1, Z: .3}, Offset: center.X}}
				}},
				"from inside": {nt3dmath.Vec3{Z: 1}, Camera{Projection: Perspective, FOV: 70, Near: .5, Far: 400}.LookAt(center.Add(nt3dmath.Vec3{X: 20}), center.Add(nt3dmath.Vec3{X: -30, Y: 5})), func(s *VolumeStyle) { s.OpacityLength = 9 }},
			} {
				style := VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, OpacityLength: 3, Scattering: sun}
				style.Scattering.Direction = c.toward
				if c.change != nil {
					c.change(&style)
				}
				s, _ := phantomScene(t, v, style)
				f, err := s.Frame(c.camera, 128, 128)
				check(t, err)
				got, err := sess.RenderToImage(f)
				check(t, err)
				want, err := NewSoftwareRenderer().Render(f)
				check(t, err)
				if res, _ := sess.VolumeResidency(v); res.Whole == bricked {
					t.Fatalf("held as %+v; want bricked %v", res, bricked)
				}
				mean, far := volumeDiff(want, got)
				t.Logf("%s, bricked %v, %s: mean %.3f, %.2f%% far", format, bricked, name, mean, far*100)
				if mean > .3 || far > .005 {
					t.Errorf("%s, bricked %v, %s: differs from software by a mean of %.3f, %.2f%% far", format, bricked, name, mean, far*100)
				}
			}
			check(t, sess.Close())
		}
	}
}

// A light that moves uploads its own grid, and no samples; a camera that
// moves, nothing; and nodes that show one volume keep lights of their own.
func TestGPUVolumeLightIsAllThatMoves(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{64, 64, 64}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	show := func(name string, x float32, toward nt3dmath.Vec3) {
		id, err := s.SetGeometry(name, Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, OpacityLength: 4, Scattering: VolumeScattering{Direction: toward, Intensity: 1.5}}})
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: x})))
	}
	camera := DefaultCamera()
	draw := func() GPUUploadStats {
		t.Helper()
		f, err := s.Frame(camera.Fit(s.Bounds(), 1), 96, 96)
		check(t, err)
		sess.ResetUploadStats()
		got, err := sess.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .3 || far > .005 {
			t.Errorf("differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
		}
		return sess.UploadStats()
	}
	show("a", 0, nt3dmath.Vec3{X: 1})
	show("b", 80, nt3dmath.Vec3{X: -1})
	draw()
	camera = camera.Orbit(50, 10)
	if stats := draw(); stats.EncodeBytes > 8192 || stats.EncodeTextures != 0 {
		t.Errorf("a turn of the camera uploaded %d bytes, %d textures", stats.EncodeBytes, stats.EncodeTextures)
	}
	show("a", 0, nt3dmath.Vec3{Y: 1})
	if stats, grid := draw(), int64(64*64*64*2); stats.EncodeBytes < grid || stats.EncodeBytes > grid+8192 || stats.EncodeTextures != 0 {
		t.Errorf("moving one light uploaded %d bytes and %d textures; want its grid, %d", stats.EncodeBytes, stats.EncodeTextures, grid)
	}
}
