// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A pick that has a depth read back from the GPU to go by picks among the
// same draws as one that has none: a draw the camera's occlusion test hid is
// not drawn, and so is hit by neither.
func TestPickWithGPUDepthSkipsOccludedDrawsAsPickDoes(t *testing.T) {
	s := NewScene()
	_, err := s.SetGeometry("wall", doubleSidedSheet(1, 0, white, nil, false, false))
	check(t, err)
	cam := frontViewCamera(4)
	f, err := s.Frame(cam, 64, 64)
	check(t, err)
	if hit := s.Pick(cam, f, 32, 32, 0); hit == nil || hit.Name != "wall" {
		t.Fatalf("Pick = %+v, want the wall before it is hidden", hit)
	}
	if hit := s.pickWithGPUDepth(cam, f, 32, 32, 0, nt3dmath.Vec3{}, 0, false); hit == nil || hit.Name != "wall" {
		t.Fatalf("pickWithGPUDepth = %+v, want the wall before it is hidden", hit)
	}
	f.Draws[0].state.cameraOccluded = true
	if hit := s.Pick(cam, f, 32, 32, 0); hit != nil {
		t.Errorf("Pick = %+v, want nothing of an occluded draw", hit)
	}
	if hit := s.pickWithGPUDepth(cam, f, 32, 32, 0, nt3dmath.Vec3{}, 0, false); hit != nil {
		t.Errorf("pickWithGPUDepth = %+v, want nothing of an occluded draw", hit)
	}
}
