// Copyright (c) 2026 Neomantra Corp.

package nt3dmetadata

import "testing"

// FuzzDecodePropertyTable holds that arbitrary schemas and binary column bytes
// never make ParseSchema or DecodePropertyTable panic, and that accepted tables
// answer Entity and Property queries across every row without panicking.
func FuzzDecodePropertyTable(f *testing.F) {
	f.Add(
		[]byte(`{"classes":{"C":{"properties":{"a":{"type":"SCALAR","componentType":"UINT8","normalized":true},"s":{"type":"STRING"},"b":{"type":"BOOLEAN"}}}}}`),
		[]byte{0, 128, 255, 'h', 'i', 0, 2, 2, 2, 0b101},
		uint8(3),
	)
	f.Fuzz(func(t *testing.T, schemaBytes, raw []byte, countByte uint8) {
		opts := &Options{MaxBytes: 1 << 16}
		s, err := ParseSchema(schemaBytes, opts)
		if err != nil || len(s.Classes) == 0 {
			return
		}
		var classID string
		var class Class
		for k, v := range s.Classes {
			classID, class = k, v
			break
		}
		offsetTypes := [...]string{"UINT8", "UINT16", "UINT32", "UINT64"}
		arrOffType := offsetTypes[(countByte>>4)&3]
		strOffType := offsetTypes[(countByte>>6)&3]
		cols := make(map[string]PropertyTableColumn, len(class.Properties))
		for name, prop := range class.Properties {
			col := PropertyTableColumn{Values: raw}
			if prop.Array && prop.Count == 0 {
				col.ArrayOffsets = raw
				col.ArrayOffsetType = arrOffType
			}
			if prop.Type == "STRING" {
				col.StringOffsets = raw
				col.StringOffsetType = strOffType
			}
			cols[name] = col
		}
		n := int(countByte & 15)
		tbl, err := s.DecodePropertyTable(PropertyTableSpec{
			Class:      classID,
			Count:      n,
			Properties: cols,
		}, opts)
		if err != nil {
			return
		}
		for row := range tbl.Count() {
			ent := tbl.Entity(row)
			if ent == nil {
				t.Fatalf("nil Entity for valid row %d < %d", row, tbl.Count())
			}
			for name := range class.Properties {
				_, _ = tbl.Property(row, name)
			}
		}
	})
}
