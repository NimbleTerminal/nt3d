// Copyright (c) 2026 Neomantra Corp.

package nt3dgltf

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"math/bits"
	"net/url"
	"strings"

	"github.com/qmuntal/gltf"

	nt3dtext "nimbleterminal.dev/nt3d/internal/text"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
	nt3dmetadata "nimbleterminal.dev/nt3d/tiles3d/metadata"
)

const (
	extMeshFeatures       = "EXT_mesh_features"
	extStructuralMetadata = "EXT_structural_metadata"
	maxMetadataTables     = 4096
)

type docStructuralMeta struct {
	schema     *nt3dmetadata.Schema
	tables     []*nt3dmetadata.PropertyTable
	textures   []compiledPropTexture
	attributes []compiledPropAttribute
}

type compiledPropTexture struct {
	name  string
	class string
	props []compiledTexProp
}

type compiledTexProp struct {
	name     string
	sampler  featureTexSampler
	mapping  textureMapping
	channels []int
	dec      *nt3dmetadata.PropertyDecoder
}

type compiledPropAttribute struct {
	name  string
	class string
	props []compiledAttrProp
}

type compiledAttrProp struct {
	name      string
	attribute string
	dec       *nt3dmetadata.PropertyDecoder
}

type featureTexSampler struct {
	img          image.Image
	bounds       image.Rectangle
	w, h         int
	wrapS, wrapT gltf.WrappingMode
}

func (s featureTexSampler) texel(u, v float32) [4]byte {
	if s.img == nil || s.w <= 0 || s.h <= 0 {
		return [4]byte{}
	}
	su := wrapTexCoord(float64(u), s.wrapS)
	sv := wrapTexCoord(float64(v), s.wrapT)
	x := min(s.w-1, max(0, int(math.Floor(su*float64(s.w)))))
	y := min(s.h-1, max(0, int(math.Floor(sv*float64(s.h)))))
	px := nrgbaPixel(s.img, s.bounds, x, y)
	return [4]byte{px.R, px.G, px.B, px.A}
}

func wrapTexCoord(t float64, mode gltf.WrappingMode) float64 {
	if !math.IsInf(t, 0) && !math.IsNaN(t) {
		switch mode {
		case gltf.WrapClampToEdge:
			return max(0, min(1, t))
		case gltf.WrapMirroredRepeat:
			fl := math.Floor(t)
			frac := t - fl
			if int64(fl)&1 != 0 {
				return 1 - frac
			}
			return frac
		default:
			return t - math.Floor(t)
		}
	}
	return 0
}

func (d *gltfDecoder) makeFeatureTexSampler(texIdx int) (featureTexSampler, error) {
	if texIdx < 0 || texIdx >= len(d.doc.Textures) || d.doc.Textures[texIdx] == nil {
		return featureTexSampler{}, fmt.Errorf("nt3dmesh: metadata texture index %d out of range", texIdx)
	}
	img, err := d.loadImage(texIdx)
	if err != nil {
		return featureTexSampler{}, fmt.Errorf("nt3dmesh: metadata texture %d: %w", texIdx, err)
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return featureTexSampler{}, fmt.Errorf("nt3dmesh: empty metadata texture %d", texIdx)
	}
	wrapS, wrapT := gltf.WrapRepeat, gltf.WrapRepeat
	if sIdx := d.doc.Textures[texIdx].Sampler; sIdx != nil && *sIdx >= 0 && *sIdx < len(d.doc.Samplers) && d.doc.Samplers[*sIdx] != nil {
		sam := d.doc.Samplers[*sIdx]
		if sam.WrapS != 0 {
			wrapS = sam.WrapS
		}
		if sam.WrapT != 0 {
			wrapT = sam.WrapT
		}
	}
	return featureTexSampler{img: img, bounds: b, w: b.Dx(), h: b.Dy(), wrapS: wrapS, wrapT: wrapT}, nil
}

type rawDocStructuralMeta struct {
	Schema             json.RawMessage        `json:"schema"`
	SchemaURI          *string                `json:"schemaUri"`
	PropertyTables     []rawPropertyTable     `json:"propertyTables"`
	PropertyTextures   []rawPropertyTexture   `json:"propertyTextures"`
	PropertyAttributes []rawPropertyAttribute `json:"propertyAttributes"`
}

type rawPropertyTable struct {
	Name       string                         `json:"name"`
	Class      string                         `json:"class"`
	Count      *int                           `json:"count"`
	Properties map[string]rawTablePropertyRef `json:"properties"`
}

type rawTablePropertyRef struct {
	Values           *int   `json:"values"`
	ArrayOffsets     *int   `json:"arrayOffsets"`
	StringOffsets    *int   `json:"stringOffsets"`
	ArrayOffsetType  string `json:"arrayOffsetType"`
	StringOffsetType string `json:"stringOffsetType"`
	Offset           any    `json:"offset"`
	Scale            any    `json:"scale"`
	Max              any    `json:"max"`
	Min              any    `json:"min"`
}

type rawPropertyTexture struct {
	Name       string                           `json:"name"`
	Class      string                           `json:"class"`
	Properties map[string]rawTexturePropertyRef `json:"properties"`
}

type rawTexturePropertyRef struct {
	Index      *int            `json:"index"`
	TexCoord   int             `json:"texCoord"`
	Channels   []int           `json:"channels"`
	Offset     any             `json:"offset"`
	Scale      any             `json:"scale"`
	Extensions gltf.Extensions `json:"extensions"`
}

type rawPropertyAttribute struct {
	Name       string                             `json:"name"`
	Class      string                             `json:"class"`
	Properties map[string]rawAttributePropertyRef `json:"properties"`
}

type rawAttributePropertyRef struct {
	Attribute string `json:"attribute"`
	Offset    any    `json:"offset"`
	Scale     any    `json:"scale"`
}

func (d *gltfDecoder) decodeStructuralMetadata() error {
	var raw rawDocStructuralMeta
	ok, err := decodeExtension(d.doc.Extensions, extStructuralMetadata, &raw)
	if err != nil || !ok {
		return err
	}
	hasInline := len(raw.Schema) > 0 && string(raw.Schema) != "null"
	hasURI := raw.SchemaURI != nil
	if hasInline && hasURI {
		return fmt.Errorf("nt3dmesh: %s defines both schema and schemaUri", extStructuralMetadata)
	}
	if len(raw.PropertyTables) > maxMetadataTables || len(raw.PropertyTextures) > maxMetadataTables || len(raw.PropertyAttributes) > maxMetadataTables {
		return fmt.Errorf("%w: %s exceeds %d tables", nt3dmesh.ErrTooComplex, extStructuralMetadata, maxMetadataTables)
	}

	var schema *nt3dmetadata.Schema
	tilesOpts := &nt3dmetadata.Options{MaxBytes: d.o.ByteLimit()}
	switch {
	case hasInline:
		schema, err = nt3dmetadata.ParseSchema(raw.Schema, tilesOpts)
		if err != nil {
			if errors.Is(err, nt3dmetadata.ErrTooLarge) {
				return fmt.Errorf("%w: %v", nt3dmesh.ErrTooLarge, err)
			}
			return fmt.Errorf("nt3dmesh: %s: %w", extStructuralMetadata, err)
		}
	case hasURI:
		schemaBytes, err := d.readSchemaURI(*raw.SchemaURI)
		if err != nil {
			return err
		}
		schema, err = nt3dmetadata.ParseSchema(schemaBytes, tilesOpts)
		if err != nil {
			if errors.Is(err, nt3dmetadata.ErrTooLarge) {
				return fmt.Errorf("%w: %v", nt3dmesh.ErrTooLarge, err)
			}
			return fmt.Errorf("nt3dmesh: %s: %w", extStructuralMetadata, err)
		}
	default:
		if len(raw.PropertyTables) > 0 || len(raw.PropertyTextures) > 0 || len(raw.PropertyAttributes) > 0 {
			return fmt.Errorf("nt3dmesh: %s requires schema or schemaUri when tables, textures, or attributes are present", extStructuralMetadata)
		}
		return nil
	}

	meta := &docStructuralMeta{schema: schema}

	for ti, rt := range raw.PropertyTables {
		if rt.Count == nil || *rt.Count < 0 {
			return fmt.Errorf("nt3dmesh: %s propertyTables[%d] requires nonnegative count", extStructuralMetadata, ti)
		}
		cols := make(map[string]nt3dmetadata.PropertyTableColumn, len(rt.Properties))
		for propName, rp := range rt.Properties {
			if rp.Values == nil {
				return fmt.Errorf("nt3dmesh: %s propertyTables[%d].%s requires values bufferView", extStructuralMetadata, ti, propName)
			}
			vals, err := d.metadataBufferView(*rp.Values, "propertyTable values")
			if err != nil {
				return err
			}
			var arrOffs, strOffs []byte
			if rp.ArrayOffsets != nil {
				if arrOffs, err = d.metadataBufferView(*rp.ArrayOffsets, "propertyTable arrayOffsets"); err != nil {
					return err
				}
			}
			if rp.StringOffsets != nil {
				if strOffs, err = d.metadataBufferView(*rp.StringOffsets, "propertyTable stringOffsets"); err != nil {
					return err
				}
			}
			cols[propName] = nt3dmetadata.PropertyTableColumn{
				Values:           vals,
				ArrayOffsets:     arrOffs,
				StringOffsets:    strOffs,
				ArrayOffsetType:  rp.ArrayOffsetType,
				StringOffsetType: rp.StringOffsetType,
				Offset:           rp.Offset,
				Scale:            rp.Scale,
				Max:              rp.Max,
				Min:              rp.Min,
			}
		}
		tbl, err := schema.DecodePropertyTable(nt3dmetadata.PropertyTableSpec{
			Name:       rt.Name,
			Class:      rt.Class,
			Count:      *rt.Count,
			Properties: cols,
		}, tilesOpts)
		if err != nil {
			if errors.Is(err, nt3dmetadata.ErrTooLarge) {
				return fmt.Errorf("%w: %v", nt3dmesh.ErrTooLarge, err)
			}
			return fmt.Errorf("nt3dmesh: %s propertyTables[%d]: %w", extStructuralMetadata, ti, err)
		}
		if err := d.files.bytes.Take(int64(*rt.Count)*8, "glTF propertyTable"); err != nil {
			return err
		}
		meta.tables = append(meta.tables, tbl)
	}

	for ti, ptex := range raw.PropertyTextures {
		class, ok := schema.Classes[ptex.Class]
		if !ok {
			return fmt.Errorf("nt3dmesh: %s propertyTextures[%d] names unknown class %q", extStructuralMetadata, ti, ptex.Class)
		}
		ct := compiledPropTexture{name: ptex.Name, class: ptex.Class}
		for propName, tp := range ptex.Properties {
			if tp.Index == nil {
				return fmt.Errorf("nt3dmesh: %s propertyTextures[%d].%s requires texture index", extStructuralMetadata, ti, propName)
			}
			dec, err := schema.PreparePropertyDecoder(ptex.Class, propName, tp.Offset, tp.Scale)
			if err != nil {
				return fmt.Errorf("nt3dmesh: %s propertyTextures[%d].%s: %w", extStructuralMetadata, ti, propName, err)
			}
			prop := class.Properties[propName]
			if prop.Array || prop.Type == "STRING" {
				return fmt.Errorf("nt3dmesh: %s propertyTextures[%d].%s does not support array or STRING properties", extStructuralMetadata, ti, propName)
			}
			channels := tp.Channels
			if len(channels) == 0 {
				channels = []int{0}
			}
			if err := validateChannels(channels); err != nil {
				return fmt.Errorf("nt3dmesh: %s propertyTextures[%d].%s: %w", extStructuralMetadata, ti, propName, err)
			}
			needCh := max(1, dec.ComponentSize()*max(1, dec.Components()))
			if prop.Type == "BOOLEAN" {
				needCh = 1
			}
			if len(channels) < needCh {
				return fmt.Errorf("nt3dmesh: %s propertyTextures[%d].%s provides %d channels, need %d", extStructuralMetadata, ti, propName, len(channels), needCh)
			}
			mapping, err := readMapping(tp.TexCoord, tp.Extensions)
			if err != nil {
				return err
			}
			sam, err := d.makeFeatureTexSampler(*tp.Index)
			if err != nil {
				return err
			}
			ct.props = append(ct.props, compiledTexProp{
				name:     propName,
				sampler:  sam,
				mapping:  mapping,
				channels: append([]int(nil), channels...),
				dec:      dec,
			})
		}
		meta.textures = append(meta.textures, ct)
	}

	for ai, pattr := range raw.PropertyAttributes {
		class, ok := schema.Classes[pattr.Class]
		if !ok {
			return fmt.Errorf("nt3dmesh: %s propertyAttributes[%d] names unknown class %q", extStructuralMetadata, ai, pattr.Class)
		}
		ca := compiledPropAttribute{name: pattr.Name, class: pattr.Class}
		for propName, ap := range pattr.Properties {
			if ap.Attribute == "" {
				return fmt.Errorf("nt3dmesh: %s propertyAttributes[%d].%s requires attribute name", extStructuralMetadata, ai, propName)
			}
			dec, err := schema.PreparePropertyDecoder(pattr.Class, propName, ap.Offset, ap.Scale)
			if err != nil {
				return fmt.Errorf("nt3dmesh: %s propertyAttributes[%d].%s: %w", extStructuralMetadata, ai, propName, err)
			}
			prop := class.Properties[propName]
			if prop.Array || prop.Type == "STRING" || prop.Type == "BOOLEAN" || prop.Type == "ENUM" {
				return fmt.Errorf("nt3dmesh: %s propertyAttributes[%d].%s requires a non-array numeric property", extStructuralMetadata, ai, propName)
			}
			ca.props = append(ca.props, compiledAttrProp{
				name:      propName,
				attribute: ap.Attribute,
				dec:       dec,
			})
		}
		meta.attributes = append(meta.attributes, ca)
	}

	d.docMeta = meta
	return nil
}

func validateChannels(channels []int) error {
	if len(channels) == 0 || len(channels) > 8 {
		return fmt.Errorf("invalid channels length %d", len(channels))
	}
	for _, ch := range channels {
		if ch < 0 || ch > 3 {
			return fmt.Errorf("channel %d outside 0..3", ch)
		}
	}
	return nil
}

func (d *gltfDecoder) readSchemaURI(rawURI string) ([]byte, error) {
	if strings.HasPrefix(rawURI, "data:") {
		comma := strings.IndexByte(rawURI, ',')
		if comma < 0 {
			return nil, fmt.Errorf("nt3dmesh: invalid data schemaUri")
		}
		header, body := rawURI[:comma], rawURI[comma+1:]
		if strings.HasSuffix(header, ";base64") {
			data, err := base64.StdEncoding.DecodeString(body)
			if err != nil {
				return nil, fmt.Errorf("nt3dmesh: schemaUri base64: %w", err)
			}
			if err := d.files.bytes.Take(int64(len(data)), "glTF schema"); err != nil {
				return nil, err
			}
			return data, nil
		}
		if err := d.files.bytes.Take(int64(len(body)), "glTF schema"); err != nil {
			return nil, err
		}
		return []byte(body), nil
	}
	name := strings.ReplaceAll(rawURI, `\`, "/")
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	if name == "" {
		return nil, fmt.Errorf("nt3dmesh: empty schemaUri")
	}
	data, err := d.files.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("nt3dmesh: schemaUri %q: %w", nt3dtext.Redact(name), err)
	}
	return data, nil
}

func (d *gltfDecoder) metadataBufferView(idx int, what string) ([]byte, error) {
	if idx < 0 || idx >= len(d.doc.BufferViews) || d.doc.BufferViews[idx] == nil {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d out of range", what, idx)
	}
	bv := d.doc.BufferViews[idx]
	if bv.ByteStride != 0 {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d must not define byteStride", what, idx)
	}
	if bv.Buffer < 0 || int(bv.Buffer) >= len(d.doc.Buffers) || d.doc.Buffers[bv.Buffer] == nil {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d names invalid buffer %d", what, idx, bv.Buffer)
	}
	if bv.ByteOffset < 0 || bv.ByteLength < 0 {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d has a negative extent", what, idx)
	}
	buf := d.doc.Buffers[bv.Buffer].Data
	start := uint64(bv.ByteOffset)
	length := uint64(bv.ByteLength)
	if start > uint64(len(buf)) || length > uint64(len(buf))-start {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d (%d..+%d) exceeds %d-byte buffer", what, idx, bv.ByteOffset, bv.ByteLength, len(buf))
	}
	return buf[start : start+length], nil
}

type rawPrimMeshFeatures struct {
	FeatureIDs []rawFeatureIDDef `json:"featureIds"`
}

type rawFeatureIDDef struct {
	FeatureCount  *int                   `json:"featureCount"`
	NullFeatureID *int64                 `json:"nullFeatureId"`
	Label         string                 `json:"label"`
	Attribute     *int                   `json:"attribute"`
	Texture       *rawFeatureTextureInfo `json:"texture"`
	PropertyTable *int                   `json:"propertyTable"`
}

type rawFeatureTextureInfo struct {
	Index      *int            `json:"index"`
	TexCoord   int             `json:"texCoord"`
	Channels   []int           `json:"channels"`
	Extensions gltf.Extensions `json:"extensions"`
}

type rawPrimStructuralMeta struct {
	PropertyTextures   []int `json:"propertyTextures"`
	PropertyAttributes []int `json:"propertyAttributes"`
}

type evalFeatureSet struct {
	info     nt3dmesh.FeatureSet
	byAttr   []int64 // non-nil when Attribute != nil
	byTex    bool
	sampler  featureTexSampler
	texUV    [][2]float32
	channels []int
}

type evalPropTex struct {
	class string
	props []evalPropTexItem
}

type evalPropTexItem struct {
	name     string
	sampler  featureTexSampler
	uv       [][2]float32
	channels []int
	dec      *nt3dmetadata.PropertyDecoder
}

type evalPropAttr struct {
	class string
	props []evalPropAttrItem
}

type evalPropAttrItem struct {
	name   string
	values [][]float64 // [vertexIdx][componentIdx] raw values
	norm   bool
	dec    *nt3dmetadata.PropertyDecoder
}

func (d *gltfDecoder) compilePrimitiveFeatures(name string, p *gltf.Primitive, positions [][3]float32, world mat4) (*nt3dmesh.PrimitiveFeatureSource, error) {
	var rawMF rawPrimMeshFeatures
	hasMF, err := decodeExtension(p.Extensions, extMeshFeatures, &rawMF)
	if err != nil {
		return nil, err
	}
	var rawSM rawPrimStructuralMeta
	hasSM, err := decodeExtension(p.Extensions, extStructuralMetadata, &rawSM)
	if err != nil {
		return nil, err
	}
	if (!hasMF || len(rawMF.FeatureIDs) == 0) && (!hasSM || (len(rawSM.PropertyTextures) == 0 && len(rawSM.PropertyAttributes) == 0)) {
		return nil, nil
	}
	if len(rawMF.FeatureIDs) > 256 || len(rawSM.PropertyTextures) > 256 || len(rawSM.PropertyAttributes) > 256 {
		return nil, fmt.Errorf("%w: glTF %s has too many feature definitions", nt3dmesh.ErrTooComplex, name)
	}

	uvCache := map[textureMapping][][2]float32{}
	loadTransformedUV := func(mapping textureMapping) ([][2]float32, error) {
		if cached, ok := uvCache[mapping]; ok {
			return cached, nil
		}
		attrName := fmt.Sprintf("TEXCOORD_%d", mapping.coord)
		accIdx, ok := p.Attributes[attrName]
		if !ok {
			return nil, fmt.Errorf("nt3dmesh: glTF %s metadata texture requires %s", name, attrName)
		}
		acc, err := d.accessor(accIdx, attrName)
		if err != nil {
			return nil, err
		}
		uv, err := d.readTexCoords(acc)
		if err != nil || len(uv) != len(positions) {
			return nil, fmt.Errorf("nt3dmesh: glTF %s invalid %s", name, attrName)
		}
		for i, v := range uv {
			uv[i], err = mapping.apply(v)
			if err != nil {
				return nil, err
			}
		}
		uvCache[mapping] = uv
		return uv, nil
	}

	var sets []nt3dmesh.FeatureSet
	var evalSets []evalFeatureSet
	needPositions := false

	for fi, rf := range rawMF.FeatureIDs {
		if rf.FeatureCount == nil || *rf.FeatureCount < 1 {
			return nil, fmt.Errorf("nt3dmesh: glTF %s %s.featureIds[%d] requires featureCount >= 1", name, extMeshFeatures, fi)
		}
		if rf.Attribute != nil && rf.Texture != nil {
			return nil, fmt.Errorf("nt3dmesh: glTF %s %s.featureIds[%d] specifies both attribute and texture", name, extMeshFeatures, fi)
		}
		nullID := int64(-1)
		if rf.NullFeatureID != nil {
			if *rf.NullFeatureID < 0 {
				return nil, fmt.Errorf("nt3dmesh: glTF %s %s.featureIds[%d] negative nullFeatureId", name, extMeshFeatures, fi)
			}
			nullID = *rf.NullFeatureID
		}
		ptIdx := -1
		if rf.PropertyTable != nil {
			if d.docMeta == nil || *rf.PropertyTable < 0 || *rf.PropertyTable >= len(d.docMeta.tables) {
				return nil, fmt.Errorf("nt3dmesh: glTF %s %s.featureIds[%d] propertyTable %d out of range", name, extMeshFeatures, fi, *rf.PropertyTable)
			}
			if d.docMeta.tables[*rf.PropertyTable].Count() < *rf.FeatureCount {
				return nil, fmt.Errorf("nt3dmesh: glTF %s %s.featureIds[%d] featureCount %d exceeds propertyTable count %d", name, extMeshFeatures, fi, *rf.FeatureCount, d.docMeta.tables[*rf.PropertyTable].Count())
			}
			ptIdx = *rf.PropertyTable
		}

		info := nt3dmesh.FeatureSet{
			FeatureCount:  *rf.FeatureCount,
			NullFeatureID: nullID,
			Label:         rf.Label,
			PropertyTable: ptIdx,
		}
		es := evalFeatureSet{info: info}

		switch {
		case rf.Attribute != nil:
			if *rf.Attribute < 0 {
				return nil, fmt.Errorf("nt3dmesh: glTF %s negative feature attribute %d", name, *rf.Attribute)
			}
			attrKey := fmt.Sprintf("_FEATURE_ID_%d", *rf.Attribute)
			accIdx, ok := p.Attributes[attrKey]
			if !ok {
				return nil, fmt.Errorf("nt3dmesh: glTF %s missing attribute %s", name, attrKey)
			}
			acc, err := d.accessor(accIdx, attrKey)
			if err != nil {
				return nil, err
			}
			ids, err := d.readFeatureIDAccessor(acc, len(positions), attrKey)
			if err != nil {
				return nil, err
			}
			es.byAttr = ids
			needPositions = true
		case rf.Texture != nil:
			if p.Mode == gltf.PrimitivePoints || p.Mode == gltf.PrimitiveLines || p.Mode == gltf.PrimitiveLineLoop || p.Mode == gltf.PrimitiveLineStrip {
				// Still allow sampling at vertex UV if TEXCOORD exists.
			}
			if rf.Texture.Index == nil {
				return nil, fmt.Errorf("nt3dmesh: glTF %s featureIds[%d].texture requires index", name, fi)
			}
			channels := rf.Texture.Channels
			if len(channels) == 0 {
				channels = []int{0}
			}
			if err := validateChannels(channels); err != nil || len(channels) > 4 {
				return nil, fmt.Errorf("nt3dmesh: glTF %s featureIds[%d].texture invalid channels", name, fi)
			}
			mapping, err := readMapping(rf.Texture.TexCoord, rf.Texture.Extensions)
			if err != nil {
				return nil, err
			}
			uv, err := loadTransformedUV(mapping)
			if err != nil {
				return nil, err
			}
			sam, err := d.makeFeatureTexSampler(*rf.Texture.Index)
			if err != nil {
				return nil, err
			}
			es.byTex = true
			es.sampler = sam
			es.texUV = uv
			es.channels = append([]int(nil), channels...)
			needPositions = true
		default:
			// Implicit feature ID: glTF vertex index 0..len(positions)-1.
			needPositions = true
		}

		sets = append(sets, info)
		evalSets = append(evalSets, es)
	}

	var evalTexs []evalPropTex
	var evalAttrs []evalPropAttr
	if hasSM {
		if (len(rawSM.PropertyTextures) > 0 || len(rawSM.PropertyAttributes) > 0) && d.docMeta == nil {
			return nil, fmt.Errorf("nt3dmesh: glTF %s primitive %s requires document %s", name, extStructuralMetadata, extStructuralMetadata)
		}
		for _, ptIdx := range rawSM.PropertyTextures {
			if ptIdx < 0 || ptIdx >= len(d.docMeta.textures) {
				return nil, fmt.Errorf("nt3dmesh: glTF %s propertyTexture index %d out of range", name, ptIdx)
			}
			src := d.docMeta.textures[ptIdx]
			et := evalPropTex{class: src.class}
			for _, prop := range src.props {
				uv, err := loadTransformedUV(prop.mapping)
				if err != nil {
					return nil, err
				}
				et.props = append(et.props, evalPropTexItem{
					name:     prop.name,
					sampler:  prop.sampler,
					uv:       uv,
					channels: prop.channels,
					dec:      prop.dec,
				})
			}
			evalTexs = append(evalTexs, et)
			needPositions = true
		}
		for _, paIdx := range rawSM.PropertyAttributes {
			if paIdx < 0 || paIdx >= len(d.docMeta.attributes) {
				return nil, fmt.Errorf("nt3dmesh: glTF %s propertyAttribute index %d out of range", name, paIdx)
			}
			src := d.docMeta.attributes[paIdx]
			ea := evalPropAttr{class: src.class}
			for _, prop := range src.props {
				accIdx, ok := p.Attributes[prop.attribute]
				if !ok {
					return nil, fmt.Errorf("nt3dmesh: glTF %s missing property attribute %s", name, prop.attribute)
				}
				acc, err := d.accessor(accIdx, prop.attribute)
				if err != nil {
					return nil, err
				}
				vals, err := d.readNumericPropertyAccessor(acc, len(positions), prop.dec.Components(), prop.attribute)
				if err != nil {
					return nil, err
				}
				ea.props = append(ea.props, evalPropAttrItem{
					name:   prop.name,
					values: vals,
					norm:   false, // readNumericPropertyAccessor returns raw unnormalized numbers
					dec:    prop.dec,
				})
			}
			evalAttrs = append(evalAttrs, ea)
			needPositions = true
		}
	}

	var placed [][3]float32
	if needPositions {
		placed = make([][3]float32, len(positions))
		for i, pos := range positions {
			pt := point32(world, pos)
			placed[i] = [3]float32{pt.X, pt.Y, pt.Z}
		}
	}

	evalFn := func(meta *nt3dmesh.StructuralMetadata, v [3]uint32, w [3]float32, hasBary bool) nt3dmesh.PickedMetadata {
		nearest := v[0]
		if hasBary {
			if w[1] >= w[0] && w[1] >= w[2] {
				nearest = v[1]
			} else if w[2] > w[0] && w[2] > w[1] {
				nearest = v[2]
			}
		}

		var out nt3dmesh.PickedMetadata
		for si, es := range evalSets {
			var fid int64
			switch {
			case es.byAttr != nil:
				if int(nearest) >= len(es.byAttr) {
					continue
				}
				fid = es.byAttr[nearest]
			case es.byTex:
				if int(max(v[0], v[1], v[2])) >= len(es.texUV) {
					continue
				}
				u := w[0]*es.texUV[v[0]][0] + w[1]*es.texUV[v[1]][0] + w[2]*es.texUV[v[2]][0]
				vv := w[0]*es.texUV[v[0]][1] + w[1]*es.texUV[v[1]][1] + w[2]*es.texUV[v[2]][1]
				px := es.sampler.texel(u, vv)
				for k, ch := range es.channels {
					fid |= int64(px[ch]) << (8 * k)
				}
			default:
				fid = int64(nearest)
			}
			if es.info.NullFeatureID >= 0 && fid == es.info.NullFeatureID {
				continue
			}
			if fid < 0 || fid >= int64(es.info.FeatureCount) {
				continue
			}
			pf := nt3dmesh.PickedFeature{
				Set:           si,
				ID:            int(fid),
				Label:         es.info.Label,
				PropertyTable: es.info.PropertyTable,
			}
			if es.info.PropertyTable >= 0 && es.info.PropertyTable < len(meta.PropertyTables) {
				pf.Entity = meta.PropertyTables[es.info.PropertyTable].Entity(int(fid))
			}
			out.Features = append(out.Features, pf)
		}

		for _, et := range evalTexs {
			props := make(map[string]any, len(et.props))
			for _, item := range et.props {
				if int(max(v[0], v[1], v[2])) >= len(item.uv) {
					continue
				}
				u := w[0]*item.uv[v[0]][0] + w[1]*item.uv[v[1]][0] + w[2]*item.uv[v[2]][0]
				vv := w[0]*item.uv[v[0]][1] + w[1]*item.uv[v[1]][1] + w[2]*item.uv[v[2]][1]
				px := item.sampler.texel(u, vv)
				var raw [8]byte
				for k, ch := range item.channels {
					raw[k] = px[ch]
				}
				if val, ok, err := item.dec.DecodeBytes(raw[:len(item.channels)]); err == nil && ok {
					props[item.name] = val
				}
			}
			out.PropertyTextures = append(out.PropertyTextures, &nt3dmetadata.Entity{Class: et.class, Properties: props})
		}

		for _, ea := range evalAttrs {
			props := make(map[string]any, len(ea.props))
			for _, item := range ea.props {
				if int(max(v[0], v[1], v[2])) >= len(item.values) {
					continue
				}
				pDef := item.dec.Property()
				isContinuous := pDef.ComponentType == "FLOAT32" || pDef.ComponentType == "FLOAT64" || pDef.Normalized
				var sample []float64
				if hasBary && isContinuous {
					// Check if any corner hits raw noData first; if so, use nearest corner without blurring noData.
					_, ok0, _ := item.dec.DecodeFloats(item.values[v[0]], false)
					_, ok1, _ := item.dec.DecodeFloats(item.values[v[1]], false)
					_, ok2, _ := item.dec.DecodeFloats(item.values[v[2]], false)
					if ok0 && ok1 && ok2 {
						dims := item.dec.Components()
						sample = make([]float64, dims)
						for c := range dims {
							sample[c] = float64(w[0])*item.values[v[0]][c] + float64(w[1])*item.values[v[1]][c] + float64(w[2])*item.values[v[2]][c]
						}
					}
				}
				if sample == nil {
					sample = item.values[nearest]
				}
				if val, ok, err := item.dec.DecodeFloats(sample, false); err == nil && ok {
					props[item.name] = val
				}
			}
			out.PropertyAttributes = append(out.PropertyAttributes, &nt3dmetadata.Entity{Class: ea.class, Properties: props})
		}

		return out
	}

	return &nt3dmesh.PrimitiveFeatureSource{
		Sets:       sets,
		Positions:  placed,
		EvalVertex: evalFn,
	}, nil
}

func (d *gltfDecoder) readFeatureIDAccessor(a *gltf.Accessor, vertexCount int, what string) ([]int64, error) {
	if a.Type != gltf.AccessorScalar || a.Normalized {
		return nil, fmt.Errorf("nt3dmesh: glTF %s must be an unnormalized SCALAR accessor", what)
	}
	if a.Count != vertexCount {
		return nil, fmt.Errorf("nt3dmesh: glTF %s count %d != vertex count %d", what, a.Count, vertexCount)
	}
	raw, err := d.readRawAccessorMatrix(a, 1, what)
	if err != nil {
		return nil, err
	}
	out := make([]int64, vertexCount)
	for i, row := range raw {
		f := row[0]
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < 0 || f > float64(math.MaxInt64) {
			return nil, fmt.Errorf("nt3dmesh: glTF %s element %d (%v) is not a nonnegative integer", what, i, f)
		}
		out[i] = int64(f)
	}
	return out, nil
}

func (d *gltfDecoder) readNumericPropertyAccessor(a *gltf.Accessor, vertexCount, wantDims int, what string) ([][]float64, error) {
	if a.Count != vertexCount {
		return nil, fmt.Errorf("nt3dmesh: glTF %s count %d != vertex count %d", what, a.Count, vertexCount)
	}
	gotDims := accessorDims(a.Type)
	if gotDims != wantDims {
		return nil, fmt.Errorf("nt3dmesh: glTF %s type %v has %d components, schema wants %d", what, a.Type, gotDims, wantDims)
	}
	return d.readRawAccessorMatrix(a, wantDims, what)
}

func accessorDims(t gltf.AccessorType) int {
	switch t {
	case gltf.AccessorScalar:
		return 1
	case gltf.AccessorVec2:
		return 2
	case gltf.AccessorVec3:
		return 3
	case gltf.AccessorVec4, gltf.AccessorMat2:
		return 4
	case gltf.AccessorMat3:
		return 9
	case gltf.AccessorMat4:
		return 16
	}
	return 0
}

func (d *gltfDecoder) readRawAccessorMatrix(a *gltf.Accessor, dims int, what string) ([][]float64, error) {
	compBytes := 0
	switch a.ComponentType {
	case gltf.ComponentByte, gltf.ComponentUbyte:
		compBytes = 1
	case gltf.ComponentShort, gltf.ComponentUshort:
		compBytes = 2
	case gltf.ComponentUint, gltf.ComponentFloat:
		compBytes = 4
	default:
		return nil, fmt.Errorf("nt3dmesh: glTF %s unsupported componentType %v", what, a.ComponentType)
	}

	if a.Count < 0 {
		return nil, fmt.Errorf("nt3dmesh: glTF %s has negative count %d", what, a.Count)
	}
	elemSize := dims * compBytes
	out := make([][]float64, a.Count)
	flat := make([]float64, a.Count*dims)
	for i := range a.Count {
		out[i] = flat[i*dims : (i+1)*dims]
	}
	if a.BufferView != nil {
		bvIdx := *a.BufferView
		if bvIdx < 0 || bvIdx >= len(d.doc.BufferViews) || d.doc.BufferViews[bvIdx] == nil {
			return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d out of range", what, bvIdx)
		}
		bv := d.doc.BufferViews[bvIdx]
		if bv.Buffer < 0 || int(bv.Buffer) >= len(d.doc.Buffers) || d.doc.Buffers[bv.Buffer] == nil {
			return nil, fmt.Errorf("nt3dmesh: glTF %s invalid buffer %d", what, bv.Buffer)
		}
		if bv.ByteOffset < 0 || bv.ByteLength < 0 || bv.ByteStride < 0 || a.ByteOffset < 0 {
			return nil, fmt.Errorf("nt3dmesh: glTF %s has a negative extent", what)
		}
		buf := d.doc.Buffers[bv.Buffer].Data
		stride := bv.ByteStride
		if stride == 0 {
			stride = elemSize
		}
		if stride < elemSize {
			return nil, fmt.Errorf("nt3dmesh: glTF %s byteStride %d < element size %d", what, stride, elemSize)
		}
		bvStart := uint64(bv.ByteOffset)
		bvLen := uint64(bv.ByteLength)
		if bvStart > uint64(len(buf)) || bvLen > uint64(len(buf))-bvStart {
			return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d exceeds buffer bounds", what, bvIdx)
		}
		if uint64(a.ByteOffset) > bvLen {
			return nil, fmt.Errorf("nt3dmesh: glTF %s accessor exceeds bufferView bounds", what)
		}
		base := bvStart + uint64(a.ByteOffset)
		bvEnd := bvStart + bvLen
		if a.Count > 0 {
			hi, span := bits.Mul64(uint64(a.Count-1), uint64(stride))
			if hi != 0 || span > bvEnd-base || uint64(elemSize) > bvEnd-base-span {
				return nil, fmt.Errorf("nt3dmesh: glTF %s accessor exceeds bufferView bounds", what)
			}
		}
		for i := range a.Count {
			off := int(base) + i*stride
			row := out[i]
			for c := range dims {
				co := off + c*compBytes
				switch a.ComponentType {
				case gltf.ComponentByte:
					row[c] = float64(int8(buf[co]))
				case gltf.ComponentUbyte:
					row[c] = float64(buf[co])
				case gltf.ComponentShort:
					row[c] = float64(int16(binary.LittleEndian.Uint16(buf[co:])))
				case gltf.ComponentUshort:
					row[c] = float64(binary.LittleEndian.Uint16(buf[co:]))
				case gltf.ComponentUint:
					row[c] = float64(binary.LittleEndian.Uint32(buf[co:]))
				case gltf.ComponentFloat:
					row[c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[co:])))
				}
			}
		}
	}
	if err := d.applySparse(a, dims, compBytes, out, what); err != nil {
		return nil, err
	}
	return out, nil
}

// applySparse writes a.Sparse over the base values. A sparse-only accessor has
// no buffer view, so the base is zeros. An index that is out of range or not
// strictly increasing is an error.
func (d *gltfDecoder) applySparse(a *gltf.Accessor, dims, compBytes int, out [][]float64, what string) error {
	sp := a.Sparse
	if sp == nil {
		return nil
	}
	if sp.Count < 0 || a.Count < 0 || sp.Count > a.Count {
		return fmt.Errorf("nt3dmesh: glTF %s sparse count %d exceeds accessor count %d", what, sp.Count, a.Count)
	}
	if sp.Count == 0 {
		return nil
	}
	idxBytes := 0
	switch sp.Indices.ComponentType {
	case gltf.ComponentUbyte:
		idxBytes = 1
	case gltf.ComponentUshort:
		idxBytes = 2
	case gltf.ComponentUint:
		idxBytes = 4
	default:
		return fmt.Errorf("nt3dmesh: glTF %s sparse indices componentType %v is not an unsigned integer", what, sp.Indices.ComponentType)
	}
	indices, err := d.sparseBytes(sp.Indices.BufferView, sp.Indices.ByteOffset, sp.Count, idxBytes, what+" sparse indices")
	if err != nil {
		return err
	}
	values, err := d.sparseBytes(sp.Values.BufferView, sp.Values.ByteOffset, sp.Count, dims*compBytes, what+" sparse values")
	if err != nil {
		return err
	}
	prev := -1
	for i := range sp.Count {
		var index int
		switch idxBytes {
		case 1:
			index = int(indices[i])
		case 2:
			index = int(binary.LittleEndian.Uint16(indices[i*2:]))
		default:
			u := binary.LittleEndian.Uint32(indices[i*4:])
			if uint64(u) > uint64(math.MaxInt) {
				return fmt.Errorf("nt3dmesh: glTF %s sparse index %d is out of range", what, u)
			}
			index = int(u)
		}
		if index >= a.Count || index <= prev {
			return fmt.Errorf("nt3dmesh: glTF %s sparse index %d is out of range or not strictly increasing", what, index)
		}
		prev = index
		row := out[index]
		base := i * dims * compBytes
		for c := range dims {
			co := base + c*compBytes
			switch a.ComponentType {
			case gltf.ComponentByte:
				row[c] = float64(int8(values[co]))
			case gltf.ComponentUbyte:
				row[c] = float64(values[co])
			case gltf.ComponentShort:
				row[c] = float64(int16(binary.LittleEndian.Uint16(values[co:])))
			case gltf.ComponentUshort:
				row[c] = float64(binary.LittleEndian.Uint16(values[co:]))
			case gltf.ComponentUint:
				row[c] = float64(binary.LittleEndian.Uint32(values[co:]))
			case gltf.ComponentFloat:
				row[c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(values[co:])))
			default:
				return fmt.Errorf("nt3dmesh: glTF %s sparse values componentType %v", what, a.ComponentType)
			}
		}
	}
	return nil
}

// sparseBytes returns count tightly packed elements of stride bytes from a
// buffer view. The view must not set byteStride.
func (d *gltfDecoder) sparseBytes(view, byteOffset, count, stride int, what string) ([]byte, error) {
	if d.doc == nil || view < 0 || view >= len(d.doc.BufferViews) || d.doc.BufferViews[view] == nil {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d out of range", what, view)
	}
	bv := d.doc.BufferViews[view]
	if bv.ByteStride != 0 {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d must not define byteStride", what, view)
	}
	if bv.Buffer < 0 || int(bv.Buffer) >= len(d.doc.Buffers) || d.doc.Buffers[bv.Buffer] == nil {
		return nil, fmt.Errorf("nt3dmesh: glTF %s invalid buffer %d", what, bv.Buffer)
	}
	if count < 0 || stride <= 0 || byteOffset < 0 || bv.ByteOffset < 0 || bv.ByteLength < 0 {
		return nil, fmt.Errorf("nt3dmesh: glTF %s has a negative extent", what)
	}
	hi, n := bits.Mul64(uint64(count), uint64(stride))
	if hi != 0 {
		return nil, fmt.Errorf("%w: glTF %s", nt3dmesh.ErrTooLarge, what)
	}
	buf := d.doc.Buffers[bv.Buffer].Data
	bvStart := uint64(bv.ByteOffset)
	bvLen := uint64(bv.ByteLength)
	if bvStart > uint64(len(buf)) || bvLen > uint64(len(buf))-bvStart {
		return nil, fmt.Errorf("nt3dmesh: glTF %s bufferView %d exceeds buffer bounds", what, view)
	}
	if uint64(byteOffset) > bvLen || n > bvLen-uint64(byteOffset) {
		return nil, fmt.Errorf("nt3dmesh: glTF %s exceeds bufferView bounds", what)
	}
	start := bvStart + uint64(byteOffset)
	return buf[start : start+n], nil
}

func (d *gltfDecoder) setAssetNodeFeature(nodeIdx int, fb *nt3dmesh.PieceFeatureBinding) {
	if fb == nil {
		return
	}
	if len(d.assetFeatures) <= nodeIdx {
		grown := make([]*nt3dmesh.PieceFeatureBinding, nodeIdx+1)
		copy(grown, d.assetFeatures)
		d.assetFeatures = grown
	}
	cp := *fb
	d.assetFeatures[nodeIdx] = &cp
}

func (d *gltfDecoder) finishStructuralMetadata() {
	anyObj := false
	for _, b := range d.objectFeatures {
		if b != nil {
			anyObj = true
			break
		}
	}
	anyAsset := false
	for _, b := range d.assetFeatures {
		if b != nil {
			anyAsset = true
			break
		}
	}
	if d.docMeta == nil && !anyObj && !anyAsset {
		return
	}
	var schema *nt3dmetadata.Schema
	var tables []*nt3dmetadata.PropertyTable
	if d.docMeta != nil {
		schema = d.docMeta.schema
		tables = d.docMeta.tables
	}
	var objs []*nt3dmesh.PieceFeatureBinding
	if anyObj {
		objs = make([]*nt3dmesh.PieceFeatureBinding, len(d.m.Objects))
		copy(objs, d.objectFeatures)
	}
	var nodes []*nt3dmesh.PieceFeatureBinding
	if anyAsset && d.m.Asset != nil {
		nodes = make([]*nt3dmesh.PieceFeatureBinding, len(d.m.Asset.Nodes))
		copy(nodes, d.assetFeatures)
	}
	d.m.Structural = nt3dmesh.NewStructuralMetadata(schema, tables, objs, nodes)
}
