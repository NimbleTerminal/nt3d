// Copyright (c) 2026 Neomantra Corp.

package nt3dbrowsertest

import (
	"testing"
	"time"
)

// A page's reports arrive in the order it posts them, and the test ends when it
// has seen what it wants. The page here needs no WebGPU.
func TestReportsReachTheTest(t *testing.T) {
	page := New(t)
	page.NoGPU = true
	page.Write("index.html", []byte(`<script type="module">
for (const frames of [1, 2, 3]) await fetch('/report', { method: 'POST', body: JSON.stringify({ frames }) });
</script>`))
	want := 1
	for rep := range Reports[struct{ Frames int }](page, "/", "three frames", time.Minute) {
		if rep.Frames != want {
			t.Fatalf("report %d says %d frames", want, rep.Frames)
		}
		if want++; want > 3 {
			return
		}
	}
	t.Fatal("the reports ended by themselves")
}

// Pre-first-frame WebGPU startup losses and software-fallback device drops are
// treated as an unavailable browser GPU so GPU-less CI runners skip cleanly,
// while unexpected device loss or shader errors on a hardware GPU after frame 1
// still fail the test.
func TestDeviceUnavailable(t *testing.T) {
	ciStartupLoss := []string{
		"device lost (unknown): A valid external Instance reference no longer exists.",
		"console: nt3dhost: the GPU device was lost: A valid external Instance reference no longer exists.",
		"the app exited",
		"rejection: Instance dropped error in getCompilationInfo",
	}
	if !deviceUnavailable(ciStartupLoss, 0, false) {
		t.Fatal("expected pre-first-frame Dawn instance loss to be treated as WebGPU unavailable")
	}
	if !deviceUnavailable([]string{"the browser refused a WebGPU adapter"}, 0, false) {
		t.Fatal("expected refused WebGPU adapter to be treated as WebGPU unavailable")
	}
	if deviceUnavailable([]string{"device lost (unknown): GPU hang"}, 12, false) {
		t.Fatal("hardware GPU device loss after drawing frames must not be skipped")
	}
	if !deviceUnavailable([]string{"device lost (unknown): SwiftShader OOM"}, 12, true) {
		t.Fatal("software fallback device loss should be treated as WebGPU unavailable")
	}
	if deviceUnavailable([]string{`error in shader "scene" at 12:4: type mismatch`}, 0, true) {
		t.Fatal("WGSL shader compilation errors must never be skipped")
	}
}

// A TinyGo release of the minimum or newer is accepted; an older release, a
// development build, or anything that is not three numbers is not.
func TestTinyGoReleaseAtLeast(t *testing.T) {
	for version, want := range map[string]bool{
		"0.45.0":             true,
		"0.45.1":             true,
		"0.100.0":            true,
		"1.0.0":              true,
		"0.44.1":             false,
		"0.9.0":              false,
		"0.46.0-dev-7a1b2c3": false,
		"0.46.0-dev":         false,
		"0.45":               false,
		"":                   false,
	} {
		if got := tinygoReleaseAtLeast(version, tinygoMin); got != want {
			t.Errorf("tinygoReleaseAtLeast(%q, %q) = %v, want %v", version, tinygoMin, got, want)
		}
	}
}
