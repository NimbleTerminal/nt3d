// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"os/exec"
	"strings"
	"testing"
)

// The engine draws to images and to wireframe text; it is not a terminal
// program. Whoever imports it, or any package of the module that builds on
// it, must not inherit the terminal UI stack: only package widget may. The
// packages are asked of the go command, so that one added later is held to
// this without being added here.
func TestEngineLinksNoTerminalUI(t *testing.T) {
	all, err := exec.Command("go", "list", "./...").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	args := []string{"list", "-deps"}
	for _, pkg := range strings.Fields(string(all)) {
		if pkg != "nimbleterminal.dev/nt3d/widget" {
			args = append(args, pkg)
		}
	}
	if len(args) < 12 {
		t.Fatalf("go list found only %d packages besides widget", len(args)-2)
	}
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, banned := range []string{"charm.land/bubbletea", "charm.land/lipgloss", "charm.land/bubbles", "github.com/lrstanley/bubblezone", "github.com/charmbracelet/ultraviolet"} {
			if strings.HasPrefix(dep, banned) {
				t.Errorf("a package other than widget links %s", dep)
			}
		}
	}
}

// Camera paths are built on their own, in float64, and joined to a scene by
// nt3d/cam/scene. The engine does not import them, so a program that never
// flies a path does not build one.
func TestEngineDoesNotImportCameraPaths(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "nimbleterminal.dev/nt3d/cam") {
			t.Errorf("package nt3d imports %s", dep)
		}
	}
}

// Collision queries work on triangles and depend only on nt3d/math, so a tool
// or a server can ask them without linking the renderer. nt3d/collide/scene
// joins them to an nt3d.Geometry.
func TestCollideDoesNotImportTheEngine(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "./collide").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "nimbleterminal.dev/nt3d") && dep != "nimbleterminal.dev/nt3d/collide" && dep != "nimbleterminal.dev/nt3d/math" {
			t.Errorf("package nt3d/collide imports %s", dep)
		}
	}
}

// Geodesy is arithmetic on float64, shared by renderers, servers that write
// tiles, and tools. It depends only on nt3d/math and the standard library, so
// none of them links what it does not use.
func TestGeoImportsOnlyMath(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "./geo").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if outsideStandardLibrary(dep) && dep != "nimbleterminal.dev/nt3d/geo" && dep != "nimbleterminal.dev/nt3d/math" {
			t.Errorf("package nt3d/geo imports %s", dep)
		}
	}
}

// Reading a tileset is parsing and arithmetic. Package tiles3d depends only on
// nt3d/math, nt3d/geo, the metadata package under it, and the standard library,
// so a tool that checks tilesets or a server that writes them links no renderer.
func TestTiles3DImportsOnlyMathAndGeo(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "./tiles3d").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	allowed := map[string]bool{"nimbleterminal.dev/nt3d/tiles3d": true, "nimbleterminal.dev/nt3d/tiles3d/metadata": true, "nimbleterminal.dev/nt3d/internal/text": true, "nimbleterminal.dev/nt3d/geo": true, "nimbleterminal.dev/nt3d/math": true}
	for _, dep := range strings.Fields(string(out)) {
		if outsideStandardLibrary(dep) && !allowed[dep] {
			t.Errorf("package nt3d/tiles3d imports %s", dep)
		}
	}
}

// Reading a mesh is parsing bytes the program already has. The mesh packages
// link no HTTP client, which would be a quarter of a small WebAssembly program
// that only reads meshes.
func TestMeshLinksNoHTTP(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "./mesh/...").Output()
	if err != nil {
		t.Skipf("go list is unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == "net/http" || dep == "net" || dep == "crypto/tls" {
			t.Errorf("a package of nt3d/mesh links %s", dep)
		}
	}
}

// outsideStandardLibrary reports whether an import path belongs to a module:
// those start with a host name, which has a dot, and the standard library's
// do not.
func outsideStandardLibrary(dep string) bool {
	first, _, _ := strings.Cut(dep, "/")
	return strings.Contains(first, ".")
}
