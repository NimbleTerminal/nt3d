// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"strconv"

	"github.com/gogpu/gpucontext"
)

// keyCodes names the window library's keys, other than the runs of
// letters, digits and function keys, as browsers do.
var keyCodes = map[gpucontext.Key]string{
	gpucontext.KeyEscape: "Escape", gpucontext.KeyTab: "Tab", gpucontext.KeyBackspace: "Backspace", gpucontext.KeyEnter: "Enter", gpucontext.KeySpace: "Space",
	gpucontext.KeyInsert: "Insert", gpucontext.KeyDelete: "Delete", gpucontext.KeyHome: "Home", gpucontext.KeyEnd: "End", gpucontext.KeyPageUp: "PageUp", gpucontext.KeyPageDown: "PageDown",
	gpucontext.KeyLeft: "ArrowLeft", gpucontext.KeyRight: "ArrowRight", gpucontext.KeyUp: "ArrowUp", gpucontext.KeyDown: "ArrowDown",
	gpucontext.KeyLeftShift: "ShiftLeft", gpucontext.KeyRightShift: "ShiftRight", gpucontext.KeyLeftControl: "ControlLeft", gpucontext.KeyRightControl: "ControlRight",
	gpucontext.KeyLeftAlt: "AltLeft", gpucontext.KeyRightAlt: "AltRight", gpucontext.KeyLeftSuper: "MetaLeft", gpucontext.KeyRightSuper: "MetaRight",
	gpucontext.KeyMinus: "Minus", gpucontext.KeyEqual: "Equal", gpucontext.KeyLeftBracket: "BracketLeft", gpucontext.KeyRightBracket: "BracketRight", gpucontext.KeyBackslash: "Backslash",
	gpucontext.KeySemicolon: "Semicolon", gpucontext.KeyApostrophe: "Quote", gpucontext.KeyGrave: "Backquote", gpucontext.KeyComma: "Comma", gpucontext.KeyPeriod: "Period", gpucontext.KeySlash: "Slash",
	gpucontext.KeyIntlBackslash: "IntlBackslash", gpucontext.KeyIntlYen: "IntlYen",
	gpucontext.KeyNumpadDecimal: "NumpadDecimal", gpucontext.KeyNumpadDivide: "NumpadDivide", gpucontext.KeyNumpadMultiply: "NumpadMultiply", gpucontext.KeyNumpadSubtract: "NumpadSubtract",
	gpucontext.KeyNumpadAdd: "NumpadAdd", gpucontext.KeyNumpadEnter: "NumpadEnter", gpucontext.KeyNumpadEqual: "NumpadEqual", gpucontext.KeyNumpadComma: "NumpadComma",
	gpucontext.KeyCapsLock: "CapsLock", gpucontext.KeyScrollLock: "ScrollLock", gpucontext.KeyNumLock: "NumLock", gpucontext.KeyPrintScreen: "PrintScreen", gpucontext.KeyPause: "Pause",
	gpucontext.KeyMediaPlayPause: "MediaPlayPause", gpucontext.KeyMediaStop: "MediaStop", gpucontext.KeyMediaTrackNext: "MediaTrackNext", gpucontext.KeyMediaTrackPrevious: "MediaTrackPrevious",
	gpucontext.KeyAudioVolumeUp: "AudioVolumeUp", gpucontext.KeyAudioVolumeDown: "AudioVolumeDown", gpucontext.KeyAudioVolumeMute: "AudioVolumeMute",
	gpucontext.KeyBrowserBack: "BrowserBack", gpucontext.KeyBrowserForward: "BrowserForward", gpucontext.KeyBrowserRefresh: "BrowserRefresh", gpucontext.KeyBrowserHome: "BrowserHome", gpucontext.KeyBrowserSearch: "BrowserSearch",
	gpucontext.KeyContextMenu: "ContextMenu",
}

// keyCode names a key of the window library's as browsers name it in
// KeyboardEvent.code; empty for one with no such name.
func keyCode(k gpucontext.Key) string {
	switch {
	case k >= gpucontext.KeyA && k <= gpucontext.KeyZ:
		return "Key" + string(rune('A'+k-gpucontext.KeyA))
	case k >= gpucontext.Key0 && k <= gpucontext.Key9:
		return "Digit" + string(rune('0'+k-gpucontext.Key0))
	case k >= gpucontext.KeyF1 && k <= gpucontext.KeyF24:
		return "F" + strconv.Itoa(int(k-gpucontext.KeyF1)+1)
	case k >= gpucontext.KeyNumpad0 && k <= gpucontext.KeyNumpad9:
		return "Numpad" + string(rune('0'+k-gpucontext.KeyNumpad0))
	}
	return keyCodes[k]
}

// windowKey is the Key for one of the window library's key events.
func windowKey(k gpucontext.Key, mods gpucontext.Modifiers, down bool) Key {
	return Key{
		Code: keyCode(k), Down: down,
		Shift: mods&gpucontext.ModShift != 0, Control: mods&gpucontext.ModControl != 0, Alt: mods&gpucontext.ModAlt != 0, Meta: mods&gpucontext.ModSuper != 0,
	}
}
