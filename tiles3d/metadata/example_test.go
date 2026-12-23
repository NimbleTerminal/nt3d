// Copyright (c) 2026 Neomantra Corp.

package nt3dmetadata_test

import (
	"fmt"

	nt3dmetadata "nimbleterminal.dev/nt3d/tiles3d/metadata"
)

// DecodePropertyTable reads binary property columns against a 3D Tiles 1.1 or
// EXT_structural_metadata schema and exposes typed values on each row's Entity.
func ExampleSchema_DecodePropertyTable() {
	schema, err := nt3dmetadata.ParseSchema([]byte(`{
		"id": "parcels",
		"classes": {
			"Building": {
				"properties": {
					"name": {"type": "STRING"},
					"floors": {"type": "SCALAR", "componentType": "UINT8"}
				}
			}
		}
	}`), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	table, err := schema.DecodePropertyTable(nt3dmetadata.PropertyTableSpec{
		Name:  "buildings",
		Class: "Building",
		Count: 2,
		Properties: map[string]nt3dmetadata.PropertyTableColumn{
			"name": {
				Values:           []byte("LibraryStation"),
				StringOffsets:    []byte{0, 7, 14},
				StringOffsetType: "UINT8",
			},
			"floors": {Values: []byte{4, 12}},
		},
	}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for i := range table.Count() {
		row := table.Entity(i)
		name, _ := row.String("name")
		floors, _ := row.Uint64("floors")
		fmt.Printf("%d: %s (%d floors)\n", i, name, floors)
	}
	// Output:
	// 0: Library (4 floors)
	// 1: Station (12 floors)
}
