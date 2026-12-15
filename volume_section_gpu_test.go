// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// The volume shader draws sections as the software ray marcher does: in the
// middle of a composited volume and across a maximum projection, tinted
// and colored by the transfer function, with windows of their own, as
// slabs reduced each way, facing the camera, several at once, and behind
// an opaque mesh; from a volume held whole and from one in bricks; in
// linear light and in encoded color. The tolerances are those of
// TestGPUVolumeMatchesSoftware.
func TestGPUVolumeSectionsMatchSoftware(t *testing.T) {
	for _, bricked := range []bool{false, true} {
		_, _, dev := newTestHostDevice(t)
		sess, err := NewGPUSession(dev)
		check(t, err)
		if bricked {
			real := volumeTextureLimit
			volumeTextureLimit = func(*wgpu.Device) uint32 { return 100 }
			defer func() { volumeTextureLimit = real }()
		}
		for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16} {
			v := testPhantom(t, format, [3]int{105, 40, 36}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
			lo, hi := v.Range()
			center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
			axial := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: center.Z - 3}
			oblique := VolumeClip{Normal: nt3dmath.Vec3{X: 1, Y: .4, Z: .2}, Offset: center.X + 2}
			for name, style := range map[string]VolumeStyle{
				"in a composited volume": {Mode: VolumeComposite, Transfer: brickTransfer, Sections: []VolumeSection{{Plane: axial, Opacity: .7}}},
				"across a maximum":       {Sections: []VolumeSection{{Plane: oblique, Opacity: .6, Color: color.RGBA{255, 190, 120, 255}}}},
				"on a clip plane, colored": {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{axial},
					Sections: []VolumeSection{{Plane: axial, Transfer: true, Range: [2]float32{lo, lo + (hi-lo)*.6}}}},
				"slabs": {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{oblique}, Sections: []VolumeSection{
					{Plane: oblique, Thickness: 9, Slab: VolumeSlabMax},
					{Plane: VolumeClip{Normal: nt3dmath.Vec3{Y: 1}, Offset: center.Y}, Thickness: 5, Slab: VolumeSlabMean, Opacity: .8, Color: color.RGBA{120, 255, 160, 255}},
					{Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: -1}, Offset: -center.Z - 6}, Thickness: 4, Slab: VolumeSlabMin, Range: [2]float32{hi, lo}},
				}},
				"outlined": {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{oblique}, Box: VolumeOutline{Color: color.RGBA{255, 255, 255, 90}},
					Lines: append(VolumeLines(CrosshairLines(center, 12, color.RGBA{255, 60, 200, 255}), 2, true),
						VolumeLines(CircleLines(center, nt3dmath.Vec3{X: 1, Y: 1}, 15, 24, color.RGBA{255, 255, 0, 160}), 3, false)...),
					Sections: []VolumeSection{
						{Plane: oblique, Thickness: 9, Slab: VolumeSlabMax, Outline: VolumeOutline{Color: color.RGBA{0, 224, 255, 255}, Width: 3}},
						{Plane: VolumeClip{Facing: true}, Hollow: true, Outline: VolumeOutline{Color: color.RGBA{255, 200, 0, 200}, Width: 2, Through: true}},
					}},
				"facing": {Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{{Facing: true, Offset: -4}},
					Sections: []VolumeSection{{Plane: VolumeClip{Facing: true, Offset: -4}, Thickness: 6, Slab: VolumeSlabMax}}},
			} {
				for _, linear := range []bool{true, false} {
					s, _ := phantomScene(t, v, style)
					f, err := s.Frame(Camera{Projection: Perspective, Elevation: 30, Azimuth: 55}.Fit(v.Bounds(), 1), 128, 128)
					check(t, err)
					f.Linear = linear
					got, err := sess.RenderToImage(f)
					check(t, err)
					if res, _ := sess.VolumeResidency(v); res.Whole == bricked || !res.Complete() {
						t.Fatalf("the volume is held as %+v; want bricked %v", res, bricked)
					}
					want, err := NewSoftwareRenderer().Render(f)
					check(t, err)
					mean, far := volumeDiff(want, got)
					if mean > .25 || far > .005 {
						t.Errorf("bricked %v, %s, %s, linear %v: differs from software by a mean of %.3f, %.2f%% far", bricked, format, name, linear, mean, far*100)
					}
				}
			}
		}
		check(t, sess.Close())
	}
}
