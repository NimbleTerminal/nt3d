// Copyright (c) 2026 Neomantra Corp.

package nt3dmetadata

import (
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"testing"
)

// DecodePropertyTable decodes scalar, vector, matrix, string, boolean, enum,
// fixed-array, and variable-array binary columns, applying noData, enum names,
// integer normalization, offset/scale overrides, and class defaults.
func TestDecodePropertyTableAllTypesAndModifiers(t *testing.T) {
	schemaJSON := `{
		"id": "city_schema",
		"enums": {
			"RoofType": {
				"valueType": "UINT8",
				"values": [
					{"name": "FLAT", "value": 0},
					{"name": "GABLED", "value": 1},
					{"name": "UNKNOWN", "value": 255}
				]
			}
		},
		"classes": {
			"Building": {
				"properties": {
					"gmlId":      {"type": "UINT64", "componentType": "UINT64"},
					"name":       {"type": "STRING", "noData": "", "default": "Unnamed"},
					"height":     {"type": "SCALAR", "componentType": "UINT16", "normalized": true, "offset": 10.0, "scale": 100.0, "noData": 65535, "default": -1.0},
					"floors":     {"type": "SCALAR", "componentType": "INT16", "noData": -999},
					"heated":     {"type": "BOOLEAN"},
					"roof":       {"type": "ENUM", "enumType": "RoofType", "noData": "UNKNOWN", "default": "FLAT"},
					"color":      {"type": "VEC3", "componentType": "UINT8", "normalized": true},
					"footprint":  {"type": "MAT2", "componentType": "FLOAT32"},
					"tags":       {"type": "STRING", "array": true},
					"heights":    {"type": "SCALAR", "componentType": "FLOAT32", "array": true, "count": 2},
					"country":    {"type": "STRING", "default": "US"}
				}
			}
		}
	}`
	// Fix gmlId type to SCALAR UINT64 per OGC 3D Metadata spec.
	schemaJSON = `{
		"id": "city_schema",
		"enums": {
			"RoofType": {
				"valueType": "UINT8",
				"values": [
					{"name": "FLAT", "value": 0},
					{"name": "GABLED", "value": 1},
					{"name": "UNKNOWN", "value": 255}
				]
			}
		},
		"classes": {
			"Building": {
				"properties": {
					"gmlId":      {"type": "SCALAR", "componentType": "UINT64"},
					"name":       {"type": "STRING", "noData": "", "default": "Unnamed"},
					"height":     {"type": "SCALAR", "componentType": "UINT16", "normalized": true, "offset": 10.0, "scale": 100.0, "noData": 65535, "default": -1.0},
					"floors":     {"type": "SCALAR", "componentType": "INT16", "noData": -999},
					"heated":     {"type": "BOOLEAN"},
					"roof":       {"type": "ENUM", "enumType": "RoofType", "noData": "UNKNOWN", "default": "FLAT"},
					"color":      {"type": "VEC3", "componentType": "UINT8", "normalized": true},
					"footprint":  {"type": "MAT2", "componentType": "FLOAT32"},
					"tags":       {"type": "STRING", "array": true},
					"heights":    {"type": "SCALAR", "componentType": "FLOAT32", "array": true, "count": 2},
					"country":    {"type": "STRING", "default": "US"}
				}
			}
		}
	}`
	schema, err := ParseSchema([]byte(schemaJSON), nil)
	if err != nil {
		t.Fatalf("ParseSchema: %v", err)
	}

	// 3 rows: row 0 normal, row 1 exercises noData -> default/omission, row 2 exercises column offset/scale override.
	u64Bytes := func(vs ...uint64) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
		return b
	}
	u32Bytes := func(vs ...uint32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, v)
		}
		return b
	}
	u16Bytes := func(vs ...uint16) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint16(b, v)
		}
		return b
	}
	i16Bytes := func(vs ...int16) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint16(b, uint16(v))
		}
		return b
	}
	f32Bytes := func(vs ...float32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		return b
	}

	const bigID uint64 = (1 << 56) + 77 // Exceeds float64 exact integer range.
	namesRaw := []byte("Tower" + "" + "Annex")
	nameOffsets := u32Bytes(0, 5, 5, 10)

	// Variable-length string array "tags":
	// row 0: ["landmark", "civic"], row 1: [], row 2: ["brick"]
	tagsRaw := []byte("landmark" + "civic" + "brick")
	tagArrOffsets := u32Bytes(0, 2, 2, 3)
	tagStrOffsets := u32Bytes(0, 8, 13, 18)

	table, err := schema.DecodePropertyTable(PropertyTableSpec{
		Name:  "buildings",
		Class: "Building",
		Count: 3,
		Properties: map[string]PropertyTableColumn{
			"gmlId":     {Values: u64Bytes(bigID, bigID+1, bigID+2)},
			"name":      {Values: namesRaw, StringOffsets: nameOffsets},
			"height":    {Values: u16Bytes(0, 65535, 65535), Offset: 5.0, Scale: 200.0}, // Row 0 -> 5 + 200*(0) = 5.0; rows 1..2 noData -> -1.0
			"floors":    {Values: i16Bytes(12, -999, -2)},
			"heated":    {Values: []byte{0b101}}, // row 0 = true, row 1 = false, row 2 = true (LSB-first)
			"roof":      {Values: []byte{1, 255, 0}},
			"color":     {Values: []byte{255, 0, 0, 0, 255, 0, 0, 0, 255}},
			"footprint": {Values: f32Bytes(1, 0, 0, 1, 2, 0, 0, 2, 3, 0, 0, 3)},
			"tags":      {Values: tagsRaw, ArrayOffsets: tagArrOffsets, StringOffsets: tagStrOffsets},
			"heights":   {Values: f32Bytes(3.5, 7.0, 0, 0, 4.0, 8.5)},
			// "country" omitted -> populated from class Default "US"
		},
	}, nil)
	if err != nil {
		t.Fatalf("DecodePropertyTable: %v", err)
	}
	if table.Count() != 3 || table.Class() != "Building" || table.Name() != "buildings" {
		t.Fatalf("table metadata = (%q, %q, %d)", table.Name(), table.Class(), table.Count())
	}

	e0 := table.Entity(0)
	if id, ok := e0.Uint64("gmlId"); !ok || id != bigID {
		t.Fatalf("row 0 gmlId = (%d, %v), want %d", id, ok, bigID)
	}
	if s, ok := e0.String("name"); !ok || s != "Tower" {
		t.Fatalf("row 0 name = (%q, %v), want Tower", s, ok)
	}
	if h, ok := e0.Float64("height"); !ok || math.Abs(h-5.0) > 1e-6 {
		t.Fatalf("row 0 height = (%v, %v), want 5.0 (column offset override)", h, ok)
	}
	if fl, ok := e0.Int64("floors"); !ok || fl != 12 {
		t.Fatalf("row 0 floors = (%d, %v), want 12", fl, ok)
	}
	if b, ok := e0.Bool("heated"); !ok || !b {
		t.Fatalf("row 0 heated = (%v, %v), want true", b, ok)
	}
	if r, ok := e0.String("roof"); !ok || r != "GABLED" {
		t.Fatalf("row 0 roof = (%q, %v), want GABLED", r, ok)
	}
	if col, ok := e0.Floats("color"); !ok || !reflect.DeepEqual(col, []float64{1, 0, 0}) {
		t.Fatalf("row 0 color = %v, want [1 0 0]", col)
	}
	if tags, ok := e0.Strings("tags"); !ok || !reflect.DeepEqual(tags, []string{"landmark", "civic"}) {
		t.Fatalf("row 0 tags = %v, want [landmark civic]", tags)
	}
	if hs, ok := e0.Floats("heights"); !ok || !reflect.DeepEqual(hs, []float64{3.5, 7.0}) {
		t.Fatalf("row 0 heights = %v, want [3.5 7]", hs)
	}
	if c, ok := e0.String("country"); !ok || c != "US" {
		t.Fatalf("row 0 default country = (%q, %v), want US", c, ok)
	}

	// Row 1: noData on name -> "Unnamed", noData on height -> -1.0, noData on floors -> omitted, noData on roof -> "FLAT".
	e1 := table.Entity(1)
	if s, _ := e1.String("name"); s != "Unnamed" {
		t.Fatalf("row 1 noData name = %q, want Unnamed", s)
	}
	if h, _ := e1.Float64("height"); h != -1.0 {
		t.Fatalf("row 1 noData height = %v, want -1", h)
	}
	if _, ok := e1.Properties["floors"]; ok {
		t.Fatalf("row 1 noData floors without default should be omitted, got %v", e1.Properties["floors"])
	}
	if r, _ := e1.String("roof"); r != "FLAT" {
		t.Fatalf("row 1 noData roof = %q, want FLAT", r)
	}
	if b, ok := e1.Bool("heated"); !ok || b {
		t.Fatalf("row 1 heated = (%v, %v), want false", b, ok)
	}
	if tags, ok := e1.Strings("tags"); !ok || len(tags) != 0 {
		t.Fatalf("row 1 tags = %v, want empty slice", tags)
	}

	// Out-of-bounds row returns nil.
	if table.Entity(-1) != nil || table.Entity(3) != nil {
		t.Fatal("out-of-range Entity should be nil")
	}
}

// Malformed property tables (missing required columns, non-monotonic offsets,
// truncated value buffers, unknown classes/enums, or oversized counts) fail
// cleanly with errors and never panic.
func TestDecodePropertyTableRejectsInvalidInputs(t *testing.T) {
	schemaJSON := `{
		"enums": {
			"Kind": {"valueType": "UINT8", "values": [{"name": "A", "value": 1}]}
		},
		"classes": {
			"Item": {
				"properties": {
					"req":  {"type": "SCALAR", "componentType": "UINT32", "required": true},
					"str":  {"type": "STRING"},
					"arr":  {"type": "SCALAR", "componentType": "UINT8", "array": true},
					"kind": {"type": "ENUM", "enumType": "Kind"}
				}
			}
		}
	}`
	schema, err := ParseSchema([]byte(schemaJSON), nil)
	if err != nil {
		t.Fatal(err)
	}

	u32 := func(vs ...uint32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, v)
		}
		return b
	}

	cases := map[string]PropertyTableSpec{
		"unknown class":    {Class: "Nope", Count: 1},
		"negative count":   {Class: "Item", Count: -1},
		"missing required": {Class: "Item", Count: 1, Properties: map[string]PropertyTableColumn{}},
		"unknown property": {Class: "Item", Count: 1, Properties: map[string]PropertyTableColumn{
			"req":   {Values: u32(1)},
			"bogus": {Values: u32(1)},
		}},
		"truncated values": {Class: "Item", Count: 2, Properties: map[string]PropertyTableColumn{
			"req": {Values: u32(1)},
		}},
		"non-monotonic stringOffsets": {Class: "Item", Count: 2, Properties: map[string]PropertyTableColumn{
			"req": {Values: u32(1, 2)},
			"str": {Values: []byte("abcd"), StringOffsets: u32(0, 3, 2)},
		}},
		"stringOffsets past values": {Class: "Item", Count: 1, Properties: map[string]PropertyTableColumn{
			"req": {Values: u32(1)},
			"str": {Values: []byte("ab"), StringOffsets: u32(0, 5)},
		}},
		"non-monotonic arrayOffsets": {Class: "Item", Count: 2, Properties: map[string]PropertyTableColumn{
			"req": {Values: u32(1, 2)},
			"arr": {Values: []byte{1, 2, 3}, ArrayOffsets: u32(0, 3, 1)},
		}},
		"unknown enum value": {Class: "Item", Count: 1, Properties: map[string]PropertyTableColumn{
			"req":  {Values: u32(1)},
			"kind": {Values: []byte{99}},
		}},
	}
	for name, spec := range cases {
		if _, err := schema.DecodePropertyTable(spec, nil); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}

	// Huge count exceeding MaxBytes returns ErrTooLarge.
	_, err = schema.DecodePropertyTable(PropertyTableSpec{
		Class: "Item",
		Count: 1 << 20,
		Properties: map[string]PropertyTableColumn{
			"req": {Values: make([]byte, 4<<20)},
		},
	}, &Options{MaxBytes: 1024})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized table err = %v, want ErrTooLarge", err)
	}
}

// A fixed array count that fits in an int can still overflow the product with
// the row count, or panic an allocation of the offset table. Those counts are
// refused before any multiply or make.
func TestDecodePropertyTableRejectsOverflowingArrayCount(t *testing.T) {
	raw := `{"classes":{"Item":{"properties":{"arr":{"type":"SCALAR","componentType":"UINT8","array":true,"count":1152921504606846976,"offset":0}}}}}`
	if _, err := ParseSchema([]byte(raw), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ParseSchema err = %v, want ErrTooLarge", err)
	}

	schema := &Schema{Classes: map[string]Class{"Item": {Properties: map[string]Property{
		"arr": {Type: "SCALAR", ComponentType: "UINT8", Array: true, Count: min(1<<60, math.MaxInt), Offset: float64(0)},
	}}}}
	if _, err := schema.PreparePropertyDecoder("Item", "arr", nil, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("PreparePropertyDecoder err = %v, want ErrTooLarge", err)
	}
	_, err := schema.DecodePropertyTable(PropertyTableSpec{
		Class: "Item",
		Count: 16,
		Properties: map[string]PropertyTableColumn{
			"arr": {Values: []byte{0}},
		},
	}, nil)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("DecodePropertyTable err = %v, want ErrTooLarge", err)
	}
}

// Variable-length BOOLEAN and ENUM array columns with overflowing UINT64
// arrayOffsets are rejected with an error instead of wrapping uint64 byte
// counts and panicking during validation or Entity access.
func TestDecodePropertyTableRejectsOverflowingUint64ArrayOffsets(t *testing.T) {
	raw := `{
		"enums": {
			"Kind": {"valueType": "UINT16", "values": [{"name": "A", "value": 0}]}
		},
		"classes": {
			"Item": {
				"properties": {
					"flags": {"type": "BOOLEAN", "array": true},
					"kinds": {"type": "ENUM", "enumType": "Kind", "array": true}
				}
			}
		}
	}`
	schema, err := ParseSchema([]byte(raw), nil)
	if err != nil {
		t.Fatalf("ParseSchema: %v", err)
	}
	u64 := func(a, b uint64) []byte {
		var buf []byte
		buf = binary.LittleEndian.AppendUint64(buf, a)
		buf = binary.LittleEndian.AppendUint64(buf, b)
		return buf
	}

	for _, tc := range []struct {
		name string
		prop string
		end  uint64
	}{
		{name: "boolean wrap math.MaxUint64", prop: "flags", end: math.MaxUint64},
		{name: "boolean exceeds MaxInt", prop: "flags", end: uint64(math.MaxInt) + 1},
		{name: "enum wrap 1<<63 * 2", prop: "kinds", end: 1 << 63},
		{name: "enum wrap math.MaxUint64", prop: "kinds", end: math.MaxUint64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl, err := schema.DecodePropertyTable(PropertyTableSpec{
				Class: "Item",
				Count: 1,
				Properties: map[string]PropertyTableColumn{
					tc.prop: {
						Values:          []byte{0, 0},
						ArrayOffsets:    u64(0, tc.end),
						ArrayOffsetType: "UINT64",
					},
				},
			}, nil)
			if err == nil {
				_ = tbl.Entity(0)
				t.Fatalf("DecodePropertyTable(%s, end=%d) succeeded, want error", tc.prop, tc.end)
			}
		})
	}
}
