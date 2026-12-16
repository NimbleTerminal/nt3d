// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"runtime"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// An atlas has no more slots along an axis than a page table's byte can
// name, however large the device's 3D textures are and however the budget
// shapes it.
func TestVolumeAtlasSlotsFitThePageTable(t *testing.T) {
	src := &heldSource{}
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeFloat32} {
		v, err := NewVolume(VolumeGrid{Size: [3]int{4096, 4096, 4096}, Source: src, Format: format, Range: [2]float32{0, 1}})
		check(t, err)
		for _, limit := range []uint32{256, 2048, 16384} {
			for budget := int64(1 << 20); budget <= 8<<30; budget = budget*3/2 + 12345 {
				grid := brickSlots(v, budget, limit)
				for _, n := range grid {
					if n < 1 || n > 256 || n*(v.brick+1) > int(limit) {
						t.Fatalf("%s, %d a side, %d bytes: an atlas of %v slots", format, limit, budget, grid)
					}
				}
			}
		}
	}
}

// Frames that want a great many unread bricks begin only so many reads: the
// first asked for, which are the nearest. The rest are as pending as those
// begun, and are read as room comes.
func TestVolumeSourceReadsAreBoundedInNumber(t *testing.T) {
	data := make([]uint8, 300*300*100)
	data[0] = 1
	held := newTestVolume(t, VolumeGrid{Size: [3]int{300, 300, 100}, Uint8: data})
	v, src := sourced(t, held, 0)
	src.gate = make(chan struct{})
	before := runtime.NumGoroutine()
	frame := &gpuBricks{}
	for i := range v.brickCount() {
		if _, pending, err := v.cache.get(i, false, frame); !pending || err != nil {
			t.Fatalf("brick %d, not yet read: pending %v, %v", i, pending, err)
		}
	}
	if grown := runtime.NumGoroutine() - before; grown > 100 || v.brickCount() < 300 {
		t.Errorf("asking for %d bricks began %d goroutines", v.brickCount(), grown)
	}
	close(src.gate)
	deadline := time.Now().Add(10 * time.Second)
	for missing := v.brickCount(); missing > 0; {
		if missing = 0; time.Now().After(deadline) {
			t.Fatal("the bricks left out were never read")
		}
		for i := range v.brickCount() {
			if _, pending, err := v.cache.get(i, false, frame); pending || err != nil {
				missing++
			}
		}
		time.Sleep(time.Millisecond)
	}
}

// A style's lines are drawn whole in software where they reach beyond the
// volume's box, as the GPU draws them.
func TestVolumeLinesReachBeyondTheBox(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	center := nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 3.5}
	style := VolumeStyle{Lines: VolumeLines(CrosshairLines(center, 60, color.RGBA{255, 255, 0, 255}), 3, true)}
	camera := lookAlong(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 20, 100)
	_, _, f := volumeFrame(t, v, style, camera, 64, 64)
	img, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	for _, x := range []int{1, 12, 52, 62} {
		if c := at(img, x, 32); c.R < 150 || c.G < 150 {
			t.Errorf("the crosshair's arm is %v at pixel %d, outside the box; want yellow", c, x)
		}
		if c := at(img, 32, x); c.R < 150 || c.G < 150 {
			t.Errorf("the crosshair's other arm is %v at row %d, outside the box; want yellow", c, x)
		}
	}
}

// VolumePick.Section counts VolumeStyle.Sections as they are given, Hollow
// ones and all, whatever else the style draws as a section.
func TestPickVolumeSectionCountsTheStylesOwn(t *testing.T) {
	v := zRamp(t, nt3dmath.Vec3{})
	z := func(offset float32) VolumeClip { return VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: offset} }
	style := VolumeStyle{Clip: []VolumeClip{z(1)}, SectionOpacity: .5,
		Sections: []VolumeSection{{Plane: z(2), Hollow: true}, {Plane: z(4)}, {Plane: z(6)}}}
	_, _, f := volumeFrame(t, v, style, downZ(), 32, 32)
	for i, want := range []float32{2, 4, 6} {
		hit, ok := f.PickVolume(16, 16, VolumePick{Find: VolumeFindSection, Section: i})
		if !ok || !near32(hit.Local.Z, want, 1e-3) {
			t.Errorf("section %d: found %v at z = %v, want its plane at %v", i, ok, hit.Local.Z, want)
		}
	}
	if _, ok := f.PickVolume(16, 16, VolumePick{Find: VolumeFindSection, Section: 3}); ok {
		t.Error("a section the style does not have was found")
	}
}

// A Facing plane is square to the view on a node whose scale is uneven, and
// so is the plane VolumeView locks it as: every pixel sees it at one depth.
func TestVolumeFacingPlaneIsSquareUnderAnUnevenScale(t *testing.T) {
	v := testPhantom(t, VolumeUint8, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	facing := VolumeClip{Facing: true}
	s, id, _ := volumeFrame(t, v, VolumeStyle{Sections: []VolumeSection{{Plane: facing}}}, downZ(), 64, 64)
	check(t, s.SetTransform(id, nt3dmath.RotationX(.4).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1, Y: 1, Z: 3}))))
	f, err := s.StillFrame(Camera{Elevation: 35, Azimuth: 30}.Fit(s.Bounds(), 1), 64, 64)
	check(t, err)
	depths := func(f Frame) (lo, hi float32) {
		lo, hi = 2, -1
		for _, p := range [][2]float32{{32, 32}, {26, 32}, {38, 32}, {32, 26}, {32, 38}} {
			hit, ok := f.PickVolume(p[0], p[1], VolumePick{Find: VolumeFindSection})
			if !ok {
				t.Fatalf("no section at %v", p)
			}
			lo, hi = min(lo, hit.Depth), max(hi, hit.Depth)
		}
		return lo, hi
	}
	if lo, hi := depths(f); hi-lo > 1e-4 {
		t.Errorf("a facing section lies at depths %v to %v; want one", lo, hi)
	}
	toward, ok := f.VolumeView(id)
	if !ok {
		t.Fatal("no view of the volume")
	}
	_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: VolumeStyle{Sections: []VolumeSection{{Plane: facing.Resolve(v.Bounds(), toward)}}}})
	check(t, err)
	if f, err = s.StillFrame(Camera{Elevation: 35, Azimuth: 30}.Fit(s.Bounds(), 1), 64, 64); err != nil {
		t.Fatal(err)
	}
	if lo, hi := depths(f); hi-lo > 1e-4 {
		t.Errorf("the plane a facing section is locked as lies at depths %v to %v; want one", lo, hi)
	}
}
