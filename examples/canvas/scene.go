// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"image/color"
	"time"

	"nimbleterminal.dev/nt3d"
)

// newScene is what the example draws, and the camera that turns around it.
func newScene() (*nt3d.Scene, nt3d.Camera, error) {
	scene := nt3d.NewScene()
	scene.SetEnvironment(nt3d.GradientEnvironment(color.RGBA{30, 40, 70, 255}, color.RGBA{110, 130, 165, 255}, color.RGBA{20, 22, 28, 255}))
	torus, err := nt3d.BuildTorus(nt3d.Torus{MajorRadius: 1, MinorRadius: 0.4, Segments: 64, Sides: 32, Color: color.RGBA{230, 140, 60, 255}})
	if err == nil {
		_, err = scene.SetGeometry("torus", torus)
	}
	// A ball on the ring: a torus looks the same from every side, and the
	// turning camera must be seen to turn.
	ball, ballErr := nt3d.BuildSphere(nt3d.Sphere{Radius: 0.3, Color: color.RGBA{90, 170, 250, 255}})
	if err == nil {
		err = ballErr
	}
	if err == nil {
		for i := range ball.Vertices {
			ball.Vertices[i].Position.X += 1
			ball.Vertices[i].Position.Y += 0.6
		}
		ball.Bounds = nt3d.GeometryBounds(ball)
		_, err = scene.SetGeometry("ball", ball)
	}
	camera := nt3d.DefaultCamera()
	camera.Elevation, camera.Distance = 25, 7 // Far enough to fit an upright phone.
	return scene, camera, err

}

// ms is the time since t in milliseconds.
func ms(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
