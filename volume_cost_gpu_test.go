// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"context"
	"image/color"
	"math"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// shellsSource is a field given by a formula, nested shells about the
// middle of a grid with a wedge cut out, so that a grid of any size is
// supplied without being held: 8-bit samples.
type shellsSource struct{ size [3]int }

func (s shellsSource) ReadVolume(_ context.Context, start, size [3]int, dst VolumeSamples) error {
	at := 0
	half := float64(min(s.size[0], s.size[1], s.size[2])) / 2
	for k := range size[2] {
		z := float64(start[2]+k) - float64(s.size[2])/2
		for j := range size[1] {
			y := float64(start[1]+j) - float64(s.size[1])/2
			for i := range size[0] {
				x := float64(start[0]+i) - float64(s.size[0])/2
				r := math.Sqrt(x*x+y*y+z*z) / half
				v := 0.0
				if r < 1 && !(x > 0 && y > 0) {
					v = .5 + .5*math.Cos(r*18)
					v *= 1 - r
				}
				dst.Uint8[at] = uint8(v * 255)
				at++
			}
		}
	}
	return nil
}

// TestGPUVolumeCostBySize times volumes of the sizes an application draws,
// held whole and in bricks, unlit and lit, on grids that are even and
// strongly uneven, and a volume larger than the budget, for the record in
// docs/performance/volume.md. It checks only that each is drawn complete,
// or as complete as its budget allows.
func TestGPUVolumeCostBySize(t *testing.T) {
	if testing.Short() {
		t.Skip("times large volumes")
	}
	_, _, dev := newTestHostDevice(t)
	const w, h = 640, 480
	lit := VolumeLighting{Ambient: .3, Diffuse: .7, Specular: .2}
	type grid struct {
		name    string
		format  VolumeFormat
		size    [3]int
		spacing nt3dmath.Vec3
	}
	even := nt3dmath.Vec3{X: 1, Y: 1, Z: 1}
	for _, g := range []grid{
		{"128x128x128", VolumeInt16, [3]int{128, 128, 128}, even},
		{"256x256x256", VolumeInt16, [3]int{256, 256, 256}, even},
		{"512x512x128", VolumeInt16, [3]int{512, 512, 128}, even},
		{"512x512x128 at 1x1x4", VolumeInt16, [3]int{512, 512, 128}, nt3dmath.Vec3{X: 1, Y: 1, Z: 4}},
		{"512x512x512", VolumeUint8, [3]int{512, 512, 512}, even},
	} {
		held := testPhantom(t, g.format, g.size, g.spacing)
		for _, bricked := range []bool{false, true} {
			v := held
			if bricked {
				v, _ = sourced(t, held, 0)
			}
			for name, style := range map[string]VolumeStyle{
				"MIP":       {},
				"composite": {Mode: VolumeComposite, Transfer: benchVolumeTransfer, OpacityLength: 4},
				"lit":       {Mode: VolumeComposite, Transfer: benchVolumeTransfer, OpacityLength: 4, Lighting: lit},
			} {
				sess, err := NewGPUSession(dev)
				check(t, err)
				s := NewScene()
				s.SetLook(Look{Background: color.RGBA{A: 255}})
				_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
				check(t, err)
				camera := Camera{Projection: Perspective, Elevation: 20, Azimuth: 30}.Fit(v.Bounds(), 1)
				f, err := s.Frame(camera, w, h)
				check(t, err)
				start := time.Now()
				_, err = sess.RenderToImage(f)
				check(t, err)
				first := time.Since(start)
				res, _ := sess.VolumeResidency(v)
				if !res.Complete() || res.Whole == bricked {
					t.Fatalf("%s: residency %+v", g.name, res)
				}
				const frames = 16
				best, total := time.Hour, time.Duration(0)
				for range frames {
					camera = camera.Orbit(7, 1)
					f, err := s.Frame(camera, w, h)
					check(t, err)
					start := time.Now()
					_, err = sess.RenderToImage(f)
					check(t, err)
					d := time.Since(start)
					best, total = min(best, d), total+d
				}
				res, _ = sess.VolumeResidency(v)
				how := "whole"
				if bricked {
					how = "bricks"
				}
				t.Logf("%-22s %-7s %-6s %-9s first frame %7.1f ms, then mean %6.2f ms, best %6.2f ms; %5.1f MB of textures, %d of %d bricks",
					g.name, g.format, how, name, float64(first.Microseconds())/1000, float64(total.Microseconds())/1000/frames, float64(best.Microseconds())/1000,
					float64(res.Bytes)/(1<<20), res.Held, res.Bricks)
				check(t, sess.Close())
			}
		}
	}

	// A logical volume twice the budget: 1024×1024×512 bytes from a formula.
	size := [3]int{1024, 1024, 512}
	v, err := NewVolume(VolumeGrid{Size: size, Source: shellsSource{size}, Format: VolumeUint8, Range: [2]float32{0, 255}, CacheBytes: 64 << 20})
	check(t, err)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	sess.SetVolumeBudget(VolumeBudget{Bytes: 256 << 20})
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, Transfer: benchVolumeTransfer, OpacityLength: 6}})
	check(t, err)
	camera := Camera{Projection: Perspective, Elevation: 20, Azimuth: 30}.Fit(v.Bounds(), 1)
	f, err := s.Frame(camera, w, h)
	check(t, err)
	start := time.Now()
	_, err = sess.RenderToImage(f)
	check(t, err)
	first := time.Since(start)
	res, _ := sess.VolumeResidency(v)
	best, total := time.Hour, time.Duration(0)
	for range 8 {
		camera = camera.Orbit(4, 1)
		f, err := s.Frame(camera, w, h)
		check(t, err)
		start := time.Now()
		_, err = sess.RenderToImage(f)
		check(t, err)
		d := time.Since(start)
		best, total = min(best, d), total+d
	}
	after, _ := sess.VolumeResidency(v)
	t.Logf("1024x1024x512 uint8 from a source, %.0f MB of samples under a budget of 256 MB: first frame %.0f ms reading and uploading %d of %d bricks (%d wanted, %d missing, %.0f MB of textures); then mean %.1f ms, best %.1f ms a frame while orbiting, %d more uploads and %d evictions",
		float64(v.ByteSize())/(1<<20), float64(first.Microseconds())/1000, res.Held, res.Bricks, res.Wanted, res.Missing, float64(res.Bytes)/(1<<20),
		float64(total.Microseconds())/1000/8, float64(best.Microseconds())/1000, after.Uploads-res.Uploads, after.Evictions-res.Evictions)
	if res.Bytes > 256<<20 {
		t.Errorf("the bricks take %d bytes, over the budget", res.Bytes)
	}
	// And under a quarter of that, where what the view shows does not fit:
	// the nearest bricks in full and the rest from the coarse copy.
	tight, err := NewGPUSession(dev)
	check(t, err)
	defer tight.Close()
	tight.SetVolumeBudget(VolumeBudget{Bytes: 64 << 20})
	start = time.Now()
	_, err = tight.RenderToImage(f)
	check(t, err)
	first = time.Since(start)
	res, _ = tight.VolumeResidency(v)
	best, total = time.Hour, 0
	for range 8 {
		camera = camera.Orbit(4, 1)
		f, err := s.Frame(camera, w, h)
		check(t, err)
		start := time.Now()
		_, err = tight.RenderToImage(f)
		check(t, err)
		d := time.Since(start)
		best, total = min(best, d), total+d
	}
	after, _ = tight.VolumeResidency(v)
	t.Logf("the same under a budget of 64 MB: first frame %.0f ms, %d bricks in full and %d coarse of %d wanted (%.0f MB of textures); then mean %.1f ms, best %.1f ms a frame while orbiting, %d more uploads and %d evictions",
		float64(first.Microseconds())/1000, res.Resident, res.Coarse, res.Wanted, float64(res.Bytes)/(1<<20),
		float64(total.Microseconds())/1000/8, float64(best.Microseconds())/1000, after.Uploads-res.Uploads, after.Evictions-res.Evictions)
	if !res.Covered() || res.Complete() || res.Bytes > 64<<20 {
		t.Errorf("under 64 MB: residency %+v; want the view covered, not complete, within budget", res)
	}
}
