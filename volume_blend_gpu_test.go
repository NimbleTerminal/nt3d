// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The GPU blends a volume toward another as the software renderer does, for
// every format, lit by its gradient and scattering light, and refuses a pair
// it would hold in bricks.
func TestGPUVolumeBlendMatchesSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
		from, to, _ := blendPair(t, format, [3]int{60, 44, 36})
		styles := blendStyles(from)
		cloud := styles["composited, lit"]
		cloud.Lighting = VolumeLighting{}
		cloud.Scattering = VolumeScattering{Direction: nt3dmath.Vec3{X: 1, Y: .3, Z: .5}, Intensity: 1.4, Color: color.RGBA{255, 220, 170, 255}, SkyIntensity: .5, GroundIntensity: .2, Forward: .7}
		styles["scattering"] = cloud
		for name, style := range styles {
			for _, blend := range []float32{0, .3, .8, 1} {
				style.Blend = blend
				s := NewScene()
				s.SetLook(Look{Background: color.RGBA{12, 16, 28, 255}})
				_, err := s.SetGeometry("volume", Geometry{Volume: from, VolumeNext: to, VolumeStyle: style})
				check(t, err)
				f, err := s.Frame(Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(from.Bounds(), 1), 128, 128)
				check(t, err)
				got, err := sess.RenderToImage(f)
				check(t, err)
				want, err := NewSoftwareRenderer().Render(f)
				check(t, err)
				if mean, far := volumeDiff(want, got); mean > .3 || far > .005 {
					t.Errorf("%s, %s, blended %v: differs from software by a mean of %.3f, %.2f%% far", format, name, blend, mean, far*100)
				}
			}
		}
	}
	from, to, _ := blendPair(t, VolumeUint8, [3]int{60, 44, 36})
	sess.SetVolumeBudget(VolumeBudget{Bytes: 50000})
	s := NewScene()
	_, err = s.SetGeometry("volume", Geometry{Volume: from, VolumeNext: to, VolumeStyle: VolumeStyle{Blend: .5}})
	check(t, err)
	f, err := s.Frame(DefaultCamera().Fit(from.Bounds(), 1), 32, 32)
	check(t, err)
	if _, err := sess.RenderToImage(f); !errors.Is(err, ErrVolume) {
		t.Errorf("a blend of two volumes in bricks: %v, want ErrVolume", err)
	}
}

// A frame made by hand with a volume that cannot be blended toward is refused
// before any of it reaches the device.
func TestGPUVolumeBlendRefusesWhatDoesNotSuit(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	from, _, _ := blendPair(t, VolumeUint8, [3]int{20, 20, 20})
	shorts, _, _ := blendPair(t, VolumeInt16, [3]int{20, 20, 20})
	larger, _, _ := blendPair(t, VolumeUint8, [3]int{30, 20, 20})
	for name, next := range map[string]*Volume{"of another format": shorts, "of another size": larger, "not from NewVolume": {}} {
		_, _, f := volumeFrame(t, from, VolumeStyle{}, DefaultCamera(), 32, 32)
		f.Draws[0].Geometry.VolumeNext, f.Draws[0].Geometry.VolumeStyle.Blend = next, .5
		if _, err := sess.RenderToImage(f); !errors.Is(err, ErrVolume) {
			t.Errorf("a next volume %s: %v, want ErrVolume", name, err)
		}
	}
}

// A field that goes on from moment to moment uploads each once: the next when
// a geometry first has it, or Upload stages it; nothing as the blend goes
// on, or when the next becomes the first; and lets go of the one it has left.
func TestGPUVolumeBlendGoesOnWithoutUploadingAgain(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	size := [3]int{64, 64, 64}
	moment := func(k int) *Volume {
		data := make([]uint8, 64*64*64)
		for i := range data {
			x, y, z := i%64-20-6*k, i/64%64-32, i/64/64-32
			data[i] = uint8(max(0, 255-(x*x+y*y+z*z)))
		}
		return newTestVolume(t, VolumeGrid{Size: size, Uint8: data})
	}
	m := []*Volume{moment(0), moment(1), moment(2)}
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	camera := DefaultCamera().Fit(m[0].Bounds(), 1)
	step := func(first int, blend float32) int64 {
		t.Helper()
		_, err := s.SetGeometry("volume", Geometry{Volume: m[first], VolumeNext: m[first+1], VolumeStyle: VolumeStyle{Mode: VolumeComposite, Range: [2]float32{0, 255}, OpacityLength: 4, Blend: blend,
			Scattering: VolumeScattering{Direction: nt3dmath.Vec3{X: 1}, Intensity: 1, SkyIntensity: .4}}})
		check(t, err)
		f, err := s.Frame(camera, 96, 96)
		check(t, err)
		sess.ResetUploadStats()
		got, err := sess.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .3 || far > .005 {
			t.Errorf("moment %d, blended %v: differs from software by a mean of %.3f, %.2f%% far", first, blend, mean, far*100)
		}
		return sess.UploadStats().EncodeBytes
	}
	const volume, light, small = 64 * 64 * 64, 64 * 64 * 64 * 10, 8192
	if n := step(0, 0); n < 2*volume+light || n > 2*volume+light+small {
		t.Errorf("the first frame uploaded %d bytes; want both moments and the first one's light, %d", n, 2*volume+light)
	}
	if n := step(0, .2); n < light || n > light+small {
		t.Errorf("the first blended frame uploaded %d bytes; want the next moment's light, %d", n, light)
	}
	if n := step(0, .7); n > small {
		t.Errorf("going on blending uploaded %d bytes", n)
	}
	// The next moment comes, with another to go toward, staged beforehand.
	_, err = s.SetGeometry("volume", Geometry{Volume: m[1], VolumeNext: m[2]})
	check(t, err)
	f, err := s.Frame(camera, 96, 96)
	check(t, err)
	if bytes, _, err := sess.UploadRemaining(f); err != nil || bytes != volume {
		t.Errorf("%d bytes remain to stage, %v; want the moment to come, %d", bytes, err, volume)
	}
	if _, _, err := sess.Upload(f, 0); err != nil {
		t.Fatal(err)
	}
	if n := step(1, 0); n > small {
		t.Errorf("the next moment, come, uploaded %d bytes", n)
	}
	if n := len(sess.g.volumes.held); n != 2 {
		t.Errorf("the session holds %d moments; want the two it blends", n)
	}
}
