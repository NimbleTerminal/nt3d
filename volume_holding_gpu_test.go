// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Nodes that show one volume with labels, without any, and with others
// draw together, in any order, and frame after frame upload none of them
// again; a field that no node shows any longer is let go.
func TestGPUVolumeNodesKeepTheirOwnLabels(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{24, 24, 24}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	field := func(label uint8) *VolumeLabels {
		data := make([]uint8, 24*24*24)
		for i := range data {
			if i%24 > 11 {
				data[i] = label
			}
		}
		l, err := NewVolumeLabels(v.Size(), data)
		check(t, err)
		return l
	}
	first, second := field(1), field(2)
	cut := VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 12}
	style := VolumeStyle{Clip: []VolumeClip{cut}, Sections: []VolumeSection{{Plane: cut}}, Labels: []VolumeLabel{{}, {Color: color.RGBA{255, 0, 0, 255}}, {Color: color.RGBA{0, 255, 0, 255}}}}
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	for i, l := range []*VolumeLabels{first, nil, second, nil, first} {
		id, err := s.SetGeometry(string(rune('a'+i)), Geometry{Volume: v, VolumeStyle: style, VolumeLabels: l})
		check(t, err)
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i) * 30})))
	}
	camera := lookAlong(nt3dmath.Vec3{X: 72, Y: 12, Z: -60}, nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{Y: 1}, 76, 200)
	for frame := range 3 {
		f, err := s.Frame(camera, 160, 160)
		check(t, err)
		sess.ResetUploadStats()
		got, err := sess.RenderToImage(f)
		check(t, err)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		if mean, far := volumeDiff(want, got); mean > .5 || far > .005 {
			t.Errorf("frame %d differs from software by a mean of %.3f, %.2f%% far", frame, mean, far*100)
		}
		if stats := sess.UploadStats(); frame > 0 && stats.EncodeBytes > 4096 {
			t.Errorf("frame %d, with nothing changed, uploaded %d bytes", frame, stats.EncodeBytes)
		}
	}
	for _, name := range []string{"a", "e"} {
		_, err := s.SetGeometry(name, Geometry{Volume: v, VolumeStyle: style, VolumeLabels: second})
		check(t, err)
	}
	f, err := s.Frame(camera, 160, 160)
	check(t, err)
	_, err = sess.RenderToImage(f)
	check(t, err)
	if n := len(sess.g.volumes.labels); n != 1 {
		t.Errorf("the session holds %d fields of labels; want the one that is shown", n)
	}
}

// Upload stages a volume's labels with it, within its budget of bytes and
// counted in what remains, so that the first frame uploads none.
func TestGPUUploadStagesLabels(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	size := [3]int{200, 200, 250}
	count := size[0] * size[1] * size[2]
	v := newTestVolume(t, VolumeGrid{Size: size, Uint8: make([]uint8, count)})
	data := make([]uint8, count)
	for i := range data {
		data[i] = uint8(i % 3)
	}
	labels, err := NewVolumeLabels(size, data)
	check(t, err)
	s := NewScene()
	_, err = s.SetGeometry("volume", Geometry{Volume: v, VolumeLabels: labels, VolumeStyle: VolumeStyle{Sections: []VolumeSection{{Plane: VolumeClip{Normal: nt3dmath.Vec3{Z: 1}, Offset: 100}}}, Labels: []VolumeLabel{{}, {Color: color.RGBA{255, 0, 0, 255}}}}})
	check(t, err)
	f, err := s.Frame(DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
	check(t, err)
	if bytes, _, err := sess.UploadRemaining(f); err != nil || bytes != int64(2*count) {
		t.Errorf("%d bytes remain before anything is staged, %v; want the samples and the labels, %d", bytes, err, 2*count)
	}
	const budget = 5 << 20
	_, remaining, err := sess.Upload(f, budget) // The samples, in one texture.
	check(t, err)
	calls := 1
	for ; remaining > 0 && calls < 20; calls++ {
		var sent int64
		if sent, remaining, err = sess.Upload(f, budget); err != nil {
			t.Fatal(err)
		}
		if sent > budget+labelUploadSlab {
			t.Errorf("an upload of %d bytes sent %d", budget, sent)
		}
		if calls == 1 {
			// A stroke while the field is still on its way.
			check(t, labels.Update([3]int{3, 3, 1}, [3]int{1, 1, 1}, []uint8{1}))
		}
	}
	if remaining > 0 || calls < 3 {
		t.Errorf("staging took %d calls and left %d", calls, remaining)
	}
	if bytes, items, err := sess.UploadRemaining(f); err != nil || bytes != 0 || items != 0 {
		t.Errorf("%d bytes of %d items remain once all is staged, %v", bytes, items, err)
	}
	sess.ResetUploadStats()
	_, err = sess.RenderToImage(f)
	check(t, err)
	if stats := sess.UploadStats(); stats.EncodeBytes > 64<<10 || stats.EncodeTextures != 0 {
		t.Errorf("the first frame uploaded %d bytes and %d textures after staging", stats.EncodeBytes, stats.EncodeTextures)
	}
}

// Upload keeps within its budget for a volume in bricks whose atlas has no
// room for most of them: the coarse copy counts, a source is read no
// further than about the budget, and a later call goes on.
func TestGPUUploadOfBricksKeepsWithinItsBudget(t *testing.T) {
	dev := brickedDevice(t, 2048)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	held := testPhantom(t, VolumeInt16, [3]int{193, 193, 129}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1}) // 144 bricks of 72 KB.
	v, src := sourced(t, held, 0)
	sess.SetVolumeBudget(VolumeBudget{Bytes: 2 << 20})
	_, _, f := volumeFrame(t, v, everyBrick(v), DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
	const budget = 400 << 10
	remaining, calls := 1, 0
	for ; remaining > 0 && calls < 60; calls++ {
		reads := src.reads.Load()
		var sent int64
		if sent, remaining, err = sess.Upload(f, budget); err != nil {
			t.Fatal(err)
		}
		if sent > budget+int64(v.brickBytes())*2 {
			t.Errorf("call %d, of %d bytes, sent %d", calls, budget, sent)
		}
		if n := src.reads.Load() - reads; n > budget/int64(v.brickBytes())+1 {
			t.Errorf("call %d, of %d bytes, read %d of %d bricks", calls, budget, n, v.brickCount())
		}
	}
	res, _ := sess.VolumeResidency(v)
	if remaining > 0 || calls < 3 || !res.Covered() || res.Missing == 0 {
		t.Errorf("after %d calls, %d remain and the volume is held as %+v; want it covered, with bricks missing", calls, remaining, res)
	}
}

// The budget of one Upload is for all the frame's draws together: two nodes
// that show two volumes read no more between them than one would.
func TestGPUUploadReadsWithinOneBudgetForEveryDraw(t *testing.T) {
	sess, err := NewGPUSession(brickedDevice(t, 2048))
	check(t, err)
	defer sess.Close()
	sess.SetVolumeBudget(VolumeBudget{Bytes: 2 << 20})
	s := NewScene()
	var sources []*heldSource
	for i := range 3 {
		// All but one corner is empty, and so is read and not uploaded.
		data := make([]uint8, 129*129*129)
		data[0] = 255
		v, src := sourced(t, newTestVolume(t, VolumeGrid{Size: [3]int{129, 129, 129}, Uint8: data}), 0)
		sources = append(sources, src)
		_, err := s.SetGeometry(string(rune('a'+i)), Geometry{Volume: v, VolumeStyle: VolumeStyle{Transfer: brickTransfer}})
		check(t, err)
	}
	f, err := s.Frame(DefaultCamera().Fit(s.Bounds(), 1), 64, 64)
	check(t, err)
	const budget = 400 << 10
	total := func() (n int64) {
		for _, src := range sources {
			n += src.reads.Load()
		}
		return n
	}
	remaining, calls := 1, 0
	for ; remaining > 0 && calls < 80; calls++ {
		before := total()
		if _, remaining, err = sess.Upload(f, budget); err != nil {
			t.Fatal(err)
		}
		if n := total() - before; n > budget/(33*33*33)+1 {
			t.Errorf("call %d, of %d bytes, read %d bricks", calls, budget, n)
		}
	}
	if remaining > 0 || calls < 3 {
		t.Errorf("staging took %d calls and left %d", calls, remaining)
	}
}

// A read that fails as the coarse copy is filled, for a brick the atlas has
// no room for, is reported as any other is: counted, returned by the call
// that waited, and not left for calls without end. Once the source works
// the volume is covered.
func TestGPUVolumeReportsAFailedCoarseRead(t *testing.T) {
	sess, err := NewGPUSession(brickedDevice(t, 2048))
	check(t, err)
	defer sess.Close()
	held := testPhantom(t, VolumeInt16, [3]int{193, 193, 129}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 1) // A cache of one brick: what it does not hold is read again.
	sess.SetVolumeBudget(VolumeBudget{Bytes: 2 << 20})
	camera := DefaultCamera().Fit(v.Bounds(), 1)
	// Learn every brick's range, so that none is read but to be uploaded.
	for i := range v.brickCount() {
		if _, _, err := v.cache.get(i, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	_, _, f := volumeFrame(t, v, everyBrick(v), camera, 64, 64)
	c, ok := newVolumeCaster(&f, &f.Draws[0], 64, 64)
	if !ok {
		t.Fatal("no caster")
	}
	order := &gpuBricks{}
	order.want(v, &c, true, &f, &f.Draws[0])
	farthest := v.brickAt(int(order.order[len(order.order)-1].index))
	broken := errors.New("unplugged")
	src.fail = func(start [3]int) error {
		if start == [3]int{farthest[0] * v.brick, farthest[1] * v.brick, farthest[2] * v.brick} {
			return broken
		}
		return nil
	}
	if _, _, err := sess.Upload(f, 0); !errors.Is(err, broken) {
		t.Errorf("an upload whose last brick cannot be read: %v, want the source's error", err)
	}
	if res, _ := sess.VolumeResidency(v); res.Failed != 1 || !errors.Is(res.Err, broken) || res.Covered() || res.Resident+res.Coarse+res.Failed != res.Wanted {
		t.Errorf("held as %+v; want one brick failed and the rest covered", res)
	}
	if _, err := sess.RenderToImage(f); !errors.Is(err, broken) {
		t.Errorf("a picture with a brick that cannot be read: %v, want the source's error", err)
	}
	src.fail = nil
	if _, remaining, err := sess.Upload(f, 0); err != nil || remaining != 0 {
		t.Errorf("once the source works, an upload leaves %d, %v", remaining, err)
	}
	if res, _ := sess.VolumeResidency(v); !res.Covered() || res.Failed != 0 {
		t.Errorf("once the source works, held as %+v; want it covered", res)
	}
}

// Views of a device may stage and draw one volume at once. Each call reports
// what its own frame came to: the brick that one view's frame cannot read is
// not an error of another's, which does not want it.
func TestGPUViewsLoadOneVolumeAtOnce(t *testing.T) {
	sess, err := NewGPUSession(brickedDevice(t, 2048))
	check(t, err)
	defer sess.Close()
	held := testPhantom(t, VolumeInt16, [3]int{193, 97, 65}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	broken := errors.New("unplugged")
	src.fail = func(start [3]int) error {
		if start == [3]int{} {
			return broken
		}
		return nil
	}
	half := func(x, offset float32) Frame {
		style := everyBrick(v)
		style.Clip = []VolumeClip{{Normal: nt3dmath.Vec3{X: x}, Offset: offset}}
		_, _, f := volumeFrame(t, v, style, DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
		return f
	}
	var wg sync.WaitGroup
	var picture sync.Mutex
	for k, f := range []Frame{half(1, 100), half(1, 100), half(-1, -90)} {
		view, err := sess.NewView()
		check(t, err)
		defer view.Close()
		wg.Add(1)
		go func() {
			defer wg.Done()
			bad := k == 2 // This one's half has the brick that fails.
			for i := range 12 {
				budget := int64(300 << 10)
				if i%3 == 2 {
					budget = 0
				}
				if _, _, err := view.Upload(f, budget); err != nil && (!bad || !errors.Is(err, broken)) {
					t.Errorf("view %d: Upload: %v", k, err)
				} else if err == nil && bad && budget == 0 {
					t.Errorf("view %d: an upload of everything did not report the brick it could not read", k)
				}
				// One picture at a time: two views that wait on a Metal device
				// at once can stop for good in gogpu/wgpu's WaitIdle.
				picture.Lock()
				_, err := view.RenderToImage(f)
				picture.Unlock()
				if errors.Is(err, broken) != bad || err != nil && !bad {
					t.Errorf("view %d: RenderToImage: %v", k, err)
				}
				_, _ = view.VolumeResidency(v)
				_, _, _ = view.UploadRemaining(f)
			}
		}()
	}
	wg.Wait()
}

// A lit volume in bricks is lit at a brick's faces as the volume held whole
// is, where the bricks beyond are transparent throughout: light is taken
// from the samples to either side, so those bricks are held too. It is so
// when a source has just shown which they are.
func TestGPUVolumeIsLitAcrossBricksTheStyleLeavesEmpty(t *testing.T) {
	// A block that fills the middle brick up to its faces.
	size := [3]int{97, 97, 97}
	data := make([]uint8, size[0]*size[1]*size[2])
	for i := range data {
		x, y, z := i%97, i/97%97, i/97/97
		if x > 32 && x < 64 && y > 32 && y < 64 && z > 32 && z < 64 {
			data[i] = uint8(120 + (x+y+z)%3*40)
		}
	}
	held := newTestVolume(t, VolumeGrid{Size: size, Uint8: data})
	style := VolumeStyle{Mode: VolumeComposite, Range: [2]float32{0, 255}, OpacityLength: 2, Lighting: VolumeLighting{Ambient: .1, Diffuse: .9, Edge: .1},
		Transfer: []VolumeStop{{0, color.RGBA{}}, {.45, color.RGBA{255, 255, 255, 0}}, {.46, color.RGBA{255, 255, 255, 200}}, {1, color.RGBA{255, 255, 255, 255}}}}
	camera := Camera{Projection: Perspective, Elevation: 30, Azimuth: 35}.Fit(held.Bounds(), 1)
	camera.Distance *= .45
	for _, fromSource := range []bool{false, true} {
		v := held
		if fromSource {
			v, _ = sourced(t, held, 0)
		}
		sess, err := NewGPUSession(brickedDevice(t, 80))
		check(t, err)
		defer sess.Close()
		sess.SetVolumeBudget(VolumeBudget{})
		_, _, f := volumeFrame(t, v, style, camera, 128, 128)
		got, err := sess.RenderToImage(f)
		check(t, err)
		_, _, f = volumeFrame(t, held, style, camera, 128, 128)
		want, err := NewSoftwareRenderer().Render(f)
		check(t, err)
		res, _ := sess.VolumeResidency(v)
		mean, far := volumeDiff(want, got)
		t.Logf("from a source %v: mean %.3f, %.2f%% far, %+v", fromSource, mean, far*100, res)
		if res.Wanted != 7 || !res.Complete() {
			t.Errorf("from a source %v: held as %+v; want the middle brick and the six beside it", fromSource, res)
		}
		if mean > .25 || far > .005 {
			t.Errorf("from a source %v: lit bricks differ from software by a mean of %.3f, %.2f%% far", fromSource, mean, far*100)
		}
	}
}

// When a volume leaves the scene, or its session closes, the reads its
// frames asked for end.
func TestGPUVolumeReadsEndWithItsHold(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	held := testPhantom(t, VolumeUint8, [3]int{129, 45, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{Label: "target", Size: wgpu.Extent3D{Width: 32, Height: 32, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1,
		Dimension: wgpu.TextureDimension2D, Format: wgpu.TextureFormatRGBA8Unorm, Usage: wgpu.TextureUsageRenderAttachment})
	check(t, err)
	defer tex.Release()
	view, err := dev.CreateTextureView(tex, nil)
	check(t, err)
	defer view.Release()
	for _, how := range []string{"removed", "closed"} {
		v, src := sourced(t, held, 0)
		src.gate = make(chan struct{})
		sess, err := NewGPUSession(dev)
		check(t, err)
		s, id, _ := volumeFrame(t, v, everyBrick(v), DefaultCamera().Fit(held.Bounds(), 1), 32, 32)
		draw := func() {
			f, err := s.Frame(DefaultCamera().Fit(held.Bounds(), 1), 32, 32)
			check(t, err)
			check(t, sess.Render(f, GPUTarget{Color: view, Format: wgpu.TextureFormatRGBA8Unorm, Width: 32, Height: 32}))
		}
		draw()
		for src.reads.Load() < volumeReaders {
			time.Sleep(time.Millisecond)
		}
		if how == "removed" {
			check(t, s.Remove(id))
			draw()
		} else {
			check(t, sess.Close())
		}
		deadline := time.Now().Add(5 * time.Second)
		for src.canceled.Load() < volumeReaders && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if n := src.canceled.Load(); n < volumeReaders {
			t.Errorf("%s: %d of the %d reads under way were canceled", how, n, volumeReaders)
		}
		close(src.gate)
		check(t, sess.Close())
	}
}

// The software renderer and the GPU draw a volume's lines alike where they
// reach beyond its box.
func TestGPUVolumeLinesBeyondTheBoxMatchSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := zRamp(t, nt3dmath.Vec3{})
	style := VolumeStyle{Lines: VolumeLines(CrosshairLines(nt3dmath.Vec3{X: 1.5, Y: 1.5, Z: 3.5}, 12, color.RGBA{255, 255, 0, 255}), 3, true)}
	_, _, f := volumeFrame(t, v, style, Camera{Projection: Perspective, Elevation: 30, Azimuth: 40}.Fit(v.Bounds(), 4), 128, 128)
	got, err := sess.RenderToImage(f)
	check(t, err)
	want, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	if mean, far := volumeDiff(want, got); mean > .25 || far > .005 {
		t.Errorf("differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
}
