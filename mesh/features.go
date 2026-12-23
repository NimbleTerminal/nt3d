// Copyright (c) 2026 Neomantra Corp.

package nt3dmesh

import (
	"strconv"
	"strings"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dmetadata "nimbleterminal.dev/nt3d/tiles3d/metadata"
)

// FeatureSet describes one EXT_mesh_features feature-ID definition on a mesh,
// point cloud, or line primitive.
type FeatureSet struct {
	FeatureCount  int    // Number of distinct features (>= 1).
	NullFeatureID int64  // Null sentinel when >= 0; -1 when none is declared.
	Label         string // Optional identifier (such as "buildings").
	PropertyTable int    // Index in StructuralMetadata.PropertyTables, or -1.
}

// PickedFeature is a non-null feature resolved at a picked primitive.
type PickedFeature struct {
	Set           int                  // Index in the primitive's FeatureSet slice.
	ID            int                  // Resolved feature ID in 0..FeatureCount-1.
	Label         string               // FeatureSet.Label, when declared.
	PropertyTable int                  // Index in StructuralMetadata.PropertyTables, or -1.
	Entity        *nt3dmetadata.Entity // Decoded row from PropertyTables[PropertyTable], or nil.
}

// PickedMetadata holds the per-feature IDs, property-table entities,
// property-texture entities, and property-attribute entities resolved at a
// picked location on a model.
type PickedMetadata struct {
	Features           []PickedFeature
	PropertyTextures   []*nt3dmetadata.Entity
	PropertyAttributes []*nt3dmetadata.Entity
}

// Empty reports whether m holds no resolved features or structural entities.
func (m PickedMetadata) Empty() bool {
	return len(m.Features) == 0 && len(m.PropertyTextures) == 0 && len(m.PropertyAttributes) == 0
}

// First returns the first resolved PickedFeature (or the first matching label
// when label is non-empty), if any.
func (m PickedMetadata) First(label string) (PickedFeature, bool) {
	for _, f := range m.Features {
		if label == "" || f.Label == label {
			return f, true
		}
	}
	return PickedFeature{}, false
}

// PrimitiveFeatureSource evaluates per-feature IDs, property textures, and
// property attributes for a decoded glTF primitive given up to three source
// vertex indices and barycentric weights. Format decoders construct it via
// NewPrimitiveFeatureBindings.
type PrimitiveFeatureSource struct {
	Sets       []FeatureSet
	Positions  [][3]float32 // Primitive vertex positions for barycentric interpolation when needed.
	EvalVertex func(meta *StructuralMetadata, v [3]uint32, w [3]float32, hasBary bool) PickedMetadata
}

// PieceFeatureBinding maps one split piece (Object or AssetNode) back to its
// PrimitiveFeatureSource's source vertex indices.
type PieceFeatureBinding struct {
	Source        *PrimitiveFeatureSource
	TriCorners    [][3]uint32 // Indexed by TrianglePrimitive Index.
	PointVertices []uint32    // Indexed by PointPrimitive Index.
	LineSegments  [][2]uint32 // Indexed by LinePrimitive Index.
	Reflected     bool        // True when staticReflections negated local X on this AssetNode.
}

// StructuralMetadata holds the schema, binary property tables, and per-object /
// per-asset-node feature bindings decoded from glTF EXT_mesh_features and
// EXT_structural_metadata.
type StructuralMetadata struct {
	Schema         *nt3dmetadata.Schema
	PropertyTables []*nt3dmetadata.PropertyTable

	objects    []*PieceFeatureBinding // Parallel to Model.Objects (when !AssetOnly).
	assetNodes []*PieceFeatureBinding // Parallel to Model.Asset.Nodes.
}

// NewStructuralMetadata constructs a StructuralMetadata value for format decoders.
func NewStructuralMetadata(schema *nt3dmetadata.Schema, tables []*nt3dmetadata.PropertyTable, objects, assetNodes []*PieceFeatureBinding) *StructuralMetadata {
	return &StructuralMetadata{
		Schema:         schema,
		PropertyTables: tables,
		objects:        objects,
		assetNodes:     assetNodes,
	}
}

// SetAssetNodeReflected marks assetNodeIndex as mirrored in local X (used when
// SceneAsset static reflections fold negative scales into vertices).
func (m *StructuralMetadata) SetAssetNodeReflected(assetNodeIndex int, reflected bool) {
	if m == nil || assetNodeIndex < 0 || assetNodeIndex >= len(m.assetNodes) || m.assetNodes[assetNodeIndex] == nil {
		return
	}
	cp := *m.assetNodes[assetNodeIndex]
	cp.Reflected = reflected
	m.assetNodes[assetNodeIndex] = &cp
}

// ObjectFeatureSets returns the EXT_mesh_features sets declared on
// Model.Objects[objectIndex], or nil.
func (m *StructuralMetadata) ObjectFeatureSets(objectIndex int) []FeatureSet {
	if m == nil || objectIndex < 0 || objectIndex >= len(m.objects) || m.objects[objectIndex] == nil || m.objects[objectIndex].Source == nil {
		return nil
	}
	s := m.objects[objectIndex].Source.Sets
	out := make([]FeatureSet, len(s))
	copy(out, s)
	return out
}

// AssetNodeFeatureSets returns the EXT_mesh_features sets declared on
// Model.Asset.Nodes[assetNodeIndex], or nil.
func (m *StructuralMetadata) AssetNodeFeatureSets(assetNodeIndex int) []FeatureSet {
	if m == nil || assetNodeIndex < 0 || assetNodeIndex >= len(m.assetNodes) || m.assetNodes[assetNodeIndex] == nil || m.assetNodes[assetNodeIndex].Source == nil {
		return nil
	}
	s := m.assetNodes[assetNodeIndex].Source.Sets
	out := make([]FeatureSet, len(s))
	copy(out, s)
	return out
}

// AtObject resolves features and structural metadata on Model.Objects[objectIndex]
// at primitive kind prim, primitive index, and object-local position localPos.
func (m *StructuralMetadata) AtObject(objectIndex int, prim nt3d.Primitive, index int, localPos nt3dmath.Vec3) PickedMetadata {
	if m == nil || objectIndex < 0 || objectIndex >= len(m.objects) {
		return PickedMetadata{}
	}
	return m.evalPiece(m.objects[objectIndex], prim, index, localPos)
}

// AtAssetNode resolves features and structural metadata on
// Model.Asset.Nodes[assetNodeIndex] at primitive kind prim, primitive index,
// and node-local position localPos.
func (m *StructuralMetadata) AtAssetNode(assetNodeIndex int, prim nt3d.Primitive, index int, localPos nt3dmath.Vec3) PickedMetadata {
	if m == nil || assetNodeIndex < 0 || assetNodeIndex >= len(m.assetNodes) {
		return PickedMetadata{}
	}
	return m.evalPiece(m.assetNodes[assetNodeIndex], prim, index, localPos)
}

func (m *StructuralMetadata) evalPiece(b *PieceFeatureBinding, prim nt3d.Primitive, index int, localPos nt3dmath.Vec3) PickedMetadata {
	if m == nil || b == nil || b.Source == nil || b.Source.EvalVertex == nil || index < 0 {
		return PickedMetadata{}
	}
	if b.Reflected {
		localPos.X = -localPos.X
	}
	src := b.Source
	switch prim {
	case nt3d.TrianglePrimitive:
		if index >= len(b.TriCorners) {
			return PickedMetadata{}
		}
		corners := b.TriCorners[index]
		w := [3]float32{1, 0, 0}
		hasBary := false
		if len(src.Positions) > int(max(corners[0], corners[1], corners[2])) {
			p0 := nt3dmath.Vec3{X: src.Positions[corners[0]][0], Y: src.Positions[corners[0]][1], Z: src.Positions[corners[0]][2]}
			p1 := nt3dmath.Vec3{X: src.Positions[corners[1]][0], Y: src.Positions[corners[1]][1], Z: src.Positions[corners[1]][2]}
			p2 := nt3dmath.Vec3{X: src.Positions[corners[2]][0], Y: src.Positions[corners[2]][1], Z: src.Positions[corners[2]][2]}
			w = nt3dmath.TriangleBarycentrics(localPos, p0, p1, p2)
			hasBary = true
		}
		return src.EvalVertex(m, corners, w, hasBary)
	case nt3d.PointPrimitive:
		if index >= len(b.PointVertices) {
			return PickedMetadata{}
		}
		v := b.PointVertices[index]
		return src.EvalVertex(m, [3]uint32{v, v, v}, [3]float32{1, 0, 0}, false)
	case nt3d.LinePrimitive:
		if index >= len(b.LineSegments) {
			return PickedMetadata{}
		}
		seg := b.LineSegments[index]
		v := seg[0]
		if len(src.Positions) > int(max(seg[0], seg[1])) {
			p0 := nt3dmath.Vec3{X: src.Positions[seg[0]][0], Y: src.Positions[seg[0]][1], Z: src.Positions[seg[0]][2]}
			p1 := nt3dmath.Vec3{X: src.Positions[seg[1]][0], Y: src.Positions[seg[1]][1], Z: src.Positions[seg[1]][2]}
			d0 := localPos.Sub(p0)
			d1 := localPos.Sub(p1)
			if d1.Dot(d1) < d0.Dot(d0) {
				v = seg[1]
			}
		}
		return src.EvalVertex(m, [3]uint32{v, v, v}, [3]float32{1, 0, 0}, false)
	}
	return PickedMetadata{}
}

// InstanceFeatures resolves picked features across one or more instantiated
// models in a Scene, for both CPU Scene.Pick (*nt3d.Hit) and asynchronous GPU
// GPUSession.PollPick (nt3d.GPUHit).
type InstanceFeatures struct {
	byNode map[nt3d.NodeID]boundNodeFeature
}

type boundNodeFeature struct {
	meta  *StructuralMetadata
	piece *PieceFeatureBinding
}

// BindInstance maps an AnimatedInstance returned by Model.Asset.Instantiate to
// m's per-node feature bindings. Returns nil when m or inst has no features.
func (m *StructuralMetadata) BindInstance(inst *nt3d.AnimatedInstance) *InstanceFeatures {
	if m == nil || inst == nil || len(m.assetNodes) == 0 {
		return nil
	}
	var out *InstanceFeatures
	n := min(len(inst.Nodes), len(m.assetNodes))
	for i := range n {
		if b := m.assetNodes[i]; b != nil && inst.Nodes[i] != 0 {
			if out == nil {
				out = &InstanceFeatures{byNode: make(map[nt3d.NodeID]boundNodeFeature)}
			}
			out.byNode[inst.Nodes[i]] = boundNodeFeature{meta: m, piece: b}
		}
	}
	return out
}

// BindRoot maps a subtree root created by Model.AddTo (or SceneAsset.Instantiate)
// in s to m's feature bindings.
func (m *StructuralMetadata) BindRoot(s *nt3d.Scene, root nt3d.NodeID) *InstanceFeatures {
	if m == nil || s == nil || root == 0 {
		return nil
	}
	rootNode, ok := s.Node(root)
	if !ok {
		return nil
	}
	prefix := rootNode.Name + "/"
	var out *InstanceFeatures
	stack := append([]nt3d.NodeID(nil), rootNode.Children...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n, ok := s.Node(id)
		if !ok {
			continue
		}
		stack = append(stack, n.Children...)
		if !strings.HasPrefix(n.Name, prefix) {
			continue
		}
		rest := n.Name[len(prefix):]
		var piece *PieceFeatureBinding
		if colon := strings.IndexByte(rest, ':'); colon > 0 {
			if idx, err := strconv.Atoi(rest[:colon]); err == nil && idx >= 0 && idx < len(m.assetNodes) {
				piece = m.assetNodes[idx]
			}
		} else if idx, err := strconv.Atoi(rest); err == nil && idx >= 0 && idx < len(m.objects) {
			piece = m.objects[idx]
		}
		if piece != nil {
			if out == nil {
				out = &InstanceFeatures{byNode: make(map[nt3d.NodeID]boundNodeFeature)}
			}
			out.byNode[id] = boundNodeFeature{meta: m, piece: piece}
		}
	}
	return out
}

// MergeInstanceFeatures merges multiple InstanceFeatures tables into one (for
// example across multi-content 3D Tiles).
func MergeInstanceFeatures(parts ...*InstanceFeatures) *InstanceFeatures {
	total := 0
	for _, p := range parts {
		if p != nil {
			total += len(p.byNode)
		}
	}
	if total == 0 {
		return nil
	}
	merged := &InstanceFeatures{byNode: make(map[nt3d.NodeID]boundNodeFeature, total)}
	for _, p := range parts {
		if p == nil {
			continue
		}
		for k, v := range p.byNode {
			merged.byNode[k] = v
		}
	}
	return merged
}

// AtHit resolves picked features for a CPU Scene.Pick result.
func (f *InstanceFeatures) AtHit(s *nt3d.Scene, hit *nt3d.Hit) PickedMetadata {
	if f == nil || s == nil || hit == nil {
		return PickedMetadata{}
	}
	return f.At(s, hit.Node, hit.Primitive, hit.Index, hit.WorldPosition)
}

// AtGPUHit resolves picked features for an asynchronous GPUSession.PollPick result.
func (f *InstanceFeatures) AtGPUHit(s *nt3d.Scene, hit nt3d.GPUHit) PickedMetadata {
	if f == nil || s == nil || !hit.Hit || hit.Stale {
		return PickedMetadata{}
	}
	return f.At(s, hit.Node, hit.Primitive, hit.Index, hit.WorldPosition)
}

// At resolves picked features on node at (prim, index, worldPos), converting
// worldPos into node's local space through Scene.NodeWorldTransform in float64.
func (f *InstanceFeatures) At(s *nt3d.Scene, node nt3d.NodeID, prim nt3d.Primitive, index int, worldPos [3]float64) PickedMetadata {
	if f == nil || s == nil {
		return PickedMetadata{}
	}
	entry, ok := f.byNode[node]
	if !ok {
		return PickedMetadata{}
	}
	var local nt3dmath.Vec3
	if world64, ok := s.NodeWorldTransform(node); ok {
		if inv, ok := world64.InverseAffine(); ok {
			lp := inv.Point(nt3dmath.Vec3d{X: worldPos[0], Y: worldPos[1], Z: worldPos[2]})
			local = nt3dmath.Vec3{X: float32(lp.X), Y: float32(lp.Y), Z: float32(lp.Z)}
		}
	}
	return entry.meta.evalPiece(entry.piece, prim, index, local)
}
