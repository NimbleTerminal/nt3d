// Copyright (c) 2026 Neomantra Corp.

package nt3dframes

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	nt3dcurve "nimbleterminal.dev/nt3d/cam/curve"
)

func TestFromBasisAndLookRotationRoundTrip(t *testing.T) {
	dirs := []nt3dcurve.Vec3{
		{X: 0, Y: 1, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: 1},  // straight up (collinear with +Z worldUp!)
		{X: 0, Y: 0, Z: -1}, // straight down (collinear with +Z worldUp!)
		{X: 1, Y: 2, Z: -0.5},
		{X: -3, Y: -1, Z: 4},
	}
	worldUp := nt3dcurve.Vec3{Z: 1}
	for _, d := range dirs {
		q := LookRotation(d, worldUp)
		if math.Abs(q.Norm()-1) > 1e-14 {
			t.Fatalf("non-unit quaternion norm %g for dir %+v", q.Norm(), d)
		}
		r, u, f := q.Basis()
		wantF := d.Normalize()
		if f.Sub(wantF).Len() > 1e-12 {
			t.Fatalf("forward mismatch: got %+v, want %+v", f, wantF)
		}
		if math.Abs(r.Dot(u)) > 1e-12 || math.Abs(r.Dot(f)) > 1e-12 || math.Abs(u.Dot(f)) > 1e-12 {
			t.Fatalf("non-orthogonal basis for %+v", d)
		}
		// Verify right-handed camera basis: R × U == -F (local +Z).
		if r.Cross(u).Sub(f.Scale(-1)).Len() > 1e-12 {
			t.Fatalf("left-handed basis for %+v", d)
		}
	}
}

func TestParallelTransportNoFlipOnSCurveAndHelix(t *testing.T) {
	// 1. Planar S-curve in XY (inflection point in the middle where Frenet flips 180 deg).
	sPts := []nt3dcurve.Vec3{
		{X: 0, Y: 0, Z: 2},
		{X: 3, Y: 4, Z: 2},
		{X: 6, Y: 4, Z: 2},
		{X: 9, Y: 0, Z: 2},
		{X: 12, Y: 0, Z: 2},
		{X: 15, Y: 4, Z: 2},
	}
	spans, err := nt3dcurve.BuildCatmullRomCentripetal(sPts, false)
	if err != nil {
		t.Fatal(err)
	}
	lut := nt3dcurve.NewLUT(spans, 32, false)
	pt := NewParallelTransport(lut, nt3dcurve.Vec3{Z: 1})

	var prevR, prevU, prevF nt3dcurve.Vec3
	const N = 200
	for i := 0; i <= N; i++ {
		s := float64(i) / N
		q := pt.Eval(s, false)
		if math.Abs(q.Norm()-1) > 1e-13 {
			t.Fatalf("S-curve s=%g: non-unit quat norm=%g", s, q.Norm())
		}
		r, u, f := q.Basis()
		if math.Abs(u.Z-1) > 1e-12 {
			t.Fatalf("planar XY S-curve must preserve +Z up everywhere, got %+v at s=%g", u, s)
		}
		if i > 0 {
			if u.Dot(prevU) < 0.99 || r.Dot(prevR) < 0.95 || f.Dot(prevF) < 0.90 {
				t.Fatalf("frame discontinuity at s=%g", s)
			}
		}
		prevR, prevU, prevF = r, u, f
	}

	// 2. 3D Helix with vertical climb and continuous torsion.
	helixPts := make([]nt3dcurve.Vec3, 25)
	for i := range helixPts {
		ang := float64(i) * (2 * math.Pi / 8)
		helixPts[i] = nt3dcurve.Vec3{
			X: 5 * math.Cos(ang),
			Y: 5 * math.Sin(ang),
			Z: float64(i) * 0.8,
		}
	}
	hSpans, err := nt3dcurve.BuildCatmullRomCentripetal(helixPts, false)
	if err != nil {
		t.Fatal(err)
	}
	hLUT := nt3dcurve.NewLUT(hSpans, 32, false)
	hPT := NewParallelTransport(hLUT, nt3dcurve.Vec3{Z: 1})

	for i := 0; i <= 400; i++ {
		s := float64(i) / 400.0
		q := hPT.Eval(s, false)
		if math.Abs(q.Norm()-1) > 1e-13 {
			t.Fatalf("helix s=%g: non-unit quat norm=%g", s, q.Norm())
		}
		r, u, f := q.Basis()
		if math.Abs(r.Dot(u)) > 1e-12 || math.Abs(u.Dot(f)) > 1e-12 {
			t.Fatalf("helix s=%g: non-orthogonal frame", s)
		}
		if i > 0 && u.Dot(prevU) < 0.98 {
			t.Fatalf("helix frame jump at s=%g: dot=%g", s, u.Dot(prevU))
		}
		prevU = u
	}
}

func TestQuatTrackSquadSmoothnessAndUnitNorm(t *testing.T) {
	keys := []Key{
		{T: 0, Q: AxisAngle(nt3dcurve.Vec3{Z: 1}, 0)},
		{T: time.Second, Q: AxisAngle(nt3dcurve.Vec3{Z: 1}, 0.7)},
		{T: 2 * time.Second, Q: AxisAngle(nt3dcurve.Vec3{X: 1}, 0.5).Mul(AxisAngle(nt3dcurve.Vec3{Z: 1}, 1.2))},
		{T: 3 * time.Second, Q: AxisAngle(nt3dcurve.Vec3{Y: 1}, -0.4).Mul(AxisAngle(nt3dcurve.Vec3{Z: 1}, 1.6))},
	}
	squadTrack, err := NewTrack(keys, true)
	if err != nil {
		t.Fatal(err)
	}
	// Check exact keyframe pass-through (up to double-cover sign) and unit length everywhere.
	for _, k := range keys {
		got := squadTrack.Eval(k.T)
		if math.Abs(math.Abs(got.Dot(k.Q))-1) > 1e-12 {
			t.Fatalf("squad missed keyframe at %v: got %+v, want %+v", k.T, got, k.Q)
		}
	}
	// Check C1 angular velocity continuity across t = 1s interior keyframe.
	dt := time.Microsecond * 100
	qBefore := squadTrack.Eval(time.Second - dt)
	qAt := squadTrack.Eval(time.Second)
	qAfter := squadTrack.Eval(time.Second + dt)
	wLeft := quatLog(qBefore.Conj().Mul(qAt))
	wRight := quatLog(qAt.Conj().Mul(qAfter))
	if wLeft.Sub(wRight).Len() > 1e-4 {
		t.Fatalf("squad angular velocity discontinuous across keyframe: left=%+v right=%+v", wLeft, wRight)
	}
}

// The frames of a closed curve end as they began, so that a camera flying it
// again and again never snaps. Carried around a loop that climbs and dives, an
// up vector comes back turned (by 27 degrees on the first of these); that
// angle is spread over the loop, and no step takes more than its share.
func TestFramesOfAClosedCurveMeet(t *testing.T) {
	climbAndDive := []nt3dcurve.Vec3{{X: 1000, Z: 100}, {X: 300, Y: 800, Z: 700}, {X: -1000, Z: 150}, {X: -200, Y: -900, Z: 800}}
	eight := []nt3dcurve.Vec3{
		{X: 1000, Z: 200}, {X: 500, Y: 300, Z: 500}, {Z: 250}, {X: -500, Y: -300, Z: 500},
		{X: -1000, Z: 200}, {X: -500, Y: 300, Z: 400}, {Z: 700}, {X: 500, Y: -300, Z: 300},
	}
	type build func([]nt3dcurve.Vec3, bool) ([]nt3dcurve.CubicSpan, error)
	for name, tc := range map[string]struct {
		build build
		pts   []nt3dcurve.Vec3
	}{
		"climb and dive":         {nt3dcurve.BuildCatmullRomCentripetal, climbAndDive},
		"figure eight":           {nt3dcurve.BuildCatmullRomCentripetal, eight},
		"B-spline":               {nt3dcurve.BuildBSpline, climbAndDive},
		"straight, with corners": {nt3dcurve.BuildLinear, climbAndDive},
		"a spur out and back": {nt3dcurve.BuildLinear, append(
			[]nt3dcurve.Vec3{climbAndDive[0], {X: 1500, Y: 400, Z: 900}}, climbAndDive...)},
		"about-face at the seam": {nt3dcurve.BuildLinear, append(
			[]nt3dcurve.Vec3{{X: 1500, Y: 400, Z: 900}}, append(climbAndDive[:4:4], climbAndDive[0])...)},
	} {
		spans, err := tc.build(tc.pts, true)
		if err != nil {
			t.Fatal(err)
		}
		pt := NewParallelTransport(nt3dcurve.NewLUT(spans, 128, true), nt3dcurve.Vec3{Z: 1})

		const n = 2000
		worst, at := 0.0, 0
		_, prevU, prevF := pt.FrameBasis(0, false)
		for i := 1; i <= n+1; i++ {
			s := float64(i) / n
			if i > n {
				s = 0 // Around again.
			}
			_, u, f := pt.FrameBasis(s, false)
			carried := transportUp(prevU, prevF, f)
			if twist := math.Abs(math.Asin(carried.Cross(u).Dot(f))) * 180 / math.Pi; twist > worst {
				worst, at = twist, i
			}
			prevU, prevF = u, f
		}
		if worst > 0.05 {
			t.Errorf("%s: rolls %.3f degrees in step %d of %d, want at most 0.05", name, worst, at, n+1)
		}
	}
}

// A camera that flies a curve out and straight back turns about without
// rolling: its horizon is as level on the way back as on the way out. The
// tangents on either side of the turn are opposite but for rounding, which
// used to choose the axis the up vector was turned around.
func TestOutAndBackStaysLevel(t *testing.T) {
	for i := range 40 {
		a := nt3dcurve.Vec3{X: 10, Y: float64(i), Z: 2}
		b := nt3dcurve.Vec3{X: -37 * math.Cos(float64(i)), Y: 53 * math.Sin(float64(i)), Z: 9.7}
		spans, err := nt3dcurve.BuildCatmullRomCentripetal([]nt3dcurve.Vec3{a, b, a}, false)
		if err != nil {
			t.Fatal(err)
		}
		pt := NewParallelTransport(nt3dcurve.NewLUT(spans, 0, false), nt3dcurve.Vec3{Z: 1})
		for _, s := range []float64{0.25, 0.75} {
			if right, _, _ := pt.FrameBasis(s, false); math.Abs(right.Z) > 1e-6 {
				t.Errorf("from %v to %v and back: right is %v at s=%g, want it level", a, b, right, s)
			}
		}
	}
}

// Turning through rotation keyframes, a camera has the same angular velocity
// on both sides of each, however unevenly they are spaced in time. Evenly
// spaced keyframes used to be the only ones for which that held.
func TestSquadIsSmoothAcrossUnevenKeyframes(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 200 {
		keys := make([]Key, 6)
		at := time.Duration(0)
		for i := range keys {
			axis := nt3dcurve.Vec3{X: r.Float64() - 0.5, Y: r.Float64() - 0.5, Z: r.Float64() - 0.5}.Normalize()
			keys[i] = Key{T: at, Q: AxisAngle(axis, 1.5*r.Float64())}
			at += time.Duration((0.2 + 5*r.Float64()) * float64(time.Second))
		}
		track, err := NewTrack(keys, true)
		if err != nil {
			t.Fatal(err)
		}
		const dt = time.Microsecond
		velocity := func(from time.Duration) nt3dcurve.Vec3 { // In radians a second.
			return quatLog(track.Eval(from).Conj().Mul(track.Eval(from + dt))).Scale(2 / dt.Seconds())
		}
		for i, k := range keys[1 : len(keys)-1] {
			before, after := velocity(k.T-dt), velocity(k.T)
			if before.Sub(after).Len() > 1e-3 {
				t.Fatalf("at keyframe %d, %v after the last and %v before the next, the velocity goes from %.4f to %.4f rad/s",
					i+1, k.T-keys[i].T, keys[i+2].T-k.T, before, after)
			}
		}
	}
}

// Level frames keep the horizon level wherever the curve is more than 15
// degrees from straight up or down. Closer than that a level camera would spin,
// so it rolls from the level it left to the one it comes back to, the shorter
// way: no step snaps, not where a closed curve begins again either.
func TestLevelFrames(t *testing.T) {
	over := func(drift float64) (pts []nt3dcurve.Vec3) { // Along, up and over in a full circle, and on.
		pts = append(pts, nt3dcurve.Vec3{X: -60}, nt3dcurve.Vec3{X: -30})
		for i := range 9 {
			sin, cos := math.Sincos(float64(i) * math.Pi / 4)
			pts = append(pts, nt3dcurve.Vec3{X: 30 * sin, Y: drift * float64(i), Z: 30 - 30*cos})
		}
		return append(pts, nt3dcurve.Vec3{X: 30, Y: 8 * drift}, nt3dcurve.Vec3{X: 60, Y: 8 * drift})
	}
	ring := func(from int) (pts []nt3dcurve.Vec3) { // A standing circle, entered anywhere.
		for i := range 8 {
			sin, cos := math.Sincos(float64(from+i) * math.Pi / 4)
			pts = append(pts, nt3dcurve.Vec3{X: 30 * sin, Y: 3 * cos * sin, Z: -30 * cos})
		}
		return pts
	}
	hills := []nt3dcurve.Vec3{{X: 1000, Z: 100}, {X: 300, Y: 800, Z: 500}, {X: -1000, Z: 150}, {X: -200, Y: -900, Z: 600}}
	pole := func(off nt3dcurve.Vec3) []nt3dcurve.Vec3 { // Up one, down again, and off.
		return []nt3dcurve.Vec3{{X: -40}, {}, {Z: 30}, {Z: 60}, {Z: 30}, {}, off}
	}

	for name, tc := range map[string]struct {
		pts    []nt3dcurve.Vec3
		closed bool
		steep  bool // Comes within 15 degrees of the vertical.
	}{
		"hills, closed":                  {pts: hills, closed: true},
		"hills, open":                    {pts: hills},
		"over the top":                   {pts: over(0), steep: true},
		"over the top, drifting":         {pts: over(4), steep: true},
		"a standing circle":              {pts: ring(0), closed: true, steep: true},
		"a circle that begins going up":  {pts: ring(2), closed: true, steep: true},
		"a circle that begins near that": {pts: ring(3), closed: true, steep: true},
		"up a pole and back":             {pts: pole(nt3dcurve.Vec3{X: -40}), steep: true},
		"up a pole and off to the right": {pts: pole(nt3dcurve.Vec3{X: 10, Y: -40}), steep: true},
		"up a pole and off to the left":  {pts: pole(nt3dcurve.Vec3{X: 10, Y: 40}), steep: true},
	} {
		spans, err := nt3dcurve.BuildCatmullRomCentripetal(tc.pts, tc.closed)
		if err != nil {
			t.Fatal(err)
		}
		level := NewLevel(NewParallelTransport(nt3dcurve.NewLUT(spans, 128, tc.closed), nt3dcurve.Vec3{Z: 1}))

		const n = 6000
		steps := make([]float64, 0, n+2)
		for i := range n + 1 {
			steps = append(steps, float64(i)/n)
		}
		if tc.closed {
			steps = append(steps, 0) // Around again.
		}
		steep, rolled := false, 0.0
		_, prevU, prevF := level.FrameBasis(0, false)
		for i, s := range steps {
			right, up, f := level.FrameBasis(s, false)
			if math.Abs(f.Z) > math.Cos(15*math.Pi/180) {
				steep = true
			} else if math.Abs(f.Z) < math.Cos(16*math.Pi/180) && (math.Abs(right.Z) > 1e-9 || up.Z <= 0) {
				t.Errorf("%s: at s=%g, going %v, right is %v and up is %v, want them level", name, s, f, right, up)
				break
			}
			carried := transportUp(prevU, prevF, f)
			if prevF.Dot(f) < -0.999 { // Turned about, which keeps the up vector.
				carried = prevU
			}
			twist := math.Acos(max(-1, min(1, carried.Dot(up)))) * 180 / math.Pi
			if twist > 2 {
				t.Errorf("%s: rolls %.1f degrees in the step to s=%g (%d of %d)", name, twist, s, i, len(steps))
				break
			}
			prevU, prevF = up, f
			if rolled += twist; math.Abs(f.Z) < math.Cos(15*math.Pi/180) {
				rolled = 0
			} else if rolled > 185 { // Half a turn, and what closing a curve adds.
				t.Errorf("%s: rolls %.0f degrees up to s=%g, which is the longer way", name, rolled, s)
				break
			}

			backRight, backUp, back := level.FrameBasis(s, true)
			if back.Add(f).Len() > 1e-12 || backUp.Sub(up).Len() > 1e-9 || backRight.Add(right).Len() > 1e-9 {
				t.Errorf("%s: at s=%g, facing back turns up from %v to %v", name, s, up, backUp)
				break
			}
		}
		if steep != tc.steep {
			t.Errorf("%s: the curve comes near the vertical: %v, want %v, or this tests something else", name, steep, tc.steep)
		}
	}
}

// Where a closed curve begins makes no difference to its level frames, not even
// on a stretch too steep to be level.
func TestLevelFramesDoNotDependOnTheStart(t *testing.T) {
	pts := []nt3dcurve.Vec3{{X: 30}, {X: 25, Y: 5, Z: 25}, {Y: 8, Z: 35}, {X: -28, Y: -3, Z: 10}, {X: -10, Y: -6, Z: -30}, {X: 20, Y: 2, Z: -25}}
	build := func(from int) (*nt3dcurve.LUT, *Level) {
		spans, err := nt3dcurve.BuildCatmullRomCentripetal(append(pts[from:len(pts):len(pts)], pts[:from]...), true)
		if err != nil {
			t.Fatal(err)
		}
		lut := nt3dcurve.NewLUT(spans, 128, true)
		return lut, NewLevel(NewParallelTransport(lut, nt3dcurve.Vec3{Z: 1}))
	}
	lut, level := build(0)
	if _, start := lut.Eval(0); start.Z < math.Cos(15*math.Pi/180) {
		t.Fatalf("the curve begins going %v, want nearly up, or this tests something else", start)
	}
	for from := 1; from < len(pts); from++ {
		_, other := build(from)
		for i := range 500 {
			s := float64(i) / 500
			got, want := other.Eval(math.Mod(s+1-lut.SpanStart(from), 1), false), level.Eval(s, false)
			if angle := 2 * math.Acos(min(1, math.Abs(got.Dot(want)))); angle > 1e-4 { // Interpolating the samples is that good.
				t.Fatalf("beginning at point %d the frame at s=%g is turned by %.3f degrees", from, s, angle*180/math.Pi)
			}
		}
	}
}

// On a curve that is steep from end to end no level is left or come back to,
// and the frames are the transported ones.
func TestLevelFramesOnAVerticalCurve(t *testing.T) {
	for _, closed := range []bool{false, true} {
		spans, err := nt3dcurve.BuildLinear([]nt3dcurve.Vec3{{}, {X: 1, Z: 50}, {Z: 100}}, closed)
		if err != nil {
			t.Fatal(err)
		}
		carried := NewParallelTransport(nt3dcurve.NewLUT(spans, 0, closed), nt3dcurve.Vec3{Z: 1})
		level := NewLevel(carried)
		for s := 0.0; s <= 1; s += 0.01 {
			if got, want := level.Eval(s, false), carried.Eval(s, false); 1-math.Abs(got.Dot(want)) > 1e-12 {
				t.Fatalf("closed %v: at s=%g the level frame is %v, want the transported %v", closed, s, got, want)
			}
		}
	}
}
