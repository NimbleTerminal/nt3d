// Copyright (c) 2026 Neomantra Corp.

package nt3dwidget

import (
	"image/color"
	"testing"

	tea "charm.land/bubbletea/v2"
	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// FuzzUpdate drives a terminal widget Model through arbitrary sequences of
// keyboard shortcuts, custom KeyMaps, mouse clicks/drags/wheels, window resizes,
// programmatic camera/display actions, and View renders.
func FuzzUpdate(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 10, 5, 2, 15, 8, 3, 15, 8, 0, 'h', 0, 'o', 4, 40, 12})
	f.Add([]byte{5, 0, 'g', 6, 7, 1, 0, 0, 3, 0, 0, 8, 12, 4, 0, 0})

	keys := [...]rune{'h', 'j', 'k', 'l', '+', '-', '=', '_', 'c', 'r', 'o', 'g', 'x', tea.KeyLeft, tea.KeyRight, tea.KeyUp, tea.KeyDown}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			return
		}
		sc := nt3d.NewScene()
		box, err := nt3d.BuildCuboid(nt3d.Cuboid{
			Size:  nt3dmath.Vec3{X: 1, Y: 1, Z: 1},
			Color: color.RGBA{R: 220, G: 120, B: 50, A: 255},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = sc.SetGeometry("box", box)

		m := New(sc, 20, 8, WithRenderMode(Wireframe))
		defer m.Close()
		_ = m.View()

		for i := 0; i < len(data); {
			op := data[i]
			i++
			next := func() int {
				if i >= len(data) {
					return 0
				}
				v := int(int8(data[i]))
				i++
				return v
			}
			switch op % 10 {
			case 0:
				k := keys[uint8(next())%uint8(len(keys))]
				txt := ""
				if k < 128 {
					txt = string(k)
				}
				m.Update(tea.KeyPressMsg{Code: k, Text: txt})
			case 1:
				var mod tea.KeyMod
				if next()&1 == 1 {
					mod = tea.ModShift
				}
				m.Update(tea.MouseClickMsg{X: next(), Y: next(), Button: tea.MouseLeft, Mod: mod})
			case 2:
				var mod tea.KeyMod
				if next()&1 == 1 {
					mod = tea.ModShift
				}
				m.Update(tea.MouseMotionMsg{X: next(), Y: next(), Button: tea.MouseLeft, Mod: mod})
			case 3:
				m.Update(tea.MouseReleaseMsg{X: next(), Y: next(), Button: tea.MouseLeft})
			case 4:
				btn := tea.MouseWheelUp
				if next()&1 == 1 {
					btn = tea.MouseWheelDown
				}
				m.Update(tea.MouseWheelMsg{X: next(), Y: next(), Button: btn})
			case 5:
				w := next() % 48
				h := next() % 24
				m.SetSize(w, h)
			case 6:
				m.ToggleProjection()
			case 7:
				m.SetForceGlyph(next()&1 == 1)
			case 8:
				m.Fit()
			case 9:
				if next()&1 == 0 {
					m.SetKeyMap(KeyMap{})
				} else {
					m.SetKeyMap(DefaultKeyMap())
				}
			}
		}
		_ = m.View()
		if err := m.Camera().Validate(); err != nil {
			t.Fatalf("widget camera became invalid after fuzz interactions: %v", err)
		}
	})
}
