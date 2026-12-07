// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dcam "nimbleterminal.dev/nt3d/cam"
	nt3dcamscene "nimbleterminal.dev/nt3d/cam/scene"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	descentDuration = 14 * time.Second
	streetDwell     = 2 * time.Second
	ascentDuration  = 12 * time.Second
)

// flight runs a continuous looping descent from orbit to a street-level local
// ENU scene and back up to orbit, authored in two frames (Geodetic high up,
// local ENU meters low down), timed by height, and clipped dynamically along
// the trajectory.
type flight struct {
	enu           nt3dgeo.ENU
	sun           nt3dgeo.Geodetic
	descent       *nt3dcam.Path
	ascent        *nt3dcam.Path
	cycleDuration time.Duration

	elapsed   time.Duration
	speed     float64
	yawDeg    float64
	pitchDeg  float64
	lastState nt3dcam.CameraState
}

func newFlight(latDeg, lonDeg float64) (*flight, error) {
	focus := nt3dgeo.Geodetic{Lat: latDeg, Lon: lonDeg, Height: 0}
	if err := focus.Validate(); err != nil {
		return nil, err
	}
	enu := nt3dgeo.ENU{Origin: focus}

	// Place the sun ~58 deg west and slightly north so high orbit opens across
	// a dramatic day hemisphere, dusk terminator, night city lights, and lit
	// horizon atmosphere rim, with the focus city sitting on the lit side of dusk.
	sunLon := wrapLon(lonDeg - 58.0)
	sunLat := max(-23.4, min(23.4, latDeg*0.45))
	sun := nt3dgeo.Geodetic{Lat: sunLat, Lon: sunLon}

	// High-altitude waypoints authored in WGS84 Geodetic coordinates, joining
	// local East-North-Up street waypoints in one continuous float64 spline.
	descentPts := []nt3dcam.Vec3d{
		nt3dcamscene.GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: clampLat(latDeg - 16.0), Lon: wrapLon(lonDeg + 22.0), Height: 11_500_000}),
		nt3dcamscene.GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: clampLat(latDeg - 6.0), Lon: wrapLon(lonDeg + 8.0), Height: 2_200_000}),
		nt3dcamscene.GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: clampLat(latDeg - 0.9), Lon: wrapLon(lonDeg + 1.1), Height: 180_000}),
		{X: 160, Y: -1_400, Z: 8_500},
		{X: 40, Y: -320, Z: 950},
		{X: 8, Y: -95, Z: 90},
		{X: 0, Y: -42, Z: 5.5},
	}

	ascentPts := make([]nt3dcam.Vec3d, len(descentPts))
	for i := range descentPts {
		ascentPts[i] = descentPts[len(descentPts)-1-i]
	}

	descentPath, err := buildVerticalPath(enu, descentPts, descentDuration, true)
	if err != nil {
		return nil, err
	}
	ascentPath, err := buildVerticalPath(enu, ascentPts, ascentDuration, false)
	if err != nil {
		return nil, err
	}

	fl := &flight{
		enu:           enu,
		sun:           sun,
		descent:       descentPath,
		ascent:        ascentPath,
		cycleDuration: descentDuration + streetDwell + ascentDuration,
		speed:         1.0,
	}
	fl.lastState = fl.evalState()
	return fl, nil
}

func buildVerticalPath(enu nt3dgeo.ENU, pts []nt3dcam.Vec3d, dur time.Duration, descending bool) (*nt3dcam.Path, error) {
	pos := nt3dcam.PositionTrack{
		Interp: nt3dcam.InterpCatmullRomCentripetal,
		Points: pts,
	}
	heightFn := nt3dcamscene.ENUHeightFunc(enu)
	timing, err := nt3dcam.HeightTiming(pos, dur, heightFn, nt3dcam.HeightTimingOptions{
		MinHeight: 15.0,
		Segments:  96,
	})
	if err != nil {
		return nil, err
	}

	// Look slightly ahead of the central plaza tower at street level while
	// aiming toward the focus point from orbit.
	var lookSegs []nt3dcam.LookSegment
	if descending {
		lookSegs = []nt3dcam.LookSegment{
			{
				From:  0,
				Mode:  nt3dcam.LookTarget,
				Point: nt3dcam.Vec3d{X: 0, Y: 0, Z: 0},
			},
			{
				From:  dur - 4*time.Second,
				Blend: 3500 * time.Millisecond,
				Mode:  nt3dcam.LookTarget,
				Point: nt3dcam.Vec3d{X: 0, Y: 75, Z: 28},
			},
		}
	} else {
		lookSegs = []nt3dcam.LookSegment{
			{
				From:  0,
				Mode:  nt3dcam.LookTarget,
				Point: nt3dcam.Vec3d{X: 0, Y: 75, Z: 28},
			},
			{
				From:  1500 * time.Millisecond,
				Blend: 3500 * time.Millisecond,
				Mode:  nt3dcam.LookTarget,
				Point: nt3dcam.Vec3d{X: 0, Y: 0, Z: 0},
			},
		}
	}

	origin := &nt3dcam.GeoOrigin{LatDeg: enu.Origin.Lat, LonDeg: enu.Origin.Lon, AltM: enu.Origin.Height}
	prelim, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   origin,
		Duration: dur,
		Position: pos,
		Timing:   timing,
		Look:     lookSegs,
	})
	if err != nil {
		return nil, err
	}

	nearKeys, farKeys := nt3dcamscene.ScheduleENUClipPlanes(prelim, enu, nt3dcam.ClipScheduleOptions{
		NearRatio: 0.08,
		MinNear:   0.35,
	})
	var fovKeys []nt3dcam.Keyframe
	if descending {
		fovKeys = []nt3dcam.Keyframe{{T: 0, V: 42 * math.Pi / 180}, {T: dur, V: 54 * math.Pi / 180}}
	} else {
		fovKeys = []nt3dcam.Keyframe{{T: 0, V: 54 * math.Pi / 180}, {T: dur, V: 42 * math.Pi / 180}}
	}

	return nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   origin,
		Duration: dur,
		Position: pos,
		Timing:   timing,
		Look:     lookSegs,
		Lens: nt3dcam.LensTrack{
			FovY:     fovKeys,
			NearKeys: nearKeys,
			FarKeys:  farKeys,
		},
	})
}

func (f *flight) advance(dt time.Duration) {
	if dt <= 0 {
		return
	}
	scaled := time.Duration(float64(dt) * f.speed)
	f.elapsed = (f.elapsed + scaled) % f.cycleDuration
	f.lastState = f.evalState()
}

func (f *flight) evalState() nt3dcam.CameraState {
	t := f.elapsed % f.cycleDuration
	switch {
	case t < descentDuration:
		return f.descent.Eval(t)
	case t < descentDuration+streetDwell:
		return f.descent.Eval(descentDuration)
	default:
		return f.ascent.Eval(t - descentDuration - streetDwell)
	}
}

func (f *flight) look(dxDeg, dyDeg float64) {
	f.yawDeg = math.Remainder(f.yawDeg+dxDeg, 360.0)
	f.pitchDeg = max(-80.0, min(80.0, f.pitchDeg+dyDeg))
}

func (f *flight) resetLook() {
	f.yawDeg = 0
	f.pitchDeg = 0
}

func (f *flight) scaleSpeed(factor float64) {
	if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return
	}
	f.speed = max(0.15, min(6.0, f.speed*factor))
}

func (f *flight) setSpeed(v float64) {
	if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
		f.speed = max(0.15, min(6.0, v))
	}
}

func (f *flight) camera() nt3d.Camera {
	st := f.lastState
	if f.yawDeg != 0 || f.pitchDeg != 0 {
		qYaw := nt3dmath.QuatdAxisAngle(nt3dmath.Vec3d{Y: 1}, f.yawDeg*math.Pi/180.0)
		qPitch := nt3dmath.QuatdAxisAngle(nt3dmath.Vec3d{X: 1}, f.pitchDeg*math.Pi/180.0)
		st.Rot = st.Rot.Mul(qYaw.Mul(qPitch)).Normalize()
	}
	return nt3dcamscene.CameraFromState(st)
}

func (f *flight) altitudeM() float64 {
	g, err := f.enu.Geodetic(f.lastState.Pos)
	if err != nil {
		return f.lastState.Pos.Z
	}
	return max(0, g.Height)
}

func clampLat(lat float64) float64 {
	return max(-85.0, min(85.0, lat))
}

func wrapLon(lon float64) float64 {
	lon = math.Mod(lon+180.0, 360.0)
	if lon < 0 {
		lon += 360.0
	}
	return lon - 180.0
}
