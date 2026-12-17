// Copyright (c) 2026 Neomantra Corp.

package nt3dwidget

import (
	"runtime"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
)

// A click's ray leaves the camera through the clicked cell's center, as
// Pick's ray does, so a scene can run its own picking on it.
func TestClickRay(t *testing.T) {
	m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Software))
	defer m.Close()
	cw, ch := m.pic.CellPixelSize()
	want := m.camera.RayFromPixel((7+.5)*float32(cw), (3+.5)*float32(ch), 30*cw, 10*ch)
	if got := m.clickRay(7, 3); got != want {
		t.Fatalf("ray %v, want %v", got, want)
	}
}

func TestDefaultKeyBindingsOptOut(t *testing.T) {
	m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Software), WithDefaultKeyBindings(false))
	defer m.Close()
	before := m.Camera()
	for _, key := range "hjl k+-_=crog" {
		m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		if m.Camera() != before || m.forceGlyph {
			t.Fatalf("disabled key %q changed widget", key)
		}
	}
	WithDefaultKeyBindings(true)(m)
	m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if m.Camera().Projection == before.Projection {
		t.Fatal("enabled projection shortcut did nothing")
	}
}

// The keys move the camera as the mouse does, through Orbit and Zoom, so they
// work on a camera placed by a Pose, which the orbit fields alone do not move.
func TestKeysOrbitAndZoomAPlacedCamera(t *testing.T) {
	placed := nt3d.DefaultCamera()
	placed.Pose = nt3dmath.Identity()
	placed.Pose[12], placed.Pose[13], placed.Pose[14] = 4, -3, 2
	for key, want := range map[rune]nt3d.Camera{
		'h': placed.Orbit(-5, 0),
		'l': placed.Orbit(5, 0),
		'k': placed.Orbit(0, 5),
		'j': placed.Orbit(0, -5),
		'+': placed.Zoom(.9),
		'-': placed.Zoom(1 / .9),
	} {
		m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Software), WithCamera(placed))
		before := m.Camera()
		m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		got := m.Camera()
		m.Close()
		if got.Eye() == before.Eye() {
			t.Errorf("key %q did not move the camera", key)
		}
		if got != want {
			t.Errorf("key %q gave %+v, want %+v", key, got, want)
		}
	}
}

// WithZoomRange stops the wheel and the keys at its limits, exactly, and not
// the program: a camera set beyond one stays, and is zoomed back and no
// farther. A limit of zero is none.
func TestZoomRangeStopsTheWheelAndTheKeys(t *testing.T) {
	cam := nt3d.DefaultCamera()
	cam.Distance = 5
	m := readyWidgetForMouse(t, cam, WithZoomRange(2, 12))
	defer m.Close()
	m.View()
	press := func(key rune) { m.Update(tea.KeyPressMsg{Code: key, Text: string(key)}) }
	wheel := func(button tea.MouseButton) { m.Update(tea.MouseWheelMsg{X: 15, Y: 5, Button: button}) }
	for name, in := range map[string][2]func(){
		"keys":  {func() { press('+') }, func() { press('-') }},
		"wheel": {func() { wheel(tea.MouseWheelUp) }, func() { wheel(tea.MouseWheelDown) }},
	} {
		for range 60 {
			in[0]()
		}
		if d := m.Camera().Distance; d < 2-1e-9 || d > 2+1e-9 {
			t.Errorf("%s: in as far as it goes is %v away; want 2", name, d)
		}
		for range 60 {
			in[1]()
		}
		if d := m.Camera().Distance; d < 12-1e-9 || d > 12+1e-9 {
			t.Errorf("%s: out as far as it goes is %v away; want 12", name, d)
		}
	}
	cam.Distance = 40
	m.SetCamera(cam)
	press('-')
	if d := m.Camera().Distance; d != 40 {
		t.Errorf("a camera set beyond the range went out from 40 to %v", d)
	}
	press('+')
	if d := m.Camera().Distance; d != 40*.9 {
		t.Errorf("a camera set beyond the range came back from 40 to %v; want a step in", d)
	}
	WithZoomRange(0, 0)(m)
	for range 60 {
		press('-')
	}
	if d := m.Camera().Distance; d < 1000 {
		t.Errorf("without limits, 60 steps out went only to %v", d)
	}
}

// Scrolling sideways, as a trackpad does a little of whenever it scrolls at
// all, does not zoom: it once zoomed out, so that a swipe in shook. And the
// wheel at the end of its range draws nothing new.
func TestWheelSidewaysDoesNotZoom(t *testing.T) {
	cam := nt3d.DefaultCamera()
	cam.Distance = 5
	m := readyWidgetForMouse(t, cam, WithZoomRange(2, 12))
	defer m.Close()
	m.View()
	wheel := func(button tea.MouseButton) tea.Cmd {
		_, cmd := m.Update(tea.MouseWheelMsg{X: 15, Y: 5, Button: button})
		return cmd
	}
	for _, button := range []tea.MouseButton{tea.MouseWheelLeft, tea.MouseWheelRight} {
		if wheel(button); m.Camera() != cam {
			t.Errorf("wheel button %v moved the camera from 5 to %v away", button, m.Camera().Distance)
		}
	}
	last := m.Camera().Distance
	for range 40 {
		wheel(tea.MouseWheelUp)
		wheel(tea.MouseWheelRight)
		if d := m.Camera().Distance; d > last {
			t.Fatalf("a swipe in that strays sideways went out from %v to %v", last, d)
		} else {
			last = d
		}
	}
	if cmd := wheel(tea.MouseWheelUp); cmd != nil {
		t.Error("the wheel at the end of its range drew another picture")
	}
}

// WithZoomStep is how far one notch goes, and a notch back undoes it.
func TestZoomStep(t *testing.T) {
	cam := nt3d.DefaultCamera()
	cam.Distance = 5
	for step, want := range map[float64]float64{.05: 4.75, .25: 3.75, 0: 4.5, 1: 4.5, -3: 4.5} {
		m := readyWidgetForMouse(t, cam, WithZoomStep(step))
		m.View()
		m.Update(tea.MouseWheelMsg{X: 15, Y: 5, Button: tea.MouseWheelUp})
		if d := m.Camera().Distance; d < want-1e-9 || d > want+1e-9 {
			t.Errorf("a step of %v goes from 5 to %v; want %v", step, d, want)
		}
		m.Update(tea.KeyPressMsg{Code: '-', Text: "-"})
		if d := m.Camera().Distance; d < 5-1e-9 || d > 5+1e-9 {
			t.Errorf("a step of %v and one back goes to %v; want 5", step, d)
		}
		m.Close()
	}
}

func readyWidgetForMouse(t *testing.T, cam nt3d.Camera, options ...Option) *Model {
	t.Helper()
	m := New(nt3d.NewScene(), 30, 10, append([]Option{WithRenderMode(Software), WithCamera(cam)}, options...)...)
	_ = m.View()
	deadline := time.Now().Add(time.Second)
	for m.zones.Get(m.zoneID).IsZero() {
		if time.Now().After(deadline) {
			m.Close()
			t.Fatal("widget mouse zone was not registered after View")
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	return m
}

// projectScreen projects world point p into screen coordinates (0..width right,
// 0..height down), matching Camera.RayFromPixel's screen convention.
func projectScreen(c nt3d.Camera, p nt3dmath.Vec3, width, height int) (sx, sy float32) {
	mat := c.Matrix(float32(width) / float32(height))
	xc := mat[0]*p.X + mat[4]*p.Y + mat[8]*p.Z + mat[12]
	yc := mat[1]*p.X + mat[5]*p.Y + mat[9]*p.Z + mat[13]
	wc := mat[3]*p.X + mat[7]*p.Y + mat[11]*p.Z + mat[15]
	nx, ny := xc/wc, yc/wc
	return (nx + 1) * 0.5 * float32(width), (1 - ny) * 0.5 * float32(height)
}

// Plain mouse dragging grabs the scene in both axes: dragging right decreases
// Azimuth so a foreground point in front of the target moves right on screen,
// and dragging down increases Elevation so that point moves down on screen.
func TestMouseOrbitDragFollowsCursor(t *testing.T) {
	base := nt3d.DefaultCamera()
	base.Projection = nt3d.Perspective
	// A point on the camera-facing front of an object centered at Target.
	front := base.Target.Add(base.Eye().Sub(base.Target).Scale(0.5))

	t.Run("horizontal drag right moves foreground scene point right", func(t *testing.T) {
		m := readyWidgetForMouse(t, base)
		defer m.Close()

		before := m.Camera()
		sx0, _ := projectScreen(before, front, 300, 200)

		m.Update(tea.MouseClickMsg{X: 10, Y: 5, Button: tea.MouseLeft})
		m.Update(tea.MouseMotionMsg{X: 15, Y: 5, Button: tea.MouseLeft})
		_, cmd := m.Update(tea.MouseReleaseMsg{X: 15, Y: 5, Button: tea.MouseLeft})
		if cmd != nil {
			if msg := cmd(); msg != nil {
				if _, isPick := msg.(PickMsg); isPick {
					t.Fatal("drag release emitted PickMsg")
				}
			}
		}

		after := m.Camera()
		sx1, _ := projectScreen(after, front, 300, 200)
		if !(after.Azimuth < before.Azimuth) {
			t.Fatalf("Azimuth after dragging right = %v, want < %v", after.Azimuth, before.Azimuth)
		}
		if !(sx1 > sx0) {
			t.Fatalf("foreground point screen X after dragging right = %v, want > %v", sx1, sx0)
		}
	})

	t.Run("vertical drag down moves foreground scene point down", func(t *testing.T) {
		m := readyWidgetForMouse(t, base)
		defer m.Close()

		before := m.Camera()
		_, sy0 := projectScreen(before, front, 300, 200)

		m.Update(tea.MouseClickMsg{X: 10, Y: 4, Button: tea.MouseLeft})
		m.Update(tea.MouseMotionMsg{X: 10, Y: 7, Button: tea.MouseLeft})
		m.Update(tea.MouseReleaseMsg{X: 10, Y: 7, Button: tea.MouseLeft})

		after := m.Camera()
		_, sy1 := projectScreen(after, front, 300, 200)
		if !(after.Elevation > before.Elevation) {
			t.Fatalf("Elevation after dragging down = %v, want > %v", after.Elevation, before.Elevation)
		}
		if !(sy1 > sy0) {
			t.Fatalf("foreground point screen Y after dragging down = %v, want > %v", sy1, sy0)
		}
	})
}

// Shift-dragging pans the camera so a world point in front of the camera
// follows the cursor right and down on screen.
func TestMouseShiftDragPanFollowsCursor(t *testing.T) {
	base := nt3d.DefaultCamera()
	base.Projection = nt3d.Perspective
	point := base.Target

	m := readyWidgetForMouse(t, base)
	defer m.Close()

	sx0, sy0 := projectScreen(m.Camera(), point, 300, 200)
	m.Update(tea.MouseClickMsg{X: 10, Y: 4, Button: tea.MouseLeft, Mod: tea.ModShift})
	m.Update(tea.MouseMotionMsg{X: 15, Y: 7, Button: tea.MouseLeft, Mod: tea.ModShift})
	m.Update(tea.MouseReleaseMsg{X: 15, Y: 7, Button: tea.MouseLeft, Mod: tea.ModShift})

	sx1, sy1 := projectScreen(m.Camera(), point, 300, 200)
	if !(sx1 > sx0) {
		t.Fatalf("point screen X after shift-dragging right = %v, want > %v", sx1, sx0)
	}
	if !(sy1 > sy0) {
		t.Fatalf("point screen Y after shift-dragging down = %v, want > %v", sy1, sy0)
	}
}

// A custom KeyMap can unbind h/j/k/l and letter shortcuts while keeping arrow
// orbit and rebinding projection/glyph/auto-rotate to non-conflicting keys, and
// mutating the caller's slices after WithKeyMap or KeyMap() does not mutate the
// widget's bindings.
func TestCustomKeyMapUnbindsAndRebinds(t *testing.T) {
	km := DefaultKeyMap()
	km.OrbitLeft = []string{"left"}
	km.OrbitRight = []string{"right"}
	km.OrbitUp = []string{"up"}
	km.OrbitDown = []string{"down"}
	km.Fit = nil
	km.Projection = []string{"P"}
	km.Glyph = []string{"G"}
	km.AutoRotate = []string{"R"}

	m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Software), WithKeyMap(km))
	defer m.Close()

	// Mutating caller's slice or returned KeyMap slice does not affect m.
	km.OrbitLeft[0] = "x"
	gotKM := m.KeyMap()
	gotKM.OrbitRight[0] = "y"

	before := m.Camera()
	for _, unbound := range []rune{'h', 'j', 'k', 'l', 'c', 'o', 'g', 'r', 'x', 'y'} {
		m.Update(tea.KeyPressMsg{Code: unbound, Text: string(unbound)})
		if m.Camera() != before || m.ForceGlyph() {
			t.Fatalf("unbound key %q mutated widget state", unbound)
		}
	}

	// Arrow orbit remains bound.
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.Camera() != before.Orbit(-5, 0) {
		t.Fatalf("left arrow gave %+v, want %+v", m.Camera(), before.Orbit(-5, 0))
	}

	// Rebound uppercase shortcuts trigger projection, glyph, and auto-rotate.
	projBefore := m.Camera().Projection
	m.Update(tea.KeyPressMsg{Code: 'P', Text: "P"})
	if m.Camera().Projection == projBefore {
		t.Fatal("rebound P key did not toggle projection")
	}
	m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	if !m.ForceGlyph() {
		t.Fatal("rebound G key did not enable ForceGlyph")
	}
	m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	if !m.AutoRotate() {
		t.Fatal("rebound R key did not enable AutoRotate")
	}

	// SetKeyMap with zero KeyMap disables all keys at runtime.
	m.SetKeyMap(KeyMap{})
	afterClear := m.Camera()
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.Camera() != afterClear {
		t.Fatal("zero KeyMap did not disable right arrow")
	}
}

// Programmatic ToggleProjection, SetForceGlyph, and SetAutoRotate perform the
// built-in actions directly without synthesizing fake KeyPressMsg events.
func TestProgrammaticProjectionGlyphAndAutoRotateActions(t *testing.T) {
	m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Wireframe), WithDefaultKeyBindings(false))
	defer m.Close()
	drain(t, m, m.Init())

	if m.Camera().Projection != nt3d.Orthographic {
		t.Fatalf("initial projection = %v, want Orthographic", m.Camera().Projection)
	}
	if cmd := m.ToggleProjection(); cmd == nil || m.Camera().Projection != nt3d.Perspective {
		t.Fatalf("ToggleProjection() -> proj=%v cmd=%v, want Perspective and non-nil cmd", m.Camera().Projection, cmd)
	}
	if cmd := m.ToggleProjection(); cmd == nil || m.Camera().Projection != nt3d.Orthographic {
		t.Fatalf("second ToggleProjection() -> proj=%v, want Orthographic", m.Camera().Projection)
	}

	if m.ForceGlyph() {
		t.Fatal("initial ForceGlyph() = true, want false")
	}
	if cmd := m.SetForceGlyph(false); cmd != nil {
		t.Fatal("no-op SetForceGlyph(false) returned non-nil cmd")
	}
	if cmd := m.SetForceGlyph(true); cmd == nil || !m.ForceGlyph() {
		t.Fatalf("SetForceGlyph(true) -> ForceGlyph=%v cmd=%v, want true and non-nil cmd", m.ForceGlyph(), cmd)
	}
	if cmd := m.SetForceGlyph(false); cmd == nil || m.ForceGlyph() {
		t.Fatalf("SetForceGlyph(false) -> ForceGlyph=%v cmd=%v, want false and non-nil cmd", m.ForceGlyph(), cmd)
	}

	if m.AutoRotate() {
		t.Fatal("initial AutoRotate() = true, want false")
	}
	if cmd := m.SetAutoRotate(true); cmd == nil || !m.AutoRotate() {
		t.Fatalf("SetAutoRotate(true) -> AutoRotate=%v cmd=%v, want true and non-nil cmd", m.AutoRotate(), cmd)
	}
	if cmd := m.SetAutoRotate(false); cmd == nil || m.AutoRotate() {
		t.Fatalf("SetAutoRotate(false) -> AutoRotate=%v cmd=%v, want false and non-nil cmd", m.AutoRotate(), cmd)
	}
}
