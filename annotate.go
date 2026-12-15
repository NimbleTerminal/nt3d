// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Marks for what is being looked at: a crosshair where a pick landed, the
// outline of a region, a ruler between two points. Each is line segments,
// two vertices a segment as Geometry.Lines holds them, in whatever
// coordinates its points are given in: a node's local ones, so that the
// mark stays with the data as the node moves. Drawn as Geometry.Lines they
// are lines like any others, as wide as LineWidth and hidden by what is in
// front of them. Given to a volume as VolumeStyle.Lines (see VolumeLines)
// they are drawn by the volume's own pass: antialiased, and through
// surfaces in front of them if asked. What a mark means, and any text
// beside it, is the application's: Frame.Project says where on the screen
// to put it.

// CrosshairLines is three segments through a point, one along each axis,
// reaching half to either side.
func CrosshairLines(center nt3dmath.Vec3, half float32, c color.RGBA) []Vertex {
	out := make([]Vertex, 0, 6)
	for _, axis := range [3]nt3dmath.Vec3{{X: half}, {Y: half}, {Z: half}} {
		out = append(out, Vertex{Position: center.Sub(axis), Color: c}, Vertex{Position: center.Add(axis), Color: c})
	}
	return out
}

// PolylineLines is the segments from each point to the next, and from the
// last back to the first when closed.
func PolylineLines(points []nt3dmath.Vec3, closed bool, c color.RGBA) []Vertex {
	if len(points) < 2 {
		return nil
	}
	out := make([]Vertex, 0, 2*len(points))
	for i := 1; i < len(points); i++ {
		out = append(out, Vertex{Position: points[i-1], Color: c}, Vertex{Position: points[i], Color: c})
	}
	if closed && len(points) > 2 {
		out = append(out, Vertex{Position: points[len(points)-1], Color: c}, Vertex{Position: points[0], Color: c})
	}
	return out
}

// BoxLines is the twelve edges of a box: lower..upper taken through m, so
// it may be turned, scaled and sheared.
func BoxLines(lower, upper nt3dmath.Vec3, m nt3dmath.Mat4, c color.RGBA) []Vertex {
	corner := func(i int) nt3dmath.Vec3 {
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
		return m.Point(p)
	}
	out := make([]Vertex, 0, 24)
	for i := range 8 {
		for axis := range 3 {
			if j := i | 1<<axis; j != i {
				out = append(out, Vertex{Position: corner(i), Color: c}, Vertex{Position: corner(j), Color: c})
			}
		}
	}
	return out
}

// RectangleLines is the four edges of a rectangle about a center, reaching
// u and v to either side: turned any way, and a parallelogram if u and v
// are not square to each other.
func RectangleLines(center, u, v nt3dmath.Vec3, c color.RGBA) []Vertex {
	return PolylineLines([]nt3dmath.Vec3{center.Sub(u).Sub(v), center.Add(u).Sub(v), center.Add(u).Add(v), center.Sub(u).Add(v)}, true, c)
}

// CircleLines is a circle about a center, square to normal, as so many
// segments: at least 3, and 48 when segments is less.
func CircleLines(center, normal nt3dmath.Vec3, radius float32, segments int, c color.RGBA) []Vertex {
	n := normal.Normalize()
	u := n.Cross(nt3dmath.Vec3{X: 1})
	if abs(n.X) >= .7 {
		u = n.Cross(nt3dmath.Vec3{Y: 1})
	}
	u = u.Normalize()
	if u == (nt3dmath.Vec3{}) {
		return nil
	}
	v := n.Cross(u)
	if segments < 3 {
		segments = 48
	}
	points := make([]nt3dmath.Vec3, segments)
	for i := range points {
		a := 2 * math.Pi * float64(i) / float64(segments)
		points[i] = center.Add(u.Scale(radius * float32(math.Cos(a)))).Add(v.Scale(radius * float32(math.Sin(a))))
	}
	return PolylineLines(points, true, c)
}

// RulerLines is a segment from a to b with a tick across it at every
// multiple of every along it, the ends included, each reaching tick to
// either side along side, which is made square to the segment. It returns
// the segments and the distance from a to b, in the units the points are
// in: of a volume's local coordinates, the physical distance. An every of
// zero or less ticks only the ends, and at most 256 ticks are drawn.
func RulerLines(a, b, side nt3dmath.Vec3, every, tick float32, c color.RGBA) ([]Vertex, float32) {
	along := b.Sub(a)
	length := float32(math.Sqrt(float64(along.Dot(along))))
	out := []Vertex{{Position: a, Color: c}, {Position: b, Color: c}}
	if !(length > 0) || !validFloat(length) {
		return out, 0
	}
	dir := along.Scale(1 / length)
	across := side.Sub(dir.Scale(side.Dot(dir))).Normalize().Scale(tick)
	if across == (nt3dmath.Vec3{}) || !finiteVec(across) {
		return out, length
	}
	mark := func(at float32) {
		p := a.Add(dir.Scale(at))
		out = append(out, Vertex{Position: p.Sub(across), Color: c}, Vertex{Position: p.Add(across), Color: c})
	}
	mark(0)
	if every > 0 {
		for i := 1; float32(i)*every < length && i < 256; i++ {
			mark(float32(i) * every)
		}
	}
	mark(length)
	return out, length
}

// VolumeLine is a line segment a volume's pass draws over the volume, from
// A to B in the volume's local coordinates: a mark on the data, such as a
// crosshair where a pick landed. It is antialiased and as wide on the
// screen wherever it lies; a segment whose ends are one point is a round
// dot. The clip planes do not cut it. See VolumeStyle.Lines.
type VolumeLine struct {
	A, B nt3dmath.Vec3
	// Color is the line's color, and its alpha the line's opacity.
	Color color.RGBA
	// Width is the line's width in render pixels. Zero means 1.5.
	Width float32
	// Through shows the line through opaque geometry in front of it.
	Through bool
}

// VolumeLines is segments, two vertices each as the functions above return
// them, as lines for VolumeStyle.Lines: each of its vertices' color, as
// wide as width, and through surfaces or not.
func VolumeLines(segments []Vertex, width float32, through bool) []VolumeLine {
	out := make([]VolumeLine, 0, len(segments)/2)
	for i := 0; i+1 < len(segments); i += 2 {
		out = append(out, VolumeLine{A: segments[i].Position, B: segments[i+1].Position, Color: segments[i].Color, Width: width, Through: through})
	}
	return out
}

// Project is where a point of the frame's space is on the screen: in
// pixels from the frame's top left corner, with its depth, to compare with
// Hit.Depth and VolumeHit.Depth. It reports whether the point is in view:
// in front of the camera, within the frame and between the near and far
// planes. A point behind the camera has no place on the screen.
func (f Frame) Project(p nt3dmath.Vec3) (x, y, depth float32, visible bool) {
	return f.Matrix.Project(p, f.Width, f.Height)
}

// ProjectLocal is Project for a point in the local coordinates of a scene
// node's draw, such as a place in a volume: where a label or a control
// anchored to the data belongs on the screen. It reports false as well
// when the frame has no draw of the node.
func (f Frame) ProjectLocal(node NodeID, local nt3dmath.Vec3) (x, y, depth float32, visible bool) {
	for i := range f.Draws {
		if d := &f.Draws[i]; d.Node == node {
			return f.Project(d.world().Point(local))
		}
	}
	return 0, 0, 0, false
}
