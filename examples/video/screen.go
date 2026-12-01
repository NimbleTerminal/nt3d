// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"image/color"
	"math"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// screen is an upright rectangle the shape of a width by height picture,
// two units along its longer side, facing -Y, that shows texture unlit: the
// picture's first row at the top and its first column on the left of a
// viewer in front of it.
func screen(width, height int, texture *nt3d.Texture) nt3d.Geometry {
	longer := float32(max(width, height, 1))
	w, h := float32(width)/longer, float32(height)/longer
	g := nt3d.Geometry{
		Indices:  []uint32{0, 1, 2, 0, 2, 3},
		Material: &nt3d.Material{Texture: texture, Shading: nt3d.ShadeUnlit},
	}
	for _, c := range [][2]float32{{0, 1}, {1, 1}, {1, 0}, {0, 0}} { // Counterclockwise from -Y: bottom left first.
		g.Vertices = append(g.Vertices, nt3d.Vertex{
			Position: nt3dmath.Vec3{X: (c[0]*2 - 1) * w, Z: (1 - c[1]*2) * h},
			Normal:   nt3dmath.Vec3{Y: -1},
			Color:    color.RGBA{255, 255, 255, 255},
		})
		g.UV = append(g.UV, nt3d.UV{U: c[0], V: c[1]})
	}
	g.Bounds = nt3d.GeometryBounds(g)
	return g
}

// pattern fills pix, width by height RGBA, with a picture that moves with t,
// in seconds: colored bands sliding across, and a white square on its way
// round. A window shows it where a page shows a video.
func pattern(pix []byte, width, height int, t float64) {
	cx := float64(width) * (0.5 + 0.3*math.Cos(t*2))
	cy := float64(height) * (0.5 + 0.3*math.Sin(t*2))
	half := float64(min(width, height)) / 10
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 4
			phase := (float64(x)+float64(y)*0.5)/float64(width)*4 + t
			pix[i] = uint8(127 + 127*math.Sin(phase*math.Pi))
			pix[i+1] = uint8(127 + 127*math.Sin(phase*math.Pi+2.1))
			pix[i+2] = uint8(127 + 127*math.Sin(phase*math.Pi+4.2))
			pix[i+3] = 255
			if math.Abs(float64(x)-cx) < half && math.Abs(float64(y)-cy) < half {
				pix[i], pix[i+1], pix[i+2] = 255, 255, 255
			}
		}
	}
}
