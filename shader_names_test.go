// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"maps"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// wgslDeclarationPattern is what a module-scope declaration looks like, as a
// regular expression. The engine finds declarations by hand, because linking
// package regexp costs every WebAssembly build a quarter of a megabyte; this
// says what it must find, and the tests hold the two together.
var wgslDeclarationPattern = regexp.MustCompile(`\b(?:fn|struct|alias|const|override|var(?:\s*<[^>]*>)?)\s+([A-Za-z_][A-Za-z0-9_]*)`)

func wgslDeclaredByPattern(top string) map[string]bool {
	names := map[string]bool{}
	for _, m := range wgslDeclarationPattern.FindAllStringSubmatch(top, -1) {
		names[m[1]] = true
	}
	return names
}

func declaredByHand(top string) map[string]bool {
	names := map[string]bool{}
	wgslDeclarations([]byte(top), names)
	return names
}

// Each kind of declaration is found by name, and what only looks like one
// is not.
func TestWGSLDeclarationsFindsEachKind(t *testing.T) {
	for src, want := range map[string]string{
		"fn shade(a: f32) -> f32":         "shade",
		"struct  Light":                   "Light",
		"alias\tV = vec3f;":               "V",
		"const PI: f32 = 3.14;":           "PI",
		"override samples: u32;":          "samples",
		"var x: f32;":                     "x",
		"var<private> seed: u32;":         "seed",
		"var <storage, read> items : T;":  "items",
		"var\n<uniform>\n scene: Scene;":  "scene",
		"@group(0) @binding(1) var t: X;": "t",
		"fn a() fn b()":                   "a b",
		"const fn x":                      "fn",
		"variable x; fnord y; structs z":  "",
		"var<private>seed: u32;":          "",
		"var <unclosed seed":              "",
		"var < a > 9lives":                "",
		"fn 2fast()":                      "",
		"my_fn x; a.var y":                "y",
		"fn":                              "",
		"var":                             "",
		"var<a>":                          "",
		"const nbsp":                      "",
		"fn _under_score1 ()":             "_under_score1",
	} {
		got := strings.Join(sortedNames(declaredByHand(src)), " ")
		if got != want {
			t.Errorf("%q declares %q, want %q", src, got, want)
		}
		if byPattern := strings.Join(sortedNames(wgslDeclaredByPattern(src)), " "); byPattern != want {
			t.Errorf("%q: the pattern itself finds %q, so the test's expectation %q is wrong", src, byPattern, want)
		}
	}
}

func sortedNames(m map[string]bool) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	// Few names: a simple sort.
	for i := range names {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	return names
}

// On the scene shader itself, the engine's largest, the hand-written scan
// finds exactly the names the pattern does.
func TestWGSLDeclarationsMatchThePatternOnTheSceneShader(t *testing.T) {
	src := hookShaderSource("", "")
	if got, want := declaredByHand(src), wgslDeclaredByPattern(src); !maps.Equal(got, want) {
		t.Fatalf("the scan finds %d names and the pattern %d in the scene shader", len(got), len(want))
	}
	if len(sceneShaderNames()) < 50 {
		t.Fatalf("only %d names reserved from the scene shader", len(sceneShaderNames()))
	}
}

// The scan and the pattern agree on any text at all.
func FuzzWGSLDeclarations(f *testing.F) {
	for _, seed := range []string{
		"fn shade(a: f32) -> f32 { return a; }",
		"var<private> seed: u32; var <storage, read> items : T;",
		"const fn x var <a> const y var<b>z struct\tS alias A override o",
		"var <unclosed fn f var\n<u>\n s",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if got, want := declaredByHand(src), wgslDeclaredByPattern(src); !maps.Equal(got, want) {
			t.Fatalf("%q: the scan finds %v, the pattern %v", src, sortedNames(got), sortedNames(want))
		}
	})
}

// The engine does not link package regexp: it costs every WebAssembly app a
// quarter of a megabyte of code (docs/performance/phone-splats.md).
func TestEngineLinksNoRegexp(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "regexp" || pkg == "regexp/syntax" {
			t.Fatalf("the engine links %s", pkg)
		}
	}
}
