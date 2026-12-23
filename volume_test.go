// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"strings"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// lookAlong is an orthographic camera at eye looking along forward, with up
// as its up, seeing half units either side of its axis and depth units
// ahead. A pose aims straight down an axis, which an orbit camera cannot.
func lookAlong(eye, forward, up nt3dmath.Vec3, half, depth float64) Camera {
	right := forward.Cross(up).Normalize()
	up = right.Cross(forward).Normalize()
	back := forward.Normalize().Scale(-1)
	pose := nt3dmath.Identity()
	for k, v := range []nt3dmath.Vec3{right, up, back, eye} {
		pose[4*k], pose[4*k+1], pose[4*k+2] = v.X, v.Y, v.Z
	}
	return Camera{Pose: pose, Xmag: half, Ymag: half, Far: depth}
}

func newTestVolume(t *testing.T, grid VolumeGrid) *Volume {
	t.Helper()
	v, err := NewVolume(grid)
	check(t, err)
	return v
}

// volumeFrame is a still frame of a scene that shows one volume, on black.
func volumeFrame(t *testing.T, v *Volume, style VolumeStyle, camera Camera, w, h int) (*Scene, NodeID, Frame) {
	t.Helper()
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
	check(t, err)
	f, err := s.StillFrame(camera, w, h)
	check(t, err)
	return s, id, f
}

// castCenter casts the ray through the middle of a frame at its volume, as
// the software renderer does, with nothing opaque in the way.
func castCenter(t *testing.T, f Frame) [4]float32 {
	t.Helper()
	return castAt(t, f, float32(f.Width)/2, float32(f.Height)/2)
}

func castAt(t *testing.T, f Frame, x, y float32) [4]float32 {
	t.Helper()
	for i := range f.Draws {
		if f.Draws[i].volume() {
			c, ok := newVolumeCaster(&f, &f.Draws[i], f.Width, f.Height)
			if !ok {
				t.Fatal("no caster for the frame's volume")
			}
			return c.cast(x, y, noDepth)
		}
	}
	t.Fatal("the frame draws no volume")
	return [4]float32{}
}

func near32(a, b, tolerance float32) bool { return abs(a-b) <= tolerance }

// hazeOf is a transfer function of one opacity everywhere, in white.
func hazeOf(opacity uint8) []VolumeStop {
	return []VolumeStop{{0, color.RGBA{255, 255, 255, opacity}}, {1, color.RGBA{255, 255, 255, opacity}}}
}

// A volume's samples are points at integer grid coordinates, the centers of
// their voxels, in i-fastest order. Between them the field is mixed
// trilinearly; within the outer half voxel the outermost samples continue;
// beyond it there is nothing.
func TestVolumeSamplesAreAtVoxelCenters(t *testing.T) {
	// A ramp along every axis: sample (i, j, k) is 1·i + 10·j + 100·k.
	size := [3]int{4, 3, 2}
	data := make([]uint16, 4*3*2)
	for k := range 2 {
		for j := range 3 {
			for i := range 4 {
				data[i+4*(j+3*k)] = uint16(i + 10*j + 100*k)
			}
		}
	}
	v := newTestVolume(t, VolumeGrid{Size: size, Uint16: data})
	for _, c := range []struct {
		at   nt3dmath.Vec3
		want float32
		ok   bool
	}{
		{nt3dmath.Vec3{}, 0, true},
		{nt3dmath.Vec3{X: 3, Y: 2, Z: 1}, 123, true},
		{nt3dmath.Vec3{X: 1.5}, 1.5, true},                 // Halfway along i.
		{nt3dmath.Vec3{X: 1, Y: .25, Z: .5}, 53.5, true},   // A ramp is reproduced exactly.
		{nt3dmath.Vec3{X: -.5, Y: -.5, Z: -.5}, 0, true},   // The outer half voxel holds the edge sample.
		{nt3dmath.Vec3{X: 3.5, Y: 2.5, Z: 1.5}, 123, true}, // And at the far corner.
		{nt3dmath.Vec3{X: 3.4, Y: 1}, 13, true},
		{nt3dmath.Vec3{X: -.51}, 0, false},
		{nt3dmath.Vec3{X: 3.51}, 0, false},
		{nt3dmath.Vec3{Z: 1.6}, 0, false},
		{nt3dmath.Vec3{X: float32(math.NaN())}, 0, false},
	} {
		got, ok := v.Sample(c.at)
		if ok != c.ok || !near32(got, c.want, 1e-4) {
			t.Errorf("Sample(%v) = %v, %v; want %v, %v", c.at, got, ok, c.want, c.ok)
		}
	}
	if got, ok := v.At(3, 2, 1); !ok || got != 123 {
		t.Errorf("At(3, 2, 1) = %v, %v; want 123", got, ok)
	}
	if _, ok := v.At(4, 0, 0); ok {
		t.Error("At reports a sample outside the grid")
	}
	if lo, hi := v.Range(); lo != 0 || hi != 123 {
		t.Errorf("Range = %v..%v; want 0..123", lo, hi)
	}
	if v.Bytes() != 48 || v.Format() != VolumeUint16 || v.Size() != size {
		t.Errorf("Bytes, Format, Size = %d, %v, %v", v.Bytes(), v.Format(), v.Size())
	}
}

// Origin, Axes and Spacing place the grid in local coordinates once:
// sample (i, j, k) is at Origin + i·Spacing.X·Axes[0] + …, and the bounds
// reach half a voxel, in each axis's own spacing, beyond the outer samples.
func TestVolumeGridToLocalAppliesSpacingOnce(t *testing.T) {
	v := newTestVolume(t, VolumeGrid{
		Size: [3]int{4, 3, 2}, Uint8: make([]uint8, 24),
		Origin:  nt3dmath.Vec3{X: 10, Y: 20, Z: 30},
		Spacing: nt3dmath.Vec3{X: 1, Y: 2, Z: 2.5},
		// i runs along local +Y, j along local -X, k along +Z.
		Axes: [3]nt3dmath.Vec3{{Y: 1}, {X: -1}, {Z: 1}},
	})
	at := v.GridToLocal().Point(nt3dmath.Vec3{X: 3, Y: 2, Z: 1})
	if want := (nt3dmath.Vec3{X: 10 - 2*2, Y: 20 + 3*1, Z: 30 + 2.5}); at != want {
		t.Errorf("sample (3, 2, 1) is at %v; want %v", at, want)
	}
	if back := v.LocalToGrid().Point(at); !near32(back.X, 3, 1e-5) || !near32(back.Y, 2, 1e-5) || !near32(back.Z, 1, 1e-5) {
		t.Errorf("LocalToGrid takes it back to %v; want (3, 2, 1)", back)
	}
	b := v.Bounds()
	wantMin, wantMax := nt3dmath.Vec3{X: 10 - 2.5*2, Y: 20 - .5, Z: 30 - 1.25}, nt3dmath.Vec3{X: 10 + .5*2, Y: 20 + 3.5, Z: 30 + 1.5*2.5}
	if b.Min != wantMin || b.Max != wantMax {
		t.Errorf("Bounds = %v..%v; want %v..%v", b.Min, b.Max, wantMin, wantMax)
	}
	if g := GeometryBounds(Geometry{Volume: v}); g.Min != b.Min || g.Max != b.Max {
		t.Errorf("a geometry's bounds are %v..%v; want its volume's", g.Min, g.Max)
	}
	if v.Spacing() != (nt3dmath.Vec3{X: 1, Y: 2, Z: 2.5}) {
		t.Errorf("Spacing = %v", v.Spacing())
	}
}

// A grid that cannot mean anything is ErrVolume, found before anything is
// allocated or read: sizes, sample counts, spacing, axes, origin.
func TestNewVolumeRejectsMalformedGrids(t *testing.T) {
	ok := func() VolumeGrid { return VolumeGrid{Size: [3]int{2, 2, 2}, Uint8: make([]uint8, 8)} }
	nan := float32(math.NaN())
	for name, change := range map[string]func(*VolumeGrid){
		"zero size":                    func(g *VolumeGrid) { g.Size[1] = 0 },
		"negative size":                func(g *VolumeGrid) { g.Size[2] = -2 },
		"size past the limit":          func(g *VolumeGrid) { g.Size[0] = MaxVolumeDimension + 1 },
		"sizes that overflow":          func(g *VolumeGrid) { g.Size = [3]int{math.MaxInt, math.MaxInt, 2} },
		"bytes past the limit":         func(g *VolumeGrid) { g.Size = [3]int{2048, 2048, 2048} },
		"too few samples":              func(g *VolumeGrid) { g.Uint8 = g.Uint8[:7] },
		"too many samples":             func(g *VolumeGrid) { g.Uint8 = make([]uint8, 9) },
		"no samples":                   func(g *VolumeGrid) { g.Uint8 = nil },
		"two sample slices":            func(g *VolumeGrid) { g.Int16 = make([]int16, 8) },
		"a float that is not a number": func(g *VolumeGrid) { g.Uint8, g.Float32 = nil, []float32{0, 1, 2, 3, nan, 5, 6, 7} },
		"an infinite float":            func(g *VolumeGrid) { g.Uint8, g.Float32 = nil, []float32{0, 1, 2, 3, 4, float32(math.Inf(-1)), 6, 7} },
		"negative spacing":             func(g *VolumeGrid) { g.Spacing = nt3dmath.Vec3{X: 1, Y: -1, Z: 1} },
		"partly zero spacing":          func(g *VolumeGrid) { g.Spacing = nt3dmath.Vec3{X: 1, Y: 1} },
		"non-finite spacing":           func(g *VolumeGrid) { g.Spacing = nt3dmath.Vec3{X: 1, Y: nan, Z: 1} },
		"infinite spacing":             func(g *VolumeGrid) { g.Spacing = nt3dmath.Vec3{X: 1, Y: float32(math.Inf(1)), Z: 1} },
		"non-finite origin":            func(g *VolumeGrid) { g.Origin.X = nan },
		"axis not a unit":              func(g *VolumeGrid) { g.Axes = [3]nt3dmath.Vec3{{X: 2}, {Y: 1}, {Z: 1}} },
		"missing axis":                 func(g *VolumeGrid) { g.Axes = [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {}} },
		"dependent axes":               func(g *VolumeGrid) { g.Axes = [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {X: 1}} },
		"non-finite axis":              func(g *VolumeGrid) { g.Axes = [3]nt3dmath.Vec3{{X: nan}, {Y: 1}, {Z: 1}} },
		"corners that overflow":        func(g *VolumeGrid) { g.Origin.X, g.Spacing = 3e38, nt3dmath.Vec3{X: 3e38, Y: 1, Z: 1} },
	} {
		g := ok()
		change(&g)
		if _, err := NewVolume(g); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: NewVolume = %v; want ErrVolume", name, err)
		}
	}
	if _, err := NewVolume(ok()); err != nil {
		t.Errorf("a valid grid: %v", err)
	}
	// Left-handed and tilted axes are valid: a scan's often are.
	g := ok()
	g.Axes = [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {Y: .6, Z: -.8}}
	if _, err := NewVolume(g); err != nil {
		t.Errorf("tilted, left-handed axes: %v", err)
	}
}

// A geometry with a volume holds nothing else, and a style whose values
// cannot mean anything is an error where the scene is given it.
func TestVolumeGeometryAndStyleAreValidated(t *testing.T) {
	v := newTestVolume(t, VolumeGrid{Size: [3]int{2, 2, 2}, Uint8: make([]uint8, 8)})
	nan := float32(math.NaN())
	stops := make([]VolumeStop, MaxVolumeStops+1)
	for name, g := range map[string]Geometry{
		"with boxes":              {Volume: v, Boxes: []Box{{}}},
		"with a material":         {Volume: v, Material: &Material{}},
		"with a point style":      {Volume: v, PointStyle: PointStyle{Blend: AlphaBlend}},
		"a zero Volume":           {Volume: &Volume{}},
		"a style alone":           {VolumeStyle: VolumeStyle{Step: 1}},
		"unknown mode":            {Volume: v, VolumeStyle: VolumeStyle{Mode: 7}},
		"empty range":             {Volume: v, VolumeStyle: VolumeStyle{Range: [2]float32{5, 5}}},
		"non-finite range":        {Volume: v, VolumeStyle: VolumeStyle{Range: [2]float32{0, nan}}},
		"negative step":           {Volume: v, VolumeStyle: VolumeStyle{Step: -1}},
		"non-finite step":         {Volume: v, VolumeStyle: VolumeStyle{Step: nan}},
		"negative opacity length": {Volume: v, VolumeStyle: VolumeStyle{OpacityLength: -1}},
		"too many stops":          {Volume: v, VolumeStyle: VolumeStyle{Transfer: stops}},
		"stops out of order":      {Volume: v, VolumeStyle: VolumeStyle{Transfer: []VolumeStop{{Value: .5}, {Value: .25}}}},
		"stop out of range":       {Volume: v, VolumeStyle: VolumeStyle{Transfer: []VolumeStop{{Value: 1.5}}}},
		"non-finite stop":         {Volume: v, VolumeStyle: VolumeStyle{Transfer: []VolumeStop{{Value: nan}}}},
		"too many clips":          {Volume: v, VolumeStyle: VolumeStyle{Clip: make([]VolumeClip, MaxVolumeClips+1)}},
		"clip without a normal":   {Volume: v, VolumeStyle: VolumeStyle{Clip: []VolumeClip{{}}}},
		"non-finite clip":         {Volume: v, VolumeStyle: VolumeStyle{Clip: []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: nan}}}},
	} {
		if err := g.Validate(); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: Validate = %v; want ErrVolume", name, err)
		}
		if _, err := NewScene().SetGeometry("v", g); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: SetGeometry = %v; want ErrVolume", name, err)
		}
	}
	check(t, Geometry{Volume: v}.Validate())
	check(t, Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, Range: [2]float32{200, -50}, Transfer: []VolumeStop{{Value: .5}, {Value: .5}}, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: 2}}}}}.Validate())
	// Operations on a geometry's primitives have none of a volume's to work on.
	if _, err := TransformGeometry(Geometry{Volume: v}, nt3dmath.Identity()); !errors.Is(err, ErrVolume) {
		t.Errorf("TransformGeometry = %v; want ErrVolume", err)
	}
	if _, err := MergeGeometry(Geometry{Volume: v}, Geometry{}); !errors.Is(err, ErrVolume) {
		t.Errorf("MergeGeometry = %v; want ErrVolume", err)
	}
	if _, err := Clip(Geometry{Volume: v}, v.Bounds()); !errors.Is(err, ErrVolume) {
		t.Errorf("Clip = %v; want ErrVolume", err)
	}
	if _, err := NewSharedGeometry(Geometry{Volume: v}); err == nil {
		t.Error("NewSharedGeometry took a volume")
	}
}

// A slab of one value absorbs as its thickness says: a ray through d local
// units of opacity a per OpacityLength L leaves (1-a)^(d/L) of what is
// behind, whatever the step. Halving the step, or taking one that does not
// divide the slab, changes the opacity by less than 1e-4 (float32 rounding:
// the steps cover the slab exactly, the last one shortened to fit).
func TestVolumeSlabOpacityIsIndependentOfStep(t *testing.T) {
	data := make([]uint8, 8*4*4)
	for i := range data {
		data[i] = 100
	}
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 4, 4}, Uint8: data})
	camera := lookAlong(nt3dmath.Vec3{X: -20, Y: 1.5, Z: 1.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	want := float32(1 - math.Pow(.5, 8.0/2)) // Eight units of a half per two.
	for _, step := range []float32{0, 1, .5, .25, .37, 3, 8, 50} {
		style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(128), OpacityLength: 2, Step: step}
		_, _, f := volumeFrame(t, v, style, camera, 16, 16)
		got := castCenter(t, f)
		// 128/255 is not quite a half.
		exact := float32(1 - math.Pow(1-128.0/255, 8.0/2))
		if !near32(got[3], exact, 1e-4) || !near32(got[3], want, .01) {
			t.Errorf("step %v: opacity %v; want %v", step, got[3], exact)
		}
		// White, premultiplied: the color is the coverage.
		if !near32(got[0], got[3], 1e-5) || !near32(got[1], got[3], 1e-5) || !near32(got[2], got[3], 1e-5) {
			t.Errorf("step %v: color %v is not white at coverage %v", step, got[:3], got[3])
		}
	}
}

// Spacing is the physical distance between samples: a slab of the same
// samples is as thick as its spacing makes it, and absorbs accordingly, on
// each axis. The default opacity length is the finest spacing, and the
// default step half of it.
func TestVolumeAnisotropicSpacingSetsThickness(t *testing.T) {
	data := make([]uint8, 4*4*4)
	for i := range data {
		data[i] = 1
	}
	v := newTestVolume(t, VolumeGrid{Size: [3]int{4, 4, 4}, Uint8: data, Spacing: nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}})
	center := nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 3.75}
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(51)} // A fifth per unit.
	for _, c := range []struct {
		name      string
		forward   nt3dmath.Vec3
		thickness float64
	}{
		{"along i", nt3dmath.Vec3{X: 1}, 4},
		{"along j", nt3dmath.Vec3{Y: 1}, 4},
		{"along k", nt3dmath.Vec3{Z: -1}, 10},
	} {
		up := nt3dmath.Vec3{Z: 1}
		if c.forward.Z != 0 {
			up = nt3dmath.Vec3{Y: 1}
		}
		camera := lookAlong(center.Sub(c.forward.Scale(30)), c.forward, up, 8, 100)
		_, _, f := volumeFrame(t, v, style, camera, 16, 16)
		got := castCenter(t, f)[3]
		want := float32(1 - math.Pow(.8, c.thickness))
		if !near32(got, want, 1e-4) {
			t.Errorf("%s: opacity %v; want %v for %v units", c.name, got, want, c.thickness)
		}
	}
	caster, _ := newVolumeCaster(&Frame{Matrix: nt3dmath.Identity()}, &Draw{Geometry: Geometry{Volume: v}}, 4, 4)
	if caster.step != .5 {
		t.Errorf("default step = %v; want half the finest spacing", caster.step)
	}
}

// signedRamp is an int16 field that grows by 10 a sample along i, from -40:
// negative values are kept as they are, not shifted or clipped to bytes.
func signedRamp(t *testing.T, n int) *Volume {
	data := make([]int16, n*2*2)
	for i := range data {
		data[i] = int16(10*(i%n) - 40)
	}
	return newTestVolume(t, VolumeGrid{Size: [3]int{n, 2, 2}, Int16: data})
}

// A maximum intensity projection shows the largest interpolated sample on
// the ray, mapped through the range and transfer function after the maximum
// is taken. Signed samples map by their signed values, a range may be
// inverted, and values outside it hold its ends.
func TestVolumeMIPMapsTheMaximumOfSignedSamples(t *testing.T) {
	v := signedRamp(t, 9) // -40..40 along i.
	if lo, hi := v.Range(); lo != -40 || hi != 40 {
		t.Fatalf("Range = %v..%v; want -40..40", lo, hi)
	}
	along := lookAlong(nt3dmath.Vec3{X: -20, Y: .5, Z: .5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	for _, c := range []struct {
		name string
		rng  [2]float32
		want float32
	}{
		{"the volume's own range", [2]float32{}, 1},
		{"a wider range", [2]float32{-120, 120}, 160.0 / 240},
		{"a range above the maximum", [2]float32{100, 200}, 0},
		{"a range below the maximum", [2]float32{-100, 0}, 1},
		{"an inverted range", [2]float32{120, -120}, 80.0 / 240},
	} {
		_, _, f := volumeFrame(t, v, VolumeStyle{Range: c.rng}, along, 16, 16)
		// The default transfer function is white at the mapped value's opacity.
		if got := castCenter(t, f); !near32(got[3], c.want, 2e-3) || !near32(got[0], c.want, 2e-3) {
			t.Errorf("%s: %v; want coverage %v", c.name, got, c.want)
		}
	}
	// Across the ramp, each ray sees its own value: the far side of the
	// field is negative, and maps below the middle.
	across := lookAlong(nt3dmath.Vec3{X: 4, Y: -20, Z: .5}, nt3dmath.Vec3{Y: 1}, nt3dmath.Vec3{Z: 1}, 4.5, 100)
	_, _, f := volumeFrame(t, v, VolumeStyle{}, across, 90, 90)
	// The camera looks along +Y with +Z up, so +X is to its right: a ray at
	// pixel x sees grid coordinate 4 + 4.5·(2x/90 - 1).
	for _, x := range []float32{15.5, 45, 70.5} {
		grid := 4 + 4.5*(2*x/90-1)
		want := (10*grid - 40 + 40) / 80
		if got := castAt(t, f, x, 45)[3]; !near32(got, want, 2e-3) {
			t.Errorf("pixel %v sees grid %v: coverage %v; want %v", x, grid, got, want)
		}
	}
}

// Clip planes cut the volume in local coordinates: a ray keeps only the
// stretch where Normal·p ≥ Offset, on every plane.
func TestVolumeClipPlanesCutTheRay(t *testing.T) {
	v := signedRamp(t, 9)
	along := lookAlong(nt3dmath.Vec3{X: -20, Y: .5, Z: .5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	mip := func(clips ...VolumeClip) float32 {
		_, _, f := volumeFrame(t, v, VolumeStyle{Step: .125, Clip: clips}, along, 16, 16)
		return castCenter(t, f)[3]
	}
	// Keeping x ≤ 6 leaves a maximum of 20, interpolated at the plane: the
	// last sample is half a step short of it, so within 10·0.0625 of 20.
	if got, want := mip(VolumeClip{Normal: nt3dmath.Vec3{X: -1}, Offset: -6}), float32(60.0/80); !near32(got, want, .01) {
		t.Errorf("clipped to x ≤ 6: coverage %v; want %v", got, want)
	}
	// A normal need not be a unit vector.
	if got, want := mip(VolumeClip{Normal: nt3dmath.Vec3{X: -2}, Offset: -12}), float32(60.0/80); !near32(got, want, .01) {
		t.Errorf("clipped by a longer normal: coverage %v; want %v", got, want)
	}
	// Two planes that leave nothing draw nothing.
	if got := mip(VolumeClip{Normal: nt3dmath.Vec3{X: -1}, Offset: -2}, VolumeClip{Normal: nt3dmath.Vec3{X: 1}, Offset: 3}); got != 0 {
		t.Errorf("clipped away: coverage %v; want 0", got)
	}
	// A plane parallel to the ray keeps or drops it whole.
	if got := mip(VolumeClip{Normal: nt3dmath.Vec3{Y: 1}, Offset: 5}); got != 0 {
		t.Errorf("clipped by a plane beside the ray: coverage %v; want 0", got)
	}
	if got := mip(VolumeClip{Normal: nt3dmath.Vec3{Y: 1}, Offset: -5}); !near32(got, 1, 2e-3) {
		t.Errorf("kept by a plane beside the ray: coverage %v; want 1", got)
	}
	// A slab clipped to half its depth absorbs as half of it.
	data := make([]uint8, 8*2*2)
	slab := newTestVolume(t, VolumeGrid{Size: [3]int{8, 2, 2}, Uint8: data})
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(51), Clip: []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: 3.5}}}
	_, _, f := volumeFrame(t, slab, style, along, 16, 16)
	if got, want := castCenter(t, f)[3], float32(1-math.Pow(.8, 4)); !near32(got, want, 1e-4) {
		t.Errorf("a slab clipped to four units: opacity %v; want %v", got, want)
	}
}

// brightVoxel is a field of zeros with one sample of 1000.
func brightVoxel(t *testing.T, grid VolumeGrid, at [3]int) *Volume {
	grid.Uint16 = make([]uint16, grid.Size[0]*grid.Size[1]*grid.Size[2])
	grid.Uint16[at[0]+grid.Size[0]*(at[1]+grid.Size[1]*at[2])] = 1000
	return newTestVolume(t, grid)
}

// brightest is where a frame's volume is brightest, among pixel centers.
func brightest(t *testing.T, f Frame) (x, y int, peak float32) {
	for py := range f.Height {
		for px := range f.Width {
			if a := castAt(t, f, float32(px)+.5, float32(py)+.5)[3]; a > peak {
				x, y, peak = px, py, a
			}
		}
	}
	return x, y, peak
}

// One bright sample shows where its voxel's center lies in the world: at
// its grid coordinates through spacing, axes and origin, then the node's
// transform. Around it the brightness falls off linearly to the neighboring
// sample centers, and a ray through the center finds nearly all of it: the
// samples straddle the center by a quarter of a voxel at the default step,
// so at least three quarters.
func TestVolumeSingleVoxelLandsAtItsCenter(t *testing.T) {
	for _, c := range []struct {
		name string
		grid VolumeGrid
		at   [3]int
		want nt3dmath.Vec3 // The voxel's center, in local coordinates.
	}{
		{"unit grid", VolumeGrid{Size: [3]int{9, 9, 5}}, [3]int{6, 2, 1}, nt3dmath.Vec3{X: 6, Y: 2, Z: 1}},
		{"anisotropic spacing", VolumeGrid{Size: [3]int{9, 5, 5}, Spacing: nt3dmath.Vec3{X: 1, Y: 2, Z: 2.5}}, [3]int{6, 1, 3}, nt3dmath.Vec3{X: 6, Y: 2, Z: 7.5}},
		{"an origin", VolumeGrid{Size: [3]int{9, 9, 5}, Origin: nt3dmath.Vec3{X: -4, Y: -4, Z: 1}}, [3]int{6, 2, 1}, nt3dmath.Vec3{X: 2, Y: -2, Z: 2}},
		{"axes exchanged and flipped", VolumeGrid{Size: [3]int{9, 9, 5}, Axes: [3]nt3dmath.Vec3{{Y: 1}, {X: -1}, {Z: 1}}}, [3]int{6, 2, 1}, nt3dmath.Vec3{X: -2, Y: 6, Z: 1}},
	} {
		v := brightVoxel(t, c.grid, c.at)
		// Looking down -Z with +Y up, 16 units across at 4 pixels a unit,
		// centered on (4, 4): local (x, y) is at pixel (4·(x+4), 4·(12-y)).
		camera := lookAlong(nt3dmath.Vec3{X: 4, Y: 4, Z: 50}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 8, 100)
		_, _, f := volumeFrame(t, v, VolumeStyle{Range: [2]float32{0, 1000}}, camera, 64, 64)
		wantX, wantY := 4*(c.want.X+4), 4*(12-c.want.Y)
		peak := castAt(t, f, wantX, wantY)[3]
		if peak < .75 {
			t.Errorf("%s: a ray through the voxel's center finds %v of it; want at least 0.75", c.name, peak)
		}
		// Half a voxel away along local X it has fallen to half of that.
		spacing := v.Spacing()
		axis := c.grid.Axes[0]
		if axis == (nt3dmath.Vec3{}) {
			axis = nt3dmath.Vec3{X: 1}
		}
		off := axis.Scale(spacing.X / 2)
		if got := castAt(t, f, wantX+4*off.X, wantY-4*off.Y)[3]; !near32(got, peak/2, .01) {
			t.Errorf("%s: half a voxel along i: %v; want %v", c.name, got, peak/2)
		}
		// And a whole voxel away, at the next sample's center, to nothing.
		off = axis.Scale(spacing.X)
		if got := castAt(t, f, wantX+4*off.X, wantY-4*off.Y)[3]; !near32(got, 0, 1e-3) {
			t.Errorf("%s: a voxel along i: %v; want 0", c.name, got)
		}
		if x, y, _ := brightest(t, f); abs(float32(x)+.5-wantX) > 1 || abs(float32(y)+.5-wantY) > 1 {
			t.Errorf("%s: brightest at pixel (%d, %d); want (%v, %v)", c.name, x, y, wantX, wantY)
		}
	}
}

// A node's transform places the volume without changing how it looks: a
// slab scaled to twice its size is as opaque as before, since steps and
// opacity are measured in the volume's local units, and a rotated and moved
// one is found where the transform puts it.
func TestVolumeNodeTransformKeepsItsMeasure(t *testing.T) {
	data := make([]uint8, 8*4*4)
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 4, 4}, Uint8: data})
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(51)}
	want := float32(1 - math.Pow(.8, 8))
	for _, c := range []struct {
		name      string
		transform nt3dmath.Mat4
		camera    Camera
	}{
		{"as it lies", nt3dmath.Identity(), lookAlong(nt3dmath.Vec3{X: -30, Y: 1.5, Z: 1.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 8, 100)},
		{"twice the size", nt3dmath.Scaling(nt3dmath.Vec3{X: 2, Y: 2, Z: 2}), lookAlong(nt3dmath.Vec3{X: -30, Y: 3, Z: 3}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 8, 100)},
		{"stretched along the ray", nt3dmath.Scaling(nt3dmath.Vec3{X: 3, Y: 1, Z: 1}), lookAlong(nt3dmath.Vec3{X: -30, Y: 1.5, Z: 1.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 8, 100)},
		// Turned a quarter about Z, i runs along world +Y; then moved.
		{"turned and moved", nt3dmath.Translation(nt3dmath.Vec3{X: 100, Y: 50, Z: -7}).Mul(nt3dmath.RotationZ(math.Pi / 2)), lookAlong(nt3dmath.Vec3{X: 98.5, Y: 20, Z: -5.5}, nt3dmath.Vec3{Y: 1}, nt3dmath.Vec3{Z: 1}, 8, 100)},
	} {
		s, id, _ := volumeFrame(t, v, style, c.camera, 16, 16)
		check(t, s.SetTransform(id, c.transform))
		f, err := s.StillFrame(c.camera, 16, 16)
		check(t, err)
		if got := castCenter(t, f)[3]; !near32(got, want, 2e-4) {
			t.Errorf("%s: opacity %v; want %v", c.name, got, want)
		}
	}
}

// Zooming an orthographic camera moves the rays apart or together and
// nothing else: the center ray is as bright, and what lies at the far side
// of the field still shows. A perspective camera's center ray is the same
// from any distance outside the field.
func TestVolumeZoomKeepsDepthAndCenterBrightness(t *testing.T) {
	// A bright sample at the far end of the center ray, behind thin haze.
	data := make([]uint16, 9*9*33)
	for i := range data {
		data[i] = 20
	}
	data[4+9*(4+9*0)] = 1000 // The camera looks down -Z, so k = 0 is farthest.
	v := newTestVolume(t, VolumeGrid{Size: [3]int{9, 9, 33}, Uint16: data})
	style := VolumeStyle{Mode: VolumeComposite, Range: [2]float32{0, 1000}, OpacityLength: 4}
	var first [4]float32
	for i, half := range []float64{32, 16, 5, 1, .2} {
		camera := lookAlong(nt3dmath.Vec3{X: 4, Y: 4, Z: 60}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, half, 200)
		_, _, f := volumeFrame(t, v, style, camera, 33, 33)
		got := castCenter(t, f)
		if i == 0 {
			first = got
			// The haze alone would leave this; the far sample adds to it.
			haze := float32(1 - math.Pow(1-.02, 33.0/4))
			if got[3] < haze+.02 {
				t.Fatalf("the far sample does not show through: opacity %v, haze alone %v", got[3], haze)
			}
			continue
		}
		for k := range got {
			if !near32(got[k], first[k], 1e-5) {
				t.Errorf("zoomed to ±%v: center ray %v; want %v as at ±32", half, got, first)
				break
			}
		}
	}
	for _, mode := range []VolumeMode{VolumeMIP, VolumeComposite} {
		style.Mode = mode
		var first [4]float32
		for i, distance := range []float64{40, 80, 300} {
			camera := Camera{Projection: Perspective, FOV: 30}.LookAt(nt3dmath.Vec3{X: 4 + float32(distance), Y: 4, Z: 16}, nt3dmath.Vec3{X: 4, Y: 4, Z: 16})
			_, _, f := volumeFrame(t, v, style, camera, 33, 33)
			got := castCenter(t, f)
			if i == 0 {
				first = got
				if got[3] == 0 {
					t.Fatalf("mode %d: the center ray misses the field", mode)
				}
				continue
			}
			for k := range got {
				if !near32(got[k], first[k], 2e-4) {
					t.Errorf("mode %d from %v away: center ray %v; want %v", mode, distance, got, first)
					break
				}
			}
		}
	}
}

// A camera inside the volume sees the part of it ahead of its near plane:
// the ray starts there, not at the field's edge behind the camera.
func TestVolumeCameraInsideStartsAtTheNearPlane(t *testing.T) {
	data := make([]uint8, 32*8*8)
	v := newTestVolume(t, VolumeGrid{Size: [3]int{32, 8, 8}, Uint8: data})
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(26), Step: .25} // About a tenth per unit.
	per := 1 - 26.0/255
	for _, c := range []struct {
		name   string
		camera Camera
		ahead  float64 // Units of the field between the near plane and its far face.
	}{
		// The eye at x = 10 looks along +X; the field ends at 31.5.
		{"orthographic", func() Camera {
			c := lookAlong(nt3dmath.Vec3{X: 10, Y: 3.5, Z: 3.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 2, 100)
			c.Near = 1.5
			return c
		}(), 31.5 - 11.5},
		{"perspective", func() Camera {
			c := Camera{Projection: Perspective, FOV: 40, Near: 1.5, Far: 200}.LookAt(nt3dmath.Vec3{X: 10, Y: 3.5, Z: 3.5}, nt3dmath.Vec3{X: 20, Y: 3.5, Z: 3.5})
			return c
		}(), 31.5 - 11.5},
	} {
		_, _, f := volumeFrame(t, v, style, c.camera, 17, 17)
		got := castCenter(t, f)[3]
		want := float32(1 - math.Pow(per, c.ahead))
		if !near32(got, want, 2e-3) {
			t.Errorf("%s: opacity %v; want %v for %v units ahead of the near plane", c.name, got, want, c.ahead)
		}
	}
}

// Rays stop at the nearest opaque surface, so a volume and a mesh share a
// picture: a surface inside the volume shows through the part in front of
// it, tinted by just that part; one in front hides the volume; one behind
// is seen through all of it. Software pixels, on a linear-light frame.
func TestVolumeRaysStopAtOpaqueSurfaces(t *testing.T) {
	data := make([]uint8, 8*8*8)
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 8, 8}, Uint8: data, Origin: nt3dmath.Vec3{X: -3.5, Y: -3.5, Z: -3.5}})
	// White haze, a fifth per unit: the field spans z = -4..4.
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(51)}
	red := color.RGBA{200, 0, 0, 255}
	for _, c := range []struct {
		name  string
		z     float32 // Where the red square lies.
		front float64 // Units of the field in front of it.
	}{
		{"behind the volume", -6, 8},
		{"inside the volume", 1, 3},
		{"at the middle", 0, 4},
		{"in front of the volume", 6, 0},
	} {
		s := NewScene()
		s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: even})
		_, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
		check(t, err)
		_, err = s.SetGeometry("square", quad(2, c.z, red, &Material{Shading: ShadeUnlit}, false))
		check(t, err)
		camera := lookAlong(nt3dmath.Vec3{Z: 30}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 6, 100)
		f, err := s.StillFrame(camera, 48, 48)
		check(t, err)
		result, err := RenderSoftware(f)
		check(t, err)
		// Over the square: white at the front part's coverage, over red.
		a := 1 - math.Pow(.8, c.front)
		wantR := encode8(float32(a + (1-a)*decodeSRGB(200.0/255)))
		wantG := encode8(float32(a))
		got := result.Image.RGBAAt(24, 24)
		if gap(int(got.R)-int(wantR)) > 1 || gap(int(got.G)-int(wantG)) > 1 || got.B != got.G {
			t.Errorf("%s: over the square %v; want about (%d, %d, %d)", c.name, got, wantR, wantG, wantG)
		}
		// Beside the square, inside the field: all eight units over black.
		all := encode8(float32(1 - math.Pow(.8, 8)))
		if got := result.Image.RGBAAt(24, 12); gap(int(got.R)-int(all)) > 1 || got.G != got.R {
			t.Errorf("%s: beside the square %v; want gray %d", c.name, got, all)
		}
		// Outside the field: the background.
		if got := result.Image.RGBAAt(2, 2); got != (color.RGBA{A: 255}) {
			t.Errorf("%s: outside the field %v; want black", c.name, got)
		}
		// The volume writes no depth: the square's is all there is.
		if d := result.Depth[12*48+24]; !math.IsInf(float64(d), 1) {
			t.Errorf("%s: depth %v where only the volume is; want none", c.name, d)
		}
	}
}

// gap is how far apart two channel values are.
func gap(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// A transfer function gives the mapped value its color and opacity: mixed
// linearly between stops, held outside them, with two stops at one value a
// step. Compositing a slab shows the transfer color at the slab's opacity.
func TestVolumeTransferFunctionMapsColorAndOpacity(t *testing.T) {
	style := VolumeStyle{Transfer: []VolumeStop{
		{.25, color.RGBA{255, 0, 0, 0}},
		{.5, color.RGBA{255, 0, 0, 255}},
		{.5, color.RGBA{0, 0, 255, 255}},
		{.75, color.RGBA{0, 255, 0, 51}},
	}}
	lut := style.lut(false)
	for _, c := range []struct {
		x    float32
		want [4]float32
	}{
		{0, [4]float32{1, 0, 0, 0}},                                          // Before the first stop: the first.
		{.375, [4]float32{1, 0, 0, .5}},                                      // Halfway up the first ramp.
		{.625, [4]float32{0, .5, .5, .6}},                                    // Halfway down the second.
		{1, [4]float32{0, 1, 0, .2}},                                         // After the last: the last.
		{128.0 / 255, [4]float32{0, 2.0 / 255, 1 - 2.0/255, 1 - .8*2.0/255}}, // Just past the step: blue.
	} {
		got := lut[int(c.x*255+.5)]
		for k := range got {
			if !near32(got[k], c.want[k], .01) {
				t.Errorf("transfer at %v = %v; want %v", c.x, got, c.want)
				break
			}
		}
	}
	// Linear frames mix the colors in linear light.
	if got := style.lut(true)[159]; !near32(got[1], float32(decodeSRGB(1))/2, .01) {
		t.Errorf("in linear light, green at 0.625 = %v; want 0.5", got[1])
	}
	// The default: white, as opaque as the value.
	if got := (&VolumeStyle{}).lut(true)[51]; got != ([4]float32{1, 1, 1, .2}) {
		t.Errorf("default transfer at 0.2 = %v; want white at 0.2", got)
	}

	// A slab of value 150 in 100..200 maps to the step's blue side.
	data := make([]uint8, 4*4*4)
	for i := range data {
		data[i] = 151
	}
	v := newTestVolume(t, VolumeGrid{Size: [3]int{4, 4, 4}, Uint8: data})
	style.Mode, style.Range = VolumeComposite, [2]float32{100, 200}
	camera := lookAlong(nt3dmath.Vec3{X: -20, Y: 1.5, Z: 1.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	s, id, f := volumeFrame(t, v, style, camera, 8, 8)
	got := castCenter(t, f)
	if !(got[2] > .9 && got[0] == 0 && got[3] > .99) {
		t.Errorf("a slab on the blue side of the step: %v; want opaque blue", got)
	}
	// Changing the style changes the picture and keeps the samples: the
	// next frame holds the same volume, and the frame taken before the
	// change still draws as it did.
	style.Range = [2]float32{160, 400}
	g := Geometry{Volume: v, VolumeStyle: style}
	check(t, s.SetNodeGeometry(id, g))
	after, err := s.StillFrame(camera, 8, 8)
	check(t, err)
	if after.Draws[0].Geometry.Volume != v {
		t.Error("a style change replaced the volume")
	}
	if now := castCenter(t, after); now[3] != 0 {
		t.Errorf("a slab below the range, at the transparent red stop: %v; want nothing", now)
	}
	if again := castCenter(t, f); again != got {
		t.Errorf("the earlier frame changed with the scene: %v; was %v", again, got)
	}
	// The scene copied the style it was given: editing the caller's stops
	// afterward changes nothing it holds.
	g.VolumeStyle.Transfer[0].Color = color.RGBA{9, 9, 9, 255}
	held, err := s.StillFrame(camera, 8, 8)
	check(t, err)
	if held.Draws[0].Geometry.VolumeStyle.Transfer[0].Color != (color.RGBA{255, 0, 0, 0}) {
		t.Error("the scene shares the caller's transfer stops")
	}
}

// A ray never takes more than MaxVolumeSteps samples: a stretch that would
// need more at the style's step is covered by that many longer steps, and
// a compositing ray stops once what is behind it cannot show.
func TestVolumeBoundsWorkPerRay(t *testing.T) {
	data := make([]uint8, 16*2*2)
	v := newTestVolume(t, VolumeGrid{Size: [3]int{16, 2, 2}, Uint8: data})
	camera := lookAlong(nt3dmath.Vec3{X: -20, Y: .5, Z: .5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Z: 1}, 4, 100)
	// At a step of a millionth, the 16 units would take 16 million samples.
	style := VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(26), Step: 1e-6}
	_, _, f := volumeFrame(t, v, style, camera, 8, 8)
	want := float32(1 - math.Pow(1-26.0/255, 16))
	if got := castCenter(t, f)[3]; !near32(got, want, 2e-3) {
		t.Errorf("held to MaxVolumeSteps: opacity %v; want %v", got, want)
	}
	style.Mode = VolumeMIP
	_, _, f = volumeFrame(t, v, style, camera, 8, 8)
	if got := castCenter(t, f)[3]; !near32(got, 26.0/255, 1e-6) {
		t.Errorf("MIP of zeros, held to MaxVolumeSteps: %v; want the transfer's 26/255", got)
	}
	// An opaque slab ends its rays early: fully covered, in white.
	style = VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(255)}
	_, _, f = volumeFrame(t, v, style, camera, 8, 8)
	if got := castCenter(t, f); !near32(got[3], 1, 1e-6) || !near32(got[0], 1, 1e-6) {
		t.Errorf("an opaque slab: %v; want opaque white", got)
	}
}

// A volume counts toward the scene's bounds, is framed by Fit, is culled
// when it leaves the view, counts as a drawn instance, and is hidden with
// its node.
func TestVolumeIsBoundedCulledAndFramed(t *testing.T) {
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 4, 4}, Uint8: make([]uint8, 128), Origin: nt3dmath.Vec3{X: 100}})
	s := NewScene()
	id, err := s.SetGeometry("volume", Geometry{Volume: v})
	check(t, err)
	if b := s.Bounds(); b.Min != v.Bounds().Min || b.Max != v.Bounds().Max {
		t.Errorf("scene bounds %v..%v; want the volume's %v..%v", b.Min, b.Max, v.Bounds().Min, v.Bounds().Max)
	}
	fit := DefaultCamera().Fit(s.Bounds(), 1)
	f, err := s.StillFrame(fit, 32, 32)
	check(t, err)
	if stats := f.Stats(); stats.DrawnInstances != 1 {
		t.Errorf("framed by Fit: %d drawn instances; want 1", stats.DrawnInstances)
	}
	away := DefaultCamera() // Looks at the origin, a hundred units off.
	f, err = s.StillFrame(away, 32, 32)
	check(t, err)
	if stats := f.Stats(); stats.DrawnInstances != 0 {
		t.Errorf("out of view: %d drawn instances; want 0", stats.DrawnInstances)
	}
	check(t, s.SetVisible(id, false))
	f, err = s.StillFrame(fit, 32, 32)
	check(t, err)
	if stats := f.Stats(); stats.DrawnInstances != 0 {
		t.Errorf("hidden: %d drawn instances; want 0", stats.DrawnInstances)
	}
}

// Wireframe shows a volume as the edges of its field's box, where its
// transform puts it.
func TestVolumeWireframeShowsItsBox(t *testing.T) {
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 8, 8}, Uint8: make([]uint8, 512), Origin: nt3dmath.Vec3{X: -3.5, Y: -3.5, Z: -3.5}})
	s := NewScene()
	id, err := s.SetGeometry("volume", Geometry{Volume: v})
	check(t, err)
	camera := DefaultCamera().Fit(s.Bounds(), 2)
	draw := func() string {
		f, err := s.StillFrame(camera, 80, 40)
		check(t, err)
		text, err := RenderWireframe(f, 80, 40)
		check(t, err)
		return text
	}
	whole := draw()
	if strings.TrimSpace(whole) == "" {
		t.Fatal("wireframe shows nothing of a volume")
	}
	check(t, s.SetTransform(id, nt3dmath.Scaling(nt3dmath.Vec3{X: .25, Y: .25, Z: .25})))
	if small := draw(); small == whole || strings.TrimSpace(small) == "" {
		t.Error("wireframe does not follow the volume's transform")
	}
}

// A pick passes through a volume: it has no surface to hit, and what lies
// behind it is found.
func TestVolumePickPassesThrough(t *testing.T) {
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 8, 8}, Uint8: make([]uint8, 512), Origin: nt3dmath.Vec3{X: -3.5, Y: -3.5, Z: -3.5}})
	s := NewScene()
	_, err := s.SetGeometry("volume", Geometry{Volume: v})
	check(t, err)
	camera := lookAlong(nt3dmath.Vec3{Z: 30}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 6, 100)
	pick := func() *Hit {
		f, err := s.StillFrame(camera, 48, 48)
		check(t, err)
		hit, err := s.TryPick(camera, f, 24, 24, 0)
		check(t, err)
		return hit
	}
	if hit := pick(); hit != nil {
		t.Errorf("picked %+v in a scene of one volume", hit)
	}
	behind, err := s.SetGeometry("square", quad(2, -6, blue, nil, false))
	check(t, err)
	if hit := pick(); hit == nil || hit.Node != behind {
		t.Errorf("pick through the volume = %+v; want the square behind it", hit)
	}
}

// testPhantom is a synthetic field for whole-picture tests: a soft shell
// with a seam, a bright off-center inclusion and a dimmer one, at unequal
// spacing, in any sample format. A signed volume's values run negative.
func testPhantom(t testing.TB, format VolumeFormat, size [3]int, spacing nt3dmath.Vec3) *Volume {
	t.Helper()
	n := size[0] * size[1] * size[2]
	grid := VolumeGrid{Size: size, Spacing: spacing}
	switch format {
	case VolumeUint8:
		grid.Uint8 = make([]uint8, n)
	case VolumeInt16:
		grid.Int16 = make([]int16, n)
	case VolumeUint16:
		grid.Uint16 = make([]uint16, n)
	default:
		grid.Float32 = make([]float32, n)
	}
	half := nt3dmath.Vec3{X: float32(size[0]-1) * spacing.X / 2, Y: float32(size[1]-1) * spacing.Y / 2, Z: float32(size[2]-1) * spacing.Z / 2}
	radius := min(half.X, half.Y, half.Z)
	ball := func(p, c nt3dmath.Vec3, r float32) float32 {
		d := p.Sub(c)
		return max(0, 1-d.Dot(d)/(r*r))
	}
	for k := range size[2] {
		for j := range size[1] {
			for i := range size[0] {
				p := nt3dmath.Vec3{X: float32(i)*spacing.X - half.X, Y: float32(j)*spacing.Y - half.Y, Z: float32(k)*spacing.Z - half.Z}
				d := float32(math.Sqrt(float64(p.Dot(p)))) - radius*.85
				value := .3 * float32(math.Exp(float64(-d*d/(radius*radius*.02)))) * (1 + .5*p.X/radius)
				value = max(value, ball(p, nt3dmath.Vec3{X: radius * .25, Y: -radius * .3, Z: radius * .2}, radius*.35))
				value = max(value, .6*ball(p, nt3dmath.Vec3{X: -radius * .35, Y: radius * .2, Z: -radius * .25}, radius*.25))
				at := i + size[0]*(j+size[1]*k)
				switch format {
				case VolumeUint8:
					grid.Uint8[at] = uint8(value * 255)
				case VolumeInt16:
					grid.Int16[at] = int16(value*4000 - 1000)
				case VolumeUint16:
					grid.Uint16[at] = uint16(value * 60000)
				default:
					grid.Float32[at] = value*2.5e-3 - 1e-3 // Small and signed, as a simulation's might be.
				}
			}
		}
	}
	v, err := NewVolume(grid)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The volume shader's uniform is laid out by hand in Go (volumeCaster.uniform)
// and in WGSL (VolumeUniforms): both kinds of the shader declare the bytes
// Go writes, and each kind, whole or in bricks, holds its own texture's code
// and not the others'.
func TestVolumeUniformMatchesTheShader(t *testing.T) {
	marks := []string{"textureSampleLevel(samples", "let bits =", "textureLoad(samples, c, 0).r;}", "textureLoad(samples, c, 0).r * 255.0;}"}
	for variant := range volumeVariants {
		bricked := variant >= volumeBricked
		own := marks[variant%volumeBricked]
		if bricked && variant%volumeBricked == volumeFiltered {
			own = marks[3] // An atlas of 8-bit samples is read, not filtered.
		}
		src := volumeShaderSource(variant)
		size, _, err := parseWGSLLayout(src).sizeAlign("VolumeUniforms")
		if err != nil || size != volumeUniformSize {
			t.Errorf("variant %d: the shader's VolumeUniforms is %d bytes (%v), but Go writes volumeUniformSize, %d", variant, size, err, volumeUniformSize)
		}
		others := 0
		for _, mark := range marks {
			if mark != own && strings.Contains(src, mark) {
				others++
			}
		}
		if !strings.Contains(src, own) || others != 0 || strings.Count(src, "fn field(") != 1 || strings.Count(src, "var samples:") != 1 ||
			strings.Contains(src, "var pages:") != bricked {
			t.Errorf("variant %d does not hold exactly its own kind of texture", variant)
		}
		for _, placeholder := range []string{"MAX_STEPS", "LUT_SIZE", "LUT_QUARTER", "MAX_CLIPS", "MAX_SECTIONS", "SLAB_STEPS", "MAX_EDGES", "EDGE_BIAS", "MAX_LABELS", "HALF_LABELS", "OPAQUE"} {
			if strings.Contains(src, placeholder) {
				t.Errorf("variant %d: %s is not filled in", variant, placeholder)
			}
		}
	}
	v := newTestVolume(t, VolumeGrid{Size: [3]int{2, 2, 2}, Int16: make([]int16, 8)})
	style := VolumeStyle{Mode: VolumeComposite, Clip: make([]VolumeClip, MaxVolumeClips)}
	for i := range style.Clip {
		style.Clip[i].Normal.X = 1
	}
	caster, ok := newVolumeCaster(&Frame{Matrix: nt3dmath.Identity()}, &Draw{Geometry: Geometry{Volume: v, VolumeStyle: style}}, 4, 4)
	if !ok {
		t.Fatal("no caster")
	}
	if got := len(caster.uniform(nil)); got != volumeUniformSize {
		t.Errorf("the caster writes %d bytes; volumeUniformSize is %d", got, volumeUniformSize)
	}
}

// Float32 samples are kept as they are, fractions and signs included, and
// read, ranged and projected like the others. A constant float field maps
// over a range of one from its value.
func TestVolumeFloat32Samples(t *testing.T) {
	data := make([]float32, 9*2*2)
	for i := range data {
		data[i] = .25*float32(i%9) - 1.5 // -1.5 to 0.5 along i.
	}
	v := newTestVolume(t, VolumeGrid{Size: [3]int{9, 2, 2}, Float32: data})
	if lo, hi := v.Range(); lo != -1.5 || hi != .5 || v.Format() != VolumeFloat32 || v.Bytes() != 36*4 {
		t.Fatalf("Range %v..%v, %v, %d bytes", lo, hi, v.Format(), v.Bytes())
	}
	if got, ok := v.Sample(nt3dmath.Vec3{X: 2.5, Y: .5, Z: .5}); !ok || !near32(got, -.875, 1e-6) {
		t.Errorf("Sample = %v, %v; want -0.875", got, ok)
	}
	if got, ok := v.At(8, 1, 1); !ok || got != .5 {
		t.Errorf("At = %v, %v; want 0.5", got, ok)
	}
	// Across the ramp, at the middle of the field: halfway up the range.
	across := lookAlong(nt3dmath.Vec3{X: 4, Y: -20, Z: .5}, nt3dmath.Vec3{Y: 1}, nt3dmath.Vec3{Z: 1}, 4.5, 100)
	_, _, f := volumeFrame(t, v, VolumeStyle{}, across, 90, 90)
	if got := castCenter(t, f)[3]; !near32(got, .5, 2e-3) {
		t.Errorf("projected across the ramp: %v; want 0.5", got)
	}
	constant := newTestVolume(t, VolumeGrid{Size: [3]int{2, 2, 2}, Float32: []float32{7, 7, 7, 7, 7, 7, 7, 7}})
	if lo, inverse := (&VolumeStyle{}).scalarRange(constant); lo != 7 || inverse != 1 {
		t.Errorf("a constant float field maps from %v at %v a unit; want 7 and 1", lo, inverse)
	}
}

// A section samples the actual intersection, even between two signed samples.
// A foreground depth stop must hide the section as well as the volume.
func TestVolumeSection(t *testing.T) {
	vol, err := NewVolume(VolumeGrid{Size: [3]int{1, 1, 2}, Int16: []int16{-1000, 1000}})
	if err != nil {
		t.Fatal(err)
	}
	id := nt3dmath.Identity()
	c := volumeCaster{vol: vol, inverse: id, toLocal: id, toGrid: id, width: 1, height: 1, step: .5, lo: -1000, scale: 1. / 2000, clipCount: 1, sectionCount: 1}
	for _, sign := range []float32{1, -1} {
		c.clips[0] = [4]float32{0, 0, sign, .25 * sign}
		c.sections[0] = casterSection{plane: c.clips[0], far: c.clips[0][3], opacity: .8, lo: c.lo, scale: c.scale, tint: [3]float32{1, 1, 1}}
		if got := c.cast(.5, .5, 1); !near32(got[0], .2, 1e-6) || got[0] != got[1] || got[1] != got[2] || !near32(got[3], .8, 1e-6) {
			t.Fatal(got)
		}
		if got := c.cast(.5, .5, .1); got != [4]float32{} {
			t.Fatal(got)
		}
	}
	for _, a := range []float32{-1, 2, float32(math.NaN())} {
		s := VolumeStyle{SectionOpacity: a, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}}}}
		if s.validate() == nil {
			t.Fatal(a)
		}
	}
}

// cast is castWith for one ray.
func (c *volumeCaster) cast(px, py, depth float32) (out [4]float32) {
	var m brickMemo
	return c.castWith(&m, px, py, depth)
}
