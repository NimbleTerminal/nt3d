// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"nimbleterminal.dev/booba/actions/bubblehelp"
)

// keys is a scene's help: its own controls first, then the view's.
type keys struct {
	scene []key.Binding
}

func bind(keys, help, desc string) key.Binding {
	return key.NewBinding(key.WithKeys(keys), key.WithHelp(help, desc))
}

var (
	backendKeys = []key.Binding{bind("1", "1", "GPU"), bind("2", "2", "software"), bind("3", "3", "wireframe")}
	fitKey      = bind("c", "c", "fit")
	fogKey      = bind("d", "d", "fog")
	// Dragging orbits, so the arrows are left out: they would push the
	// terrain scene past booba's 2048-byte limit on an action message.
	viewKeys = []key.Binding{
		bind("+", "+", "zoom in"),
		bind("-", "-", "zoom out"),
		bind("r", "r", "rotate"),
		bind("o", "o", "projection"),
	}
)

// first is the scene's controls, fit, and fog, unless the scene has another use
// for fog's key.
func (k keys) first() []key.Binding {
	first := append(append([]key.Binding{}, k.scene...), fitKey)
	for _, binding := range k.scene {
		if binding.Help().Key == fogKey.Help().Key {
			return first
		}
	}
	return append(first, fogKey)
}

// ShortHelp is the compact bar: the scene's controls, fit, and backends.
func (k keys) ShortHelp() []key.Binding {
	return append(k.first(), backendKeys...)
}

// FullHelp adds the camera's controls.
func (k keys) FullHelp() [][]key.Binding {
	view := viewKeys
	for _, binding := range k.scene {
		if binding.Help().Key == "space" {
			// Water fills the action transport with driving and water controls.
			// Camera, reflection, and soft-spray comparisons remain keyboard controls.
			view = viewKeys[:0]
			break
		}
		if binding.Help().Key == "k" {
			// Authored camera selection already provides both projections. Keep the
			// touch message within its 2048-byte limit; the o key still works.
			view = viewKeys[:len(viewKeys)-1]
			break
		}
	}
	if len(k.scene) >= 8 && len(view) == len(viewKeys) {
		// A scene with this many controls of its own (fur) fills the message
		// too: the projection key stays on the keyboard.
		view = viewKeys[:len(viewKeys)-1]
	}
	return [][]key.Binding{k.first(), backendKeys, view}
}

// sceneKeys are the keys the current scene answers to.
func (d *demo) sceneKeys() (string, keys) {
	switch {
	case d.animatedSamples != nil:
		controls := []key.Binding{bind("[", "[", "previous model"), bind("]", "]", "next model"), bind(",", ",", "previous clip"), bind(".", ".", "next clip"), bind("a", "a", "play/pause"), bind("enter", "enter", "restart"), bind("b", "b", "outlines")}
		if len(d.animatedSamples.cameras) > 0 {
			controls = append(controls, bind("k", "k", "camera"))
		}
		return "animate", keys{controls}
	case d.animation != nil:
		return "animation", keys{[]key.Binding{bind("a", "a", "pause")}}
	case d.particles != nil:
		return "particles", keys{[]key.Binding{bind("b", "b", "blend"), bind("s", "s", "shape"), bind("t", "t", "sprites"), bind("n", "n", "count"), bind("a", "a", "pause")}}
	case d.water != nil:
		return "water", keys{[]key.Binding{bind("w", "w", "more"), bind("s", "s", "less"), bind("j", "j", "left"), bind("l", "l", "right"), bind(" ", "space", "autopilot"), bind("k", "k", "center"), bind("b", "b", "debug"), bind("u", "u", "preset"), bind("p", "p", "planing"), bind("m", "m", "size"), bind("a", "a", "pause")}}
	case d.aabb != nil:
		return "aabb", keys{[]key.Binding{bind("h", "h", "hierarchy"), bind("a", "a", "drift"), bind("n", "n", "count"), bind("b", "b", "add"), bind("x", "x", "remove")}}
	case d.tiles != nil:
		return "tiles", keys{[]key.Binding{bind("-", "-", "zoom out"), bind("=", "=", "zoom in")}}
	case d.cloud != nil:
		return "cloud", keys{[]key.Binding{bind("l", "l", "LOD"), bind("n", "n", "count"), bind("-", "-", "zoom out"), bind("=", "=", "zoom in")}}
	case d.room != nil:
		return "room", keys{[]key.Binding{bind("p", "p", "local probes"), bind("l", "l", "lightmaps"), bind("a", "a", "pause")}}
	case d.lights != nil:
		return "lights", keys{[]key.Binding{bind("l", "l", "preset"), bind("h", "h", "SH rotation"), bind("e", "e", "material"), bind("n", "n", "normal map"), bind("s", "s", "shadows"), bind("b", "b", "lift"), bind("p", "p", "post"), bind("a", "a", "pause")}}
	case d.forest != nil:
		return "forest", keys{[]key.Binding{bind("l", "l", "LOD"), bind("[", "[", "bias x0.9"), bind("]", "]", "bias x1.1"), bind("b", "b", "hysteresis"), bind("i", "i", "instancing"), bind("n", "n", "trees"), bind("s", "s", "shadows"), bind("a", "a", "wind")}}
	case d.mipmaps != nil:
		return "mipmaps", keys{[]key.Binding{bind("m", "m", "filtering"), bind("t", "t", "texture"), bind("x", "x", "AA")}}
	case d.volume != nil:
		// The keys that fit the touch bar's message; [ ] , . n and a are keys only.
		return "volume", keys{[]key.Binding{bind("m", "m", "mode"), bind("t", "t", "transfer"), bind("x", "x", "cut"), bind("l", "l", "light"), bind("s", "s", "labels"), bind("p", "p", "pick"), bind("f", "f", "field"), bind("b", "b", "bricks")}}
	case d.sky != nil:
		return "sky", keys{[]key.Binding{bind("[", "[", "earlier"), bind("]", "]", "later"), bind("s", "s", "sun event"), bind("f", "f", "place"), bind("d", "d", "season"), bind("n", "n", "cloud"), bind("e", "e", "cloud changes"), bind("v", "v", "sun chart"), bind("a", "a", "time")}}
	case d.toon != nil:
		return "toon", keys{[]key.Binding{bind("t", "t", "toon"), bind("n", "n", "bands"), bind("b", "b", "outlines"), bind("s", "s", "shadows"), bind("a", "a", "breeze")}}
	case d.camPath != nil:
		return "campath", keys{[]key.Binding{bind("[", "[", "prev path"), bind("]", "]", "next path"), bind("k", "k", "camera"), bind(",", ",", "scrub -"), bind(".", ".", "scrub +"), bind("b", "b", "overlay"), bind("a", "a", "play/pause"), bind("enter", "enter", "restart")}}
	case d.fur != nil:
		return "fur", keys{[]key.Binding{bind("a", "a", "wind"), bind("s", "s", "shells"), bind("l", "l", "length"), bind("f", "f", "fins"), bind("m", "m", "mipmaps"), bind("t", "t", "toon"), bind("x", "x", "AA"), bind("e", "e", "effect")}}
	case d.large != nil:
		return "dense-mesh", keys{[]key.Binding{bind("i", "i", "pick index"), bind("n", "n", "turn")}}
	case d.models != nil:
		return "models", keys{[]key.Binding{bind("[", "[", "previous"), bind("]", "]", "next"), bind("s", "s", "normals"), bind("n", "n", "turn")}}
	case d.meshes != nil:
		if d.showsSplats() {
			controls := []key.Binding{bind("u", "u", "budget /2"), bind("y", "y", "budget x2"), bind("z", "z", "budget reset"), bind("n", "n", "turn")}
			if d.meshes.hasSH {
				controls = append([]key.Binding{bind("h", "h", "DC/full SH"), bind("w", "w", "palette")}, controls...)
			}
			return "splats", keys{controls}
		}
		if len(d.meshes.assets) > 0 && len(d.meshes.nodes) == 0 {
			var controls []key.Binding
			if len(d.meshes.variants) > 0 {
				controls = append(controls, bind("v", "v", "variant"))
			}
			if d.meshes.hasLOD {
				controls = append(controls, bind("l", "l", "LOD"), bind("[", "[", "bias x0.9"), bind("]", "]", "bias x1.1"))
			}
			if d.meshes.player != nil {
				controls = append(controls, bind("a", "a", "pause"))
			}
			controls = append(controls, bind("b", "b", "outlines"), bind("n", "n", "turn"))
			return "meshes", keys{controls}
		}
		controls := []key.Binding{bind("s", "s", "normals"), bind("t", "t", "glass"), bind("e", "e", "highlights"), bind("b", "b", "outlines"), bind("n", "n", "turn")}
		if d.meshes.builtin {
			controls = append([]key.Binding{bind("m", "m", "scene")}, controls...)
		}
		return "shapes", keys{controls}
	case d.dynamic != nil:
		return "dynamic", keys{[]key.Binding{bind("a", "a", "pause"), bind("m", "m", "deform"), bind("b", "b", "add"), bind("x", "x", "remove"), bind("v", "v", "visibility")}}
	}
	return "terrain", keys{[]key.Binding{bind("a", "a", "animate"), bind("p", "p", "procedural"), bind("w", "w", "hooks"), bind("t", "t", "texture"), bind("f", "f", "flat"), bind("l", "l", "lighting"), bind("n", "n", "turn"), bind("v", "v", "visibility")}}
}

// withActions wraps the demo so the browser page can show its keys as touch
// controls (booba's Terminal Actions): the help is published through an OSC
// 7501 status message, and buttons send the keys back as input.
func (d *demo) withActions() (tea.Model, error) {
	context, _ := d.sceneKeys()
	return bubblehelp.NewModel(d, func(tea.Model) bubblehelp.Description {
		context, k := d.sceneKeys()
		return bubblehelp.Description{Context: context, Keys: k}
	}, bubblehelp.ModelOptions{Instance: "nt3d-" + context})
}
