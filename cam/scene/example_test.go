// Copyright (c) 2026 Neomantra Corp.

package nt3dcamscene_test

import (
	"fmt"
	"time"

	nt3dcam "nimbleterminal.dev/nt3d/cam"
	nt3dcamscene "nimbleterminal.dev/nt3d/cam/scene"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
)

// High-altitude orbital waypoints authored in WGS84 Geodetic coordinates and
// low-altitude street waypoints authored in local ENU meters join into one
// continuous fall timed by height, with clip planes scheduled along the descent.
func ExampleScheduleENUClipPlanes() {
	enu := nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}}
	duration := 10 * time.Second

	pos := nt3dcam.PositionTrack{
		Interp: nt3dcam.InterpCatmullRomCentripetal,
		Points: []nt3dcam.Vec3d{
			nt3dcamscene.GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: 25.0, Lon: -55.0, Height: 10_000_000}),
			nt3dcamscene.GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: 39.8, Lon: -73.2, Height: 150_000}),
			{X: 30, Y: -180, Z: 900}, // Local ENU meters through the hand-off
			{X: 0, Y: -25, Z: 3},     // Street eye height
		},
	}

	timing, err := nt3dcam.HeightTiming(pos, duration, nt3dcamscene.ENUHeightFunc(enu), nt3dcam.HeightTimingOptions{
		MinHeight: 10,
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	prelim, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   &nt3dcam.GeoOrigin{LatDeg: enu.Origin.Lat, LonDeg: enu.Origin.Lon},
		Duration: duration,
		Position: pos,
		Timing:   timing,
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	nearKeys, farKeys := nt3dcamscene.ScheduleENUClipPlanes(prelim, enu)
	path, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   &nt3dcam.GeoOrigin{LatDeg: enu.Origin.Lat, LonDeg: enu.Origin.Lon},
		Duration: duration,
		Position: pos,
		Timing:   timing,
		Lens:     nt3dcam.LensTrack{NearKeys: nearKeys, FarKeys: farKeys},
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	top := nt3dcamscene.CameraFromState(path.Eval(0))
	street := nt3dcamscene.CameraFromState(path.Eval(duration))
	fmt.Printf("orbit near>=100km: %v, street near<=1m: %v\n", top.Near >= 100_000, street.Near <= 1.0)
	// Output:
	// orbit near>=100km: true, street near<=1m: true
}
