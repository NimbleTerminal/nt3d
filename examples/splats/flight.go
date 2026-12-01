// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dcam "nimbleterminal.dev/nt3d/cam"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// lap is how long the camera takes around its path.
const lap = 40 * time.Second

// maxZoom is how many times nearer than the path a pinch may bring the
// camera; it may take it a quarter as far the other way.
const maxZoom = 8.0

// flight is a camera on a looping path around a cloud, always looking at
// its middle, which a drag turns about the cloud and a pinch moves nearer
// or farther. What the hand adds stays as the flight goes on.
type flight struct {
	path   *nt3dcam.Path
	centre nt3dmath.Vec3d
	t      time.Duration
	// What the hand has added: degrees around and above, and how many
	// times nearer.
	around, above, nearer float64
}

// newFlight makes the flight around a cloud with the given bounds: a closed
// curve that swings out to about twice the cloud's radius and in to just
// beyond it, rising and falling as it goes.
func newFlight(b nt3dmath.AABB) (*flight, error) {
	centre := b.Min.Add(b.Max).Scale(0.5).D()
	radius := max(b.Max.Sub(b.Min).D().Len()/2, 1e-3)
	points := make([]nt3dmath.Vec3d, 8)
	for i := range points {
		a := float64(i) * math.Pi / 4
		out, up := 2.2, 0.7
		if i%2 == 1 {
			out, up = 1.3, 0.15
		}
		points[i] = nt3dmath.Vec3d{X: centre.X + radius*out*math.Cos(a), Y: centre.Y + radius*out*math.Sin(a), Z: centre.Z + radius*up}
	}
	path, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Name:     "around the cloud",
		Duration: lap,
		Loop:     nt3dcam.LoopRepeat,
		Position: nt3dcam.PositionTrack{Closed: true, Points: points},
		Look:     []nt3dcam.LookSegment{{Mode: nt3dcam.LookTarget, Point: centre}},
	})
	if err != nil {
		return nil, err
	}
	return &flight{path: path, centre: centre, nearer: 1}, nil
}

// advance flies on by d.
func (f *flight) advance(d time.Duration) { f.t = (f.t + d) % lap }

// orbit turns the camera about the cloud, in degrees.
func (f *flight) orbit(around, above float64) {
	f.around = math.Mod(f.around+around, 360)
	f.above = min(max(f.above+above, -80), 80)
}

// zoom brings the camera factor times nearer.
func (f *flight) zoom(factor float64) {
	if factor > 0 && !math.IsInf(factor, 0) {
		f.nearer = min(max(f.nearer*factor, 0.25), maxZoom)
	}
}

// camera is the camera now: where the path puts it, turned and moved by
// what the hand has added, looking at the middle of the cloud.
func (f *flight) camera() nt3d.Camera {
	s := f.path.Eval(f.t)
	v := s.Pos.Sub(f.centre)
	d := v.Len()
	c := nt3d.DefaultCamera()
	c.FOV = s.FovY * 180 / math.Pi
	if d == 0 {
		return c
	}
	above := math.Asin(v.Z/d) + f.above*math.Pi/180
	above = min(max(above, -85*math.Pi/180), 85*math.Pi/180)
	around := math.Atan2(v.Y, v.X) + f.around*math.Pi/180
	d /= f.nearer
	eye := f.centre.Add(nt3dmath.Vec3d{X: d * math.Cos(above) * math.Cos(around), Y: d * math.Cos(above) * math.Sin(around), Z: d * math.Sin(above)})
	return c.LookAt(eye.Vec3(), f.centre.Vec3())
}
