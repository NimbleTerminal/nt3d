// Copyright (c) 2026 Neomantra Corp.

package nt3d

// overhang is how far, in render pixels, a geometry's screen-sized marks
// (points, line widths, arrow heads) may reach past its bounds, plus one.
func overhang(g *Geometry, st *geometryState) float32 {
	r := g.Outline.Width
	if g.Outline.Units == WorldUnits && g.Outline.Width > 0 {
		r = 32 // As far as a world-unit outline reaches on screen.
	}
	if st.lineCount(g) > 0 {
		r = max(r, lineWidth(g.LineWidth))
	}
	if g.GPUPoints != nil {
		if g.PointStyle.Units == WorldUnits {
			r = max(r, MaxPointPixels)
		} else {
			r = max(r, 32)
		}
	} else if g.PointStyle.Units == WorldUnits && st.pointCount(g) > 0 {
		r = max(r, MaxPointPixels) // As far as a world radius reaches on screen.
	} else if st.cpuReleased() && len(g.Points) == 0 {
		r = max(r, st.maxPointRadius)
	} else if st.stored != nil && certifies(g.Points, st.stored.points, g.PointStyle, st.stored.style) {
		r = max(r, st.maxPointRadius)
	} else if st.pointUpdate != nil && certifies(g.Points, st.pointUpdate.points, g.PointStyle, st.pointUpdate.style) {
		r = max(r, st.maxPointRadius)
	} else {
		for _, p := range g.Points {
			r = max(r, p.Radius)
		}
	}
	if st.cpuReleased() && len(g.Arrows) == 0 {
		r = max(r, st.cpu.maxArrowPad)
	} else {
		for _, a := range g.Arrows {
			r = max(r, lineWidth(a.Width), a.HeadSize)
		}
	}
	return r + 1
}

// drawn reports, for each of a frame's geometries, whether renderers draw it:
// whether its instance is visible and, when the frame culls, whether its
// bounds reach into the view. Pixel sizes are scaled by scale, as a
// supersampled software frame's are.
func (f Frame) drawn(scale float32) []bool {
	return f.drawnInto(nil, scale)
}

func (f Frame) drawnInto(dst []bool, scale float32) []bool {
	var out []bool
	if cap(dst) >= len(f.Draws) {
		out = dst[:len(f.Draws)]
	} else {
		out = make([]bool, len(f.Draws))
	}
	invW, invH := 2*scale/float32(f.Width), 2*scale/float32(f.Height)
	for i := range f.Draws {
		inst := &f.Draws[i]
		if inst.Hidden {
			out[i] = false
			continue
		}
		out[i] = true
		g := &inst.Geometry
		if f.Cull && g.Bounds.IsValid() {
			pad := overhang(g, &inst.state)
			clip := f.Matrix.Mul(inst.world())
			out[i] = !clip.Outside(g.Bounds.Min, g.Bounds.Max, pad*invW, pad*invH)
		}
	}
	return out
}
