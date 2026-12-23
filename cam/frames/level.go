// Copyright (c) 2026 Neomantra Corp.

package nt3dframes

import (
	"math"

	nt3dcurve "nimbleterminal.dev/nt3d/cam/curve"
)

// steepCos is the cosine of the angle to the vertical, 15 degrees, within which
// a curve is too steep to be level on.
var steepCos = math.Cos(15 * math.Pi / 180)

// Level holds frames along a curve whose right vector is level, where those of
// ParallelTransport tilt on a curve that climbs and turns.
//
// Going straight up or down no frame is more level than another, and close to
// that a level one spins. So a stretch within about 15 degrees of the vertical
// has the transported frames instead, rolled evenly by distance from the level
// before it to the level after it, the shorter way around. Where the curve
// begins or ends in such a stretch there is one level to keep to, and where it
// is all one, none.
type Level struct {
	carried  *ParallelTransport
	tangents []nt3dcurve.Vec3
	steep    []bool
	rolls    []float64 // About the tangent, from the transported up to that of Level.
}

// NewLevel builds the level frames of the curve that carried is of, about the
// same world up.
func NewLevel(carried *ParallelTransport) *Level {
	m := len(carried.ups)
	l := &Level{
		carried:  carried,
		tangents: make([]nt3dcurve.Vec3, m),
		steep:    make([]bool, m),
		rolls:    make([]float64, m),
	}
	first := -1 // The first sample that is not steep.
	for k := range m {
		_, _, t := carried.lut.SampleAt(k)
		l.tangents[k] = t
		if l.steep[k] = math.Abs(t.Dot(carried.worldUp)) > steepCos; l.steep[k] {
			continue
		}
		if first < 0 {
			first = k
		}
		from, to := carried.ups[k], initialUp(t, carried.worldUp)
		l.rolls[k] = math.Atan2(from.Cross(to).Dot(t), from.Dot(to))
	}
	if first < 0 {
		return l
	}
	// Around a closed curve a stretch may run on past the last sample.
	start, stop := 0, m
	if carried.lut.Closed() {
		start, stop = first, first+m
	}
	for k := start; k < stop; k++ {
		if !l.steep[k%m] {
			continue
		}
		before := k - 1
		for k < stop && l.steep[k%m] {
			k++
		}
		l.rollThrough(before, k)
	}
	return l
}

// rollThrough sets the rolls of the steep samples between two level ones. On
// an open curve, before may be -1 and after the number of samples: then there
// is no such one. Indices past the last sample go around.
func (l *Level) rollThrough(before, after int) {
	m := len(l.rolls)
	hasBefore, hasAfter := before >= 0, after < m || l.carried.lut.Closed()
	dist := func(i int) float64 { return float64(i/m) + l.carried.sGrid[i%m] }

	// Past an about-face the same roll is the opposite turn about the tangent.
	senses := make([]float64, after-before+1)
	sense := 1.0
	for i := before; i <= after; i++ {
		if i > max(before, 0) && (i < after || hasAfter) && aboutFace(l.tangents[(i-1)%m], l.tangents[i%m]) {
			sense = -sense
		}
		senses[i-before] = sense
	}

	var from, turn, length float64
	switch {
	case hasBefore && hasAfter:
		from = l.rolls[before%m]
		turn = shorterWay(sense*l.rolls[after%m] - from)
		length = dist(after) - dist(before)
	case hasBefore:
		from = l.rolls[before%m]
	case hasAfter:
		from = sense * l.rolls[after%m]
	}
	for i := before + 1; i < after; i++ {
		roll := from
		if length > 0 {
			roll += turn * (dist(i) - dist(before)) / length
		}
		l.rolls[i%m] = senses[i-before] * roll
	}
}

// shorterWay returns the angle between -Pi and Pi that turns as far as a does.
// Of half a turn either way, which rounding would choose between, it is Pi.
func shorterWay(a float64) float64 {
	a = math.Remainder(a, 2*math.Pi)
	if a < 1e-9-math.Pi {
		a += 2 * math.Pi
	}
	return a
}

// FrameBasis returns the orthonormal world-space (right, up, forward) basis at
// normalized arc-length s in [0, 1]. If reverse is true, forward faces -T(s)
// with the same up vector.
func (l *Level) FrameBasis(s float64, reverse bool) (right, up, forward nt3dcurve.Vec3) {
	if len(l.rolls) == 0 || l.carried.lut.TotalLength() == 0 {
		return l.carried.FrameBasis(s, reverse)
	}
	_, up, forward = l.carried.FrameBasis(s, false)
	lo, hi, w := l.carried.locate(s)
	if !l.steep[lo] && !l.steep[hi] {
		up = initialUp(forward, l.carried.worldUp)
	} else {
		roll := l.rolls[lo]
		if !aboutFace(l.tangents[lo], l.tangents[hi]) {
			roll += w * shorterWay(l.rolls[hi]-roll)
		} else if forward.Dot(l.tangents[lo]) < 0 {
			roll = l.rolls[hi]
		}
		up = turnAbout(up, forward, roll)
	}
	if reverse {
		forward = forward.Scale(-1)
	}
	right = forward.Cross(up).Normalize()
	return right, right.Cross(forward).Normalize(), forward
}

// Eval returns the unit camera-to-world quaternion at normalized arc-length s in [0, 1].
func (l *Level) Eval(s float64, reverse bool) Quat {
	return FromBasis(l.FrameBasis(s, reverse))
}
