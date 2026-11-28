// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3dscene

import (
	"context"
	"strings"
	"testing"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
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

// A tileset written in coordinates of its own, not placed on the Earth, is
// drawn with Options.AtCenter in those coordinates, about its middle: east,
// north and up are its x, y and z. It is not stood at latitude and longitude
// zero, which would lay it on its side.
func TestALocalTilesetIsDrawnInItsOwnAxes(t *testing.T) {
	// The root's box is 100 m off along x; its triangle starts at the box's
	// middle and runs a meter along x and a meter along z.
	f := newFiles(map[string][]byte{
		"model/tileset.json": []byte(`{"asset":{"version":"1.1"},"geometricError":10,"root":{
			"boundingVolume":{"box":[100,0,5, 50,0,0, 0,50,0, 0,0,5]},"geometricError":0,"refine":"REPLACE","content":{"uri":"root.glb"}}}`),
		"model/root.glb": triangle(100, 0, 5, "", ""),
	})
	scene := nt3d.NewScene()
	ts, err := Open(context.Background(), scene, f, "model/tileset.json", Options{AtCenter: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	if ts.Georeferenced() {
		t.Fatal("a tileset in coordinates of its own says it is on the Earth")
	}
	box, ok := ts.Bounds()
	if !ok || box.Center.Len() > 1e-9 || box.Axes[2].Sub(nt3dmath.Vec3d{Z: 5}).Len() > 1e-9 {
		t.Fatalf("bounds %+v, want them about the origin with z up", box)
	}
	camera := lookAt(nt3dmath.Vec3{X: 0, Y: -200, Z: 60}, nt3dmath.Vec3{})
	settle(t, ts, camera)
	frame, err := scene.StillFrame(camera, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range frame.Draws {
		if len(d.Geometry.Vertices) != 3 {
			continue
		}
		world := d.World
		a, b, c := world.Point(d.Geometry.Vertices[0].Position), world.Point(d.Geometry.Vertices[1].Position), world.Point(d.Geometry.Vertices[2].Position)
		near := func(v, want nt3dmath.Vec3) bool { d := v.Sub(want); return d.Dot(d) < 1e-8 }
		if !near(a, nt3dmath.Vec3{}) || !near(b.Sub(a), nt3dmath.Vec3{X: 1}) || !near(c.Sub(a), nt3dmath.Vec3{Z: 1}) {
			t.Fatalf("the triangle is drawn at %v, %v, %v: want it at the origin, a meter along x and a meter up z", a, b, c)
		}
		return
	}
	t.Fatal("the triangle was not drawn")
}
