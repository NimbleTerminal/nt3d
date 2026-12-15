// Copyright (c) 2026 Neomantra Corp.

package mask_test

import (
	"fmt"
	"image/color"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/mask"
)

func ExampleSurface() {
	field, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{2, 2, 2}, Uint16: []uint16{4095, 0, 0, 0, 0, 0, 0, 0}})
	if err != nil {
		panic(err)
	}
	g, err := mask.Surface(field, []byte{1, 0, 0, 0, 0, 0, 0, 0}, 1, color.RGBA{255, 90, 0, 255})
	if err != nil {
		panic(err)
	}
	fmt.Println(len(g.Indices) / 3)
	// Output: 8
}

// A smoothed surface, and the pieces of a surface that a brush stroke
// changes: only they are made again.
func ExampleSurfaceGridWith() {
	n := [3]int{16, 16, 16}
	labels := make([]byte, 16*16*16)
	for z := 4; z < 12; z++ {
		for y := 4; y < 12; y++ {
			for x := 4; x < 12; x++ {
				labels[(z*16+y)*16+x] = 1
			}
		}
	}
	grid := nt3d.VolumeGrid{Size: n, Uint8: make([]uint8, len(labels))}
	field, err := nt3d.NewVolume(grid)
	if err != nil {
		panic(err)
	}
	plain, _ := mask.SurfaceGridWith(n, field.GridToLocal(), labels, 1, color.RGBA{255, 90, 0, 255}, mask.Options{})
	smooth, _ := mask.SurfaceGridWith(n, field.GridToLocal(), labels, 1, color.RGBA{255, 90, 0, 255}, mask.Options{Smooth: 3})
	fmt.Println(len(smooth.Indices) == len(plain.Indices), len(smooth.Vertices) < len(plain.Vertices))

	// A stroke of two labels at (12, 8, 8), on a surface kept in pieces of
	// 8 cubes a side.
	lo, hi := mask.Pieces([3]int{12, 8, 8}, [3]int{2, 1, 1}, 8)
	fmt.Println(lo, hi)
	// Output:
	// true true
	// [1 1 1] [2 2 2]
}
