// Copyright (c) 2026 Neomantra Corp.

package nt3dwidget

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
	"strings"
	"testing"
	"time"
)

// failRenderer fails with err, a missing GPU when nil, until ok.
type failRenderer struct {
	closed, ok bool
	err        error
}

func (r *failRenderer) Render(f Frame) (image.Image, error) {
	switch {
	case r.ok:
		return image.NewRGBA(image.Rect(0, 0, f.Width, f.Height)), nil
	case r.err != nil:
		return nil, r.err
	}
	return nil, fmt.Errorf("no adapter: %w", nt3d.ErrGPUUnavailable)
}
func (r *failRenderer) Close() error { r.closed = true; return nil }
func scene(t *testing.T) *nt3d.Scene {
	t.Helper()
	s := nt3d.NewScene()
	_, err := s.SetGeometry("point", nt3d.Geometry{Points: []nt3d.Point{{Radius: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestFallbackAndStaleFrame(t *testing.T) {
	r := &failRenderer{}
	m := New(scene(t), 30, 10, WithRenderer(r))
	defer m.Close()
	m.started = true
	cmd := m.schedule()
	if cmd == nil {
		t.Fatal("no render")
	}
	msg := cmd().(rendered)
	if msg.renderMode != Software || msg.frame == nil {
		t.Fatal("no fallback")
	}
	m.Update(msg)
	if m.RenderMode() != Software || m.RequestedRenderMode() != WebGPU || !r.closed {
		t.Fatal("fallback state")
	}
	m.busy = false
	m.SetRenderMode(Wireframe)
	seq := m.seq
	m.Update(rendered{id: m.id, seq: seq - 1, renderMode: Software, err: errors.New("old")})
	if m.RenderMode() != Wireframe {
		t.Fatal("stale render changed mode")
	}
}
func TestSceneEditsAndResize(t *testing.T) {
	s := scene(t)
	m := New(s, 30, 10, WithRenderMode(Software))
	defer m.Close()
	m.started = true
	old := frameOf(t, m)
	id, _ := s.Find("point")
	if err := s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: .2})); err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(struct{}{})
	if cmd == nil {
		t.Fatal("scene change not scheduled")
	}
	if next := frameOf(t, m); old.Revision != next.Revision || next.Draws[0].World[12] != .2 {
		t.Fatal("transform update")
	}
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 20})
	if m.width != 50 || m.height != 20 {
		t.Fatal("resize")
	}
	m.Close()
	if _, _, err := m.Snapshot(10, 10); err == nil {
		t.Fatal("closed snapshot")
	}
}
func TestPacingAndModelIsolation(t *testing.T) {
	m := New(scene(t), 80, 24, WithRenderMode(Software))
	defer m.Close()
	seq := m.seq
	_, cmd := m.Update(rendered{id: m.id + 1, seq: seq, renderMode: Wireframe})
	if cmd != nil || m.RenderMode() != Software {
		t.Fatal("foreign message")
	}
	if !m.paced(200 * time.Millisecond) {
		t.Fatal("slow glyph frame not detected")
	}
	m.started = true
	m.dirty = false
	m.camera.AutoRotate = true
	m.lastInput = time.Now()
	generation := m.wake
	m.Update(tick{id: m.id, generation: generation - 1})
	if m.dirty {
		t.Fatal("stale tick")
	}
}

// messages runs a command and the commands it batches, collecting messages.
func messages(cmd tea.Cmd) (out []tea.Msg) {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			out = append(out, messages(c)...)
		}
	default:
		out = append(out, msg)
	}
	return out
}

func TestGPUFailureIsReported(t *testing.T) {
	r := &failRenderer{err: errors.New("out of memory")}
	s := scene(t)
	m := New(s, 30, 10, WithRenderer(r))
	defer m.Close()
	m.started = true
	msg := m.schedule()().(rendered)
	if msg.renderMode != WebGPU || msg.err == nil || msg.frame != nil {
		t.Fatal("fell back instead of reporting")
	}
	_, cmd := m.Update(msg)
	reported := false
	for _, msg := range messages(cmd) {
		if v, ok := msg.(RenderFailedMsg); ok && v.ID == m.ID() && v.Err != nil {
			reported = true
		}
	}
	if !reported || m.Failed() == nil || m.RenderMode() != WebGPU || r.closed {
		t.Fatalf("reported=%v failed=%v mode=%v closed=%v", reported, m.Failed(), m.RenderMode(), r.closed)
	}
	if view := m.View().Content; !strings.Contains(view, "Not rendered: out of memory") {
		t.Fatalf("view %q", view)
	}
	// Moving the camera cannot help, so nothing renders.
	if m.SetCamera(m.Camera().Orbit(10, 0)) != nil || m.Busy() {
		t.Fatal("rendered again for a camera change")
	}
	// A smaller scene is tried on the GPU again.
	r.ok = true
	_, err := s.SetGeometry("point", nt3d.Geometry{Points: []nt3d.Point{{Radius: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	retry := m.Refresh()
	if m.Failed() != nil || m.Err() != nil || retry == nil {
		t.Fatal("scene change did not retry")
	}
	for _, msg := range messages(retry) {
		m.Update(msg)
	}
	if !m.Busy() {
		t.Fatal("the retry did not render")
	}
	// Choosing a mode also clears it.
	m.failed = errors.New("again")
	m.busy = false
	m.SetRenderMode(Software)
	if m.Failed() != nil {
		t.Fatal("SetRenderMode kept the failure")
	}
}

func TestGPUFailureCanFallBack(t *testing.T) {
	r := &failRenderer{err: errors.New("out of memory")}
	m := New(scene(t), 30, 10, WithRenderer(r), WithGPUFailure(FallBackOnGPUFailure))
	defer m.Close()
	m.started = true
	msg := m.schedule()().(rendered)
	if msg.renderMode != Software || msg.frame == nil {
		t.Fatal("no fallback")
	}
	m.Update(msg)
	if m.Failed() != nil || m.RenderMode() != Software || !r.closed {
		t.Fatal("fallback state")
	}
	// Software drew the frame: the GPU's failure is not the frame's error.
	if m.Err() != nil {
		t.Fatalf("error after a good fallback frame: %v", m.Err())
	}
}

// A frame's render error stands until a frame draws without one.
func TestRenderErrorClearsOnAGoodFrame(t *testing.T) {
	m := New(scene(t), 30, 10, WithRenderMode(Software))
	defer m.Close()
	m.started = true
	broken := errors.New("broken frame")
	m.Update(rendered{id: m.id, seq: m.seq, renderMode: Software, err: broken})
	if !errors.Is(m.Err(), broken) {
		t.Fatalf("error %v, want the frame's", m.Err())
	}
	m.busy, m.dirty = false, true
	m.Update(m.schedule()().(rendered))
	if m.Err() != nil {
		t.Fatalf("error %v after a good frame", m.Err())
	}
}

func TestFitShowsTheScene(t *testing.T) {
	s := nt3d.NewScene()
	g, err := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 300, Y: 120, Z: 80}})
	if err != nil {
		t.Fatal(err)
	}
	g, err = nt3d.TransformGeometry(g, nt3dmath.Translation(nt3dmath.Vec3{X: 1000, Y: -500, Z: 40}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetGeometry("part", g); err != nil {
		t.Fatal(err)
	}
	m := New(s, 40, 12, WithRenderer(&failRenderer{ok: true}))
	defer m.Close()
	m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if m.Camera().Target != (nt3dmath.Vec3{X: 1000, Y: -500, Z: 40}) {
		t.Fatalf("target %v", m.Camera().Target)
	}
	f := frameOf(t, m)
	b := s.Bounds()
	for _, p := range []nt3dmath.Vec3{b.Min, b.Max} {
		if _, _, _, ok := f.Matrix.Project(p, f.Width, f.Height); !ok {
			t.Fatalf("corner %v not in view", p)
		}
	}
}

// recordRenderer returns an opaque NRGBA image, as GPU readbacks are, and
// remembers the frame it drew.
type recordRenderer struct{ frame Frame }

func (r *recordRenderer) Render(f Frame) (image.Image, error) {
	r.frame = f
	img := image.NewNRGBA(image.Rect(0, 0, f.Width, f.Height))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	return img, nil
}
func (r *recordRenderer) Close() error { return nil }

func TestSupersampleAndPostProcess(t *testing.T) {
	r := &recordRenderer{}
	marked := func(img *image.RGBA) { img.Pix[0] = 200 }
	m := New(scene(t), 30, 10, WithRenderer(r), WithSupersample(3), WithImageFilter(marked))
	defer m.Close()
	m.started = true
	msg := m.schedule()().(rendered)
	if r.frame.Supersample != 3 || m.Supersample() != 3 {
		t.Fatalf("GPU frame supersample %d", r.frame.Supersample)
	}
	// The post-process sees the GPU's NRGBA pixels as RGBA, in place.
	if img, ok := msg.frame.(*image.RGBA); !ok || img.Pix[0] != 200 {
		t.Fatalf("post-process not applied: %T", msg.frame)
	}
	// Software frames are not supersampled, but are post-processed.
	soft := New(scene(t), 30, 10, WithRenderMode(Software), WithSupersample(3), WithImageFilter(marked))
	defer soft.Close()
	soft.started = true
	msg = soft.schedule()().(rendered)
	if img, ok := msg.frame.(*image.RGBA); !ok || img.Pix[0] != 200 || msg.renderMode != Software {
		t.Fatal("software frame not post-processed")
	}
	if m.SetSupersample(9); m.Supersample() != 4 {
		t.Fatal("factor not limited")
	}
	img, _, err := m.Snapshot(40, 20)
	if err != nil || color.RGBAModel.Convert(img.At(0, 0)).(color.RGBA).R != 200 {
		t.Fatal("snapshot not post-processed", err)
	}
}

func TestMSAAAndEffects(t *testing.T) {
	r := &recordRenderer{}
	fx := nt3d.PostProcess{
		Exposure: 0.5,
		ToneMap:  nt3d.ACESToneMap,
		Vignette: 0.4,
		Bloom:    nt3d.Bloom{Strength: 0.6, Threshold: 0.8},
		SSAO:     nt3d.SSAO{Strength: 0.5},
	}
	m := New(scene(t), 30, 10, WithRenderer(r), WithMSAA(true), WithPostProcess(fx))
	defer m.Close()
	if !m.MSAA() || m.PostProcess() != fx {
		t.Fatalf("initial MSAA=%v Effects=%+v", m.MSAA(), m.PostProcess())
	}
	m.started = true
	_ = m.schedule()().(rendered)
	if !r.frame.MSAA || r.frame.PostProcess != fx {
		t.Fatalf("scheduled frame MSAA=%v PostProcess=%+v", r.frame.MSAA, r.frame.PostProcess)
	}
	m.SetMSAA(false)
	fx2 := nt3d.PostProcess{Vignette: 0.25}
	m.SetPostProcess(fx2)
	if m.MSAA() || m.PostProcess() != fx2 {
		t.Fatalf("updated MSAA=%v Effects=%+v", m.MSAA(), m.PostProcess())
	}
	_, _, err := m.Snapshot(32, 16)
	if err != nil || r.frame.MSAA || r.frame.PostProcess != fx2 {
		t.Fatalf("snapshot MSAA=%v PostProcess=%+v err=%v", r.frame.MSAA, r.frame.PostProcess, err)
	}
}

func TestOITAndSceneLightsDefaultVsOverride(t *testing.T) {
	s := scene(t)
	lightNode, err := s.Add(nt3d.Root, "spot")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNodeLight(lightNode, nt3d.Light{
		Kind:       nt3d.SpotLight,
		Intensity:  2.5,
		InnerAngle: 0.2 * 180 / math.Pi,
		OuterAngle: 0.5 * 180 / math.Pi,
	}); err != nil {
		t.Fatal(err)
	}

	r := &recordRenderer{}
	m := New(s, 30, 10, WithRenderer(r), WithOIT(true))
	defer m.Close()
	if !m.OIT() {
		t.Fatal("expected initial OIT=true")
	}
	m.started = true
	_ = m.schedule()().(rendered)
	if !r.frame.OIT {
		t.Fatal("scheduled frame missing OIT=true")
	}
	if len(r.frame.Lighting.Lights) != 1 || r.frame.Lighting.Lights[0].Kind != nt3d.SpotLight {
		t.Fatalf("expected SceneLights preserved when SetLighting not called, got %+v", r.frame.Lighting.Lights)
	}

	m.SetOIT(false)
	custom := nt3d.Lighting{Lights: []nt3d.Light{{Kind: nt3d.DirectionalLight, Direction: nt3dmath.Vec3{Z: 1}, Intensity: 0.7}}}
	m.SetLighting(custom)
	if m.OIT() {
		t.Fatal("expected updated OIT=false")
	}
	_, _, err = m.Snapshot(32, 16)
	if err != nil || r.frame.OIT || len(r.frame.Lighting.Lights) != 1 || r.frame.Lighting.Lights[0].Kind != nt3d.DirectionalLight {
		t.Fatalf("snapshot OIT=%v Lights=%+v err=%v", r.frame.OIT, r.frame.Lighting.Lights, err)
	}
}

// The frame rate counts frames shown over the last second, and falls to
// zero once a second passes without one.
func TestFrameRate(t *testing.T) {
	m := &Model{}
	if m.FrameRate() != 0 {
		t.Fatal("rate before any frame")
	}
	now := time.Now()
	m.shown = []time.Time{now.Add(-1500 * time.Millisecond), now.Add(-900 * time.Millisecond), now.Add(-600 * time.Millisecond), now.Add(-300 * time.Millisecond), now}
	if r := m.FrameRate(); r < 3.2 || r > 3.4 {
		t.Fatalf("rate %.2f, want 3 frames in 0.9 s", r)
	}
	if len(m.shown) != 4 {
		t.Fatalf("%d frames kept, want the last second's 4", len(m.shown))
	}
	m.shown = []time.Time{now.Add(-2 * time.Second)}
	if m.FrameRate() != 0 {
		t.Fatal("rate after a second without frames")
	}
}

// Auto-rotation turns by the time between ticks: a slow frame turns as far
// as the fast ones it stood for.
func TestAutoRotateFollowsTime(t *testing.T) {
	m := New(scene(t), 80, 24, WithRenderMode(Software))
	defer m.Close()
	m.camera.AutoRotate = true
	start := time.Now()
	m.lastInput = start.Add(-time.Hour)
	turn := func(at time.Time) float64 {
		before := m.camera.Azimuth
		m.Update(tick{id: m.id, generation: m.wake, at: at})
		return m.camera.Azimuth - before
	}
	turn(start)
	if got := turn(start.Add(200 * time.Millisecond)); math.Abs(got-6) > 1e-9 {
		t.Fatalf("a 200 ms frame turned %v°, want 6°", got)
	}
	if got := turn(start.Add(1200*time.Millisecond + time.Hour)); math.Abs(got-30) > 1e-9 {
		t.Fatalf("a long gap turned %v°, want at most a second's 30°", got)
	}
}

func TestCameraOriginParityInWidget(t *testing.T) {
	const ox, oy, oz = 5_839_600.25, -4_507_520.5, 250.75
	s := nt3d.NewScene()
	ball, err := nt3d.BuildSphere(nt3d.Sphere{Radius: 0.8, Color: color.RGBA{R: 230, G: 110, B: 40, A: 255}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.SetGeometry("ball", ball)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNodeOrigin(id, [3]float64{ox, oy, oz}); err != nil {
		t.Fatal(err)
	}

	cam := nt3d.DefaultCamera().LookAt(nt3dmath.Vec3{X: 0, Y: -3.4, Z: 0}, nt3dmath.Vec3{})
	cam.Pose[12], cam.Pose[13], cam.Pose[14] = 0, 0, 0
	cam.Origin = [3]float64{ox, oy - 3.4, oz}

	r := &recordRenderer{}
	m := New(s, 40, 20, WithRenderer(r))
	defer m.Close()
	m.SetCamera(cam)
	m.SetLighting(nt3d.Lighting{
		Lights: []nt3d.Light{{
			Kind:      nt3d.PointLight,
			Position:  nt3dmath.Vec3{X: float32(ox), Y: float32(oy - 2), Z: float32(oz + 2)},
			Intensity: 1.5,
		}},
	})
	m.started = true
	_ = m.schedule()().(rendered)

	if r.frame.Origin != cam.Origin {
		t.Fatalf("scheduled frame Origin = %v, want %v", r.frame.Origin, cam.Origin)
	}
	// Camera eye in camera-relative frame space must sit near (0, 0, 0), so the
	// sphere at relative (0, +3.4, 0) projects cleanly onto the screen center.
	cx, cy, cz, cw := r.frame.Matrix.Transform(r.frame.Draws[0].World.Point(nt3dmath.Vec3{}))
	if cw <= 0 || math.Abs(float64(cx/cw)) > 1e-4 || math.Abs(float64(cy/cw)) > 1e-4 || cz <= 0 || cz >= cw {
		t.Fatalf("sphere center did not project to screen center in widget frame: clip=(%g,%g,%g,%g)", cx, cy, cz, cw)
	}
	hit := m.Pick(20, 10)
	if hit == nil || hit.Node != id {
		t.Fatalf("expected center widget Pick to hit geographic sphere, got %+v", hit)
	}
}

// A frame that software or wireframe refuses says nothing about the GPU,
// which did not draw it: the renderer held for WebGPU mode is kept, with its
// uploads, for when that mode is chosen again.
func TestFrameErrorKeepsHeldGPURenderer(t *testing.T) {
	for _, mode := range []RenderMode{Software, Wireframe} {
		t.Run(mode.String(), func(t *testing.T) {
			r := &failRenderer{ok: true}
			m := New(scene(t), 30, 10, WithRenderer(r), WithRenderMode(mode), WithFrameDecorator(func(f *nt3d.Frame) {
				f.DynamicLines = make([]nt3d.Vertex, 1) // Half a line: no renderer draws the frame.
			}))
			defer m.Close()
			m.started = true
			msg := m.schedule()().(rendered)
			if msg.err == nil || msg.fellBack || msg.renderMode != mode {
				t.Fatalf("err=%v fellBack=%v mode=%v", msg.err, msg.fellBack, msg.renderMode)
			}
			m.Update(msg)
			if m.Err() == nil {
				t.Fatal("the frame's error was not kept")
			}
			if r.closed || m.renderer != r {
				t.Fatal("a frame the GPU did not draw closed the GPU renderer")
			}
		})
	}
}

// A camera the scene refuses is reported through Err instead of being drawn
// as some other view, and a sound camera clears it.
func TestInvalidCameraIsReported(t *testing.T) {
	m := New(scene(t), 30, 10, WithRenderMode(Software), WithCamera(nt3d.Camera{FOV: 200}))
	defer m.Close()
	m.started = true
	m.Update(m.schedule()().(rendered))
	if m.Err() == nil || !strings.Contains(m.Err().Error(), "FOV") {
		t.Fatalf("error %v, want the camera's FOV refused", m.Err())
	}
	if hit := m.Pick(15, 5); hit != nil {
		t.Fatalf("picked %+v through a camera that draws nothing", hit)
	}
	m.SetCamera(nt3d.DefaultCamera())
	m.busy, m.dirty = false, true
	m.Update(m.schedule()().(rendered))
	if m.Err() != nil {
		t.Fatalf("error %v after a sound camera", m.Err())
	}

	// The picture above is still being presented, so SetCamera is held to
	// the same on a view of its own.
	set := New(scene(t), 30, 10, WithRenderMode(Software))
	defer set.Close()
	set.started = true
	set.SetCamera(nt3d.Camera{Near: 10, Far: 5})
	set.Update(set.schedule()().(rendered))
	if set.Err() == nil || !strings.Contains(set.Err().Error(), "Far") {
		t.Fatalf("error %v, want SetCamera's Far refused", set.Err())
	}
}

// frameOf is the frame the widget would draw next.
func frameOf(t testing.TB, m *Model) Frame {
	t.Helper()
	f, err := m.frame()
	if err != nil {
		t.Fatal(err)
	}
	return f
}
