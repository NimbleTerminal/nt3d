// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// tinygoMin is the oldest TinyGo nt3d builds with: Taskfile.yml's TINYGO_MIN.
const tinygoMin = "0.45.0"

// requireTinyGoRelease fails the test unless tinygo is a TinyGo release of
// tinygoMin or newer, as Taskfile.yml's TINYGO_CHECK does for the tasks: an
// older one, or a development build, is not what nt3d is tested with.
func requireTinyGoRelease(t *testing.T, tinygo string) {
	t.Helper()
	out, err := exec.Command(tinygo, "version").Output()
	if err != nil {
		t.Fatalf("tinygo version: %v", err)
	}
	// "tinygo version 0.45.0 darwin/arm64 (using go version …)"
	fields := strings.Fields(string(out))
	if len(fields) < 3 || !tinygoReleaseAtLeast(fields[2], tinygoMin) {
		t.Fatalf("nt3d needs a TinyGo release of %s or newer; tinygo version says: %s", tinygoMin, strings.TrimSpace(string(out)))
	}
}

// tinygoReleaseAtLeast says whether version is a release, three numbers and
// nothing else, no older than min.
func tinygoReleaseAtLeast(version, min string) bool {
	parse := func(s string) ([3]int, bool) {
		var v [3]int
		parts := strings.Split(s, ".")
		if len(parts) != 3 {
			return v, false
		}
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || strings.HasPrefix(p, "+") {
				return v, false
			}
			v[i] = n
		}
		return v, true
	}
	v, ok := parse(version)
	m, okMin := parse(min)
	if !ok || !okMin {
		return false
	}
	for i := range v {
		if v[i] != m[i] {
			return v[i] > m[i]
		}
	}
	return true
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
