// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// pickAgreement GPU-picks a grid of f's pixels and compares each with
// Scene.Pick at the pixel centre, failing when the CPU hits too little of
// the grid or more than one pick in fifty differs.
func pickAgreement(t *testing.T, dev *wgpu.Device, session *GPUSession, s *Scene, camera Camera, f Frame, label string) {
	t.Helper()
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	pixels := pickGrid(f.Width, f.Height, 4)
	got := gpuPick(t, dev, session, f, target, pixels, nil)
	hits, off := 0, 0
	for i, p := range pixels {
		c := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if c != nil {
			hits++
		}
		if why := samePick(got[i], c, .02); why != "" {
			off++
			t.Logf("%s (%d,%d): %s: gpu %+v cpu %+v", label, p[0], p[1], why, got[i], c)
		}
	}
	if hits < len(pixels)/20 {
		t.Fatalf("%s: the CPU hits %d of %d pixels; the view misses the scene", label, hits, len(pixels))
	}
	if off > len(pixels)/50 {
		t.Fatalf("%s: %d of %d picks differ from Scene.Pick", label, off, len(pixels))
	}
}

// With Frame.Cull, a draw the pick skips because its bounds miss the pick
// pixel neither is reported nor occludes there: the pick passes it to the
// far cube behind, as Scene.Pick does, and at its own pixel it is picked.
func TestGPUPickCulledDrawDoesNotOcclude(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s := NewScene()
	small, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .3, Y: .3, Z: .3}, Color: color.RGBA{255, 80, 40, 255}})
	check(t, err)
	big, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .6, Y: 2, Z: 2}, Color: color.RGBA{200, 200, 255, 255}})
	check(t, err)
	near, err := s.SetGeometry("near", small)
	check(t, err)
	check(t, s.SetTransform(near, nt3dmath.Translation(nt3dmath.Vec3{X: 1, Z: .5})))
	far, err := s.SetGeometry("far", big)
	check(t, err)
	check(t, s.SetTransform(far, nt3dmath.Translation(nt3dmath.Vec3{X: -1})))
	camera := DefaultCamera()
	camera.Projection = Perspective
	camera.Elevation, camera.Azimuth = 0, 0 // Along -X from +X: near is at larger X.
	f, err := s.Frame(camera, 64, 64)
	check(t, err)
	f.Cull = true
	x, y, _, w := f.Matrix.Transform(nt3dmath.Vec3{X: 1, Z: .5})
	nearPixel := [2]int{int((x/w + 1) * 32), int((1 - y/w) * 32)}
	centre := [2]int{32, 32}
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	got := gpuPick(t, dev, session, f, target, [][2]int{centre, nearPixel}, nil)
	var nearDraw *gpuDraw
	for i, d := range session.g.draws {
		if f.Draws[d.index].Node == near {
			nearDraw = &session.g.draws[i]
		}
	}
	if nearDraw == nil || !pickCulled(f, *nearDraw, centre) || pickCulled(f, *nearDraw, nearPixel) {
		t.Fatal("the near cube's draw is not culled at the centre alone; the test proves nothing")
	}
	for i, p := range [][2]int{centre, nearPixel} {
		want := []NodeID{far, near}[i]
		c := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if c == nil || c.Node != want || !got[i].Hit || got[i].Node != want {
			t.Fatalf("pick at %v: gpu %+v, cpu %+v, want node %d", p, got[i], c, want)
		}
		if why := samePick(got[i], c, .01); why != "" {
			t.Fatalf("pick at %v: %s: gpu %+v cpu %+v", p, why, got[i], c)
		}
	}
}

// A GPU box pick with the host's count past Capacity picks only records
// below the capacity: the boxes past it, which would show, are neither
// reported nor occluding.
func TestGPUPickGPUBoxesPastCapacity(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	const capacity, extra = 4, 3
	n := capacity + extra
	boxes := testBoxes(n, 0)
	h := newHostBoxes(t, dev, n)
	_, gf := boxScene(t, Geometry{GPUBoxes: gpuBoxesOf(h, capacity, n)}, n)
	fill := func(enc *wgpu.CommandEncoder) { h.fill(t, dev, enc, boxes, [4]uint32{36, capacity + 1000, 0, 0}) }
	target := pickTarget(t, dev, gf.Width, gf.Height, image.Rectangle{})
	centres := boxCentres(gf, boxes)
	got := gpuPick(t, dev, session, gf, target, centres, fill)
	hit := 0
	for i, g := range got {
		if g.Hit && (g.Primitive != BoxPrimitive || g.Index >= capacity || g.Datum != int(uint32(boxes[g.Index].Datum))) {
			t.Fatalf("box %d's centre: %+v, a record past the capacity or not its datum", i, g)
		}
		if i < capacity && g.Hit {
			hit++
		}
		if i >= capacity && g.Hit && g.Index == i {
			t.Fatalf("box %d past the capacity picked", i)
		}
	}
	if hit == 0 {
		t.Fatal("no box within the capacity picked; the test proves nothing")
	}
}

// A skinned and morphed mesh picks where it is drawn, posed, as Scene.Pick
// picks the same pose.
func TestGPUPickSkinned(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s, id, joint := animationSkinScene(t)
	check(t, s.SetMorphWeights(id, []float32{.25}))
	check(t, s.SetTransform(joint, nt3dmath.Translation(nt3dmath.Vec3{X: -.5, Y: -.5}).Mul(nt3dmath.RotationZ(.4))))
	check(t, s.UpdateDeformations())
	b := s.Bounds()
	camera := DefaultCamera()
	camera.Target = b.Min.Add(b.Max).Scale(.5)
	camera.Distance = 1.4
	camera.Elevation, camera.Azimuth = 75, 30 // From above: the triangle lies in a plane of constant Z.
	f, err := s.Frame(camera, 96, 64)
	check(t, err)
	pickAgreement(t, dev, session, s, camera, f, "skinned")
}

// An opaque mesh with a Material.Shader picks as any opaque mesh does, as
// Scene.Pick picks it.
func TestGPUPickMaterialShader(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	sphere, err := BuildSphere(Sphere{Radius: .8, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	sphere.Material = &Material{Shader: testBandMaterialShader(t, .7, 2.5)}
	s := NewScene()
	_, err = s.SetGeometry("shaded", sphere)
	check(t, err)
	camera := DefaultCamera()
	f, err := s.Frame(camera, 96, 64)
	check(t, err)
	pickAgreement(t, dev, session, s, camera, f, "material shader")
}
