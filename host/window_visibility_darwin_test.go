// Copyright (c) 2026 Neomantra Corp.

//go:build darwin && !ios

package nt3dhost

import "testing"

// On macOS, AppKit selectors load without cgo and classify minimized,
// hidden-application, ordered-out, and completely occluded windows as hidden
// while allowing a newly shown window to draw its first Metal frame before
// WindowServer reports occlusionState.
func TestDarwinOcclusionClassifierAndSelectors(t *testing.T) {
	var vis windowVisibility
	if err := vis.init(); err != nil {
		t.Fatalf("darwin windowVisibility.init() failed: %v", err)
	}
	if vis.clsNSApp == 0 || vis.selSharedApp == 0 || vis.selOcclusionState == 0 || vis.selIsMiniaturized == 0 {
		t.Fatalf("darwin selectors were not resolved: %+v", vis)
	}

	const visibleBit = nsWindowOcclusionStateVisible
	cases := []struct {
		name            string
		appHidden       bool
		winMiniaturized bool
		winVisible      bool
		occlusion       uintptr
		sized           bool
		wantHidden      bool
	}{
		{
			name:       "shown and visible on screen",
			winVisible: true,
			occlusion:  visibleBit,
			sized:      true,
			wantHidden: false,
		},
		{
			name:       "startup before first frame presented",
			winVisible: true,
			occlusion:  0,
			sized:      false,
			wantHidden: false,
		},
		{
			name:            "minimized to Dock before or after sizing",
			winMiniaturized: true,
			winVisible:      false,
			occlusion:       0,
			sized:           false,
			wantHidden:      true,
		},
		{
			name:       "application hidden with Cmd+H",
			appHidden:  true,
			winVisible: true,
			occlusion:  visibleBit,
			sized:      true,
			wantHidden: true,
		},
		{
			name:       "window ordered out",
			winVisible: false,
			occlusion:  visibleBit,
			sized:      true,
			wantHidden: true,
		},
		{
			name:       "completely covered by another window or on inactive Space",
			winVisible: true,
			occlusion:  0,
			sized:      true,
			wantHidden: true,
		},
	}
	for _, tc := range cases {
		got := darwinWindowStateHidden(tc.appHidden, tc.winMiniaturized, tc.winVisible, tc.occlusion, tc.sized)
		if got != tc.wantHidden {
			t.Errorf("%s: darwinWindowStateHidden = %v, want %v", tc.name, got, tc.wantHidden)
		}
	}
}
