// Copyright (c) 2026 Neomantra Corp.

package nt3dcamspec

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	nt3dcam "nimbleterminal.dev/nt3d/cam"
)

// The parser and the published JSON Schema take the same documents. What is
// malformed is an error that names where it is: a list of the wrong length, a
// field left out that has no default, a null, or a field with no meaning where
// it stands. None of it is filled in, cut short or ignored.
func TestParserAndSchemaTakeTheSameDocuments(t *testing.T) {
	specMD, err := os.ReadFile("../SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile("(?s)```json\n(.*?)```").FindSubmatch(specMD)
	if example == nil {
		t.Fatal("SPEC.md has no JSON example")
	}
	const line = `"position":{"points":[[0,0,0],[1,1,1]]}`
	doc := func(fields string) string { return `{"version":1,"duration":"4s",` + fields + `}` }

	for name, spec := range map[string]string{
		"SPEC.md's example":              string(example[1]),
		"every track":                    fullSpecJSON,
		"timing as a list":               promptSketchJSON,
		"knots and rotation keyframes":   bezierAndQuatJSON,
		"the least there is":             doc(line),
		"a whole-number duration":        `{"version":1,"duration":4,` + line + `}`,
		"near and far as keyframes":      doc(line + `,"lens":{"near":[{"t":0,"v":1}],"far":[{"t":0,"v":9}]}`),
		"near and far as numbers":        doc(line + `,"lens":{"near":1,"far":9}`),
		"focal_length and sensor_height": doc(line + `,"lens":{"focal_length":[{"t":0,"v":35}],"sensor_height":20}`),
		"a tangent look reversing":       doc(line + `,"look":[{"mode":"tangent","reverse_with_motion":true}]`),
		"a level look":                   doc(line + `,"look":[{"mode":"tangent","level":true}]`),
		"a target with a fallback":       doc(line + `,"look":[{"mode":"target","target":"node:a","fallback":[1,2,3]}]`),
		"a start for the usual timing":   doc(line + `,"timing":{"start":0.25}`),
		"no markers and no roll":         doc(line + `,"markers":[],"roll":[]`),
	} {
		if _, err := Parse([]byte(spec)); err != nil {
			t.Errorf("%s: Parse refused it: %v", name, err)
		}
		if err := matchSchema(t, spec); err != nil {
			t.Errorf("%s: the schema refused it: %v", name, err)
		}
	}

	for _, tc := range []struct{ name, spec, where string }{
		{"a point of 2 numbers", doc(`"position":{"points":[[0,0,0],[1,1]]}`), "position.points[1]"},
		{"a point of 5 numbers", doc(`"position":{"points":[[0,0,0,0,0],[1,1,1]]}`), "position.points[0]"},
		{"a point with a null", doc(`"position":{"points":[[0,null,0],[1,1,1]]}`), "position.points[0][1]"},
		{"a null point", doc(`"position":{"points":[null,[1,1,1]]}`), "position.points[0]"},
		{"an up of 2 numbers", doc(line + `,"up":[0,1]`), "up"},
		{"a rotation of 3 numbers", doc(line + `,"look":[{"mode":"keyframes","keys":[{"t":0,"q":[1,0,0]}]}]`), "look[0].keys[0].q"},
		{"an ease with a null", doc(line + `,"timing":[{"to":1,"over":"4s","ease":[null,0,1,1]}]`), "timing[0].ease[0]"},
		{"a null field", doc(line + `,"loop":null`), "loop"},
		{"a knot without p", doc(`"position":{"interp":"bezier","knots":[{"p":[0,0,0]},{"in":[1,1,1]}]}`), "position.knots[1]"},
		{"an origin without lon", doc(line + `,"origin":{"lat":1}`), "origin"},
		{"a timing segment without to", doc(line + `,"timing":[{"over":"4s"}]`), "timing[0]"},
		{"a timing segment without over", doc(line + `,"timing":{"segments":[{"to":1}]}`), "timing.segments[0]"},
		{"a keyframe without v", doc(line + `,"roll":[{"t":0}]`), "roll[0]"},
		{"a keyframe without t", doc(line + `,"lens":{"near":[{"v":3}]}`), "lens.near[0]"},
		{"a look without mode", doc(line + `,"look":[{"from":0}]`), "look[0]"},
		{"a marker without t", doc(line + `,"markers":[{"name":"a"}]`), "markers[0]"},
		{"a field in capitals", doc(line + `,"Loop":"loop"`), "Loop"},
		{"a nested field in capitals", doc(line + `,"markers":[{"Name":"a","t":0}]`), "markers[0]"},
		{"an empty look", doc(line + `,"look":[]`), "look"},
		{"an empty lens track", doc(line + `,"lens":{"fov":[]}`), "lens.fov"},
		{"captured samples", doc(`"position":{"points":[[0,0,0]],"samples":[1]}`), "position.samples"},
		{"a tangent with interp", doc(line + `,"look":[{"mode":"tangent","interp":"slerp"}]`), "look[0]"},
		{"a tangent with a fallback", doc(line + `,"look":[{"mode":"tangent","fallback":[1,2,3]}]`), "look[0]"},
		{"a point with a fallback", doc(line + `,"look":[{"mode":"target","point":[1,1,1],"fallback":[1,2,3]}]`), "look[0]"},
		{"a target reversing", doc(line + `,"look":[{"mode":"target","point":[1,1,1],"reverse_with_motion":true}]`), "look[0]"},
		{"keyframes with a fallback", doc(line + `,"look":[{"mode":"keyframes","keys":[{"t":0,"q":[0,0,0,1]}],"fallback":[1,2,3]}]`), "look[0]"},
		{"keyframes reversing", doc(line + `,"look":[{"mode":"keyframes","keys":[{"t":0,"q":[0,0,0,1]}],"reverse_with_motion":true}]`), "look[0]"},
		{"a level target", doc(line + `,"look":[{"mode":"target","point":[1,1,1],"level":true}]`), "look[0]"},
		{"level keyframes", doc(line + `,"look":[{"mode":"keyframes","keys":[{"t":0,"q":[0,0,0,1]}],"level":true}]`), "look[0]"},
		{"sensor_height with fov", doc(line + `,"lens":{"fov":[{"t":0,"v":50}],"sensor_height":24}`), "sensor_height"},
	} {
		if _, err := Parse([]byte(tc.spec)); err == nil {
			t.Errorf("%s: Parse took it", tc.name)
		} else if !strings.Contains(err.Error(), tc.where) {
			t.Errorf("%s: Parse's error does not name %s: %v", tc.name, tc.where, err)
		}
		if matchSchema(t, tc.spec) == nil {
			t.Errorf("%s: the schema took it", tc.name)
		}
	}
}

// A field given twice is an error, at any depth: which one was meant cannot be
// told. (A JSON Schema cannot say so.)
func TestParseRefusesAFieldGivenTwice(t *testing.T) {
	for _, spec := range []string{
		`{"version":1,"duration":"4s","position":{"points":[[0,0,0]]},"loop":"none","loop":"loop"}`,
		`{"version":1,"duration":"4s","position":{"points":[[0,0,0]]},"markers":[{"name":"a","t":0,"t":1}]}`,
		`{"camera_path":{"version":1,"duration":"4s","position":{"points":[[0,0,0]]}},"camera_path":{"version":1,"duration":"4s","position":{"points":[[0,0,0]]}}}`,
	} {
		if _, err := Parse([]byte(spec)); err == nil || !strings.Contains(err.Error(), "twice") {
			t.Errorf("Parse gave error %v, want one that says a field is there twice, for %s", err, spec)
		}
	}
}

// A path's own document is one the parser takes, also where its Go
// configuration set a field that means nothing for the look's mode.
func TestAPathsDocumentLeavesOutWhatItsLookIgnores(t *testing.T) {
	p, err := nt3dcam.NewPath(nt3dcam.PathConfig{
		Position: nt3dcam.PositionTrack{Points: []nt3dcam.Vec3d{{}}},
		Look: []nt3dcam.LookSegment{{
			Point: nt3dcam.Vec3d{X: 1}, HasFallback: true, ReverseWithMotion: true, Interp: nt3dcam.QuatSlerp,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := MarshalJSON(FromPath(p))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(doc); err != nil {
		t.Errorf("Parse refused a path's own document: %v\n%s", err, doc)
	}
}

// A path that starts part of the way along, and has no timing segments, comes
// back from its document as it was.
func TestATimingStartAloneRoundTrips(t *testing.T) {
	for _, dur := range []time.Duration{0, 4 * time.Second} {
		p, err := nt3dcam.NewPath(nt3dcam.PathConfig{
			Duration: dur,
			Timing:   nt3dcam.TimingTrack{Start: 0.25},
			Position: nt3dcam.PositionTrack{Points: []nt3dcam.Vec3d{{}, {X: 8}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := MarshalJSON(FromPath(p))
		if err != nil {
			t.Fatal(err)
		}
		back, err := Compile(doc)
		if err != nil {
			t.Errorf("a path of %v: Compile refused its own document: %v\n%s", dur, err, doc)
			continue
		}
		for _, ts := range []time.Duration{0, dur / 2, dur} {
			if got, want := back.Position(ts), p.Position(ts); got != want {
				t.Errorf("a path of %v is at %v after %v, and was at %v", dur, got, ts, want)
			}
		}
	}
}

// Compile builds a path's tables once. They are nearly all it allocates, so
// building them again to validate shows.
func TestCompileBuildsThePathOnce(t *testing.T) {
	cfg := nt3dcam.PathConfig{Duration: time.Second}
	for i := range 2000 {
		cfg.Position.Points = append(cfg.Position.Points, nt3dcam.Vec3d{X: float64(i), Y: float64(i % 7)})
	}
	doc, err := MarshalJSON(FromConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	allocated := func(f func() error) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := f(); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	build := allocated(func() error { _, err := nt3dcam.NewPath(cfg); return err })
	compile := allocated(func() error { _, err := Compile(doc); return err })
	if compile > 2*build {
		t.Errorf("Compile allocated %d KB, and building the path takes %d KB", compile>>10, build>>10)
	}
}

// matchSchema checks a document against SchemaJSON.
func matchSchema(t *testing.T, spec string) error {
	t.Helper()
	var root map[string]any
	var v any
	if err := json.Unmarshal(SchemaJSON, &root); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(spec), &v); err != nil {
		t.Fatal(err)
	}
	return schemaCheck{t, root}.match(root, v)
}

// schemaCheck knows the JSON Schema keywords SchemaJSON uses, and fails the
// test on one it does not know.
type schemaCheck struct {
	t    *testing.T
	root map[string]any
}

func (c schemaCheck) match(schema, v any) error {
	if yes, ok := schema.(bool); ok {
		if !yes {
			return fmt.Errorf("%v is not allowed here", v)
		}
		return nil
	}
	s := schema.(map[string]any)
	passes := func(of any) (n int) {
		for _, sub := range of.([]any) {
			if c.match(sub, v) == nil {
				n++
			}
		}
		return n
	}
	obj, isObj := v.(map[string]any)
	list, isList := v.([]any)
	num, isNum := v.(float64)
	str, isStr := v.(string)
	for key, want := range s {
		ok := true
		switch key {
		case "$schema", "$id", "$defs", "title", "description", "default", "then", "additionalProperties":
		case "$ref":
			name := strings.TrimPrefix(want.(string), "#/$defs/")
			if err := c.match(c.root["$defs"].(map[string]any)[name], v); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		case "type":
			_, isBool := v.(bool)
			ok = map[string]bool{"object": isObj, "array": isList, "number": isNum, "string": isStr, "boolean": isBool}[want.(string)]
		case "const":
			ok = reflect.DeepEqual(v, want)
		case "enum":
			ok = slices.Contains(want.([]any), v)
		case "minimum":
			ok = !isNum || num >= want.(float64)
		case "maximum":
			ok = !isNum || num <= want.(float64)
		case "exclusiveMinimum":
			ok = !isNum || num > want.(float64)
		case "minLength":
			ok = !isStr || utf8.RuneCountInString(str) >= int(want.(float64))
		case "pattern":
			ok = !isStr || regexp.MustCompile(want.(string)).MatchString(str)
		case "minItems":
			ok = !isList || len(list) >= int(want.(float64))
		case "maxItems":
			ok = !isList || len(list) <= int(want.(float64))
		case "items":
			for i, item := range list {
				if err := c.match(want, item); err != nil {
					return fmt.Errorf("[%d]: %w", i, err)
				}
			}
		case "prefixItems":
			for i, sub := range want.([]any) {
				if i < len(list) && c.match(sub, list[i]) != nil {
					ok = false
				}
			}
		case "required":
			for _, name := range want.([]any) {
				if _, has := obj[name.(string)]; isObj && !has {
					return fmt.Errorf("%s is required", name)
				}
			}
		case "dependentRequired":
			for name, needs := range want.(map[string]any) {
				if _, has := obj[name]; has && c.match(map[string]any{"required": needs}, v) != nil {
					return fmt.Errorf("%s needs %v", name, needs)
				}
			}
		case "properties":
			props := want.(map[string]any)
			for name, field := range obj {
				if sub, known := props[name]; known {
					if err := c.match(sub, field); err != nil {
						return fmt.Errorf("%s: %w", name, err)
					}
				} else if s["additionalProperties"] == false {
					return fmt.Errorf("unknown field %s", name)
				}
			}
		case "oneOf":
			ok = passes(want) == 1
		case "anyOf":
			ok = passes(want) > 0
		case "allOf":
			ok = passes(want) == len(want.([]any))
		case "not":
			ok = c.match(want, v) != nil
		case "if":
			if c.match(want, v) == nil {
				if err := c.match(s["then"], v); err != nil {
					return err
				}
			}
		default:
			c.t.Fatalf("schemaCheck does not know the keyword %q", key)
		}
		if !ok {
			return fmt.Errorf("%v does not satisfy %s: %v", v, key, want)
		}
	}
	return nil
}
