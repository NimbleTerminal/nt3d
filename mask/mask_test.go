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
