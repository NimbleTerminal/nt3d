// Copyright (c) 2026 Neomantra Corp.

package mask

import (
	"image"
	"image/color"
	"nimbleterminal.dev/nt3d"
	m "nimbleterminal.dev/nt3d/math"
	"testing"
)

func TestMask(t *testing.T) {
	vol, e := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{2, 2, 2}, Uint16: make([]uint16, 8), Spacing: m.Vec3{X: 1, Y: 2, Z: 4}})
	if e != nil {
		t.Fatal(e)
	}
	b := []byte{1, 0, 0, 0, 0, 0, 0, 0}
	g, e := Surface(vol, b, 1, color.RGBA{255, 0, 0, 255})
	if e != nil || len(g.Indices) != 24 {
		t.Fatal(e, len(g.Indices))
	}
	var maxZ float32
	for _, x := range g.Vertices {
		if x.Position.Dot(x.Normal) <= 0 {
			t.Fatal("inward")
		}
		maxZ = max(x.Position.Z, maxZ)
	}
	if maxZ != 2 {
		t.Fatal(maxZ)
	}
	img := image.NewGray(image.Rect(2, 3, 4, 5))
	out, e := Overlay(img, b[:4], 1, color.NRGBA{255, 0, 0, 128})
	if e != nil || out.RGBAAt(2, 3).R != 128 || out.RGBAAt(3, 3).R != 0 || img.GrayAt(2, 3).Y != 0 {
		t.Fatal(e)
	}
}
func TestCases(t *testing.T) {
	for i, ts := range cases {
		if len(ts) == 0 && i != 0 && i != 255 {
			t.Fatal(i)
		}
		for _, p := range ts {
			if p[1].Sub(p[0]).Cross(p[2].Sub(p[0])) == (m.Vec3{}) {
				t.Fatal(i, p)
			}
		}
	}
}

// A closed oriented surface pairs every directed edge with its reverse,
// including ambiguous checkerboard faces shared by adjacent cells.
func TestAllConfigurations(t *testing.T) {
	vol, e := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{2, 2, 2}, Uint8: make([]byte, 8)})
	if e != nil {
		t.Fatal(e)
	}
	for bits := 1; bits < 256; bits++ {
		b := make([]byte, 8)
		for i := range b {
			b[i] = byte((bits >> i) & 1)
		}
		g, e := Surface(vol, b, 1, color.RGBA{255, 0, 0, 255})
		if e != nil {
			t.Fatal(e)
		}
		type edge [2]m.Vec3
		count := map[edge]int{}
		for i := 0; i < len(g.Indices); i += 3 {
			for k := range 3 {
				a, c := g.Vertices[g.Indices[i+k]].Position, g.Vertices[g.Indices[i+(k+1)%3]].Position
				count[edge{a, c}]++
			}
		}
		for pair, n := range count {
			if n != 1 || count[edge{pair[1], pair[0]}] != 1 {
				t.Fatalf("bits=%08b edge=%v count=%d reverse=%d", bits, pair, n, count[edge{pair[1], pair[0]}])
			}
		}
	}
}

// blob is labels on a grid: label 1 on a block of samples, less one corner
// sample, so that the surface has steps both ways.
func blob(n [3]int, lo, hi [3]int) []byte {
	labels := make([]byte, n[0]*n[1]*n[2])
	for z := lo[2]; z < hi[2]; z++ {
		for y := lo[1]; y < hi[1]; y++ {
			for x := lo[0]; x < hi[0]; x++ {
				labels[(z*n[1]+y)*n[0]+x] = 1
			}
		}
	}
	labels[(lo[2]*n[1]+lo[1])*n[0]+lo[0]] = 0
	return labels
}

// closed reports whether every edge of a mesh that shares its corners is
// shared by exactly two triangles, once each way: a surface without holes.
func closed(g nt3d.Geometry) bool {
	edges := map[[2]uint32]int{}
	for i := 0; i+2 < len(g.Indices); i += 3 {
		for e := range 3 {
			edges[[2]uint32{g.Indices[i+e], g.Indices[i+(e+1)%3]}]++
		}
	}
	for e, n := range edges {
		if n != 1 || edges[[2]uint32{e[1], e[0]}] != 1 {
			return false
		}
	}
	return len(edges) > 0
}

func volumeOf(g nt3d.Geometry) float64 {
	v := float64(0)
	for i := 0; i+2 < len(g.Indices); i += 3 {
		a, b, c := g.Vertices[g.Indices[i]].Position, g.Vertices[g.Indices[i+1]].Position, g.Vertices[g.Indices[i+2]].Position
		v += float64(a.Dot(b.Cross(c))) / 6
	}
	return v
}

// A smoothed surface is one closed mesh that shares its corners, keeps
// its volume to within a little, faces outward, and stays within a sample
// of the surface the cubes cut; a simplified one has fewer triangles and
// is still closed. The plain surface is unchanged by having options.
func TestSurfaceSmoothAndSimplify(t *testing.T) {
	n := [3]int{14, 12, 10}
	g := m.Mat4{2, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1.5, 0, 3, -1, 2, 1}
	labels := blob(n, [3]int{3, 2, 2}, [3]int{10, 9, 8})
	tint := color.RGBA{255, 90, 30, 255}
	plain, err := SurfaceGrid(n, g, labels, 1, tint)
	if err != nil || len(plain.Indices) == 0 {
		t.Fatal(err, len(plain.Indices))
	}
	same, err := SurfaceGridWith(n, g, labels, 1, tint, Options{})
	if err != nil || len(same.Indices) != len(plain.Indices) || same.Vertices[7] != plain.Vertices[7] {
		t.Fatal("the zero options changed the surface", err)
	}
	want := volumeOf(plain)
	bounds := func(g nt3d.Geometry) (lo, hi m.Vec3) {
		lo, hi = g.Vertices[0].Position, g.Vertices[0].Position
		for _, v := range g.Vertices {
			p := v.Position
			lo = m.Vec3{X: min(lo.X, p.X), Y: min(lo.Y, p.Y), Z: min(lo.Z, p.Z)}
			hi = m.Vec3{X: max(hi.X, p.X), Y: max(hi.Y, p.Y), Z: max(hi.Z, p.Z)}
		}
		return lo, hi
	}
	plainLo, plainHi := bounds(plain)
	for name, o := range map[string]Options{"smoothed": {Smooth: 4}, "simplified": {Simplify: 2}, "both": {Smooth: 2, Simplify: 2}} {
		got, err := SurfaceGridWith(n, g, labels, 1, tint, o)
		if err != nil {
			t.Fatal(name, err)
		}
		if err := got.Validate(); err != nil {
			t.Errorf("%s: not valid geometry: %v", name, err)
		}
		if !closed(got) {
			t.Errorf("%s: the surface is not closed", name)
		}
		if len(got.Vertices) >= len(plain.Vertices)/2 {
			t.Errorf("%s: %d corners of the plain surface's %d: they are not shared", name, len(got.Vertices), len(plain.Vertices))
		}
		if o.Simplify > 1 && len(got.Indices) >= len(plain.Indices)/2 {
			t.Errorf("%s: %d indices of the plain surface's %d", name, len(got.Indices), len(plain.Indices))
		}
		if v := volumeOf(got); v < .8*want || v > 1.1*want {
			t.Errorf("%s: encloses %.1f; the plain surface encloses %.1f", name, v, want)
		}
		lo, hi := bounds(got)
		if lo.X < plainLo.X-2 || lo.Y < plainLo.Y-1 || lo.Z < plainLo.Z-1.5 || hi.X > plainHi.X+2 || hi.Y > plainHi.Y+1 || hi.Z > plainHi.Z+1.5 {
			t.Errorf("%s: reaches %v..%v, more than a sample beyond the plain surface's %v..%v", name, lo, hi, plainLo, plainHi)
		}
		center := plainLo.Add(plainHi).Scale(.5)
		outward := 0
		for _, v := range got.Vertices {
			if v.Normal.Dot(v.Position.Sub(center)) > 0 {
				outward++
			}
		}
		if outward < len(got.Vertices)*9/10 {
			t.Errorf("%s: %d of %d normals point outward", name, outward, len(got.Vertices))
		}
	}
	if _, err := SurfaceGridWith(n, g, labels, 1, tint, Options{Smooth: -1}); err != ErrMask {
		t.Errorf("negative smoothing: %v", err)
	}
}

// A surface kept in pieces is the whole surface, cut along cube faces: the
// pieces' triangles are the whole's, and after a brush changes a box of
// labels only the pieces Pieces names differ from before.
func TestSurfacePieces(t *testing.T) {
	n := [3]int{14, 12, 10}
	g := m.Identity()
	labels := blob(n, [3]int{3, 2, 2}, [3]int{10, 9, 8})
	const piece = 4
	count := func(labels []byte) (map[[3]int]int, int) {
		per, total := map[[3]int]int{}, 0
		for z := 0; z*piece-1 < n[2]; z++ {
			for y := 0; y*piece-1 < n[1]; y++ {
				for x := 0; x*piece-1 < n[0]; x++ {
					lo := [3]int{x*piece - 1, y*piece - 1, z*piece - 1}
					s, err := SurfaceGridWith(n, g, labels, 1, color.RGBA{}, Options{Lo: lo, Hi: [3]int{lo[0] + piece, lo[1] + piece, lo[2] + piece}})
					if err != nil {
						t.Fatal(err)
					}
					per[[3]int{x, y, z}] = len(s.Indices)
					total += len(s.Indices)
				}
			}
		}
		return per, total
	}
	whole, _ := SurfaceGrid(n, g, labels, 1, color.RGBA{})
	before, total := count(labels)
	if total != len(whole.Indices) || total == 0 {
		t.Fatalf("the pieces hold %d indices; the whole surface %d", total, len(whole.Indices))
	}
	// A stroke of three samples at the block's side.
	start, size := [3]int{9, 5, 4}, [3]int{3, 1, 1}
	for x := start[0]; x < start[0]+size[0]; x++ {
		labels[(start[2]*n[1]+start[1])*n[0]+x] = 1
	}
	lo, hi := Pieces(start, size, piece)
	after, _ := count(labels)
	changed := 0
	for p, c := range after {
		in := true
		for k := range 3 {
			in = in && p[k] >= lo[k] && p[k] < hi[k]
		}
		if c != before[p] {
			changed++
			if !in {
				t.Errorf("piece %v changed, outside the pieces %v..%v that Pieces names", p, lo, hi)
			}
		}
	}
	if changed == 0 {
		t.Error("the stroke changed no piece")
	}
}

// A plane through a label's surface is capped by the label's section: for
// a block of three samples a side, the square the surface encloses there,
// its corners cut, in the grid's own units.
func TestSurfaceIsCappedWhereAPlaneCutsIt(t *testing.T) {
	n := [3]int{7, 7, 7}
	labels := make([]byte, 7*7*7)
	for z := 2; z < 5; z++ {
		for y := 2; y < 5; y++ {
			for x := 2; x < 5; x++ {
				labels[(z*7+y)*7+x] = 1
			}
		}
	}
	g := m.Mat4{2, 0, 0, 0, 0, 1.5, 0, 0, 0, 0, 3, 0, 0, 0, 0, 1}
	s, err := SurfaceGrid(n, g, labels, 1, color.RGBA{255, 0, 0, 255})
	if err != nil {
		t.Fatal(err)
	}
	// Through the middle slice's samples, at z = 3 samples.
	plane := nt3d.ClipPlane{Normal: m.Vec3{Z: 1}, Offset: 9}
	top, err := nt3d.SectionCap(s, plane, color.RGBA{255, 255, 255, 255})
	if err != nil {
		t.Fatal(err)
	}
	area := float32(0)
	for i := 0; i+2 < len(top.Indices); i += 3 {
		a, b, c := top.Vertices[top.Indices[i]].Position, top.Vertices[top.Indices[i+1]].Position, top.Vertices[top.Indices[i+2]].Position
		area += -b.Sub(a).Cross(c.Sub(a)).Z / 2
	}
	// Three samples a side, half a sample beyond each, is a square of 3 by
	// 3 samples; each of its corners is cut by half of a half-sample square.
	if want := float32(9-4*.125) * 2 * 1.5; area < want-.01 || area > want+.01 {
		t.Errorf("the cap's area is %v; want %v", area, want)
	}
}

// The first piece of a surface kept in pieces of one cube is that cube's
// part of it, and not the whole: no piece is taken for no limits.
func TestSurfaceInPiecesOfOneCube(t *testing.T) {
	n := [3]int{3, 3, 3}
	labels := make([]byte, 27)
	labels[13] = 1 // The middle sample alone.
	whole, err := SurfaceGrid(n, m.Identity(), labels, 1, color.RGBA{255, 0, 0, 255})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for i := range 4 * 4 * 4 {
		lo := [3]int{i%4 - 1, i/4%4 - 1, i/16 - 1}
		g, err := SurfaceGridWith(n, m.Identity(), labels, 1, color.RGBA{255, 0, 0, 255}, Options{Lo: lo, Hi: [3]int{lo[0] + 1, lo[1] + 1, lo[2] + 1}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && len(g.Indices) != 0 {
			t.Errorf("the first piece, far from the label, has %d triangles", len(g.Indices)/3)
		}
		total += len(g.Indices)
	}
	if total != len(whole.Indices) {
		t.Errorf("the pieces have %d triangles together; the surface has %d", total/3, len(whole.Indices)/3)
	}
}
