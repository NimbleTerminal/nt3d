// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"os/exec"
	"strings"
	"testing"
)

func deps(t *testing.T, env []string, pkg string) []string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", pkg)
	cmd.Env = append(cmd.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	return strings.Fields(string(out))
}

// The host does not import the engine, in a window, on iOS, or in a page:
// it hands an app a device, and the app makes its own session on it. So the
// host can be released apart from the engine, and can hold anything that
// draws with WebGPU.
func TestHostDoesNotImportTheEngine(t *testing.T) {
	for _, env := range [][]string{nil, {"GOOS=js", "GOARCH=wasm"}, {"GOOS=ios", "GOARCH=arm64"}} {
		for _, dep := range deps(t, env, "./...") {
			if dep == "nimbleterminal.dev/nt3d" || (strings.HasPrefix(dep, "nimbleterminal.dev/nt3d/") && !strings.HasPrefix(dep, "nimbleterminal.dev/nt3d/host")) {
				t.Errorf("%v: the host imports %s", env, dep)
			}
		}
	}
}

// The gesture recognizer imports only the standard library, so anything
// that delivers pointer events can drive it; and the page's and iOS builds
// of the host do not link the desktop window library.
func TestGesturesAreStandardLibraryOnlyAndThePageLinksNoWindowLibrary(t *testing.T) {
	for _, dep := range deps(t, nil, "./gesture") {
		if strings.Contains(dep, ".") && !strings.HasPrefix(dep, "nimbleterminal.dev/nt3d/host/gesture") {
			t.Errorf("the gesture recognizer imports %s", dep)
		}
	}
	for _, env := range [][]string{{"GOOS=js", "GOARCH=wasm"}, {"GOOS=ios", "GOARCH=arm64"}} {
		for _, dep := range deps(t, env, ".") {
			if strings.HasPrefix(dep, "github.com/gogpu/gogpu") {
				t.Errorf("%v: the host links %s", env, dep)
			}
		}
	}
}
