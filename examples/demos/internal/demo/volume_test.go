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
