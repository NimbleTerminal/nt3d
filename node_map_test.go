// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// The four setters that replace one map of a node's material do the same
// thing, each to its own map: they change every stored geometry of the node
// that has the map, a plain node's one or each level of detail's, leave one
// that has none as it is, refuse a texture of the wrong kind and a node that
// has the map nowhere, and do nothing where the node already shows the map.
func TestNodeMapSettersReplaceTheMapWhereverTheNodeHasOne(t *testing.T) {
	gray := image.NewRGBA(image.Rect(0, 0, 2, 2))
	colorA, colorB := testTexture(t, color.RGBA{200, 10, 10, 255}), testTexture(t, color.RGBA{10, 200, 10, 255})
	normalA, err := NewNormalMap(gray)
	check(t, err)
	normalB, err := NewNormalMap(gray)
	check(t, err)
	ormA, err := NewORMMap(gray)
	check(t, err)
	ormB, err := NewORMMap(gray)
	check(t, err)
	mapped := func() Geometry {
		g := quad(1, 0, white, &Material{
			Shading:  ShadePBR,
			Texture:  colorA,
			Normal:   NormalStyle{Map: normalA},
			PBR:      PBRStyle{Roughness: .5, ORMMap: ormA},
			Emission: EmissionStyle{Map: colorA},
		}, false)
		g.UV = []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
		return g
	}
	plain := func() Geometry { return quad(1, 0, white, nil, false) }

	for name, m := range map[string]struct {
		set       func(*Scene, NodeID, *Texture) error
		of        func(*Material) *Texture
		next      *Texture
		wrongKind *Texture
	}{
		"SetNodeTexture":     {(*Scene).SetNodeTexture, func(m *Material) *Texture { return m.Texture }, colorB, normalB},
		"SetNodeNormalMap":   {(*Scene).SetNodeNormalMap, func(m *Material) *Texture { return m.Normal.Map }, normalB, ormB},
		"SetNodeORMMap":      {(*Scene).SetNodeORMMap, func(m *Material) *Texture { return m.PBR.ORMMap }, ormB, normalB},
		"SetNodeEmissiveMap": {(*Scene).SetNodeEmissiveMap, func(m *Material) *Texture { return m.Emission.Map }, colorB, ormB},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewScene()
			one, err := s.SetGeometry("one", mapped())
			check(t, err)
			bare, err := s.SetGeometry("bare", plain())
			check(t, err)
			tiers, err := s.Add(Root, "tiers")
			check(t, err)
			check(t, s.SetLOD(tiers, []LODLevel{
				{MaxDistance: 10, Geometry: mapped()},
				{MaxDistance: 20, Geometry: plain()},
				{MaxDistance: float32(math.Inf(1)), Geometry: mapped()},
			}))

			if err := m.set(s, one, m.wrongKind); err == nil {
				t.Error("a texture of the wrong kind was accepted")
			}
			if err := m.set(s, bare, m.next); err == nil {
				t.Error("a node without the map was given one")
			}
			if err := m.set(s, NodeID(1<<20), m.next); err == nil {
				t.Error("an unknown node was accepted")
			}

			check(t, m.set(s, one, m.next))
			if got := m.of(s.nodes[one].geometry.Material); got != m.next {
				t.Errorf("a plain node's map is %p, want the new one %p", got, m.next)
			}
			check(t, m.set(s, tiers, m.next))
			n := s.nodes[tiers]
			if m.of(n.lod[0].geometry.Material) != m.next || m.of(n.lod[2].geometry.Material) != m.next {
				t.Error("a level of detail that has the map kept its old one")
			}
			if n.lod[1].geometry.Material != nil {
				t.Error("a level of detail without the map was given a material")
			}
			if n.geometry != n.lod[0].geometry {
				t.Error("the node's geometry is no longer its first level's")
			}

			// The same map again changes nothing: not the scene's revision,
			// and not the geometry the node stores.
			before, stored := s.Revision(), s.nodes[one].geometry
			check(t, m.set(s, one, m.next))
			check(t, m.set(s, tiers, m.next))
			if s.Revision() != before || s.nodes[one].geometry != stored {
				t.Error("setting the map a node already shows changed the scene")
			}
		})
	}
}
