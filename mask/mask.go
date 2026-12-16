// Copyright (c) 2026 Neomantra Corp.

// Package mask draws x-fastest label fields aligned to an nt3d volume. It is
// experimental, as volumes are: it may change in a later release.
package mask

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"nimbleterminal.dev/nt3d"
	m "nimbleterminal.dev/nt3d/math"
)

var ErrMask = errors.New("invalid or oversized label mask")

// Overlay returns an independent copy tinted at all samples of label.
// The source is one unscaled slice in the same grid as labels.
func Overlay(src image.Image, labels []byte, label byte, tint color.NRGBA) (*image.RGBA, error) {
	if src == nil || label == 0 {
		return nil, ErrMask
	}
	b := src.Bounds()
	if b.Empty() || b.Dx() > 8192 || b.Dy() > 8192 || len(labels) != b.Dx()*b.Dy() {
		return nil, ErrMask
	}
	out := image.NewRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	alpha := image.NewAlpha(b)
	for i, v := range labels {
		if v == label {
			alpha.Pix[i] = 255
		}
	}
	draw.DrawMask(out, b, image.NewUniform(tint), image.Point{}, alpha, b.Min, draw.Over)
	return out, nil
}

// Cubes use bit-coded corners xyz, and four edges in each direction.
// Each face lists its cyclic corner order.
var faces = [6][4]int{{0, 1, 3, 2}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 3, 7, 6}, {0, 2, 6, 4}, {1, 3, 7, 5}}

func edge(a, b int) int {
	c := a & b
	switch a ^ b {
	case 1:
		return c >> 1
	case 2:
		return 4 + (c & 1) + (c>>2)*2
	default:
		return 8 + c
	}
}
func corner(i int) m.Vec3 {
	return m.Vec3{X: float32(i & 1), Y: float32(i >> 1 & 1), Z: float32(i >> 2 & 1)}
}

type triangle [3]m.Vec3

// Build binary marching-cubes cases by connecting edge crossings on each
// face. At a saddle separate diagonally touching foreground corners. This
// decision uses only that face, so both adjacent cubes agree.
func makeCase(bits int) []triangle {
	var link [12][2]int
	var degree [12]int
	var pos, normal [12]m.Vec3
	inside := func(i int) bool { return bits&(1<<i) != 0 }
	pair := func(a, b int) { link[a][degree[a]] = b; link[b][degree[b]] = a; degree[a]++; degree[b]++ }
	for _, face := range faces {
		var ids [4]int
		n := 0
		for j, a := range face {
			b := face[(j+1)%4]
			if inside(a) == inside(b) {
				continue
			}
			k := edge(a, b)
			ids[n] = k
			n++
			if !inside(a) {
				a, b = b, a
			}
			pos[k] = corner(a).Add(corner(b)).Scale(.5)
			normal[k] = corner(b).Sub(corner(a))
		}
		if n == 2 {
			pair(ids[0], ids[1])
		}
		if n == 4 {
			if inside(face[0]) {
				pair(ids[3], ids[0])
				pair(ids[1], ids[2])
			} else {
				pair(ids[0], ids[1])
				pair(ids[2], ids[3])
			}
		}
	}
	var out []triangle
	for i := range degree {
		if degree[i] == 0 {
			continue
		}
		var loop []int
		for prev, k := -1, i; degree[k] != 0; {
			degree[k] = 0
			loop = append(loop, k)
			next := link[k][0]
			if next == prev {
				next = link[k][1]
			}
			prev, k = k, next
		}
		a, b, c := pos[i], pos[loop[1]], pos[loop[len(loop)-1]]
		flip := b.Sub(a).Cross(c.Sub(a)).Dot(normal[i]) < 0
		for j := 1; j+1 < len(loop); j++ {
			u, w := pos[loop[j]], pos[loop[j+1]]
			if flip {
				u, w = w, u
			}
			out = append(out, triangle{a, u, w})
		}
	}
	return out
}

var cases = func() (t [256][]triangle) {
	for i := range t {
		t[i] = makeCase(i)
	}
	return
}()

// Surface extracts a closed binary isosurface halfway between sample centres.
// A one-voxel virtual background closes the outer boundary. Output positions
// include spacing, axes and origin. Geometry exceeding the engine limit fails.
func Surface(v *nt3d.Volume, labels []byte, label byte, tint color.RGBA) (nt3d.Geometry, error) {
	var out nt3d.Geometry
	if v == nil || label == 0 {
		return out, ErrMask
	}
	return SurfaceGrid(v.Size(), v.GridToLocal(), labels, label, tint)
}

// SurfaceGrid supports label grids whose scalar samples arrive in bricks.
// Supply the transform for the full grid, including sample spacing.
func SurfaceGrid(n [3]int, g m.Mat4, labels []byte, label byte, tint color.RGBA) (nt3d.Geometry, error) {
	return SurfaceGridWith(n, g, labels, label, tint, Options{})
}

// Options are what a surface is made with beyond its label and color. The
// zero value is the surface as the cubes cut it: faceted, every triangle
// with corners and a normal of its own.
type Options struct {
	// Smooth is how many passes smooth the surface, each moving every
	// corner toward its neighbors and back out again so that the surface
	// loses its steps without shrinking. A smoothed surface shares its
	// corners among its triangles and has a normal at each.
	Smooth int
	// Simplify merges the corners that fall in one cell of this many
	// samples a side, and drops the triangles that leaves flat: a surface
	// of fewer triangles, coarser by about the cell. Less than 2 merges
	// none.
	Simplify int
	// Lo and Hi, when they are not both zero, make the surface of only the cubes
	// from Lo up to, not including, Hi: one piece of the whole surface,
	// which joins its neighbors exactly. Cubes are counted from -1, the
	// one between the field's first sample and the background beyond it,
	// to the size less 1. A surface kept in pieces is made again, after a
	// brush changes some labels, a piece at a time: see Pieces. Smooth and
	// Simplify work within a piece and so leave seams between pieces.
	Lo, Hi [3]int
}

// Pieces is which pieces of a surface a change to a box of labels alters,
// for a surface kept in pieces of piece cubes a side: the pieces from lo
// up to, not including, hi, where piece p covers Options.Lo = p·piece - 1
// to Options.Hi = Lo + piece. The box is size labels from start, as
// VolumeLabels.Update takes it.
func Pieces(start, size [3]int, piece int) (lo, hi [3]int) {
	piece = max(piece, 1)
	for k := range 3 {
		// A label at sample s is a corner of the cubes s-1 and s.
		lo[k] = max(start[k], 0) / piece
		hi[k] = (start[k]+size[k])/piece + 1
	}
	return lo, hi
}

// SurfaceGridWith is SurfaceGrid with Options.
func SurfaceGridWith(n [3]int, g m.Mat4, labels []byte, label byte, tint color.RGBA, o Options) (nt3d.Geometry, error) {
	var out nt3d.Geometry
	count := 1
	for _, d := range n {
		if d <= 0 || d > nt3d.MaxVolumeBytes/count {
			return out, ErrMask
		}
		count *= d
	}
	if _, ok := g.InverseAffine(); !ok || label == 0 || len(labels) != count || o.Smooth < 0 || o.Smooth > 100 {
		return out, ErrMask
	}
	lo, hi := [3]int{-1, -1, -1}, n
	if o.Lo != ([3]int{}) || o.Hi != ([3]int{}) {
		for k := range 3 {
			lo[k], hi[k] = max(o.Lo[k], -1), min(o.Hi[k], n[k])
		}
	}
	flip := g.Determinant3() < 0
	welded := o.Smooth > 0 || o.Simplify > 1
	var grid []m.Vec3 // Corners in grid coordinates, three a triangle.
	for z := lo[2]; z < hi[2]; z++ {
		for y := lo[1]; y < hi[1]; y++ {
			for x := lo[0]; x < hi[0]; x++ {
				bits := 0
				for i := range 8 {
					a, b, c := x+(i&1), y+(i>>1&1), z+(i>>2&1)
					if a >= 0 && a < n[0] && b >= 0 && b < n[1] && c >= 0 && c < n[2] && labels[(c*n[1]+b)*n[0]+a] == label {
						bits |= 1 << i
					}
				}
				for _, t := range cases[bits] {
					p := m.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
					if welded {
						if len(grid)+3 > nt3d.MeshIndexLimit() {
							return nt3d.Geometry{}, ErrMask
						}
						grid = append(grid, p.Add(t[0]), p.Add(t[1]), p.Add(t[2]))
						continue
					}
					if len(out.Indices)+3 > nt3d.MeshIndexLimit() {
						return nt3d.Geometry{}, ErrMask
					}
					for i := range t {
						t[i] = g.Point(p.Add(t[i]))
					}
					if flip {
						t[1], t[2] = t[2], t[1]
					}
					normal := t[1].Sub(t[0]).Cross(t[2].Sub(t[0])).Normalize()
					for _, pt := range t {
						out.Indices = append(out.Indices, uint32(len(out.Vertices)))
						out.Vertices = append(out.Vertices, nt3d.Vertex{Position: pt, Normal: normal, Color: tint})
					}
				}
			}
		}
	}
	if !welded {
		return out, nil
	}
	return weld(grid, g, flip, tint, o), nil
}

// weld makes one mesh of triangles given corner by corner in grid
// coordinates: corners at one place become one, merged further by cells
// when simplifying, smoothed, and then taken through g with a normal at
// each from the triangles around it.
func weld(corners []m.Vec3, g m.Mat4, flip bool, tint color.RGBA, o Options) nt3d.Geometry {
	type key [3]int32
	cell := float32(max(o.Simplify, 1))
	index := make(map[key]uint32)
	var points []m.Vec3
	var members []float32
	indices := make([]uint32, 0, len(corners))
	for _, p := range corners {
		// Corners lie on half samples: twice the coordinate is whole.
		k := key{int32(2 * p.X), int32(2 * p.Y), int32(2 * p.Z)}
		if o.Simplify > 1 {
			k = key{int32(floor(p.X / cell)), int32(floor(p.Y / cell)), int32(floor(p.Z / cell))}
		}
		i, ok := index[k]
		if !ok {
			i = uint32(len(points))
			index[k] = i
			points, members = append(points, m.Vec3{}), append(members, 0)
		}
		// A merged corner is the mean of those merged into it.
		points[i], members[i] = points[i].Add(p), members[i]+1
		indices = append(indices, i)
	}
	for i := range points {
		points[i] = points[i].Scale(1 / members[i])
	}
	// Drop the triangles that merging left without area.
	kept := indices[:0]
	for i := 0; i+2 < len(indices); i += 3 {
		if a, b, c := indices[i], indices[i+1], indices[i+2]; a != b && b != c && a != c {
			kept = append(kept, a, b, c)
		}
	}
	indices = kept
	if o.Smooth > 0 {
		// Each corner toward the mean of its neighbors, then away from it
		// by a little more: steps go, and the surface keeps its size.
		sum := make([]m.Vec3, len(points))
		count := make([]float32, len(points))
		for pass := range 2 * o.Smooth {
			for i := range sum {
				sum[i], count[i] = m.Vec3{}, 0
			}
			for i := 0; i+2 < len(indices); i += 3 {
				for e := range 3 {
					a, b := indices[i+e], indices[i+(e+1)%3]
					sum[a], count[a] = sum[a].Add(points[b]), count[a]+1
					sum[b], count[b] = sum[b].Add(points[a]), count[b]+1
				}
			}
			weight := float32(.5)
			if pass%2 == 1 {
				weight = -.53
			}
			for i := range points {
				if count[i] > 0 {
					points[i] = points[i].Add(sum[i].Scale(1 / count[i]).Sub(points[i]).Scale(weight))
				}
			}
		}
	}
	out := nt3d.Geometry{Vertices: make([]nt3d.Vertex, len(points)), Indices: indices}
	for i, p := range points {
		out.Vertices[i] = nt3d.Vertex{Position: g.Point(p), Color: tint}
	}
	for i := 0; i+2 < len(indices); i += 3 {
		if flip {
			indices[i+1], indices[i+2] = indices[i+2], indices[i+1]
		}
		a, b, c := indices[i], indices[i+1], indices[i+2]
		// Not normalized: a larger triangle counts for more.
		face := out.Vertices[b].Position.Sub(out.Vertices[a].Position).Cross(out.Vertices[c].Position.Sub(out.Vertices[a].Position))
		for _, v := range [3]uint32{a, b, c} {
			out.Vertices[v].Normal = out.Vertices[v].Normal.Add(face)
		}
	}
	for i := range out.Vertices {
		if n := out.Vertices[i].Normal.Normalize(); n != (m.Vec3{}) {
			out.Vertices[i].Normal = n
		} else {
			out.Vertices[i].Normal = m.Vec3{Z: 1}
		}
	}
	return out
}

func floor(x float32) float32 {
	if i := float32(int32(x)); i > x {
		return i - 1
	} else {
		return i
	}
}
