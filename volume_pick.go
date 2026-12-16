// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// VolumeRay is the ray through a pixel of a frame, in a volume's local
// coordinates, and the stretch of it that lies in the volume as the frame
// draws it: inside the field's box, the style's clip planes and the
// node's, and beyond the camera's near plane.
type VolumeRay struct {
	// Origin and Direction are the ray: a point of it is Origin +
	// t·Direction, and Direction is one local unit long, so t is a distance
	// in the volume's own measure.
	Origin, Direction nt3dmath.Vec3
	// Enter and Exit are where the ray goes into the volume and comes out.
	Enter, Exit float32
}

// At is the point of the ray at a distance along it.
func (r VolumeRay) At(t float32) nt3dmath.Vec3 { return r.Origin.Add(r.Direction.Scale(t)) }

// VolumeFind is what a volume pick looks for along a ray.
type VolumeFind uint8

const (
	// VolumeFindEntry is where the ray enters the volume as it is drawn.
	VolumeFindEntry VolumeFind = iota
	// VolumeFindExit is where it leaves.
	VolumeFindExit
	// VolumeFindOpacity is the first place where the samples in front have
	// together hidden at least VolumePick.Threshold of what is behind them,
	// by the style's Range, Transfer, OpacityLength and Step, accumulated
	// as VolumeComposite does whatever the style's Mode: the surface of
	// what the eye sees as solid.
	VolumeFindOpacity
	// VolumeFindMaximum is the largest sample the ray meets, the one a
	// maximum intensity projection shows.
	VolumeFindMaximum
	// VolumeFindMinimum is the smallest.
	VolumeFindMinimum
	// VolumeFindSection is where the ray meets the plane of the style's
	// section VolumePick.Section.
	VolumeFindSection
	// VolumeFindLabel is the first place on the ray that has a label in the
	// geometry's VolumeLabels: VolumePick.Label, or any label the style
	// does not hide when that is 0.
	VolumeFindLabel
)

// VolumePick says what Frame.PickVolume looks for.
type VolumePick struct {
	Find VolumeFind
	// Threshold is the opacity VolumeFindOpacity looks for, up to 1. Zero
	// means a half.
	Threshold float32
	// Section is which of VolumeStyle.Sections VolumeFindSection looks for,
	// Hollow ones included.
	Section int
	// Label is the label VolumeFindLabel looks for, or 0 for any.
	Label uint8
	// Node, when not zero, is the only node whose volume is picked.
	Node NodeID
	// Depth, when not zero, stops the ray at a depth of the frame, as
	// Hit.Depth gives one: what an opaque surface hides is not picked.
	Depth float32
}

// VolumeHit is a place in a volume that a pick found.
type VolumeHit struct {
	// Node, Name and Data are the scene node that shows the volume.
	Node NodeID
	Name string
	Data any
	// Volume is the volume.
	Volume *Volume
	// Position is the place in the frame's space, Local in the volume's
	// local coordinates, and Grid in its grid's, which count samples.
	Position, Local, Grid nt3dmath.Vec3
	// Index is the sample nearest the place, and Value that sample as it is
	// stored.
	Index [3]int
	Value float32
	// Sample is the field at the place itself, mixed from the samples
	// around it as the renderers mix it.
	Sample float32
	// Distance is how far along the ray the place is, in local units from
	// the ray's origin, and Depth its depth in the frame, to compare with
	// Hit.Depth.
	Distance, Depth float32
	// Opacity is how much of what is behind the place the samples in front
	// of it hide, as VolumeFindOpacity accumulates it.
	Opacity float32
	// Label is the label of the sample at Index, in the geometry's
	// VolumeLabels: 0 when it has none there, or no labels at all.
	Label uint8
}

// volumeDraws calls visit with a caster for each volume the frame draws,
// of node if it is not zero, until visit returns false.
func (f *Frame) volumeDraws(node NodeID, visit func(d *Draw, c *volumeCaster) bool) {
	for i := range f.Draws {
		d := &f.Draws[i]
		if !d.volume() || d.Hidden || node != 0 && d.Node != node {
			continue
		}
		if c, ok := newVolumeCaster(f, d, f.Width, f.Height); ok && !visit(d, &c) {
			return
		}
	}
}

// VolumeRay is the ray through the point (x, y) of the frame, in pixels
// from its top left corner, as it passes through the volume of a node, and
// whether it passes through it at all. A pixel's center is half a pixel in
// from its corner.
func (f Frame) VolumeRay(node NodeID, x, y float32) (ray VolumeRay, ok bool) {
	f.volumeDraws(node, func(d *Draw, c *volumeCaster) bool {
		var s volumeSpan
		if s, ok = c.span(x, y, noDepth); ok {
			ray = VolumeRay{Origin: s.ol, Direction: s.dl.Scale(1 / s.length), Enter: s.t0 * s.length, Exit: s.t1 * s.length}
		}
		return false
	})
	return ray, ok
}

// PickVolume looks along the ray through the point (x, y) of the frame,
// in pixels from its top left corner, for what pick asks of the volumes
// the frame draws, and returns the nearest it finds. The ray is cut as the
// picture is, by the camera, the node's transform, the grid's spacing, the
// clip planes and the field's box, and the samples are read on the CPU,
// as Volume.Sample reads them, whatever a GPU holds: a volume with a
// VolumeSource reads the bricks the ray passes through, and waits for them.
func (f Frame) PickVolume(x, y float32, pick VolumePick) (hit VolumeHit, ok bool) {
	depth := float32(noDepth)
	if pick.Depth > 0 {
		depth = pick.Depth
	}
	f.volumeDraws(pick.Node, func(d *Draw, c *volumeCaster) bool {
		s, found := c.span(x, y, depth)
		if !found {
			return true
		}
		labels := d.Geometry.VolumeLabels
		if labels != nil && labels.size != c.vol.size {
			labels = nil
		}
		t, opacity, found := c.find(&s, pick, labels, d.Geometry.VolumeStyle.Labels)
		if !found {
			return true
		}
		world := s.origin.Add(s.dir.Scale(t))
		_, _, z, w := f.Matrix.Transform(world)
		if !(w > 0) || ok && z/w >= hit.Depth {
			return true
		}
		grid := s.og.Add(s.dg.Scale(t))
		v := c.vol
		var m brickMemo
		sample, _ := c.sample(&m, grid)
		hit = VolumeHit{
			Node: d.Node, Name: d.Name, Data: d.Data, Volume: v,
			Position: world, Local: s.ol.Add(s.dl.Scale(t)), Grid: grid,
			Sample: sample, Distance: t * s.length, Depth: z / w, Opacity: opacity,
		}
		for k, g := range [3]float32{grid.X, grid.Y, grid.Z} {
			hit.Index[k] = int(min(max(float32(math.Floor(float64(g+.5))), 0), float32(v.size[k]-1)))
		}
		hit.Value, _ = v.At(hit.Index[0], hit.Index[1], hit.Index[2])
		hit.Label = labels.At(hit.Index[0], hit.Index[1], hit.Index[2])
		ok = true
		return true
	})
	return hit, ok
}

// find is where along a span, as a t of its ray, a pick's quarry lies, and
// the opacity accumulated in front of it.
func (c *volumeCaster) find(s *volumeSpan, pick VolumePick, labels *VolumeLabels, styles []VolumeLabel) (t, opacity float32, ok bool) {
	switch pick.Find {
	case VolumeFindLabel:
		if labels == nil {
			return 0, 0, false
		}
		// Each step's nearest sample, as the marcher reads labels.
		count, stride, _, rest := c.steps(s)
		for i := range int(count) + 1 {
			at := (float32(i) + .5) * stride
			if i == int(count) {
				if at = count*stride + rest/2; !(rest > 1e-4*c.step) {
					break
				}
			}
			here := s.t0 + at/s.length
			p := s.og.Add(s.dg.Scale(here))
			label := labels.At(int(min(max(p.X+.5, 0), float32(labels.size[0]-1))), int(min(max(p.Y+.5, 0), float32(labels.size[1]-1))), int(min(max(p.Z+.5, 0), float32(labels.size[2]-1))))
			if label == 0 || pick.Label != 0 && label != pick.Label || pick.Label == 0 && int(label) < len(styles) && styles[label].Hidden {
				continue
			}
			_, opacity, _ = c.walk(s, VolumeFindOpacity, 2, here)
			return here, opacity, true
		}
		return 0, 0, false
	case VolumeFindEntry:
		return s.t0, 0, true
	case VolumeFindSection:
		if pick.Section < 0 || pick.Section >= len(c.style.Sections) {
			return 0, 0, false
		}
		// As the marcher meets it: on the plane, within the span. The
		// caster's own sections are numbered otherwise: they leave out the
		// Hollow ones, and SectionOpacity's comes first.
		plane := c.style.Sections[pick.Section].Plane.Resolve(c.vol.bounds, c.toward)
		n := plane.Normal
		b := n.Dot(s.dl)
		if b == 0 {
			return 0, 0, false
		}
		t = -(n.Dot(s.ol) - plane.Offset) / b
		if !(t >= s.t0 && t <= s.t1) {
			return 0, 0, false
		}
		// What the volume in front of the plane hides of it.
		_, opacity, _ = c.walk(s, VolumeFindOpacity, 2, t)
		return t, opacity, true
	case VolumeFindExit:
		_, opacity, _ = c.walk(s, VolumeFindOpacity, 2, s.t1)
		return s.t1, opacity, true
	}
	threshold := pick.Threshold
	if threshold == 0 {
		threshold = .5
	}
	return c.walk(s, pick.Find, threshold, s.t1)
}

// walk steps along a span as the marcher does, as far as the t until, and
// finds the first place the accumulated opacity reaches a threshold, or
// the largest or smallest sample; it returns the opacity accumulated by
// where it stopped.
func (c *volumeCaster) walk(s *volumeSpan, find VolumeFind, threshold, until float32) (t, opacity float32, ok bool) {
	count, stride, weight, rest := c.steps(s)
	n := int(count)
	last := n
	if rest > 1e-4*c.step {
		last++
	}
	var m brickMemo
	through := float32(1)
	best := float32(0)
	for i := range last {
		at, w := (float32(i)+.5)*stride, weight
		if i == n {
			at, w = float32(n)*stride+rest/2, rest/c.step
		}
		here := s.t0 + at/s.length
		if here > until {
			break
		}
		value, present := c.sample(&m, s.og.Add(s.dg.Scale(here)))
		if !present {
			continue
		}
		switch find {
		case VolumeFindMaximum, VolumeFindMinimum:
			if !ok || find == VolumeFindMaximum && value > best || find == VolumeFindMinimum && value < best {
				t, best, ok, opacity = here, value, true, 1-through
			}
		}
		k, frac := c.mapped(value)
		// The opacity of this step: as the marcher's table has it for a
		// whole one when compositing, and worked out for any other.
		a := c.opacity[k] + (c.opacity[k+1]-c.opacity[k])*frac
		a = stepOpacity(a, w*c.stepLengths)
		if find == VolumeFindOpacity && 1-through*(1-a) >= threshold {
			return here, 1 - through*(1-a), true
		}
		through *= 1 - a
	}
	if find == VolumeFindOpacity {
		return 0, 1 - through, false
	}
	return t, opacity, ok
}
