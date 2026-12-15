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
