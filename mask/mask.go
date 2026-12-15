// Package mask draws x-fastest label fields aligned to an nt3d volume.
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
	var out nt3d.Geometry
	count := 1
	for _, d := range n {
		if d <= 0 || d > nt3d.MaxVolumeBytes/count {
			return out, ErrMask
		}
		count *= d
	}
	if _, ok := g.InverseAffine(); !ok || label == 0 || len(labels) != count {
		return out, ErrMask
	}
	flip := g.Determinant3() < 0
	for z := -1; z < n[2]; z++ {
		for y := -1; y < n[1]; y++ {
			for x := -1; x < n[0]; x++ {
				bits := 0
				for i := range 8 {
					a, b, c := x+(i&1), y+(i>>1&1), z+(i>>2&1)
					if a >= 0 && a < n[0] && b >= 0 && b < n[1] && c >= 0 && c < n[2] && labels[(c*n[1]+b)*n[0]+a] == label {
						bits |= 1 << i
					}
				}
				for _, t := range cases[bits] {
					if len(out.Indices)+3 > nt3d.MeshIndexLimit() {
						return nt3d.Geometry{}, ErrMask
					}
					p := m.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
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
	return out, nil
}
