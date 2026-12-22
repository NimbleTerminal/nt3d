// Copyright (c) 2026 Neomantra Corp.

package nt3d

import "testing"

// countedResource stands for what wgpu hands out: a pointer that panics when
// it is released while nil, as wgpu's own do.
type countedResource struct{ released int }

func (c *countedResource) Release() { c.released++ }

// What is released is forgotten, so that releasing its owner twice releases
// it once; and what was never made is passed over.
func TestReleaseReleasesOnceAndForgets(t *testing.T) {
	a, b := new(countedResource), new(countedResource)
	held := struct{ a, never, b *countedResource }{a: a, b: b}
	for range 2 {
		release(&held.a, &held.never, &held.b)
	}
	if held.a != nil || held.never != nil || held.b != nil {
		t.Errorf("still held after release: %+v", held)
	}
	if a.released != 1 || b.released != 1 {
		t.Errorf("released %d and %d times, want once each", a.released, b.released)
	}
}

// A slice keeps its length and a map ends empty: a slice's places are
// refilled by index, and a map's keys are found to be missing.
func TestReleaseEachEmptiesSlicesAndMaps(t *testing.T) {
	a, b := new(countedResource), new(countedResource)
	slots := []*countedResource{a, nil, b}
	byName := map[string]*countedResource{"a": new(countedResource), "never": nil}
	made := byName["a"]
	for range 2 {
		releaseEach(slots)
		releaseMap(byName)
	}
	if len(slots) != 3 || slots[0] != nil || slots[2] != nil || len(byName) != 0 {
		t.Errorf("still held after release: %v and %v", slots, byName)
	}
	if a.released != 1 || b.released != 1 || made.released != 1 {
		t.Errorf("released %d, %d and %d times, want once each", a.released, b.released, made.released)
	}
}
