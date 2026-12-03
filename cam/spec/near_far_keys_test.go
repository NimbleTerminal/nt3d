// Copyright (c) 2026 Neomantra Corp.

package nt3dcamspec

import (
	"math"
	"strings"
	"testing"
	"time"
)

// lens.near and lens.far accept both static numbers and keyframe arrays in
// YAML and JSON, round-tripping through MarshalYAML, MarshalJSON, and FromPath.
func TestLensKeyedClipPlanesRoundTripYAMLandJSON(t *testing.T) {
	const yamlSrc = `
camera_path:
  version: 1
  name: orbit-fall
  duration: 10s
  position:
    interp: linear
    points:
      - [0, 0, 10000000]
      - [0, 0, 2]
  lens:
    fov:
      - {t: 0s, v: 42}
      - {t: 10s, v: 55}
    near:
      - {t: 0s, v: 500000}
      - {t: 5s, v: 1000}
      - {t: 10s, v: 0.25}
    far:
      - {t: 0s, v: 25000000}
      - {t: 5s, v: 250000}
      - {t: 10s, v: 15000}
`
	path, err := Compile([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Compile YAML: %v", err)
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
	yamlOut, err := MarshalYAML(doc)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	if !strings.Contains(string(yamlOut), "near:\n") || !strings.Contains(string(yamlOut), "far:\n") {
		t.Fatalf("expected keyed near/far block in YAML output:\n%s", yamlOut)
	}
	jsonOut, err := MarshalJSON(doc)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}

	for name, encoded := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
		rtPath, err := Compile(encoded)
		if err != nil {
			t.Fatalf("re-compile %s: %v", name, err)
		}
		for _, ts := range []time.Duration{0, 2500 * time.Millisecond, 5 * time.Second, 8 * time.Second, 10 * time.Second} {
			a, b := path.Eval(ts), rtPath.Eval(ts)
			if math.Abs(a.Near-b.Near) > 1e-9 || math.Abs(a.Far-b.Far) > 1e-9 {
				t.Fatalf("%s t=%v: Near/Far (%g, %g) != (%g, %g)", name, ts, b.Near, b.Far, a.Near, a.Far)
			}
		}
	}

	// Static scalar near/far in JSON and YAML continues to round-trip as numbers.
	const staticJSON = `{"camera_path":{"version":1,"duration":"4s","position":{"points":[[0,0,10],[0,0,2]]},"lens":{"near":0.5,"far":2000}}}`
	staticDoc, err := ParseJSON([]byte(staticJSON))
	if err != nil {
		t.Fatalf("ParseJSON static: %v", err)
	}
	if staticDoc.CameraPath.Lens.Near != 0.5 || staticDoc.CameraPath.Lens.Far != 2000 {
		t.Fatalf("static Lens = %+v", staticDoc.CameraPath.Lens)
	}
}
