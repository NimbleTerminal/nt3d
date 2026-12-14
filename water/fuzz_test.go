// Copyright (c) 2026 Neomantra Corp.

package nt3dwater

import (
	"encoding/binary"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

type waterFuzzReader struct{ data []byte }

func (r *waterFuzzReader) u8() uint8 {
	if len(r.data) == 0 {
		return 0
	}
	b := r.data[0]
	r.data = r.data[1:]
	return b
}

var waterFloats = [...]float64{0, 1, -1, 0.2, 0.5, 9.81, 20, 1025, 1e-6, 1e4, 2.5e7, -2.5e7, 1e38, math.Inf(1), math.NaN()}

func (r *waterFuzzReader) f64() float64 {
	b := r.u8()
	if b < 210 {
		return waterFloats[int(b)%len(waterFloats)]
	}
	var raw [8]byte
	for i := range raw {
		raw[i] = r.u8()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(raw[:]))
}

func (r *waterFuzzReader) f32() float32 { return float32(r.f64()) }

func (r *waterFuzzReader) vec3() nt3dmath.Vec3 {
	return nt3dmath.Vec3{X: r.f32(), Y: r.f32(), Z: r.f32()}
}

// FuzzWavesAndBuoyancy exercises NewWaveSurface, WithWake, Sample, AtWorld
// (including planetary-scale coordinates), BuildWaveTiles, WaveTile.Update,
// NewBuoyantHull, BodyStateFromMat4d, and BuoyantHull.Forces.
func FuzzWavesAndBuoyancy(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{2, 5, 1, 0, 6, 3, 1, 5, 10, 11, 2, 3, 4, 5, 6})
	f.Add([]byte{1, 5, 1, 1, 6, 4, 0, 10, 10, 5, 1, 1, 1, 2, 3})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &waterFuzzReader{data}

		nWaves := int(r.u8() % 4)
		waves := make([]GerstnerWave, nWaves)
		for i := range waves {
			var z float32
			if r.u8() < 16 {
				z = r.f32()
			}
			waves[i] = GerstnerWave{
				Direction:  nt3dmath.Vec3{X: r.f32(), Y: r.f32(), Z: z},
				Wavelength: r.f64(),
				Amplitude:  r.f64(),
				Phase:      r.f64(),
			}
		}
		surf, err := NewWaveSurface(waves, r.f64())
		if err != nil {
			surf = &WaveSurface{}
		}

		if r.u8()&1 == 1 {
			nWake := int(r.u8() % 4)
			impulses := make([]WakeImpulse, nWake)
			for i := range impulses {
				impulses[i] = WakeImpulse{
					Origin:    nt3dmath.Vec3{X: r.f32(), Y: r.f32()},
					Velocity:  nt3dmath.Vec3{X: r.f32(), Y: r.f32()},
					Start:     r.f64(),
					Duration:  r.f64(),
					Amplitude: r.f64(),
					Radius:    r.f64(),
					Spread:    r.f64(),
				}
			}
			if woken, err := surf.WithWake(impulses, r.f64()); err == nil {
				surf = woken
			}
		}

		qx, qy, qt := r.f64(), r.f64(), r.f64()
		if s, err := surf.Sample(qx, qy, qt); err == nil {
			if !nt3dmath.IsFinite(float64(s.Position.Z)) || !nt3dmath.IsFinite(float64(s.Normal.Z)) {
				t.Fatalf("non-finite WaveSurface.Sample output: %+v", s)
			}
		}
		if s, err := surf.AtWorld(qx, qy, qt); err == nil {
			if !nt3dmath.IsFinite(float64(s.Position.Z)) || !nt3dmath.IsFinite(float64(s.Normal.Z)) {
				t.Fatalf("non-finite WaveSurface.AtWorld output: %+v", s)
			}
		}

		if r.u8()&1 == 1 {
			tiles, err := BuildWaveTiles(WaveGrid{
				NX:             int(r.u8()%6) + 2,
				NY:             int(r.u8()%6) + 2,
				TileCells:      int(r.u8()%4) + 1,
				MinX:           r.f32(),
				MaxX:           r.f32(),
				MinY:           r.f32(),
				MaxY:           r.f32(),
				NormalTileSize: r.f32(),
				Color:          color.RGBA{R: 20, G: 80, B: 140, A: 255},
			})
			if err == nil {
				for _, tile := range tiles {
					if tile.Update(surf, qt) == nil {
						if err := tile.Geometry.Validate(); err != nil {
							t.Fatalf("WaveTile.Update produced invalid Geometry: %v", err)
						}
					}
				}
			}
		}

		nProbes := int(r.u8()%5) + 1
		probes := make([]BuoyancyPoint, nProbes)
		for i := range probes {
			probes[i] = BuoyancyPoint{
				Position:    nt3dmath.Vec3{X: float32(i) - 1, Y: float32(i%2) - 0.5, Z: -0.2},
				Volume:      r.f32(),
				Height:      r.f32(),
				PlaningArea: r.f32(),
			}
		}
		hull, err := NewBuoyantHull(BuoyantHullConfig{
			Points:             probes,
			Density:            r.f32(),
			Gravity:            r.f32(),
			DragArea:           nt3dmath.Vec3{X: 1, Y: 2, Z: 3},
			DragCoefficient:    nt3dmath.Vec3{X: 0.5, Y: 0.8, Z: 1.0},
			LinearDrag:         nt3dmath.Vec3{X: 10, Y: 10, Z: 10},
			PlaningCoefficient: 0.3,
			PlaningSpeed:       4,
		})
		if err != nil {
			return
		}

		pose := nt3dmath.IdentityD()
		pose[12], pose[13], pose[14] = r.f64(), r.f64(), r.f64()
		state := BodyStateFromMat4d(pose, r.vec3(), r.vec3())
		if r.u8() < 32 {
			state.Transform[0] = r.f32()
		}
		if forces, err := hull.Forces(surf, state, qt); err == nil {
			if !nt3dmath.IsFinite(float64(forces.Force.X)) || !nt3dmath.IsFinite(float64(forces.Torque.X)) {
				t.Fatalf("non-finite BuoyantHull.Forces: %+v", forces)
			}
		}
	})
}
