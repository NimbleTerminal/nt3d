// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// parityScene renders a scene on the GPU and in software and holds them to
// one picture.
func parityScene(t *testing.T, sess *GPUSession, s *Scene, camera Camera, mean, far float64) (gpu, software image.Image) {
	t.Helper()
	f, err := s.Frame(camera, 160, 160)
	check(t, err)
	gpu, err = sess.RenderToImage(f)
	check(t, err)
	software, err = NewSoftwareRenderer().Render(f)
	check(t, err)
	m, o := volumeDiff(software, gpu)
	t.Logf("mean %.3f, %.2f%% far", m, o*100)
	if m > mean || o > far {
		t.Errorf("the GPU differs from software by a mean of %.3f, %.2f%% far", m, o*100)
	}
	return gpu, software
}

func cube(t *testing.T, size float32, c color.RGBA) Geometry {
	t.Helper()
	g, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: size, Y: size, Z: size}, Color: c})
	check(t, err)
	return g
}

// A holdout under a clipped node hides nothing where it is cut away, on the
// GPU as in software.
func TestGPUNodeClipCutsHoldouts(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	hole := cube(t, 2, color.RGBA{255, 255, 255, 255})
	hole.Material = &Material{Shading: ShadeUnlit, Alpha: AlphaHoldout}
	id, err := s.SetGeometry("hole", hole)
	check(t, err)
	_, err = s.SetGeometry("wall", quad(2, -2, color.RGBA{255, 60, 60, 255}, nil, false))
	check(t, err)
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 2, 60)
	got, _ := parityScene(t, sess, s, camera, .5, .01)
	if c := at(got, 60, 80); c.R < 200 {
		t.Errorf("the wall is %v behind the half that is cut away; want it seen", c)
	}
	if c := at(got, 100, 80); c.R > 20 {
		t.Errorf("the wall is %v behind the half that is left; want it hidden", c)
	}
}

// The crease lines of a transparent and of a cutout mesh are cut with it, in
// both renderers.
func TestGPUNodeClipCutsCreases(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	pattern := image.NewRGBA(image.Rect(0, 0, 1, 1))
	pattern.SetRGBA(0, 0, color.RGBA{90, 160, 255, 255})
	tex, err := NewTexture(pattern)
	check(t, err)
	for name, m := range map[string]*Material{
		"transparent": {Alpha: AlphaTransparent},
		"cutout":      {Alpha: AlphaCutout, Texture: tex},
	} {
		s := NewScene()
		s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
		g := cube(t, 2, color.RGBA{90, 160, 255, 120})
		g.Material, g.Outline = m, OutlineStyle{Width: 3, Crease: 30, Color: color.RGBA{255, 255, 255, 255}}
		if m.Texture != nil {
			g.UV = make([]UV, len(g.Vertices))
		}
		id, err := s.SetGeometry("box", g)
		check(t, err)
		check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
		camera := lookAlong(nt3dmath.Vec3{X: 6, Y: 8, Z: 14}, nt3dmath.Vec3{X: -6, Y: -8, Z: -14}, nt3dmath.Vec3{Y: 1}, 2.4, 60)
		_, software := parityScene(t, sess, s, camera, 2, .03)
		f, err := s.Frame(camera, 160, 160)
		check(t, err)
		// The middle of an edge of the half that is cut away.
		for _, p := range []nt3dmath.Vec3{{X: -1, Y: 1, Z: 0}, {X: -1, Y: 0, Z: 1}} {
			x, y, _, ok := f.Project(p)
			if !ok {
				t.Fatal("the edge is out of view")
			}
			if c := at(software, int(x), int(y)); c.R > 40 {
				t.Errorf("%s: an edge that is cut away is drawn %v in software", name, c)
			}
		}
	}
}

// A shared geometry's instances are capped each as its own node says,
// whichever of them is first.
func TestGPUClipCapsSharedInstancesEachAsItsNodeSays(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	shared, err := NewSharedGeometry(cube(t, 1.6, color.RGBA{60, 60, 220, 255}))
	check(t, err)
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	for i, x := range []float32{-2, 0, 2} {
		id, err := s.SetShared(string(rune('a'+i)), shared)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: x})))
		if i > 0 {
			check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{Z: -1}}}))
		}
		if i == 2 {
			check(t, s.SetNodeClipCap(id, ClipCap{Color: color.RGBA{255, 220, 0, 255}}))
		}
	}
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 3.2, 60)
	got, _ := parityScene(t, sess, s, camera, .5, .01)
	if c := at(got, 130, 80); c.R < 200 || c.G < 160 {
		t.Errorf("the capped instance shows %v in its cut; want its cap", c)
	}
}

// From inside a capped mesh, looking away from the cut, there is no cap to
// see: no plane was crossed on the way to the far walls.
func TestGPUClipCapIsNotSeenFromInside(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{0, 0, 80, 255}})
	id, err := s.SetGeometry("room", cube(t, 10, color.RGBA{200, 200, 200, 255}))
	check(t, err)
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: -3}}))
	check(t, s.SetNodeClipCap(id, ClipCap{Color: color.RGBA{255, 220, 0, 255}}))
	camera := Camera{Projection: Perspective, FOV: 60, Near: .1, Far: 60}
	got, software := parityScene(t, sess, s, camera.LookAt(nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{X: 5, Y: .1}), .5, .01)
	for name, img := range map[string]image.Image{"the GPU": got, "software": software} {
		if c := at(img, 80, 80); c.R > 100 {
			t.Errorf("%s draws the far wall %v from inside; want the background through it", name, c)
		}
	}
	// And from the other side of the cut the cap is there.
	got, _ = parityScene(t, sess, s, camera.LookAt(nt3dmath.Vec3{X: -14}, nt3dmath.Vec3{}), .5, .01)
	if c := at(got, 80, 80); c.R < 200 {
		t.Errorf("the cut shows %v from outside; want its cap", c)
	}
}

// stillDisplacement is a vertex hook that moves nothing.
func stillDisplacement(t *testing.T) *VertexDisplacement {
	t.Helper()
	d, err := NewVertexDisplacement(`
fn nt3dDisplace(in: NT3DVertexInput) -> NT3DVertexOutput { return NT3DVertexOutput(in.position, in.normal); }`, 0, func(in VertexDisplaceInput) VertexDisplaceOutput {
		return VertexDisplaceOutput{Position: in.Position, Normal: in.Normal}
	})
	check(t, err)
	return d
}

// A clipped mesh with a shader hook casts its whole shadow, in both
// renderers, as SetNodeClip says.
func TestGPUNodeClipLeavesAHookedMeshItsShadow(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: Lighting{Ambient: Ambient{Sky: color.RGBA{255, 255, 255, 255}, Ground: color.RGBA{255, 255, 255, 255}, Intensity: .3},
		Lights: []Light{{Direction: nt3dmath.Vec3{X: .4, Z: 1}, Intensity: .8, Shadows: true}}}})
	_, err = s.SetGeometry("floor", quad(4, 0, color.RGBA{255, 255, 255, 255}, nil, false))
	check(t, err)
	box := cube(t, 1, color.RGBA{200, 90, 90, 255})
	box.Displacement = stillDisplacement(t)
	id, err := s.SetGeometry("box", box)
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{Z: 2})))
	check(t, s.SetNodeClip(id, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}))
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 3, 60)
	parityScene(t, sess, s, camera, 1, .02)
}

// Blended points on top of everything are drawn over volumes and
// transparent meshes nearer the camera, alpha blended and additive, in both
// renderers; and a GPU pick of a point on top gives the point's own place.
func TestGPUBlendedPointsOnTopAreOverBlendedWork(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{20, 20, 20}, nt3dmath.Vec3{X: .1, Y: .1, Z: .1})
	for name, style := range map[string]PointStyle{
		"alpha": {Units: PixelUnits, Blend: AlphaBlend}, "additive": {Units: PixelUnits, Blend: AdditiveBlend}, "opaque": {Units: PixelUnits},
	} {
		s := NewScene()
		s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
		id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, OpacityLength: .05, Range: [2]float32{-1, 0}}})
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: -2, Y: -1, Z: 1})))
		_, err = s.SetGeometry("pane", quad(2, 3, color.RGBA{0, 0, 255, 200}, &Material{Alpha: AlphaTransparent}, false))
		check(t, err)
		dots := Geometry{PointStyle: style}
		for _, p := range []nt3dmath.Vec3{{X: -1, Z: -3}, {X: -1, Y: .5, Z: -2}, {X: 1, Z: -3}, {X: 1, Y: .5, Z: -1}} {
			dots.Points = append(dots.Points, Point{Position: p, Radius: 7, Color: color.RGBA{0, 255, 0, 255}})
		}
		id, err = s.SetGeometry("dots", dots)
		check(t, err)
		check(t, s.SetNodeOnTop(id, true))
		camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 2.5, 60)
		got, software := parityScene(t, sess, s, camera, 1, .02)
		f, err := s.Frame(camera, 160, 160)
		check(t, err)
		for i := range dots.Points {
			x, y, _, _ := f.Project(dots.Points[i].Position)
			for where, img := range map[string]image.Image{"the GPU": got, "software": software} {
				if c := at(img, int(x), int(y)); c.G < 230 {
					t.Errorf("%s, %s: point %d on top is drawn %v", name, where, i, c)
				}
			}
		}
		if name != "opaque" {
			continue
		}
		target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
		for i := range dots.Points {
			want := dots.Points[i].Position
			x, y, _, _ := f.Project(want)
			hit := gpuPick(t, dev, sess, f, target, [][2]int{{int(x), int(y)}}, nil)[0]
			off := hit.Position.Sub(want)
			if !hit.Hit || hit.Node != id || off.Dot(off) > .05*.05 || hit.Depth != 0 {
				t.Errorf("a pick of point %d, at %v, gives %v at depth %v (hit %v)", i, want, hit.Position, hit.Depth, hit.Hit)
			}
		}
	}
}
