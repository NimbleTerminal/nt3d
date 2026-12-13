// Copyright (c) 2026 Neomantra Corp.

package nt3dwidget

import "slices"

// KeyMap binds key strings (matching Bubble Tea's KeyPressMsg.String(), such as
// "left", "h", "+", "ctrl+r") to the widget's built-in camera and display
// actions. Leave any slice empty or nil to unbind that action; a zero KeyMap
// disables all built-in keyboard shortcuts while keeping mouse orbit, pan,
// zoom, and picking active.
type KeyMap struct {
	OrbitLeft  []string
	OrbitRight []string
	OrbitUp    []string
	OrbitDown  []string
	ZoomIn     []string
	ZoomOut    []string
	Fit        []string
	AutoRotate []string
	Projection []string
	Glyph      []string
}

// DefaultKeyMap returns the widget's standard keyboard shortcuts.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		OrbitLeft:  []string{"left", "h"},
		OrbitRight: []string{"right", "l"},
		OrbitUp:    []string{"up", "k"},
		OrbitDown:  []string{"down", "j"},
		ZoomIn:     []string{"+", "="},
		ZoomOut:    []string{"-", "_"},
		Fit:        []string{"c"},
		AutoRotate: []string{"r"},
		Projection: []string{"o"},
		Glyph:      []string{"g"},
	}
}

func cloneKeyMap(km KeyMap) KeyMap {
	return KeyMap{
		OrbitLeft:  slices.Clone(km.OrbitLeft),
		OrbitRight: slices.Clone(km.OrbitRight),
		OrbitUp:    slices.Clone(km.OrbitUp),
		OrbitDown:  slices.Clone(km.OrbitDown),
		ZoomIn:     slices.Clone(km.ZoomIn),
		ZoomOut:    slices.Clone(km.ZoomOut),
		Fit:        slices.Clone(km.Fit),
		AutoRotate: slices.Clone(km.AutoRotate),
		Projection: slices.Clone(km.Projection),
		Glyph:      slices.Clone(km.Glyph),
	}
}

func keyMatches(bindings []string, key string) bool {
	return slices.Contains(bindings, key)
}

// WithKeyMap configures the widget's keyboard bindings (replacing
// DefaultKeyMap) and enables keyboard shortcut handling.
func WithKeyMap(km KeyMap) Option {
	return func(m *Model) {
		m.keys = cloneKeyMap(km)
		m.disableDefaultKeyBindings = false
	}
}

// SetKeyMap replaces the widget's keyboard bindings at runtime and enables
// keyboard shortcut handling. Pass KeyMap{} to unbind all built-in shortcuts.
func (m *Model) SetKeyMap(km KeyMap) {
	m.keys = cloneKeyMap(km)
	m.disableDefaultKeyBindings = false
}

// KeyMap returns a detached copy of the widget's active keyboard bindings (or a
// zero KeyMap when WithDefaultKeyBindings(false) has disabled keyboard handling).
func (m *Model) KeyMap() KeyMap {
	if m.disableDefaultKeyBindings {
		return KeyMap{}
	}
	return cloneKeyMap(m.keys)
}
