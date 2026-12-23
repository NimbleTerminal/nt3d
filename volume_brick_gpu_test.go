// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// brickedDevice is a device whose 3D textures are held to limit a side for
// the test, so that a small volume is drawn in bricks.
func brickedDevice(t *testing.T, limit uint32) *wgpu.Device {
	t.Helper()
	_, _, dev := newTestHostDevice(t)
	real := volumeTextureLimit
	volumeTextureLimit = func(*wgpu.Device) uint32 { return limit }
	t.Cleanup(func() { volumeTextureLimit = real })
	return dev
}

// softwareWithout draws a frame in software as a session that holds only
// some of a volume's bricks draws it: the bricks it lacks from its coarse
// copy of them, or not at all. The session's bricks must have been made
// with keepCoarseView set.
func softwareWithout(t *testing.T, sess *GPUSession, v *Volume, f Frame) image.Image {
	t.Helper()
	bricks := sess.g.volumes.held[v].shared.bricks
	absent := bricks.absent()
	real, realCoarse := volumeAbsentBricks, volumeCoarseView
	volumeAbsentBricks = func(of *Volume) []bool {
		if of == v {
			return absent
		}
		return nil
	}
	volumeCoarseView = func(of *Volume) *coarseView {
		if of == v {
			return bricks.view
		}
		return nil
	}
	defer func() { volumeAbsentBricks, volumeCoarseView = real, realCoarse }()
	img, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	return img
}

// everyBrick is a style under which no brick is transparent throughout, so
// that a frame wants every brick in view: the smallest sample is half way
// up the range.
func everyBrick(v *Volume) VolumeStyle {
	lo, hi := v.Range()
	return VolumeStyle{Range: [2]float32{lo - (hi - lo), hi}}
}

var brickTransfer = []VolumeStop{
	{0, color.RGBA{0, 0, 0, 0}},
	{.2, color.RGBA{40, 80, 200, 20}},
	{.6, color.RGBA{240, 200, 60, 90}},
	{1, color.RGBA{255, 255, 255, 255}},
}

// A volume too large for the device's 3D textures is drawn in bricks, and
// draws what the software renderer draws of the samples held whole, within
// the tolerances of TestGPUVolumeMatchesSoftware: in both modes, for every
// format, from outside and inside, with clip planes, a section and a mesh
// through the middle. Nothing in the picture says where the bricks meet: it
// is also, to a small fraction of a level, the picture the same device
// draws of the volume as one texture.
func TestGPUVolumeInBricksMatchesSoftwareAndTheWholeTexture(t *testing.T) {
	_, _, wholeDev := newTestHostDevice(t)
	whole, err := NewGPUSession(wholeDev)
	check(t, err)
	defer whole.Close()
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
		v := testPhantom(t, format, [3]int{105, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1.5, Z: 2})
		center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
		cut := VolumeClip{Normal: nt3dmath.Vec3{X: .4, Y: .2, Z: 1}, Offset: center.Z + 4}
		for _, c := range []struct {
			name   string
			style  VolumeStyle
			camera Camera
		}{
			{"MIP, orthographic", VolumeStyle{}, DefaultCamera().Fit(v.Bounds(), 1)},
			{"MIP, perspective, transfer", VolumeStyle{Transfer: brickTransfer}, Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(v.Bounds(), 1)},
			{"composite, orthographic", VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer}, DefaultCamera().Orbit(70, -20).Fit(v.Bounds(), 1)},
			{"composite, from inside", VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, OpacityLength: 3},
				Camera{Projection: Perspective, FOV: 70, Near: .5, Far: 400}.LookAt(center.Add(nt3dmath.Vec3{X: 20}), center.Add(nt3dmath.Vec3{X: -30, Y: 5}))},
			{"composite, clipped, section", VolumeStyle{Mode: VolumeComposite, Transfer: brickTransfer, Clip: []VolumeClip{cut}, SectionOpacity: .8},
				Camera{Projection: Perspective, Elevation: 35, Azimuth: 200}.Fit(v.Bounds(), 1)},
		} {
			func() {
				// A session of its own each time: every case starts with
				// nothing held, on a device held to small textures.
				dev := brickedDevice(t, 100)
				sess, err := NewGPUSession(dev)
				check(t, err)
				defer sess.Close()
				s, _ := phantomScene(t, v, c.style)
				f, err := s.Frame(c.camera, 128, 128)
				check(t, err)
				got, err := sess.RenderToImage(f)
				check(t, err)
				res, ok := sess.VolumeResidency(v)
				if !ok || res.Whole || !res.Complete() || res.Wanted == 0 || res.Bricks != 4*2*2 {
					t.Fatalf("%s %s: residency %+v, want every wanted brick of 16", format, c.name, res)
				}
				want, err := NewSoftwareRenderer().Render(f)
				check(t, err)
				mean, far := volumeDiff(want, got)
				t.Logf("%s %s: against software, mean %.4f, %.3f%% far; %d of %d bricks", format, c.name, mean, far*100, res.Wanted, res.Bricks)
				if mean > .25 || far > .005 {
					t.Errorf("%s %s: bricks differ from software by a mean of %.3f, %.2f%% of pixels far off", format, c.name, mean, far*100)
				}
				real := volumeTextureLimit
				volumeTextureLimit = func(*wgpu.Device) uint32 { return 2048 }
				one, err := whole.RenderToImage(f)
				volumeTextureLimit = real
				check(t, err)
				if res, _ := whole.VolumeResidency(v); !res.Whole {
					t.Fatalf("%s: the other session holds the volume as %+v, not whole", format, res)
				}
				mean, far = volumeDiff(one, got)
				// An 8-bit volume held whole is mixed by the sampler, in
				// bricks by the shader: a level apart here and there.
				limit := .02
				if format == VolumeUint8 {
					limit = .25
				}
				if mean > limit || far > .001 {
					t.Errorf("%s %s: bricks differ from the whole texture by a mean of %.4f, %.3f%% far", format, c.name, mean, far*100)
				}
			}()
		}
	}
}

// A device with room for only some of a volume's bricks holds the ones
// nearest the eye, says how many it is missing, takes no more texture
// memory than its budget, and draws the rest from its coarse copy of the
// volume: blurred, not blank, so that the picture is nearer the whole
// volume's than it would be without them, and is the picture software
// draws from the same bricks and the same coarse samples.
func TestGPUVolumeBudgetKeepsTheNearestBricks(t *testing.T) {
	keepCoarseView = true
	defer func() { keepCoarseView = false }()
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeInt16, [3]int{129, 65, 65}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	// Room for five bricks, and for the coarse copy at a sample to every
	// four each way.
	const slots = 5
	budget := int64((slots + 1) * v.brickBytes())
	sess.SetVolumeBudget(VolumeBudget{Bytes: budget})
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	camera := Camera{Projection: Perspective, FOV: 50, Near: 1, Far: 600}.LookAt(center.Add(nt3dmath.Vec3{X: -150, Y: 20, Z: 30}), center)
	for _, style := range []VolumeStyle{{}, {Mode: VolumeComposite, Transfer: brickTransfer}} {
		s, _ := phantomScene(t, v, style)
		f, err := s.Frame(camera, 128, 128)
		check(t, err)
		got, err := sess.RenderToImage(f)
		check(t, err)
		res, _ := sess.VolumeResidency(v)
		if res.Bricks != 16 || res.Wanted != 16 || res.Resident != slots || res.Missing != 16-slots || res.Held != slots || res.Complete() {
			t.Fatalf("residency %+v; want %d of 16 wanted bricks held and the rest missing", res, slots)
		}
		if res.Coarse != res.Missing || !res.Covered() {
			t.Fatalf("residency %+v; want every missing brick drawn from the coarse copy", res)
		}
		if res.Bytes > budget || res.BudgetBytes != budget {
			t.Fatalf("the bricks take %d bytes of a budget of %d (reported as %d)", res.Bytes, budget, res.BudgetBytes)
		}
		b := sess.g.volumes.held[v].shared.bricks
		farthest, nearest := float32(-1), float32(1e30)
		for _, w := range b.order {
			if b.brickSlot[w.index] >= 0 {
				farthest = max(farthest, w.key)
			} else {
				nearest = min(nearest, w.key)
			}
		}
		if farthest > nearest {
			t.Errorf("a brick at %v from the eye is held while one at %v is missing", farthest, nearest)
		}
		want := softwareWithout(t, sess, v, f)
		if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
			t.Errorf("mode %d: with bricks missing, the picture differs from software's without them by a mean of %.3f, %.2f%% far", style.Mode, mean, far*100)
		}
		full, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		// Without the coarse copy the missing bricks are blank.
		realCoarse := volumeCoarseView
		absent := b.absent()
		volumeAbsentBricks = func(*Volume) []bool { return absent }
		blank, err := NewSoftwareRenderer().Render(f)
		volumeAbsentBricks, volumeCoarseView = func(*Volume) []bool { return nil }, realCoarse
		check(t, err)
		blurred, _ := volumeDiff(full, got)
		holes, _ := volumeDiff(full, blank)
		t.Logf("mode %d: %.3f from the whole volume's picture with the coarse copy, %.3f with the missing bricks blank", style.Mode, blurred, holes)
		if blurred < .01 || blurred > holes/2 {
			t.Errorf("mode %d: the coarse copy leaves the picture %.3f from the whole volume's; blank bricks leave it %.3f", style.Mode, blurred, holes)
		}
	}
}

// A session's frames bring a volume's bricks in a few at a time, as its
// frame allowance lets them, each frame drawing what it has; once they are
// in, moving the camera and changing the style upload nothing, and a brick
// that comes into view is all that a later frame uploads.
func TestGPUVolumeBricksArriveOverFramesAndAreKept(t *testing.T) {
	dev := brickedDevice(t, 100)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint16, [3]int{105, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	sess.SetVolumeBudget(VolumeBudget{FrameBytes: int64(3 * v.brickBytes())})
	s, id := phantomScene(t, v, everyBrick(v))
	camera := DefaultCamera().Fit(v.Bounds(), 1)
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{Label: "target", Size: wgpu.Extent3D{Width: 96, Height: 96, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1,
		Dimension: wgpu.TextureDimension2D, Format: wgpu.TextureFormatRGBA8Unorm, Usage: wgpu.TextureUsageRenderAttachment})
	check(t, err)
	defer tex.Release()
	view, err := dev.CreateTextureView(tex, nil)
	check(t, err)
	defer view.Release()
	draw := func() VolumeResidency {
		t.Helper()
		f, err := s.Frame(camera, 96, 96)
		check(t, err)
		check(t, sess.Render(f, GPUTarget{Color: view, Format: wgpu.TextureFormatRGBA8Unorm, Width: 96, Height: 96}))
		res, ok := sess.VolumeResidency(v)
		if !ok {
			t.Fatal("the session holds nothing of the volume it drew")
		}
		return res
	}
	sess.ResetUploadStats()
	frames, last := 0, VolumeResidency{}
	for {
		res := draw()
		frames++
		if res.Resident-last.Resident > 3 {
			t.Fatalf("frame %d uploaded %d bricks, over its allowance of 3", frames, res.Resident-last.Resident)
		}
		if res.Wanted != 16 || res.Pending != res.Wanted-res.Resident {
			t.Fatalf("frame %d: residency %+v", frames, res)
		}
		// What has not arrived is drawn from the coarse copy meanwhile.
		if !res.Covered() || res.Coarse != res.Pending {
			t.Fatalf("frame %d: residency %+v; want every pending brick drawn coarse", frames, res)
		}
		last = res
		if res.Complete() {
			break
		}
		if frames > 20 {
			t.Fatalf("the bricks never all arrived: %+v", res)
		}
	}
	if frames != 6 {
		t.Errorf("16 bricks at 3 a frame arrived in %d frames, want 6", frames)
	}
	stats := sess.UploadStats()
	if stats.EncodeTextures != 1 || stats.EncodeBytes < int64(16*v.brickBytes()) {
		t.Errorf("the frames uploaded %d textures and %d bytes; want one atlas and 16 bricks' bytes (%d)", stats.EncodeTextures, stats.EncodeBytes, 16*v.brickBytes())
	}
	// Camera, transform and style edits: nothing more is uploaded.
	for i := range 8 {
		camera = camera.Orbit(20, 5)
		style := everyBrick(v)
		style.Mode, style.Transfer, style.Step = VolumeMode(i%2), brickTransfer, .4+float32(i)*.1
		check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: style}))
		if res := draw(); res.Uploads != 16 || res.Evictions != 0 {
			t.Fatalf("edit %d: %d bricks uploaded and %d evicted in all; want the first 16 and no more", i, res.Uploads, res.Evictions)
		}
	}
	// A clip plane leaves fewer bricks wanted; taking it away again wants
	// them back, and they are still held.
	clipped := everyBrick(v)
	clipped.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: 70}}
	check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: clipped}))
	if res := draw(); res.Wanted != 2*2*2 || res.Held != 16 || !res.Complete() {
		t.Fatalf("clipped to its far end: residency %+v, want 8 wanted of 16 held", res)
	}
	check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: everyBrick(v)}))
	if res := draw(); res.Wanted != 16 || res.Uploads != 16 || !res.Complete() {
		t.Fatalf("unclipped again: residency %+v, want all 16 without another upload", res)
	}
}

// When the atlas is full, a brick that frames no longer want gives its slot
// to one that is wanted: looking from one end of a volume to the other
// under a budget of half its bricks evicts the first end's, and the device
// never holds more than the budget.
func TestGPUVolumeEvictsBricksNoFrameWants(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{257, 33, 33}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	// Four bricks, and the coarse copy.
	sess.SetVolumeBudget(VolumeBudget{Bytes: int64(5 * v.brickBytes())})
	y := v.Bounds().Max.Y / 2
	half := func(first float32) VolumeStyle {
		style := everyBrick(v)
		style.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: first}, {Normal: nt3dmath.Vec3{X: -1}, Offset: -(first + 127)}}
		return style
	}
	camera := lookAlong(nt3dmath.Vec3{X: 128, Y: y, Z: 300}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 140, 600)
	for i, style := range []VolumeStyle{half(0), half(129), half(0)} {
		_, _, f := volumeFrame(t, v, style, camera, 128, 32)
		got, err := sess.RenderToImage(f)
		check(t, err)
		res, _ := sess.VolumeResidency(v)
		if res.Bricks != 8 || res.Wanted != 4 || !res.Complete() || res.Held != 4 || res.Uploads != int64(4*(i+1)) || res.Evictions != int64(4*i) {
			t.Fatalf("half %d: residency %+v; want 4 wanted and held, %d uploaded, %d evicted", i, res, 4*(i+1), 4*i)
		}
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
			t.Errorf("half %d: differs from software by a mean of %.3f, %.2f%% far", i, mean, far*100)
		}
		// A brick that lost its slot falls back to its coarse copy.
		b := sess.g.volumes.held[v].shared.bricks
		for brick := range 8 {
			held, state := b.brickSlot[brick] >= 0, b.page[4*brick+3]
			if want := map[bool]byte{true: 1, false: 2}[held]; i > 0 && state != want {
				t.Errorf("half %d: brick %d, held %v, has page state %d; want %d", i, brick, held, state, want)
			}
		}
	}
}

// Bricks the style leaves transparent throughout are never uploaded: a
// sparse field costs what its occupied bricks cost, and the picture is the
// whole field's. A brick that a section cuts is loaded whatever it holds.
func TestGPUVolumeSkipsBricksTheStyleLeavesEmpty(t *testing.T) {
	dev := brickedDevice(t, 100)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	size := [3]int{129, 65, 65}
	data := make([]uint16, size[0]*size[1]*size[2])
	for k := 6; k < 20; k++ {
		for j := 8; j < 24; j++ {
			for i := 70; i < 90; i++ {
				data[i+size[0]*(j+size[1]*k)] = uint16(1000 + 40*i + 3*j + k)
			}
		}
	}
	v := newTestVolume(t, VolumeGrid{Size: size, Uint16: data})
	camera := Camera{Projection: Perspective, Elevation: 20, Azimuth: 30}.Fit(v.Bounds(), 1)
	clear := []VolumeStop{{0, color.RGBA{}}, {.1, color.RGBA{}}, {.3, color.RGBA{90, 200, 255, 60}}, {1, color.RGBA{255, 255, 255, 255}}}
	for _, style := range []VolumeStyle{
		{Range: [2]float32{500, 5000}},
		{Mode: VolumeComposite, Transfer: clear},
	} {
		_, _, f := volumeFrame(t, v, style, camera, 128, 128)
		got, err := sess.RenderToImage(f)
		check(t, err)
		res, _ := sess.VolumeResidency(v)
		if res.Bricks != 16 || res.Wanted != 1 || !res.Complete() {
			t.Fatalf("mode %d: residency %+v; want only the one occupied brick of 16", style.Mode, res)
		}
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
			t.Errorf("mode %d: differs from software by a mean of %.3f, %.2f%% far", style.Mode, mean, far*100)
		}
	}
	style := VolumeStyle{Mode: VolumeComposite, Transfer: clear, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: 40}}, SectionOpacity: 1}
	_, _, f := volumeFrame(t, v, style, camera, 128, 128)
	got, err := sess.RenderToImage(f)
	check(t, err)
	if res, _ := sess.VolumeResidency(v); res.Wanted != 1+4 || !res.Complete() {
		t.Fatalf("with a section: residency %+v; want the occupied brick and the four the plane cuts", res)
	}
	want, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
		t.Errorf("with a section: differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
}

// A volume whose samples a source supplies is drawn by a session without
// waiting for them: a frame draws what has been read, bricks arrive as the
// source delivers them, a read the camera has left behind is canceled, and
// a picture that is returned waits for all of it. A read that fails is
// counted, and is the error of the call that waits.
func TestGPUVolumeFromASourceLoadsInTheBackground(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	held := testPhantom(t, VolumeInt16, [3]int{129, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	src.gate = make(chan struct{})
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{Label: "target", Size: wgpu.Extent3D{Width: 96, Height: 96, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1,
		Dimension: wgpu.TextureDimension2D, Format: wgpu.TextureFormatRGBA8Unorm, Usage: wgpu.TextureUsageRenderAttachment})
	check(t, err)
	defer tex.Release()
	view, err := dev.CreateTextureView(tex, nil)
	check(t, err)
	defer view.Release()
	camera := DefaultCamera().Fit(held.Bounds(), 1)
	draw := func(style VolumeStyle) VolumeResidency {
		t.Helper()
		_, _, f := volumeFrame(t, v, style, camera, 96, 96)
		check(t, sess.Render(f, GPUTarget{Color: view, Format: wgpu.TextureFormatRGBA8Unorm, Width: 96, Height: 96}))
		res, _ := sess.VolumeResidency(v)
		return res
	}
	begun := time.Now()
	res := draw(everyBrick(v))
	if res.Bricks != 16 || res.Wanted != 16 || res.Pending != 16 || res.Resident != 0 {
		t.Fatalf("the first frame, nothing read yet: residency %+v", res)
	}
	if took := time.Since(begun); took > 2*time.Second {
		t.Errorf("a frame waited %v on a source that had not answered", took)
	}
	// The camera moves on to one end: the other end's reads are canceled.
	near := everyBrick(v)
	near.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: -1}, Offset: -30}}
	for range brickReadFrames + 2 {
		res = draw(near)
	}
	if res.Wanted != 4 {
		t.Fatalf("clipped to one end: residency %+v, want 4 bricks wanted", res)
	}
	deadline := time.Now().Add(5 * time.Second)
	for src.canceled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if src.canceled.Load() == 0 {
		t.Error("no read was canceled when the frames stopped wanting its brick")
	}
	close(src.gate)
	for !res.Complete() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		res = draw(near)
	}
	if !res.Complete() || res.Resident != 4 {
		t.Fatalf("the source has answered: residency %+v, want the 4 wanted bricks", res)
	}
	// A returned picture has every brick, and is software's.
	whole := everyBrick(v)
	whole.Mode, whole.OpacityLength = VolumeComposite, 30
	_, _, f := volumeFrame(t, v, whole, camera, 96, 96)
	got, err := sess.RenderToImage(f)
	check(t, err)
	if res, _ = sess.VolumeResidency(v); !res.Complete() || res.Wanted != 16 {
		t.Fatalf("a returned picture: residency %+v, want all 16 bricks", res)
	}
	_, _, hf := volumeFrame(t, held, whole, camera, 96, 96)
	want, err := NewSoftwareRenderer().Render(hf)
	check(t, err)
	if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
		t.Errorf("differs from software's picture of the samples held whole by a mean of %.3f, %.2f%% far", mean, far*100)
	}

	// A failing source.
	bad, badSrc := sourced(t, held, 0)
	broken := errors.New("unplugged")
	badSrc.fail = func(start [3]int) error {
		if start[0] == 0 {
			return broken
		}
		return nil
	}
	_, _, f = volumeFrame(t, bad, everyBrick(bad), camera, 96, 96)
	if _, err := sess.RenderToImage(f); !errors.Is(err, broken) {
		t.Fatalf("RenderToImage with a failing source: %v, want its error", err)
	}
	if res, _ := sess.VolumeResidency(bad); res.Failed != 4 || !errors.Is(res.Err, broken) || res.Resident != 12 {
		t.Errorf("residency with a failing source: %+v, want 4 failed and 12 held", res)
	}
	if _, _, err := sess.Upload(f, 0); !errors.Is(err, broken) {
		t.Errorf("Upload with a failing source: %v, want its error", err)
	}
	badSrc.fail = nil
	if _, err := sess.RenderToImage(f); err != nil {
		t.Errorf("RenderToImage once the source works: %v", err)
	}
}

// Reads that frames still want are never canceled, however slow the source:
// not while the camera stands still, not when a session's several views each
// want a part of the volume, and not by another session that shows the same
// volume and has drawn more frames.
func TestGPUVolumeKeepsTheReadsItStillWants(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	held := testPhantom(t, VolumeInt16, [3]int{129, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	src.gate = make(chan struct{})
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{Label: "target", Size: wgpu.Extent3D{Width: 64, Height: 64, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1,
		Dimension: wgpu.TextureDimension2D, Format: wgpu.TextureFormatRGBA8Unorm, Usage: wgpu.TextureUsageRenderAttachment})
	check(t, err)
	defer tex.Release()
	view, err := dev.CreateTextureView(tex, nil)
	check(t, err)
	defer view.Release()
	camera := DefaultCamera().Fit(held.Bounds(), 1)
	// The ends of the volume, each wanted by views of its own.
	low, high := everyBrick(v), everyBrick(v)
	low.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: -1}, Offset: -30}}
	high.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: 98}}
	draw := func(sess *GPUSession, style VolumeStyle) VolumeResidency {
		t.Helper()
		_, _, f := volumeFrame(t, v, style, camera, 64, 64)
		check(t, sess.Render(f, GPUTarget{Color: view, Format: wgpu.TextureFormatRGBA8Unorm, Width: 64, Height: 64}))
		res, _ := sess.VolumeResidency(v)
		return res
	}
	old, err := NewGPUSession(dev)
	check(t, err)
	defer old.Close()
	for range 40 {
		draw(old, low)
	}
	young, err := NewGPUSession(dev)
	check(t, err)
	defer young.Close()
	for range 30 {
		draw(young, high)
		for range 3 {
			draw(old, low)
		}
		draw(old, high)
	}
	time.Sleep(20 * time.Millisecond)
	if n := src.canceled.Load(); n != 0 {
		t.Errorf("%d reads were canceled that frames still wanted", n)
	}
	close(src.gate)
	deadline := time.Now().Add(5 * time.Second)
	for !draw(old, low).Complete() || !draw(young, high).Complete() {
		if time.Now().After(deadline) {
			t.Fatal("the bricks did not arrive once the source answered")
		}
		time.Sleep(time.Millisecond)
	}
}

// Upload stages a bricked volume's bricks within its budget of bytes, and
// says while some remain; UploadRemaining counts them; a frame without a
// camera stages every brick. Changing the session's volume budget makes
// the device hold the volume as the new budget has it, and closing the
// last view releases the atlas.
func TestGPUVolumeBricksAreStagedAndReplanned(t *testing.T) {
	dev := brickedDevice(t, 100)
	sess, err := NewGPUSession(dev)
	check(t, err)
	v := testPhantom(t, VolumeUint8, [3]int{105, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	s, _ := phantomScene(t, v, everyBrick(v))
	f, err := s.Frame(DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
	check(t, err)
	if bytes, items, err := sess.UploadRemaining(f); err != nil || items < 1 || bytes < int64(v.Bytes()) {
		t.Fatalf("before anything is uploaded, UploadRemaining = %d bytes, %d items, %v", bytes, items, err)
	}
	calls := 0
	for {
		_, remaining, err := sess.Upload(f, int64(5*v.brickBytes()))
		check(t, err)
		calls++
		if remaining == 0 {
			break
		}
		if calls > 10 {
			t.Fatal("Upload never finished")
		}
	}
	res, _ := sess.VolumeResidency(v)
	if calls < 3 || !res.Complete() || res.Held != 16 {
		t.Fatalf("after %d budgeted Upload calls: residency %+v, want all 16 bricks over at least 3 calls", calls, res)
	}
	sess.ResetUploadStats()
	if _, err := sess.RenderToImage(f); err != nil {
		t.Fatal(err)
	}
	if stats := sess.UploadStats(); stats.EncodeTextures != 0 {
		t.Errorf("a frame after Upload uploaded %d textures", stats.EncodeTextures)
	}
	uf, err := s.UploadFrame(nil)
	check(t, err)
	if _, remaining, err := sess.Upload(uf, 0); err != nil || remaining != 0 {
		t.Fatalf("Upload of a frame without a camera: %d remaining, %v", remaining, err)
	}

	// Room for 3 bricks and the coarse copy: the atlas is made again, smaller.
	before := sess.g.volumes.held[v].shared
	sess.SetVolumeBudget(VolumeBudget{Bytes: int64(4 * v.brickBytes())})
	if _, err := sess.RenderToImage(f); err != nil {
		t.Fatal(err)
	}
	after := sess.g.volumes.held[v].shared
	res, _ = sess.VolumeResidency(v)
	if after == before || res.Held != 3 || res.Missing != 13 || res.Coarse != 13 || res.Bytes > int64(4*v.brickBytes()) {
		t.Fatalf("under a budget of 3 bricks: residency %+v (remade %v)", res, after != before)
	}
	check(t, sess.Close())
	if after.refs != 0 || after.bricks.atlas != nil {
		t.Errorf("closing the session left the atlas held: %d references", after.refs)
	}
}

// absent is which bricks the device does not hold: what a software caster
// leaves out to draw the picture the device draws.
func (b *gpuBricks) absent() []bool {
	out := make([]bool, len(b.brickSlot))
	for i, s := range b.brickSlot {
		out[i] = s < 0
	}
	return out
}
