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

func readyWidgetForMouse(t *testing.T, cam nt3d.Camera) *Model {
	t.Helper()
	m := New(nt3d.NewScene(), 30, 10, WithRenderMode(Software), WithCamera(cam))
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
