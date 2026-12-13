// Copyright (c) 2026 Neomantra Corp.

package nt3dwater_test

import (
	"fmt"
	"log"

	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dwater "nimbleterminal.dev/nt3d/water"
)

// BodyStateFromMat4d splits a float64 world pose into BodyState.Origin and a
// local float32 rotation so BuoyantHull.Forces preserves sub-millimeter probe
// spacing and wave pitch/roll torque even tens of megameters from (0, 0, 0).
func ExampleBodyStateFromMat4d() {
	surface, err := nt3dwater.NewWaveSurface([]nt3dwater.GerstnerWave{
		{Direction: nt3dmath.Vec3{X: 4, Y: 3}, Wavelength: 4.0, Amplitude: 0.18},
	}, 9.81)
	if err != nil {
		log.Fatal(err)
	}
	hull, err := nt3dwater.NewBuoyantHull(nt3dwater.BuoyantHullConfig{
		Density: 1025,
		Gravity: 9.81,
		Points: []nt3dwater.BuoyancyPoint{
			{Position: nt3dmath.Vec3{X: 0.6, Y: 0.35, Z: -0.05}, Volume: 0.15, Height: 0.5},
			{Position: nt3dmath.Vec3{X: 0.6, Y: -0.35, Z: -0.05}, Volume: 0.15, Height: 0.5},
			{Position: nt3dmath.Vec3{X: -0.6, Y: 0.35, Z: -0.05}, Volume: 0.15, Height: 0.5},
			{Position: nt3dmath.Vec3{X: -0.6, Y: -0.35, Z: -0.05}, Volume: 0.15, Height: 0.5},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	pose := nt3dmath.TRSd(
		nt3dmath.Vec3d{X: 25_000_000, Y: -18_000_000, Z: 0},
		nt3dmath.QuatdAxisAngle(nt3dmath.Vec3d{Z: 1}, 0.35),
		nt3dmath.Vec3d{X: 1, Y: 1, Z: 1},
	)
	forces, err := hull.Forces(surface, nt3dwater.BodyStateFromMat4d(pose, nt3dmath.Vec3{}, nt3dmath.Vec3{}), 1.25)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("wet points:", forces.WetPoints, "buoyant:", forces.Buoyancy.Z > 3000, "wave torque:", forces.Torque.X != 0 && forces.Torque.Y != 0)
	// Output: wet points: 4 buoyant: true wave torque: true
}
