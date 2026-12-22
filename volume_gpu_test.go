// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// volumeDiff compares two pictures of a volume: the mean difference of
// their channels, and the share of pixels with a channel more than 12 apart.
func volumeDiff(a, b image.Image) (mean, far float64) {
	bounds := a.Bounds()
	var sum float64
	pixels, off := 0, 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ca := color.RGBAModel.Convert(a.At(x, y)).(color.RGBA)
			cb := color.RGBAModel.Convert(b.At(x, y)).(color.RGBA)
			dr, dg, db := math.Abs(float64(ca.R)-float64(cb.R)), math.Abs(float64(ca.G)-float64(cb.G)), math.Abs(float64(ca.B)-float64(cb.B))
			sum += dr + dg + db
			if max(dr, dg, db) > 12 {
				off++
			}
			pixels++
		}
	}
	return sum / float64(3*pixels), float64(off) / float64(pixels)
}

// The GPU's volume shader draws what the software ray marcher draws: both
// modes, every sample format, orthographic and perspective cameras, a
// camera inside the field, a transformed node, clip planes, and an opaque
// mesh through the middle.
//
// The pictures are not identical, and the test allows for why. An 8-bit
// volume's samples are mixed by the GPU's sampler, whose weights have 8
// bits; a 16-bit one's are mixed in the shader in float32, as software
// does, but pow and the divisions round differently. Those differences are
// a level at most, and rare (on Apple's GPUs the mean difference is under
// 0.03 of a level), so the mean must stay under a quarter of one. A ray
// that grazes the field's box, a clip plane or the mesh's silhouette can
// enter on one renderer and miss on the other, so a pixel there may differ
// entirely: at most 0.5% of the pixels may be more than 12 levels apart.
func TestGPUVolumeMatchesSoftware(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
		v := testPhantom(t, format, [3]int{40, 36, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
		lo, hi := v.Range()
		transfer := []VolumeStop{
			{0, color.RGBA{0, 0, 0, 0}},
			{.2, color.RGBA{40, 80, 200, 20}},
			{.6, color.RGBA{240, 200, 60, 90}},
			{1, color.RGBA{255, 255, 255, 255}},
		}
		center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
		for _, c := range []struct {
			name      string
			style     VolumeStyle
			camera    Camera
			transform nt3dmath.Mat4
			mesh      bool
		}{
			{"MIP, orthographic", VolumeStyle{}, DefaultCamera().Fit(v.Bounds(), 1), nt3dmath.Identity(), false},
			{"MIP, perspective, ranged", VolumeStyle{Range: [2]float32{lo + (hi-lo)*.1, lo + (hi-lo)*.8}, Transfer: transfer},
				Camera{Projection: Perspective, Elevation: 25, Azimuth: 40}.Fit(v.Bounds(), 1), nt3dmath.Identity(), false},
			{"composite, orthographic", VolumeStyle{Mode: VolumeComposite, Transfer: transfer, OpacityLength: 3},
				Camera{Elevation: 35, Azimuth: -60}.Fit(v.Bounds(), 1), nt3dmath.Identity(), false},
			{"composite, perspective, with a mesh", VolumeStyle{Mode: VolumeComposite, Transfer: transfer, OpacityLength: 3},
				Camera{Projection: Perspective, Elevation: 20, Azimuth: 110}.Fit(v.Bounds(), 1), nt3dmath.Identity(), true},
			{"MIP, with a mesh", VolumeStyle{},
				Camera{Elevation: 50, Azimuth: 200}.Fit(v.Bounds(), 1), nt3dmath.Identity(), true},
			{"composite, clipped", VolumeStyle{Mode: VolumeComposite, Transfer: transfer, Step: .35, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{X: 1, Y: .4, Z: .2}, Offset: 22}}},
				Camera{Projection: Perspective, Elevation: 30, Azimuth: 20}.Fit(v.Bounds(), 1), nt3dmath.Identity(), false},
			{"section", VolumeStyle{Mode: VolumeComposite, SectionOpacity: .76, Transfer: transfer, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: -1}, Offset: -18}}},
				Camera{Elevation: 35, Azimuth: -60}.Fit(v.Bounds(), 1), nt3dmath.Identity(), false},
			{"composite, camera inside", VolumeStyle{Mode: VolumeComposite, Transfer: transfer, OpacityLength: 6},
				Camera{Projection: Perspective, FOV: 70, Near: .5, Far: 400}.LookAt(center.Add(nt3dmath.Vec3{X: 3, Y: -2, Z: 1}), center.Add(nt3dmath.Vec3{X: 30, Y: 8, Z: 4})), nt3dmath.Identity(), false},
			{"composite, transformed", VolumeStyle{Mode: VolumeComposite, Transfer: transfer, OpacityLength: 3},
				Camera{Projection: Perspective, Elevation: 15, Azimuth: 75, Target: nt3dmath.Vec3{X: 5, Y: 3, Z: 2}, Distance: 9}, nt3dmath.TRS(nt3dmath.Vec3{X: 5, Y: 3, Z: 2}, nt3dmath.RotationZ(.7).Mul(nt3dmath.RotationX(.4)).Rotation(), nt3dmath.Vec3{X: .08, Y: .08, Z: .08}).Mul(nt3dmath.Translation(center.Scale(-1))), false},
		} {
			s := NewScene()
			s.SetLook(Look{Background: color.RGBA{12, 16, 28, 255}, Lighting: even})
			id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: c.style})
			check(t, err)
			check(t, s.SetTransform(id, c.transform))
			if c.mesh {
				bar, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 60, Y: 5, Z: 6}, Color: color.RGBA{220, 90, 40, 255}})
				check(t, err)
				bid, err := s.SetGeometry("bar", bar)
				check(t, err)
				check(t, s.SetTransform(bid, nt3dmath.Translation(center).Mul(nt3dmath.RotationZ(.5))))
			}
			f, err := s.StillFrame(c.camera, 120, 96)
			check(t, err)
			software := softwareRender(f)
			gpu, err := r.Render(f)
			if err != nil {
				t.Fatalf("%s, %s: %v", format, c.name, err)
			}
			mean, far := volumeDiff(gpu, software)
			if mean > .25 || far > .005 {
				t.Errorf("%s, %s: GPU and software differ by %.3f on average, %.2f%% of pixels by more than 12", format, c.name, mean, far*100)
			}
			if dir := os.Getenv("NT3D_VOLUME_DEBUG"); dir != "" {
				t.Logf("%s, %s: mean %.3f, far %.2f%%", format, c.name, mean, far*100)
				savePNG(t, filepath.Join(dir, fmt.Sprintf("%s-%s-gpu.png", format, c.name)), gpu)
				savePNG(t, filepath.Join(dir, fmt.Sprintf("%s-%s-software.png", format, c.name)), software)
			}
			// The volume is in the picture at all: it differs from the
			// scene without it.
			check(t, s.SetVisible(id, false))
			without, err := s.StillFrame(c.camera, 120, 96)
			check(t, err)
			if mean, _ := volumeDiff(software, softwareRender(without)); mean < 4 {
				t.Errorf("%s, %s: the volume changes the picture by only %.3f", format, c.name, mean)
			}
		}
	}
}

// phantomScene is a scene of one volume and an opaque bar through it.
func phantomScene(t *testing.T, v *Volume, style VolumeStyle) (*Scene, NodeID) {
	t.Helper()
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{12, 16, 28, 255}, Lighting: even})
	id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
	check(t, err)
	bar, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 60, Y: 5, Z: 6}, Color: color.RGBA{220, 90, 40, 255}})
	check(t, err)
	bid, err := s.SetGeometry("bar", bar)
	check(t, err)
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	check(t, s.SetTransform(bid, nt3dmath.Translation(center)))
	return s, id
}

// A volume's samples are uploaded once. Moving the camera, moving the node
// and changing the style (range, transfer function, mode, step, clip
// planes) upload nothing more, and neither does a second view of the
// device or a second node that shows the same volume: the upload counters,
// which are the session's account of what it has put on the GPU, show the
// volume's bytes once.
func TestGPUVolumeUploadsOnceAcrossCameraAndStyleEdits(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeInt16, [3]int{40, 36, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	s, id := phantomScene(t, v, VolumeStyle{})
	camera := DefaultCamera().Fit(v.Bounds(), 1)
	render := func(on *GPUSession) image.Image {
		t.Helper()
		f, err := s.Frame(camera, 96, 96)
		check(t, err)
		img, err := on.RenderToImage(f)
		check(t, err)
		return img
	}
	sess.ResetUploadStats()
	first := render(sess)
	stats := sess.UploadStats()
	if stats.EncodeTextures != 1 || stats.EncodeBytes < int64(v.Bytes()) {
		t.Fatalf("the first frame uploaded %d textures, %d bytes; want the volume's texture, %d bytes", stats.EncodeTextures, stats.EncodeBytes, v.Bytes())
	}
	held := sess.g.volumes.held[v].shared
	sess.ResetUploadStats()
	lo, hi := v.Range()
	styles := []VolumeStyle{
		{Range: [2]float32{lo, lo + (hi-lo)/2}},
		{Mode: VolumeComposite, Transfer: []VolumeStop{{0, color.RGBA{}}, {1, color.RGBA{255, 160, 40, 200}}}, OpacityLength: 4},
		{Mode: VolumeComposite, Step: .3, Clip: []VolumeClip{{Normal: nt3dmath.Vec3{X: 1}, Offset: 15}}},
		{},
	}
	var last image.Image
	for i := range 12 {
		camera = camera.Orbit(15, 4).Zoom(1.05)
		check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: styles[i%len(styles)]}))
		check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i) * .1})))
		last = render(sess)
	}
	if mean, _ := volumeDiff(first, last); mean < 1 {
		t.Errorf("the edits changed the picture by only %.3f", mean)
	}
	// Another node showing the same volume, and another view of the device.
	other, err := s.SetGeometry("again", Geometry{Volume: v, VolumeStyle: styles[1]})
	check(t, err)
	check(t, s.SetTransform(other, nt3dmath.Translation(nt3dmath.Vec3{Y: 30})))
	render(sess)
	view, err := sess.NewView()
	check(t, err)
	defer view.Close()
	render(view)
	stats = sess.UploadStats()
	if stats.EncodeTextures != 0 || stats.UploadTextures != 0 {
		t.Errorf("camera, transform and style edits uploaded %d textures; want none", stats.EncodeTextures+stats.UploadTextures)
	}
	// What was uploaded besides is the bar's and each node's small records.
	if stats.EncodeBytes+stats.UploadBytes >= int64(v.Bytes()) {
		t.Errorf("the edits uploaded %d bytes; the volume is %d and must not be among them", stats.EncodeBytes+stats.UploadBytes, v.Bytes())
	}
	if now := sess.g.volumes.held[v]; now == nil || now.shared != held || view.g.volumes.held[v].shared != held || held.refs != 2 {
		t.Error("the views do not share the one texture uploaded at first")
	}
}

// A volume's texture stays on the GPU while a scene shows the volume, hidden
// or out of view included, and is released when the scene shows another or
// none; a frame built by hand keeps its volumes until the next frame.
func TestGPUVolumeIsReleasedWhenNothingShowsIt(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{24, 24, 12}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	s, id := phantomScene(t, v, VolumeStyle{})
	camera := DefaultCamera().Fit(v.Bounds(), 1)
	render := func() {
		t.Helper()
		f, err := s.Frame(camera, 64, 64)
		check(t, err)
		_, err = sess.RenderToImage(f)
		check(t, err)
	}
	textures := func() int {
		sess.g.shared.mu.Lock()
		defer sess.g.shared.mu.Unlock()
		return len(sess.g.shared.volume.textures)
	}
	render()
	if textures() != 1 {
		t.Fatalf("%d volume textures after the first frame; want 1", textures())
	}
	check(t, s.SetVisible(id, false))
	render()
	render()
	if textures() != 1 {
		t.Errorf("hiding the node released its volume's texture")
	}
	check(t, s.SetVisible(id, true))
	sess.ResetUploadStats()
	render()
	if n := sess.UploadStats().EncodeTextures; n != 0 {
		t.Errorf("showing the node again uploaded %d textures; want none", n)
	}
	// Another volume in its place: the first is released, the second uploaded.
	w := testPhantom(t, VolumeUint16, [3]int{16, 16, 16}, nt3dmath.Vec3{})
	check(t, s.SetNodeGeometry(id, Geometry{Volume: w}))
	render()
	if textures() != 1 || sess.g.volumes.held[v] != nil || sess.g.volumes.held[w] == nil {
		t.Errorf("after replacing the volume the session holds %d textures, the old one %v", textures(), sess.g.volumes.held[v] != nil)
	}
	check(t, s.Remove(id))
	render()
	if textures() != 0 || len(sess.g.volumes.held) != 0 {
		t.Errorf("after removing the node the session holds %d volume textures; want none", textures())
	}
	// By hand: kept while frames show it, released by the first that does not.
	manual := Frame{Width: 64, Height: 64, Matrix: nt3dmath.Identity(), Draws: []Draw{{Geometry: Geometry{Volume: v}}}}
	for range 2 {
		_, err = sess.RenderToImage(manual)
		check(t, err)
	}
	if textures() != 1 {
		t.Errorf("%d volume textures for a frame built by hand; want 1", textures())
	}
	manual.Draws = nil
	_, err = sess.RenderToImage(manual)
	check(t, err)
	if textures() != 0 {
		t.Errorf("%d volume textures after a frame without the volume; want none", textures())
	}
	// Closing a session releases what it holds.
	other, err := NewGPUSession(dev)
	check(t, err)
	_, err = other.RenderToImage(Frame{Width: 64, Height: 64, Matrix: nt3dmath.Identity(), Draws: []Draw{{Geometry: Geometry{Volume: v}}}})
	check(t, err)
	shared := other.g.shared
	check(t, other.Close())
	if len(shared.volume.textures) != 0 {
		t.Error("closing a session left its volume texture")
	}
}

// A volume larger than the device's 3D textures is drawn in bricks, which
// need no texture as large (TestGPUVolumeInBricks…), and a later volume
// that fits is still held whole.
func TestGPUVolumeBeyondTheDeviceLimitIsDrawnInBricks(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	if limit := volumeTextureLimit(dev); limit < 256 {
		t.Errorf("the device holds 3D textures of only %d a side", limit)
	}
	real := volumeTextureLimit
	volumeTextureLimit = func(*wgpu.Device) uint32 { return 16 }
	defer func() { volumeTextureLimit = real }()
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{24, 8, 8}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	s, _ := phantomScene(t, v, VolumeStyle{})
	f, err := s.Frame(DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
	check(t, err)
	got, err := sess.RenderToImage(f)
	check(t, err)
	if res, ok := sess.VolumeResidency(v); !ok || res.Whole || !res.Complete() || res.Bricks != 1 {
		t.Fatalf("residency %+v; want the volume's one brick", res)
	}
	want, err := RenderSoftware(f)
	check(t, err)
	if mean, far := volumeDiff(want.Image, got); mean > .25 || far > .005 {
		t.Errorf("differs from software by a mean of %.3f, %.2f%% far", mean, far*100)
	}
	small := testPhantom(t, VolumeUint8, [3]int{16, 8, 8}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	s2, _ := phantomScene(t, small, VolumeStyle{})
	f2, err := s2.Frame(DefaultCamera().Fit(small.Bounds(), 1), 64, 64)
	check(t, err)
	if _, err := sess.RenderToImage(f2); err != nil {
		t.Fatal(err)
	}
	if res, _ := sess.VolumeResidency(small); !res.Whole {
		t.Errorf("a volume within the limit is held as %+v, not whole", res)
	}
}

// Upload and Warm stage a volume's texture ahead of the frame that shows
// it, and UploadRemaining counts its bytes until they have.
func TestGPUVolumeIsStagedByUploadAndWarm(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	v := testPhantom(t, VolumeUint16, [3]int{32, 24, 16}, nt3dmath.Vec3{})
	s, _ := phantomScene(t, v, VolumeStyle{Mode: VolumeComposite})
	f, err := s.Frame(DefaultCamera().Fit(v.Bounds(), 1), 64, 64)
	check(t, err)
	for _, how := range []string{"Upload", "Warm"} {
		sess, err := NewGPUSession(dev)
		check(t, err)
		bytes, items, err := sess.UploadRemaining(f)
		check(t, err)
		if bytes < int64(v.Bytes()) || items < 1 {
			t.Errorf("%s: UploadRemaining = %d bytes, %d items before; want the volume's %d bytes", how, bytes, items, v.Bytes())
		}
		sess.ResetUploadStats()
		if how == "Upload" {
			uploaded, remaining, err := sess.Upload(f, 0)
			check(t, err)
			if uploaded < int64(v.Bytes()) || remaining != 0 {
				t.Errorf("Upload = %d bytes, %d remaining; want at least the volume's %d and none", uploaded, remaining, v.Bytes())
			}
		} else {
			check(t, sess.Warm(f, 0))
		}
		if stats := sess.UploadStats(); stats.UploadTextures != 1 || stats.UploadBytes < int64(v.Bytes()) {
			t.Errorf("%s staged %d textures, %d bytes; want the volume's", how, stats.UploadTextures, stats.UploadBytes)
		}
		if bytes, _, err := sess.UploadRemaining(f); err != nil || bytes >= int64(v.Bytes()) {
			t.Errorf("%s: UploadRemaining = %d bytes, %v after; the volume's %d must not be among them", how, bytes, err, v.Bytes())
		}
		sess.ResetUploadStats()
		img, err := sess.RenderToImage(f)
		check(t, err)
		if n := sess.UploadStats().EncodeTextures; n != 0 {
			t.Errorf("%s: the frame uploaded %d textures; want none", how, n)
		}
		if mean, far := volumeDiff(img, softwareRender(f)); mean > .25 || far > .005 {
			t.Errorf("%s: the staged volume draws %.3f from software, %.2f%% of pixels far", how, mean, far*100)
		}
		check(t, sess.Close())
	}
}

// A volume draws in multisampled and supersampled frames, with
// post-processing, and beside transparent meshes with and without
// order-independent transparency, as software draws it.
func TestGPUVolumeInOtherKindsOfFrame(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	v := testPhantom(t, VolumeUint8, [3]int{40, 36, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2})
	style := VolumeStyle{Mode: VolumeComposite, Transfer: []VolumeStop{{0, color.RGBA{}}, {.3, color.RGBA{60, 120, 255, 40}}, {1, color.RGBA{255, 240, 200, 255}}}, OpacityLength: 3}
	// Outlines are measured in the frame's pixels, whatever the target's.
	style.Box = VolumeOutline{Color: color.RGBA{255, 255, 255, 160}, Width: 2}
	style.Sections = []VolumeSection{{Plane: VolumeClip{Facing: true}, Opacity: .5, Outline: VolumeOutline{Color: color.RGBA{0, 224, 255, 255}, Width: 3}}}
	s, _ := phantomScene(t, v, style)
	center := v.Bounds().Min.Add(v.Bounds().Max).Scale(.5)
	// A pane of glass in front of the volume and one behind it.
	for i, y := range []float32{-30, 30} {
		pane, err := TransformGeometry(quad(14, 0, color.RGBA{60, 220, 120, 110}, glass, false), nt3dmath.Translation(center.Add(nt3dmath.Vec3{Y: y})).Mul(nt3dmath.RotationX(math.Pi/2)))
		check(t, err)
		pane.Material = &Material{Alpha: AlphaTransparent, DoubleSided: true, Shading: ShadeUnlit}
		_, err = s.SetGeometry(fmt.Sprintf("pane %d", i), pane)
		check(t, err)
	}
	camera := Camera{Projection: Perspective, Elevation: 10, Azimuth: -90}.Fit(s.Bounds(), 1.25)
	plain, err := s.StillFrame(camera, 120, 96)
	check(t, err)
	base := softwareRender(plain)
	for name, change := range map[string]func(*Frame){
		"plain":        func(f *Frame) {},
		"MSAA":         func(f *Frame) { f.MSAA = true },
		"supersampled": func(f *Frame) { f.Supersample = 2 },
		"OIT":          func(f *Frame) { f.OIT = true },
		"bloom":        func(f *Frame) { f.PostProcess.Bloom.Strength = .4 },
	} {
		f := plain
		change(&f)
		gpu, err := r.Render(f)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		software := softwareRender(f)
		// Software ignores MSAA, so the bar's and panes' edges differ there.
		meanLimit, farLimit := .25, .005
		if name == "MSAA" {
			meanLimit, farLimit = 1, .03
		}
		// Bloom spreads the outlines' thin bright lines, which the two
		// renderers blur a little differently: the same picture without
		// outlines is within a quarter of a level.
		if name == "bloom" {
			meanLimit = 1
		}
		mean, far := volumeDiff(gpu, software)
		if mean > meanLimit || far > farLimit {
			t.Errorf("%s: GPU and software differ by %.3f on average, %.2f%% of pixels by more than 12", name, mean, far*100)
		}
		if dir := os.Getenv("NT3D_VOLUME_DEBUG"); dir != "" {
			t.Logf("%s: mean %.3f, far %.2f%%", name, mean, far*100)
			savePNG(t, filepath.Join(dir, name+"-gpu.png"), gpu)
			savePNG(t, filepath.Join(dir, name+"-software.png"), software)
		}
		if mean, _ := volumeDiff(software, base); name != "plain" && name != "bloom" && name != "OIT" && mean > 2 {
			t.Errorf("%s: software differs from the plain frame by %.3f", name, mean)
		}
	}
}

// A volume costs the GPU its samples once and little each frame after. This
// measures both apart, for the benchmark grids and, unless -short, one of
// 512×512×256: the upload alone (GPUSession.Upload, after the pipelines are
// made with a volume of a few samples), then frames in which the camera
// turns and the style changes, as an application's do, which must upload no
// texture. It logs dimensions, the bytes on the GPU, the upload's time, and
// each frame's time and allocations, drawn and read back at 640×480, beside
// software's at the same size; docs/performance/volume.md records a run.
func TestGPUVolumeUploadAndFrameCost(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	grids := benchVolumeGrids
	if !testing.Short() {
		grids = append(grids[:len(grids):len(grids)], struct {
			name    string
			format  VolumeFormat
			size    [3]int
			spacing nt3dmath.Vec3
		}{"512x512x256", VolumeInt16, [3]int{512, 512, 256}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2}})
	}
	const w, h = 640, 480
	for _, g := range grids {
		for _, mode := range []VolumeMode{VolumeMIP, VolumeComposite} {
			sess, err := NewGPUSession(dev)
			check(t, err)
			style := VolumeStyle{Mode: mode, Transfer: benchVolumeTransfer, OpacityLength: 4}
			// Make the pipelines first, so the upload is timed alone.
			tiny := testPhantom(t, g.format, [3]int{4, 4, 4}, nt3dmath.Vec3{})
			warm := Frame{Width: w, Height: h, Matrix: nt3dmath.Identity(), Draws: []Draw{{Geometry: Geometry{Volume: tiny, VolumeStyle: style}}}}
			_, err = sess.RenderToImage(warm)
			check(t, err)

			v := testPhantom(t, g.format, g.size, g.spacing)
			s := NewScene()
			s.SetLook(Look{Background: color.RGBA{A: 255}})
			id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
			check(t, err)
			camera := Camera{Projection: Perspective, Elevation: 20, Azimuth: 30}.Fit(v.Bounds(), 1)
			f, err := s.Frame(camera, w, h)
			check(t, err)
			sess.ResetUploadStats()
			start := time.Now()
			uploaded, remaining, err := sess.Upload(f, 0)
			check(t, err)
			_, err = sess.RenderToImage(f) // The first frame waits for the upload to land.
			check(t, err)
			upload := time.Since(start)
			if uploaded < int64(v.Bytes()) || remaining != 0 {
				t.Fatalf("%s: uploaded %d bytes, %d remaining; want the volume's %d", g.name, uploaded, remaining, v.Bytes())
			}

			sess.ResetUploadStats()
			lo, hi := v.Range()
			frame := func(i int) {
				camera = camera.Orbit(7, 1)
				style.Range = [2]float32{lo, lo + (hi-lo)*float32(4+i%5)/8}
				check(t, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: style}))
				f, err := s.Frame(camera, w, h)
				check(t, err)
				_, err = sess.RenderToImage(f)
				check(t, err)
			}
			const frames = 24
			best, total := time.Hour, time.Duration(0)
			for i := range frames {
				start := time.Now()
				frame(i)
				d := time.Since(start)
				best, total = min(best, d), total+d
			}
			allocs := testing.AllocsPerRun(8, func() { frame(0) })
			if stats := sess.UploadStats(); stats.EncodeTextures+stats.UploadTextures != 0 || stats.EncodeBytes+stats.UploadBytes >= int64(v.Bytes()) {
				t.Errorf("%s: steady frames uploaded %d textures, %d bytes; want no texture", g.name, stats.EncodeTextures+stats.UploadTextures, stats.EncodeBytes+stats.UploadBytes)
			}
			softStart := time.Now()
			softwareRender(f)
			soft := time.Since(softStart)
			name := map[VolumeMode]string{VolumeMIP: "MIP", VolumeComposite: "composite"}[mode]
			t.Logf("%-12s %-6s %-9s %6.1f MB on GPU, upload %6.1f ms (%5.0f MB/s), frame mean %5.2f ms, best %5.2f ms, %3.0f allocs; software frame %6.1f ms",
				g.name, v.Format(), name, float64(v.Bytes())/(1<<20), float64(upload.Microseconds())/1000, float64(v.Bytes())/(1<<20)/upload.Seconds(),
				float64(total.Microseconds())/1000/frames, float64(best.Microseconds())/1000, allocs, float64(soft.Microseconds())/1000)
			check(t, sess.Close())
		}
	}
}

// Over a transparent background a volume leaves the host's picture showing
// through what it does not cover: a session composing onto a target it was
// told to keep (GPUTarget.Load) blends the volume by its coverage, wholly
// where the volume is opaque, partly where it is thin, and not at all
// outside it. Over an opaque background the same coverage shows the frame's
// own background instead.
func TestGPUVolumeOverATransparentBackground(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()
	data := make([]uint8, 8*8*8)
	v := newTestVolume(t, VolumeGrid{Size: [3]int{8, 8, 8}, Uint8: data, Origin: nt3dmath.Vec3{X: -3.5, Y: -3.5, Z: -3.5}})
	hostBG := color.RGBA{20, 120, 220, 255}
	const w, h = 64, 64
	draw := func(opacity uint8, background color.RGBA) *image.NRGBA {
		t.Helper()
		s := NewScene()
		s.SetLook(Look{Background: background})
		// Eight units of one opacity per eight: the coverage is the opacity.
		_, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, Transfer: hazeOf(opacity), OpacityLength: 8}})
		check(t, err)
		f, err := s.Frame(lookAlong(nt3dmath.Vec3{Z: 30}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 8, 100), w, h)
		check(t, err)
		tex, view := createHostTarget(t, dev, w, h, gputypes.TextureFormatRGBA8Unorm)
		enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "host frame"})
		check(t, err)
		pass, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{
			View: view, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore,
			ClearValue: gputypes.Color{R: float64(hostBG.R) / 255, G: float64(hostBG.G) / 255, B: float64(hostBG.B) / 255, A: 1},
		}}})
		check(t, err)
		check(t, pass.End())
		check(t, session.Encode(f, enc, GPUTarget{Color: view, Format: gputypes.TextureFormatRGBA8Unorm, Width: w, Height: h, Load: true}))
		cmd, err := enc.Finish()
		check(t, err)
		_, err = dev.Queue().Submit(cmd)
		check(t, err)
		dev.Poll(wgpu.PollWait)
		dev.FreeCommandBuffer(cmd)
		return readHostTarget(t, dev, tex, w, h, gputypes.TextureFormatRGBA8Unorm, false)
	}
	clear := color.RGBA{}
	opaque := draw(255, clear)
	if got := at(opaque, w/2, h/2); !closeRGB(got, color.RGBA{255, 255, 255, 255}, 2) {
		t.Errorf("an opaque volume over a transparent background: %v; want white", got)
	}
	if got := at(opaque, 2, 2); !closeRGB(got, hostBG, 2) {
		t.Errorf("outside the volume: %v; want the host's %v", got, hostBG)
	}
	thin := draw(128, clear)
	if got := at(thin, w/2, h/2); !(got.R > hostBG.R+60 && got.R < 240 && got.G > hostBG.G+30 && got.G < 250 && got.B >= hostBG.B-2) {
		t.Errorf("a half-covering white volume over the host's %v: %v; want a mix of the two", hostBG, got)
	}
	if got := at(draw(0, clear), w/2, h/2); !closeRGB(got, hostBG, 2) {
		t.Errorf("a clear volume: %v; want the host's %v", got, hostBG)
	}
	// An opaque background takes the host's place.
	red := color.RGBA{200, 0, 0, 255}
	if got := at(draw(128, red), w/2, h/2); !(got.R > 200 && got.G > 60 && got.G < 250 && got.G == got.B) {
		t.Errorf("a half-covering white volume over an opaque red background: %v; want pink", got)
	}
}

// A volume brings its own light to its draw, where the scene's lighting is
// bound for every other. What is blended over a volume, or drawn after it,
// is still lit and shadowed by the scene's lights.
func TestGPUSceneLightingOutlastsAVolume(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	sess, err := NewGPUSession(dev)
	check(t, err)
	defer sess.Close()
	v := testPhantom(t, VolumeUint8, [3]int{20, 20, 20}, nt3dmath.Vec3{X: .1, Y: .1, Z: .1})
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}, Lighting: shadowLit})
	id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: VolumeStyle{Mode: VolumeComposite, OpacityLength: .05, Range: [2]float32{-1, 0}}})
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: -1, Y: -1, Z: -1})))
	pane := quad(1.6, 1.5, color.RGBA{0, 120, 255, 160}, &Material{Alpha: AlphaTransparent}, false)
	_, err = s.SetGeometry("pane", pane)
	check(t, err)
	_, err = s.SetGeometry("caster", quad(.5, 2.5, color.RGBA{255, 200, 90, 255}, nil, false))
	check(t, err)
	hole := cube(t, .6, white)
	hole.Material = &Material{Shading: ShadeUnlit, Alpha: AlphaHoldout}
	hole.Outline = OutlineStyle{Width: 3, Color: color.RGBA{255, 0, 200, 255}}
	id, err = s.SetGeometry("hole", hole)
	check(t, err)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 1.2, Y: -1.2, Z: 3})))
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 2, 60)
	got, software := parityScene(t, sess, s, camera, 1, .02)
	// The pane shows light and shadow: the caster's shadow falls on it.
	f, err := s.Frame(camera, 160, 160)
	check(t, err)
	lx, ly := pixel(f, nt3dmath.Vec3{X: 1.3, Y: .8, Z: 1.5})
	dx, dy := pixel(f, nt3dmath.Vec3{X: -1.2, Z: 1.5})
	for name, img := range map[string]image.Image{"the GPU": got, "software": software} {
		if lit, dark := at(img, lx, ly), at(img, dx, dy); int(dark.B)+30 > int(lit.B) {
			t.Errorf("%s: the pane over the volume is %v lit and %v in shadow", name, lit, dark)
		}
	}
}
