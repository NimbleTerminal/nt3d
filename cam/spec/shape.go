// Copyright (c) 2026 Neomantra Corp.

package nt3dcamspec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// checkShape reports the first place where data has not the shape of t, the
// type it is about to be decoded into, by the rules of the JSON Schema. The
// decoder of encoding/json is lenient where a document should not be: it fills
// or cuts a list to an array's length, leaves a missing or null field zero,
// takes the last of a field given twice, and overlooks case in names.
//
// A field is required unless its tag says omitempty. A value of the wrong kind
// is passed over, for the decoder to report.
func checkShape(data []byte, t reflect.Type) error {
	w := shapeWalker{
		dec:    json.NewDecoder(bytes.NewReader(data)),
		fields: map[reflect.Type][]shapeField{},
	}
	if err := w.value(t, false); err != nil {
		return err
	}
	return nil
}

// shapeError says what is wrong, and at which place in the document.
type shapeError struct{ at, what string }

func (e *shapeError) Error() string {
	if e.at == "" {
		return "nt3dcamspec: " + e.what
	}
	return "nt3dcamspec: " + strings.TrimPrefix(e.at, ".") + ": " + e.what
}

func (e *shapeError) under(parent string) *shapeError {
	e.at = parent + e.at
	return e
}

type shapeField struct {
	name     string
	typ      reflect.Type
	required bool
	emptyOK  bool // An empty list is the same as none.
}

// shapeWalker reads a document's tokens beside the types they are for.
type shapeWalker struct {
	dec    *json.Decoder
	fields map[reflect.Type][]shapeField
}

func (w shapeWalker) value(t reflect.Type, emptyOK bool) *shapeError {
	tok, err := w.dec.Token()
	if err != nil {
		return &shapeError{what: err.Error()}
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch tok {
	case nil:
		return &shapeError{what: "null, want a value"}
	case json.Delim('['):
		return w.list(t, emptyOK)
	case json.Delim('{'):
		return w.object(t)
	}
	return nil
}

// list reads a list's values and its closing bracket.
func (w shapeWalker) list(t reflect.Type, emptyOK bool) *shapeError {
	switch { // The types that are written as a list or as something else.
	case t == reflect.TypeFor[EaseSpec]():
		t = reflect.TypeFor[[4]float64]()
	case t == reflect.TypeFor[TimingSpec]():
		t = reflect.TypeFor[[]TimingSegmentSpec]()
	case t.Kind() == reflect.Float64: // lens.near and lens.far.
		t = reflect.TypeFor[[]ScalarKey]()
	}
	if t.Kind() != reflect.Array && t.Kind() != reflect.Slice {
		return w.skip()
	}
	n := 0
	for ; w.dec.More(); n++ {
		if err := w.value(t.Elem(), false); err != nil {
			return err.under("[" + strconv.Itoa(n) + "]")
		}
	}
	if t.Kind() == reflect.Array && n != t.Len() {
		return &shapeError{what: fmt.Sprintf("%d numbers, want %d", n, t.Len())}
	}
	if n == 0 && !emptyOK {
		return &shapeError{what: "an empty list"}
	}
	return w.end()
}

// object reads an object's fields and its closing brace.
func (w shapeWalker) object(t reflect.Type) *shapeError {
	if t.Kind() != reflect.Struct {
		return w.skip()
	}
	fields := w.fieldsOf(t)
	seen := make([]bool, len(fields))
	for w.dec.More() {
		tok, err := w.dec.Token()
		if err != nil {
			return &shapeError{what: err.Error()}
		}
		name, _ := tok.(string)
		i := 0
		for i < len(fields) && fields[i].name != name {
			i++
		}
		if i == len(fields) {
			return &shapeError{what: fmt.Sprintf("unknown field %q", name)}
		}
		if seen[i] {
			return &shapeError{what: fmt.Sprintf("field %q is there twice", name)}
		}
		seen[i] = true
		if err := w.value(fields[i].typ, fields[i].emptyOK); err != nil {
			return err.under("." + name)
		}
	}
	for i, f := range fields {
		if f.required && !seen[i] {
			return &shapeError{what: fmt.Sprintf("missing required field %q", f.name)}
		}
	}
	return w.end()
}

// skip reads to the end of the list or object just opened.
func (w shapeWalker) skip() *shapeError {
	for depth := 1; depth > 0; {
		tok, err := w.dec.Token()
		if err != nil {
			return &shapeError{what: err.Error()}
		}
		switch tok {
		case json.Delim('['), json.Delim('{'):
			depth++
		case json.Delim(']'), json.Delim('}'):
			depth--
		}
	}
	return nil
}

// end reads the bracket or brace that closes what was just read.
func (w shapeWalker) end() *shapeError {
	if _, err := w.dec.Token(); err != nil {
		return &shapeError{what: err.Error()}
	}
	return nil
}

func (w shapeWalker) fieldsOf(t reflect.Type) []shapeField {
	if fields, ok := w.fields[t]; ok {
		return fields
	}
	fields := make([]shapeField, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		fields = append(fields, shapeField{
			name:     name,
			typ:      f.Type,
			required: options != "omitempty",
			emptyOK:  name == "roll" || name == "markers",
		})
	}
	w.fields[t] = fields
	return fields
}
