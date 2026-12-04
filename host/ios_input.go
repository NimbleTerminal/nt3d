// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"strconv"
	"strings"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// Touch kinds and phases handed across the C boundary from UIKit.
const (
	iosTouchDirect          = 0 // UITouch.TouchType.direct (finger)
	iosTouchPencil          = 1 // UITouch.TouchType.pencil (Apple Pencil)
	iosTouchIndirectPointer = 2 // UITouch.TouchType.indirectPointer / indirect (trackpad, mouse)
)

const (
	iosPhaseDown   = 0
	iosPhaseMove   = 1
	iosPhaseUp     = 2
	iosPhaseCancel = 3
)

// Modifier bits handed across the C boundary from UIKeyModifierFlags.
const (
	iosModShift   = 1 << 0
	iosModControl = 1 << 1
	iosModAlt     = 1 << 2
	iosModCommand = 1 << 3
)

const maxIOSTouches = 16

type iosTouchSlot struct {
	active bool
	raw    uint64
	id     int
	kind   nt3dgesture.Kind
}

// iosTouchTable gives each active UITouch a stable integer ID from Down
// until Up or Cancel, without heap allocation.
type iosTouchTable struct {
	slots  [maxIOSTouches]iosTouchSlot
	nextID int
}

func iosTouchKind(rawKind int32) nt3dgesture.Kind {
	switch rawKind {
	case iosTouchPencil:
		return nt3dgesture.Pen
	case iosTouchIndirectPointer:
		return nt3dgesture.Mouse
	default:
		return nt3dgesture.Touch
	}
}

func (t *iosTouchTable) event(raw uint64, rawKind, rawPhase int32, primary bool, x, y float64, at time.Duration) (nt3dgesture.Pointer, bool) {
	if raw == 0 {
		return nt3dgesture.Pointer{}, false
	}
	kind := iosTouchKind(rawKind)

	switch rawPhase {
	case iosPhaseDown:
		if kind == nt3dgesture.Mouse && !primary {
			return nt3dgesture.Pointer{}, false
		}
		idx := -1
		for i := range t.slots {
			if t.slots[i].active && t.slots[i].raw == raw {
				idx = i
				break
			}
			if !t.slots[i].active && idx < 0 {
				idx = i
			}
		}
		if idx < 0 {
			return nt3dgesture.Pointer{}, false
		}
		t.nextID++
		if t.nextID <= 0 {
			t.nextID = 1
		}
		id := t.nextID
		t.slots[idx] = iosTouchSlot{active: true, raw: raw, id: id, kind: kind}
		return nt3dgesture.Pointer{ID: id, Kind: kind, Phase: nt3dgesture.Down, X: x, Y: y, Time: at}, true

	case iosPhaseMove:
		slot := t.find(raw)
		if slot == nil {
			return nt3dgesture.Pointer{}, false
		}
		return nt3dgesture.Pointer{ID: slot.id, Kind: slot.kind, Phase: nt3dgesture.Move, X: x, Y: y, Time: at}, true

	case iosPhaseUp, iosPhaseCancel:
		slot := t.find(raw)
		if slot == nil {
			return nt3dgesture.Pointer{}, false
		}
		phase := nt3dgesture.Up
		if rawPhase == iosPhaseCancel {
			phase = nt3dgesture.Cancel
		}
		p := nt3dgesture.Pointer{ID: slot.id, Kind: slot.kind, Phase: phase, X: x, Y: y, Time: at}
		*slot = iosTouchSlot{}
		return p, true
	}
	return nt3dgesture.Pointer{}, false
}

func (t *iosTouchTable) find(raw uint64) *iosTouchSlot {
	for i := range t.slots {
		if t.slots[i].active && t.slots[i].raw == raw {
			return &t.slots[i]
		}
	}
	return nil
}

func (t *iosTouchTable) reset() {
	clear(t.slots[:])
}

// hidKeyCodes maps USB HID Keyboard/Keypad page usage codes (UIKeyboardHIDUsage
// on iOS/iPadOS) outside the contiguous letter, digit, function, and numpad
// runs to browser KeyboardEvent.code names.
var hidKeyCodes = map[uint32]string{
	0x28: "Enter", 0x29: "Escape", 0x2A: "Backspace", 0x2B: "Tab", 0x2C: "Space",
	0x2D: "Minus", 0x2E: "Equal", 0x2F: "BracketLeft", 0x30: "BracketRight", 0x31: "Backslash",
	0x33: "Semicolon", 0x34: "Quote", 0x35: "Backquote", 0x36: "Comma", 0x37: "Period", 0x38: "Slash",
	0x39: "CapsLock",
	0x46: "PrintScreen", 0x47: "ScrollLock", 0x48: "Pause", 0x49: "Insert", 0x4A: "Home", 0x4B: "PageUp",
	0x4C: "Delete", 0x4D: "End", 0x4E: "PageDown",
	0x4F: "ArrowRight", 0x50: "ArrowLeft", 0x51: "ArrowDown", 0x52: "ArrowUp",
	0x53: "NumLock", 0x54: "NumpadDivide", 0x55: "NumpadMultiply", 0x56: "NumpadSubtract",
	0x57: "NumpadAdd", 0x58: "NumpadEnter", 0x62: "Numpad0", 0x63: "NumpadDecimal",
	0x64: "IntlBackslash", 0x65: "ContextMenu", 0x67: "NumpadEqual",
	0x85: "NumpadComma", 0x89: "IntlYen",
	0xE0: "ControlLeft", 0xE1: "ShiftLeft", 0xE2: "AltLeft", 0xE3: "MetaLeft",
	0xE4: "ControlRight", 0xE5: "ShiftRight", 0xE6: "AltRight", 0xE7: "MetaRight",
}

// hidKeyCode names a USB HID keyboard usage as browsers name it in
// KeyboardEvent.code; empty for one with no browser name.
func hidKeyCode(usage uint32) string {
	switch {
	case usage >= 0x04 && usage <= 0x1D:
		return "Key" + string(rune('A'+usage-0x04))
	case usage >= 0x1E && usage <= 0x26:
		return "Digit" + string(rune('1'+usage-0x1E))
	case usage == 0x27:
		return "Digit0"
	case usage >= 0x3A && usage <= 0x45:
		return "F" + strconv.Itoa(int(usage-0x3A)+1)
	case usage >= 0x68 && usage <= 0x73:
		return "F" + strconv.Itoa(int(usage-0x68)+13)
	case usage >= 0x59 && usage <= 0x61:
		return "Numpad" + string(rune('1'+usage-0x59))
	}
	return hidKeyCodes[usage]
}

// iosKey converts a UIKey HID usage code and modifier mask into a Key.
func iosKey(usage, mods uint32, down bool) Key {
	return Key{
		Code:    hidKeyCode(usage),
		Down:    down,
		Shift:   mods&iosModShift != 0,
		Control: mods&iosModControl != 0,
		Alt:     mods&iosModAlt != 0,
		Meta:    mods&iosModCommand != 0,
	}
}

// isAppleLaunchDefault reports whether arg is a UIKit/Foundation user-defaults
// launch switch (e.g. -NSDoubleLocalizedStrings YES, -AppleLanguages (en))
// injected by Xcode or iOS rather than an application flag.
func isAppleLaunchDefault(arg string) bool {
	for _, prefix := range []string{"-NS", "-Apple", "-UI", "-CA", "-com.apple."} {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

// filterIOSLaunchArgs strips UIKit/Xcode user-defaults pairs from raw argv
// while preserving argv[0] and the application's own flags.
func filterIOSLaunchArgs(raw []string) []string {
	if len(raw) == 0 {
		return []string{"nt3d"}
	}
	out := make([]string, 0, len(raw))
	out = append(out, raw[0])
	for i := 1; i < len(raw); i++ {
		if raw[i] == "--" {
			out = append(out, raw[i+1:]...)
			break
		}
		if isAppleLaunchDefault(raw[i]) {
			if !strings.Contains(raw[i], "=") && i+1 < len(raw) && !strings.HasPrefix(raw[i+1], "-") {
				i++
			}
			continue
		}
		out = append(out, raw[i])
	}
	return out
}

// mergeIOSOcclusionInsets widens UIKit's base safe-area insets to clear actual
// system chrome over a view of size viewW × viewH: the status bar when its
// bottom edge in view coordinates overlaps the top quarter of the view, the
// view's top/bottom effective corner radii, and any active occlusion rectangles
// (such as iPadOS window controls or the bottom-right resize grabber) absorbed
// into Top or Bottom so unobstructed Left and Right edges stay zero.
func mergeIOSOcclusionInsets(
	viewW, viewH float64,
	base Insets,
	statusBarMaxY float64,
	topCornerRadius, bottomCornerRadius float64,
	occlusions [][4]float64, // [x, y, width, height] in view coordinates
) Insets {
	out := base
	if viewW <= 0 || viewH <= 0 {
		return out
	}
	if statusBarMaxY > out.Top && statusBarMaxY <= viewH*0.25 {
		out.Top = statusBarMaxY
	}
	if topCornerRadius > out.Top {
		out.Top = topCornerRadius
	}
	if bottomCornerRadius > out.Bottom {
		out.Bottom = bottomCornerRadius
	}
	midY := viewH * 0.5
	for _, r := range occlusions {
		x0 := max(0.0, r[0])
		y0 := max(0.0, r[1])
		x1 := min(viewW, r[0]+r[2])
		y1 := min(viewH, r[1]+r[3])
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		if (y0+y1)*0.5 < midY {
			if y1 > out.Top {
				out.Top = y1
			}
		} else {
			if b := viewH - y0; b > out.Bottom {
				out.Bottom = b
			}
		}
	}
	return out
}
