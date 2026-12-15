// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// clippedScene is a lit sphere, a glass sphere, a textured two-sided panel
// and two cubes of one shared geometry, all under one group, with a floor
// that is not.
func clippedScene(t *testing.T) (*Scene, NodeID, NodeID) {
	t.Helper()
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{20, 24, 40, 255}, Lighting: DefaultLighting()})
	_, err := s.SetGeometry("floor", quad(2.2, -1.2, color.RGBA{90, 90, 110, 255}, nil, false))
	check(t, err)
	group, err := s.Add(Root, "group")
	check(t, err)
	add := func(name string, g Geometry, at nt3dmath.Vec3) NodeID {
		id, err := s.SetGeometry(name, g)
		check(t, err)
		check(t, s.Reparent(id, group))
		check(t, s.SetTransform(id, nt3dmath.Translation(at)))
		return id
	}
	sphere, err := BuildSphere(Sphere{Radius: .8, Color: color.RGBA{220, 120, 60, 255}})
	check(t, err)
	sphere.Material = &Material{Phong: PhongStyle{Specular: .6, Shininess: 30}}
	add("sphere", sphere, nt3dmath.Vec3{})
	glassBall, err := BuildSphere(Sphere{Radius: .5, Color: color.RGBA{80, 200, 255, 120}})
	check(t, err)
	glassBall.Material = &Material{Alpha: AlphaTransparent}
	add("glass", glassBall, nt3dmath.Vec3{X: 1.2, Y: -.4, Z: .5})
	checker := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		c := color.RGBA{250, 250, 250, 255}
		if (i%8+i/8)%2 == 0 {
			c = color.RGBA{30, 160, 60, 255}
		}
		checker.SetRGBA(i%8, i/8, c)
	}
	tex, err := NewTexture(checker)
	check(t, err)
	panel := quad(.9, 0, color.RGBA{255, 255, 255, 255}, &Material{Texture: tex, DoubleSided: true}, false)
	panel.UV = []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	panelID := add("panel", panel, nt3dmath.Vec3{X: -1.3, Y: .5, Z: .3})
	check(t, s.SetTransform(panelID, nt3dmath.Translation(nt3dmath.Vec3{X: -1.3, Y: .5, Z: .3}).Mul(nt3dmath.RotationX(1.1))))
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .6, Y: .6, Z: .6}, Color: color.RGBA{240, 220, 80, 255}})
	check(t, err)
	shared, err := NewSharedGeometry(cube)
	check(t, err)
	var last NodeID
	for i, at := range []nt3dmath.Vec3{{X: -.4, Y: -1.3, Z: .2}, {X: .9, Y: 1.2, Z: -.1}} {
		id, err := s.SetShared([]string{"cube a", "cube b"}[i], shared)
		check(t, err)
		check(t, s.Reparent(id, group))
		check(t, s.SetTransform(id, nt3dmath.Translation(at)))
		last = id
	}
	return s, group, last
}

// The GPU cuts a node's triangles by its clip planes as the software
// renderer does, fragment by fragment: opaque, textured, two-sided and
// transparent meshes, instances of one shared geometry under different
// planes, and with order-independent transparency. It picks through what
// is cut as Scene.Pick does. Moving the planes uploads no geometry.
func TestGPUNodeClipMatchesSoftwareAndPicks(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s, group, cubeB := clippedScene(t)
	camera := Camera{Projection: Perspective, Elevation: 35, Azimuth: 30}.Fit(s.Bounds(), .8)
	frame := func(oit bool) Frame {
		f, err := s.Frame(camera, 160, 128)
		check(t, err)
		f.OIT = oit
		return f
	}
	whole, err := session.RenderToImage(frame(false))
	check(t, err)
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1, Y: .5, Z: .2}, Offset: -.1}, {Normal: nt3dmath.Vec3{Z: -1}, Offset: -.55}}))
	check(t, s.SetNodeClip(cubeB, []ClipPlane{{Normal: nt3dmath.Vec3{X: -1, Z: 1}, Offset: 0}}))
	for _, oit := range []bool{false, true} {
		f := frame(oit)
		got, err := session.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		mean, far := volumeDiff(want, got)
		t.Logf("OIT %v: mean %.3f, %.2f%% far", oit, mean, far*100)
		// Lit and textured surfaces differ by a fraction of a level between the
		// renderers, clipped or not, and an edge pixel may go either way.
		if mean > .5 || far > .01 {
			t.Errorf("OIT %v: the clipped scene differs from software by a mean of %.3f, %.2f%% far", oit, mean, far*100)
		}
		if mean, _ := volumeDiff(whole, got); mean < 1 {
			t.Errorf("OIT %v: the planes changed the picture by only %.3f", oit, mean)
		}
	}

	// Picks: the GPU's agree with the CPU's, cut parts included.
	f := frame(false)
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	pixels := pickGrid(f.Width, f.Height, 6)
	got := gpuPick(t, dev, session, f, target, pixels, nil)
	off, floor := 0, 0
	for i, p := range pixels {
		cpu := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if samePick(got[i], cpu, .05) != "" {
			off++
		}
		if cpu != nil && cpu.Name == "floor" {
			floor++
		}
	}
	if off > len(pixels)/50 {
		t.Errorf("%d of %d GPU picks differ from Scene.Pick in the clipped scene", off, len(pixels))
	}
	check(t, s.SetNodeClip(group, nil))
	check(t, s.SetNodeClip(cubeB, nil))
	unclipped := 0
	fw := frame(false)
	for _, p := range pixels {
		if cpu := s.Pick(camera, fw, float32(p[0])+.5, float32(p[1])+.5, 0); cpu != nil && cpu.Name == "floor" {
			unclipped++
		}
	}
	if floor <= unclipped {
		t.Errorf("%d picks reach the floor through the cut, %d without it: the cut opened nothing", floor, unclipped)
	}

	// A plane that follows a pointer: nothing but the instances' small
	// records is written again.
	if _, err := session.RenderToImage(frame(false)); err != nil {
		t.Fatal(err)
	}
	session.ResetUploadStats()
	for i := range 6 {
		check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1}, Offset: -1 + float32(i)*.3}}))
		if _, err := session.RenderToImage(frame(false)); err != nil {
			t.Fatal(err)
		}
	}
	if stats := session.UploadStats(); stats.EncodeGeometries != 0 || stats.EncodeTextures != 0 {
		t.Errorf("moving a clip plane uploaded %d geometries and %d textures; want none", stats.EncodeGeometries, stats.EncodeTextures)
	}
}

// A volume and a surface under one clipped node are cut along the same
// plane on the GPU as in software.
func TestGPUNodeClipCutsAVolumeAndItsSurface(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	v := testPhantom(t, VolumeInt16, [3]int{40, 36, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	s, id := phantomScene(t, v, VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer})
	bar, ok := s.Find("bar")
	if !ok {
		t.Fatal("no bar")
	}
	group, err := s.Add(Root, "study")
	check(t, err)
	check(t, s.Reparent(id, group))
	check(t, s.Reparent(bar, group))
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1, Y: .3}, Offset: center.X + .3*center.Y - 4}}))
	f, err := s.Frame(Camera{Projection: Perspective, Elevation: 30, Azimuth: 200}.Fit(v.Bounds(), 1), 128, 128)
	check(t, err)
	got, err := r.Render(f)
	check(t, err)
	want, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	if mean, far := volumeDiff(want, got); mean > .5 || far > .01 {
		t.Errorf("differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
}
