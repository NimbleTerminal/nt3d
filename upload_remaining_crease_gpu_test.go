// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"
)

// UploadRemaining counts what Upload would do: a mesh that is on the GPU but
// whose crease edges are not yet, because its outline was given after it was
// uploaded, is an item that remains.
func TestGPUUploadRemainingCountsCreaseEdgesYetToMake(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	s := NewScene()
	g, _, _ := makeDistinctTexturedCuboid(t, 900)
	id, err := s.Add(Root, "creased")
	check(t, err)
	check(t, s.SetNodeGeometry(id, g))
	uf, err := s.UploadFrame(nil, Root)
	check(t, err)
	_, remaining, err := session.Upload(uf, 0)
	check(t, err)
	if remaining != 0 {
		t.Fatalf("Upload left %d items", remaining)
	}

	check(t, s.ApplyOutline(id, OutlineStyle{Width: 2, Color: color.RGBA{0, 0, 0, 255}, Crease: 30}))
	uf, err = s.UploadFrame(nil, Root)
	check(t, err)
	bytes, items, err := session.UploadRemaining(uf)
	check(t, err)
	uploaded, _, err := session.Upload(uf, 0)
	check(t, err)
	if uploaded == 0 {
		t.Fatal("Upload staged nothing for the crease edges: the test no longer shows what it means to")
	}
	// The edges' bytes are not known until they are found, so only the
	// item is counted.
	if items != 1 || bytes != 0 {
		t.Errorf("UploadRemaining = %d bytes in %d items, and Upload then staged %d bytes; want 1 item, its bytes unknown", bytes, items, uploaded)
	}
	if _, items, err := session.UploadRemaining(uf); err != nil || items != 0 {
		t.Errorf("UploadRemaining after Upload = %d items, %v; want none", items, err)
	}
}
