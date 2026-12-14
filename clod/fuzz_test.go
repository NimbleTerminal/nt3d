// Copyright (c) 2026 Neomantra Corp.

package nt3dclod

import (
	"encoding/binary"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type clodFuzzReader struct{ data []byte }

func (r *clodFuzzReader) u8() uint8 {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

var clodInteresting = [...]float32{0, 1, -1, 0.25, 0.5, 2, 10, 100, -100, 1e-6, 1e6, 3e38, -3e38, float32(math.Inf(1)), float32(math.NaN())}

func (r *clodFuzzReader) f32() float32 {
	b := r.u8()
	if b < 210 {
		return clodInteresting[int(b)%len(clodInteresting)]
	}
	var raw [4]byte
	for i := range raw {
		raw[i] = r.u8()
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(raw[:]))
}

func (r *clodFuzzReader) vec() nt3dmath.Vec3 {
	return nt3dmath.Vec3{X: r.f32(), Y: r.f32(), Z: r.f32()}
}

// FuzzBuildSelect exercises Build, Rebuild, Refit, Select, and Gather across
// arbitrary point sets, cluster options, view matrices, and LOD level tables.
func FuzzBuildSelect(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{4, 1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	f.Add([]byte{8, 2, 3, 11, 12, 11, 12, 0, 1, 2, 3, 4, 5, 6})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &clodFuzzReader{data}

		n := int(r.u8() % 48)
		pts := make([]nt3dmath.Vec3, n)
		for i := range pts {
			pts[i] = r.vec()
		}
		opts := Options{
			ClusterSize: int(int8(r.u8())) % 16,
			Pad:         r.f32(),
		}
		set, err := Build(pts, opts)
		if err != nil {
			return
		}

		// Order must be a permutation of 0..n-1 and cluster centers must stay finite.
		if len(set.Order) != n {
			t.Fatalf("len(Order) = %d, want %d", len(set.Order), n)
		}
		seen := make([]bool, n)
		for _, idx := range set.Order {
			if int(idx) >= n || seen[idx] {
				t.Fatalf("Order is not a permutation of 0..%d: duplicate or out-of-range %d", n-1, idx)
			}
			seen[idx] = true
		}
		for ci, cl := range set.Clusters {
			if !nt3dmath.IsFinite(float64(cl.Center.X)) || !nt3dmath.IsFinite(float64(cl.Center.Y)) || !nt3dmath.IsFinite(float64(cl.Center.Z)) {
				t.Fatalf("cluster %d has non-finite Center %v", ci, cl.Center)
			}
		}

		if r.u8()&1 == 1 {
			moved := make([]nt3dmath.Vec3, n)
			shift := r.vec()
			for i, p := range pts {
				moved[i] = p.Add(shift)
			}
			_ = set.Refit(moved)
		}

		var m nt3dmath.Mat4
		if r.u8() < 200 {
			m = nt3dmath.Identity()
			m[0], m[5], m[10] = 0.5, 0.5, 0.5
		} else {
			for i := range m {
				m[i] = r.f32()
			}
		}
		view := View{
			Matrix:      m,
			Eye:         r.vec(),
			Perspective: r.u8()&1 == 1,
			Width:       int(int8(r.u8())),
			Height:      int(int8(r.u8())),
			Margin:      r.f32(),
		}
		nLevels := int(r.u8() % 10)
		levels := make([]Level, nLevels)
		for i := range levels {
			levels[i] = Level{Range: r.f32(), Fraction: r.f32()}
		}

		var sel Selection
		if err := set.Select(view, levels, &sel); err == nil {
			for _, item := range sel.Items {
				if int(item) >= n {
					t.Fatalf("selected item %d >= %d", item, n)
				}
			}
			gathered := Gather(nil, pts, sel.Items)
			if len(gathered) != len(sel.Items) {
				t.Fatalf("len(gathered) = %d, want %d", len(gathered), len(sel.Items))
			}
		}

		if r.u8()&1 == 1 {
			n2 := int(r.u8() % 24)
			pts2 := make([]nt3dmath.Vec3, n2)
			for i := range pts2 {
				pts2[i] = r.vec()
			}
			_ = set.Rebuild(pts2)
		}
	})
}
