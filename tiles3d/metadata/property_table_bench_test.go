// Copyright (c) 2026 Neomantra Corp.

package nt3dmetadata

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// tableBenchSink keeps the benchmark's last result alive, so a compiler that
// sees the result unused (TinyGo's LLVM) cannot drop the parse.
var tableBenchSink *PropertyTable

// BenchmarkDecodePropertyTable measures Schema.DecodePropertyTable on a
// table of 100,000 rows (about 3 MB): a FLOAT32 scalar, a string, a
// variable-length UINT16 array, and an enum, whose offsets and enum values
// it checks.
func BenchmarkDecodePropertyTable(b *testing.B) {
	const rows = 100_000
	schema, err := ParseSchema([]byte(`{"id":"city","enums":{"Roof":{"valueType":"UINT8","values":[{"name":"FLAT","value":0},{"name":"GABLED","value":1},{"name":"HIPPED","value":2}]}},
		"classes":{"Building":{"properties":{
			"height":{"type":"SCALAR","componentType":"FLOAT32"},
			"name":{"type":"STRING"},
			"floors":{"type":"SCALAR","componentType":"UINT16","array":true},
			"roof":{"type":"ENUM","enumType":"Roof"}}}}}`), nil)
	if err != nil {
		b.Fatal(err)
	}
	r := rand.New(rand.NewPCG(7, 11))
	var height, names, nameOffsets, floors, floorOffsets, roof []byte
	nameOffsets = binary.LittleEndian.AppendUint32(nameOffsets, 0)
	floorOffsets = binary.LittleEndian.AppendUint32(floorOffsets, 0)
	for i := range rows {
		height = binary.LittleEndian.AppendUint32(height, math.Float32bits(3+60*r.Float32()))
		names = fmt.Appendf(names, "Building %d", i)
		nameOffsets = binary.LittleEndian.AppendUint32(nameOffsets, uint32(len(names)))
		for range r.IntN(5) {
			floors = binary.LittleEndian.AppendUint16(floors, uint16(r.IntN(40)))
		}
		floorOffsets = binary.LittleEndian.AppendUint32(floorOffsets, uint32(len(floors)/2))
		roof = append(roof, byte(r.IntN(3)))
	}
	spec := PropertyTableSpec{Name: "buildings", Class: "Building", Count: rows, Properties: map[string]PropertyTableColumn{
		"height": {Values: height},
		"name":   {Values: names, StringOffsets: nameOffsets},
		"floors": {Values: floors, ArrayOffsets: floorOffsets},
		"roof":   {Values: roof},
	}}
	size := 0
	for _, c := range spec.Properties {
		size += len(c.Values) + len(c.ArrayOffsets) + len(c.StringOffsets)
	}
	table, err := schema.DecodePropertyTable(spec, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(size))
	b.ResetTimer()
	for b.Loop() {
		table, err = schema.DecodePropertyTable(spec, nil)
		if err != nil {
			b.Fatal(err)
		}
	}
	tableBenchSink = table
	b.ReportMetric(rows, "rows/op")
}
