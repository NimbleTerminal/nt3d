// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios

package nt3dhost

import (
	"testing"

	"github.com/gogpu/gpucontext"
)

// A window names its keys as a page does, by the codes browsers give
// physical keys, so one switch in an app serves both.
func TestWindowKeysAreNamedAsAPageNamesThem(t *testing.T) {
	for key, want := range map[gpucontext.Key]string{
		gpucontext.KeyA: "KeyA", gpucontext.KeyR: "KeyR", gpucontext.KeyZ: "KeyZ",
		gpucontext.Key0: "Digit0", gpucontext.Key9: "Digit9",
		gpucontext.KeyF1: "F1", gpucontext.KeyF12: "F12", gpucontext.KeyF24: "F24",
		gpucontext.KeyEscape: "Escape", gpucontext.KeyEnter: "Enter", gpucontext.KeySpace: "Space", gpucontext.KeyTab: "Tab", gpucontext.KeyBackspace: "Backspace",
		gpucontext.KeyLeft: "ArrowLeft", gpucontext.KeyRight: "ArrowRight", gpucontext.KeyUp: "ArrowUp", gpucontext.KeyDown: "ArrowDown",
		gpucontext.KeyPageUp: "PageUp", gpucontext.KeyHome: "Home", gpucontext.KeyDelete: "Delete",
		gpucontext.KeyLeftShift: "ShiftLeft", gpucontext.KeyRightControl: "ControlRight", gpucontext.KeyLeftAlt: "AltLeft", gpucontext.KeyRightSuper: "MetaRight",
		gpucontext.KeyMinus: "Minus", gpucontext.KeyLeftBracket: "BracketLeft", gpucontext.KeyApostrophe: "Quote", gpucontext.KeyGrave: "Backquote", gpucontext.KeySlash: "Slash",
		gpucontext.KeyNumpad5: "Numpad5", gpucontext.KeyNumpadEnter: "NumpadEnter", gpucontext.KeyNumpadAdd: "NumpadAdd",
		gpucontext.KeyCapsLock: "CapsLock",
		gpucontext.KeyUnknown:  "",
	} {
		if got := keyCode(key); got != want {
			t.Errorf("key %d is %q, want %q", key, got, want)
		}
	}
	// No two keys share a name.
	seen := map[string]gpucontext.Key{}
	for key := gpucontext.Key(1); key < 300; key++ {
		code := keyCode(key)
		if code == "" {
			continue
		}
		if other, ok := seen[code]; ok {
			t.Errorf("keys %d and %d are both %q", other, key, code)
		}
		seen[code] = key
	}
	if len(seen) < 120 {
		t.Errorf("only %d keys have names", len(seen))
	}
}

// The modifiers held with a key come with it.
func TestWindowKeyCarriesItsModifiers(t *testing.T) {
	k := windowKey(gpucontext.KeyR, gpucontext.ModShift|gpucontext.ModSuper, true)
	if k != (Key{Code: "KeyR", Down: true, Shift: true, Meta: true}) {
		t.Fatalf("got %+v", k)
	}
}
