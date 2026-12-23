// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3d

import nt3dmetadata "nimbleterminal.dev/nt3d/tiles3d/metadata"

// The metadata a tileset carries is read by package nt3d/tiles3d/metadata,
// which glTF's reader shares. These are its types under this package's names.

// Options limits what a parse accepts. A zero field means its default.
type Options = nt3dmetadata.Options

// ErrTooLarge is wrapped by the error of a document that is over a limit of
// Options: more bytes, more tiles, or deeper nesting than allowed.
var ErrTooLarge = nt3dmetadata.ErrTooLarge

type (
	// Schema describes the metadata a tileset carries: classes of entity, each
	// with named properties, and enumerations a property may draw from.
	Schema = nt3dmetadata.Schema
	// Class is one kind of entity.
	Class = nt3dmetadata.Class
	// Property describes one property of a class.
	Property = nt3dmetadata.Property
	// Enum is a named set of values.
	Enum = nt3dmetadata.Enum
	// EnumValue is one name of an enumeration.
	EnumValue = nt3dmetadata.EnumValue
	// Entity is metadata on a tileset, a tile, a group, a content, or a
	// subtree: the class it is an instance of, and its properties.
	Entity = nt3dmetadata.Entity
	// PropertyDecoder decodes the values of one property of a class.
	PropertyDecoder = nt3dmetadata.PropertyDecoder
	// PropertyTable is a table of entities, one a row, in binary columns.
	PropertyTable = nt3dmetadata.PropertyTable
	// PropertyTableSpec describes a PropertyTable to decode.
	PropertyTableSpec = nt3dmetadata.PropertyTableSpec
	// PropertyTableColumn is the binary data of one property of a table.
	PropertyTableColumn = nt3dmetadata.PropertyTableColumn
)

// ParseSchema reads a metadata schema kept in a file of its own, the one a
// tileset names in SchemaURI.
func ParseSchema(data []byte, o *Options) (*Schema, error) {
	return nt3dmetadata.ParseSchema(data, o)
}

type rawEntity struct {
	Class      string         `json:"class"`
	Properties map[string]any `json:"properties"`
}

func (r *rawEntity) entity() *Entity {
	if r == nil {
		return nil
	}
	return &Entity{Class: r.Class, Properties: r.Properties}
}
