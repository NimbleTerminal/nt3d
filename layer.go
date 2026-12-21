// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"image/color"
	"slices"
)

const maxTextureLayers = 1 << 16

// LayerStyle scales a Material's map and PBR scalars and optionally overrides
// Geometry.Outline's width and color for one layer of a layered material
// (see Material.Layers and NewLayerTable).
//
// A zero scalar multiplier leaves the material's own scalar unchanged
// (multiplier 1), and zero OutlineWidth or OutlineColor inherits
// Geometry.Outline's Width or Color; set the corresponding No flag to disable
// that feature on this layer.
// PBR fields (OcclusionStrength, NoOcclusion, Roughness, NoRoughness,
// Metallic, NoMetallic) require Material.Shading == ShadePBR.
type LayerStyle struct {
	// NormalStrength multiplies Material.Normal.Strength (zero means 1).
	NormalStrength float32
	// NoNormal disables normal-map perturbation on this layer.
	NoNormal bool

	// OcclusionStrength multiplies Material.PBR.OcclusionStrength, 0..1
	// (zero means 1); requires ShadePBR.
	OcclusionStrength float32
	// NoOcclusion ignores ORMMap ambient occlusion on this layer; requires ShadePBR.
	NoOcclusion bool

	// Roughness multiplies Material.PBR.Roughness (>= 0; zero means 1,
	// clamped to 0..1 after ORMMap); requires ShadePBR.
	Roughness float32
	// NoRoughness forces roughness to the minimum mirror-smooth floor on
	// this layer; requires ShadePBR.
	NoRoughness bool

	// Metallic multiplies Material.PBR.Metallic (>= 0; zero means 1,
	// clamped to 0..1 after ORMMap); requires ShadePBR.
	Metallic float32
	// NoMetallic forces metallic to 0 (dielectric) on this layer; requires ShadePBR.
	NoMetallic bool

	// EmissionIntensity multiplies Material.Emission.Intensity (>= 0; zero means 1).
	EmissionIntensity float32
	// NoEmission disables surface emission on this layer.
	NoEmission bool

	// OutlineWidth overrides Geometry.Outline.Width for this layer, measured in
	// Geometry.Outline.Units (0..32 when PixelUnits, >= 0 when WorldUnits).
	// Zero inherits Geometry.Outline.Width; set NoOutline to disable outlines
	// on this layer.
	OutlineWidth float32
	// OutlineColor overrides Geometry.Outline.Color for this layer (RGB; alpha
	// is ignored, so color.RGBA{A: 255} is black while the zero value inherits
	// Geometry.Outline.Color).
	OutlineColor color.RGBA
	// NoOutline disables silhouette outlines and crease lines belonging to
	// this layer.
	NoOutline bool
}

// LayerTable is an immutable per-layer scalar and outline table for
// Material.Layers, indexed by Geometry.Layer. Because LayerTable is immutable
// and referenced by pointer, Material remains comparable by value and GPU
// renderers upload and cache the table once.
type LayerTable struct {
	layers          []LayerStyle
	packed          [][2][4]float32
	maxOutlineWidth float32
	usesPBR         bool
	id              uint64
}

func resolveLayerMul(v float32, off bool) float32 {
	if off {
		return 0
	}
	if v == 0 {
		return 1
	}
	return v
}

func packLayerOutlineWidth(s LayerStyle) float32 {
	if s.NoOutline {
		return 0
	}
	if s.OutlineWidth > 0 {
		return s.OutlineWidth
	}
	return -1
}

func packLayerOutlineColor(c color.RGBA) float32 {
	if c == (color.RGBA{}) {
		return -1
	}
	return float32(uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
}

// NewLayerTable validates and snapshots a per-layer scalar and outline table
// for Material.Layers, with one entry per layer.
func NewLayerTable(layers []LayerStyle) (*LayerTable, error) {
	if len(layers) == 0 {
		return nil, errors.New("nt3d: empty material layer table")
	}
	if len(layers) > maxTextureLayers {
		return nil, fmt.Errorf("nt3d: material layer table count %d exceeds %d", len(layers), maxTextureLayers)
	}
	packed := make([][2][4]float32, len(layers))
	usesPBR := false
	var maxOutlineWidth float32
	for i, s := range layers {
		if !validFloat(s.NormalStrength, s.OcclusionStrength, s.Roughness, s.Metallic, s.EmissionIntensity, s.OutlineWidth) {
			return nil, fmt.Errorf("nt3d: non-finite scalar in LayerStyle %d", i)
		}
		if s.OcclusionStrength < 0 || s.OcclusionStrength > 1 {
			return nil, fmt.Errorf("nt3d: LayerStyle %d occlusion strength must be 0..1", i)
		}
		if s.Roughness < 0 || s.Metallic < 0 || s.EmissionIntensity < 0 {
			return nil, fmt.Errorf("nt3d: LayerStyle %d roughness, metallic, and emission intensity must be nonnegative", i)
		}
		if s.OutlineWidth < 0 {
			return nil, fmt.Errorf("nt3d: LayerStyle %d outline width must be nonnegative", i)
		}
		if !s.NoOutline && s.OutlineWidth > maxOutlineWidth {
			maxOutlineWidth = s.OutlineWidth
		}
		if s.OcclusionStrength != 0 || s.NoOcclusion || s.Roughness != 0 || s.NoRoughness || s.Metallic != 0 || s.NoMetallic {
			usesPBR = true
		}
		packed[i][0] = [4]float32{
			resolveLayerMul(s.NormalStrength, s.NoNormal),
			resolveLayerMul(s.OcclusionStrength, s.NoOcclusion),
			resolveLayerMul(s.Roughness, s.NoRoughness),
			resolveLayerMul(s.Metallic, s.NoMetallic),
		}
		packed[i][1] = [4]float32{
			resolveLayerMul(s.EmissionIntensity, s.NoEmission),
			packLayerOutlineWidth(s),
			packLayerOutlineColor(s.OutlineColor),
			0,
		}
	}
	return &LayerTable{
		layers:          slices.Clone(layers),
		packed:          packed,
		maxOutlineWidth: maxOutlineWidth,
		usesPBR:         usesPBR,
		id:              nextRevision.Add(1),
	}, nil
}

// Len returns the number of layer entries in t, or 0 when t is nil.
func (t *LayerTable) Len() int {
	if t == nil {
		return 0
	}
	return len(t.layers)
}

// Layers returns a detached copy of t's per-layer scalar entries, or nil when t is nil.
func (t *LayerTable) Layers() []LayerStyle {
	if t == nil {
		return nil
	}
	return slices.Clone(t.layers)
}

func (t *LayerTable) valid() bool {
	return t != nil && len(t.layers) > 0 && len(t.packed) == len(t.layers) && t.id != 0
}

func (t *LayerTable) factors(layer int) (normalMul, occMul, roughMul, metalMul, emitMul float32) {
	if t == nil || len(t.packed) == 0 {
		return 1, 1, 1, 1, 1
	}
	layer = max(0, min(layer, len(t.packed)-1))
	p := &t.packed[layer]
	return p[0][0], p[0][1], p[0][2], p[0][3], p[1][0]
}

func (t *LayerTable) resolveOutline(base OutlineStyle, layer int) OutlineStyle {
	if t == nil || len(t.layers) == 0 {
		return base
	}
	layer = max(0, min(layer, len(t.layers)-1))
	s := t.layers[layer]
	out := base
	if s.NoOutline {
		out.Width = 0
	} else if s.OutlineWidth > 0 {
		out.Width = s.OutlineWidth
	}
	if s.OutlineColor != (color.RGBA{}) {
		out.Color = s.OutlineColor
	}
	return out
}

func (m *Material) resolveOutline(base OutlineStyle, layer int) OutlineStyle {
	if m == nil || m.Layers == nil {
		return base
	}
	return m.Layers.resolveOutline(base, layer)
}

func validateLayerOutline(o OutlineStyle, m *Material) error {
	if o.Units == PixelUnits && m != nil && m.Layers != nil && m.Layers.maxOutlineWidth > 32 {
		return errors.New("nt3d: outline width must be 0..32 pixels")
	}
	return nil
}

// materialLayerInfo validates that all multi-layer maps and any LayerTable on m
// agree on a single layer count, and reports both that count (>= 1) and whether
// m uses the layered GPU binding path.
func materialLayerInfo(m *Material) (count int, layered bool, err error) {
	if m == nil {
		return 1, false, nil
	}
	mapLayers := 0
	hasExternal := false
	for _, tex := range []*Texture{m.Texture, m.Normal.Map, m.PBR.ORMMap, m.Emission.Map} {
		if tex == nil {
			continue
		}
		if tex.external.Load() != nil {
			hasExternal = true
		}
		n := tex.Layers()
		if n > 1 {
			if mapLayers == 0 {
				mapLayers = n
			} else if mapLayers != n {
				return 0, false, fmt.Errorf("nt3d: material maps have mismatched layer counts (%d and %d)", mapLayers, n)
			}
		}
	}
	if m.Layers != nil {
		if !m.Layers.valid() {
			return 0, false, errors.New("nt3d: invalid material layer table; use NewLayerTable")
		}
		if m.Layers.usesPBR && m.Shading != ShadePBR {
			return 0, false, errors.New("nt3d: material Layers sets PBR scalars but its Shading is not ShadePBR")
		}
		tn := m.Layers.Len()
		if mapLayers > 1 && tn != mapLayers {
			return 0, false, fmt.Errorf("nt3d: material layer table has %d entries for %d texture layers", tn, mapLayers)
		}
		count = max(1, max(mapLayers, tn))
		layered = true
	} else if mapLayers > 1 {
		count = mapLayers
		layered = true
	} else {
		count = 1
		layered = false
	}
	if layered && hasExternal {
		return 0, false, fmt.Errorf("%w: external textures cannot be combined with layered materials", ErrExternalTexture)
	}
	return count, layered, nil
}

func (m *Material) layerCount() int {
	n, _, err := materialLayerInfo(m)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func (m *Material) layered() bool {
	_, layered, err := materialLayerInfo(m)
	return err == nil && layered
}

func vertexLayer(layers []uint16, idx uint32) int {
	if int(idx) < len(layers) {
		return int(layers[idx])
	}
	return 0
}

func maxVertexLayer(layers []uint16) uint16 {
	var hi uint16
	for _, l := range layers {
		if l > hi {
			hi = l
		}
	}
	return hi
}
