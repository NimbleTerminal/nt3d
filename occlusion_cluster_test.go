// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"sync"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// A mesh is cut into clusters for the occlusion pass, which takes about as
// long as the rest of setting it. These tests hold when that is done.

// clusterWall is a wall of n by n squares across the view of clusterCamera,
// which stands on the side of negative y. One of 8 by 8 is a single cluster.
func clusterWall(n int, y float32) Geometry {
	var g Geometry
	for r := range n + 1 {
		for c := range n + 1 {
			g.Vertices = append(g.Vertices, Vertex{
				Position: nt3dmath.Vec3{X: 20 * (float32(c)/float32(n) - .5), Y: y, Z: 20 * (float32(r)/float32(n) - .5)},
				Normal:   nt3dmath.Vec3{Y: -1},
			})
		}
	}
	for r := range n {
		for c := range n {
			a := uint32(r*(n+1) + c)
			b := a + uint32(n) + 1
			g.Indices = append(g.Indices, a, a+1, b, b, a+1, b+1)
		}
	}
	return g
}

var clusterCamera = Camera{Projection: Perspective, Distance: 20, Azimuth: -90, FOV: 45, Near: .5, Far: 200}

// noOcclusionYet has the test begin as a program does, before any frame has
// asked for occlusion.
func noOcclusionYet(t *testing.T) {
	was := occlusionAsked.Swap(false)
	t.Cleanup(func() { occlusionAsked.Store(was) })
}

func clusterFrame(t *testing.T, s *Scene, occlude bool) Frame {
	t.Helper()
	f, err := s.StillFrameInto(nil, clusterCamera, 160, 120, FrameOptions{SkipHidden: true, SkipCulled: true, Occlude: occlude})
	check(t, err)
	return f
}

// A program that never asks for occlusion never cuts a mesh: not when it is
// set, shared or has its vertices replaced, and not when it is drawn.
func TestMeshIsCutOnlyForOcclusion(t *testing.T) {
	noOcclusionYet(t)
	s := NewScene()
	wall := clusterWall(8, 0)
	id, err := s.SetGeometry("wall", wall)
	check(t, err)
	shared, err := NewSharedGeometry(clusterWall(8, 5))
	check(t, err)
	_, err = s.SetShared("behind", shared)
	check(t, err)
	uncut := func(when string) {
		t.Helper()
		clusterFrame(t, s, false)
		for name, g := range map[string]*sceneGeometry{"the node's": s.nodes[id].geometry, "the shared": shared.geometry.Load()} {
			if g.meshCut == nil || g.meshCut.set != nil {
				t.Errorf("%s mesh was cut %s", name, when)
			}
		}
	}
	uncut("when set")
	check(t, s.SetNodeVertices(id, wall.Vertices, s.nodes[id].geometry.Bounds))
	uncut("when its vertices were replaced")

	if n := clusterFrame(t, s, true).Occluded(); n != 1 {
		t.Errorf("%d draws hidden behind the wall once asked, want 1", n)
	}
}

// Once a frame has asked, a mesh is cut as it is set, by whoever sets it, so
// that one streamed in does not hold up the frame that first shows it.
func TestMeshIsCutAsItIsSetOnceOcclusionIsUsed(t *testing.T) {
	noOcclusionYet(t)
	s := NewScene()
	_, err := s.SetGeometry("wall", clusterWall(8, 0))
	check(t, err)
	_, err = s.SetGeometry("behind", clusterWall(8, 5))
	check(t, err)
	clusterFrame(t, s, true)

	shared, err := NewSharedGeometry(clusterWall(8, 9))
	check(t, err)
	if cut := shared.geometry.Load().meshCut; cut == nil || cut.set == nil {
		t.Error("a mesh made after a frame asked for occlusion was not cut")
	}
}

// A mesh whose CPU copy a renderer released before any frame asked for
// occlusion hides what is behind it all the same, and what waits to be cut
// does not keep the released vertices in memory.
func TestMeshReleasedBeforeOcclusionStillHides(t *testing.T) {
	noOcclusionYet(t)
	s := NewScene()
	id, err := s.SetGeometry("wall", clusterWall(8, 0))
	check(t, err)
	_, err = s.SetGeometry("behind", clusterWall(8, 5))
	check(t, err)
	s.nodes[id].geometry.cpu.release(&gpuShared{})

	clusterFrame(t, s, false)
	if len(s.nodes[id].geometry.Vertices) != 0 {
		t.Fatal("the wall's vertices were not released, so this tests nothing")
	}
	if n := len(s.nodes[id].geometry.meshCut.mesh.Vertices); n != 0 {
		t.Errorf("the wall's cut still holds %d released vertices", n)
	}
	if n := clusterFrame(t, s, true).Occluded(); n != 1 {
		t.Errorf("%d draws hidden behind the released wall, want 1", n)
	}
}

// Scenes on goroutines of their own can show one shared mesh and ask for
// occlusion at once. The race detector holds it.
func TestScenesCutASharedMeshAtOnce(t *testing.T) {
	noOcclusionYet(t)
	wall, err := NewSharedGeometry(clusterWall(8, 0))
	check(t, err)
	behind, err := NewSharedGeometry(clusterWall(8, 5))
	check(t, err)
	var wg sync.WaitGroup
	for range 4 {
		s := NewScene()
		_, err := s.SetShared("wall", wall)
		check(t, err)
		_, err = s.SetShared("behind", behind)
		check(t, err)
		wg.Go(func() {
			f, err := s.FrameInto(nil, clusterCamera, 160, 120, FrameOptions{Occlude: true})
			if err != nil || f.Occluded() != 1 {
				t.Errorf("%d draws hidden, error %v; want 1 and none", f.Occluded(), err)
			}
		})
	}
	wg.Wait()
}
