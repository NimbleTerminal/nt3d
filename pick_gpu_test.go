// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// pickTarget is a host target for a frame of w×h (a viewport of a larger
// target when vp is not empty).
func pickTarget(t *testing.T, dev *wgpu.Device, w, h int, vp image.Rectangle) GPUTarget {
	t.Helper()
	tw, th := w, h
	if vp != (image.Rectangle{}) {
		tw, th = vp.Max.X, vp.Max.Y
	}
	_, view := createHostTarget(t, dev, tw, th, gputypes.TextureFormatRGBA8Unorm)
	return GPUTarget{Color: view, Format: gputypes.TextureFormatRGBA8Unorm, Width: tw, Height: th, Viewport: vp}
}

// encodePicks records f into target on a fresh encoder (fill, when given,
// records first, as a host's compute does), submits it and marks it with
// MarkSubmitted.
func encodePicks(t *testing.T, dev *wgpu.Device, s *GPUSession, f Frame, target GPUTarget, fill func(*wgpu.CommandEncoder)) {
	t.Helper()
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	if fill != nil {
		fill(enc)
	}
	check(t, s.Encode(f, enc, target))
	submit(t, dev, enc)
	check(t, s.MarkSubmitted())
}

// awaitPicks polls until n results are delivered, waiting on the device
// between polls, and returns them by ticket.
func awaitPicks(t *testing.T, dev *wgpu.Device, s *GPUSession, n int) map[PickTicket]GPUHit {
	t.Helper()
	out := map[PickTicket]GPUHit{}
	for range 100 {
		for _, h := range s.PollPick() {
			if _, dup := out[h.Ticket]; dup {
				t.Fatalf("ticket %d delivered twice", h.Ticket)
			}
			out[h.Ticket] = h
		}
		if len(out) >= n {
			break
		}
		dev.Poll(wgpu.PollWait)
	}
	if len(out) != n {
		t.Fatalf("%d of %d picks delivered", len(out), n)
	}
	return out
}

// gpuPick picks the pixels of a frame in batches of eight, one Encode each,
// and returns the results in pixel order.
func gpuPick(t *testing.T, dev *wgpu.Device, s *GPUSession, f Frame, target GPUTarget, pixels [][2]int, fill func(*wgpu.CommandEncoder)) []GPUHit {
	t.Helper()
	var out []GPUHit
	for len(pixels) > 0 {
		batch := pixels[:min(8, len(pixels))]
		pixels = pixels[len(batch):]
		tickets := make([]PickTicket, len(batch))
		for i, p := range batch {
			var err error
			tickets[i], err = s.RequestPick(target, p[0], p[1])
			check(t, err)
		}
		encodePicks(t, dev, s, f, target, fill)
		got := awaitPicks(t, dev, s, len(batch))
		for i, ticket := range tickets {
			h := got[ticket]
			if h.X != batch[i][0] || h.Y != batch[i][1] {
				t.Fatalf("ticket %d at (%d,%d), requested (%d,%d)", ticket, h.X, h.Y, batch[i][0], batch[i][1])
			}
			out = append(out, h)
		}
	}
	return out
}

// pickGrid is every step-th pixel of a w×h frame.
func pickGrid(w, h, step int) [][2]int {
	var p [][2]int
	for y := step / 2; y < h; y += step {
		for x := step / 2; x < w; x += step {
			p = append(p, [2]int{x, y})
		}
	}
	return p
}

func distance(a, b nt3dmath.Vec3) float32 {
	d := a.Sub(b)
	return float32(math.Sqrt(float64(d.Dot(d))))
}

// samePick reports how a GPU pick differs from the CPU's at the same
// pixel centre, or "" when it agrees: the node, the primitive, and the
// position and depth within tol (world units) and a hair.
func samePick(g GPUHit, c *Hit, tol float32) string {
	switch {
	case !g.Hit && c == nil:
		return ""
	case g.Hit != (c != nil):
		return "hit and miss differ"
	case g.Node != c.Node:
		return "nodes differ"
	case g.Primitive != c.Primitive:
		return "primitives differ"
	case distance(g.Position, c.Position) > tol:
		return "positions differ"
	case abs(g.Depth-c.Depth) > 1e-3:
		return "depths differ"
	}
	return ""
}

// The GPU pick of a lit, supersampled scene of meshes, one instanced,
// agrees with Scene.Pick at the pixel centre: node, primitive, triangle,
// world position and depth, except at a few silhouette pixels.
func TestGPUPickMesh(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s := NewScene()
	sphere, err := BuildSphere(Sphere{Radius: .6, Color: color.RGBA{200, 200, 255, 255}})
	check(t, err)
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .5, Y: .5, Z: .5}, Color: color.RGBA{255, 80, 40, 255}})
	check(t, err)
	_, err = s.SetGeometry("sphere", sphere)
	check(t, err)
	// Two cubes of one geometry, drawn as one instanced draw.
	for i, x := range []float32{-.9, .9} {
		id, err := s.SetGeometry([]string{"cube a", "cube b"}[i], cube)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: x, Y: .3, Z: .4})))
	}
	for _, projection := range []Projection{Perspective, Orthographic} {
		camera := DefaultCamera()
		camera.Projection = projection
		f, err := s.Frame(camera, 96, 80)
		check(t, err)
		f.Supersample = 2
		f.Lighting = DefaultLighting()
		target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
		pixels := pickGrid(f.Width, f.Height, 5)
		got := gpuPick(t, dev, session, f, target, pixels, nil)
		hits, off, index := 0, 0, 0
		nodes := map[NodeID]bool{}
		for i, p := range pixels {
			c := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
			if c != nil {
				hits++
				nodes[c.Node] = true
			}
			if why := samePick(got[i], c, .02); why != "" {
				off++
				t.Logf("%v (%d,%d): %s: gpu %+v cpu %+v", projection, p[0], p[1], why, got[i], c)
				continue
			}
			if c != nil {
				if got[i].Name != c.Name || got[i].Datum != c.Datum || got[i].Stale {
					t.Fatalf("(%d,%d): gpu %+v, cpu %+v", p[0], p[1], got[i], c)
				}
				if got[i].Index == c.Index {
					index++
				}
			}
		}
		if hits < len(pixels)/10 || len(nodes) != 3 {
			t.Fatalf("%v: the CPU hits %d of %d pixels, %d nodes; the view misses the scene", projection, hits, len(pixels), len(nodes))
		}
		if off > len(pixels)/50 {
			t.Fatalf("%v: %d of %d picks differ from Scene.Pick", projection, off, len(pixels))
		}
		t.Logf("%v: %d of %d hits name the CPU's triangle", projection, index, hits)
		// Only a pixel centre on a shared edge may name the neighbour.
		if index < hits-hits/50 {
			t.Fatalf("%v: %d of %d hits name the CPU's triangle", projection, index, hits)
		}
	}
}

// A GPU hit carries the node's data and its world position with the
// frame's Origin added back, as Scene.Pick's Hit does, for a scene placed
// far from zero.
func TestGPUPickDataAndOrigin(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	origin := [3]float64{4.5e6, -1.25e6, 3.0e5}
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .8, Y: .8, Z: .8}, Color: color.RGBA{255, 80, 40, 255}})
	check(t, err)
	id, err := s.SetGeometry("cube", cube)
	check(t, err)
	check(t, s.SetNodeOrigin(id, origin))
	type tag struct{ name string }
	data := &tag{"far cube"}
	check(t, s.SetNodeData(id, data))
	camera := DefaultCamera()
	camera.Projection = Perspective
	camera.Origin = origin
	f, err := s.Frame(camera, 64, 64)
	check(t, err)
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	got := gpuPick(t, dev, session, f, target, [][2]int{{32, 32}}, nil)[0]
	c := s.Pick(camera, f, 32.5, 32.5, 0)
	if c == nil || !got.Hit {
		t.Fatalf("the centre pixel misses the cube: gpu %+v, cpu %+v", got, c)
	}
	if got.Data != any(data) || c.Data != any(data) {
		t.Fatalf("gpu Data %v, cpu Data %v, want %v", got.Data, c.Data, data)
	}
	for k := range 3 {
		if d := got.WorldPosition[k] - c.WorldPosition[k]; d > .02 || d < -.02 {
			t.Fatalf("gpu WorldPosition %v, cpu %v", got.WorldPosition, c.WorldPosition)
		}
		if d := got.WorldPosition[k] - origin[k]; d > 1 || d < -1 {
			t.Fatalf("gpu WorldPosition %v is not near the origin %v", got.WorldPosition, origin)
		}
	}
}

// boxScene is a scene of one node of g, moved by a transform, its frame
// from boxView(n).
func boxScene(t *testing.T, g Geometry, n int) (*Scene, Frame) {
	t.Helper()
	s := NewScene()
	id, err := s.SetGeometry("boxes", g)
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{Y: .2, Z: -.1})))
	f, err := s.Frame(boxView(n), 160, 96)
	check(t, err)
	f.Lighting = DefaultLighting()
	return s, f
}

// boxCentres are the pixels of each box's centre in f.
func boxCentres(f Frame, boxes []Box) [][2]int {
	var p [][2]int
	for _, b := range boxes {
		c := f.Draws[0].world().Point(b.Min.Add(b.Size.Scale(.5)))
		cx, cy, _, w := f.Matrix.Transform(c)
		p = append(p, [2]int{int((cx/w + 1) * float32(f.Width) / 2), int((1 - cy/w) * float32(f.Height) / 2)})
	}
	return p
}

// CPU boxes pick as Scene.Pick does, with their data; GPU boxes, written
// by a host's compute pass into the frame's encoder, pick as the same boxes
// given as Geometry.Boxes do, with the record index and each datum's bits
// as written (NaN patterns among them) from the record.
func TestGPUPickBoxes(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	const n = 12
	boxes := testBoxes(n, 0)
	for i, bits := range []uint32{0x7FC00001, 0x7F800001, 0xFFFFFFFF, 0x7F800000, 1} {
		boxes[1+i].Datum = int(bits)
	}
	ref, f := boxScene(t, Geometry{Boxes: boxes}, n)
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	pixels := append(boxCentres(f, boxes), pickGrid(f.Width, f.Height, 7)...)
	want := make([]*Hit, len(pixels))
	hits := 0
	for i, p := range pixels {
		want[i] = ref.Pick(boxView(n), f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if want[i] != nil {
			hits++
		}
	}
	if hits < n {
		t.Fatalf("the CPU hits %d of %d pixels; the view misses the boxes", hits, len(pixels))
	}
	compare := func(label string, got []GPUHit, node NodeID) {
		t.Helper()
		off := 0
		for i, c := range want {
			g := got[i]
			if c != nil {
				c2 := *c
				c2.Node = node
				c = &c2
			}
			if why := samePick(g, c, .02); why != "" || c != nil && (g.Index != c.Index || g.Datum != c.Datum) {
				off++
				t.Logf("%s (%d,%d): %s: gpu %+v cpu %+v", label, pixels[i][0], pixels[i][1], why, g, c)
			}
		}
		if off > len(pixels)/50 {
			t.Fatalf("%s: %d of %d picks differ from Scene.Pick", label, off, len(pixels))
		}
	}
	compare("CPU boxes", gpuPick(t, dev, session, f, target, pixels, nil), want[0].Node)

	h := newHostBoxes(t, dev, n)
	gs, gf := boxScene(t, Geometry{GPUBoxes: gpuBoxesOf(h, n, n)}, n)
	id, _ := gs.Find("boxes")
	fill := func(enc *wgpu.CommandEncoder) { h.fill(t, dev, enc, boxes, [4]uint32{36, n, 0, 0}) }
	got := gpuPick(t, dev, session, gf, target, pixels, fill)
	for i, g := range got {
		if g.Hit && g.Primitive != BoxPrimitive {
			t.Fatalf("(%d,%d): GPU box pick %+v", pixels[i][0], pixels[i][1], g)
		}
	}
	compare("GPU boxes", got, id)
	// Every hit's datum is its record's, bit for bit, NaN patterns among
	// them; each patterned box is hit.
	seen := map[int]bool{}
	for i, g := range got {
		if !g.Hit {
			continue
		}
		if g.Index >= n || g.Datum != int(uint32(boxes[g.Index].Datum)) {
			t.Fatalf("(%d,%d): %+v, want datum %#x", pixels[i][0], pixels[i][1], g, uint32(boxes[min(g.Index, n-1)].Datum))
		}
		seen[g.Index] = true
	}
	for i := 1; i <= 5; i++ {
		if !seen[i] {
			t.Fatalf("box %d, datum %#x, never picked", i, uint32(boxes[i].Datum))
		}
	}
}

// Review Focus 3: a pixel covered by a near and a far cube picks the near
// one, in either draw order; a background pixel misses.
func TestGPUPickOcclusionAndMiss(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .6, Y: .6, Z: .6}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	camera := DefaultCamera()
	camera.Projection = Perspective
	camera.Elevation, camera.Azimuth = 0, 0
	for _, farFirst := range []bool{true, false} {
		s := NewScene()
		// The camera looks along -X from +X (Elevation and Azimuth 0): near is at
		// larger X.
		place := map[string]float32{"near": 1, "far": -1}
		order := []string{"near", "far"}
		if farFirst {
			order = []string{"far", "near"}
		}
		ids := map[string]NodeID{}
		for _, name := range order {
			id, err := s.SetGeometry(name, cube)
			check(t, err)
			check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: place[name]})))
			ids[name] = id
		}
		f, err := s.Frame(camera, 64, 64)
		check(t, err)
		target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
		got := gpuPick(t, dev, session, f, target, [][2]int{{32, 32}, {1, 1}, {63, 0}}, nil)
		cpu := s.Pick(camera, f, 32.5, 32.5, 0)
		if cpu == nil || cpu.Node != ids["near"] {
			t.Fatalf("farFirst=%v: the CPU picks %+v at the centre, want the near cube", farFirst, cpu)
		}
		if g := got[0]; !g.Hit || g.Node != ids["near"] || g.Name != "near" || g.Primitive != TrianglePrimitive {
			t.Fatalf("farFirst=%v: centre pick %+v, want the near cube", farFirst, g)
		}
		if why := samePick(got[0], cpu, .01); why != "" {
			t.Fatalf("farFirst=%v: %s: gpu %+v cpu %+v", farFirst, why, got[0], cpu)
		}
		for _, g := range got[1:] {
			if g.Hit || g.Node != 0 || g.Name != "" {
				t.Fatalf("farFirst=%v: background pick %+v", farFirst, g)
			}
		}
		// The pass skips, for a pick, the draws whose bounds miss its pixel,
		// and draws both cubes, the far one hidden, for the centre.
		if len(session.g.draws) != 2 {
			t.Fatalf("%d draws, want 2", len(session.g.draws))
		}
		for _, d := range session.g.draws {
			if !pickCulled(f, d, [2]int{1, 1}) || pickCulled(f, d, [2]int{32, 32}) {
				t.Fatalf("farFirst=%v: draw of %d culled at the corner %v, at the centre %v", farFirst, d.index, pickCulled(f, d, [2]int{1, 1}), pickCulled(f, d, [2]int{32, 32}))
			}
		}
	}
}

// A hidden instance is neither reported nor occluding: with the near cube
// of an instanced pair hidden, the centre pick passes through it to the far
// cube, as Scene.Pick does; with both hidden it misses; shown again, the
// near cube is picked.
func TestGPUPickHidden(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: .6, Y: .6, Z: .6}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	camera := DefaultCamera()
	camera.Projection = Perspective
	camera.Elevation, camera.Azimuth = 0, 0
	s := NewScene()
	ids := map[string]NodeID{}
	for name, x := range map[string]float32{"near": 1, "far": -1} {
		id, err := s.SetGeometry(name, cube)
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: x})))
		ids[name] = id
	}
	for _, c := range []struct {
		hidden []string
		want   string // "" for a miss
	}{
		{[]string{"near"}, "far"},
		{[]string{"near", "far"}, ""},
		{nil, "near"},
	} {
		for name, id := range ids {
			check(t, s.SetVisible(id, !slices.Contains(c.hidden, name)))
		}
		f, err := s.Frame(camera, 64, 64)
		check(t, err)
		target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
		g := gpuPick(t, dev, session, f, target, [][2]int{{32, 32}}, nil)[0]
		cpu := s.Pick(camera, f, 32.5, 32.5, 0)
		if c.want == "" {
			if g.Hit || cpu != nil {
				t.Fatalf("hidden %v: gpu %+v cpu %+v, want a miss", c.hidden, g, cpu)
			}
			continue
		}
		if !g.Hit || g.Node != ids[c.want] || g.Name != c.want || g.Stale {
			t.Fatalf("hidden %v: gpu %+v, want the %s cube", c.hidden, g, c.want)
		}
		if why := samePick(g, cpu, .01); why != "" {
			t.Fatalf("hidden %v: %s: gpu %+v cpu %+v", c.hidden, why, g, cpu)
		}
	}
}

// A cutout's clear texels pass picks through to what is behind, where
// Scene.Pick goes through, and its solid texels stop them.
func TestGPUPickCutout(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	stripes := image.NewNRGBA(image.Rect(0, 0, 8, 1))
	for x := range 8 {
		a := uint8(255)
		if x%2 == 1 {
			a = 0
		}
		stripes.SetNRGBA(x, 0, color.NRGBA{128, 128, 128, a})
	}
	tex, err := NewTexture(stripes)
	check(t, err)
	s := NewScene()
	front, err := BuildHeightfield(Heightfield{NX: 2, NY: 2, MinX: -1.5, MaxX: 1.5, MinY: -1.5, MaxY: 1.5, Heights: make([]float32, 4), Material: &Material{Texture: tex, Alpha: AlphaCutout}})
	check(t, err)
	back, err := BuildHeightfield(Heightfield{NX: 2, NY: 2, MinX: -3, MaxX: 3, MinY: -3, MaxY: 3, Heights: make([]float32, 4), Color: color.RGBA{220, 30, 30, 255}})
	check(t, err)
	frontID, err := s.SetGeometry("front", front)
	check(t, err)
	check(t, s.SetTransform(frontID, nt3dmath.Translation(nt3dmath.Vec3{Z: .3})))
	backID, err := s.SetGeometry("back", back)
	check(t, err)
	camera := DefaultCamera()
	camera.Projection, camera.Elevation = Perspective, 89
	f, err := s.Frame(camera, 120, 120)
	check(t, err)
	f.Lighting = even
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	var pixels [][2]int
	for y := 30; y < 90; y += 9 {
		for x := 20; x < 100; x += 3 {
			pixels = append(pixels, [2]int{x, y})
		}
	}
	got := gpuPick(t, dev, session, f, target, pixels, nil)
	agree, through := 0, 0
	for i, p := range pixels {
		c := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if c == nil || !got[i].Hit {
			t.Fatalf("(%d,%d): gpu %+v cpu %+v", p[0], p[1], got[i], c)
		}
		if got[i].Node == c.Node {
			agree++
		}
		if got[i].Node == backID {
			through++
		}
	}
	if through < len(pixels)/3 || through > len(pixels)*2/3 {
		t.Fatalf("%d of %d picks went through the gaps", through, len(pixels))
	}
	if agree < len(pixels)*95/100 {
		t.Fatalf("GPU and CPU picks agree at %d of %d pixels", agree, len(pixels))
	}
}

// A picture-in-picture target: pixels are in target coordinates, those in
// the viewport pick the frame's pixel less its origin, and those outside
// it are misses, without a pass or a readback.
func TestGPUPickViewport(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	_, err = s.SetGeometry("cube", cube)
	check(t, err)
	camera := DefaultCamera()
	f, err := s.Frame(camera, 64, 48)
	check(t, err)
	vp := image.Rect(40, 20, 104, 68)
	target := pickTarget(t, dev, f.Width, f.Height, vp)
	inside := [][2]int{{vp.Min.X + 32, vp.Min.Y + 24}, {vp.Min.X + 1, vp.Min.Y + 1}}
	outside := [][2]int{{32, 24}, {vp.Max.X, vp.Min.Y + 24}, {vp.Min.X + 32, vp.Max.Y}, {-1, -1}}
	got := gpuPick(t, dev, session, f, target, append(inside, outside...), nil)
	for i, p := range inside {
		c := s.Pick(camera, f, float32(p[0]-vp.Min.X)+.5, float32(p[1]-vp.Min.Y)+.5, 0)
		if why := samePick(got[i], c, .02); why != "" {
			t.Fatalf("(%d,%d): %s: gpu %+v cpu %+v", p[0], p[1], why, got[i], c)
		}
	}
	if !got[0].Hit {
		t.Fatalf("the viewport's centre misses: %+v", got[0])
	}
	for i := range outside {
		if g := got[len(inside)+i]; g.Hit {
			t.Fatalf("outside the viewport at (%d,%d): %+v", outside[i][0], outside[i][1], g)
		}
	}
	if session.picks.mapStarts != len(inside) {
		t.Fatalf("%d readbacks for %d picks inside the viewport", session.picks.mapStarts, len(inside))
	}
	// A pick with no view matches any view of its target's size and
	// viewport.
	anyView := target
	anyView.Color = nil
	ticket, err := session.RequestPick(anyView, vp.Min.X+32, vp.Min.Y+24)
	check(t, err)
	encodePicks(t, dev, session, f, target, nil)
	if h := awaitPicks(t, dev, session, 1)[ticket]; !h.Hit || h.Stale {
		t.Fatalf("pick with no view: %+v", h)
	}
}

// An Encode into another target (the host resized: rule 5 makes a session
// one viewport) strands the picks queued for the old one: they are
// delivered as Stale misses, with their request's generation, and their
// capacity is free again.
func TestGPUPickStranded(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	_, err = s.SetGeometry("cube", cube)
	check(t, err)
	small, err := s.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	old := pickTarget(t, dev, small.Width, small.Height, image.Rectangle{})
	session.SetPickGeneration(4)
	var tickets []PickTicket
	for i := range 8 {
		ticket, err := session.RequestPick(old, 32, 28+i)
		check(t, err)
		tickets = append(tickets, ticket)
	}
	session.SetPickGeneration(5)
	large, err := s.Frame(DefaultCamera(), 96, 80)
	check(t, err)
	resized := pickTarget(t, dev, large.Width, large.Height, image.Rectangle{})
	encodePicks(t, dev, session, large, resized, nil)
	got := awaitPicks(t, dev, session, 8)
	for _, ticket := range tickets {
		if h := got[ticket]; h.Hit || !h.Stale || h.Generation != 4 {
			t.Fatalf("stranded pick %+v, want a Stale miss of generation 4", h)
		}
	}
	if session.picks.mapStarts != 0 {
		t.Fatalf("%d readbacks for stranded picks", session.picks.mapStarts)
	}
	ticket, err := session.RequestPick(resized, 48, 40)
	check(t, err)
	encodePicks(t, dev, session, large, resized, nil)
	if h := awaitPicks(t, dev, session, 1)[ticket]; !h.Hit || h.Stale || h.Generation != 5 {
		t.Fatalf("pick on the new target: %+v", h)
	}
}

// Over the tag's reach a geometry picks as a miss, never as another one.
func TestGPUPickTagLimit(t *testing.T) {
	for i, want := range map[int]uint32{0: 1, pickTagLimit - 2: pickTagLimit - 1, pickTagLimit - 1: pickTagLimit, 1 << 25: pickTagLimit} {
		if got := pickTag(i); got != want {
			t.Fatalf("pickTag(%d) = %d, want %d", i, got, want)
		}
	}
	// The ID word's tag bits, all set, are the limit tag; decode reports it
	// as a miss whatever the frame holds.
	if pickTagLimit != 0xFFFFFF || float32(pickTagLimit) != float32(1<<24-1) {
		t.Fatalf("pickTagLimit %#x is not the 24 tag bits, exact as a float", pickTagLimit)
	}
}

// A pick requested at one generation and extracted at another is Stale;
// one requested and extracted at the same generation is not. At most eight
// picks are queued or in flight.
func TestGPUPickStale(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	_, err = s.SetGeometry("cube", cube)
	check(t, err)
	f, err := s.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	session.SetPickGeneration(1)
	old, err := session.RequestPick(target, 32, 32)
	check(t, err)
	session.SetPickGeneration(2)
	fresh, err := session.RequestPick(target, 32, 32)
	check(t, err)
	encodePicks(t, dev, session, f, target, nil)
	got := awaitPicks(t, dev, session, 2)
	if !got[old].Stale || got[fresh].Stale || !got[old].Hit || !got[fresh].Hit {
		t.Fatalf("old %+v, fresh %+v", got[old], got[fresh])
	}
	if got[old].Generation != 2 || got[fresh].Generation != 2 {
		t.Fatalf("generations: old %d, fresh %d, want the extraction's, 2", got[old].Generation, got[fresh].Generation)
	}
	// A pick resolved after the generation moves on reports its
	// extraction's generation, and is not Stale.
	ticket, err := session.RequestPick(target, 32, 32)
	check(t, err)
	encodePicks(t, dev, session, f, target, nil)
	session.SetPickGeneration(3)
	if h := awaitPicks(t, dev, session, 1)[ticket]; h.Stale || h.Generation != 2 || !h.Hit {
		t.Fatalf("pick extracted at 2, delivered at 3: %+v", h)
	}
	if fresh <= old {
		t.Fatalf("tickets %d then %d", old, fresh)
	}
	for i := range 8 {
		if _, err := session.RequestPick(target, i, i); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if _, err := session.RequestPick(target, 0, 0); !errors.Is(err, ErrPickCapacity) {
		t.Fatalf("ninth request: %v, want ErrPickCapacity", err)
	}
	encodePicks(t, dev, session, f, target, nil)
	awaitPicks(t, dev, session, 8)
	if _, err := session.RequestPick(target, 0, 0); err != nil {
		t.Fatalf("after delivery: %v", err)
	}
}

// Nothing is mapped, or delivered, for an Encode the host has not marked
// with MarkSubmitted; a later Encode takes such picks again, and Close is
// safe while maps are in flight.
func TestGPUPickNotSubmitted(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{255, 255, 255, 255}})
	check(t, err)
	_, err = s.SetGeometry("cube", cube)
	check(t, err)
	f, err := s.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
	ticket, err := session.RequestPick(target, 32, 32)
	check(t, err)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, session.Encode(f, enc, target))
	submit(t, dev, enc)
	for range 3 {
		dev.Poll(wgpu.PollWait)
		if got := session.PollPick(); len(got) != 0 {
			t.Fatalf("delivered without MarkSubmitted: %+v", got)
		}
	}
	if session.picks.mapStarts != 0 {
		t.Fatalf("%d maps started without MarkSubmitted", session.picks.mapStarts)
	}
	for i := range session.picks.slots {
		if st := session.picks.slots[i].buf; st != nil && st.MapState() != wgpu.MapStateUnmapped {
			t.Fatalf("slot %d is %v", i, st.MapState())
		}
	}
	// The next Encode takes the pick again; MarkSubmitted then delivers it once.
	encodePicks(t, dev, session, f, target, nil)
	if h := awaitPicks(t, dev, session, 1)[ticket]; !h.Hit || h.Stale {
		t.Fatalf("pick %+v", h)
	}
	if session.picks.mapStarts != 1 {
		t.Fatalf("%d maps started, want 1", session.picks.mapStarts)
	}
	// MarkSubmitted with nothing extracted does nothing.
	check(t, session.MarkSubmitted())
	// Close with maps in flight.
	for i := range 4 {
		_, err := session.RequestPick(target, 30+i, 30)
		check(t, err)
	}
	encodePicks(t, dev, session, f, target, nil)
	check(t, session.Close())
	if got := session.PollPick(); got != nil {
		t.Fatalf("PollPick after Close: %+v", got)
	}
	if _, err := session.RequestPick(target, 1, 1); err == nil {
		t.Fatal("RequestPick after Close succeeded")
	}
	if err := session.MarkSubmitted(); err == nil {
		t.Fatal("MarkSubmitted after Close succeeded")
	}
}

// Opaque points pick as Scene.Pick does at their centres, with their data;
// alpha-blended points are not covered, so a pick there misses.
func TestGPUPickPoints(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	var points []Point
	for i := range 5 {
		points = append(points, Point{Position: nt3dmath.Vec3{Y: float32(i-2) * .5}, Radius: 5, Color: color.RGBA{255, 255, 255, 255}, Datum: 7000 + i})
	}
	for _, blend := range []PointBlend{OpaqueBlend, AlphaBlend} {
		s := NewScene()
		_, err := s.SetGeometry("points", Geometry{Points: points, PointStyle: PointStyle{Blend: blend}})
		check(t, err)
		camera := DefaultCamera()
		f, err := s.Frame(camera, 96, 64)
		check(t, err)
		var pixels [][2]int
		for _, p := range points {
			x, y, _, w := f.Matrix.Transform(p.Position)
			pixels = append(pixels, [2]int{int((x/w + 1) * float32(f.Width) / 2), int((1 - y/w) * float32(f.Height) / 2)})
		}
		target := pickTarget(t, dev, f.Width, f.Height, image.Rectangle{})
		got := gpuPick(t, dev, session, f, target, pixels, nil)
		for i, p := range pixels {
			g := got[i]
			if blend != OpaqueBlend {
				if g.Hit {
					t.Fatalf("blended point %d picked: %+v", i, g)
				}
				continue
			}
			c := s.Pick(camera, f, float32(p[0])+.5, float32(p[1])+.5, 0)
			if c == nil || !g.Hit || g.Primitive != PointPrimitive || g.Index != c.Index || g.Datum != c.Datum || g.Node != c.Node || abs(g.Depth-c.Depth) > 1e-3 {
				t.Fatalf("point %d at (%d,%d): gpu %+v cpu %+v", i, p[0], p[1], g, c)
			}
		}
	}
}

// GPUHit's Index and Datum are ints, as Hit's are: a CPU box's negative
// Datum and a point's Datum past 2³² come back unchanged, as Scene.Pick
// reports them.
func TestGPUPickIntDatum(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	boxes := testBoxes(1, 0)
	boxes[0].Datum = -7
	bs, bf := boxScene(t, Geometry{Boxes: boxes}, 1)
	points := []Point{{Radius: 6, Color: color.RGBA{255, 255, 255, 255}, Datum: 1<<33 + 5}}
	ps := NewScene()
	_, err = ps.SetGeometry("points", Geometry{Points: points})
	check(t, err)
	pf, err := ps.Frame(DefaultCamera(), 96, 64)
	check(t, err)
	for _, c := range []struct {
		name   string
		s      *Scene
		camera Camera
		f      Frame
		at     nt3dmath.Vec3
		want   int
	}{
		{"box", bs, boxView(1), bf, boxes[0].Min.Add(boxes[0].Size.Scale(.5)), -7},
		{"point", ps, DefaultCamera(), pf, nt3dmath.Vec3{}, 1<<33 + 5},
	} {
		x, y, _, w := c.f.Matrix.Transform(c.f.Draws[0].world().Point(c.at))
		p := [2]int{int((x/w + 1) * float32(c.f.Width) / 2), int((1 - y/w) * float32(c.f.Height) / 2)}
		target := pickTarget(t, dev, c.f.Width, c.f.Height, image.Rectangle{})
		g := gpuPick(t, dev, session, c.f, target, [][2]int{p}, nil)[0]
		h := c.s.Pick(c.camera, c.f, float32(p[0])+.5, float32(p[1])+.5, 0)
		if h == nil || !g.Hit || g.Datum != c.want || h.Datum != c.want || g.Index != h.Index {
			t.Fatalf("%s at %v: gpu %+v, cpu %+v, want datum %d", c.name, p, g, h, c.want)
		}
	}
}
