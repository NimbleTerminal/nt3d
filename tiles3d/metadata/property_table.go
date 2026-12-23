// Copyright (c) 2026 Neomantra Corp.

package nt3dmetadata

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"

	nt3dtext "nimbleterminal.dev/nt3d/internal/text"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// maxTableRows bounds one property table and one fixed-length array property.
// A product of two such counts fits in a uint64. Products that do not, and
// offset or scale tables larger than this, are refused before any multiply
// or make: a count that fits in an int can still overflow a product or panic
// an allocation.
const maxTableRows = 1 << 24

// uMul is a * b, or false when the product does not fit in a uint64.
func uMul(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}

// PropertyTableColumn holds the raw binary buffers and optional transform
// overrides of one property column in a binary property table
// (OGC 3D Tiles 1.1 / glTF EXT_structural_metadata).
type PropertyTableColumn struct {
	Values           []byte
	ArrayOffsets     []byte
	StringOffsets    []byte
	ArrayOffsetType  string // UINT8, UINT16, UINT32 (default), or UINT64.
	StringOffsetType string // UINT8, UINT16, UINT32 (default), or UINT64.
	Offset           any    // Optional override of Property.Offset.
	Scale            any    // Optional override of Property.Scale.
	Max, Min         any
}

// PropertyTableSpec describes a binary property table to decode against a Schema.
type PropertyTableSpec struct {
	Name       string
	Class      string
	Count      int
	Properties map[string]PropertyTableColumn
}

// PropertyTable is a validated, random-access binary property table. Rows are
// decoded on demand by Entity and Property without materializing per-row maps
// up front.
type PropertyTable struct {
	name    string
	class   string
	count   int
	order   []string
	columns map[string]*tableColumn
}

// Name returns the optional table name.
func (t *PropertyTable) Name() string {
	if t == nil {
		return ""
	}
	return t.name
}

// Class returns the schema class identifier of the table's rows.
func (t *PropertyTable) Class() string {
	if t == nil {
		return ""
	}
	return t.class
}

// Count returns the number of rows in the table.
func (t *PropertyTable) Count() int {
	if t == nil {
		return 0
	}
	return t.count
}

// Property decodes a single named property for row (0 <= row < Count). It
// returns (nil, false) when row is out of range, name is unknown, or the row's
// value is noData with no class default.
func (t *PropertyTable) Property(row int, name string) (any, bool) {
	if t == nil || row < 0 || row >= t.count {
		return nil, false
	}
	col, ok := t.columns[name]
	if !ok {
		return nil, false
	}
	return col.at(row)
}

// Entity decodes all present properties of row (0 <= row < Count) into an
// Entity, or returns nil when row is out of range.
func (t *PropertyTable) Entity(row int) *Entity {
	if t == nil || row < 0 || row >= t.count {
		return nil
	}
	props := make(map[string]any, len(t.order))
	for _, name := range t.order {
		if v, ok := t.columns[name].at(row); ok {
			props[name] = v
		}
	}
	return &Entity{Class: t.class, Properties: props}
}

// String returns the string value of property name on e, if present.
func (e *Entity) String(name string) (string, bool) {
	if e == nil {
		return "", false
	}
	s, ok := e.Properties[name].(string)
	return s, ok
}

// Bool returns the boolean value of property name on e, if present.
func (e *Entity) Bool(name string) (bool, bool) {
	if e == nil {
		return false, false
	}
	b, ok := e.Properties[name].(bool)
	return b, ok
}

// Float64 returns the numeric value of property name on e as a float64,
// accepting float64, int64, uint64, or int values.
func (e *Entity) Float64(name string) (float64, bool) {
	if e == nil {
		return 0, false
	}
	return asFloat64(e.Properties[name])
}

// Int64 returns the signed integer value of property name on e, accepting
// int64, uint64 (<= math.MaxInt64), int, or integral float64 values.
func (e *Entity) Int64(name string) (int64, bool) {
	if e == nil {
		return 0, false
	}
	return asInt64(e.Properties[name])
}

// Uint64 returns the unsigned integer value of property name on e, accepting
// uint64, nonnegative int64/int, or nonnegative integral float64 values.
func (e *Entity) Uint64(name string) (uint64, bool) {
	if e == nil {
		return 0, false
	}
	return asUint64(e.Properties[name])
}

// Strings returns a string slice property on e, accepting []string or JSON []any.
func (e *Entity) Strings(name string) ([]string, bool) {
	if e == nil {
		return nil, false
	}
	switch v := e.Properties[name].(type) {
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out, true
	case []any:
		out := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out[i] = s
		}
		return out, true
	}
	return nil, false
}

// Floats returns a numeric vector, matrix, or scalar array property on e as a
// []float64, accepting []float64, []int64, []uint64, or JSON []any.
func (e *Entity) Floats(name string) ([]float64, bool) {
	if e == nil {
		return nil, false
	}
	switch v := e.Properties[name].(type) {
	case []float64:
		out := make([]float64, len(v))
		copy(out, v)
		return out, true
	case []int64:
		out := make([]float64, len(v))
		for i, n := range v {
			out[i] = float64(n)
		}
		return out, true
	case []uint64:
		out := make([]float64, len(v))
		for i, n := range v {
			out[i] = float64(n)
		}
		return out, true
	case []any:
		out := make([]float64, len(v))
		for i, item := range v {
			f, ok := asFloat64(item)
			if !ok {
				return nil, false
			}
			out[i] = f
		}
		return out, true
	}
	return nil, false
}

type compKind uint8

const (
	compInvalid compKind = iota
	compInt8
	compUint8
	compInt16
	compUint16
	compInt32
	compUint32
	compInt64
	compUint64
	compFloat32
	compFloat64
)

type compInfo struct {
	kind     compKind
	size     int
	signed   bool
	integer  bool
	isFloat  bool
	normDiv  float64
	intOnly  bool // Valid for ENUM valueType.
	offValid bool // Valid for ArrayOffsetType / StringOffsetType.
}

var compInfos = map[string]compInfo{
	"INT8":    {kind: compInt8, size: 1, signed: true, integer: true, normDiv: 127.0, intOnly: true},
	"UINT8":   {kind: compUint8, size: 1, integer: true, normDiv: 255.0, intOnly: true, offValid: true},
	"INT16":   {kind: compInt16, size: 2, signed: true, integer: true, normDiv: 32767.0, intOnly: true},
	"UINT16":  {kind: compUint16, size: 2, integer: true, normDiv: 65535.0, intOnly: true, offValid: true},
	"INT32":   {kind: compInt32, size: 4, signed: true, integer: true, normDiv: 2147483647.0, intOnly: true},
	"UINT32":  {kind: compUint32, size: 4, integer: true, normDiv: 4294967295.0, intOnly: true, offValid: true},
	"INT64":   {kind: compInt64, size: 8, signed: true, integer: true, normDiv: float64(math.MaxInt64), intOnly: true},
	"UINT64":  {kind: compUint64, size: 8, integer: true, normDiv: float64(math.MaxUint64), intOnly: true, offValid: true},
	"FLOAT32": {kind: compFloat32, size: 4, isFloat: true},
	"FLOAT64": {kind: compFloat64, size: 8, isFloat: true},
}

func typeDims(typ string) int {
	switch typ {
	case "SCALAR":
		return 1
	case "VEC2":
		return 2
	case "VEC3":
		return 3
	case "VEC4", "MAT2":
		return 4
	case "MAT3":
		return 9
	case "MAT4":
		return 16
	}
	return 0
}

// PropertyDecoder validates and transforms single-element raw values of a
// schema property (for property textures and property attributes as well as
// table columns), applying noData, enum lookup, integer normalization,
// offset/scale overrides, and class default values.
type PropertyDecoder struct {
	prop       Property
	dims       int
	comp       compInfo
	enumByVal  map[int64]string
	hasXform   bool
	offsets    []float64 // len == dims (or count*dims for fixed arrays)
	scales     []float64 // len == dims (or count*dims for fixed arrays)
	hasDefault bool
	defaultVal any
}

// PreparePropertyDecoder compiles and validates a decoder for classID.propName
// with optional offset/scale overrides.
func (s *Schema) PreparePropertyDecoder(classID, propName string, overrideOffset, overrideScale any) (*PropertyDecoder, error) {
	if s == nil {
		return nil, fmt.Errorf("nt3dtiles3d: nil schema")
	}
	class, ok := s.Classes[classID]
	if !ok {
		return nil, fmt.Errorf("nt3dtiles3d: unknown metadata class %q", nt3dtext.Printable(classID, 64))
	}
	prop, ok := class.Properties[propName]
	if !ok {
		return nil, fmt.Errorf("nt3dtiles3d: class %q has no property %q", nt3dtext.Printable(classID, 64), nt3dtext.Printable(propName, 64))
	}
	return s.compileDecoder(propName, prop, overrideOffset, overrideScale)
}

func (s *Schema) compileDecoder(propName string, prop Property, overrideOffset, overrideScale any) (*PropertyDecoder, error) {
	if prop.Array && prop.Count > maxTableRows {
		return nil, fmt.Errorf("%w: property %q array count %d exceeds %d", ErrTooLarge, nt3dtext.Printable(propName, 64), prop.Count, maxTableRows)
	}
	d := &PropertyDecoder{prop: prop, dims: typeDims(prop.Type)}
	switch prop.Type {
	case "STRING", "BOOLEAN":
		if prop.Normalized {
			return nil, fmt.Errorf("nt3dtiles3d: property %q of type %s cannot be normalized", nt3dtext.Printable(propName, 64), prop.Type)
		}
		if overrideOffset != nil || overrideScale != nil || prop.Offset != nil || prop.Scale != nil {
			return nil, fmt.Errorf("nt3dtiles3d: property %q of type %s cannot set offset or scale", nt3dtext.Printable(propName, 64), prop.Type)
		}
	case "ENUM":
		if prop.Normalized {
			return nil, fmt.Errorf("nt3dtiles3d: enum property %q cannot be normalized", nt3dtext.Printable(propName, 64))
		}
		if overrideOffset != nil || overrideScale != nil || prop.Offset != nil || prop.Scale != nil {
			return nil, fmt.Errorf("nt3dtiles3d: enum property %q cannot set offset or scale", nt3dtext.Printable(propName, 64))
		}
		enum, ok := s.Enums[prop.EnumType]
		if !ok {
			return nil, fmt.Errorf("nt3dtiles3d: property %q references missing enum %q", nt3dtext.Printable(propName, 64), nt3dtext.Printable(prop.EnumType, 64))
		}
		vt := enum.ValueType
		if vt == "" {
			vt = "UINT16"
		}
		ci, ok := compInfos[vt]
		if !ok || !ci.intOnly {
			return nil, fmt.Errorf("nt3dtiles3d: enum %q has invalid valueType %q", nt3dtext.Printable(prop.EnumType, 64), nt3dtext.Printable(vt, 16))
		}
		d.comp = ci
		d.enumByVal = make(map[int64]string, len(enum.Values))
		for _, ev := range enum.Values {
			d.enumByVal[ev.Value] = ev.Name
		}
	default:
		ci, ok := compInfos[prop.ComponentType]
		if !ok {
			return nil, fmt.Errorf("nt3dtiles3d: property %q has invalid componentType %q", nt3dtext.Printable(propName, 64), nt3dtext.Printable(prop.ComponentType, 16))
		}
		if prop.Normalized && !ci.integer {
			return nil, fmt.Errorf("nt3dtiles3d: property %q with componentType %s cannot be normalized", nt3dtext.Printable(propName, 64), prop.ComponentType)
		}
		d.comp = ci
		effOff := prop.Offset
		if overrideOffset != nil {
			effOff = overrideOffset
		}
		effScale := prop.Scale
		if overrideScale != nil {
			effScale = overrideScale
		}
		if effOff != nil || effScale != nil {
			if !ci.isFloat && !prop.Normalized {
				return nil, fmt.Errorf("nt3dtiles3d: unnormalized integer property %q cannot set offset or scale", nt3dtext.Printable(propName, 64))
			}
			if prop.Array && prop.Count == 0 {
				return nil, fmt.Errorf("nt3dtiles3d: variable-length array property %q cannot set offset or scale", nt3dtext.Printable(propName, 64))
			}
			totalDims := d.dims
			if prop.Array {
				if d.dims > 0 && prop.Count > maxTableRows/d.dims {
					return nil, fmt.Errorf("%w: property %q offset/scale of %d elements exceeds %d", ErrTooLarge, nt3dtext.Printable(propName, 64), prop.Count*d.dims, maxTableRows)
				}
				totalDims *= prop.Count
			}
			offs, err := parseTransformNumbers(effOff, prop.Array, prop.Count, d.dims, 0)
			if err != nil {
				return nil, fmt.Errorf("nt3dtiles3d: property %q offset: %w", nt3dtext.Printable(propName, 64), err)
			}
			scales, err := parseTransformNumbers(effScale, prop.Array, prop.Count, d.dims, 1)
			if err != nil {
				return nil, fmt.Errorf("nt3dtiles3d: property %q scale: %w", nt3dtext.Printable(propName, 64), err)
			}
			if len(offs) != totalDims || len(scales) != totalDims {
				return nil, fmt.Errorf("nt3dtiles3d: property %q offset/scale dimension mismatch", nt3dtext.Printable(propName, 64))
			}
			d.hasXform = true
			d.offsets = offs
			d.scales = scales
		}
	}

	if prop.Default != nil {
		dv, err := d.convertDefault(prop.Default)
		if err != nil {
			return nil, fmt.Errorf("nt3dtiles3d: property %q default: %w", nt3dtext.Printable(propName, 64), err)
		}
		d.hasDefault = true
		d.defaultVal = dv
	}
	return d, nil
}

// ComponentSize returns the byte width of one numeric or enum component, or 0.
func (d *PropertyDecoder) ComponentSize() int { return d.comp.size }

// Components returns the number of numeric components per element (1 for SCALAR,
// 2..4 for VECn, 4/9/16 for MATn), or 0 for STRING/BOOLEAN/ENUM.
func (d *PropertyDecoder) Components() int { return d.dims }

// Property returns the underlying schema Property definition.
func (d *PropertyDecoder) Property() Property { return d.prop }

// DecodeBytes decodes one non-array element from packed little-endian bytes b
// (for example, packed texel channels in EXT_structural_metadata propertyTextures).
func (d *PropertyDecoder) DecodeBytes(b []byte) (any, bool, error) {
	if d == nil || d.prop.Array {
		return nil, false, fmt.Errorf("nt3dtiles3d: DecodeBytes requires a non-array property")
	}
	switch d.prop.Type {
	case "BOOLEAN":
		if len(b) < 1 {
			return nil, false, fmt.Errorf("nt3dtiles3d: truncated boolean bytes")
		}
		v := (b[0] & 1) != 0
		if bNo, ok := d.prop.NoData.(bool); ok && v == bNo {
			return d.fallback()
		}
		return v, true, nil
	case "ENUM":
		if len(b) < d.comp.size {
			return nil, false, fmt.Errorf("nt3dtiles3d: truncated enum bytes")
		}
		ev, ok := d.readEnumInt(b)
		if !ok {
			return nil, false, fmt.Errorf("nt3dtiles3d: enum integer overflow")
		}
		name, exists := d.enumByVal[ev]
		if !exists {
			return nil, false, fmt.Errorf("nt3dtiles3d: unknown enum value %d", ev)
		}
		if sNo, isNo := d.prop.NoData.(string); isNo && name == sNo {
			return d.fallback()
		}
		return name, true, nil
	case "STRING":
		s := string(b)
		if sNo, isNo := d.prop.NoData.(string); isNo && s == sNo {
			return d.fallback()
		}
		return s, true, nil
	default:
		need := d.dims * d.comp.size
		if len(b) < need {
			return nil, false, fmt.Errorf("nt3dtiles3d: truncated numeric bytes (%d < %d)", len(b), need)
		}
		v, ok := d.readNumericElement(b[:need], 0)
		if !ok {
			return d.fallback()
		}
		return v, true, nil
	}
}

// DecodeFloats decodes one non-array numeric element from pre-read float64
// components (such as glTF vertex accessors in EXT_structural_metadata
// propertyAttributes). When the glTF accessor was not already normalized by the
// reader, pass rawValues before normalization so noData matches exact raw values.
func (d *PropertyDecoder) DecodeFloats(components []float64, accessorNormalized bool) (any, bool, error) {
	if d == nil || d.prop.Array || d.dims == 0 {
		return nil, false, fmt.Errorf("nt3dtiles3d: DecodeFloats requires a non-array numeric property")
	}
	if len(components) < d.dims {
		return nil, false, fmt.Errorf("nt3dtiles3d: expected %d components, got %d", d.dims, len(components))
	}
	vals := components[:d.dims]
	if !accessorNormalized && d.matchesFloatNoData(vals) {
		return d.fallback()
	}
	if d.comp.isFloat || d.prop.Normalized {
		out := make([]float64, d.dims)
		for i := range d.dims {
			x := vals[i]
			if d.prop.Normalized && !accessorNormalized {
				if d.comp.signed {
					x = math.Max(x/d.comp.normDiv, -1.0)
				} else {
					x = x / d.comp.normDiv
				}
			}
			if d.hasXform {
				x = d.offsets[i] + d.scales[i]*x
			}
			out[i] = x
		}
		if d.dims == 1 {
			return out[0], true, nil
		}
		return out, true, nil
	}
	if d.comp.signed {
		if d.dims == 1 {
			return int64(math.Round(vals[0])), true, nil
		}
		out := make([]int64, d.dims)
		for i, v := range vals {
			out[i] = int64(math.Round(v))
		}
		return out, true, nil
	}
	if d.dims == 1 {
		return uint64(math.Round(max(0, vals[0]))), true, nil
	}
	out := make([]uint64, d.dims)
	for i, v := range vals {
		out[i] = uint64(math.Round(max(0, v)))
	}
	return out, true, nil
}

func (d *PropertyDecoder) fallback() (any, bool, error) {
	if d.hasDefault {
		return cloneMetadataValue(d.defaultVal), true, nil
	}
	return nil, false, nil
}

type tableColumn struct {
	dec        *PropertyDecoder
	constant   bool
	constVal   any
	values     []byte
	arrOffsets []uint64
	strOffsets []uint64
}

func (c *tableColumn) at(row int) (any, bool) {
	if c.constant {
		return cloneMetadataValue(c.constVal), true
	}
	d := c.dec
	p := d.prop
	if !p.Array {
		return c.scalarOrVecAt(row)
	}
	var start, end uint64
	if p.Count > 0 {
		hi, lo := bits.Mul64(uint64(row), uint64(p.Count))
		if hi != 0 || lo > uint64(math.MaxInt)-uint64(p.Count) {
			return nil, false
		}
		start = lo
		end = start + uint64(p.Count)
	} else {
		start, end = c.arrOffsets[row], c.arrOffsets[row+1]
	}
	return c.arraySlice(int(start), int(end))
}

func (c *tableColumn) scalarOrVecAt(row int) (any, bool) {
	d := c.dec
	switch d.prop.Type {
	case "STRING":
		s := string(c.values[c.strOffsets[row]:c.strOffsets[row+1]])
		if sNo, ok := d.prop.NoData.(string); ok && s == sNo {
			v, has, _ := d.fallback()
			return v, has
		}
		return s, true
	case "BOOLEAN":
		v := (c.values[row>>3]>>(uint(row)&7))&1 == 1
		if bNo, ok := d.prop.NoData.(bool); ok && v == bNo {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return v, true
	case "ENUM":
		off := row * d.comp.size
		ev, _ := d.readEnumInt(c.values[off : off+d.comp.size])
		name := d.enumByVal[ev]
		if sNo, ok := d.prop.NoData.(string); ok && name == sNo {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return name, true
	default:
		elemBytes := d.dims * d.comp.size
		off := row * elemBytes
		v, ok := d.readNumericElement(c.values[off:off+elemBytes], 0)
		if !ok {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return v, true
	}
}

func (c *tableColumn) arraySlice(start, end int) (any, bool) {
	d := c.dec
	n := end - start
	switch d.prop.Type {
	case "STRING":
		out := make([]string, n)
		for i := range n {
			idx := start + i
			out[i] = string(c.values[c.strOffsets[idx]:c.strOffsets[idx+1]])
		}
		if matchesStringSliceNoData(out, d.prop.NoData) {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return out, true
	case "BOOLEAN":
		out := make([]bool, n)
		for i := range n {
			bit := start + i
			out[i] = (c.values[bit>>3]>>(uint(bit)&7))&1 == 1
		}
		if matchesBoolSliceNoData(out, d.prop.NoData) {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return out, true
	case "ENUM":
		out := make([]string, n)
		for i := range n {
			off := (start + i) * d.comp.size
			ev, _ := d.readEnumInt(c.values[off : off+d.comp.size])
			out[i] = d.enumByVal[ev]
		}
		if matchesStringSliceNoData(out, d.prop.NoData) {
			fv, has, _ := d.fallback()
			return fv, has
		}
		return out, true
	default:
		elemBytes := d.dims * d.comp.size
		raw := c.values[start*elemBytes : end*elemBytes]
		if d.matchesNumericArrayNoData(raw, n) {
			fv, has, _ := d.fallback()
			return fv, has
		}
		if d.dims == 1 {
			if d.comp.isFloat || d.prop.Normalized {
				out := make([]float64, n)
				for i := range n {
					x := d.readComponentFloat(raw[i*d.comp.size : (i+1)*d.comp.size])
					if d.hasXform {
						x = d.offsets[i] + d.scales[i]*x
					}
					out[i] = x
				}
				return out, true
			}
			if d.comp.signed {
				out := make([]int64, n)
				for i := range n {
					out[i] = d.readSigned(raw[i*d.comp.size : (i+1)*d.comp.size])
				}
				return out, true
			}
			out := make([]uint64, n)
			for i := range n {
				out[i] = d.readUnsigned(raw[i*d.comp.size : (i+1)*d.comp.size])
			}
			return out, true
		}
		if d.comp.isFloat || d.prop.Normalized {
			out := make([][]float64, n)
			for i := range n {
				vec := make([]float64, d.dims)
				for k := range d.dims {
					off := (i*d.dims + k) * d.comp.size
					x := d.readComponentFloat(raw[off : off+d.comp.size])
					if d.hasXform {
						x = d.offsets[i*d.dims+k] + d.scales[i*d.dims+k]*x
					}
					vec[k] = x
				}
				out[i] = vec
			}
			return out, true
		}
		if d.comp.signed {
			out := make([][]int64, n)
			for i := range n {
				vec := make([]int64, d.dims)
				for k := range d.dims {
					off := (i*d.dims + k) * d.comp.size
					vec[k] = d.readSigned(raw[off : off+d.comp.size])
				}
				out[i] = vec
			}
			return out, true
		}
		out := make([][]uint64, n)
		for i := range n {
			vec := make([]uint64, d.dims)
			for k := range d.dims {
				off := (i*d.dims + k) * d.comp.size
				vec[k] = d.readUnsigned(raw[off : off+d.comp.size])
			}
			out[i] = vec
		}
		return out, true
	}
}

// DecodePropertyTable validates and prepares a binary property table described
// by spec against s. Violations of o.MaxBytes return an error wrapping ErrTooLarge.
func (s *Schema) DecodePropertyTable(spec PropertyTableSpec, o *Options) (*PropertyTable, error) {
	if s == nil {
		return nil, fmt.Errorf("nt3dtiles3d: nil schema")
	}
	if spec.Count < 0 {
		return nil, fmt.Errorf("nt3dtiles3d: negative property table count %d", spec.Count)
	}
	if spec.Count > maxTableRows {
		return nil, fmt.Errorf("%w: property table of %d rows exceeds %d", ErrTooLarge, spec.Count, maxTableRows)
	}
	class, ok := s.Classes[spec.Class]
	if !ok {
		return nil, fmt.Errorf("nt3dtiles3d: property table references unknown class %q", nt3dtext.Printable(spec.Class, 64))
	}

	var budget int64 = int64(spec.Count) * 8
	for propName, col := range spec.Properties {
		if _, exists := class.Properties[propName]; !exists {
			return nil, fmt.Errorf("nt3dtiles3d: property table %q includes unknown property %q for class %q", nt3dtext.Printable(spec.Name, 64), nt3dtext.Printable(propName, 64), nt3dtext.Printable(spec.Class, 64))
		}
		budget += int64(len(col.Values)) + int64(len(col.ArrayOffsets)) + int64(len(col.StringOffsets))
		if budget > o.ByteLimit() {
			return nil, fmt.Errorf("%w: property table %q uses %d bytes", ErrTooLarge, nt3dtext.Printable(spec.Name, 64), budget)
		}
	}
	if budget > o.ByteLimit() {
		return nil, fmt.Errorf("%w: property table %q uses %d bytes", ErrTooLarge, nt3dtext.Printable(spec.Name, 64), budget)
	}

	columns := make(map[string]*tableColumn, len(class.Properties))
	var order []string
	for propName, prop := range class.Properties {
		colSpec, present := spec.Properties[propName]
		dec, err := s.compileDecoder(propName, prop, colSpec.Offset, colSpec.Scale)
		if err != nil {
			return nil, err
		}
		if !present {
			if prop.Required && !dec.hasDefault {
				return nil, fmt.Errorf("nt3dtiles3d: property table %q omits required property %q", nt3dtext.Printable(spec.Name, 64), nt3dtext.Printable(propName, 64))
			}
			if dec.hasDefault {
				columns[propName] = &tableColumn{dec: dec, constant: true, constVal: dec.defaultVal}
				order = append(order, propName)
			}
			continue
		}

		tc := &tableColumn{
			dec:    dec,
			values: bytes.Clone(colSpec.Values),
		}
		var totalElems uint64
		if prop.Array && prop.Count == 0 {
			if colSpec.ArrayOffsets == nil {
				return nil, fmt.Errorf("nt3dtiles3d: variable-length array property %q requires arrayOffsets", nt3dtext.Printable(propName, 64))
			}
			offs, err := decodeOffsetTable(colSpec.ArrayOffsets, colSpec.ArrayOffsetType, spec.Count, o.ByteLimit())
			if err != nil {
				return nil, fmt.Errorf("nt3dtiles3d: property %q arrayOffsets: %w", nt3dtext.Printable(propName, 64), err)
			}
			tc.arrOffsets = offs
			totalElems = offs[spec.Count]
		} else {
			if colSpec.ArrayOffsets != nil || colSpec.ArrayOffsetType != "" {
				return nil, fmt.Errorf("nt3dtiles3d: fixed-size property %q must not specify arrayOffsets", nt3dtext.Printable(propName, 64))
			}
			if prop.Array {
				n, ok := uMul(uint64(spec.Count), uint64(prop.Count))
				if !ok {
					return nil, fmt.Errorf("%w: property %q of %d rows by %d elements overflows", ErrTooLarge, nt3dtext.Printable(propName, 64), spec.Count, prop.Count)
				}
				totalElems = n
			} else {
				totalElems = uint64(spec.Count)
			}
		}

		switch prop.Type {
		case "STRING":
			if colSpec.StringOffsets == nil {
				return nil, fmt.Errorf("nt3dtiles3d: string property %q requires stringOffsets", nt3dtext.Printable(propName, 64))
			}
			if totalElems > maxTableRows {
				return nil, fmt.Errorf("%w: string property %q has %d strings", ErrTooLarge, nt3dtext.Printable(propName, 64), totalElems)
			}
			strOffs, err := decodeOffsetTable(colSpec.StringOffsets, colSpec.StringOffsetType, int(totalElems), o.ByteLimit())
			if err != nil {
				return nil, fmt.Errorf("nt3dtiles3d: property %q stringOffsets: %w", nt3dtext.Printable(propName, 64), err)
			}
			if strOffs[totalElems] > uint64(len(tc.values)) {
				return nil, fmt.Errorf("nt3dtiles3d: property %q stringOffsets end at %d past %d-byte values buffer", nt3dtext.Printable(propName, 64), strOffs[totalElems], len(tc.values))
			}
			tc.strOffsets = strOffs
		case "BOOLEAN":
			if colSpec.StringOffsets != nil || colSpec.StringOffsetType != "" {
				return nil, fmt.Errorf("nt3dtiles3d: boolean property %q must not specify stringOffsets", nt3dtext.Printable(propName, 64))
			}
			if totalElems > uint64(math.MaxInt) {
				return nil, fmt.Errorf("%w: boolean property %q has %d elements", ErrTooLarge, nt3dtext.Printable(propName, 64), totalElems)
			}
			needBytes := totalElems/8 + min(1, totalElems&7)
			if uint64(len(tc.values)) < needBytes {
				return nil, fmt.Errorf("nt3dtiles3d: boolean property %q values has %d bytes, need %d", nt3dtext.Printable(propName, 64), len(tc.values), needBytes)
			}
		case "ENUM":
			if colSpec.StringOffsets != nil || colSpec.StringOffsetType != "" {
				return nil, fmt.Errorf("nt3dtiles3d: enum property %q must not specify stringOffsets", nt3dtext.Printable(propName, 64))
			}
			needBytes, ok := uMul(totalElems, uint64(dec.comp.size))
			if !ok {
				return nil, fmt.Errorf("%w: enum property %q byte size overflows", ErrTooLarge, nt3dtext.Printable(propName, 64))
			}
			if uint64(len(tc.values)) < needBytes {
				return nil, fmt.Errorf("nt3dtiles3d: enum property %q values has %d bytes, need %d", nt3dtext.Printable(propName, 64), len(tc.values), needBytes)
			}
			for idx := uint64(0); idx < totalElems; idx++ {
				off := int(idx) * dec.comp.size
				ev, ok := dec.readEnumInt(tc.values[off : off+dec.comp.size])
				if !ok {
					return nil, fmt.Errorf("nt3dtiles3d: enum property %q value overflows int64", nt3dtext.Printable(propName, 64))
				}
				if _, exists := dec.enumByVal[ev]; !exists {
					return nil, fmt.Errorf("nt3dtiles3d: enum property %q contains unknown enum value %d", nt3dtext.Printable(propName, 64), ev)
				}
			}
		default:
			if colSpec.StringOffsets != nil || colSpec.StringOffsetType != "" {
				return nil, fmt.Errorf("nt3dtiles3d: numeric property %q must not specify stringOffsets", nt3dtext.Printable(propName, 64))
			}
			elemBytes := uint64(dec.dims * dec.comp.size)
			needBytes, ok := uMul(totalElems, elemBytes)
			if !ok {
				return nil, fmt.Errorf("%w: property %q byte size overflows", ErrTooLarge, nt3dtext.Printable(propName, 64))
			}
			if uint64(len(tc.values)) < needBytes {
				return nil, fmt.Errorf("nt3dtiles3d: numeric property %q values has %d bytes, need %d", nt3dtext.Printable(propName, 64), len(tc.values), needBytes)
			}
		}

		columns[propName] = tc
		order = append(order, propName)
	}

	return &PropertyTable{
		name:    nt3dtext.Printable(spec.Name, 256),
		class:   spec.Class,
		count:   spec.Count,
		order:   order,
		columns: columns,
	}, nil
}

func decodeOffsetTable(buf []byte, offsetType string, count int, maxBytes int64) ([]uint64, error) {
	if offsetType == "" {
		offsetType = "UINT32"
	}
	ci, ok := compInfos[offsetType]
	if !ok || !ci.offValid {
		return nil, fmt.Errorf("invalid offset type %q", nt3dtext.Printable(offsetType, 16))
	}
	need := int64(count+1) * int64(ci.size)
	if need > maxBytes {
		return nil, fmt.Errorf("%w: offset table needs %d bytes", ErrTooLarge, need)
	}
	if int64(len(buf)) < need {
		return nil, fmt.Errorf("offset buffer of %d bytes holds fewer than %d %s offsets", len(buf), count+1, offsetType)
	}
	out := make([]uint64, count+1)
	for i := range count + 1 {
		off := i * ci.size
		var v uint64
		switch ci.kind {
		case compUint8:
			v = uint64(buf[off])
		case compUint16:
			v = uint64(binary.LittleEndian.Uint16(buf[off:]))
		case compUint32:
			v = uint64(binary.LittleEndian.Uint32(buf[off:]))
		case compUint64:
			v = binary.LittleEndian.Uint64(buf[off:])
		}
		if i > 0 && v < out[i-1] {
			return nil, fmt.Errorf("non-monotonic offset at index %d (%d < %d)", i, v, out[i-1])
		}
		out[i] = v
	}
	return out, nil
}

func (d *PropertyDecoder) readSigned(b []byte) int64 {
	switch d.comp.kind {
	case compInt8:
		return int64(int8(b[0]))
	case compInt16:
		return int64(int16(binary.LittleEndian.Uint16(b)))
	case compInt32:
		return int64(int32(binary.LittleEndian.Uint32(b)))
	default:
		return int64(binary.LittleEndian.Uint64(b))
	}
}

func (d *PropertyDecoder) readUnsigned(b []byte) uint64 {
	switch d.comp.kind {
	case compUint8:
		return uint64(b[0])
	case compUint16:
		return uint64(binary.LittleEndian.Uint16(b))
	case compUint32:
		return uint64(binary.LittleEndian.Uint32(b))
	default:
		return binary.LittleEndian.Uint64(b)
	}
}

func (d *PropertyDecoder) readEnumInt(b []byte) (int64, bool) {
	if d.comp.signed {
		return d.readSigned(b), true
	}
	u := d.readUnsigned(b)
	if u > math.MaxInt64 {
		return 0, false
	}
	return int64(u), true
}

func (d *PropertyDecoder) readRawFloat(b []byte) float64 {
	if d.comp.kind == compFloat32 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b))
}

func (d *PropertyDecoder) readComponentFloat(b []byte) float64 {
	if d.comp.isFloat {
		return d.readRawFloat(b)
	}
	if d.comp.signed {
		return math.Max(float64(d.readSigned(b))/d.comp.normDiv, -1.0)
	}
	return float64(d.readUnsigned(b)) / d.comp.normDiv
}

func (d *PropertyDecoder) readNumericElement(raw []byte, xformBase int) (any, bool) {
	if d.matchesRawBytesNoData(raw) {
		return nil, false
	}
	if d.comp.isFloat || d.prop.Normalized {
		if d.dims == 1 {
			x := d.readComponentFloat(raw)
			if d.hasXform {
				x = d.offsets[xformBase] + d.scales[xformBase]*x
			}
			return x, true
		}
		out := make([]float64, d.dims)
		for k := range d.dims {
			off := k * d.comp.size
			x := d.readComponentFloat(raw[off : off+d.comp.size])
			if d.hasXform {
				x = d.offsets[xformBase+k] + d.scales[xformBase+k]*x
			}
			out[k] = x
		}
		return out, true
	}
	if d.comp.signed {
		if d.dims == 1 {
			return d.readSigned(raw), true
		}
		out := make([]int64, d.dims)
		for k := range d.dims {
			off := k * d.comp.size
			out[k] = d.readSigned(raw[off : off+d.comp.size])
		}
		return out, true
	}
	if d.dims == 1 {
		return d.readUnsigned(raw), true
	}
	out := make([]uint64, d.dims)
	for k := range d.dims {
		off := k * d.comp.size
		out[k] = d.readUnsigned(raw[off : off+d.comp.size])
	}
	return out, true
}

func (d *PropertyDecoder) matchesRawBytesNoData(raw []byte) bool {
	if d.prop.NoData == nil {
		return false
	}
	if d.dims == 1 {
		return d.componentMatchesNoData(raw, d.prop.NoData)
	}
	arr, ok := d.prop.NoData.([]any)
	if !ok || len(arr) != d.dims {
		return false
	}
	for k := range d.dims {
		off := k * d.comp.size
		if !d.componentMatchesNoData(raw[off:off+d.comp.size], arr[k]) {
			return false
		}
	}
	return true
}

func (d *PropertyDecoder) matchesNumericArrayNoData(raw []byte, n int) bool {
	arr, ok := d.prop.NoData.([]any)
	if !ok || len(arr) != n {
		return false
	}
	elemBytes := d.dims * d.comp.size
	for i := range n {
		elem := raw[i*elemBytes : (i+1)*elemBytes]
		if d.dims == 1 {
			if !d.componentMatchesNoData(elem, arr[i]) {
				return false
			}
			continue
		}
		sub, ok := arr[i].([]any)
		if !ok || len(sub) != d.dims {
			return false
		}
		for k := range d.dims {
			off := k * d.comp.size
			if !d.componentMatchesNoData(elem[off:off+d.comp.size], sub[k]) {
				return false
			}
		}
	}
	return true
}

func (d *PropertyDecoder) componentMatchesNoData(b []byte, want any) bool {
	if d.comp.isFloat {
		wf, ok := asFloat64(want)
		if !ok {
			return false
		}
		got := d.readRawFloat(b)
		if math.IsNaN(wf) {
			return math.IsNaN(got)
		}
		if d.comp.kind == compFloat32 {
			return float32(got) == float32(wf)
		}
		return got == wf
	}
	if d.comp.signed {
		wi, ok := asInt64(want)
		return ok && d.readSigned(b) == wi
	}
	wu, ok := asUint64(want)
	return ok && d.readUnsigned(b) == wu
}

func (d *PropertyDecoder) matchesFloatNoData(vals []float64) bool {
	if d.prop.NoData == nil {
		return false
	}
	if d.dims == 1 {
		wf, ok := asFloat64(d.prop.NoData)
		return ok && vals[0] == wf
	}
	arr, ok := d.prop.NoData.([]any)
	if !ok || len(arr) != d.dims {
		return false
	}
	for k := range d.dims {
		wf, ok := asFloat64(arr[k])
		if !ok || vals[k] != wf {
			return false
		}
	}
	return true
}

func matchesStringSliceNoData(got []string, noData any) bool {
	arr, ok := noData.([]any)
	if !ok || len(arr) != len(got) {
		return false
	}
	for i, item := range arr {
		s, ok := item.(string)
		if !ok || got[i] != s {
			return false
		}
	}
	return true
}

func matchesBoolSliceNoData(got []bool, noData any) bool {
	arr, ok := noData.([]any)
	if !ok || len(arr) != len(got) {
		return false
	}
	for i, item := range arr {
		b, ok := item.(bool)
		if !ok || got[i] != b {
			return false
		}
	}
	return true
}

func parseTransformNumbers(v any, isArray bool, count, dims int, fill float64) ([]float64, error) {
	total := dims
	if isArray {
		if count < 0 || count > maxTableRows {
			return nil, fmt.Errorf("%w: array count %d", ErrTooLarge, count)
		}
		if dims > 0 && count > maxTableRows/dims {
			return nil, fmt.Errorf("%w: offset/scale of %d elements exceeds %d", ErrTooLarge, count*dims, maxTableRows)
		}
		total *= count
	}
	if total < 0 {
		return nil, fmt.Errorf("%w: offset/scale size", ErrTooLarge)
	}
	out := make([]float64, total)
	for i := range out {
		out[i] = fill
	}
	if v == nil {
		return out, nil
	}
	if !isArray {
		if dims == 1 {
			f, ok := asFloat64(v)
			if !ok || !nt3dmath.IsFinite(f) {
				return nil, fmt.Errorf("expected finite number")
			}
			out[0] = f
			return out, nil
		}
		return parseFloatVec(v, dims)
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != count {
		return nil, fmt.Errorf("expected array of length %d", count)
	}
	for i := range count {
		if dims == 1 {
			f, ok := asFloat64(arr[i])
			if !ok || !nt3dmath.IsFinite(f) {
				return nil, fmt.Errorf("expected finite number at index %d", i)
			}
			out[i] = f
		} else {
			vec, err := parseFloatVec(arr[i], dims)
			if err != nil {
				return nil, err
			}
			copy(out[i*dims:(i+1)*dims], vec)
		}
	}
	return out, nil
}

func parseFloatVec(v any, dims int) ([]float64, error) {
	switch s := v.(type) {
	case []float64:
		if len(s) != dims {
			return nil, fmt.Errorf("expected %d numbers, got %d", dims, len(s))
		}
		out := make([]float64, dims)
		for i, f := range s {
			if !nt3dmath.IsFinite(f) {
				return nil, fmt.Errorf("non-finite number")
			}
			out[i] = f
		}
		return out, nil
	case []any:
		if len(s) != dims {
			return nil, fmt.Errorf("expected %d numbers, got %d", dims, len(s))
		}
		out := make([]float64, dims)
		for i, item := range s {
			f, ok := asFloat64(item)
			if !ok || !nt3dmath.IsFinite(f) {
				return nil, fmt.Errorf("expected finite number")
			}
			out[i] = f
		}
		return out, nil
	}
	return nil, fmt.Errorf("expected vector of %d numbers", dims)
}

func (d *PropertyDecoder) convertDefault(v any) (any, error) {
	if !d.prop.Array {
		return d.convertSingleDefault(v)
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("expected array default")
	}
	if d.prop.Count > 0 && len(arr) != d.prop.Count {
		return nil, fmt.Errorf("expected %d default items, got %d", d.prop.Count, len(arr))
	}
	switch d.prop.Type {
	case "STRING", "ENUM":
		out := make([]string, len(arr))
		for i, item := range arr {
			s, err := d.convertSingleStringDefault(item)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	case "BOOLEAN":
		out := make([]bool, len(arr))
		for i, item := range arr {
			b, ok := item.(bool)
			if !ok {
				return nil, fmt.Errorf("expected boolean default")
			}
			out[i] = b
		}
		return out, nil
	default:
		if d.dims == 1 {
			if d.comp.isFloat || d.prop.Normalized {
				out := make([]float64, len(arr))
				for i, item := range arr {
					f, ok := asFloat64(item)
					if !ok || !nt3dmath.IsFinite(f) {
						return nil, fmt.Errorf("expected finite number default")
					}
					out[i] = f
				}
				return out, nil
			}
			if d.comp.signed {
				out := make([]int64, len(arr))
				for i, item := range arr {
					n, ok := asInt64(item)
					if !ok {
						return nil, fmt.Errorf("expected integer default")
					}
					out[i] = n
				}
				return out, nil
			}
			out := make([]uint64, len(arr))
			for i, item := range arr {
				n, ok := asUint64(item)
				if !ok {
					return nil, fmt.Errorf("expected unsigned integer default")
				}
				out[i] = n
			}
			return out, nil
		}
		if d.comp.isFloat || d.prop.Normalized {
			out := make([][]float64, len(arr))
			for i, item := range arr {
				vec, err := parseFloatVec(item, d.dims)
				if err != nil {
					return nil, err
				}
				out[i] = vec
			}
			return out, nil
		}
		if d.comp.signed {
			out := make([][]int64, len(arr))
			for i, item := range arr {
				sub, ok := item.([]any)
				if !ok || len(sub) != d.dims {
					return nil, fmt.Errorf("expected integer vector default")
				}
				vec := make([]int64, d.dims)
				for k, sv := range sub {
					n, ok := asInt64(sv)
					if !ok {
						return nil, fmt.Errorf("expected integer default")
					}
					vec[k] = n
				}
				out[i] = vec
			}
			return out, nil
		}
		out := make([][]uint64, len(arr))
		for i, item := range arr {
			sub, ok := item.([]any)
			if !ok || len(sub) != d.dims {
				return nil, fmt.Errorf("expected unsigned vector default")
			}
			vec := make([]uint64, d.dims)
			for k, sv := range sub {
				n, ok := asUint64(sv)
				if !ok {
					return nil, fmt.Errorf("expected unsigned default")
				}
				vec[k] = n
			}
			out[i] = vec
		}
		return out, nil
	}
}

func (d *PropertyDecoder) convertSingleDefault(v any) (any, error) {
	switch d.prop.Type {
	case "STRING", "ENUM":
		return d.convertSingleStringDefault(v)
	case "BOOLEAN":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean")
		}
		return b, nil
	default:
		if d.dims == 1 {
			if d.comp.isFloat || d.prop.Normalized {
				f, ok := asFloat64(v)
				if !ok || !nt3dmath.IsFinite(f) {
					return nil, fmt.Errorf("expected finite float")
				}
				return f, nil
			}
			if d.comp.signed {
				n, ok := asInt64(v)
				if !ok {
					return nil, fmt.Errorf("expected signed integer")
				}
				return n, nil
			}
			n, ok := asUint64(v)
			if !ok {
				return nil, fmt.Errorf("expected unsigned integer")
			}
			return n, nil
		}
		if d.comp.isFloat || d.prop.Normalized {
			return parseFloatVec(v, d.dims)
		}
		sub, ok := v.([]any)
		if !ok || len(sub) != d.dims {
			return nil, fmt.Errorf("expected vector of %d integers", d.dims)
		}
		if d.comp.signed {
			vec := make([]int64, d.dims)
			for k, sv := range sub {
				n, ok := asInt64(sv)
				if !ok {
					return nil, fmt.Errorf("expected signed integer")
				}
				vec[k] = n
			}
			return vec, nil
		}
		vec := make([]uint64, d.dims)
		for k, sv := range sub {
			n, ok := asUint64(sv)
			if !ok {
				return nil, fmt.Errorf("expected unsigned integer")
			}
			vec[k] = n
		}
		return vec, nil
	}
}

func (d *PropertyDecoder) convertSingleStringDefault(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("expected string")
	}
	if d.prop.Type == "ENUM" {
		found := false
		for _, name := range d.enumByVal {
			if name == s {
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("default %q is not a declared enum name", nt3dtext.Printable(s, 64))
		}
	}
	return s, nil
}

func cloneMetadataValue(v any) any {
	switch s := v.(type) {
	case []float64:
		out := make([]float64, len(s))
		copy(out, s)
		return out
	case []int64:
		out := make([]int64, len(s))
		copy(out, s)
		return out
	case []uint64:
		out := make([]uint64, len(s))
		copy(out, s)
		return out
	case []string:
		out := make([]string, len(s))
		copy(out, s)
		return out
	case []bool:
		out := make([]bool, len(s))
		copy(out, s)
		return out
	case [][]float64:
		out := make([][]float64, len(s))
		for i, row := range s {
			c := make([]float64, len(row))
			copy(c, row)
			out[i] = c
		}
		return out
	case [][]int64:
		out := make([][]int64, len(s))
		for i, row := range s {
			c := make([]int64, len(row))
			copy(c, row)
			out[i] = c
		}
		return out
	case [][]uint64:
		out := make([][]uint64, len(s))
		for i, row := range s {
			c := make([]uint64, len(row))
			copy(c, row)
			out[i] = c
		}
		return out
	}
	return v
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int:
		return float64(n), true
	}
	return 0, false
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), true
		}
	case float64:
		if nt3dmath.IsFinite(n) && math.Trunc(n) == n && n >= math.MinInt64 && n <= float64(math.MaxInt64) {
			return int64(n), true
		}
	}
	return 0, false
}

func asUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case int64:
		if n >= 0 {
			return uint64(n), true
		}
	case int:
		if n >= 0 {
			return uint64(n), true
		}
	case float64:
		if nt3dmath.IsFinite(n) && n >= 0 && math.Trunc(n) == n && n <= float64(math.MaxUint64) {
			return uint64(n), true
		}
	}
	return 0, false
}
