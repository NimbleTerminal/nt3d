// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"context"
	"fmt"
	"image/color"
	"math"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// VolumeMain shows a dense scalar field, ray marched: a synthetic scan of a
// hollow shell with two inclusions, at unequal voxel spacing, with an opaque
// bar through it, as a maximum intensity projection or composited through a
// transfer function.
func VolumeMain() { mainDemo(false, sceneVolume) }

// volumeField is one of the demo's fields: what it is called, its grid, and
// its value, 0..1, at a position in local units from the grid's center. To
// show another field, add one here: a simulation's density, a measured
// grid, a distance function.
type volumeField struct {
	name    string
	size    [3]int
	spacing nt3dmath.Vec3
	// format is how the samples are stored: int16 from -1000 to 3000, as a
	// CT scan's values run; bytes; or float32 as computed, less a half so
	// that they run negative.
	format nt3d.VolumeFormat
	value  func(p nt3dmath.Vec3) float32
}

var volumeFields = []volumeField{
	// 128×128 samples a millimeter apart in 48 slices 2.5 apart: a scan's
	// proportions, where spacing along the slices is much the coarsest.
	{"phantom", [3]int{128, 128, 48}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}, nt3d.VolumeInt16, phantomField},
	{"interference", [3]int{96, 96, 96}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, nt3d.VolumeUint8, interferenceField},
	{"gyroid", [3]int{80, 80, 80}, nt3dmath.Vec3{X: 1.25, Y: 1.25, Z: 1.25}, nt3d.VolumeFloat32, gyroidField},
}

// phantomField is a hollow shell with a brighter seam around it, a bright
// inclusion on one side and a dimmer one deeper on the other: nothing in it
// is symmetric, so every turn of the camera shows.
func phantomField(p nt3dmath.Vec3) float32 {
	const radius = 52
	blob := func(c nt3dmath.Vec3, r, peak float32) float32 {
		d := p.Sub(c)
		q := d.Dot(d) / (r * r)
		if q >= 1 {
			return 0
		}
		// Denser toward one side, so the inclusion has a visible facing.
		return peak * (1 - q) * (1 - .3*(d.X+d.Y)/r)
	}
	r := float32(math.Sqrt(float64(p.Dot(p))))
	gap := r - radius
	seam := p.Y - .2*p.X + .5*p.Z
	shell := (.2 + .22*float32(math.Exp(float64(-seam*seam/40)))) * float32(math.Exp(float64(-gap*gap/18)))
	return min(1, max(shell, blob(nt3dmath.Vec3{X: 9, Y: -16, Z: 22}, 19, 1), blob(nt3dmath.Vec3{X: -18, Y: 15, Z: -12}, 14, .62)))
}

// interferenceField is two wave sources' standing pattern, fading outward:
// a field with no surfaces at all.
func interferenceField(p nt3dmath.Vec3) float32 {
	wave := func(c nt3dmath.Vec3) float32 {
		d := p.Sub(c)
		return float32(math.Sin(float64(d.Dot(d)) / 110))
	}
	fade := float32(math.Exp(float64(-p.Dot(p) / 1500)))
	return fade * (.5 + .5*wave(nt3dmath.Vec3{X: -22})*wave(nt3dmath.Vec3{X: 20, Y: 10, Z: 14}))
}

// gyroidField is a gyroid, the triply periodic surface, as the density of a
// thin sheet about it inside a ball: a field given by a formula, in floats.
func gyroidField(p nt3dmath.Vec3) float32 {
	const k = 2 * math.Pi / 46
	x, y, z := float64(p.X)*k, float64(p.Y)*k, float64(p.Z)*k
	g := math.Sin(x)*math.Cos(y) + math.Sin(y)*math.Cos(z) + math.Sin(z)*math.Cos(x)
	inside := max(0, 1-float32(p.Dot(p))/(48*48))
	return float32(math.Exp(-g*g*9)) * min(1, inside*6)
}

// build samples the field into a volume. Sample (i, j, k) is at the grid's
// center less half its extent, plus its index times the spacing: the grid's
// Origin puts the center of the field at the local origin.
func (f volumeField) build() (*nt3d.Volume, error) {
	n := f.size[0] * f.size[1] * f.size[2]
	half := nt3dmath.Vec3{X: float32(f.size[0]-1) * f.spacing.X / 2, Y: float32(f.size[1]-1) * f.spacing.Y / 2, Z: float32(f.size[2]-1) * f.spacing.Z / 2}
	grid := nt3d.VolumeGrid{Size: f.size, Spacing: f.spacing, Origin: half.Scale(-1)}
	switch f.format {
	case nt3d.VolumeInt16:
		grid.Int16 = make([]int16, n)
	case nt3d.VolumeFloat32:
		grid.Float32 = make([]float32, n)
	default:
		grid.Uint8 = make([]uint8, n)
	}
	at := 0
	for k := range f.size[2] {
		for j := range f.size[1] {
			for i := range f.size[0] {
				v := f.value(nt3dmath.Vec3{X: float32(i)*f.spacing.X - half.X, Y: float32(j)*f.spacing.Y - half.Y, Z: float32(k)*f.spacing.Z - half.Z})
				switch f.format {
				case nt3d.VolumeInt16:
					grid.Int16[at] = int16(-1000 + 4000*v)
				case nt3d.VolumeFloat32:
					grid.Float32[at] = v - .5
				default:
					grid.Uint8[at] = uint8(255 * v)
				}
				at++
			}
		}
	}
	return nt3d.NewVolume(grid)
}

// volumeLook is a transfer function and the mode it suits.
type volumeLook struct {
	name     string
	transfer []nt3d.VolumeStop
}

var volumeLooks = []volumeLook{
	// White, as opaque as the value: a plain projection.
	{"gray", nil},
	// A blue haze for the faint shell, amber for the middle, white-hot for
	// the dense inclusions.
	{"layers", []nt3d.VolumeStop{
		{Value: 0, Color: color.RGBA{0, 0, 0, 0}},
		{Value: .04, Color: color.RGBA{40, 90, 220, 0}},
		{Value: .12, Color: color.RGBA{60, 130, 255, 26}},
		{Value: .3, Color: color.RGBA{250, 170, 60, 60}},
		{Value: .7, Color: color.RGBA{255, 230, 170, 200}},
		{Value: 1, Color: color.RGBA{255, 255, 255, 255}},
	}},
	// Everything under a third is clear, and what is left is solid: a
	// surface, of a kind, with a step for an edge.
	{"solid", []nt3d.VolumeStop{
		{Value: .33, Color: color.RGBA{230, 120, 90, 0}},
		{Value: .33, Color: color.RGBA{230, 120, 90, 255}},
		{Value: 1, Color: color.RGBA{255, 240, 220, 255}},
	}},
}

// volumeWindows are the parts of a field's range the transfer function
// spans: all of it, its upper half, and a narrow band low down.
var volumeWindows = [][2]float32{{0, 1}, {.35, 1}, {.03, .3}}

// volumeScale takes the fields' local units, about 130 across, to a couple
// of scene units.
const volumeScale = 1.0 / 60

// volumeScene is the volume demo's state. Each field's volume is made when
// first shown and kept: switching back uploads nothing. sourced are the
// same fields supplied a brick at a time, which a renderer draws in bricks.
type volumeScene struct {
	volumes      []*nt3d.Volume
	sourced      []*nt3d.Volume
	bricks       bool
	node, bar    nt3d.NodeID
	field        int
	mode         nt3d.VolumeMode
	look, window int
	// cut is how the volume is cut: not at all, by a plane that faces the
	// camera, by that plane locked where it last faced, or by the locked
	// plane with a slab's projection on it. offset walks the plane through.
	cut    int
	offset float32
	locked nt3d.ClipPlane
	// lit lights the composited volume by its gradient, and draft draws
	// it as it would be drawn while it moves: unlit, at three times the step.
	lit, draft bool
	// labels is how each field's segmentation is shown: not at all, filled
	// on sections, outlined on sections, or in the volume as well.
	labels   int
	segments []*nt3d.VolumeLabels
	// picked is what the last pick found, and marked whether it is shown.
	picked         nt3d.VolumeHit
	marked         bool
	turn           float64 // Radians the volume has turned.
	lastTime       float64
	bytes, samples int
}

func volumeCamera(c *nt3d.Camera) {
	c.Elevation, c.Azimuth, c.Distance, c.Projection = 18, 35, 3.1, nt3d.Perspective
}

func (d *demo) setupVolume() error {
	d.volume = &volumeScene{mode: nt3d.VolumeComposite, look: 1, volumes: make([]*nt3d.Volume, len(volumeFields)), sourced: make([]*nt3d.Volume, len(volumeFields)), segments: make([]*nt3d.VolumeLabels, len(volumeFields))}
	d.scene.SetLook(nt3d.Look{
		Background: color.RGBA{10, 12, 20, 255},
		Lighting: nt3d.Lighting{
			Ambient: nt3d.Ambient{Sky: color.RGBA{255, 255, 255, 255}, Ground: color.RGBA{120, 120, 140, 255}, Intensity: .45},
			Lights:  []nt3d.Light{{Direction: nt3dmath.Vec3{X: .5, Y: -.4, Z: .8}, Intensity: .8}},
		},
	})
	var err error
	if d.volume.node, err = d.scene.Add(d.group, "volume"); err != nil {
		return err
	}
	// An opaque bar through the middle of the field, off its axes: every
	// ray stops where it meets the bar, inside the volume or not.
	bar, err := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 3.2, Y: .16, Z: .16}, Color: color.RGBA{226, 110, 52, 255}})
	if err != nil {
		return err
	}
	if d.volume.bar, err = d.scene.SetGeometry("bar", bar); err != nil {
		return err
	}
	if err = d.scene.Reparent(d.volume.bar, d.group); err != nil {
		return err
	}
	if err = d.scene.SetTransform(d.volume.bar, nt3dmath.RotationZ(2.05).Mul(nt3dmath.RotationY(-.3))); err != nil {
		return err
	}
	return d.showVolume()
}

// volumeStyle is the style the demo's state asks for.
func (d *demo) volumeStyle(v *nt3d.Volume) nt3d.VolumeStyle {
	s := d.volume
	lo, hi := v.Range()
	w := volumeWindows[s.window]
	style := nt3d.VolumeStyle{
		Mode:     s.mode,
		Range:    [2]float32{lo + (hi-lo)*w[0], lo + (hi-lo)*w[1]},
		Transfer: volumeLooks[s.look].transfer,
		// Opacity is counted over four local units, so the faint shell
		// stays faint through its whole thickness.
		OpacityLength: 4,
	}
	if s.cut != volumeWhole {
		// A plane square to the view, walked through the volume by its
		// offset; or the plane it last was, locked in the volume, which the
		// camera can then look at from the side.
		plane := nt3d.ClipPlane{Facing: true, Offset: s.offset}
		if s.cut != volumeCutFacing {
			plane = s.locked
		}
		section := nt3d.VolumeSection{Plane: plane, Outline: nt3d.VolumeOutline{Color: color.RGBA{0, 224, 255, 255}}}
		if s.cut == volumeCutSlab {
			section.Thickness, section.Slab = 12, nt3d.VolumeSlabMax
		}
		style.Clip, style.Sections = []nt3d.ClipPlane{plane}, []nt3d.VolumeSection{section}
	}
	style.Box = nt3d.VolumeOutline{Color: color.RGBA{255, 255, 255, 50}, Width: 1}
	if s.lit && !s.draft {
		style.Lighting = nt3d.VolumeLighting{Ambient: .3, Diffuse: .7, Specular: .25}
	}
	if s.draft {
		spacing := v.Spacing()
		style.Step = 1.5 * min(spacing.X, spacing.Y, spacing.Z)
	}
	switch s.labels {
	case volumeLabelsFilled:
		style.Labels = []nt3d.VolumeLabel{{}, {Color: color.RGBA{255, 110, 40, 110}}, {Color: color.RGBA{70, 220, 255, 110}}}
	case volumeLabelsOutlined:
		style.Labels = []nt3d.VolumeLabel{{}, {Color: color.RGBA{255, 110, 40, 255}, Outline: true}, {Color: color.RGBA{70, 220, 255, 255}, Outline: true}}
	case volumeLabelsSolid:
		style.Labels = []nt3d.VolumeLabel{{}, {Color: color.RGBA{255, 110, 40, 160}, Solid: .5}, {Color: color.RGBA{70, 220, 255, 160}, Solid: .12}}
	}
	if s.marked {
		cross := nt3d.CrosshairLines(s.picked.Local, 9, color.RGBA{255, 230, 0, 255})
		style.Lines = nt3d.VolumeLines(cross, 2, true)
	}
	return style
}

const (
	volumeWhole = iota
	volumeCutFacing
	volumeCutLocked
	volumeCutSlab
	volumeCuts
)

const (
	volumeLabelsOff = iota
	volumeLabelsFilled
	volumeLabelsOutlined
	volumeLabelsSolid
	volumeLabelModes
)

// segment is a field's synthetic segmentation: label 1 on its brightest
// samples, the upper third of its range, and label 2 on the middle third.
func segment(v *nt3d.Volume) (*nt3d.VolumeLabels, error) {
	size := v.Size()
	lo, hi := v.Range()
	labels := make([]uint8, size[0]*size[1]*size[2])
	at := 0
	for k := range size[2] {
		for j := range size[1] {
			for i := range size[0] {
				switch s, _ := v.At(i, j, k); {
				case s > lo+(hi-lo)*2/3:
					labels[at] = 1
				case s > lo+(hi-lo)/3:
					labels[at] = 2
				}
				at++
			}
		}
	}
	return nt3d.NewVolumeLabels(size, labels)
}

// showVolume sets the node's geometry from the demo's state. Only the first
// showing of a field makes, and uploads, its samples: every other change is
// to the style, which is a few numbers.
func (d *demo) showVolume() error {
	s := d.volume
	if s.volumes[s.field] == nil {
		v, err := volumeFields[s.field].build()
		if err != nil {
			return err
		}
		s.volumes[s.field] = v
	}
	v := s.volumes[s.field]
	if s.bricks {
		if s.sourced[s.field] == nil {
			b, err := bricksOf(v)
			if err != nil {
				return err
			}
			s.sourced[s.field] = b
		}
		v = s.sourced[s.field]
	}
	size := v.Size()
	s.bytes, s.samples = v.Bytes(), size[0]*size[1]*size[2]
	g := nt3d.Geometry{Volume: v, VolumeStyle: d.volumeStyle(v)}
	if s.labels != volumeLabelsOff {
		// The segmentation is made of the held samples, the first time it
		// is shown, and laid over the field however it is supplied.
		if s.segments[s.field] == nil {
			l, err := segment(s.volumes[s.field])
			if err != nil {
				return err
			}
			s.segments[s.field] = l
		}
		g.VolumeLabels = s.segments[s.field]
	}
	if err := d.scene.SetNodeGeometry(s.node, g); err != nil {
		return err
	}
	return d.placeVolume()
}

// placeVolume turns the volume about its center and scales it to the scene:
// the node's transform, which the samples know nothing of.
func (d *demo) placeVolume() error {
	return d.scene.SetTransform(d.volume.node, nt3dmath.RotationZ(d.volume.turn).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: volumeScale, Y: volumeScale, Z: volumeScale})))
}

func (d *demo) stepVolume() error {
	s := d.volume
	s.turn = math.Mod(s.turn+(d.animationTime-s.lastTime)*.35, 2*math.Pi)
	s.lastTime = d.animationTime
	return d.placeVolume()
}

func (d *demo) cycleVolumeMode() error {
	d.volume.mode = (d.volume.mode + 1) % 2
	return d.showVolume()
}

func (d *demo) cycleVolumeLook() error {
	d.volume.look = (d.volume.look + 1) % len(volumeLooks)
	return d.showVolume()
}

func (d *demo) cycleVolumeWindow(step int) error {
	d.volume.window = (d.volume.window + step + len(volumeWindows)) % len(volumeWindows)
	return d.showVolume()
}

func (d *demo) cycleVolumeField() error {
	d.volume.field = (d.volume.field + 1) % len(volumeFields)
	return d.showVolume()
}

// toggleVolumeBricks shows the field from a source that supplies it a brick
// at a time, or whole again. The picture is the same: only where the
// samples come from, and how a GPU holds them, is not.
func (d *demo) toggleVolumeBricks() error {
	d.volume.bricks = !d.volume.bricks
	return d.showVolume()
}

// heldField is a VolumeSource that reads boxes out of a volume that holds
// its samples: a stand-in for a file read a piece at a time, or a
// simulation evaluated where it is looked at.
type heldField struct{ v *nt3d.Volume }

func (h heldField) ReadVolume(ctx context.Context, start, size [3]int, dst nt3d.VolumeSamples) error {
	at := 0
	for k := range size[2] {
		if err := ctx.Err(); err != nil {
			return err
		}
		for j := range size[1] {
			for i := range size[0] {
				s, _ := h.v.At(start[0]+i, start[1]+j, start[2]+k)
				switch {
				case dst.Uint8 != nil:
					dst.Uint8[at] = uint8(s)
				case dst.Int16 != nil:
					dst.Int16[at] = int16(s)
				case dst.Uint16 != nil:
					dst.Uint16[at] = uint16(s)
				default:
					dst.Float32[at] = s
				}
				at++
			}
		}
	}
	return nil
}

// bricksOf is a volume of the same field as v, its samples supplied by a
// source rather than held.
func bricksOf(v *nt3d.Volume) (*nt3d.Volume, error) {
	lo, hi := v.Range()
	return nt3d.NewVolume(nt3d.VolumeGrid{
		Size: v.Size(), Source: heldField{v}, Format: v.Format(), Range: [2]float32{lo, hi},
		Origin: v.GridToLocal().Point(nt3dmath.Vec3{}), Spacing: v.Spacing(),
	})
}

// cycleVolumeCut steps through the ways the volume is cut. Locking takes
// the plane that faces the camera now and fixes it in the volume.
func (d *demo) cycleVolumeCut() error {
	s := d.volume
	s.cut = (s.cut + 1) % volumeCuts
	if s.cut == volumeCutLocked {
		v := s.volumes[s.field]
		frame, err := d.scene.Frame(d.view.Camera(), 64, 64)
		if err != nil {
			return err
		}
		toward, ok := frame.VolumeView(s.node)
		if !ok {
			toward = nt3dmath.Vec3{X: 1}
		}
		s.locked = nt3d.ClipPlane{Facing: true, Offset: s.offset}.Resolve(v.Bounds(), toward)
	}
	return d.showVolume()
}

// moveVolumeCut walks the cutting plane through the volume, four local
// units a step, whichever way it is held.
func (d *demo) moveVolumeCut(step float32) error {
	s := d.volume
	if s.cut == volumeWhole {
		return nil
	}
	if s.cut == volumeCutFacing {
		s.offset += 4 * step
	} else {
		n := s.locked.Normal
		s.locked.Offset += 4 * step * float32(math.Sqrt(float64(n.Dot(n))))
	}
	return d.showVolume()
}

func (d *demo) toggleVolumeLight() error {
	d.volume.lit = !d.volume.lit
	return d.showVolume()
}

func (d *demo) toggleVolumeDraft() error {
	d.volume.draft = !d.volume.draft
	return d.showVolume()
}

func (d *demo) cycleVolumeLabels() error {
	d.volume.labels = (d.volume.labels + 1) % volumeLabelModes
	return d.showVolume()
}

// pickVolume picks the volume through the middle of the view: the first
// place that looks solid when it is composited, and its largest sample when
// it is projected. A crosshair marks the place; picking again where there
// is nothing takes it away.
func (d *demo) pickVolume() error {
	s := d.volume
	const size = 256
	frame, err := d.scene.Frame(d.view.Camera(), size, size)
	if err != nil {
		return err
	}
	find := nt3d.VolumePick{Find: nt3d.VolumeFindOpacity, Threshold: .3, Node: s.node}
	if s.mode == nt3d.VolumeMIP {
		find.Find = nt3d.VolumeFindMaximum
	}
	s.picked, s.marked = frame.PickVolume(size/2, size/2, find)
	return d.showVolume()
}

func (d *demo) toggleVolumeCut() error { return d.cycleVolumeCut() }

func (d *demo) volumeView(content string) string {
	s := d.volume
	f := volumeFields[s.field]
	mode := "maximum intensity"
	if s.mode == nt3d.VolumeComposite {
		mode = "composite"
	}
	cut := [volumeCuts]string{"whole", "cut facing", "cut locked", "slab"}[s.cut]
	if s.bricks {
		cut += " · in bricks"
		// What the GPU holds of them, when it is the GPU that draws.
		if holder, ok := d.view.Renderer().(nt3d.VolumeHolder); ok && s.sourced[s.field] != nil {
			if r, ok := holder.VolumeResidency(s.sourced[s.field]); ok && !r.Whole {
				cut += fmt.Sprintf(" (%d of %d held, %d wanted, %d coarse, %.1f MB)", r.Held, r.Bricks, r.Wanted, r.Coarse, float64(r.Bytes)/(1<<20))
			}
		}
	}
	if s.lit {
		cut += " · lit"
	}
	if s.draft {
		cut += " · draft"
	}
	if s.labels != volumeLabelsOff {
		cut += " · labels " + [volumeLabelModes]string{"", "filled", "outlined", "solid"}[s.labels]
	}
	if s.marked {
		cut += fmt.Sprintf(" · picked %v = %.0f, label %d", s.picked.Index, s.picked.Value, s.picked.Label)
	}
	turning := "still"
	if d.animate {
		turning = "turning"
	}
	w := volumeWindows[s.window]
	return fmt.Sprintf("nt3d volume · m mode · t transfer · [ ] range · x cut · , . move it · l light · s labels · p pick · n draft · f field · b bricks · a turn · c fit · 1/2/3 backend · q quit\n%s\n%s · %s %d×%d×%d at %g×%g×%g, %.1f MB · %s · %s · range %.0f–%.0f%% · %s · %s · %s",
		content, d.rendering(), f.name, f.size[0], f.size[1], f.size[2], f.spacing.X, f.spacing.Y, f.spacing.Z, float64(s.bytes)/(1<<20),
		mode, volumeLooks[s.look].name, w[0]*100, w[1]*100, cut, turning, d.status)
}
