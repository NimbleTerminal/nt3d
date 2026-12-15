// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3dmath

import "math"

// BoxSection is where a plane cuts a box: the corners, in order around it,
// of the polygon the two share, appended to dst. The box is lower..upper
// taken through m, so it may be turned, scaled and sheared, and the plane
// is normal·p = offset in the space m takes it to; the corners are in that
// space too. A plane that misses the box, or only touches it, gives none,
// and one that cuts it gives three to six, wound counterclockwise as seen
// from the side the normal points to. dst may be nil.
func BoxSection(lower, upper Vec3, m Mat4, normal Vec3, offset float32, dst []Vec3) []Vec3 {
	var corners [8]Vec3
	var side [8]float32
	for i := range corners {
		p := lower
		if i&1 != 0 {
			p.X = upper.X
		}
		if i&2 != 0 {
			p.Y = upper.Y
		}
		if i&4 != 0 {
			p.Z = upper.Z
		}
		corners[i] = m.Point(p)
		side[i] = normal.Dot(corners[i]) - offset
		if !IsFinite(float64(side[i])) {
			return dst
		}
	}
	// A corner on the plane counts as beyond it, so that no edge is cut
	// twice at one corner.
	first := len(dst)
	var center Vec3
	for i := range 8 {
		for axis := range 3 {
			j := i | 1<<axis
			if j == i || (side[i] >= 0) == (side[j] >= 0) {
				continue
			}
			p := corners[i].Add(corners[j].Sub(corners[i]).Scale(side[i] / (side[i] - side[j])))
			dst = append(dst, p)
			center = center.Add(p)
		}
	}
	out := dst[first:]
	if len(out) < 3 {
		return dst[:first]
	}
	center = center.Scale(1 / float32(len(out)))
	// Around the polygon, by angle about its middle in the plane.
	u := out[0].Sub(center).Normalize()
	w := normal.Cross(u).Normalize()
	if u == (Vec3{}) || w == (Vec3{}) {
		return dst[:first]
	}
	var angle [6]float64
	for i, p := range out {
		d := p.Sub(center)
		angle[i] = math.Atan2(float64(d.Dot(w)), float64(d.Dot(u)))
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && angle[j] < angle[j-1]; j-- {
			angle[j], angle[j-1] = angle[j-1], angle[j]
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return dst
}
