// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// blockLabels is labels on a zRamp's 4×4×8 grid: label 1 on the samples
// with i < 2, in slices 2 to 5, and label 2 on one sample, (3, 3, 6).
func blockLabels(t *testing.T) *VolumeLabels {
	t.Helper()
	data := make([]uint8, 4*4*8)
	for k := 2; k <= 5; k++ {
		for j := range 4 {
			for i := range 2 {
				data[i+4*(j+4*k)] = 1
			}
		}
	}
	data[3+4*(3+4*6)] = 2
	l, err := NewVolumeLabels([3]int{4, 4, 8}, data)
	check(t, err)
	return l
}

func labelFrame(t *testing.T, labels *VolumeLabels, style VolumeStyle, camera Camera, size int) Frame {
	t.Helper()
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	_, err := s.SetGeometry("volume", Geometry{Volume: zRamp(t, nt3dmath.Vec3{}), VolumeStyle: style, VolumeLabels: labels})
	check(t, err)
	f, err := s.StillFrame(camera, size, size)
	check(t, err)
	f.Linear = false
	return f
}

// A label marks the sections it lies on in its color, as strongly as the
// color's alpha, across itself or along its edge alone; it is its nearest
// sample's, never mixed with a neighbor's; a hidden label and one the
// style does not name mark nothing.
func TestVolumeLabelsMarkSections(t *testing.T) {
	labels := blockLabels(t)
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	red := color.RGBA{255, 0, 0, 128}
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Clip: []VolumeClip{plane},
		Sections: []VolumeSection{{Plane: plane}}, Labels: []VolumeLabel{{}, {Color: red}}}
	// 16 pixels to a unit: the label covers grid x below 1.5, which this
	// camera, whose right is -x, has on its right: from pixel 32.
	camera := lookAlong(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 2, 100)
	f := labelFrame(t, labels, style, camera, 64)
	gray := float32(.5) // The sample at 3.5 of 0..7.
	if got := castAt(t, f, 16.5, 32.5); got != ([4]float32{gray, gray, gray, 1}) {
		t.Errorf("off the label, the section is %v; want half gray", got)
	}
	// Half red over half gray, right up to the boundary between samples.
	for _, x := range []float32{33.5, 40.5, 63.5} {
		if got := castAt(t, f, x, 32.5); !near32(got[0], gray+(1-gray)*128/255, 2e-3) || !near32(got[1], gray*(1-128./255), 2e-3) || got[3] != 1 {
			t.Errorf("on the label at x = %v, the section is %v; want half red over half gray", x, got)
		}
	}
	if got := castAt(t, f, 31.5, 32.5); got[0] != gray {
		t.Errorf("a pixel short of the label is %v: labels were mixed", got)
	}

	style.Labels[1].Outline = true
	f = labelFrame(t, labels, style, camera, 64)
	// The label's samples in this slice are i = 0 and 1: both have a
	// neighbor of another label or none, at i = 2 and beyond the slices.
	outlined := castAt(t, f, 40.5, 32.5)
	if !near32(outlined[0], gray+(1-gray)*128/255, 2e-3) {
		t.Errorf("an edge sample of an outlined label is %v; want it marked", outlined)
	}
	inside := make([]uint8, 4*4*8)
	for i := range inside {
		inside[i] = 1
	}
	all, err := NewVolumeLabels([3]int{4, 4, 8}, inside)
	check(t, err)
	f = labelFrame(t, all, style, camera, 64)
	if got := castAt(t, f, 40.5, 32.5); got[0] != gray {
		t.Errorf("a sample inside an outlined label is %v; want it unmarked", got)
	}

	for name, l := range map[string][]VolumeLabel{"hidden": {{}, {Color: red, Hidden: true}}, "not named": {{}}, "no alpha": {{}, {Color: color.RGBA{255, 0, 0, 0}}}} {
		style.Labels = l
		f = labelFrame(t, labels, style, camera, 64)
		if got := castAt(t, f, 40.5, 32.5); got[0] != gray {
			t.Errorf("a label that is %s marks the section: %v", name, got)
		}
	}
}

// A label that is Solid is drawn in the composited volume as a haze of its
// color where it lies, in front of the field there, as opaque over a
// length as the style's opacity length says, whatever the step; a maximum
// projection does not draw it.
func TestVolumeLabelsAreDrawnInTheVolume(t *testing.T) {
	labels := blockLabels(t)
	green := color.RGBA{0, 255, 0, 255}
	for _, step := range []float32{.5, .2, .05} {
		style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Step: step, OpacityLength: 1, Labels: []VolumeLabel{{}, {Color: green, Solid: .25}}}
		// Along +z through the label, which is 4 samples deep: grid z from
		// 1.5 to 5.5.
		camera := lookAlong(nt3dmath.Vec3{X: .5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, .25, 100)
		f := labelFrame(t, labels, style, camera, 8)
		want := float32(1 - math.Pow(.75, 4))
		if got := castCenter(t, f); !near32(got[1], want, .02) || !near32(got[3], want, .02) || got[0] != 0 {
			t.Errorf("step %v: four units of a label a quarter opaque a unit is %v; want green of %v", step, got, want)
		}
		beside := lookAlong(nt3dmath.Vec3{X: 2.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, .25, 100)
		if got := castCenter(t, labelFrame(t, labels, style, beside, 8)); got != ([4]float32{}) {
			t.Errorf("step %v: beside the label the ray adds %v", step, got)
		}
		style.Mode = VolumeMIP
		if got := castCenter(t, labelFrame(t, labels, style, camera, 8)); got[1] != got[0] {
			t.Errorf("a maximum projection drew a solid label: %v", got)
		}
	}
}

// Update replaces a box of labels, which is drawn at once, and remembers
// the box so that a renderer uploads that much and no more; a field that
// has forgotten an update asks for all of itself.
func TestVolumeLabelsUpdate(t *testing.T) {
	labels := blockLabels(t)
	lo, hi, now, whole := labels.since(0)
	if !whole || lo != ([3]int{}) || hi != ([3]int{4, 4, 8}) || now != 1 {
		t.Fatalf("a renderer that has drawn nothing is to take %v..%v (whole %v) at revision %d", lo, hi, whole, now)
	}
	check(t, labels.Update([3]int{2, 1, 3}, [3]int{2, 2, 1}, []uint8{7, 7, 0, 7}))
	check(t, labels.Update([3]int{0, 0, 7}, [3]int{1, 1, 1}, []uint8{9}))
	if got := [5]uint8{labels.At(2, 1, 3), labels.At(3, 1, 3), labels.At(2, 2, 3), labels.At(3, 2, 3), labels.At(0, 0, 7)}; got != [5]uint8{7, 7, 0, 7, 9} {
		t.Fatalf("after two updates the labels read %v", got)
	}
	if lo, hi, now, whole = labels.since(1); whole || lo != ([3]int{0, 0, 3}) || hi != ([3]int{4, 3, 8}) || now != 3 {
		t.Errorf("since revision 1: %v..%v (whole %v) at %d; want the two boxes' bounds", lo, hi, whole, now)
	}
	if lo, hi, _, whole = labels.since(2); whole || lo != ([3]int{0, 0, 7}) || hi != ([3]int{1, 1, 8}) {
		t.Errorf("since revision 2: %v..%v (whole %v); want the second box", lo, hi, whole)
	}
	for range labelEdits + 1 {
		check(t, labels.Update([3]int{}, [3]int{1, 1, 1}, []uint8{1}))
	}
	if _, _, _, whole = labels.since(2); !whole {
		t.Error("a renderer more updates behind than the field remembers is not told to take it whole")
	}
	for name, err := range map[string]error{
		"beyond the field": labels.Update([3]int{3, 0, 0}, [3]int{2, 1, 1}, []uint8{1, 1}),
		"a negative start": labels.Update([3]int{-1, 0, 0}, [3]int{1, 1, 1}, []uint8{1}),
		"an empty box":     labels.Update([3]int{}, [3]int{0, 1, 1}, nil),
		"the wrong length": labels.Update([3]int{}, [3]int{2, 2, 1}, []uint8{1}),
	} {
		if !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
	}
	if _, err := NewVolumeLabels([3]int{2, 2, 2}, make([]uint8, 7)); !errors.Is(err, ErrVolume) {
		t.Errorf("labels of the wrong length: %v", err)
	}
	if _, err := NewVolumeLabels([3]int{0, 2, 2}, nil); !errors.Is(err, ErrVolume) {
		t.Errorf("labels of no size: %v", err)
	}
	s := NewScene()
	other, err := NewVolumeLabels([3]int{2, 2, 2}, make([]uint8, 8))
	check(t, err)
	if _, err := s.SetGeometry("v", Geometry{Volume: zRamp(t, nt3dmath.Vec3{}), VolumeLabels: other}); !errors.Is(err, ErrVolume) {
		t.Errorf("labels of another size than the volume: %v", err)
	}
	if _, err := s.SetGeometry("l", Geometry{VolumeLabels: other}); !errors.Is(err, ErrVolume) {
		t.Errorf("labels without a volume: %v", err)
	}
	if err := (&VolumeStyle{Labels: []VolumeLabel{{Solid: 2}}}).validate(); !errors.Is(err, ErrVolume) {
		t.Errorf("a label more than solid: %v", err)
	}
}

// A pick reports the label of the sample it lands on, and VolumeFindLabel
// finds the first labeled place on a ray: any label the style does not
// hide, or the one asked for.
func TestPickVolumeLabels(t *testing.T) {
	labels := blockLabels(t)
	style := VolumeStyle{Labels: []VolumeLabel{{}, {Color: color.RGBA{255, 0, 0, 255}}, {Hidden: true}}}
	through := lookAlong(nt3dmath.Vec3{X: .5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, .25, 100)
	f := labelFrame(t, labels, style, through, 8)
	hit, ok := f.PickVolume(4, 4, VolumePick{Find: VolumeFindLabel})
	if !ok || hit.Label != 1 || hit.Index[2] != 2 || hit.Grid.Z < 1.5 || hit.Grid.Z > 2.3 {
		t.Errorf("the first labeled place is %+v; want label 1 in slice 2", hit)
	}
	if entry, _ := f.PickVolume(4, 4, VolumePick{}); entry.Label != 0 {
		t.Errorf("the entry, which no label covers, reports label %d", entry.Label)
	}
	corner := lookAlong(nt3dmath.Vec3{X: 3, Y: 3, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, .25, 100)
	f = labelFrame(t, labels, style, corner, 8)
	if _, ok := f.PickVolume(4, 4, VolumePick{Find: VolumeFindLabel}); ok {
		t.Error("a hidden label was found when any was asked for")
	}
	if hit, ok := f.PickVolume(4, 4, VolumePick{Find: VolumeFindLabel, Label: 2}); !ok || hit.Label != 2 || hit.Index != [3]int{3, 3, 6} {
		t.Errorf("asked for label 2, the pick is %+v", hit)
	}
	if _, ok := f.PickVolume(4, 4, VolumePick{Find: VolumeFindLabel, Label: 1}); ok {
		t.Error("label 1 was found on a ray it is not on")
	}
	bare := labelFrame(t, nil, style, through, 8)
	if _, ok := bare.PickVolume(4, 4, VolumePick{Find: VolumeFindLabel}); ok {
		t.Error("a label was found in a volume that has none")
	}
}
