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
	return s.setNodeInstanceStyle(id, "nt3d: base color requires a triangle mesh node", (*sceneGeometry).hasColorableMesh,
		func(g *sceneGeometry, deform *deformationState) *sceneGeometry {
			return s.setSceneGeometryBaseColor(g, deform, c)
		})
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
	return s.applyInstanceStyle(root, "base color",
		func(g *sceneGeometry, deform *deformationState) *sceneGeometry {
			return s.setSceneGeometryBaseColor(g, deform, c)
		})
}
