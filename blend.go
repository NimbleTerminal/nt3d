// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"math"
	"slices"

	"nimbleterminal.dev/nt3d/math"
)

// Transparent geometries draw each side in its own pass: back faces, lit as
// seen from behind, then front faces.
const (
	opaqueFaces = iota // Front faces, opaque: the usual pass.
	backFaces
	frontFaces
	bothFaces // Both sides, opaque, negating normals and tangent handedness on back faces.
	capFaces  // Back faces, opaque, drawn as the cap of a cut: see ClipCap.
)

// blendOrder lists the drawn geometries with transparent triangles,
// blended points or a volume in the order they are blended: farthest first, by the clip-space depth of their
// bounds' centers, which grows away from the viewer in both projections.
// Ties keep the frame's order. Points on top of everything come last, after
// all the rest.
func (f Frame) blendOrder(drawn []bool) []int {
	type entry struct {
		index int
		depth float32
		onTop bool
	}
	var entries []entry
	for pos := range f.Draws {
		i := f.drawIndex(pos)
		d := &f.Draws[i]
		g := &d.Geometry
		if !drawn[i] || d.state.cameraOccluded || !d.transparent() && !d.blendedPoints() && !d.volume() {
			continue
		}
		b := blendBounds(g)
		_, _, z, _ := f.Matrix.Mul(f.Draws[i].world()).Transform(b.Min.Add(b.Max).Scale(.5))
		entries = append(entries, entry{i, z, d.pointsOnTop()})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		switch {
		case a.onTop != b.onTop:
			if b.onTop {
				return -1
			}
			return 1
		case a.depth > b.depth:
			return -1
		case a.depth < b.depth:
			return 1
		}
		return 0
	})
	order := make([]int, len(entries))
	for i, e := range entries {
		order[i] = e.index
	}
	return order
}

// pointsOnTop reports whether a draw is blended points that SetNodeOnTop has
// put on top of everything, which Gaussian splats are not.
func (d *Draw) pointsOnTop() bool {
	return d.OnTop && d.blendedPoints() && d.Geometry.PointStyle.Shape != GaussianPoint
}

// blendBounds is a blended geometry's bounds, computed if the frame left them out.
func blendBounds(g *Geometry) nt3dmath.AABB {
	if g.Bounds.IsValid() {
		return g.Bounds
	}
	return GeometryBounds(*g)
}

// blendSlices is how many depth slices a frame's blended work falls into,
// far to near; maxBlendSlots how many alpha point geometries a frame orders.
// A key's 12 bits hold 4096 slots, but slot 4095 at the nearest depth would
// be 0x0FFFFFFF, alike in every sorted bit to the sentinel 0xFFFFFFFF.
const (
	blendSlices   = 64
	maxBlendSlots = 4095
)

// resolvedSplatBytes is what the GPU keeps of one selected splat of a shared
// slot for a frame: where it is, its shape on screen, and its color.
const resolvedSplatBytes = 32

// blendPlan is a frame's blended work: alpha point geometries as slots, in
// blendOrder; transparent meshes and additive point geometries by the slice
// of their bounds-center depth; the depth range the keys quantize. Every
// renderer orders blended points by these keys, so they draw one picture.
//
// Gaussian clouds are keyed as one: every cloud's keys carry the slot of the
// farthest of them (keySlots), so that the clouds of a frame, such as the
// tiles of one capture, blend splat by splat and not cloud by cloud. Plain
// points and sprites keep a slot each.
type blendPlan struct {
	slots      []int    // frame geometry indices of alpha-blended point geometries, in blendOrder
	slotSlices [][2]int // per slot, the first and last slice its points can fall in, first the farthest
	// keySlots is, per slot, the slot its keys carry: its own, or for a
	// Gaussian cloud the shared one. shared is that slot, -1 when no cloud
	// shares, and sharedSlices the slices the sharing clouds span together.
	keySlots     []int
	shared       int
	sharedSlices [2]int
	bySlice      [][]int // per slice (64), frame geometry indices of transparent meshes, additive point geometries and volumes, in blendOrder
	// onTop is the additive points on top of everything, drawn after the
	// last slice. Alpha points on top are slots like the rest, the last of
	// them, whose keys all fall in the last slice (depthRange).
	onTop     []int
	tops      []bool  // Per slot, whether it is on top.
	near, far float32 // clip-space depth range over the eight bounds corners of every blended geometry, from the near plane on
	points    int     // total alpha points in slots
}

// planBlend plans the drawn geometries' blended work. A frame with more
// alpha point geometries than slots fails as the GPU's binding limit does,
// the plan still holding them all.
func (f Frame) planBlend(drawn []bool) (blendPlan, error) {
	order := f.blendOrder(drawn)
	plan := blendPlan{bySlice: make([][]int, blendSlices), shared: -1}
	near, far := float32(math.Inf(1)), float32(math.Inf(-1))
	spans := make([][2]float32, len(order)) // Each geometry's clip depth range over its bounds corners.
	for o, gi := range order {
		g := &f.Draws[gi].Geometry
		m := f.Matrix.Mul(f.Draws[gi].world())
		b := blendBounds(g)
		for c := range 8 {
			corner := b.Min
			if c&1 != 0 {
				corner.X = b.Max.X
			}
			if c&2 != 0 {
				corner.Y = b.Max.Y
			}
			if c&4 != 0 {
				corner.Z = b.Max.Z
			}
			_, _, z, _ := m.Transform(corner)
			if c == 0 {
				spans[o] = [2]float32{z, z}
			}
			spans[o] = [2]float32{min(spans[o][0], z), max(spans[o][1], z)}
			near, far = min(near, z), max(far, z)
		}
	}
	// Both renderers cull points in front of the near plane, so the range
	// starts there: none of its 16 bits go where nothing draws.
	if len(order) > 0 {
		near = max(near, 0)
		plan.near, plan.far = near, max(far, near)
	}
	for o, gi := range order {
		g := &f.Draws[gi].Geometry
		d := &f.Draws[gi]
		if d.blendedPoints() && g.PointStyle.Blend == AlphaBlend {
			plan.slots = append(plan.slots, gi)
			// Clip depth is affine in position, so points in the bounds fall
			// in the slices its corners span, padded by a slice each way:
			// the GPU's keys round within an ulp of the CPU's, and a point at
			// a corner on a slice boundary must not land in a slice the loop
			// skips. Bounds the frame set are trusted to hold the points only
			// when it culls by them.
			span := [2]int{0, blendSlices - 1}
			if f.Cull || !g.Bounds.IsValid() {
				span = [2]int{max(0, plan.sliceOf(spans[o][1])-1), min(blendSlices-1, plan.sliceOf(spans[o][0])+1)}
			}
			if d.pointsOnTop() {
				span = [2]int{blendSlices - 1, blendSlices - 1}
			}
			plan.tops = append(plan.tops, d.pointsOnTop())
			slot := len(plan.slots) - 1
			plan.slotSlices = append(plan.slotSlices, span)
			plan.keySlots = append(plan.keySlots, slot)
			if sharesSplatSlot(g) {
				if plan.shared < 0 {
					plan.shared, plan.sharedSlices = slot, span
				}
				plan.keySlots[slot] = plan.shared
				plan.sharedSlices = [2]int{min(plan.sharedSlices[0], span[0]), max(plan.sharedSlices[1], span[1])}
			}
			plan.points += d.pointCount()
		}
		if (!f.OIT && d.transparent()) || d.blendedPoints() && g.PointStyle.Blend == AdditiveBlend || d.volume() {
			if d.pointsOnTop() {
				plan.onTop = append(plan.onTop, gi)
				continue
			}
			b := blendBounds(g)
			_, _, z, _ := f.Matrix.Mul(f.Draws[gi].world()).Transform(b.Min.Add(b.Max).Scale(.5))
			s := plan.sliceOf(z)
			plan.bySlice[s] = append(plan.bySlice[s], gi)
		}
	}
	if len(plan.slots) > maxBlendSlots {
		return plan, fmt.Errorf("nt3d: frame exceeds GPU binding limit")
	}
	return plan, nil
}

// hasOITWork reports whether f uses Weighted Blended OIT for at least one
// drawn transparent mesh.
func hasOITWork(f Frame, drawn []bool) bool {
	if !f.OIT {
		return false
	}
	for i := range f.Draws {
		if drawn[i] && !f.Draws[i].state.cameraOccluded && f.Draws[i].transparent() {
			return true
		}
	}
	return false
}

// oitWeight is McGuire & Bavoil's depth-and-opacity weight for normalized clip
// depth z in [0, 1], tuned to stay well within IEEE binary16 range on GPU.
func oitWeight(z, alpha float32) float32 {
	d := max(0, min(1, 1-z))
	return max(.03, (.03+200*d*d*d)*alpha)
}

// depth16 quantizes a clip-space depth over the plan's range to 16 bits,
// farthest 0 and nearest 65535, finer near the viewer by a square root. A
// plan with a single depth puts everything at 65535.
func (p *blendPlan) depth16(z float32) uint32 { return depth16(z, p.near, p.far) }

func depth16(z, near, far float32) uint32 {
	var t float32
	if far > near {
		t = min(1, max(0, (z-near)/(far-near)))
	}
	if t != t { // NaN
		t = 0
	}
	q := uint32(float32(math.Sqrt(float64(t))) * 65535)
	return 65535 - q
}

// depthRange is the depths a slot's keys quantize: the plan's, or, for a slot
// on top of everything, ones so far apart that all the plan's fall in the
// last slice, still in order there. Of 64 slices, the last holds the depths
// whose root is under a 64th of the range's: the nearest 4096th of it.
func (p *blendPlan) depthRange(slot int) (near, far float32) {
	if slot < len(p.tops) && p.tops[slot] && p.far > p.near {
		return p.near, p.near + (p.far-p.near)*4100
	}
	return p.near, p.far
}

// key orders a point of slot at depth z: slice, then the slot its keys
// carry (keySlots), then depth, each ascending, so a sort draws far to near
// within a slot's slice, and the clouds of the shared slot as one. A slot
// past the limit is clamped to the last, never spilling into the slice bits.
func (p *blendPlan) key(slot int, z float32) uint32 {
	near, far := p.depthRange(slot)
	k := depth16(z, near, far)
	if slot < len(p.keySlots) {
		slot = p.keySlots[slot]
	}
	return k>>10<<22 | uint32(min(slot, maxBlendSlots-1))<<10 | k&1023
}

// sharesSplatSlot reports whether an alpha point geometry is a Gaussian
// cloud of the kind keyed with the others: untextured splats.
func sharesSplatSlot(g *Geometry) bool {
	return g.PointStyle.Shape == GaussianPoint && g.PointStyle.Blend == AlphaBlend && g.PointStyle.Texture == nil
}

// sharing reports whether slot's keys carry the shared slot.
func (p *blendPlan) sharing(slot int) bool {
	return p.shared >= 0 && slot < len(p.keySlots) && p.keySlots[slot] == p.shared
}

// runSlices is the slices a slot's run of sorted points is drawn for, and
// false for a slot with no run of its own: a cloud keyed under another's.
func (p *blendPlan) runSlices(slot int) ([2]int, bool) {
	if p.sharing(slot) {
		return p.sharedSlices, slot == p.shared
	}
	return p.slotSlices[slot], true
}

// unshare gives every cloud its own slot again.
func (p *blendPlan) unshare() {
	for slot := range p.keySlots {
		p.keySlots[slot] = slot
	}
	p.shared = -1
}

// sliceOf is the slice a depth z falls in, 0 the farthest.
func (p *blendPlan) sliceOf(z float32) int { return int(p.depth16(z) >> 10) }
