// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
)

func (sg *sceneGeometry) hasColorableMesh() bool {
	if sg == nil || sg.indexCount(&sg.Geometry) == 0 {
		return false
	}
	return sg.Material == nil || !sg.Material.holdout()
}

func (s *Scene) setSceneGeometryBaseColor(old *sceneGeometry, deform *deformationState, c color.RGBA) *sceneGeometry {
	if !old.hasColorableMesh() {
		return nil
	}
	if m := old.Material; m != nil && m.BaseColor == c || m == nil && c == (color.RGBA{}) {
		return nil
	}
	g := s.editNodeGeometryMaterial(old, deform)
	g.Material.BaseColor = c
	return g
}

// SetNodeBaseColor sets the per-instance base sRGB color multiplier (and on an
// AlphaTransparent material scales opacity by c.A / 255) of a triangle mesh
// node (including all non-holdout triangle tiers of a LOD node) without
// re-encoding or re-uploading GPU mesh buffers, detaching SharedGeometry
// instancing, or needing CPU mesh slices after GPUSession.SetReleaseCPU.
//
// As with Material.BaseColor, the zero color.RGBA{} leaves vertex and texture
// colors unchanged; use color.RGBA{R: 255, G: 255, B: 255, A: alpha} to fade an
// AlphaTransparent node down to A == 0, or color.RGBA{A: 255} for opaque black.
func (s *Scene) SetNodeBaseColor(id NodeID, c color.RGBA) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.geometry == nil {
		return fmt.Errorf("nt3d: base color requires a triangle mesh node")
	}
	if len(n.lod) > 0 {
		anyMesh, changed := false, false
		for i := range n.lod {
			lg := n.lod[i].geometry
			if !lg.hasColorableMesh() {
				continue
			}
			anyMesh = true
			if g := s.setSceneGeometryBaseColor(lg, nil, c); g != nil {
				n.lod[i].geometry = g
				changed = true
			}
		}
		if !anyMesh {
			return fmt.Errorf("nt3d: base color requires a triangle mesh node")
		}
		if changed {
			n.geometry = n.lod[0].geometry
			s.changed(false, false)
		}
		return nil
	}
	if !n.geometry.hasColorableMesh() {
		return fmt.Errorf("nt3d: base color requires a triangle mesh node")
	}
	if g := s.setSceneGeometryBaseColor(n.geometry, n.deformation, c); g != nil {
		n.geometry = g
		s.changed(false, false)
	}
	return nil
}

// NodeBaseColor returns the BaseColor set on id's material, or the zero
// color.RGBA{} when none is set.
func (s *Scene) NodeBaseColor(id NodeID) (color.RGBA, error) {
	n, ok := s.nodes[id]
	if !ok {
		return color.RGBA{}, fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.geometry == nil || n.geometry.Material == nil {
		return color.RGBA{}, nil
	}
	return n.geometry.Material.BaseColor, nil
}

// ApplyBaseColor sets c on every non-holdout triangle mesh in root's subtree
// (including LOD tiers), root included, preserving uploaded GPU mesh buffers
// and SharedGeometry instancing. Like every Apply method it remembers nothing,
// so a mesh added afterwards keeps its own BaseColor.
func (s *Scene) ApplyBaseColor(root NodeID, c color.RGBA) error {
	if s.nodes[root] == nil {
		return fmt.Errorf("nt3d: unknown base color root %d", root)
	}
	changed := false
	s.dirtyStack = append(s.dirtyStack[:0], root)
	for len(s.dirtyStack) > 0 {
		id := s.dirtyStack[len(s.dirtyStack)-1]
		s.dirtyStack = s.dirtyStack[:len(s.dirtyStack)-1]
		n := s.nodes[id]
		s.dirtyStack = append(s.dirtyStack, n.Children...)
		if len(n.lod) > 0 {
			for i := range n.lod {
				if g := s.setSceneGeometryBaseColor(n.lod[i].geometry, nil, c); g != nil {
					n.lod[i].geometry = g
					changed = true
				}
			}
			n.geometry = n.lod[0].geometry
			continue
		}
		if g := s.setSceneGeometryBaseColor(n.geometry, n.deformation, c); g != nil {
			n.geometry = g
			changed = true
		}
	}
	if changed {
		s.changed(false, false)
	}
	return nil
}
