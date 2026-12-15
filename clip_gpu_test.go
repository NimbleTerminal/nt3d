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

// The GPU cuts everything a clipped node draws where the software renderer
// does: boxes, lines, arrows, opaque, blended and sprite points, an outlined
// sphere, a textured two-sided panel, and the shadows they all cast; and
// picks through what is cut as Scene.Pick does.
func TestGPUNodeClipCutsEveryPrimitiveAndShadows(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s, group, _ := clippedScene(t)
	s.SetLook(Look{Background: color.RGBA{20, 24, 40, 255}, Lighting: Lighting{
		Ambient: Ambient{Sky: color.RGBA{255, 255, 255, 255}, Ground: color.RGBA{160, 160, 170, 255}, Intensity: .35},
		Lights:  []Light{{Direction: nt3dmath.Vec3{X: .3, Y: -.2, Z: 1}, Intensity: .9, Shadows: true}},
	}})
	add := func(name string, g Geometry) NodeID {
		id, err := s.SetGeometry(name, g)
		check(t, err)
		check(t, s.Reparent(id, group))
		return id
	}
	white := color.RGBA{255, 255, 255, 255}
	marks := Geometry{LineWidth: 3,
		Boxes:  []Box{{Min: nt3dmath.Vec3{X: -1.8, Y: -1.9, Z: -.4}, Size: nt3dmath.Vec3{X: 3.4, Y: .3, Z: .5}, Color: color.RGBA{120, 200, 90, 255}}},
		Arrows: []Arrow{{Start: nt3dmath.Vec3{X: -1.9, Y: 1.8, Z: .6}, End: nt3dmath.Vec3{X: 1.9, Y: 1.5, Z: .2}, Width: 3, HeadSize: 9, Color: color.RGBA{255, 220, 0, 255}}},
	}
	for i := range 8 {
		y := -1.6 + float32(i)*.45
		marks.Lines = append(marks.Lines, Vertex{Position: nt3dmath.Vec3{X: -2, Y: y, Z: .9}, Color: white}, Vertex{Position: nt3dmath.Vec3{X: 2, Y: y + .3, Z: .7}, Color: color.RGBA{255, 80, 200, 255}})
	}
	add("marks", marks)
	for name, style := range map[string]PointStyle{
		"discs":    {Units: PixelUnits},
		"blended":  {Units: PixelUnits, Blend: AlphaBlend},
		"additive": {Units: WorldUnits, Blend: AdditiveBlend},
	} {
		g := Geometry{PointStyle: style}
		z := map[string]float32{"discs": 1.1, "blended": 1.3, "additive": 1.5}[name]
		for i := range 60 {
			x, y := -2+float32(i%10)*.44, -1.2+float32(i/10)*.44
			p := Point{Position: nt3dmath.Vec3{X: x, Y: y, Z: z}, Radius: 3, Color: color.RGBA{uint8(40 * (i % 6)), 200, 255, 200}}
			if style.Units == WorldUnits {
				p.Radius = .09
			}
			g.Points = append(g.Points, p)
		}
		add(name, g)
	}
	outlined, err := BuildSphere(Sphere{Radius: .45, Color: color.RGBA{250, 250, 250, 255}})
	check(t, err)
	outlined.Outline = OutlineStyle{Width: 3, Color: color.RGBA{0, 0, 0, 255}}
	check(t, s.SetTransform(add("outlined", outlined), nt3dmath.Translation(nt3dmath.Vec3{X: .2, Y: -.9, Z: 1.2})))

	camera := Camera{Projection: Perspective, Elevation: 40, Azimuth: 25}.Fit(s.Bounds(), .85)
	frame := func() Frame {
		f, err := s.Frame(camera, 200, 160)
		check(t, err)
		return f
	}
	whole, err := session.RenderToImage(frame())
	check(t, err)
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1, Y: .4, Z: .1}, Offset: .05}}))
	f := frame()
	got, err := session.RenderToImage(f)
	check(t, err)
	want, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	mean, far := volumeDiff(want, got)
	t.Logf("mean %.3f, %.2f%% far", mean, far*100)
	// Lines, points and outlines are a pixel or two wide, and the two
	// renderers place their edges a fraction of a pixel apart: more pixels
	// differ outright than in a scene of surfaces alone.
	if mean > 1.5 || far > .03 {
		t.Errorf("the clipped scene differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
	unclipped, err := NewSoftwareRenderer().Render(func() Frame { check(t, s.SetNodeClip(group, nil)); return frame() }())
	check(t, err)
	check(t, s.SetNodeClip(group, []ClipPlane{{Normal: nt3dmath.Vec3{X: 1, Y: .4, Z: .1}, Offset: .05}}))
	base, baseFar := volumeDiff(unclipped, whole)
	if mean > base+.6 || far > baseFar+.012 {
		t.Errorf("clipped, the renderers differ by %.3f and %.2f%%; whole, by %.3f and %.2f%%: the cut adds too much", mean, far*100, base, baseFar*100)
	}
	if changed, _ := volumeDiff(whole, got); changed < 2 {
		t.Errorf("the plane changed the picture by only %.3f", changed)
	}
	// The GPU picks meshes, boxes and opaque points, and Scene.Pick lines,
	// arrows and blended points besides, so the two differ where those are,
	// cut or not: the cut must add next to nothing to that.
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	pixels := pickGrid(f.Width, f.Height, 7)
	differing := func(f Frame) (off int) {
		picks := gpuPick(t, dev, session, f, target, pixels, nil)
		for i, p := range pixels {
			if samePick(picks[i], s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0), .05) != "" {
				off++
			}
		}
		return off
	}
	clipped := differing(f)
	check(t, s.SetNodeClip(group, nil))
	if plain := differing(frame()); clipped > plain+len(pixels)/50 {
		t.Errorf("%d of %d GPU picks differ from Scene.Pick in the clipped scene, and %d in the whole one", clipped, len(pixels), plain)
	}
}

// The GPU draws a node's lines, arrows and points on top of everything as
// the software renderer does, over surfaces and over a volume, and picks
// its points there.
func TestGPUNodeOnTopMatchesSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	v := testPhantom(t, VolumeUint8, [3]int{40, 36, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	s, _ := phantomScene(t, v, VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer})
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	marks := Geometry{LineWidth: 3,
		Lines:  CrosshairLines(center, 14, color.RGBA{255, 230, 0, 255}),
		Arrows: []Arrow{{Start: center.Add(nt3dmath.Vec3{X: -12, Y: 6}), End: center.Add(nt3dmath.Vec3{X: 10, Y: -8, Z: 5}), Width: 3, HeadSize: 9, Color: color.RGBA{0, 255, 160, 255}}},
	}
	id, err := s.SetGeometry("marks", marks)
	check(t, err)
	dots := Geometry{PointStyle: PointStyle{Units: PixelUnits}}
	for i := range 12 {
		dots.Points = append(dots.Points, Point{Position: center.Add(nt3dmath.Vec3{X: float32(i-6) * 2.5, Y: float32(i%3-1) * 4, Z: -3}), Radius: 4, Color: color.RGBA{255, 80, 200, 255}})
	}
	dotsID, err := s.SetGeometry("dots", dots)
	check(t, err)
	camera := Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(v.Bounds(), 1)
	render := func() (Frame, image.Image, image.Image) {
		f, err := s.Frame(camera, 160, 160)
		check(t, err)
		got, err := session.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		return f, got, want
	}
	_, hidden, _ := render()
	check(t, s.SetNodeOnTop(id, true))
	check(t, s.SetNodeOnTop(dotsID, true))
	f, got, want := render()
	mean, far := volumeDiff(want, got)
	t.Logf("mean %.3f, %.2f%% far", mean, far*100)
	if mean > 1 || far > .02 {
		t.Errorf("on top, differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
	if changed, _ := volumeDiff(hidden, got); changed < .3 {
		t.Errorf("putting the marks on top changed the picture by only %.3f", changed)
	}
	// A point behind the bar is picked through it.
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	found := 0
	for i := range dots.Points {
		x, y, _, ok := f.Project(dots.Points[i].Position)
		if !ok {
			continue
		}
		picks := gpuPick(t, dev, session, f, target, [][2]int{{int(x), int(y)}}, nil)
		if picks[0].Hit && picks[0].Node == dotsID {
			found++
		}
	}
	if found != len(dots.Points) {
		t.Errorf("%d of %d points on top were picked on the GPU", found, len(dots.Points))
	}
}

// The GPU caps the cuts through a clipped node's meshes as the software
// renderer does: a lit ball, a textured box and two instances of a shared
// cube, cut by two planes at once, each showing its cap where its inside
// would show; and a plane that moves uploads nothing for its cap.
func TestGPUClipCapMatchesSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s, group, _ := clippedScene(t)
	checker := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range 16 {
		checker.SetRGBA(i%4, i/4, color.RGBA{uint8(60 * (i % 4)), 200, uint8(255 - 60*(i/4)), 255})
	}
	tex, err := NewTexture(checker)
	check(t, err)
	crate, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .9, Y: .9, Z: .9}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	crate.Material = &Material{Texture: tex}
	crate.UV = make([]UV, len(crate.Vertices))
	for i := range crate.UV {
		crate.UV[i] = UV{float32(i % 2), float32(i / 2 % 2)}
	}
	id, err := s.SetGeometry("crate", crate)
	check(t, err)
	check(t, s.Reparent(id, group))
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: .2, Y: 1.1, Z: .1}).Mul(nt3dmath.RotationZ(.5))))
	camera := Camera{Projection: Perspective, Elevation: 40, Azimuth: 30}.Fit(s.Bounds(), .8)
	planes := func(offset float32) []ClipPlane {
		return []ClipPlane{{Normal: nt3dmath.Vec3{X: -1, Y: -.5, Z: -.6}, Offset: offset}, {Normal: nt3dmath.Vec3{Z: -1}, Offset: -.35}}
	}
	check(t, s.SetNodeClip(group, planes(-.1)))
	frame := func() Frame {
		f, err := s.Frame(camera, 200, 160)
		check(t, err)
		return f
	}
	open, err := session.RenderToImage(frame())
	check(t, err)
	check(t, s.SetNodeClipCap(group, ClipCap{Color: color.RGBA{255, 235, 200, 255}}))
	f := frame()
	got, err := session.RenderToImage(f)
	check(t, err)
	want, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	mean, far := volumeDiff(want, got)
	t.Logf("mean %.3f, %.2f%% far", mean, far*100)
	if mean > .6 || far > .012 {
		t.Errorf("the capped scene differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
	if changed, _ := volumeDiff(open, got); changed < 1 {
		t.Errorf("the caps changed the picture by only %.3f", changed)
	}
	session.ResetUploadStats()
	for i := range 6 {
		check(t, s.SetNodeClip(group, planes(-.5+float32(i)*.15)))
		if _, err := session.RenderToImage(frame()); err != nil {
			t.Fatal(err)
		}
	}
	if stats := session.UploadStats(); stats.EncodeGeometries != 0 || stats.EncodeTextures != 0 {
		t.Errorf("moving a capped plane uploaded %d geometries and %d textures", stats.EncodeGeometries, stats.EncodeTextures)
	}
}
