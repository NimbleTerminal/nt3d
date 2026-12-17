// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"nimbleterminal.dev/nt3d"
	"testing"

	"nimbleterminal.dev/booba/actions/bubblehelp"
)

// Every scene's keys become touch controls: all expressible, within the
// 2048-byte OSC 7501 message, with the scene's own controls in the compact bar.
func TestSceneActions(t *testing.T) {
	for _, d := range []*demo{
		{}, {dynamic: &dynamicScene{}}, {meshes: &meshScene{}}, {meshes: &meshScene{builtin: true}}, {meshes: &meshScene{hasSH: true}},
		{meshes: &meshScene{assets: []meshAssetEntry{{}}, hasLOD: true, variants: []string{"Taxi", "Police"}, player: &nt3d.Animation{}}},
		{models: &modelScene{}, meshes: &meshScene{}},
		{animatedSamples: &animateScene{}}, {animatedSamples: &animateScene{cameras: []nt3d.NodeID{1, 2}}}, {large: &largeScene{}}, {fur: &furScene{}}, {mipmaps: &mipScene{}}, {forest: &forestScene{}}, {room: &roomScene{}}, {lights: &lightScene{}}, {particles: &particleScene{}}, {aabb: &aabbScene{}}, {water: &waterScene{}}, {toon: &toonScene{}}, {camPath: &camPathScene{}}, {volume: &volumeScene{}}, {sky: &skyScene{}},
	} {
		context, k := d.sceneKeys()
		snapshot, diagnostics, err := bubblehelp.Snapshot(k, "nt3d-"+context, context, 1, bubblehelp.Options{})
		if err != nil || len(diagnostics) != 0 {
			t.Fatalf("%s: %v %+v", context, err, diagnostics)
		}
		if len(snapshot.Actions) < len(k.scene)+4 {
			t.Fatalf("%s: %d actions", context, len(snapshot.Actions))
		}
		// No key is offered as two things.
		offered := map[string]bool{}
		for _, b := range k.ShortHelp() {
			if key := b.Help().Key; offered[key] {
				t.Errorf("%s: %s is two actions", context, key)
			} else {
				offered[key] = true
			}
		}
	}
}

func TestShadowActions(t *testing.T) {
	for _, d := range []*demo{{lights: &lightScene{}}, {forest: &forestScene{}}, {toon: &toonScene{}}} {
		context, k := d.sceneKeys()
		found := false
		for _, binding := range k.scene {
			help := binding.Help()
			if help.Key == "s" && help.Desc == "shadows" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s has no shadow action", context)
		}
	}
}

func TestParticleSpriteAction(t *testing.T) {
	d := &demo{particles: &particleScene{}}
	_, k := d.sceneKeys()
	for _, binding := range k.scene {
		if binding.Help().Key == "t" && binding.Help().Desc == "sprites" {
			return
		}
	}
	t.Fatal("particles have no sprite touch action")
}
