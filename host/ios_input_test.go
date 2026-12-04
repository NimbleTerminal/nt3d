// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"slices"
	"testing"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// UIKit identifies a touch by its UITouch address only while that touch is
// down. The iOS touch table assigns each active touch a stable integer ID
// from Down through Move to Up or Cancel, reuses freed slots without
// colliding with touches still held, and clears everything on reset.
func TestIOSTouchTableKeepsStableIDsUntilLiftOrCancel(t *testing.T) {
	var touches iosTouchTable

	p1, ok := touches.event(0x1000, iosTouchDirect, iosPhaseDown, true, 10, 20, 5*ms)
	if !ok || p1.ID == 0 || p1.Phase != nt3dgesture.Down || p1.Kind != nt3dgesture.Touch {
		t.Fatalf("first finger down: ok=%v pointer=%+v", ok, p1)
	}
	p2, ok := touches.event(0x2000, iosTouchDirect, iosPhaseDown, true, 110, 120, 6*ms)
	if !ok || p2.ID == 0 || p2.ID == p1.ID {
		t.Fatalf("second finger down: ok=%v p1=%d p2=%d", ok, p1.ID, p2.ID)
	}

	move1, ok := touches.event(0x1000, iosTouchDirect, iosPhaseMove, true, 15, 25, 10*ms)
	if !ok || move1.ID != p1.ID || move1.Phase != nt3dgesture.Move {
		t.Fatalf("first finger move: ok=%v got=%+v want ID %d", ok, move1, p1.ID)
	}

	up1, ok := touches.event(0x1000, iosTouchDirect, iosPhaseUp, true, 15, 25, 14*ms)
	if !ok || up1.ID != p1.ID || up1.Phase != nt3dgesture.Up {
		t.Fatalf("first finger lift: ok=%v got=%+v want ID %d", ok, up1, p1.ID)
	}
	// A stray Move after lift is ignored rather than inventing a tap.
	if _, ok := touches.event(0x1000, iosTouchDirect, iosPhaseMove, true, 16, 26, 15*ms); ok {
		t.Fatal("stray move for an untracked touch was accepted")
	}

	// Second finger stays intact while a new touch reuses the freed slot.
	p3, ok := touches.event(0x3000, iosTouchDirect, iosPhaseDown, true, 50, 60, 16*ms)
	if !ok || p3.ID == p2.ID {
		t.Fatalf("new touch collided with held finger: p3=%d p2=%d", p3.ID, p2.ID)
	}
	cancel2, ok := touches.event(0x2000, iosTouchDirect, iosPhaseCancel, true, 110, 120, 18*ms)
	if !ok || cancel2.ID != p2.ID || cancel2.Phase != nt3dgesture.Cancel {
		t.Fatalf("second finger cancel: ok=%v got=%+v want ID %d", ok, cancel2, p2.ID)
	}

	touches.reset()
	if _, ok := touches.event(0x3000, iosTouchDirect, iosPhaseUp, true, 50, 60, 20*ms); ok {
		t.Fatal("touch survived reset")
	}
}

// Apple Pencil maps to Pen, an indirect trackpad or mouse pointer maps to
// Mouse, and a secondary-button pointer click is ignored where it starts,
// matching the browser side.
func TestIOSTouchKindsMatchBrowserPointers(t *testing.T) {
	var touches iosTouchTable

	pen, ok := touches.event(0xA1, iosTouchPencil, iosPhaseDown, true, 30, 40, 10*ms)
	if !ok || pen.Kind != nt3dgesture.Pen {
		t.Fatalf("Apple Pencil: ok=%v kind=%v, want Pen", ok, pen.Kind)
	}
	_, _ = touches.event(0xA1, iosTouchPencil, iosPhaseUp, true, 30, 40, 20*ms)

	if _, ok := touches.event(0xB1, iosTouchIndirectPointer, iosPhaseDown, false, 80, 90, 30*ms); ok {
		t.Fatal("non-primary mouse button press started a gesture")
	}
	if _, ok := touches.event(0xB1, iosTouchIndirectPointer, iosPhaseUp, false, 80, 90, 40*ms); ok {
		t.Fatal("non-primary mouse button release was reported")
	}

	mouse, ok := touches.event(0xB2, iosTouchIndirectPointer, iosPhaseDown, true, 80, 90, 50*ms)
	if !ok || mouse.Kind != nt3dgesture.Mouse {
		t.Fatalf("primary indirect pointer: ok=%v kind=%v, want Mouse", ok, mouse.Kind)
	}
}

// Hardware keyboard presses on iPadOS report USB HID usage codes; iosKey
// names them as browsers do in KeyboardEvent.code.
func TestIOSKeyCodesMatchBrowserKeyCodes(t *testing.T) {
	cases := []struct {
		usage uint32
		mods  uint32
		down  bool
		want  Key
	}{
		{0x04, 0, true, Key{Code: "KeyA", Down: true}},
		{0x1D, iosModShift, true, Key{Code: "KeyZ", Down: true, Shift: true}},
		{0x1E, 0, true, Key{Code: "Digit1", Down: true}},
		{0x27, 0, false, Key{Code: "Digit0", Down: false}},
		{0x28, 0, true, Key{Code: "Enter", Down: true}},
		{0x29, 0, true, Key{Code: "Escape", Down: true}},
		{0x2C, iosModCommand | iosModAlt, true, Key{Code: "Space", Down: true, Alt: true, Meta: true}},
		{0x50, iosModControl, true, Key{Code: "ArrowLeft", Down: true, Control: true}},
		{0x3A, 0, true, Key{Code: "F1", Down: true}},
		{0x45, 0, true, Key{Code: "F12", Down: true}},
		{0x62, 0, true, Key{Code: "Numpad0", Down: true}},
		{0xE1, iosModShift, true, Key{Code: "ShiftLeft", Down: true, Shift: true}},
		{0xE3, iosModCommand, true, Key{Code: "MetaLeft", Down: true, Meta: true}},
	}
	for _, tc := range cases {
		if got := iosKey(tc.usage, tc.mods, tc.down); got != tc.want {
			t.Errorf("iosKey(%#x, %#x, %v) = %+v, want %+v", tc.usage, tc.mods, tc.down, got, tc.want)
		}
	}
}

// Launch arguments passed by UIKit and Xcode (-NSDoubleLocalizedStrings YES,
// -AppleLanguages (en)) are stripped so flag.Parse in an unchanged app sees
// only the app's own flags.
func TestIOSLaunchArgsFilterSystemDefaults(t *testing.T) {
	raw := []string{
		"/var/containers/Bundle/Application/App.app/App",
		"-NSDoubleLocalizedStrings", "YES",
		"-AppleLanguages", "(en-US)",
		"-bench",
		"-n", "500000",
		"-frames=300",
	}
	want := []string{
		"/var/containers/Bundle/Application/App.app/App",
		"-bench",
		"-n", "500000",
		"-frames=300",
	}
	if got := filterIOSLaunchArgs(raw); !slices.Equal(got, want) {
		t.Fatalf("filterIOSLaunchArgs = %q, want %q", got, want)
	}
}

// Touch tracking and gesture recognition on iOS allocate nothing per event.
func TestIOSTouchEventsProduceNoAllocations(t *testing.T) {
	var n int
	h := newHost(App{Gesture: func(Gesture) { n++ }}, Options{})
	var touches iosTouchTable
	now := time.Duration(0)
	_, _, _ = h.begin(now, Viewport{Width: 1376, Height: 1032, PixelRatio: 2}, Insets{Top: 24, Bottom: 20})
	if allocs := testing.AllocsPerRun(200, func() {
		now += 8 * ms
		if p, ok := touches.event(0x1111, iosTouchDirect, iosPhaseDown, true, 400, 300, now); ok {
			h.pointer(p)
		}
		if p, ok := touches.event(0x1111, iosTouchDirect, iosPhaseMove, true, 430, 310, now+2*ms); ok {
			h.pointer(p)
		}
		if p, ok := touches.event(0x1111, iosTouchDirect, iosPhaseUp, true, 430, 310, now+4*ms); ok {
			h.pointer(p)
		}
		_, _, _ = h.begin(now+8*ms, Viewport{Width: 1376, Height: 1032, PixelRatio: 2}, Insets{Top: 24, Bottom: 20})
	}); allocs != 0 {
		t.Fatalf("iOS touch + frame path allocated %v times", allocs)
	}
}

// System chrome occlusion on iPadOS — status bar overlap at the top edge,
// corner radius clearance, and active occlusion rects such as top window
// controls or the bottom-right resize grabber — widens Top and Bottom without
// inflating unobstructed Left and Right edges or counting a status bar above a
// floating window.
func TestIOSOcclusionInsetsClearStatusBarAndWindowGrabber(t *testing.T) {
	got := mergeIOSOcclusionInsets(
		1376, 1032,
		Insets{Top: 10, Right: 0, Bottom: 20, Left: 0},
		24,
		18, 18,
		[][4]float64{
			{12, 6, 68, 20},      // top-left window controls (maxY = 26)
			{1348, 1004, 28, 28}, // bottom-right resize grabber (minY = 1004 -> 28 from bottom)
		},
	)
	want := Insets{Top: 26, Right: 0, Bottom: 28, Left: 0}
	if got != want {
		t.Fatalf("landscape iPad occlusion insets = %+v, want %+v", got, want)
	}

	floating := mergeIOSOcclusionInsets(
		800, 600,
		Insets{Top: 0, Right: 0, Bottom: 0, Left: 0},
		-96,
		26, 26,
		nil,
	)
	if floating != (Insets{Top: 26, Bottom: 26}) {
		t.Fatalf("floating window insets = %+v, want Top=26 Bottom=26", floating)
	}
}
