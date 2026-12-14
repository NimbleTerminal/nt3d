// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	"nimbleterminal.dev/nt3d/math"
)

// lodIndexMask selects a point's index from a packed selection entry; the
// scale byte f8 sits above it.
const lodIndexMask = 1<<24 - 1

// Every point index fits below the scale byte: this fails to compile if
// MaxPointIndex, which PointLimit never exceeds, outgrows the mask.
const _ = uint(lodIndexMask + 1 - MaxPointIndex)

// lodRange is a run of one cluster's points a slot draws: count entries of
// Clusters.Order from first, written to the slot's selection from outBase. f8 is the fraction of the cluster drawn in 1/255ths
// (1..255); a thinned cluster's splats grow by 1/sqrt of it to keep its
// coverage.
type lodRange struct {
	first, count, outBase uint32
	f8                    uint8
}

// lodSlot is one blend slot's selection.
type lodSlot struct {
	ranges   []lodRange // nil when the slot draws every point (no Clusters, or an unlimited budget)
	selected int        // points this slot draws
}

// lodPlan is a frame's splat selection: what both renderers draw of each
// blend slot. It is stateless, a function of the frame alone.
type lodPlan struct {
	slots           []lodSlot // parallel to blendPlan.slots
	drawn, resident int       // splats drawn; splats held by the slots
}

// planLOD shares the frame's splat budget among the clusters of plan's
// slots. Points without clusters count against the budget first. Each
// visible cluster then wants as many splats as cover half a pixel for each
// pixel of its footprint, at most all of them; if the wants exceed what is left, each is
// scaled down alike, but a visible cluster keeps one. It sets plan.points to
// the splats drawn, which the sort uses in place of the slots' point counts,
// and settles whether the plan's Gaussian clouds share a slot: they do while
// the splats selected of them fit the buffer the GPU resolves them into.
func (f Frame) planLOD(plan *blendPlan) lodPlan {
	budget := f.SplatBudget
	if budget == 0 {
		budget = DefaultSplatBudget
	}
	lod := lodPlan{slots: make([]lodSlot, len(plan.slots))}
	wants := make([][]uint32, len(plan.slots)) // Per clustered slot, per cluster; 0 for culled.
	fixed, wanted := 0, 0
	for k, gi := range plan.slots {
		d := &f.Draws[gi]
		g := &d.Geometry
		np := d.pointCount()
		lod.resident += np
		if g.Clusters == nil || budget < 0 {
			lod.slots[k].selected = np
			fixed += np
			continue
		}
		m := f.Matrix.Mul(f.Draws[gi].world())
		pad := overhang(g, &f.Draws[gi].state)
		clusters := g.Clusters.Clusters
		want := make([]uint32, len(clusters))
		for i, c := range clusters {
			if c.Count == 0 || f.Cull && m.Outside(c.Bounds.Min, c.Bounds.Max, 2*pad/float32(f.Width), 2*pad/float32(f.Height)) {
				continue
			}
			want[i] = lodWant(c.Count, lodProjectedRadius(c.Center, c.Radius, m, f.Width, f.Height, f.Perspective))
			wanted += int(want[i])
		}
		wants[k] = want
	}
	remaining := max(budget-fixed, 0)
	for k, gi := range plan.slots {
		if wants[k] == nil {
			continue
		}
		slot := &lod.slots[k]
		slot.ranges = []lodRange{}
		var out uint32
		for i, c := range f.Draws[gi].Geometry.Clusters.Clusters {
			n := wants[k][i]
			if n == 0 {
				continue
			}
			if wanted > remaining {
				n = min(n, max(1, uint32(math.Ceil(float64(n)*float64(remaining)/float64(wanted)))))
			}
			f8 := uint8(min(255, max(1, math.Round(255*float64(n)/float64(c.Count)))))
			slot.ranges = append(slot.ranges, lodRange{c.First, n, out, f8})
			out += n
		}
		slot.selected = int(out)
	}
	shared := 0
	for k, s := range lod.slots {
		lod.drawn += s.selected
		if plan.sharing(k) {
			shared += s.selected
		}
	}
	plan.points = lod.drawn
	// The GPU resolves the shared slot's splats into one buffer. Past what a
	// binding holds, the clouds go back to a slot each, in both renderers.
	if shared > BindingLimit()/resolvedSplatBytes {
		plan.unshare()
	}
	return lod
}

// planLODScaled is planLOD for f drawn at scale times its frame's size, as
// a supersampled frame is: the selection is the frame's own, as the GPU and
// SplatSelection plan it.
func (f Frame) planLODScaled(plan *blendPlan, scale int) lodPlan {
	f.Width, f.Height = max(1, f.Width/scale), max(1, f.Height/scale)
	return f.planLOD(plan)
}

// lodWant is how many of a cluster's count splats cover a sphere r pixels
// across at half a splat per pixel of its footprint. A sphere the eye is inside, or one whose
// size is not finite, wants them all; a visible cluster wants one at least.
func lodWant(count uint32, r float32) uint32 {
	if r != r || math.IsInf(float64(r), 0) {
		return count
	}
	want := math.Ceil(.5 * math.Pi * float64(r) * float64(r))
	return uint32(min(float64(count), max(1, want)))
}

// SplatSelection reports how many splats Frame selects for drawing and how
// many its Gaussian clouds hold, under the frame's SplatBudget: exactly what
// the renderers select, as the selection depends on the frame alone. drawn
// counts every selected splat, including those the renderers then cull
// behind the eye or past the clip planes. A frame that fails to plan
// reports zeros.
func (f Frame) SplatSelection() (drawn, resident int) {
	return f.SplatSelectionInto(nil)
}

// SplatSelectionInto is Frame.SplatSelection reusing scratch's buffers so
// steady-state callers allocate zero bytes per frame.
func (f Frame) SplatSelectionInto(scratch *StatsScratch) (drawn, resident int) {
	if f.Width < 1 || f.Height < 1 || !validFloat(f.Matrix[:]...) || validateDrawOrder(f.DrawOrder, len(f.Draws)) != nil {
		return 0, 0
	}
	var local StatsScratch
	if scratch == nil {
		scratch = &local
	}
	scratch.drawn = f.drawnInto(scratch.drawn[:0], 1)
	d, r, ok := f.splatCountsWithDrawn(scratch.drawn, scratch)
	if !ok {
		return 0, 0
	}
	return d, r
}

func (f Frame) splatCountsWithDrawn(drawn []bool, scratch *StatsScratch) (drawnSplats, residentSplats int, ok bool) {
	budget := f.SplatBudget
	if budget == 0 {
		budget = DefaultSplatBudget
	}
	scratch.clusterWants = scratch.clusterWants[:0]
	slots := 0
	fixed, wanted := 0, 0
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if !drawn[gi] {
			continue
		}
		d := &f.Draws[gi]
		g := &d.Geometry
		if !(d.blendedPoints() && g.PointStyle.Blend == AlphaBlend) {
			continue
		}
		slots++
		if slots > maxBlendSlots {
			return 0, 0, false
		}
		np := d.pointCount()
		residentSplats += np
		if g.Clusters == nil || budget < 0 {
			fixed += np
			continue
		}
		m := f.Matrix.Mul(d.world())
		pad := overhang(g, &d.state)
		for _, c := range g.Clusters.Clusters {
			if c.Count == 0 || f.Cull && m.Outside(c.Bounds.Min, c.Bounds.Max, 2*pad/float32(f.Width), 2*pad/float32(f.Height)) {
				continue
			}
			w := lodWant(c.Count, lodProjectedRadius(c.Center, c.Radius, m, f.Width, f.Height, f.Perspective))
			if w > 0 {
				scratch.clusterWants = append(scratch.clusterWants, w)
				wanted += int(w)
			}
		}
	}
	if wanted == 0 {
		return fixed, residentSplats, true
	}
	remaining := max(budget-fixed, 0)
	if wanted <= remaining {
		return fixed + wanted, residentSplats, true
	}
	scaled := 0
	for _, w := range scratch.clusterWants {
		n := min(w, max(1, uint32(math.Ceil(float64(w)*float64(remaining)/float64(wanted)))))
		scaled += int(n)
	}
	return fixed + scaled, residentSplats, true
}

// lodProjectedRadius is the on-screen radius, in pixels, of a sphere of the
// given radius about center, under the matrix m (the frame's matrix with the
// instance's world transform). Clip x and y vary across the sphere by its
// radius times the lengths of m's x and y rows (xyz), which the viewport's
// half width and half height take to pixels; the larger sizes it. A
// perspective view divides by the sphere's nearest w: its center's, less the
// radius times the length of m's w row. A sphere that holds the eye is
// infinitely large.
func lodProjectedRadius(center nt3dmath.Vec3, radius float32, m nt3dmath.Mat4, width, height int, perspective bool) float32 {
	row := func(i int) float64 { return math.Sqrt(float64(m[i]*m[i] + m[i+4]*m[i+4] + m[i+8]*m[i+8])) }
	s := float32(max(row(0)*float64(width)/2, row(1)*float64(height)/2))
	r := radius * s
	if !perspective {
		return r
	}
	_, _, _, w := m.Transform(center)
	reach := radius * float32(row(3))
	if w <= reach {
		return float32(math.Inf(1))
	}
	return r / max(w-reach, 1e-3)
}

// packLOD is a selection entry: a point's index, with its cluster's f8 above.
func packLOD(index uint32, f8 uint8) uint32 {
	return index&lodIndexMask | uint32(max(f8, 1))<<24
}

// unpackLOD splits a selection entry into the point's index and the factor
// its splat grows by, 1/sqrt of its cluster's f8 fraction.
func unpackLOD(p uint32) (index uint32, scale float32) {
	return p & lodIndexMask, float32(1 / math.Sqrt(float64(max(p>>24, 1))/255))
}
