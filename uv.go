// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
)

// UVStyle shifts and scales a mesh's primary texture coordinates (Geometry.UV)
// per instance: U' = U*ScaleU + OffsetU, V' = V*ScaleV + OffsetV, where a zero
// ScaleU or ScaleV means 1. The zero value leaves coordinates unchanged.
//
// It applies wherever Geometry.UV is sampled: Texture, PBR.ORMMap,
// Emission.Map, MaterialShader's input UV, and Normal.Map when
// Geometry.NormalUV is empty (independent Geometry.NormalUV and
// Geometry.LightMapUV keep their own coordinates). Because it travels in the
// per-instance uniform record, Scene.SetNodeUV, Scene.ApplyUV, and
// Scene.ApplyMaterial update it without re-encoding or re-uploading GPU mesh
// buffers, detaching SharedGeometry instancing, or needing CPU mesh slices
// after GPUSession.SetReleaseCPU.
type UVStyle struct {
	OffsetU, OffsetV float32
	ScaleU, ScaleV   float32
}

func (u UVStyle) scale() (float32, float32) {
	su, sv := u.ScaleU, u.ScaleV
	if su == 0 {
		su = 1
	}
	if sv == 0 {
		sv = 1
	}
	return su, sv
}

func (u UVStyle) apply(coord UV) UV {
	if u == (UVStyle{}) {
		return coord
	}
	su, sv := u.scale()
	return UV{U: coord.U*su + u.OffsetU, V: coord.V*sv + u.OffsetV}
}

func (u UVStyle) validate() error {
	if !validFloat(u.OffsetU, u.OffsetV, u.ScaleU, u.ScaleV) {
		return errors.New("nt3d: non-finite UV offset or scale")
	}
	return nil
}

func materialUV(m *Material, coord UV) UV {
	if m == nil || m.UV == (UVStyle{}) {
		return coord
	}
	return m.UV.apply(coord)
}

// uvParams packs (scaleU - 1, scaleV - 1, offsetU, offsetV) for the GPU
// Instance record so a zero-initialized vec4 is the identity transform.
func uvParams(m *Material) [4]float32 {
	if m == nil || m.UV == (UVStyle{}) {
		return [4]float32{}
	}
	su, sv := m.UV.scale()
	return [4]float32{su - 1, sv - 1, m.UV.OffsetU, m.UV.OffsetV}
}

func (sg *sceneGeometry) hasMappedMeshUV() bool {
	if sg == nil || sg.indexCount(&sg.Geometry) == 0 || !mapped(sg.Geometry) {
		return false
	}
	if sg.Material != nil && sg.Material.holdout() {
		return false
	}
	if len(sg.UV) > 0 || !sg.cpuReleased() {
		return len(sg.UV) == len(sg.Vertices) && len(sg.Vertices) > 0
	}
	return sg.cpu.hasUV
}

func (s *Scene) setSceneGeometryUV(old *sceneGeometry, deform *deformationState, style UVStyle) *sceneGeometry {
	if old == nil || !old.hasMappedMeshUV() {
		return nil
	}
	if m := old.Material; m != nil && m.UV == style || m == nil && style == (UVStyle{}) {
		return nil
	}
	g := s.editNodeGeometryMaterial(old, deform)
	g.Material.UV = style
	return g
}

// SetNodeUV sets the per-instance texture-coordinate offset and scale of a
// mapped mesh node (including all mapped tiers of a LOD node) without
// re-encoding or re-uploading its GPU mesh buffers or detaching SharedGeometry
// instancing.
func (s *Scene) SetNodeUV(id NodeID, style UVStyle) error {
	if err := style.validate(); err != nil {
		return err
	}
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.geometry == nil {
		return fmt.Errorf("nt3d: UV transform requires a mapped mesh node")
	}
	if len(n.lod) > 0 {
		anyMapped, changed := false, false
		for i := range n.lod {
			lg := n.lod[i].geometry
			if !lg.hasMappedMeshUV() {
				continue
			}
			anyMapped = true
			if g := s.setSceneGeometryUV(lg, nil, style); g != nil {
				n.lod[i].geometry = g
				changed = true
			}
		}
		if !anyMapped {
			return fmt.Errorf("nt3d: UV transform requires a mapped mesh node")
		}
		if changed {
			n.geometry = n.lod[0].geometry
			s.changed(false, false)
		}
		return nil
	}
	if !n.geometry.hasMappedMeshUV() {
		return fmt.Errorf("nt3d: UV transform requires a mapped mesh node")
	}
	if g := s.setSceneGeometryUV(n.geometry, n.deformation, style); g != nil {
		n.geometry = g
		s.changed(false, false)
	}
	return nil
}

// NodeUV returns the UVStyle set on id's material, or the zero UVStyle if none
// is set.
func (s *Scene) NodeUV(id NodeID) (UVStyle, error) {
	n, ok := s.nodes[id]
	if !ok {
		return UVStyle{}, fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.geometry == nil || n.geometry.Material == nil {
		return UVStyle{}, nil
	}
	return n.geometry.Material.UV, nil
}

// ApplyUV sets style on every mapped triangle mesh in root's subtree (including
// LOD tiers), root included, preserving uploaded GPU mesh buffers and
// SharedGeometry instancing. Like every Apply method it remembers nothing, so a
// mesh added afterwards keeps its own UVStyle.
func (s *Scene) ApplyUV(root NodeID, style UVStyle) error {
	if err := style.validate(); err != nil {
		return err
	}
	if s.nodes[root] == nil {
		return fmt.Errorf("nt3d: unknown UV root %d", root)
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
				if g := s.setSceneGeometryUV(n.lod[i].geometry, nil, style); g != nil {
					n.lod[i].geometry = g
					changed = true
				}
			}
			n.geometry = n.lod[0].geometry
			continue
		}
		if g := s.setSceneGeometryUV(n.geometry, n.deformation, style); g != nil {
			n.geometry = g
			changed = true
		}
	}
	if changed {
		s.changed(false, false)
	}
	return nil
}
