// Copyright (c) 2026 Neomantra Corp.

package nt3dcam

import (
	"math"
	"testing"
	"time"
)

// Static Near/Far clip planes keep working unchanged, while NearKeys and
// FarKeys interpolate along the timeline and reject invalid or crossed ranges.
func TestKeyedClipPlanesAndStaticCompatibility(t *testing.T) {
	// 1. Static Near/Far unchanged.
	staticCfg := PathConfig{
		Duration: 4 * time.Second,
		Position: PositionTrack{
			Interp: InterpLinear,
			Points: []Vec3d{{Z: 100}, {Z: 10}},
		},
		Lens: LensTrack{Near: 0.5, Far: 5000},
	}
	pStatic, err := NewPath(staticCfg)
	if err != nil {
		t.Fatalf("NewPath static: %v", err)
	}
	st := pStatic.Eval(2 * time.Second)
	if st.Near != 0.5 || st.Far != 5000 {
		t.Fatalf("static Near/Far = (%g, %g), want (0.5, 5000)", st.Near, st.Far)
	}

	// 2. Keyed NearKeys and FarKeys.
	keyedCfg := PathConfig{
		Duration: 10 * time.Second,
		Position: PositionTrack{
			Interp: InterpLinear,
			Points: []Vec3d{{Z: 100_000}, {Z: 10}},
		},
		Lens: LensTrack{
			NearKeys: []Keyframe{
				{T: 0, V: 10_000},
				{T: 10 * time.Second, V: 0.5},
			},
			FarKeys: []Keyframe{
				{T: 0, V: 2_000_000},
				{T: 10 * time.Second, V: 20_000},
			},
		},
	}
	pKeyed, err := NewPath(keyedCfg)
	if err != nil {
		t.Fatalf("NewPath keyed: %v", err)
	}
	if s0 := pKeyed.Eval(0); s0.Near != 10_000 || s0.Far != 2_000_000 {
		t.Fatalf("Eval(0) = (%g, %g), want (10000, 2000000)", s0.Near, s0.Far)
	}
	if sMid := pKeyed.Eval(5 * time.Second); math.Abs(sMid.Near-5000.25) > 1e-6 || math.Abs(sMid.Far-1_010_000) > 1e-3 {
		t.Fatalf("Eval(5s) = (%g, %g), want (5000.25, 1010000)", sMid.Near, sMid.Far)
	}
	if sEnd := pKeyed.Eval(10 * time.Second); sEnd.Near != 0.5 || sEnd.Far != 20_000 {
		t.Fatalf("Eval(10s) = (%g, %g), want (0.5, 20000)", sEnd.Near, sEnd.Far)
	}

	// 3. Reject setting both scalar Near and NearKeys, non-positive values, and Far <= Near.
	bothNear := keyedCfg
	bothNear.Lens.Near = 1.0
	if _, err := NewPath(bothNear); err == nil {
		t.Fatal("expected error when both Near and NearKeys are set")
	}

	bothFar := keyedCfg
	bothFar.Lens.Far = 50_000
	if _, err := NewPath(bothFar); err == nil {
		t.Fatal("expected error when both Far and FarKeys are set")
	}

	nonPositive := keyedCfg
	nonPositive.Lens.NearKeys = []Keyframe{{T: 0, V: 0}}
	if _, err := NewPath(nonPositive); err == nil {
		t.Fatal("expected error for zero NearKeys value")
	}

	crossed := keyedCfg
	crossed.Lens.FarKeys = []Keyframe{
		{T: 0, V: 2_000_000},
		{T: 10 * time.Second, V: 0.25}, // < NearKeys (0.5) at 10s!
	}
	if _, err := NewPath(crossed); err == nil {
		t.Fatal("expected error when FarKeys crosses <= NearKeys")
	}
}

// ScheduleClipPlanes schedules Near and Far from height above the planet so
// Depth32Float [0, 1] precision holds from orbit (12,000 km) down to street
// level (2 m) without clipping the nadir surface or the horizon.
func TestScheduleClipPlanesMaintainsDepthPrecisionFromOrbitToStreet(t *testing.T) {
	const R = 6_378_137.0
	heightAt := func(p Vec3d) float64 { return p.Z }

	pos := PositionTrack{
		Interp: InterpLinear,
		Points: []Vec3d{
			{Z: 12_000_000},
			{Z: 100_000},
			{Z: 1_000},
			{Z: 2.0},
		},
	}
	dur := 12 * time.Second
	timing, err := HeightTiming(pos, dur, heightAt)
	if err != nil {
		t.Fatalf("HeightTiming: %v", err)
	}

	basePath, err := NewPath(PathConfig{
		Duration: dur,
		Position: pos,
		Timing:   timing,
	})
	if err != nil {
		t.Fatalf("NewPath base: %v", err)
	}

	nearKeys, farKeys := ScheduleClipPlanes(basePath, heightAt)
	fullPath, err := NewPath(PathConfig{
		Duration: dur,
		Position: pos,
		Timing:   timing,
		Lens: LensTrack{
			NearKeys: nearKeys,
			FarKeys:  farKeys,
		},
	})
	if err != nil {
		t.Fatalf("NewPath scheduled: %v", err)
	}

	// Sample 240 instants across the entire fall: Near must never clip the
	// surface directly beneath (Near <= 0.5 * h when h >= 1 m), Far must always
	// reach past the geometric horizon, and Depth32Float quantum must stay tight.
	const float32MantissaStep = 1.0 / (1 << 23)
	for i := 0; i <= 240; i++ {
		ts := time.Duration(float64(dur) * float64(i) / 240.0)
		st := fullPath.Eval(ts)
		h := st.Pos.Z
		if !(st.Near > 0 && st.Far > st.Near) {
			t.Fatalf("t=%v (h=%.2f m): invalid clip planes near=%g far=%g", ts, h, st.Near, st.Far)
		}
		if h >= 1.0 && st.Near > 0.5*h {
			t.Fatalf("t=%v (h=%.2f m): Near=%g clips nadir surface (< %.2f m)", ts, h, st.Near, 0.5*h)
		}
		horizon := math.Sqrt(math.Max(0, h*(2*R+h)))
		if st.Far < horizon {
			t.Fatalf("t=%v (h=%.2f m): Far=%g clips geometric horizon=%g", ts, h, st.Far, horizon)
		}
	}

	// Check Depth32Float [0, 1] worst-case resolution Δz ≈ (z² / near) * 2^-23
	// at orbit, at the 1 km hand-off, and at street level.
	orbit := fullPath.Eval(0)
	limbZ := math.Sqrt(orbit.Pos.Z * (2*R + orbit.Pos.Z))
	orbitStep := (limbZ * limbZ / orbit.Near) * float32MantissaStep
	if orbitStep > 100.0 {
		t.Fatalf("orbit limb depth step = %.2f m (near=%g, limb=%g), want <= 100 m", orbitStep, orbit.Near, limbZ)
	}

	// Find timestamp closest to h = 1000 m.
	var handoffState CameraState
	bestDiff := math.Inf(1)
	for i := 0; i <= 1000; i++ {
		ts := time.Duration(float64(dur) * float64(i) / 1000.0)
		st := fullPath.Eval(ts)
		if d := math.Abs(st.Pos.Z - 1000.0); d < bestDiff {
			bestDiff = d
			handoffState = st
		}
	}
	handoffStep := (1000.0 * 1000.0 / handoffState.Near) * float32MantissaStep
	if handoffStep > 0.005 {
		t.Fatalf("1 km hand-off nadir depth step = %.6f m (near=%g), want <= 5 mm", handoffStep, handoffState.Near)
	}

	street := fullPath.Eval(dur)
	streetStep100m := (100.0 * 100.0 / street.Near) * float32MantissaStep
	if streetStep100m > 0.01 {
		t.Fatalf("street 100 m depth step = %.6f m (near=%g), want <= 1 cm", streetStep100m, street.Near)
	}
}

// HeightTiming makes speed along the curve proportional to height above the
// ground, producing an exponential height profile where equal time steps cover
// equal height ratios instead of crawling at the top and slamming at the bottom.
func TestHeightTimingDescentSpeedProportionalToHeight(t *testing.T) {
	pos := PositionTrack{
		Interp: InterpLinear,
		Points: []Vec3d{
			{Z: 10_000_000}, // 10,000 km
			{Z: 10.0},       // 10 m
		},
	}
	dur := 12 * time.Second
	heightAt := func(p Vec3d) float64 { return p.Z }

	tt, err := HeightTiming(pos, dur, heightAt, HeightTimingOptions{MinHeight: 10.0})
	if err != nil {
		t.Fatalf("HeightTiming: %v", err)
	}
	p, err := NewPath(PathConfig{
		Duration: dur,
		Position: pos,
		Timing:   tt,
	})
	if err != nil {
		t.Fatalf("NewPath: %v", err)
	}

	// Over 6 orders of magnitude (10^7 m -> 10^1 m) in 12 seconds, every 2-second
	// interval must drop height by a factor of 10 (within 3% tolerance).
	for sec := 0; sec < 12; sec += 2 {
		h0 := p.Eval(time.Duration(sec) * time.Second).Pos.Z
		h1 := p.Eval(time.Duration(sec+2) * time.Second).Pos.Z
		ratio := h0 / h1
		if math.Abs(ratio-10.0) > 0.3 {
			t.Fatalf("height ratio over [%ds, %ds] = %.4f (%.1f m -> %.1f m), want ~10.0", sec, sec+2, ratio, h0, h1)
		}
	}
}

// ClipPlanesForHeight always produces finite 0 < near < far even when options
// or height carry NaN, Inf, or near-MaxFloat64 magnitudes.
func TestClipPlanesForHeightStaysFiniteOnExtremeOptions(t *testing.T) {
	cases := []struct {
		h    float64
		opts ClipScheduleOptions
	}{
		{0, ClipScheduleOptions{PlanetRadius: math.Inf(1), AtmosphereHeight: 0.25, NearRatio: 0.25}},
		{1e200, ClipScheduleOptions{PlanetRadius: 1e200, AtmosphereHeight: 1e200, HorizonMargin: math.Inf(1)}},
		{math.NaN(), ClipScheduleOptions{MinNear: math.Inf(1), MaxNear: math.NaN(), MinFar: math.Inf(1)}},
		{1e300, ClipScheduleOptions{MinNear: 1e300, MaxNear: 1e305, MinFar: 1e307, HorizonMargin: 1e10}},
	}
	for i, tc := range cases {
		near, far := ClipPlanesForHeight(tc.h, tc.opts)
		if math.IsNaN(near) || math.IsNaN(far) || math.IsInf(near, 0) || math.IsInf(far, 0) || !(near > 0) || !(far > near) {
			t.Fatalf("case %d: ClipPlanesForHeight(%g, %+v) = (%g, %g), want finite 0 < near < far", i, tc.h, tc.opts, near, far)
		}
	}

	// Waypoints whose squared distance would overflow float64 to +Inf/NaN are
	// refused by NewPath rather than evaluating to NaN positions.
	_, err := NewPath(PathConfig{
		Duration: time.Second,
		Position: PositionTrack{Points: []Vec3d{{}, {Y: 1e160}}},
	})
	if err == nil {
		t.Fatal("NewPath accepted 1e160 waypoint that overflows float64 arc length")
	}
}
