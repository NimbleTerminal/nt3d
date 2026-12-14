// Copyright (c) 2026 Neomantra Corp.

package nt3dcam

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	nt3dcurve "nimbleterminal.dev/nt3d/cam/curve"
)

const (
	defaultPlanetRadius     = 6_378_137.0
	defaultAtmosphereHeight = 160_000.0
	defaultNearRatio        = 0.10
	defaultMinNear          = 0.25
	defaultMaxNear          = 1_000_000.0
	defaultMinFar           = 15_000.0
	defaultHorizonMargin    = 1.35
	defaultClipSamples      = 64

	defaultMinTimingHeight = 10.0
	defaultTimingSegments  = 64
	defaultTimingQuadSteps = 2048
)

// HeightTimingOptions configures HeightTiming. Zero fields select defaults.
type HeightTimingOptions struct {
	// MinHeight floors the height (in meters) used in ds/dt ∝ max(h(s), MinHeight)
	// so paths reaching street level (h -> 0) stay finite and smooth. Zero
	// defaults to 10 m.
	MinHeight float64
	// Segments is the number of equal-time TimingSegments emitted across
	// [0, duration]. Zero defaults to 64.
	Segments int
	// SamplesPerSpan sets the curve arc-length table density per span when
	// compiling pos. Zero defaults to 32.
	SamplesPerSpan int
}

// HeightTiming builds a TimingTrack over [0, duration] whose speed along pos is
// proportional to height above the ground (ds/dt ∝ max(heightAt(P(s)), MinHeight)).
// A descent from orbit to street level then covers equal altitude ratios in
// equal times instead of crawling high up and slamming near the ground.
func HeightTiming(pos PositionTrack, duration time.Duration, heightAt func(Vec3d) float64, opts ...HeightTimingOptions) (TimingTrack, error) {
	if duration <= 0 {
		return TimingTrack{}, fmt.Errorf("nt3dcam: HeightTiming requires positive duration, got %v", duration)
	}
	if heightAt == nil {
		return TimingTrack{}, errors.New("nt3dcam: HeightTiming requires non-nil heightAt")
	}
	var o HeightTimingOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	minH := o.MinHeight
	if !(minH > 0) {
		minH = defaultMinTimingHeight
	}
	if math.IsNaN(minH) || math.IsInf(minH, 0) {
		return TimingTrack{}, fmt.Errorf("nt3dcam: invalid MinHeight %g", o.MinHeight)
	}
	nSegs := o.Segments
	if nSegs <= 0 {
		nSegs = defaultTimingSegments
	}

	spans, err := compilePosition(pos)
	if err != nil {
		return TimingTrack{}, err
	}
	lut := nt3dcurve.NewLUT(spans, o.SamplesPerSpan, pos.Closed)

	const baseIntervals = 256
	evalWeight := func(s float64) (float64, error) {
		p, _ := lut.Eval(s)
		h := heightAt(p)
		if math.IsNaN(h) || math.IsInf(h, 0) {
			return 0, fmt.Errorf("nt3dcam: non-finite height %g at s=%g", h, s)
		}
		return 1.0 / math.Max(minH, h), nil
	}

	type quadKnot struct {
		s     float64
		accum float64
	}
	knots := make([]quadKnot, 0, 1024)
	knots = append(knots, quadKnot{s: 0, accum: 0})
	var totalW float64

	var integrate func(a, b, wa, wm, wb float64, depth int) error
	integrate = func(a, b, wa, wm, wb float64, depth int) error {
		mid := 0.5 * (a + b)
		lm := 0.5 * (a + mid)
		rm := 0.5 * (mid + b)
		wlm, err := evalWeight(lm)
		if err != nil {
			return err
		}
		wrm, err := evalWeight(rm)
		if err != nil {
			return err
		}
		whole := (b - a) / 6.0 * (wa + 4*wm + wb)
		left := (mid - a) / 6.0 * (wa + 4*wlm + wm)
		right := (b - mid) / 6.0 * (wm + 4*wrm + wb)
		loW := min(wa, min(wm, wb))
		hiW := max(wa, max(wm, wb))
		if depth < 32 && (hiW > loW*1.05 || math.Abs(left+right-whole) > 1e-9*math.Max(1e-30, left+right)) {
			if err := integrate(a, mid, wa, wlm, wm, depth+1); err != nil {
				return err
			}
			return integrate(mid, b, wm, wrm, wb, depth+1)
		}
		totalW += left
		knots = append(knots, quadKnot{s: mid, accum: totalW})
		totalW += right
		knots = append(knots, quadKnot{s: b, accum: totalW})
		return nil
	}

	wPrev, err := evalWeight(0)
	if err != nil {
		return TimingTrack{}, err
	}
	for i := range baseIntervals {
		a := float64(i) / float64(baseIntervals)
		b := float64(i+1) / float64(baseIntervals)
		wm, err := evalWeight(0.5 * (a + b))
		if err != nil {
			return TimingTrack{}, err
		}
		wb, err := evalWeight(b)
		if err != nil {
			return TimingTrack{}, err
		}
		if err := integrate(a, b, wPrev, wm, wb, 0); err != nil {
			return TimingTrack{}, err
		}
		wPrev = wb
	}
	if !(totalW > 0) || math.IsNaN(totalW) || math.IsInf(totalW, 0) {
		return TimingTrack{}, errors.New("nt3dcam: degenerate height integral")
	}

	// Invert W(s) at equal time fractions i / nSegs so segments stay dense in
	// time across every altitude decade.
	segs := make([]TimingSegment, nSegs)
	var emittedT time.Duration
	for i := 1; i <= nSegs; i++ {
		targetT := time.Duration(math.Round(float64(duration) * float64(i) / float64(nSegs)))
		if i == nSegs {
			targetT = duration
		}
		over := targetT - emittedT
		if over <= 0 {
			over = time.Nanosecond
		}
		emittedT += over

		var sTarget float64
		if i == nSegs {
			sTarget = 1.0
		} else {
			wantW := totalW * (float64(i) / float64(nSegs))
			idx := sort.Search(len(knots), func(k int) bool { return knots[k].accum >= wantW })
			if idx <= 0 {
				sTarget = 0
			} else if idx >= len(knots) {
				sTarget = 1.0
			} else {
				k0, k1 := knots[idx-1], knots[idx]
				frac := 0.0
				if k1.accum > k0.accum {
					frac = (wantW - k0.accum) / (k1.accum - k0.accum)
				}
				sTarget = k0.s + frac*(k1.s-k0.s)
			}
			sTarget = math.Max(0, math.Min(1, sTarget))
		}
		segs[i-1] = TimingSegment{
			To:   sTarget,
			Over: over,
			Ease: EaseSpec{Kind: EaseLinear},
		}
	}

	return TimingTrack{Start: 0, Segments: segs}, nil
}

// ClipScheduleOptions configures ScheduleClipPlanes. Zero fields select defaults
// suited to a WGS84 Earth fall from high orbit down to street level in a
// standard [0, 1] Depth32Float buffer.
type ClipScheduleOptions struct {
	PlanetRadius     float64 // Mean/equatorial planet radius in meters (default 6,378,137 m).
	AtmosphereHeight float64 // Outer atmosphere height above surface in meters (default 160,000 m).
	NearRatio        float64 // Fraction of height used for Near (default 0.10).
	MinNear          float64 // Near floor at low altitude in meters (default 0.25 m).
	MaxNear          float64 // Near ceiling in high orbit in meters (default 1,000,000 m).
	MinFar           float64 // Far floor at low altitude in meters (default 15,000 m).
	HorizonMargin    float64 // Multiplier past geometric + atmospheric horizon (default 1.35).
	Samples          int     // Base sample intervals along [0, Duration] (default 64).
}

func finiteClipValue(v, hi float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v <= hi
}

const maxClipDistance = 1e100

func (o ClipScheduleOptions) withDefaults() ClipScheduleOptions {
	if !(o.PlanetRadius > 0) || !finiteClipValue(o.PlanetRadius, maxClipDistance) {
		o.PlanetRadius = defaultPlanetRadius
	}
	if !finiteClipValue(o.AtmosphereHeight, maxClipDistance) {
		o.AtmosphereHeight = defaultAtmosphereHeight
	} else if o.AtmosphereHeight < 0 {
		o.AtmosphereHeight = 0
	} else if o.AtmosphereHeight == 0 {
		o.AtmosphereHeight = defaultAtmosphereHeight
	}
	if !(o.NearRatio > 0 && o.NearRatio <= 0.45) || math.IsNaN(o.NearRatio) {
		o.NearRatio = defaultNearRatio
	}
	if !(o.MinNear > 0) || !finiteClipValue(o.MinNear, maxClipDistance) {
		o.MinNear = defaultMinNear
	}
	if !(o.MaxNear >= o.MinNear) || !finiteClipValue(o.MaxNear, maxClipDistance) {
		o.MaxNear = max(o.MinNear, defaultMaxNear)
	}
	if !(o.MinFar > o.MinNear*4) || !finiteClipValue(o.MinFar, maxClipDistance*4) {
		o.MinFar = max(o.MinNear*10, defaultMinFar)
	}
	if !(o.HorizonMargin >= 1.05) || !finiteClipValue(o.HorizonMargin, 1e6) {
		o.HorizonMargin = defaultHorizonMargin
	}
	if o.Samples <= 0 {
		o.Samples = defaultClipSamples
	}
	return o
}

// ClipPlanesForHeight computes the scheduled (near, far) clip planes in meters
// at heightM meters above the surface using opts.
func ClipPlanesForHeight(heightM float64, opts ...ClipScheduleOptions) (near, far float64) {
	var in ClipScheduleOptions
	if len(opts) > 0 {
		in = opts[0]
	}
	o := in.withDefaults()
	h := math.Max(0, heightM)
	if math.IsNaN(h) || math.IsInf(h, 0) {
		h = 0
	} else if h > maxClipDistance {
		h = maxClipDistance
	}

	near = math.Max(o.MinNear, math.Min(o.MaxNear, h*o.NearRatio))
	if h >= o.MinNear*3 && near > 0.35*h {
		near = 0.35 * h
	}

	R := o.PlanetRadius
	horizon := math.Hypot(h, math.Sqrt(2*R)*math.Sqrt(h))
	atmoLimb := math.Hypot(o.AtmosphereHeight, math.Sqrt(2*R)*math.Sqrt(o.AtmosphereHeight))
	far = math.Max(o.MinFar, o.HorizonMargin*(horizon+atmoLimb*math.Min(1.0, h/20_000.0)))
	if far <= near*4 {
		far = near * 4
	}
	return near, far
}

// ScheduleClipPlanes samples p along [0, p.Duration()], adaptively subdividing
// intervals where height changes steeply so linear keyframe interpolation tracks
// camera height tightly from orbit to street level, and returns (NearKeys, FarKeys).
func ScheduleClipPlanes(p *Path, heightAt func(Vec3d) float64, opts ...ClipScheduleOptions) (nearKeys, farKeys []Keyframe) {
	var in ClipScheduleOptions
	if len(opts) > 0 {
		in = opts[0]
	}
	o := in.withDefaults()
	if p == nil || heightAt == nil {
		n, f := ClipPlanesForHeight(0, o)
		return []Keyframe{{T: 0, V: n}}, []Keyframe{{T: 0, V: f}}
	}

	dur := p.Duration()
	evalPair := func(t time.Duration) (float64, float64) {
		st := p.Eval(t)
		return ClipPlanesForHeight(heightAt(st.Pos), o)
	}
	if dur <= 0 {
		n, f := evalPair(0)
		return []Keyframe{{T: 0, V: n}}, []Keyframe{{T: 0, V: f}}
	}

	type clipSample struct {
		t         time.Duration
		near, far float64
	}
	var out []clipSample
	var subdivide func(a, b clipSample, depth int)
	subdivide = func(a, b clipSample, depth int) {
		if depth < 12 && b.t-a.t > time.Millisecond {
			ratio := math.Max(a.near/b.near, b.near/a.near)
			if ratio > 1.5 {
				midT := a.t + (b.t-a.t)/2
				if midT > a.t && midT < b.t {
					mn, mf := evalPair(midT)
					mid := clipSample{t: midT, near: mn, far: mf}
					subdivide(a, mid, depth+1)
					subdivide(mid, b, depth+1)
					return
				}
			}
		}
		out = append(out, b)
	}

	n0, f0 := evalPair(0)
	first := clipSample{t: 0, near: n0, far: f0}
	out = append(out, first)
	prev := first
	for i := 1; i <= o.Samples; i++ {
		ti := time.Duration(math.Round(float64(dur) * float64(i) / float64(o.Samples)))
		if i == o.Samples {
			ti = dur
		}
		if ti <= prev.t {
			continue
		}
		ni, fi := evalPair(ti)
		cur := clipSample{t: ti, near: ni, far: fi}
		subdivide(prev, cur, 0)
		prev = cur
	}

	nearKeys = make([]Keyframe, len(out))
	farKeys = make([]Keyframe, len(out))
	for i, s := range out {
		nearKeys[i] = Keyframe{T: s.t, V: s.near}
		farKeys[i] = Keyframe{T: s.t, V: s.far}
	}
	return nearKeys, farKeys
}
