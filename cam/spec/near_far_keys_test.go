// Copyright (c) 2026 Neomantra Corp.

package nt3dcamspec

import (
	"math"
	"strings"
	"testing"
	"time"
)

// lens.near and lens.far accept both static numbers and keyframe arrays,
// round-tripping through FromPath and MarshalJSON.
func TestLensKeyedClipPlanesRoundTrip(t *testing.T) {
	const src = `{
  "camera_path": {
    "version": 1,
    "name": "orbit-fall",
    "duration": "10s",
    "position": {"interp": "linear", "points": [[0, 0, 10000000], [0, 0, 2]]},
    "lens": {
      "fov": [{"t": "0s", "v": 42}, {"t": "10s", "v": 55}],
      "near": [{"t": "0s", "v": 500000}, {"t": "5s", "v": 1000}, {"t": "10s", "v": 0.25}],
      "far": [{"t": "0s", "v": 25000000}, {"t": "5s", "v": 250000}, {"t": "10s", "v": 15000}]
    }
  }
}`
	path, err := Compile([]byte(src))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if s0 := path.Eval(0); s0.Near != 500_000 || s0.Far != 25_000_000 {
		t.Fatalf("Eval(0) = (%g, %g), want (500000, 25000000)", s0.Near, s0.Far)
	}
	if s5 := path.Eval(5 * time.Second); s5.Near != 1_000 || s5.Far != 250_000 {
		t.Fatalf("Eval(5s) = (%g, %g), want (1000, 250000)", s5.Near, s5.Far)
	}
	if s10 := path.Eval(10 * time.Second); s10.Near != 0.25 || s10.Far != 15_000 {
		t.Fatalf("Eval(10s) = (%g, %g), want (0.25, 15000)", s10.Near, s10.Far)
	}

	doc := FromPath(path)
	jsonOut, err := MarshalJSON(doc)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if !strings.Contains(string(jsonOut), `"near": [`) || !strings.Contains(string(jsonOut), `"far": [`) {
		t.Fatalf("expected near and far as lists of keyframes:\n%s", jsonOut)
	}

	rtPath, err := Compile(jsonOut)
	if err != nil {
		t.Fatalf("re-compile: %v", err)
	}
	for _, ts := range []time.Duration{0, 2500 * time.Millisecond, 5 * time.Second, 8 * time.Second, 10 * time.Second} {
		a, b := path.Eval(ts), rtPath.Eval(ts)
		if math.Abs(a.Near-b.Near) > 1e-9 || math.Abs(a.Far-b.Far) > 1e-9 {
			t.Fatalf("t=%v: Near/Far (%g, %g) != (%g, %g)", ts, b.Near, b.Far, a.Near, a.Far)
		}
	}

	// Static scalar near/far stay numbers.
	const staticJSON = `{"camera_path":{"version":1,"duration":"4s","position":{"points":[[0,0,10],[0,0,2]]},"lens":{"near":0.5,"far":2000}}}`
	staticDoc, err := Parse([]byte(staticJSON))
	if err != nil {
		t.Fatalf("Parse static: %v", err)
	}
	if staticDoc.CameraPath.Lens.Near != 0.5 || staticDoc.CameraPath.Lens.Far != 2000 {
		t.Fatalf("static Lens = %+v", staticDoc.CameraPath.Lens)
	}
}
