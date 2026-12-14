// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3dscene

import (
	"context"
	"strings"
	"testing"
	"time"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
)

// A load that fails as a busy server's or a dropped connection's does is
// asked for again, a few times and further apart each time, and the tile
// comes in when one succeeds: a moment's trouble does not leave a tile
// coarse, or the picture empty, for the rest of the session. Settle waits
// for the retries. Stats.Failing says how many tiles in view are failed
// now, where LastError is the most recent failure there has been.
func TestATransientFailureIsRetried(t *testing.T) {
	scene := nt3d.NewScene()
	f := newFiles(block("REPLACE"))
	f.fail("city/root.glb", 1)
	f.fail("city/tiles/west.glb", 2)
	ts := open(t, scene, f, "city/tileset.json", Options{RetryDelay: time.Millisecond})
	settle(t, ts, nearBy)
	if got := shown(t, scene, nearBy); !same(got, []string{"city/tiles/east.glb", "city/tiles/west.glb"}) {
		t.Fatalf("after retries the scene shows %v, want both children", got)
	}
	if n := f.count("city/tiles/west.glb"); n != 3 {
		t.Fatalf("the tile that failed twice was fetched %d times, want 3", n)
	}
	if s := ts.Stats(); s.Failing != 0 || s.Failed != 2 || s.LastError == nil {
		t.Fatalf("stats %+v, want nothing failing now, two tiles that had failed, and the last error kept", s)
	}
}

// Retries are bounded: a tile that goes on failing is left failed after
// Options.MaxRetries more tries, its parent standing in, and Settle returns.
// A negative MaxRetries tries once.
func TestRetriesAreBounded(t *testing.T) {
	for _, c := range []struct {
		retries, fetches int
	}{{0, 4}, {1, 2}, {-1, 1}} {
		scene := nt3d.NewScene()
		f := newFiles(block("REPLACE"))
		f.fail("city/tiles/west.glb", 100)
		ts := open(t, scene, f, "city/tileset.json", Options{RetryDelay: time.Millisecond, MaxRetries: c.retries})
		settle(t, ts, nearBy)
		settle(t, ts, nearBy)
		if n := f.count("city/tiles/west.glb"); n != c.fetches {
			t.Errorf("MaxRetries %d: fetched %d times, want %d", c.retries, n, c.fetches)
		}
		if got := shown(t, scene, nearBy); !same(got, []string{"city/root.glb"}) {
			t.Errorf("MaxRetries %d: the scene shows %v, want the root standing in", c.retries, got)
		}
		if s := ts.Stats(); s.Failing != 1 || s.Failed != 1 {
			t.Errorf("MaxRetries %d: stats %+v, want one tile failing, counted once", c.retries, s)
		}
	}
}

// What cannot succeed is not tried again: a file that is not there, and
// content that cannot be decoded.
func TestAPermanentFailureIsNotRetried(t *testing.T) {
	for name, edit := range map[string]func(map[string][]byte){
		"missing":   func(data map[string][]byte) { delete(data, "city/tiles/west.glb") },
		"malformed": func(data map[string][]byte) { data["city/tiles/west.glb"] = []byte("glTF, but not really") },
	} {
		scene := nt3d.NewScene()
		data := block("REPLACE")
		edit(data)
		f := newFiles(data)
		ts := open(t, scene, f, "city/tileset.json", Options{RetryDelay: time.Millisecond})
		settle(t, ts, nearBy)
		settle(t, ts, nearBy)
		if n := f.count("city/tiles/west.glb"); n != 1 {
			t.Errorf("%s: fetched %d times, want once", name, n)
		}
		if s := ts.Stats(); s.Failing != 1 {
			t.Errorf("%s: stats %+v, want one tile failing", name, s)
		}
	}
}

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

// One content of a tile that fails as a busy server's does is asked for
// again with the rest of the tile. The tile is placed once a try succeeds,
// and the failure is counted once. A content that is not there is still not
// retried: that is TestAPartlyLoadedTileDoesNotReplaceItsParent.
func TestATransientFailureOfOneContentIsRetried(t *testing.T) {
	data := block("REPLACE")
	data["city/tileset.json"] = []byte(strings.Replace(string(data["city/tileset.json"]),
		`"content":{"uri":"tiles/west.glb"}`, `"contents":[{"uri":"tiles/west.glb"},{"uri":"tiles/roof.glb"}]`, 1))
	data["city/tiles/roof.glb"] = data["city/tiles/west.glb"]
	scene := nt3d.NewScene()
	f := newFiles(data)
	f.fail("city/tiles/roof.glb", 2)
	ts := open(t, scene, f, "city/tileset.json", Options{RetryDelay: time.Millisecond})
	settle(t, ts, nearBy)
	if n := f.count("city/tiles/roof.glb"); n != 3 {
		t.Fatalf("the content that failed twice was fetched %d times, want 3", n)
	}
	if got := shown(t, scene, nearBy); !same(got, []string{"city/tiles/east.glb", "city/tiles/west.glb"}) {
		t.Fatalf("after retries the scene shows %v, want both children", got)
	}
	if s := ts.Stats(); s.Failed != 1 || s.Failing != 0 {
		t.Fatalf("stats %+v, want one failure counted and nothing failing now", s)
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

// A tile that once failed transiently (setting retriable) and on retry fails
// permanently — through a nested tileset past MaxExternalDepth, an unplaceable
// transform, or a permanent secondary content error — clears its retry state so
// it is not refetched forever and Settle returns.
func TestSettleReturnsWhenPermanentFailureFollowsTransientFailure(t *testing.T) {
	t.Run("nested tileset past MaxExternalDepth", func(t *testing.T) {
		data := block("REPLACE")
		// Make west.glb a nested tileset when MaxExternalDepth is 1 and child is at depth 1:
		// root (depth 0) -> west.json (depth 1) -> deeper.json (depth 2 > MaxExternalDepth=1).
		data["city/tileset.json"] = []byte(strings.Replace(string(data["city/tileset.json"]),
			`"tiles/west.glb"`, `"tiles/west.json"`, 1))
		data["city/tiles/west.json"] = []byte(`{"asset":{"version":"1.1"},"geometricError":8,"root":{
			"boundingVolume":{"box":[-25,0,5, 25,0,0, 0,50,0, 0,0,5]},"geometricError":0,"refine":"REPLACE","content":{"uri":"deeper.json"}}}`)
		data["city/tiles/deeper.json"] = []byte(`{"asset":{"version":"1.1"},"geometricError":4,"root":{
			"boundingVolume":{"box":[-25,0,5, 25,0,0, 0,50,0, 0,0,5]},"geometricError":0,"refine":"REPLACE","content":{"uri":"east.glb"}}}`)

		scene := nt3d.NewScene()
		f := newFiles(data)
		// Fail city/tiles/deeper.json transiently once; on retry it parses as a
		// nested tileset at depth 2 > MaxExternalDepth (1), failing permanently.
		f.fail("city/tiles/deeper.json", 1)
		ts := open(t, scene, f, "city/tileset.json", Options{
			RetryDelay:       time.Millisecond,
			MaxRetries:       4,
			MaxExternalDepth: 1,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := ts.Settle(ctx, nearBy, 200, 200); err != nil {
			t.Fatalf("Settle hung or failed after transient-then-permanent failure: %v (fetches=%d)", err, f.count("city/tiles/deeper.json"))
		}
		if got := f.count("city/tiles/deeper.json"); got != 2 {
			t.Fatalf("deeper.json fetched %d times, want 2 (1 transient + 1 permanent)", got)
		}
	})

	t.Run("multi-content permanent error after transient failure", func(t *testing.T) {
		data := block("REPLACE")
		data["city/tileset.json"] = []byte(strings.Replace(string(data["city/tileset.json"]),
			`"content":{"uri":"tiles/west.glb"}`,
			`"content":{"uri":"tiles/west.json"}`, 1))
		data["city/tiles/west.json"] = []byte(`{"asset":{"version":"1.1"},"geometricError":8,"root":{
			"boundingVolume":{"box":[-25,0,5, 25,0,0, 0,50,0, 0,0,5]},"geometricError":0,"refine":"REPLACE","contents":[{"uri":"deeper.json"},{"uri":"missing.glb"}]}}`)
		data["city/tiles/deeper.json"] = []byte(`{"asset":{"version":"1.1"},"geometricError":4,"root":{
			"boundingVolume":{"box":[-25,0,5, 25,0,0, 0,50,0, 0,0,5]},"geometricError":0,"refine":"REPLACE","content":{"uri":"east.glb"}}}`)

		scene := nt3d.NewScene()
		f := newFiles(data)
		f.fail("city/tiles/deeper.json", 1)
		ts := open(t, scene, f, "city/tileset.json", Options{
			RetryDelay:       time.Millisecond,
			MaxRetries:       4,
			MaxExternalDepth: 1,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := ts.Settle(ctx, nearBy, 200, 200); err != nil {
			t.Fatalf("Settle hung or failed: %v (fetches=%d)", err, f.count("city/tiles/deeper.json"))
		}
		if got := f.count("city/tiles/deeper.json"); got != 2 {
			t.Fatalf("deeper.json fetched %d times, want 2", got)
		}
	})
}
