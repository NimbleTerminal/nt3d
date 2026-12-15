// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// casterEdge is one line segment of an outline, on the screen: its ends in
// the frame's pixels with their depths, half its width, its color in the
// light the frame works in, and which outline it is part of. The segments
// of one outline are laid as one, so that it is no denser where two meet.
type casterEdge struct {
	a, b    [3]float32
	half    float32
	color   [4]float32
	group   int
	through bool
}

// outlineBias is how much nearer than itself an outline is taken to be, so
// that one on a surface shows.
const outlineBias = 1e-5

// outline prepares the style's outlines for the frame: the box's edges, and
// where each section's plane, and its slab's far face, cut the box.
func (c *volumeCaster) outline(f *Frame, d *Draw, style *VolumeStyle, toward nt3dmath.Vec3) {
	v := c.vol
	clip := f.Matrix.Mul(d.world())
	group := 0
	add := func(o VolumeOutline, p, q nt3dmath.Vec3) {
		if c.edgeCount == len(c.edges) {
			return
		}
		a, b, ok := clipEdge(clip, p, q)
		if !ok {
			return
		}
		e := &c.edges[c.edgeCount]
		for k, at := range [2][4]float32{a, b} {
			end := [3]float32{(at[0]/at[3] + 1) * c.frame[0] * .5, (1 - at[1]/at[3]) * c.frame[1] * .5, at[2] / at[3]}
			if !validFloat(end[:]...) {
				return
			}
			if k == 0 {
				e.a = end
			} else {
				e.b = end
			}
		}
		width := o.Width
		if width == 0 {
			width = 1.5
		}
		e.half, e.group, e.through = width/2, group, o.Through
		e.color = [4]float32{c.working(float32(o.Color.R) / 255), c.working(float32(o.Color.G) / 255), c.working(float32(o.Color.B) / 255), float32(o.Color.A) / 255}
		c.edgeCount++
	}
	if style.Box.Color.A != 0 {
		for i := range 8 {
			for axis := range 3 {
				if j := i | 1<<axis; j != i {
					add(style.Box, v.gridToLocal.Point(v.corner(i)), v.gridToLocal.Point(v.corner(j)))
				}
			}
		}
		group++
	}
	// The style's lines: those that follow one another alike are laid as
	// one, so that a polyline is no denser at its joints.
	for i, l := range style.Lines {
		if l.Color.A == 0 {
			continue
		}
		o := VolumeOutline{Color: l.Color, Width: l.Width, Through: l.Through}
		if i > 0 {
			if p := style.Lines[i-1]; p.Color != l.Color || p.Width != l.Width || p.Through != l.Through {
				group++
			}
		}
		add(o, l.A, l.B)
	}
	group++
	var corners [6]nt3dmath.Vec3
	for i := range style.Sections {
		sec := &style.Sections[i]
		if sec.Outline.Color.A == 0 {
			continue
		}
		plane := sec.Plane.Resolve(v.bounds, toward)
		length := float32(math.Sqrt(float64(plane.Normal.Dot(plane.Normal))))
		for _, offset := range []float32{plane.Offset, plane.Offset + sec.Thickness*length} {
			polygon := nt3dmath.BoxSection(v.corner(0), v.corner(7), v.gridToLocal, plane.Normal, offset, corners[:0])
			for k, p := range polygon {
				add(sec.Outline, p, polygon[(k+1)%len(polygon)])
			}
			group++
			if sec.Thickness == 0 {
				break
			}
		}
	}
}

// clipEdge takes a segment to clip space and keeps the part of it in front
// of the camera, between the near and far planes.
func clipEdge(m nt3dmath.Mat4, p, q nt3dmath.Vec3) (a, b [4]float32, ok bool) {
	a[0], a[1], a[2], a[3] = m.Transform(p)
	b[0], b[1], b[2], b[3] = m.Transform(q)
	if !validFloat(a[:]...) || !validFloat(b[:]...) {
		return a, b, false
	}
	for plane := range 3 {
		distance := func(v [4]float32) float32 {
			switch plane {
			case 0:
				return v[2]
			case 1:
				return v[3] - v[2]
			}
			return v[3] - 1e-5
		}
		da, db := distance(a), distance(b)
		if da < 0 && db < 0 {
			return a, b, false
		}
		if (da < 0) != (db < 0) {
			t := da / (da - db)
			var at [4]float32
			for i := range at {
				at[i] = a[i] + (b[i]-a[i])*t
			}
			if da < 0 {
				a = at
			} else {
				b = at
			}
		}
	}
	return a, b, a[3] > 0 && b[3] > 0
}

// lines lays the outlines over what the field added to a pixel: each
// outline by how much of the pixel its nearest segment covers, less where
// an opaque surface is in front of it.
func (c *volumeCaster) lines(out [4]float32, px, py, depth float32) [4]float32 {
	x, y := px*c.frameScale[0], py*c.frameScale[1]
	cover := float32(0)
	lay := func(e *casterEdge) {
		if cover > 0 {
			a := e.color[3] * cover
			for k := range 3 {
				out[k] = e.color[k]*a + out[k]*(1-a)
			}
			out[3] = a + out[3]*(1-a)
		}
	}
	for i := range c.edgeCount {
		e := &c.edges[i]
		if i > 0 && c.edges[i-1].group != e.group {
			lay(&c.edges[i-1])
			cover = 0
		}
		dx, dy := e.b[0]-e.a[0], e.b[1]-e.a[1]
		u := float32(0)
		if l := dx*dx + dy*dy; l > 0 {
			u = min(max(((x-e.a[0])*dx+(y-e.a[1])*dy)/l, 0), 1)
		}
		ex, ey := x-(e.a[0]+u*dx), y-(e.a[1]+u*dy)
		k := min(max(e.half+.5-float32(math.Sqrt(float64(ex*ex+ey*ey))), 0), 1)
		if k > 0 && !e.through && e.a[2]+u*(e.b[2]-e.a[2])-outlineBias > depth {
			k = 0
		}
		cover = max(cover, k)
	}
	lay(&c.edges[c.edgeCount-1])
	return out
}
