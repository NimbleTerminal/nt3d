// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// phantomLabels is labels for a phantom of a size: a ball of label 1, a
// box of label 2 beside it, and a slab of label 3.
func phantomLabels(t *testing.T, size [3]int) *VolumeLabels {
	t.Helper()
	data := make([]uint8, size[0]*size[1]*size[2])
	for k := range size[2] {
		for j := range size[1] {
			for i := range size[0] {
				at := i + size[0]*(j+size[1]*k)
				dx, dy, dz := float32(i-size[0]/3), float32(j-size[1]/2), float32(k-size[2]/2)*2
				switch {
				case dx*dx+dy*dy+dz*dz < 14*14:
					data[at] = 1
				case i > size[0]/2 && i < size[0]/2+22 && j > 6 && j < 26 && k > 8 && k < 28:
					data[at] = 2
				case k < 4:
					data[at] = 3
				}
			}
		}
	}
	l, err := NewVolumeLabels(size, data)
	check(t, err)
	return l
}

// The volume shader draws labels as the software ray marcher does: filled
// and outlined on sections, as hazes in the composited volume, hidden
// ones not at all, over a volume held whole and one in bricks. A brush's
// Update is uploaded as the box it changed, and no more.
func TestGPUVolumeLabelsMatchSoftware(t *testing.T) {
	size := [3]int{105, 40, 36}
	for _, bricked := range []bool{false, true} {
		_, _, dev := newTestHostDevice(t)
		sess, err := NewGPUSession(dev)
		check(t, err)
		if bricked {
			real := volumeTextureLimit
			volumeTextureLimit = func(*wgpu.Device) uint32 { return 110 }
			defer func() { volumeTextureLimit = real }()
		}
		labels := phantomLabels(t, size)
		v := testPhantom(t, VolumeInt16, size, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
		if bricked {
			// From a source: drawn in bricks whatever the device holds.
			v, _ = sourced(t, v, 0)
		}
		center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
		axial := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: center.Z - 2}
		oblique := VolumeClip{Normal: nt3dmath.Vec3{X: 1, Y: .4, Z: .2}, Offset: center.X - 8}
		palette := []VolumeLabel{{}, {Color: color.RGBA{255, 90, 30, 150}, Solid: .2}, {Color: color.RGBA{60, 220, 255, 255}, Outline: true, Solid: .05}, {Color: color.RGBA{255, 255, 0, 255}, Hidden: true}}
		camera := Camera{Projection: Perspective, Elevation: 30, Azimuth: 55}.Fit(v.Bounds(), 1)
		for name, style := range map[string]VolumeStyle{
			"marks on a cut face":    {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{axial}, Sections: []VolumeSection{{Plane: axial}}, Labels: palette},
			"marks across a maximum": {Sections: []VolumeSection{{Plane: oblique, Opacity: .8}, {Plane: axial, Transfer: true}}, Labels: palette},
			"solid in the volume":    {Mode: VolumeComposite, Transfer: brickTransfer, OpacityLength: 3, Labels: palette},
			"solid, lit, with a slab cut": {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{oblique}, Lighting: VolumeLighting{Ambient: .3, Diffuse: .7},
				Sections: []VolumeSection{{Plane: oblique, Thickness: 5, Slab: VolumeSlabMax}}, Labels: palette},
		} {
			s := NewScene()
			s.SetLook(Look{Background: color.RGBA{12, 16, 28, 255}})
			_, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style, VolumeLabels: labels})
			check(t, err)
			f, err := s.Frame(camera, 128, 128)
			check(t, err)
			got, err := sess.RenderToImage(f)
			check(t, err)
			if res, _ := sess.VolumeResidency(v); res.Whole == bricked || !res.Complete() {
				t.Fatalf("the volume is held as %+v; want bricked %v", res, bricked)
			}
			want, err := NewSoftwareRenderer().Render(f)
			check(t, err)
			if mean, far := volumeDiff(want, got); mean > .5 || far > .005 {
				t.Errorf("bricked %v, %s: differs from software by a mean of %.3f, %.2f%% far", bricked, name, mean, far*100)
			}
			_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
			check(t, err)
			f2, err := s.Frame(camera, 128, 128)
			check(t, err)
			plain, err := sess.RenderToImage(f2)
			check(t, err)
			if mean, _ := volumeDiff(plain, got); mean < .2 {
				t.Errorf("bricked %v, %s: the labels changed the picture by only %.3f", bricked, name, mean)
			}
		}

		// A brush stroke: one small box of labels.
		style := VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{axial}, Sections: []VolumeSection{{Plane: axial}}, Labels: palette}
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{12, 16, 28, 255}})
		_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style, VolumeLabels: labels})
		check(t, err)
		f, err := s.Frame(camera, 128, 128)
		check(t, err)
		before, err := sess.RenderToImage(f)
		check(t, err)
		sess.ResetUploadStats()
		stroke := make([]uint8, 12*10*6)
		for i := range stroke {
			stroke[i] = 1
		}
		check(t, labels.Update([3]int{70, 8, 14}, [3]int{12, 10, 6}, stroke))
		after, err := sess.RenderToImage(f)
		check(t, err)
		stats := sess.UploadStats()
		if stats.EncodeBytes < int64(len(stroke)) || stats.EncodeBytes > int64(len(stroke))+4096 || stats.EncodeTextures != 0 {
			t.Errorf("bricked %v: a stroke of %d labels uploaded %d bytes and %d textures", bricked, len(stroke), stats.EncodeBytes, stats.EncodeTextures)
		}
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, after); mean > .5 || far > .005 {
			t.Errorf("bricked %v: after a stroke, differs from software by a mean of %.3f, %.2f%% far", bricked, mean, far*100)
		}
		if mean, _ := volumeDiff(before, after); mean < .05 {
			t.Errorf("bricked %v: the stroke changed the picture by only %.3f", bricked, mean)
		}
		sess.ResetUploadStats()
		if _, err := sess.RenderToImage(f); err != nil {
			t.Fatal(err)
		}
		if stats := sess.UploadStats(); stats.EncodeBytes > 4096 {
			t.Errorf("bricked %v: a frame with nothing changed uploaded %d bytes", bricked, stats.EncodeBytes)
		}
		held := sess.g.volumes.labels[labels.id]
		check(t, sess.Close())
		if held == nil || held.shared.refs != 0 {
			t.Errorf("bricked %v: closing the session left the labels held", bricked)
		}
	}
}

// A brush that changes a single label of a volume drawn in bricks uploads
// that label, and the volume is drawn on as it was.
func TestGPUVolumeLabelsChangeOneAtATimeInBricks(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v, _ := sourced(t, testPhantom(t, VolumeInt16, [3]int{105, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1}), 0)
	labels, err := NewVolumeLabels(v.Size(), make([]uint8, 105*45*40))
	check(t, err)
	cut := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 20}
	s := NewScene()
	_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeLabels: labels, VolumeStyle: VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer,
		Clip: []VolumeClip{cut}, Sections: []VolumeSection{{Plane: cut}}, Labels: []VolumeLabel{{}, {Color: color.RGBA{255, 0, 0, 255}}}}})
	check(t, err)
	for i := range 4 {
		f, err := s.Frame(DefaultCamera().Fit(v.Bounds(), 1), 96, 96)
		check(t, err)
		got, err := sess.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .5 || far > .005 {
			t.Errorf("after %d labels, differs from software by a mean of %.3f, %.2f%% far", i, mean, far*100)
		}
		check(t, labels.Update([3]int{50 + i, 20, 20}, [3]int{1, 1, 1}, []uint8{1}))
	}
}
