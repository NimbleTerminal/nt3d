// Copyright (c) 2026 Neomantra Corp.

package nt3dcam

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

type camFuzzReader struct{ data []byte }

func (r *camFuzzReader) u8() uint8 {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

var camFloats = [...]float64{0, 1, -1, 0.25, 0.5, 10, 100, 1e4, 1e7, -1e5, 45, 90, 180, math.Inf(1), math.NaN()}

func (r *camFuzzReader) f64() float64 {
	b := r.u8()
	if b < 210 {
		return camFloats[int(b)%len(camFloats)]
	}
	var raw [8]byte
	for i := range raw {
		raw[i] = r.u8()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(raw[:]))
}

func (r *camFuzzReader) vec() Vec3d {
	return Vec3d{X: r.f64(), Y: r.f64(), Z: r.f64()}
}

// FuzzPathAndScale exercises NewPath, Path.Eval, HeightTiming,
// ClipPlanesForHeight, ScheduleClipPlanes, and GeodeticPoint across arbitrary
// curves, altitude schedules, clip-plane options, and evaluation timestamps.
func FuzzPathAndScale(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{3, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add([]byte{4, 2, 8, 7, 6, 5, 4, 3, 2, 1, 0, 9, 8, 7, 6})
	f.Add([]byte("00000000010002\xe90000000a"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &camFuzzReader{data}

		// ClipPlanesForHeight must always return finite positive near < far.
		clipOpts := ClipScheduleOptions{
			PlanetRadius:     r.f64(),
			AtmosphereHeight: r.f64(),
			NearRatio:        r.f64(),
			MinNear:          r.f64(),
			MaxNear:          r.f64(),
			MinFar:           r.f64(),
			HorizonMargin:    r.f64(),
			Samples:          int(int8(r.u8())) % 24,
		}
		near, far := ClipPlanesForHeight(r.f64(), clipOpts)
		if math.IsNaN(near) || math.IsNaN(far) || math.IsInf(near, 0) || math.IsInf(far, 0) || !(near > 0) || !(far > near) {
			t.Fatalf("ClipPlanesForHeight produced invalid (near=%g, far=%g) for opts=%+v", near, far, clipOpts)
		}

		var frame FrameKind
		var geoOrigin *GeoOrigin
		if r.u8()&1 == 1 {
			frame = FrameENU
			geoOrigin = &GeoOrigin{LatDeg: r.f64(), LonDeg: r.f64(), AltM: r.f64()}
		}

		nPts := int(r.u8()%6) + 1
		pts := make([]Vec3d, nPts)
		for i := range pts {
			pts[i] = r.vec()
		}
		pos := PositionTrack{
			Interp: InterpMode(r.u8() % 5),
			Closed: r.u8()&1 == 1,
			Points: pts,
		}
		dur := time.Duration(int64(int8(r.u8()))) * 100 * time.Millisecond

		var timing TimingTrack
		if r.u8()&1 == 1 {
			ht, err := HeightTiming(pos, dur, func(p Vec3d) float64 {
				return p.Z + r.f64()
			}, HeightTimingOptions{
				MinHeight:      r.f64(),
				Segments:       int(int8(r.u8())) % 16,
				SamplesPerSpan: 8,
			})
			if err == nil {
				timing = ht
			}
		}

		loop, look := r.u8(), r.u8()
		cfg := PathConfig{
			Frame:    frame,
			Origin:   geoOrigin,
			Duration: dur,
			Loop:     LoopMode(loop % 4),
			Position: pos,
			Timing:   timing,
			Look: []LookSegment{{
				Mode:  LookMode(look % 3),
				Level: look >= 128 && LookMode(look%3) == LookTangent,
				Point: r.vec(),
			}},
		}
		p, err := NewPath(cfg, WithSamplesPerSpan(8))
		if err != nil {
			return
		}

		if r.u8()&1 == 1 {
			nk, fk := ScheduleClipPlanes(p, func(v Vec3d) float64 { return math.Abs(v.Z) }, ClipScheduleOptions{Samples: 8})
			cfg.Lens.NearKeys = nk
			cfg.Lens.FarKeys = fk
			if p2, err := NewPath(cfg, WithSamplesPerSpan(8)); err == nil {
				p = p2
			}
		}

		for _, ts := range []time.Duration{-time.Second, 0, dur / 2, dur, dur + time.Second} {
			st := p.Eval(ts)
			if !st.Pos.IsFinite() {
				t.Fatalf("non-finite Pos %+v at %v", st.Pos, ts)
			}
			if norm := st.Rot.Norm(); math.IsNaN(norm) || math.Abs(norm-1) > 1e-6 {
				t.Fatalf("non-unit Rot %+v (norm=%g) at %v", st.Rot, norm, ts)
			}
		}
	})
}
