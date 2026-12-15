// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"testing"

	"nimbleterminal.dev/nt3d"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
)

// volumeDraw is the volume demo's volume draw.
func volumeDraw(t *testing.T, r *Runner) nt3d.Draw {
	t.Helper()
	f, err := r.Frame(r.Camera(), 96, 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Draws {
		if d.Geometry.Volume != nil {
			return d
		}
	}
	t.Fatal("the volume demo draws no volume")
	return nt3d.Draw{}
}

// The volume demo's controls change how the volume is drawn and never its
// samples: mode, transfer function, range and cut keep the same Volume.
// Only the field key shows other samples, bytes and then floats where the
// first field's are signed 16-bit, and coming round shows the first Volume
// again, not a copy. Turning moves the node alone.
func TestVolumeDemoControlsKeepTheSamples(t *testing.T) {
	r, err := NewRunner("volume", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	first := volumeDraw(t, r)
	v := first.Geometry.Volume
	if v.Format() != nt3d.VolumeInt16 || v.Size() != [3]int{128, 128, 48} || v.Spacing().Z != 2.5 {
		t.Fatalf("the demo opens on a %v volume of %v at %v", v.Format(), v.Size(), v.Spacing())
	}
	if lo, _ := v.Range(); lo >= 0 {
		t.Errorf("the phantom's smallest sample is %v; want a negative one", lo)
	}
	if first.Geometry.VolumeStyle.Mode != nt3d.VolumeComposite {
		t.Errorf("the demo opens in mode %d; want composite", first.Geometry.VolumeStyle.Mode)
	}
	last := first.Geometry.VolumeStyle
	for _, c := range []struct {
		key     string
		changed func(a, b nt3d.VolumeStyle) bool
	}{
		{"m", func(a, b nt3d.VolumeStyle) bool { return a.Mode != b.Mode }},
		{"t", func(a, b nt3d.VolumeStyle) bool { return len(a.Transfer) != len(b.Transfer) }},
		{"]", func(a, b nt3d.VolumeStyle) bool { return a.Range != b.Range }},
		{"[", func(a, b nt3d.VolumeStyle) bool { return a.Range != b.Range }},
		{"x", func(a, b nt3d.VolumeStyle) bool { return len(a.Clip) != len(b.Clip) }},
	} {
		r.SendKey(c.key)
		d := volumeDraw(t, r)
		if d.Geometry.Volume != v {
			t.Fatalf("%s replaced the volume", c.key)
		}
		if !c.changed(last, d.Geometry.VolumeStyle) {
			t.Errorf("%s did not change the style", c.key)
		}
		last = d.Geometry.VolumeStyle
	}
	r.SendKey("f")
	other := volumeDraw(t, r).Geometry.Volume
	if other == v || other.Format() != nt3d.VolumeUint8 {
		t.Fatalf("f shows a %v volume; want the other field's bytes", other.Format())
	}
	r.SendKey("f")
	if third := volumeDraw(t, r).Geometry.Volume; third.Format() != nt3d.VolumeFloat32 {
		t.Fatalf("f again shows a %v volume; want the third field's floats", third.Format())
	}
	r.SendKey("f")
	if back := volumeDraw(t, r); back.Geometry.Volume != v {
		t.Error("switching back made the first field's volume again")
	}
	before := volumeDraw(t, r).World
	r.Step(.5)
	if after := volumeDraw(t, r); after.World == before || after.Geometry.Volume != v {
		t.Error("turning did not move the node, or changed its volume")
	}
}

// The volume demo's other controls: a plane that faces the camera, is
// walked through the volume, locked in it and given a slab; gradient
// lighting and a draft that drops it and lengthens the step; a
// segmentation filled, outlined and drawn in the volume; a pick marked by
// a crosshair; and the samples from a source. None of them replaces the
// held samples, and every state draws.
func TestVolumeDemoSectionsLightLabelsAndPick(t *testing.T) {
	r, err := NewRunner("volume", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	v := volumeDraw(t, r).Geometry.Volume
	software := nt3d.NewSoftwareRenderer()
	defer software.Close()
	press := func(key string) nt3d.Geometry {
		t.Helper()
		r.SendKey(key)
		f, err := r.Frame(r.Camera(), 96, 64)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if _, err := software.Render(f); err != nil {
			t.Fatalf("%s: the frame does not draw: %v", key, err)
		}
		g := volumeDraw(t, r).Geometry
		if g.Volume != v && !g.Volume.Sourced() {
			t.Fatalf("%s replaced the volume", key)
		}
		return g
	}
	facing := press("x").VolumeStyle
	if len(facing.Clip) != 1 || !facing.Clip[0].Facing || len(facing.Sections) != 1 || facing.Sections[0].Outline.Color.A == 0 {
		t.Fatalf("x cuts by %+v with sections %+v; want a facing plane, its section and outline", facing.Clip, facing.Sections)
	}
	if moved := press(".").VolumeStyle; moved.Clip[0].Offset <= facing.Clip[0].Offset {
		t.Errorf(". moved the plane from %v to %v", facing.Clip[0].Offset, moved.Clip[0].Offset)
	}
	locked := press("x").VolumeStyle
	if locked.Clip[0].Facing || locked.Clip[0].Normal.Dot(locked.Clip[0].Normal) < .99 {
		t.Fatalf("x again leaves the plane %+v; want it locked in the volume", locked.Clip[0])
	}
	if moved := press(",").VolumeStyle; moved.Clip[0].Offset >= locked.Clip[0].Offset || moved.Clip[0].Normal != locked.Clip[0].Normal {
		t.Errorf(", moved the locked plane from %+v to %+v", locked.Clip[0], moved.Clip[0])
	}
	if slab := press("x").VolumeStyle; slab.Sections[0].Thickness <= 0 || slab.Sections[0].Slab != nt3d.VolumeSlabMax {
		t.Errorf("x a third time gives the section %+v; want a slab's maximum", slab.Sections[0])
	}
	if whole := press("x").VolumeStyle; len(whole.Clip) != 0 || len(whole.Sections) != 0 {
		t.Errorf("x a fourth time leaves %d clip planes", len(whole.Clip))
	}
	if lit := press("l").VolumeStyle; lit.Lighting.Diffuse == 0 {
		t.Error("l did not light the volume")
	}
	if draft := press("n").VolumeStyle; draft.Lighting != (nt3d.VolumeLighting{}) || draft.Step == 0 {
		t.Errorf("n draws with lighting %+v at step %v; want a draft", draft.Lighting, draft.Step)
	}
	press("n")
	for i, want := range []struct{ outline, solid bool }{{false, false}, {true, false}, {false, true}} {
		g := press("s")
		if g.VolumeLabels == nil || len(g.VolumeStyle.Labels) != 3 || g.VolumeStyle.Labels[1].Outline != want.outline || (g.VolumeStyle.Labels[1].Solid > 0) != want.solid {
			t.Fatalf("s, press %d: labels %v drawn as %+v", i+1, g.VolumeLabels != nil, g.VolumeStyle.Labels)
		}
		if g.VolumeLabels.Size() != v.Size() {
			t.Fatalf("the segmentation is %v for a volume of %v", g.VolumeLabels.Size(), v.Size())
		}
	}
	if off := press("s"); off.VolumeLabels != nil || off.VolumeStyle.Labels != nil {
		t.Error("s a fourth time left the labels on")
	}
	if picked := press("p").VolumeStyle; len(picked.Lines) != 3 || !picked.Lines[0].Through {
		t.Errorf("p marks its pick with %d lines; want a crosshair's three", len(picked.Lines))
	}
	if bricked := press("b"); !bricked.Volume.Sourced() || bricked.Volume.Size() != v.Size() {
		t.Error("b did not show the field from a source")
	}
	if back := press("b"); back.Volume != v {
		t.Error("b again did not show the held samples")
	}
}
