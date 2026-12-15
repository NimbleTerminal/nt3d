// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// rampOutlineFrame is a frame of a zRamp whose field adds nothing, seen along
// +z with 8 pixels to a unit: the box, x and y from -0.5 to 3.5, covers
// pixels 16 to 48 each way.
func rampOutlineFrame(t *testing.T, style VolumeStyle) Frame {
	t.Helper()
	style.Mode, style.Transfer = VolumeComposite, hazeOf(0)
	camera := lookAlong(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: -20}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	return encodedFrame(t, zRamp(t, nt3dmath.Vec3{}), style, camera, 64, 64)
}

// A section's outline is the polygon where its plane cuts the volume's box,
// drawn as a line of the width asked for with a pixel's soft edge: opaque
// at its middle, half covering a pixel half a width away, and nothing
// beyond; in its color and opacity; whatever the clip planes leave of the
// volume; and no denser at a corner, where two of its segments meet.
func TestVolumeSectionOutlineIsThePlanesPolygon(t *testing.T) {
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	cyan := color.RGBA{0, 224, 255, 255}
	style := VolumeStyle{
		Clip:     []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 100}}, // Nothing of the volume is left.
		Sections: []VolumeSection{{Plane: plane, Hollow: true, Outline: VolumeOutline{Color: cyan, Width: 4}}},
	}
	f := rampOutlineFrame(t, style)
	want := [4]float32{0, 224. / 255, 1, 1}
	near := func(got, want [4]float32) bool {
		for k := range got {
			if !near32(got[k], want[k], 1e-3) {
				return false
			}
		}
		return true
	}
	scaled := func(k float32) [4]float32 { return [4]float32{0, want[1] * k, k, k} }
	// The polygon's left edge is the line x = 16, from y = 16 to 48.
	for _, c := range []struct {
		x, y  float32
		cover float32
	}{
		{16, 32, 1}, {17.5, 32, 1}, {14.5, 32, 1}, // Within half the width, less half a pixel.
		{18, 32, .5}, {14, 32, .5}, // Half the width away.
		{18.25, 32, .25},
		{19, 32, 0}, {12, 32, 0}, {32, 32, 0}, // Beyond it, and the hollow middle.
		{32, 48, 1}, {48, 32, 1}, {32, 16, 1}, // The other three edges.
		{16, 16, 1}, {48, 48, 1}, // Corners.
		{16, 12, 0}, {16, 14.5, 1}, {16, 14, .5}, // A segment ends round, half a width past its end.
	} {
		if got := castAt(t, f, c.x, c.y); !near(got, scaled(c.cover)) {
			t.Errorf("at (%v, %v) the outline adds %v; want it to cover %v of the pixel", c.x, c.y, got, c.cover)
		}
	}
	style.Sections[0].Outline.Color.A = 128
	f = rampOutlineFrame(t, style)
	for _, at := range [][2]float32{{16, 32}, {16, 16}, {16.5, 16.5}} {
		if got := castAt(t, f, at[0], at[1]); !near32(got[3], 128./255, 1e-3) {
			t.Errorf("a half-opaque outline covers %v of the pixel at %v; want %v, at a corner as along an edge", got[3], at, 128./255)
		}
	}
	// With the field drawn on the plane, the outline lies over it.
	style.Clip, style.Sections[0].Hollow, style.Sections[0].Outline.Color.A = nil, false, 255
	f = rampOutlineFrame(t, style)
	if got := castAt(t, f, 16, 32); !near(got, want) {
		t.Errorf("over its section, the outline is %v; want %v", got, want)
	}
	if got := castAt(t, f, 32, 32); !near(got, [4]float32{.5, .5, .5, 1}) {
		t.Errorf("inside the outline, the section is %v; want half gray", got)
	}
}

// An outline is hidden where an opaque surface is in front of it, unless
// it is Through; and a plane seen edge-on is outlined as a line.
func TestVolumeOutlineDepthAndEdgeOn(t *testing.T) {
	plane := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}
	style := VolumeStyle{Sections: []VolumeSection{{Plane: plane, Hollow: true, Outline: VolumeOutline{Color: color.RGBA{255, 255, 255, 255}, Width: 2}}}}
	f := rampOutlineFrame(t, style)
	cast := func(f Frame, x, y, depth float32) float32 {
		c, ok := newVolumeCaster(&f, &f.Draws[0], f.Width, f.Height)
		if !ok {
			t.Fatal("no caster")
		}
		return c.cast(x, y, depth)[3]
	}
	// The plane is 23.5 from a camera that sees from 0 to 100.
	if got := cast(f, 16, 32, .5); got != 1 {
		t.Errorf("behind the outline, a surface hides %v of it", 1-got)
	}
	if got := cast(f, 16, 32, .2); got != 0 {
		t.Errorf("in front of the outline, a surface leaves %v of it", got)
	}
	style.Sections[0].Outline.Through = true
	f = rampOutlineFrame(t, style)
	if got := cast(f, 16, 32, .2); got != 1 {
		t.Errorf("an outline that shows through is %v behind a surface", got)
	}

	// Along +x: the plane z = 3.5 is the horizontal line through the middle.
	side := lookAlong(nt3dmath.Vec3{X: -20, Y: 1.5, Z: 3.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	style.Mode, style.Transfer = VolumeComposite, hazeOf(0)
	f = encodedFrame(t, zRamp(t, nt3dmath.Vec3{}), style, side, 64, 64)
	for x := float32(18); x < 48; x += 6 {
		if on, off := cast(f, x, 32, noDepth), cast(f, x, 36, noDepth); on != 1 || off != 0 {
			t.Errorf("edge-on at x = %v: %v on the plane's line and %v off it; want 1 and 0", x, on, off)
		}
	}
}

// A slab is outlined at both its faces, and the box by its twelve edges;
// Volume.Section gives a plane's polygon in local coordinates, spacing
// applied.
func TestVolumeSlabAndBoxOutlines(t *testing.T) {
	white := VolumeOutline{Color: color.RGBA{255, 255, 255, 255}, Width: 2}
	side := lookAlong(nt3dmath.Vec3{X: -20, Y: 1.5, Z: 3.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	slab := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Sections: []VolumeSection{{
		Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 2.5}, Thickness: 2, Hollow: true, Outline: white}}}
	f := encodedFrame(t, zRamp(t, nt3dmath.Vec3{}), slab, side, 64, 64)
	// 8 pixels to a unit, z up from 3.5 at row 32: 2.5 is row 40, 4.5 row 24.
	for row, want := range map[float32]float32{40: 1, 24: 1, 32: 0, 16: 0} {
		if got := castAt(t, f, 30, row)[3]; got != want {
			t.Errorf("a slab from 2.5 to 4.5: row %v is %v; want %v", row, got, want)
		}
	}
	box := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(0), Box: white}
	f = encodedFrame(t, zRamp(t, nt3dmath.Vec3{}), box, side, 64, 64)
	// The box spans z from -0.5 to 7.5: rows 64 to 0, beyond the picture;
	// and y from -0.5 to 3.5: columns 16 to 48.
	for col, want := range map[float32]float32{16: 1, 48: 1, 32: 0} {
		if got := castAt(t, f, col, 30)[3]; got != want {
			t.Errorf("the box's outline: column %v is %v; want %v", col, got, want)
		}
	}

	v := zRamp(t, nt3dmath.Vec3{X: 1, Y: 2, Z: 3})
	corners := v.Section(VolumeClip{Normal: nt3dmath.Vec3{Z: 2}, Offset: 12})
	if len(corners) != 4 {
		t.Fatalf("a plane across the field cuts %d corners; want 4", len(corners))
	}
	for _, p := range corners {
		if p.Z != 6 || (p.X != -.5 && p.X != 3.5) || (p.Y != -1 && p.Y != 7) {
			t.Errorf("a corner at %v; want z = 6 at the box's edges, spacing applied", p)
		}
	}
	if got := v.Section(VolumeClip{Facing: true}); got != nil {
		t.Errorf("a facing plane, which has no place without a view, cut %v", got)
	}
	if got := v.Section(VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 99}); len(got) != 0 {
		t.Errorf("a plane beyond the field cut %v", got)
	}
}
