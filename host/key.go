// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

// Key is a key pressed or released on a keyboard, where there is one: a
// desk, or a tablet with a keyboard attached.
//
// Code names the physical key as browsers do in KeyboardEvent.code, whatever
// the keyboard's layout or the modifiers held: "KeyA", "Digit1", "Space",
// "Enter", "Escape", "ArrowLeft", "F5", "ShiftLeft", "Slash", "Numpad0".
// The key in the place of a US keyboard's W is "KeyW" on every layout.
// What a key types is not reported; a page has its own text fields for that.
type Key struct {
	Code string
	// Down is true when the key is pressed, false when released.
	Down bool
	// Repeat is true when the press comes from the key being held. Only a
	// page says so; a window does not tell such a press from a first one.
	Repeat bool
	// The modifiers held when the key changed. Meta is Command or the
	// Windows key.
	Shift, Control, Alt, Meta bool
}

// key hands a key to the app.
func (h *Host) key(k Key) {
	if k.Code != "" && h.app.Key != nil {
		h.app.Key(k)
	}
}
