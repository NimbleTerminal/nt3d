// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3dscene

import (
	"strings"
	"testing"

	"nimbleterminal.dev/nt3d"
)

// A tile's error names its content without the URI's query or fragment,
// where a key travels, whatever the fetcher's own error says of it.
func TestTileErrorsLeaveOutTheQuery(t *testing.T) {
	// Over a web address, where a reference keeps its query.
	data := map[string][]byte{}
	for name, file := range block("REPLACE") {
		data["https://tiles.example/"+name] = file
	}
	root := "https://tiles.example/city/tileset.json"
	data[root] = []byte(strings.Replace(string(data[root]), `tiles/west.glb`, `tiles/west.glb?key=SECRET#part`, 1))
	delete(data, "https://tiles.example/city/tiles/west.glb")
	data["https://tiles.example/city/tiles/west.glb?key=SECRET#part"] = []byte("glTF, but not really")
	scene := nt3d.NewScene()
	ts := open(t, scene, newFiles(data), root, Options{})
	settle(t, ts, nearBy)
	err := ts.Stats().LastError
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "tiles/west.glb") {
		t.Fatalf("the tile's error is %v: want its path, and not its query", err)
	}
}
