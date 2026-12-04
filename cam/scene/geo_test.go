// Copyright (c) 2026 Neomantra Corp.

package nt3dcamscene

import (
	"math"
	"testing"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dcam "nimbleterminal.dev/nt3d/cam"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A single fall path authored with geodetic/ECEF waypoints high up and local
// ENU meters low down places a hand-off marker whose position through ECEF and
// through the local ENU frame coincides to well within 1 cm.
func TestTwoFrameFallMarkerCoincidesWithinOneCentimeterAtHandoff(t *testing.T) {
	focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862, Height: 0}
	enu := nt3dgeo.ENU{Origin: focus}

	// Handoff point at 1,200 m above a street corner (180 m east, -95 m north)
	// in the local ENU frame, and its exact geodetic/ECEF counterpart.
	handoffENU := nt3dmath.Vec3d{X: 180.0, Y: -95.0, Z: 1_200.0}
	handoffGeo, err := enu.Geodetic(handoffENU)
	if err != nil {
		t.Fatalf("enu.Geodetic: %v", err)
	}
	handoffECEF := handoffGeo.ECEF()

	// Author one continuous path in the local ENU float64 frame:
	// - Orbital and stratospheric waypoints authored in Geodetic / ECEF.
	// - Handoff and street-level waypoints authored directly in local ENU meters.
	points := []nt3dcam.Vec3d{
		GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: 35.0, Lon: -68.0, Height: 12_000_000}),
		GeodeticPoint(enu, nt3dgeo.Geodetic{Lat: 40.2, Lon: -73.5, Height: 250_000}),
		ECEFPoint(enu, handoffECEF),
		{X: 40.0, Y: -20.0, Z: 65.0},
		{X: 0.0, Y: -12.0, Z: 2.2},
	}

	posTrack := nt3dcam.PositionTrack{
		Interp: nt3dcam.InterpLinear,
		Points: points,
	}
	dur := 12 * time.Second
	timing, err := nt3dcam.HeightTiming(posTrack, dur, ENUHeightFunc(enu))
	if err != nil {
		t.Fatalf("HeightTiming: %v", err)
	}

	// Find exact timestamp when the path reaches the handoff knot (points[2]).
	prelim, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   &nt3dcam.GeoOrigin{LatDeg: focus.Lat, LonDeg: focus.Lon, AltM: focus.Height},
		Duration: dur,
		Position: posTrack,
		Timing:   timing,
	})
	if err != nil {
		t.Fatalf("NewPath prelim: %v", err)
	}

	// Binary search monotone descent for the timestamp matching handoffENU.
	lo, hi := time.Duration(0), dur
	for range 60 {
		mid := lo + (hi-lo)/2
		if prelim.Eval(mid).Pos.Z > handoffENU.Z {
			lo = mid
		} else {
			hi = mid
		}
	}
	handoffT := lo + (hi-lo)/2

	nearKeys, farKeys := ScheduleENUClipPlanes(prelim, enu)
	path, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Frame:    nt3dcam.FrameENU,
		Origin:   &nt3dcam.GeoOrigin{LatDeg: focus.Lat, LonDeg: focus.Lon, AltM: focus.Height},
		Duration: dur,
		Position: posTrack,
		Timing:   timing,
		Look: []nt3dcam.LookSegment{{
			Mode:  nt3dcam.LookTarget,
			Point: nt3dcam.Vec3d{X: 0, Y: 0, Z: 1.5},
		}},
		Lens: nt3dcam.LensTrack{
			NearKeys: nearKeys,
			FarKeys:  farKeys,
		},
		Markers: []nt3dcam.Marker{{Name: "handoff", T: handoffT}},
	})
	if err != nil {
		t.Fatalf("NewPath: %v", err)
	}

	// 1. Path marker evaluated in ENU vs ECEF coincides within 1 cm.
	markerState := path.Eval(path.Markers()[0].T)
	if diff := markerState.Pos.Dist(handoffENU); diff > 0.01 {
		t.Fatalf("marker ENU position %+v differs from local ENU handoff %+v by %.6f m (> 1 cm)", markerState.Pos, handoffENU, diff)
	}
	markerECEF := enu.ToECEF().Point(markerState.Pos)
	if diff := markerECEF.Dist(handoffECEF); diff > 0.01 {
		t.Fatalf("marker ECEF position %+v differs from handoff ECEF %+v by %.6f m (> 1 cm)", markerECEF, handoffECEF, diff)
	}

	// 2. Scene node placed via ECEF (enu.Place) and Scene node placed directly
	// in local ENU coincide within 1 cm at the hand-off, including in the
	// camera-relative float32 Frame produced at the marker timestamp.
	sc := nt3d.NewScene()
	boxGeom := nt3d.Geometry{
		Boxes: []nt3d.Box{{
			Min:  nt3dmath.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
			Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1},
		}},
	}

	localNode, err := sc.SetGeometry("marker-local", boxGeom)
	if err != nil {
		t.Fatalf("SetGeometry local: %v", err)
	}
	if err := sc.SetNodeOrigin(localNode, [3]float64{handoffENU.X, handoffENU.Y, handoffENU.Z}); err != nil {
		t.Fatalf("SetNodeOrigin local: %v", err)
	}

	ecefTransform := nt3dmath.Mat4d{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		handoffECEF.X, handoffECEF.Y, handoffECEF.Z, 1,
	}
	placedOrigin, placedLocal, err := enu.Place(ecefTransform)
	if err != nil {
		t.Fatalf("enu.Place: %v", err)
	}
	ecefNode, err := sc.SetGeometry("marker-ecef", boxGeom)
	if err != nil {
		t.Fatalf("SetGeometry ecef: %v", err)
	}
	if err := sc.SetNodeOrigin(ecefNode, placedOrigin); err != nil {
		t.Fatalf("SetNodeOrigin ecef: %v", err)
	}
	if err := sc.SetTransform(ecefNode, placedLocal); err != nil {
		t.Fatalf("SetTransform ecef: %v", err)
	}

	posLocal, _ := sc.NodeWorldPosition(localNode)
	posECEF, _ := sc.NodeWorldPosition(ecefNode)
	worldDiff := (nt3dmath.Vec3d{X: posLocal[0] - posECEF[0], Y: posLocal[1] - posECEF[1], Z: posLocal[2] - posECEF[2]}).Len()
	if worldDiff > 0.01 {
		t.Fatalf("Scene NodeWorldPosition mismatch between ECEF and local ENU placement: %.6f m (> 1 cm)", worldDiff)
	}

	// Step back 10 m from the marker so both marker boxes are in front of the
	// camera at the hand-off and compare their camera-relative Frame transforms.
	camAtHandoff := CameraFromState(path.Eval(handoffT - 50*time.Millisecond))
	frame, err := sc.Frame(camAtHandoff, 320, 240)
	if err != nil {
		t.Fatalf("Frame at handoff: %v", err)
	}
	var centerLocal, centerECEF nt3dmath.Vec3
	for _, d := range frame.Draws {
		switch d.Name {
		case "marker-local":
			centerLocal = d.World.Point(nt3dmath.Vec3{})
		case "marker-ecef":
			centerECEF = d.World.Point(nt3dmath.Vec3{})
		}
	}
	delta := centerLocal.Sub(centerECEF)
	frameDiff := math.Sqrt(float64(delta.Dot(delta)))
	if frameDiff > 0.01 {
		t.Fatalf("Frame float32 draw offset between ECEF and local ENU marker = %.6f m (> 1 cm)", frameDiff)
	}
}
