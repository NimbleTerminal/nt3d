// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// A shader hook's WGSL is compiled into the scene shader's own module: WGSL
// has no namespaces, so the hook's module-scope declarations (functions,
// structs, constants, variables, aliases) and the scene shader's share one
// set of names, and a name declared twice fails the whole module. The names
// the scene shader declares are therefore reserved, and a hook that takes one
// is refused when it is made, by name.

// wgslDeclarations adds to names every name top declares: the identifier
// after fn, struct, alias, const, override or var, where a var may carry
// its address space in angle brackets first. top is module-scope text, with
// comments and bodies already blanked out. It is written by hand because
// package regexp would cost every WebAssembly build a quarter of a megabyte;
// a test holds it to the regular expression it stands for:
//
//	\b(?:fn|struct|alias|const|override|var(?:\s*<[^>]*>)?)\s+([A-Za-z_][A-Za-z0-9_]*)
func wgslDeclarations(top []byte, names map[string]bool) {
	word := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }
	// name is where the declared name after a keyword ends, given where the
	// keyword's own text ends: one space or more, then an identifier.
	name := func(at int) (start, end int, ok bool) {
		start = at
		for start < len(top) && space(top[start]) {
			start++
		}
		if start == at || start == len(top) || !word(top[start]) || top[start] >= '0' && top[start] <= '9' {
			return 0, 0, false
		}
		end = start
		for end < len(top) && word(top[end]) {
			end++
		}
		return start, end, true
	}
	for i := 0; i < len(top); {
		if !word(top[i]) {
			i++
			continue
		}
		end := i
		for end < len(top) && word(top[end]) {
			end++
		}
		keyword := string(top[i:end])
		i = end
		switch keyword {
		case "fn", "struct", "alias", "const", "override", "var":
		default:
			continue
		}
		start, stop, ok := 0, 0, false
		if keyword == "var" {
			// var<private> x, var <storage, read> x: the brackets first.
			open := end
			for open < len(top) && space(top[open]) {
				open++
			}
			if open < len(top) && top[open] == '<' {
				for closing := open + 1; closing < len(top); closing++ {
					if top[closing] == '>' {
						start, stop, ok = name(closing + 1)
						break
					}
				}
			}
		}
		if !ok {
			start, stop, ok = name(end)
		}
		if ok {
			names[string(top[start:stop])] = true
			i = stop
		}
	}
}

// wgslDeclared returns the names src declares at module scope.
func wgslDeclared(src string) map[string]bool {
	// Blank out comments and everything inside braces, which leaves only
	// module-scope text: a function's parameters stay, its body does not.
	top := make([]byte, 0, len(src))
	depth := 0
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
			top = append(top, '\n')
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				i = len(src)
			} else {
				i += end + 3
			}
			top = append(top, ' ')
		case src[i] == '{':
			depth++
			top = append(top, ' ')
		case src[i] == '}':
			depth = max(0, depth-1)
			top = append(top, ' ')
		case depth == 0:
			top = append(top, src[i])
		}
	}
	names := map[string]bool{}
	wgslDeclarations(top, names)
	return names
}

// sceneShaderNames is every name a hook module declares before the hook's own
// source is added: the scene shader's, the spherical-harmonics helpers', and
// the hook interface's.
var sceneShaderNames = sync.OnceValue(func() map[string]bool {
	names := wgslDeclared(hookShaderSource("", ""))
	for k := range wgslDeclared(hookShaderSourceLayered("", "", true)) {
		names[k] = true
	}
	return names
})

// checkHookNames refuses hook source that declares a name the scene shader
// uses. entry is the function the hook must define, which is the hook's own.
func checkHookNames(src, entry string) error {
	reserved := sceneShaderNames()
	var taken []string
	for name := range wgslDeclared(src) {
		if name != entry && reserved[name] {
			taken = append(taken, name)
		}
	}
	if len(taken) == 0 {
		return nil
	}
	slices.Sort(taken)
	return fmt.Errorf("nt3d: shader hook declares %q, a name the scene shader uses; a hook is compiled into the scene shader's module and shares its names, so rename it", taken[0])
}

// checkHookPair refuses two hooks that declare the same name: a displacement
// and a material shader drawn on one mesh are compiled into one module.
func checkHookPair(displaceSrc, materialSrc string) error {
	if displaceSrc == "" || materialSrc == "" {
		return nil
	}
	material := wgslDeclared(materialSrc)
	var shared []string
	for name := range wgslDeclared(displaceSrc) {
		if material[name] {
			shared = append(shared, name)
		}
	}
	if len(shared) == 0 {
		return nil
	}
	slices.Sort(shared)
	return fmt.Errorf("nt3d: a displacement and a material shader on one mesh both declare %q; they are compiled into one module, so rename one", shared[0])
}
