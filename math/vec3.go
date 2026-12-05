// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3dmath

import "math"

// Vec3 is a 3D vector or position.
type Vec3 struct{ X, Y, Z float32 }

// Add returns a + b without changing either vector.
func (a Vec3) Add(b Vec3) Vec3 { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }

// Sub returns a - b without changing either vector.
func (a Vec3) Sub(b Vec3) Vec3 { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }

// Scale returns a multiplied by s without changing a.
func (a Vec3) Scale(s float32) Vec3 { return Vec3{a.X * s, a.Y * s, a.Z * s} }

// Dot returns the dot product of a and b.
func (a Vec3) Dot(b Vec3) float32 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }

// Cross returns the cross product a × b without changing either vector.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X}
}

// Normalize returns a unit vector in a's direction, or a if it is zero.
// It does not change a.
func (a Vec3) Normalize() Vec3 {
	// Use float64 intermediates to avoid overflow or underflow in the length.
	x, y, z := float64(a.X), float64(a.Y), float64(a.Z)
	n := math.Sqrt(x*x + y*y + z*z)
	if n == 0 {
		return a
	}
	inv := 1 / n
	return Vec3{float32(x * inv), float32(y * inv), float32(z * inv)}
}

// TriangleBarycentrics projects p onto triangle (a, b, c) and returns clamped,
// normalized barycentric weights [w0, w1, w2] summing to 1 (returning [1, 0, 0]
// when the triangle is degenerate).
func TriangleBarycentrics(p, a, b, c Vec3) [3]float32 {
	v0x, v0y, v0z := float64(b.X-a.X), float64(b.Y-a.Y), float64(b.Z-a.Z)
	v1x, v1y, v1z := float64(c.X-a.X), float64(c.Y-a.Y), float64(c.Z-a.Z)
	v2x, v2y, v2z := float64(p.X-a.X), float64(p.Y-a.Y), float64(p.Z-a.Z)
	d00 := v0x*v0x + v0y*v0y + v0z*v0z
	d01 := v0x*v1x + v0y*v1y + v0z*v1z
	d11 := v1x*v1x + v1y*v1y + v1z*v1z
	denom := d00*d11 - d01*d01
	if !(denom > 1e-24) || !IsFinite(denom) {
		return [3]float32{1, 0, 0}
	}
	d20 := v2x*v0x + v2y*v0y + v2z*v0z
	d21 := v2x*v1x + v2y*v1y + v2z*v1z
	w1 := max(0, (d11*d20-d01*d21)/denom)
	w2 := max(0, (d00*d21-d01*d20)/denom)
	w0 := max(0, 1-w1-w2)
	sum := w0 + w1 + w2
	if !(sum > 0) || !IsFinite(sum) {
		return [3]float32{1, 0, 0}
	}
	return [3]float32{float32(w0 / sum), float32(w1 / sum), float32(w2 / sum)}
}
