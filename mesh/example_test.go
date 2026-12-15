// Copyright (c) 2026 Neomantra Corp.

package nt3dmesh_test

import (
	"errors"
	"fmt"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/mesh"
)

// A decoder of a splat format of your own charges what it reads to the byte
// budget and finishes its cloud with GaussianModel, so its limits, pieces,
// palette, and clusters are those of the built-in decoders.
func ExampleGaussianModel() {
	// The format here is one byte a splat: its position along X.
	decode := func(data []byte, o *nt3dmesh.Options) (*nt3dmesh.Model, error) {
		if err := o.ByteBudget().Take(int64(len(data)), "splat file"); err != nil {
			return nil, err
		}
		g := nt3d.Geometry{PointStyle: nt3d.PointStyle{Shape: nt3d.GaussianPoint, Units: nt3d.WorldUnits, Blend: nt3d.AlphaBlend}}
		for _, b := range data {
			p, err := nt3dmesh.GaussianPoint(nt3dmath.Vec3{X: float32(b)}, [4]float64{1, 0, 0, 0}, [3]float64{}, [3]float64{}, 1)
			if err != nil {
				return nil, err
			}
			g.Points = append(g.Points, p)
		}
		g.Bounds = nt3d.GeometryBounds(g)
		return nt3dmesh.GaussianModel("bytes", g, o)
	}

	m, err := decode([]byte{1, 2, 3}, nil)
	fmt.Println(len(m.Objects[0].Geometry.Points), m.Objects[0].Geometry.Clusters != nil, err)

	_, err = decode([]byte{1, 2, 3}, &nt3dmesh.Options{MaxBytes: 2})
	fmt.Println(errors.Is(err, nt3dmesh.ErrTooLarge))
	// Output:
	// 3 true <nil>
	// true
}

// Triangles reports authored triangles across a Model's Objects, while
// DrawnTriangles counts two-sided surfaces (Material.DoubleSided or
// AlphaTransparent) twice.
func ExampleModel_DrawnTriangles() {
	quad := func(doubleSided bool) nt3dmesh.Object {
		return nt3dmesh.Object{
			Geometry: nt3d.Geometry{
				Vertices: make([]nt3d.Vertex, 4),
				Indices:  []uint32{0, 1, 2, 0, 2, 3},
				Material: &nt3d.Material{DoubleSided: doubleSided},
			},
		}
	}
	m := &nt3dmesh.Model{Objects: []nt3dmesh.Object{quad(false), quad(true)}}
	fmt.Println("authored:", m.Triangles(), "drawn sides:", m.DrawnTriangles())
	// Output: authored: 4 drawn sides: 6
}

// Check the topology of a tetrahedron before writing its triangles.
func ExampleClosedSurface() {
	g := nt3d.Geometry{Vertices: []nt3d.Vertex{{}, {Position: nt3dmath.Vec3{X: 1}}, {Position: nt3dmath.Vec3{Y: 1}}, {Position: nt3dmath.Vec3{Z: 1}}}, Indices: []uint32{0, 2, 1, 0, 1, 3, 0, 3, 2, 1, 2, 3}}
	surface, err := nt3dmesh.ClosedSurface(g)
	fmt.Println(len(surface.Indices)/3, err)
	// Output: 4 <nil>
}
