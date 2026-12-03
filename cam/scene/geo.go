// Copyright (c) 2026 Neomantra Corp.

package nt3dcamscene

import (
	nt3dcam "nimbleterminal.dev/nt3d/cam"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// GeodeticPoint converts a WGS84 geodetic position (lat, lon, height) in
// float64 into local East-North-Up meters in enu, so orbital waypoints given in
// latitude/longitude/height and street waypoints given in local ENU meters
// compose in one camera path without float32 rounding.
func GeodeticPoint(enu nt3dgeo.ENU, g nt3dgeo.Geodetic) nt3dcam.Vec3d {
	return enu.Point(g)
}

// ECEFPoint converts an Earth-centered Earth-fixed (ECEF) meter position into
// local East-North-Up meters in enu in float64.
func ECEFPoint(enu nt3dgeo.ENU, ecef nt3dmath.Vec3d) nt3dcam.Vec3d {
	return enu.FromECEF().Point(ecef)
}

// ENUHeightFunc returns a height callback reporting exact WGS84 ellipsoidal
// height in meters for any point along a camera path authored in enu, ready to
// pass to nt3dcam.HeightTiming or nt3dcam.ScheduleClipPlanes.
func ENUHeightFunc(enu nt3dgeo.ENU) func(nt3dcam.Vec3d) float64 {
	toECEF := enu.ToECEF()
	return func(p nt3dcam.Vec3d) float64 {
		g, err := nt3dgeo.FromECEF(toECEF.Point(p))
		if err != nil {
			return p.Z
		}
		return g.Height
	}
}

// ScheduleENUClipPlanes schedules (NearKeys, FarKeys) along p using exact WGS84
// ellipsoidal height in enu.
func ScheduleENUClipPlanes(p *nt3dcam.Path, enu nt3dgeo.ENU, opts ...nt3dcam.ClipScheduleOptions) (nearKeys, farKeys []nt3dcam.Keyframe) {
	return nt3dcam.ScheduleClipPlanes(p, ENUHeightFunc(enu), opts...)
}
