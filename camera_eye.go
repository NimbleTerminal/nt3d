// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"math"

	m "nimbleterminal.dev/nt3d/math"
)

// WebXREye places one tracked eye relative to this camera. eye is the
// XRView.transform.matrix in the local reference space. projection is the
// full XRView.projectionMatrix from an XRWebGLLayer (OpenGL clip depth).
// Both inputs are column-major. Headset calibration can affect every row.
func (c Camera) WebXREye(eye, projection m.Mat4) (Camera, error) {
	if err := c.Validate(); err != nil {
		return Camera{}, err
	}
	if eye[3] != 0 || eye[7] != 0 || eye[11] != 0 || eye[15] != 1 {
		return Camera{}, errors.New("nt3d: invalid XR eye transform")
	}
	if !usable(projection) {
		return Camera{}, errors.New("nt3d: non-finite or out-of-range XR projection")
	}

	// Invert the mapping from eye coordinates to (clip X, clip Y, clip W).
	// Its inverse maps (0,0,0) to the projection center, and (u,v,1) as
	// a vector to the ray through NDC (u,v), even for a tilted image plane.
	xyw := m.Mat4{
		projection[0], projection[1], projection[3], 0,
		projection[4], projection[5], projection[7], 0,
		projection[8], projection[9], projection[11], 0,
		projection[12], projection[13], projection[15], 1,
	}
	rays, ok := xyw.InverseAffine()
	if !ok || !usable(rays) {
		return Camera{}, errors.New("nt3d: XR projection has no finite perspective center")
	}

	// Along a ray, NDC depth is a constant plus centerZ / clipW.
	// Increasing distance must increase depth for nt3d's depth test.
	_, _, centerZ, _ := projection.Transform(rays.Point(m.Vec3{}))
	if centerZ == 0 {
		return Camera{}, errors.New("nt3d: XR projection has no depth range")
	}
	sign := float32(1)
	if centerZ > 0 {
		sign = -1
	}
	clip := projection
	for i := 0; i < 16; i += 4 {
		clip[i+2] = (projection[i+3] + sign*projection[i+2]) * .5
	}

	local := c.filled()
	local.Origin = [3]float64{}
	out := Camera{Origin: c.Origin, Pose: local.eyeToWorld().Mul(eye), Projection: Perspective,
		eyeClip: clip, eyeRays: rays}

	// Keep the descriptive lens fields for conventional WebXR frusta.
	// Rendering always uses the supplied matrix, including at infinite far.
	if projection[0] > 0 && projection[5] > 0 && projection[11] == -1 && projection[15] == 0 {
		a, b := float64(sign*projection[10]), float64(sign*projection[14])
		if a <= -1 && b < 0 {
			out.FOV = 360 / math.Pi * math.Atan(1/float64(projection[5]))
			out.AspectRatio = float64(projection[5]) / float64(projection[0])
			out.FrustumOffset = [2]float32{projection[8], projection[9]}
			out.Near = b / (a - 1)
			if a < -1 {
				out.Far = b / (a + 1)
			}
		}
	}
	if err := out.Validate(); err != nil {
		return Camera{}, err
	}
	return out, nil
}

// eyeToWorld uses the same orthonormal axes as view, including for orbit anchors.
func (c Camera) eyeToWorld() m.Mat4 {
	p, r, u, f := c.rawBasis()
	return m.Mat4{
		r.X, r.Y, r.Z, 0,
		u.X, u.Y, u.Z, 0,
		-f.X, -f.Y, -f.Z, 0,
		p.X, p.Y, p.Z, 1,
	}
}
