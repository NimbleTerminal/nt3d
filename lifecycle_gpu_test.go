// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Lifecycle tests: the external textures, GPU boxes and GPU picks of one
// scene, through replacement mid-flight, Close with picks pending, two
// sessions sharing them, and a resize.

const lifecycleTex = 16

// lifecycleScene is GPU boxes gb at node 0 (boxScene's transform and
// view), over an unlit floor quad textured with tex, framed for n boxes.
func lifecycleScene(t *testing.T, gb *GPUBoxes, tex *Texture, n int) (*Scene, NodeID, Camera) {
	t.Helper()
	s := NewScene()
	boxes, err := s.SetGeometry("boxes", Geometry{GPUBoxes: gb})
	check(t, err)
	check(t, s.SetTransform(boxes, nt3dmath.Translation(nt3dmath.Vec3{Y: .2, Z: -.1})))
	x0, x1 := float32(-1), float32(n+1)
	white := color.RGBA{255, 255, 255, 255}
	floor := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: x0, Y: 3, Z: -.3}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: x1, Y: 3, Z: -.3}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: x1, Y: -1, Z: -.3}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
			{Position: nt3dmath.Vec3{X: x0, Y: -1, Z: -.3}, Normal: nt3dmath.Vec3{Z: 1}, Color: white},
		},
		Indices:  []uint32{3, 2, 1, 3, 1, 0},
		UV:       []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Material: &Material{Texture: tex, Shading: ShadeUnlit},
	}
	floor.Bounds = GeometryBounds(floor)
	_, err = s.SetGeometry("floor", floor)
	check(t, err)
	return s, boxes, boxView(n)
}

func lifecycleFrame(t *testing.T, s *Scene, c Camera, w, h int) Frame {
	t.Helper()
	f, err := s.Frame(c, w, h)
	check(t, err)
	f.Lighting = DefaultLighting()
	return f
}

// lifecycleAssets fills two box sets and two external views in one
// submission: A, n boxes in n slots, a compute-written unorm view (decoded
// each frame); B, m boxes in m+2 slots, an RGBA16Float view.
type lifecycleAssets struct {
	boxesA, boxesB []Box
	hostA, hostB   hostBoxes
	gbA, gbB       *GPUBoxes
	viewA, viewB   *wgpu.TextureView
}

func newLifecycleAssets(t *testing.T, dev *wgpu.Device, n, m int) lifecycleAssets {
	t.Helper()
	a := lifecycleAssets{boxesA: testBoxes(n, 0), boxesB: testBoxes(m, 3)}
	a.hostA, a.hostB = newHostBoxes(t, dev, n), newHostBoxes(t, dev, m+2)
	a.gbA, a.gbB = gpuBoxesOf(a.hostA, uint32(n), max(n, m)), gpuBoxesOf(a.hostB, uint32(m+2), max(n, m))
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	a.hostA.fill(t, dev, enc, a.boxesA, [4]uint32{36, uint32(n), 0, 0})
	a.hostB.fill(t, dev, enc, a.boxesB, [4]uint32{36, uint32(m), 0, 0})
	a.viewA = hostExternal(t, dev, enc, lifecycleTex, lifecycleTex, 0, gputypes.TextureFormatRGBA8Unorm)
	a.viewB = hostExternal(t, dev, enc, lifecycleTex, lifecycleTex, 7, gputypes.TextureFormatRGBA16Float)
	submit(t, dev, enc)
	return a
}

// freshRender renders f through a session of its own, the reference.
func freshRender(t *testing.T, dev *wgpu.Device, f Frame) *image.NRGBA {
	t.Helper()
	img := renderBoxes(t, dev, f, nil)
	if covered(img) < 1500 {
		t.Fatalf("reference covers %d pixels", covered(img))
	}
	return img
}

// boxDraw is the session's GPU box draw.
func boxDraw(t *testing.T, s *GPUSession) *gpuBoxDraw {
	t.Helper()
	for _, d := range s.g.draws {
		if d.set.gpuBoxes != nil {
			return d.set.gpuBoxes
		}
	}
	t.Fatal("no GPU box draw")
	return nil
}

func externalViews(s *GPUSession) map[*wgpu.TextureView]int {
	views := map[*wgpu.TextureView]int{}
	for key := range s.g.externals {
		views[key.view]++
	}
	return views
}

// Frame N is encoded with boxes A and view A; the host then swaps both to
// B (a different capacity and format), and only then submits N. The
// submission succeeds, so nothing N references was released; N shows A,
// N+1 shows B and retires A's bind groups; the host may then release A's
// buffers and view, and N+2 still renders.
func TestGPULifecycleReplaceInFlight(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n, m = 8, 10
	a := newLifecycleAssets(t, dev, n, m)
	tex, err := NewExternalTexture(a.viewA, gputypes.TextureFormatRGBA8Unorm, externalPattern(lifecycleTex, lifecycleTex, 0))
	check(t, err)
	s, boxes, camera := lifecycleScene(t, a.gbA, tex, m)
	fA := lifecycleFrame(t, s, camera, 160, 96)
	wantA := freshRender(t, dev, fA)

	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	target, targetView := createHostTarget(t, dev, 160, 96, gputypes.TextureFormatRGBA8Unorm)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, session.Encode(fA, enc, GPUTarget{Color: targetView, Format: gputypes.TextureFormatRGBA8Unorm, Width: 160, Height: 96}))
	cmd, err := enc.Finish()
	check(t, err)

	// The swap, with frame N in flight.
	check(t, tex.SetExternalView(a.viewB, gputypes.TextureFormatRGBA16Float))
	check(t, s.SetNodeGeometry(boxes, Geometry{GPUBoxes: a.gbB}))
	fB := lifecycleFrame(t, s, camera, 160, 96)
	if got := externalViews(session); got[a.viewA] != 1 || len(got) != 1 {
		t.Fatalf("after the swap, cached views = %v, want only A", got)
	}
	if d := boxDraw(t, session); d.key.records != a.hostA.records || d.bind == nil || d.clamp == nil {
		t.Fatalf("after the swap, the box draw holds %+v, want A's bind groups", d.key)
	}
	if _, err := dev.Queue().Submit(cmd); err != nil {
		t.Fatalf("submitting frame N after the swap: %v", err)
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
	comparePattern(t, "frame N (A)", readHostTarget(t, dev, target, 160, 96, gputypes.TextureFormatRGBA8Unorm, false), wantA)

	wantB := freshRender(t, dev, fB)
	if string(wantA.Pix) == string(wantB.Pix) {
		t.Fatal("A and B render alike; the test proves nothing")
	}
	comparePattern(t, "frame N+1 (B)", encodeExternal(t, dev, session, fB, nil), wantB)
	if got := externalViews(session); got[a.viewB] != 1 || len(got) != 1 {
		t.Fatalf("after frame N+1, cached views = %v, want only B", got)
	}
	if d := boxDraw(t, session); d.key.records != a.hostB.records || d.key.capacity != m+2 {
		t.Fatalf("after frame N+1, the box draw holds %+v, want B's", d.key)
	}

	// A is the host's to release now.
	a.hostA.records.Release()
	a.hostA.indirect.Release()
	a.viewA.Release()
	comparePattern(t, "frame N+2 (B, A released)", encodeExternal(t, dev, session, fB, nil), wantB)
}

// pickerCleared fails unless a closed session's picker holds nothing:
// no request, miss, slot, target or pipeline.
func pickerCleared(t *testing.T, s *GPUSession) {
	t.Helper()
	p := &s.picks
	if len(p.queue)+len(p.misses)+len(p.encoded) != 0 || p.pending() != 0 {
		t.Fatalf("closed picker holds %d queued, %d misses, %d encoded", len(p.queue), len(p.misses), len(p.encoded))
	}
	for i, slot := range p.slots {
		if slot != (pickSlot{}) {
			t.Fatalf("closed picker slot %d = %+v", i, slot)
		}
	}
	if p.ids != nil || p.depth != nil || p.idView != nil || p.depthView != nil || p.mesh != nil || p.box != nil || p.point != nil || p.texture != nil || p.cutout != nil {
		t.Fatal("closed picker keeps its targets or pipelines")
	}
	if len(s.g.externals) != 0 || s.g.draws != nil || s.g.blendDraw != nil || s.g.sortedRuns != nil {
		t.Fatalf("closed session keeps %d external entries, %d draws, %d blended draws, %d sorted runs", len(s.g.externals), len(s.g.draws), len(s.g.blendDraw), len(s.g.sortedRuns))
	}
}

// closedCalls fails unless every call on a closed session errors (PollPick
// returns nothing) and Close stays a no-op.
func closedCalls(t *testing.T, dev *wgpu.Device, s *GPUSession, f Frame, target GPUTarget) {
	t.Helper()
	if _, err := s.RequestPick(target, 1, 1); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("RequestPick after Close: %v", err)
	}
	if err := s.MarkSubmitted(); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("MarkSubmitted after Close: %v", err)
	}
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	if err := s.Encode(f, enc, target); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("Encode after Close: %v", err)
	}
	enc.DiscardEncoding()
	if err := s.Render(f, target); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("Render after Close: %v", err)
	}
	if got := s.PollPick(); got != nil {
		t.Fatalf("PollPick after Close: %v", got)
	}
	s.SetPickGeneration(9) // Harmless.
	check(t, s.Close())
}

// Close with picks queued, extracted and unsubmitted, or mapping (with an
// undelivered miss beside them): no panic, nothing kept, and every later
// call errors.
func TestGPULifecycleClosePendingPicks(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 8
	a := newLifecycleAssets(t, dev, n, n)
	tex, err := NewExternalTexture(a.viewA, gputypes.TextureFormatRGBA8Unorm, externalPattern(lifecycleTex, lifecycleTex, 0))
	check(t, err)
	s, _, camera := lifecycleScene(t, a.gbA, tex, n)
	// Blended content too, a transparent mesh and alpha points, so the
	// frame's blended draws and sorted runs are not empty before Close.
	glass, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: color.RGBA{120, 200, 255, 120}, Material: &Material{Alpha: AlphaTransparent}})
	check(t, err)
	_, err = s.SetGeometry("glass", glass)
	check(t, err)
	var points []Point
	for i := range 6 {
		points = append(points, Point{Position: nt3dmath.Vec3{X: float32(i), Y: 2.5, Z: 1}, Radius: 6, Color: color.RGBA{255, 80, 80, 128}})
	}
	_, err = s.SetGeometry("haze", Geometry{Points: points, PointStyle: PointStyle{Shape: SoftPoint, Blend: AlphaBlend}})
	check(t, err)
	f := lifecycleFrame(t, s, camera, 160, 96)
	centres := boxCentres(f, a.boxesA)
	target := pickTarget(t, dev, 160, 96, image.Rectangle{})
	// blended fails unless the session's last frame drew blended content.
	blended := func(t *testing.T, s *GPUSession) {
		t.Helper()
		if len(s.g.blendDraw) == 0 || len(s.g.sortedRuns) == 0 {
			t.Fatalf("the frame has %d blended draws and %d sorted runs; the Close check proves nothing", len(s.g.blendDraw), len(s.g.sortedRuns))
		}
	}

	t.Run("queued", func(t *testing.T) {
		session, err := NewGPUSession(dev)
		check(t, err)
		encodePicks(t, dev, session, f, target, nil) // Resources made.
		blended(t, session)
		for _, c := range centres[:3] {
			_, err := session.RequestPick(target, c[0], c[1])
			check(t, err)
		}
		check(t, session.Close())
		pickerCleared(t, session)
		closedCalls(t, dev, session, f, target)
	})
	t.Run("extracted", func(t *testing.T) {
		session, err := NewGPUSession(dev)
		check(t, err)
		for _, c := range centres[:4] {
			_, err := session.RequestPick(target, c[0], c[1])
			check(t, err)
		}
		enc, err := dev.CreateCommandEncoder(nil)
		check(t, err)
		check(t, session.Encode(f, enc, target))
		blended(t, session)
		if len(session.picks.encoded) != 4 {
			t.Fatalf("%d picks extracted, want 4", len(session.picks.encoded))
		}
		enc.DiscardEncoding() // The host abandons the frame.
		check(t, session.Close())
		pickerCleared(t, session)
		closedCalls(t, dev, session, f, target)
	})
	t.Run("mapping", func(t *testing.T) {
		session, err := NewGPUSession(dev)
		check(t, err)
		for _, c := range centres[:5] {
			_, err := session.RequestPick(target, c[0], c[1])
			check(t, err)
		}
		_, err = session.RequestPick(target, 500, 500) // A miss, resolved without a slot.
		check(t, err)
		encodePicks(t, dev, session, f, target, nil)
		blended(t, session)
		mapping := 0
		for _, slot := range session.picks.slots {
			if slot.state == pickMapping {
				mapping++
			}
		}
		if mapping != 5 || len(session.picks.misses) != 1 {
			t.Fatalf("%d slots mapping and %d misses, want 5 and 1", mapping, len(session.picks.misses))
		}
		_, err = session.RequestPick(target, centres[5][0], centres[5][1]) // And one queued.
		check(t, err)
		check(t, session.Close())
		pickerCleared(t, session)
		closedCalls(t, dev, session, f, target)
	})

	// The device survives: a new session picks.
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	for i, h := range gpuPick(t, dev, session, f, target, centres[:2], nil) {
		if !boxHit(h, a.boxesA) {
			t.Fatalf("pick %d after the closes: %+v", i, h)
		}
	}
}

// Two sessions on one device draw one scene, its external texture's view
// and GPU box buffers shared, into one encoder (one viewport each): both
// render it and pick it. Closing one leaves the other drawing, picking and
// following a view swap.
func TestGPULifecycleTwoSessionsSharedView(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 8
	a := newLifecycleAssets(t, dev, n, n)
	tex, err := NewExternalTexture(a.viewA, gputypes.TextureFormatRGBA8Unorm, externalPattern(lifecycleTex, lifecycleTex, 0))
	check(t, err)
	s, _, camera := lifecycleScene(t, a.gbA, tex, n)
	f := lifecycleFrame(t, s, camera, 160, 96)
	want := freshRender(t, dev, f)
	centres := boxCentres(f, a.boxesA)

	one, err := NewGPUSession(dev)
	check(t, err)
	defer one.Close()
	two, err := NewGPUSession(dev)
	check(t, err)
	defer two.Close()
	const format = gputypes.TextureFormatRGBA8Unorm
	// One target, two viewports side by side: one's on the left, two's on
	// the right.
	vpOne, vpTwo := image.Rect(0, 0, 160, 96), image.Rect(160, 0, 320, 96)
	tex2, view2 := createHostTarget(t, dev, 320, 96, format)
	targetOne := GPUTarget{Color: view2, Format: format, Width: 320, Height: 96, Viewport: vpOne}
	targetTwo := GPUTarget{Color: view2, Format: format, Width: 320, Height: 96, Viewport: vpTwo}
	tOne, err := one.RequestPick(targetOne, centres[2][0], centres[2][1])
	check(t, err)
	tTwo, err := two.RequestPick(targetTwo, vpTwo.Min.X+centres[5][0], centres[5][1])
	check(t, err)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, one.Encode(f, enc, targetOne))
	check(t, two.Encode(f, enc, targetTwo))
	submit(t, dev, enc)
	check(t, one.MarkSubmitted())
	check(t, two.MarkSubmitted())
	img := readHostTarget(t, dev, tex2, 320, 96, format, false)
	comparePattern(t, "session one", img.SubImage(vpOne).(*image.NRGBA), want)
	comparePattern(t, "session two", shift(img.SubImage(vpTwo).(*image.NRGBA)), want)
	if h := awaitPicks(t, dev, one, 1)[tOne]; !boxHit(h, a.boxesA) {
		t.Fatalf("session one's pick: %+v", h)
	}
	if h := awaitPicks(t, dev, two, 1)[tTwo]; !boxHit(h, a.boxesA) {
		t.Fatalf("session two's pick: %+v", h)
	}

	check(t, one.Close())
	comparePattern(t, "session two after one's Close", encodeExternal(t, dev, two, f, nil), want)
	target := pickTarget(t, dev, 160, 96, image.Rectangle{})
	if h := gpuPick(t, dev, two, f, target, centres[3:4], nil)[0]; !boxHit(h, a.boxesA) {
		t.Fatalf("session two's pick after one's Close: %+v", h)
	}
	check(t, tex.SetExternalView(a.viewB, gputypes.TextureFormatRGBA16Float))
	fB := lifecycleFrame(t, s, camera, 160, 96)
	comparePattern(t, "session two after the swap", encodeExternal(t, dev, two, fB, nil), freshRender(t, dev, fB))
}

// boxHit reports whether h hit a GPU box of boxes, its datum the record's.
// (A box centre may show a nearer box, so the index is not the centre's.)
func boxHit(h GPUHit, boxes []Box) bool {
	return h.Hit && h.Primitive == BoxPrimitive && h.Name == "boxes" && h.Index < len(boxes) && h.Datum == int(uint32(boxes[h.Index].Datum))
}

// shift moves img's bounds to the origin.
func shift(img *image.NRGBA) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		copy(out.Pix[y*out.Stride:], img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):img.PixOffset(b.Max.X, b.Min.Y+y)])
	}
	return out
}

// A resize: picks queued against the old size are delivered as Stale
// misses of their request's generation, with no readback (M4-R8); the
// frame at the new size renders as a fresh session renders it; picks at
// the new size hit, not Stale.
func TestGPULifecycleResize(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	const n = 8
	a := newLifecycleAssets(t, dev, n, n)
	tex, err := NewExternalTexture(a.viewA, gputypes.TextureFormatRGBA8Unorm, externalPattern(lifecycleTex, lifecycleTex, 0))
	check(t, err)
	s, _, camera := lifecycleScene(t, a.gbA, tex, n)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	small := lifecycleFrame(t, s, camera, 160, 96)
	old := pickTarget(t, dev, 160, 96, image.Rectangle{})
	session.SetPickGeneration(1)
	if h := gpuPick(t, dev, session, small, old, boxCentres(small, a.boxesA)[:1], nil)[0]; !boxHit(h, a.boxesA) {
		t.Fatalf("pick before the resize: %+v", h)
	}
	starts := session.picks.mapStarts
	var stranded []PickTicket
	for _, c := range boxCentres(small, a.boxesA)[1:4] {
		ticket, err := session.RequestPick(GPUTarget{Width: 160, Height: 96}, c[0], c[1]) // A swapchain's nil view.
		check(t, err)
		stranded = append(stranded, ticket)
	}

	session.SetPickGeneration(2)
	large := lifecycleFrame(t, s, camera, 240, 150)
	tex2, view2 := createHostTarget(t, dev, 240, 150, gputypes.TextureFormatRGBA8Unorm)
	resized := GPUTarget{Color: view2, Format: gputypes.TextureFormatRGBA8Unorm, Width: 240, Height: 150}
	encodePicks(t, dev, session, large, resized, nil)
	got := awaitPicks(t, dev, session, len(stranded))
	for _, ticket := range stranded {
		if h := got[ticket]; h.Hit || !h.Stale || h.Generation != 1 {
			t.Fatalf("pick queued before the resize: %+v, want a Stale miss of generation 1", h)
		}
	}
	if session.picks.mapStarts != starts {
		t.Fatalf("%d readbacks for stranded picks", session.picks.mapStarts-starts)
	}
	comparePattern(t, "after the resize", readHostTarget(t, dev, tex2, 240, 150, gputypes.TextureFormatRGBA8Unorm, false), freshRender(t, dev, large))

	centres := boxCentres(large, a.boxesA)
	for i, h := range gpuPick(t, dev, session, large, resized, centres, nil) {
		if !boxHit(h, a.boxesA) || h.Stale || h.Generation != 2 {
			t.Fatalf("pick %d after the resize: %+v", i, h)
		}
	}
}
