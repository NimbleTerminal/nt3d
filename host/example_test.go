// Copyright (c) 2026 Neomantra Corp.

package nt3dhost_test

import (
	"fmt"
	"time"

	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// A phone has three pixels to a CSS pixel, some three million upright. Fit
// sizes the target to draw into: here at half the pixels each way, which
// the display scales up, and then within a budget of pixels.
func ExampleFit() {
	phone := nt3dhost.Viewport{Width: 440, Height: 742, PixelRatio: 3}
	full, _ := nt3dhost.Fit(phone)
	fmt.Println(full.Width, full.Height)

	phone.RenderScale = 0.5
	half, _ := nt3dhost.Fit(phone)
	fmt.Println(half.Width, half.Height)

	// A touch at a CSS position picks this pixel of the target.
	fmt.Println(half.TargetPixel(220, 371))

	phone.RenderScale, phone.PixelBudget = 0, 1_000_000
	budgeted, _ := nt3dhost.Fit(phone)
	fmt.Println(budgeted.Width, budgeted.Height)
	// Output:
	// 1320 2226
	// 660 1113
	// 330 556
	// 770 1298
}

// A Clock gives each frame the time to move by: nothing for the first
// frame, never more than its limit, and nothing for the time a page was
// hidden.
func ExampleClock() {
	var clock nt3dhost.Clock
	fmt.Println(clock.Step(0))
	fmt.Println(clock.Step(16 * time.Millisecond))
	fmt.Println(clock.Step(3 * time.Second)) // A long frame.

	clock.Pause() // The page was hidden.
	fmt.Println(clock.Step(10 * time.Minute))
	fmt.Println(clock.Step(10*time.Minute + 8*time.Millisecond))
	// Output:
	// 0s
	// 16ms
	// 100ms
	// 0s
	// 8ms
}

// A Meter is told how long each frame took to arrive and keeps figures
// over the last of them. Here one frame in a hundred took three slots of a
// 60 Hz display.
func ExampleMeter() {
	var meter nt3dhost.Meter
	for i := range 100 {
		if i == 50 {
			meter.Record(50 * time.Millisecond)
		} else {
			meter.Record(16667 * time.Microsecond)
		}
	}
	f := meter.Figures()
	fmt.Println("median", f.Median, "worst", f.Worst, "missed slots", f.MissedSlots)
	// Output:
	// median 16.667ms worst 50ms missed slots 2
}

// An app is a few functions handed to Run, which calls them in a page and
// in a native window alike: here Setup keeps the device to draw with, Frame
// would record its passes into the frame's encoder, and a pinch changes how
// far away the app's camera is.
func ExampleRun() {
	distance := 4.0
	err := nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			_ = h.Device() // Make what lasts here: a renderer's session, on this device.
			return nil
		},
		Frame: func(f *nt3dhost.Frame) error {
			_ = f.Step // Move by this much, and draw into f.Target through f.Encoder.
			return nil
		},
		Gesture: func(g nt3dhost.Gesture) {
			if g.Type == nt3dgesture.Pinch {
				distance /= g.Scale
			}
		},
		Key: func(k nt3dhost.Key) {
			if k.Down && k.Code == "KeyR" { // The key where a US keyboard has R.
				distance = 4
			}
		},
	}, nt3dhost.Options{Title: "an app"})
	if err != nil {
		fmt.Println(err) // Also written over the page, where a phone's user can read it.
	}
}

// ShowFailure puts a startup error where the user can read it — in the banner
// on iOS/iPadOS and in a page, and to the standard logger in a window — when a
// program cannot start before or instead of Run.
func ExampleShowFailure() {
	nt3dhost.ShowFailure("missing scene archive")
}

// ResourceDir points to the app bundle's resource folder on iOS/iPadOS and "."
// elsewhere, so filepath.Join locates bundled assets without platform branches.
func ExampleResourceDir() {
	_ = nt3dhost.ResourceDir()
}

// HostMeter keeps separate running medians of waiting for a drawable,
// finishing/submitting commands, and presenting.
func ExampleHostMeter() {
	var hm nt3dhost.HostMeter
	for range 60 {
		hm.Record(1500*time.Microsecond, 400*time.Microsecond, 200*time.Microsecond)
	}
	ht := hm.Figures()
	fmt.Println("acquire", ht.Acquire, "submit", ht.Submit, "present", ht.Present)
	// Output:
	// acquire 1.5ms submit 400µs present 200µs
}

// AvailableMemory reports bytes remaining before iOS's per-process dirty
// memory limit on a physical device, and 0 in the simulator, a desktop window,
// or a browser.
func ExampleAvailableMemory() {
	if avail := nt3dhost.AvailableMemory(); avail > 0 {
		_ = avail
	}
}

// FailBanner logs the full underlying error for diagnostics while showing a
// concise message on the user-facing banner, Deactivated/Activated track
// foreground focus resignation for privacy covers, and Frame.SkipPresent skips
// submitting an idle tick.
func ExampleHost_FailBanner() {
	var (
		host         *nt3dhost.Host
		privacyCover bool
		idle         bool
	)
	_ = nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			host = h
			return nil
		},
		Event: func(e nt3dhost.Event) {
			switch e.Type {
			case nt3dhost.Deactivated:
				privacyCover = true
				idle = false
			case nt3dhost.Activated:
				privacyCover = false
				idle = false
			}
		},
		Frame: func(f *nt3dhost.Frame) error {
			if idle && !privacyCover {
				f.SkipPresent()
				return nil
			}
			_ = host
			return nil
		},
	}, nt3dhost.Options{Title: "privacy-and-idle"})
}
