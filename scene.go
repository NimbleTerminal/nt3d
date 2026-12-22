// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"math"
	"nimbleterminal.dev/nt3d/math"
	"slices"
	"sync/atomic"
)

// NodeID is stable for a node's lifetime. IDs are never reused. Root is zero.
type NodeID uint64

// Root is the root node of every scene.
const Root NodeID = 0

var nextNode atomic.Uint64
var nextRevision atomic.Uint64
var errBounds = errors.New("nt3d: invalid bounds")

// Node is a detached description of a node, without mutable geometry storage.
type Node struct {
	ID, Parent   NodeID
	Name         string
	Local, World nt3dmath.Mat4
	Visible      bool // Local visibility; parents can still hide this node.
	Children     []NodeID
	Data         any // What the application attached with Scene.SetNodeData.
}
type sceneNode struct {
	camera *Camera
	light  *Light
	// origin is an optional float64 translation offset added to Local's
	// translation before parent multiplication, enabling jitter-free geographic
	// (ENU/UTM) coordinates when rendered relative to Camera.Origin.
	origin  [3]float64
	world64 nt3dmath.Mat4d
	// Preserve logical TRS scales across rotation samples, avoiding rounding drift.
	animationMatrix nt3dmath.Mat4
	animationScale  nt3dmath.Vec3
	deformation     *deformationState
	Node
	geometry         *sceneGeometry
	shared           *SharedGeometry // When geometry is shared's.
	geometryRevision uint64
	creationSeq      uint64
	pickIndex        *bvhSlot // Built for picking on demand, for this geometry.
	lod              []lodLevel
	lodBounds        nt3dmath.AABB
	lodRefBounds     nt3dmath.AABB
	lodRefNode       NodeID
	lodDispPad       float32
	lodEpoch         uint64
	lodTier          int
	noPickIndex      bool // SetNodePickIndexing turned indexing off here.
	boundsExcluded   bool // SetNodeBoundsExcluded omitted this subtree from Scene.Bounds.
	worldDirty       bool
	world64Dirty     bool
	drawOrder        DrawOrder
	// clip is the node's own clip planes (SetNodeClip), and clipWorld those
	// planes in the space of the frame that last drew with them, when the
	// node was at clipAt.
	clip, clipWorld []ClipPlane
	clipAt          nt3dmath.Mat4
	clipCap         ClipCap
	onTop           bool // SetNodeOnTop: its lines, arrows and points are drawn over everything.
}

type validVisit struct {
	id     NodeID
	parent nt3dmath.Mat4
}

type visibleVisit struct {
	id    NodeID
	order DrawOrder
}

type visiblePlaced struct {
	node  *sceneNode
	order DrawOrder
}

// Scene owns a tree of groups and geometry. Use NewScene; do not copy it.
// Mutations and Frame must run on one goroutine. Produced frames can be rendered
// asynchronously while the scene is edited, provided readers do not mutate them.
type Scene struct {
	reflectionProbes                         []ReflectionProbe
	look                                     Look
	clips                                    map[NodeID][]AnimationClip
	variants                                 map[NodeID]*variantInstance
	nodes                                    map[NodeID]*sceneNode
	names                                    map[string]NodeID
	order                                    []NodeID
	sceneID                                  uint64
	revision, textureRevision, stateRevision uint64
	topologyRevision                         uint64
	snapshotEpoch                            uint64
	cpuReleases                              uint64 // As the package's was when the scene last let go of released slices.
	liveSet                                  *sceneLiveSet
	nextCreationSeq                          uint64
	lodBiasEpoch                             uint64
	lodBias, lodHysteresis                   float32
	noPickIndex                              bool
	splatBudget                              int
	originCount                              int
	lightCount                               int
	deformationCount                         int
	geometryCount                            int
	// drawOrdered counts the nodes with a DrawOrder of their own, and
	// drawSequence caches the order they put the scene's nodes in (sequence).
	drawOrdered int
	// clipped counts the nodes with clip planes of their own.
	clipped      int
	drawSequence []NodeID
	// visibleSeq caches visible geometry nodes in draw order, built by walking
	// only visible subtrees from Root so hidden subtrees cost one check.
	visibleSeq      []*sceneNode
	visibleSeqValid bool
	visitStack      []visibleVisit
	placedScratch   []visiblePlaced
	validStack      []validVisit
	dirtyStack      []NodeID
	lightVisitStack []NodeID
}

// NewScene returns an empty scene containing a visible Root node.
func NewScene() *Scene {
	s := &Scene{
		nodes:        make(map[NodeID]*sceneNode),
		names:        make(map[string]NodeID),
		sceneID:      nextRevision.Add(1),
		lodBias:      1,
		lodBiasEpoch: 1,
		look:         DefaultLook(),
	}
	s.nodes[Root] = &sceneNode{
		world64: nt3dmath.IdentityD(),
		Node:    Node{ID: Root, Local: nt3dmath.Identity(), World: nt3dmath.Identity(), Visible: true},
	}
	s.changed(true, false)
	s.topologyRevision = s.stateRevision
	return s
}
func (s *Scene) changed(mesh, texture bool) {
	s.stateRevision = nextRevision.Add(1)
	if mesh {
		s.revision = s.stateRevision
		s.liveSet = nil
	}
	if texture {
		s.textureRevision = s.stateRevision
		s.liveSet = nil
	}
}

// Revision changes for every scene mutation, including transforms and visibility.
func (s *Scene) Revision() uint64 { return s.stateRevision }

// TopologyRevision changes whenever nodes are added, removed, or reparented.
func (s *Scene) TopologyRevision() uint64 { return s.topologyRevision }

// GeometryCount returns the total number of geometry-bearing nodes currently in
// the scene (set via SetGeometry, SetNodeGeometry, SetShared, SetNodeShared, or
// SetLOD), in O(1) time without traversing the scene graph.
func (s *Scene) GeometryCount() int { return s.geometryCount }

// Find returns the ID of the node with the given unique name, if present.
func (s *Scene) Find(name string) (NodeID, bool) { id, ok := s.names[name]; return id, ok }

// Node returns a detached snapshot of id, including its world transform and a copy of its children.
func (s *Scene) Node(id NodeID) (Node, bool) {
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, false
	}
	out := n.Node
	out.World = s.world(id)
	out.Children = slices.Clone(n.Children)
	return out, true
}

// NodeParent returns id's parent node (Root for top-level nodes and Root itself),
// without computing world transforms or cloning child slices.
func (s *Scene) NodeParent(id NodeID) (NodeID, bool) {
	n, ok := s.nodes[id]
	if !ok {
		return 0, false
	}
	return n.Parent, true
}

// NodeName returns id's unique name (empty for Root), without computing world
// transforms or cloning child slices.
func (s *Scene) NodeName(id NodeID) (string, bool) {
	n, ok := s.nodes[id]
	if !ok {
		return "", false
	}
	return n.Name, true
}

// NodeTransform returns id's local affine transform without computing world
// transforms or cloning child slices.
func (s *Scene) NodeTransform(id NodeID) (nt3dmath.Mat4, bool) {
	n, ok := s.nodes[id]
	if !ok {
		return nt3dmath.Mat4{}, false
	}
	return n.Local, true
}

// markWorldDirty marks id and its descendants as needing world-transform
// recomputation, stopping along subtrees already marked dirty.
func (s *Scene) markWorldDirty(id NodeID) {
	s.dirtyStack = append(s.dirtyStack[:0], id)
	for len(s.dirtyStack) > 0 {
		at := s.dirtyStack[len(s.dirtyStack)-1]
		s.dirtyStack = s.dirtyStack[:len(s.dirtyStack)-1]
		n := s.nodes[at]
		if n.worldDirty && n.world64Dirty {
			continue
		}
		n.worldDirty = true
		n.world64Dirty = true
		s.dirtyStack = append(s.dirtyStack, n.Children...)
	}
}

func (s *Scene) localWorld(id NodeID) nt3dmath.Mat4 {
	n := s.nodes[id]
	if !n.worldDirty {
		return n.World
	}
	var local [32]NodeID
	chain := local[:0]
	for at := id; ; {
		cn := s.nodes[at]
		if !cn.worldDirty {
			break
		}
		chain = append(chain, at)
		if at == Root {
			break
		}
		at = cn.Parent
	}
	for i := len(chain) - 1; i >= 0; i-- {
		cid := chain[i]
		cn := s.nodes[cid]
		if cid == Root {
			cn.World = cn.Local
		} else {
			cn.World = s.nodes[cn.Parent].World.Mul(cn.Local)
		}
		cn.worldDirty = false
	}
	return n.World
}

func (s *Scene) world(id NodeID) nt3dmath.Mat4 {
	if s.originCount > 0 {
		return s.worldRelative(id, [3]float64{})
	}
	return s.localWorld(id)
}

// world64 is id's world transform composed in float64, each node's origin
// added to its translation before it is multiplied in.
func (s *Scene) world64(id NodeID) nt3dmath.Mat4d {
	n := s.nodes[id]
	if !n.world64Dirty {
		return n.world64
	}
	var local [32]NodeID
	chain := local[:0]
	for at := id; ; {
		cn := s.nodes[at]
		if !cn.world64Dirty {
			break
		}
		chain = append(chain, at)
		if at == Root {
			break
		}
		at = cn.Parent
	}
	for i := len(chain) - 1; i >= 0; i-- {
		cid := chain[i]
		cn := s.nodes[cid]
		b := cn.Local.D()
		b[12] += cn.origin[0]
		b[13] += cn.origin[1]
		b[14] += cn.origin[2]
		if cid == Root {
			cn.world64 = b
		} else {
			cn.world64 = s.nodes[cn.Parent].world64.Mul(b)
		}
		cn.world64Dirty = false
	}
	return n.world64
}

func (s *Scene) worldRelative(id NodeID, ref [3]float64) nt3dmath.Mat4 {
	if s.originCount == 0 && ref == ([3]float64{}) {
		return s.world(id)
	}
	m := s.world64(id)
	m[12] -= ref[0]
	m[13] -= ref[1]
	m[14] -= ref[2]
	return m.Mat4()
}

// SetNodeOrigin sets an optional float64 local translation offset (in meters,
// e.g. ENU/UTM tile coordinates) added to id's Local transform before float32
// camera-relative conversion in Scene.Frame.
func (s *Scene) SetNodeOrigin(id NodeID, origin [3]float64) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if !nt3dmath.IsFinite(origin[0]) || !nt3dmath.IsFinite(origin[1]) || !nt3dmath.IsFinite(origin[2]) {
		return errors.New("nt3d: non-finite node origin")
	}
	if n.origin == origin {
		return nil
	}
	wasNonZero := n.origin != ([3]float64{})
	isNonZero := origin != ([3]float64{})
	if !wasNonZero && isNonZero {
		s.originCount++
	} else if wasNonZero && !isNonZero {
		s.originCount--
	}
	n.origin = origin
	s.markWorldDirty(id)
	s.changed(false, false)
	return nil
}

// NodeOrigin returns the local float64 origin offset previously set on id.
func (s *Scene) NodeOrigin(id NodeID) ([3]float64, error) {
	n, ok := s.nodes[id]
	if !ok {
		return [3]float64{}, fmt.Errorf("nt3d: unknown node %d", id)
	}
	return n.origin, nil
}

// NodeWorldPosition returns id's exact float64 world-space position, combining
// Local transforms and NodeOrigin across all ancestors without float32 loss.
func (s *Scene) NodeWorldPosition(id NodeID) ([3]float64, bool) {
	if _, ok := s.nodes[id]; !ok {
		return [3]float64{}, false
	}
	m := s.world64(id)
	return [3]float64{m[12], m[13], m[14]}, true
}

// NodeWorldTransform returns id's exact float64 world-space affine transform,
// combining Local transforms and NodeOrigin across all ancestors without float32 loss.
func (s *Scene) NodeWorldTransform(id NodeID) (nt3dmath.Mat4d, bool) {
	if _, ok := s.nodes[id]; !ok {
		return nt3dmath.Mat4d{}, false
	}
	return s.world64(id), true
}

// SetNodeData attaches an application's own value to id: what the node stands
// for, such as a record, a key, or a pointer to the object that placed it.
// The scene never looks inside it. It comes back from NodeData, in Node.Data,
// in the Draw.Data of every frame made afterwards, and in the Hit.Data of
// a pick, so a drawn or picked node leads straight to its record without the
// record being written into the node's name. Nil removes it. Frames keep the
// value they were made with, so treat what it points to as read-only.
func (s *Scene) SetNodeData(id NodeID, data any) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: invalid node %d", id)
	}
	n.Data = data
	s.changed(false, false)
	return nil
}

// NodeData returns the value SetNodeData attached to id, or nil.
func (s *Scene) NodeData(id NodeID) (any, error) {
	n, ok := s.nodes[id]
	if !ok {
		return nil, fmt.Errorf("nt3d: invalid node %d", id)
	}
	return n.Data, nil
}

// Add creates a visible group with an identity transform. Names are unique and nonempty.
func (s *Scene) Add(parent NodeID, name string) (NodeID, error) {
	p, ok := s.nodes[parent]
	if !ok {
		return 0, fmt.Errorf("nt3d: unknown parent %d", parent)
	}
	if name == "" {
		return 0, errors.New("nt3d: empty node name")
	}
	if _, ok := s.names[name]; ok {
		return 0, fmt.Errorf("nt3d: duplicate name %q", name)
	}
	id := NodeID(nextNode.Add(1))
	s.nextCreationSeq++
	s.nodes[id] = &sceneNode{
		creationSeq:  s.nextCreationSeq,
		worldDirty:   true,
		world64Dirty: true,
		Node:         Node{ID: id, Parent: parent, Name: name, Visible: true, Local: nt3dmath.Identity()},
	}
	p.Children = append(p.Children, id)
	s.names[name] = id
	s.order = append(s.order, id)
	s.drawSequence = nil
	s.visibleSeqValid = false
	s.changed(false, false)
	s.topologyRevision = s.stateRevision
	return id, nil
}

// Reparent preserves the local transform. Reparenting Root or creating a cycle fails atomically.
func (s *Scene) Reparent(id, parent NodeID) error {
	n, ok := s.nodes[id]
	if !ok || id == Root {
		return fmt.Errorf("nt3d: invalid node %d", id)
	}
	p, ok := s.nodes[parent]
	if !ok {
		return fmt.Errorf("nt3d: unknown parent %d", parent)
	}
	for at := parent; ; at = s.nodes[at].Parent {
		if at == id {
			return errors.New("nt3d: scene cycle")
		}
		if at == Root {
			break
		}
	}
	if n.Parent == parent {
		return nil
	}
	oldParent := n.Parent
	n.Parent = parent
	valid := s.validSubtree(id)
	n.Parent = oldParent
	if !valid {
		return errors.New("nt3d: reparent would produce invalid world transform")
	}
	old := s.nodes[n.Parent]
	old.Children = slices.DeleteFunc(old.Children, func(v NodeID) bool { return v == id })
	p.Children = append(p.Children, id)
	n.Parent = parent
	s.markWorldDirty(id)
	s.drawSequence = nil
	s.visibleSeqValid = false
	s.changed(false, false)
	s.topologyRevision = s.stateRevision
	return nil
}

// SetTransform accepts finite, invertible affine transforms with positive
// determinant. Reflections and singular scales are deliberately unsupported.
func (s *Scene) SetTransform(id NodeID, m nt3dmath.Mat4) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.Local == m {
		return nil
	}
	if _, ok := m.InverseAffine(); !ok || m.Determinant3() <= 0 {
		return errors.New("nt3d: transform must be invertible, affine, and orientation-preserving")
	}
	old := n.Local
	n.Local = m
	// Validate affected world transforms, including extreme nested scales.
	if !s.validSubtree(id) {
		n.Local = old
		return errors.New("nt3d: world transform overflow or singularity")
	}
	s.markWorldDirty(id)
	s.changed(false, false)
	return nil
}

// validSubtree reports whether every world transform in a node's subtree
// is invertible and keeps orientation: the only ones its transform or
// parent change. It walks down from the parent's world transform,
// multiplying as world does, so a scene of n nodes updates every transform
// in time proportional to n, not n².
func (s *Scene) validSubtree(id NodeID) bool {
	// Root is its own parent, so its walk starts from Identity, not world(Root).
	start := nt3dmath.Identity()
	if id != Root {
		start = s.localWorld(s.nodes[id].Parent)
	}
	s.validStack = append(s.validStack[:0], validVisit{id, start})
	for len(s.validStack) > 0 {
		v := s.validStack[len(s.validStack)-1]
		s.validStack = s.validStack[:len(s.validStack)-1]
		n := s.nodes[v.id]
		w := v.parent.Mul(n.Local)
		if _, ok := w.InverseAffine(); !ok || w.Determinant3() <= 0 {
			s.validStack = s.validStack[:0]
			return false
		}
		for _, c := range n.Children {
			s.validStack = append(s.validStack, validVisit{c, w})
		}
	}
	return true
}

// SetVisible sets id's local visibility, which is inherited by its descendants,
// without reallocating geometry or invalidating GPU caches.
func (s *Scene) SetVisible(id NodeID, visible bool) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.Visible != visible {
		n.Visible = visible
		s.dirtyStack = append(s.dirtyStack[:0], id)
		for len(s.dirtyStack) > 0 {
			at := s.dirtyStack[len(s.dirtyStack)-1]
			s.dirtyStack = s.dirtyStack[:len(s.dirtyStack)-1]
			node := s.nodes[at]
			node.lodEpoch = 0
			for _, c := range node.Children {
				if s.nodes[c].Visible {
					s.dirtyStack = append(s.dirtyStack, c)
				}
			}
		}
		s.visibleSeqValid = false
		s.changed(false, false)
	}
	return nil
}

// SetSplatBudget sets the most splats Frame draws across clustered Gaussian
// geometry; see Frame.SplatBudget. Zero restores the default.
func (s *Scene) SetSplatBudget(n int) {
	if s.splatBudget != n {
		s.splatBudget = n
		s.changed(false, false)
	}
}

// SetGeometry replaces the geometry of the node called name, or creates that
// node under Root, and returns its ID. It is a shortcut for Find or Add and
// then SetNodeGeometry; SetShared and SetLabel are the only other methods
// that take a name. Everything else addresses a node by the ID returned
// here. All slices and the material are copied. Texture pixels are already
// immutable.
func (s *Scene) SetGeometry(name string, g Geometry) (NodeID, error) {
	if err := g.Validate(); err != nil {
		return 0, err
	}
	id, ok := s.Find(name)
	if !ok {
		var err error
		id, err = s.Add(Root, name)
		if err != nil {
			return 0, err
		}
	}
	return id, s.SetNodeGeometry(id, g)
}

// SetNodeGeometry replaces a non-root node's geometry. Slices and the material are copied.
func (s *Scene) SetNodeGeometry(id NodeID, g Geometry) error {
	n, ok := s.nodes[id]
	if !ok || id == Root {
		return fmt.Errorf("nt3d: invalid geometry node %d", id)
	}
	stored, err := prepareStoredGeometry(g)
	if err != nil {
		return err
	}
	stored.matPrivate = stored.Material != nil
	stored.matSnapEpoch = s.snapshotEpoch
	wasNil := n.geometry == nil
	if n.deformation != nil {
		s.deformationCount--
	}
	n.deformation, n.lod, n.lodBounds, n.lodRefBounds, n.lodRefNode, n.lodDispPad, n.lodEpoch, n.lodTier = nil, nil, nt3dmath.AABB{}, nt3dmath.AABB{}, 0, 0, 0, 0
	n.geometry, n.shared, n.pickIndex = stored, nil, nil
	if wasNil {
		s.geometryCount++
		s.visibleSeqValid = false
	}
	s.changed(true, true)
	n.geometryRevision = s.revision
	return nil
}

// prepareStoredGeometry checks and copies an application's geometry, and
// records what the check established.
func prepareStoredGeometry(in Geometry) (*sceneGeometry, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	g := &sceneGeometry{Geometry: in.Clone()}
	g.Bounds, g.restBounds = geometryBoundsPair(g.Geometry)
	for _, p := range g.Points {
		g.maxPointRadius = max(g.maxPointRadius, p.Radius)
	}
	g.stored = &storedGeometry{g.Points, g.PointStyle, g.Clusters, newSHCertificate(&g.Geometry)} // Validated above.
	generateTangentsOnUpload(&g.Geometry)
	g.meshCert = newMeshCertificate(&g.Geometry, hasDuplicatePositions(g.Vertices))
	g.occluders = compileOccluders(g.Occluders)
	g.meshClusters = buildMeshClusters(&g.Geometry)
	newCPUGeometryStore(g)
	return g, nil
}

// SharedGeometry is a triangle mesh that many nodes show: a forest of one
// tree, a field of markers. It is checked and copied once and held once;
// the GPU uploads it once and draws all its nodes in view at once (one
// instanced draw, or one per texture where SetNodeTexture gave nodes their
// own), and picking indexes it once. It cannot change: to show something
// else, make another and set it. Points, boxes, lines, and arrows are not
// shared; they belong to each node's own geometry.
type SharedGeometry struct {
	// What it points at never changes. A renderer that releases the CPU
	// slices puts a copy without them in its place.
	geometry atomic.Pointer[sceneGeometry]
	id       uint64
	pick     *bvhSlot // Built for picking on demand.
	cleanup  *sharedCleanupState
}

// NewSharedGeometry checks and copies a triangle mesh for nodes to share.
func NewSharedGeometry(in Geometry) (*SharedGeometry, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if len(in.Points)+len(in.Boxes)+len(in.Lines)+len(in.Arrows) != 0 || in.GPUBoxes != nil || in.GPUPoints != nil || in.Volume != nil {
		return nil, errors.New("nt3d: shared geometry holds triangles only")
	}
	g := &sceneGeometry{Geometry: in.Clone(), cpuShared: true}
	g.Bounds, g.restBounds = geometryBoundsPair(g.Geometry)
	generateTangentsOnUpload(&g.Geometry)
	g.meshCert = newMeshCertificate(&g.Geometry, hasDuplicatePositions(g.Vertices))
	g.occluders = compileOccluders(g.Occluders)
	g.meshClusters = buildMeshClusters(&g.Geometry)
	id := nextRevision.Add(1)
	cleanup := &sharedCleanupState{id: id}
	sg := &SharedGeometry{id: id, cleanup: cleanup}
	store := newCPUGeometryStore(g)
	store.shared, store.sharedCleanup = &sg.geometry, cleanup
	sg.geometry.Store(g)
	registerCleanup(sg, runSharedGeometryCleanup, cleanup)
	return sg, nil
}

// stored is the mesh as scenes hold it, to be read and not written.
func (sg *SharedGeometry) stored() *sceneGeometry {
	if g := sg.geometry.Load(); g != nil {
		return g
	}
	return &noSharedGeometry
}

// noSharedGeometry is what a SharedGeometry that NewSharedGeometry did not
// make holds.
var noSharedGeometry = sceneGeometry{cpuShared: true}

// Bounds is the geometry's local bounds.
func (sg *SharedGeometry) Bounds() nt3dmath.AABB { return sg.stored().Bounds }

// Geometry returns a detached copy of the shared triangle mesh.
func (sg *SharedGeometry) Geometry() Geometry {
	if sg == nil {
		return Geometry{}
	}
	g := sg.stored()
	out := g.Geometry.Clone()
	out.KeepCPU = sg.KeepCPU()
	return out
}

// SetShared makes a named node show shared geometry, creating the node
// under Root if there is none, as SetGeometry does.
func (s *Scene) SetShared(name string, sg *SharedGeometry) (NodeID, error) {
	if sg == nil {
		return 0, errors.New("nt3d: nil shared geometry")
	}
	id, ok := s.Find(name)
	if !ok {
		var err error
		if id, err = s.Add(Root, name); err != nil {
			return 0, err
		}
	}
	return id, s.SetNodeShared(id, sg)
}

// SetNodeShared makes a node show shared geometry, in place of its own.
func (s *Scene) SetNodeShared(id NodeID, sg *SharedGeometry) error {
	n, ok := s.nodes[id]
	if !ok || id == Root {
		return fmt.Errorf("nt3d: invalid geometry node %d", id)
	}
	if sg == nil {
		return errors.New("nt3d: nil shared geometry")
	}
	wasNil := n.geometry == nil
	if n.deformation != nil {
		s.deformationCount--
	}
	n.deformation, n.lod, n.lodBounds, n.lodRefBounds, n.lodRefNode, n.lodDispPad, n.lodEpoch, n.lodTier = nil, nil, nt3dmath.AABB{}, nt3dmath.AABB{}, 0, 0, 0, 0
	n.geometry, n.shared, n.pickIndex = sg.stored(), sg, nil
	if wasNil {
		s.geometryCount++
		s.visibleSeqValid = false
	}
	s.changed(true, true)
	n.geometryRevision = sg.id // The same for every node that shows it.
	return nil
}

// SetNodeTexture replaces the base-color texture of a node that already has
// one, keeping its mesh buffers: the cheap way to swap what a surface shows.
func (s *Scene) SetNodeTexture(id NodeID, t *Texture) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	missing := errors.New("nt3d: texture replacement requires a valid texture and textured geometry")
	if !t.valid() || t.data {
		return missing
	}
	return s.replaceNodeMap(n, t, func(m *Material) **Texture { return &m.Texture }, missing)
}

// replaceNodeMap replaces one map of a node's material, the one slot names,
// with t: in every geometry the node stores that has such a map, which is a
// plain node's one geometry or each of its levels of detail. A geometry
// without the map is left as it is, and a node that has it nowhere is the
// error missing, as is one that has no geometry. Nothing is changed unless
// every geometry's layers fit the new map, and nothing where the node shows
// t already. The mesh buffers are kept: only the material becomes the
// node's own.
func (s *Scene) replaceNodeMap(n *sceneNode, t *Texture, slot func(*Material) **Texture, missing error) error {
	if n.geometry == nil {
		return missing
	}
	stored := func(i int) **sceneGeometry {
		if len(n.lod) > 0 {
			return &n.lod[i].geometry
		}
		return &n.geometry
	}
	count := max(1, len(n.lod))
	found := false
	for i := range count {
		g := *stored(i)
		if g.Material == nil || *slot(g.Material) == nil {
			continue
		}
		found = true
		if *slot(g.Material) == t {
			continue
		}
		candidate := *g.Material
		*slot(&candidate) = t
		if err := checkStoredLayerCompatibility(g, &candidate); err != nil {
			return err
		}
	}
	if !found {
		return missing
	}
	changed := false
	for i := range count {
		at := stored(i)
		if (*at).Material == nil || *slot((*at).Material) == nil || *slot((*at).Material) == t {
			continue
		}
		g := cloneSceneGeometry(*at)
		g.Material = cloneMaterial(g.Material)
		*slot(g.Material) = t
		*at = g
		changed = true
	}
	if changed {
		if len(n.lod) > 0 {
			n.geometry = n.lod[0].geometry
		}
		s.changed(false, true)
	}
	return nil
}

// editStored gives edit each geometry the node stores: each of its levels of
// detail, or its one geometry with the deformation that poses it. Where edit
// returns a geometry it takes the place of the one it was given; nil leaves
// that one as it is. It reports whether any was replaced.
func (n *sceneNode) editStored(edit func(g *sceneGeometry, deform *deformationState) *sceneGeometry) bool {
	if len(n.lod) > 0 {
		changed := false
		for i := range n.lod {
			if g := edit(n.lod[i].geometry, nil); g != nil {
				n.lod[i].geometry = g
				changed = true
			}
		}
		n.geometry = n.lod[0].geometry
		return changed
	}
	if n.geometry == nil {
		return false
	}
	if g := edit(n.geometry, n.deformation); g != nil {
		n.geometry = g
		return true
	}
	return false
}

// setNodeInstanceStyle sets something of a node's material that is the
// node's own and costs no upload, as its UV transform and its base color
// are: set gives the geometry that has it, or nil where a geometry has it
// already, for every geometry of the node that takes says can take it. A
// node none of whose geometry can is an error, which says what it requires.
func (s *Scene) setNodeInstanceStyle(id NodeID, requires string, takes func(*sceneGeometry) bool, set func(*sceneGeometry, *deformationState) *sceneGeometry) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	found := false
	changed := n.editStored(func(g *sceneGeometry, deform *deformationState) *sceneGeometry {
		if !takes(g) {
			return nil
		}
		found = true
		return set(g, deform)
	})
	if !found {
		return errors.New(requires)
	}
	if changed {
		s.changed(false, false)
	}
	return nil
}

// applyInstanceStyle does to every node of root's subtree, root included,
// what setNodeInstanceStyle does to one, passing over the geometry that
// cannot take the style: set returns nil for it.
func (s *Scene) applyInstanceStyle(root NodeID, what string, set func(*sceneGeometry, *deformationState) *sceneGeometry) error {
	if s.nodes[root] == nil {
		return fmt.Errorf("nt3d: unknown %s root %d", what, root)
	}
	changed := false
	s.dirtyStack = append(s.dirtyStack[:0], root)
	for len(s.dirtyStack) > 0 {
		id := s.dirtyStack[len(s.dirtyStack)-1]
		s.dirtyStack = s.dirtyStack[:len(s.dirtyStack)-1]
		n := s.nodes[id]
		s.dirtyStack = append(s.dirtyStack, n.Children...)
		if n.editStored(set) {
			changed = true
		}
	}
	if changed {
		s.changed(false, false)
	}
	return nil
}

// editNodeGeometryMaterial returns a node-owned *sceneGeometry with a
// node-private *Material ready for in-place mutation of per-instance fields
// such as UV and BaseColor. Once detached from SharedGeometry and any earlier
// detached Frame snapshot, subsequent calls return old with zero allocations.
func (s *Scene) editNodeGeometryMaterial(old *sceneGeometry, deform *deformationState) *sceneGeometry {
	g := old
	if g.cpuShared {
		g = cloneSceneGeometry(old)
	}
	if !g.matPrivate || g.Material == nil || g.matSnapEpoch != s.snapshotEpoch {
		if g.Material = cloneMaterial(g.Material); g.Material == nil {
			g.Material = &Material{}
		}
		g.matPrivate = true
		g.matSnapEpoch = s.snapshotEpoch
		if g.posed != nil {
			p := *g.posed
			p.source.Material = g.Material
			g.posed = &p
		}
		if deform != nil {
			deform.base.Material = g.Material
			deform.base.matPrivate = true
			deform.base.matSnapEpoch = s.snapshotEpoch
		}
	} else if deform != nil && deform.base.Material != g.Material {
		deform.base.Material = g.Material
		deform.base.matPrivate = true
		deform.base.matSnapEpoch = s.snapshotEpoch
	}
	return g
}

// Remove deletes a subtree. Root cannot be removed.
func (s *Scene) Remove(id NodeID) error {
	n, ok := s.nodes[id]
	if !ok || id == Root {
		return fmt.Errorf("nt3d: invalid node %d", id)
	}
	parent := s.nodes[n.Parent]
	parent.Children = slices.DeleteFunc(parent.Children, func(v NodeID) bool { return v == id })
	queue := []NodeID{id}
	for len(queue) > 0 {
		at := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		node := s.nodes[at]
		if node.geometry != nil {
			s.geometryCount--
		}
		if node.origin != ([3]float64{}) {
			s.originCount--
		}
		if node.light != nil {
			s.lightCount--
		}
		if len(node.clip) > 0 {
			s.clipped--
		}
		if node.deformation != nil {
			s.deformationCount--
		}
		if node.drawOrder != (DrawOrder{}) {
			s.drawOrdered--
		}
		queue = append(queue, node.Children...)
		delete(s.names, node.Name)
		delete(s.nodes, at)
		delete(s.clips, at)
		delete(s.variants, at)
	}
	s.order = slices.DeleteFunc(s.order, func(v NodeID) bool { return s.nodes[v] == nil })
	s.drawSequence = nil
	s.visibleSeq = s.visibleSeq[:0]
	s.visibleSeqValid = false
	s.changed(true, true)
	s.topologyRevision = s.stateRevision
	return nil
}

// Clear removes every child subtree under Root.
func (s *Scene) Clear() {
	for _, id := range slices.Clone(s.nodes[Root].Children) {
		_ = s.Remove(id)
	}
}

// SetNodeBoundsExcluded controls whether id and its descendants are omitted
// from Scene.Bounds while remaining visible in rendered frames (for example
// debug overlays, gizmos, and reference grids that should not inflate camera
// auto-fit).
func (s *Scene) SetNodeBoundsExcluded(id NodeID, excluded bool) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: unknown node %d", id)
	}
	if n.boundsExcluded != excluded {
		n.boundsExcluded = excluded
		s.changed(false, false)
	}
	return nil
}

// NodeBoundsExcluded reports the local bounds-exclusion flag set on id by
// SetNodeBoundsExcluded.
func (s *Scene) NodeBoundsExcluded(id NodeID) (bool, error) {
	n, ok := s.nodes[id]
	if !ok {
		return false, fmt.Errorf("nt3d: unknown node %d", id)
	}
	return n.boundsExcluded, nil
}

// Bounds returns the world-space bounds of everything visible and not excluded
// by SetNodeBoundsExcluded.
func (s *Scene) Bounds() (b nt3dmath.AABB) {
	_ = s.UpdateDeformations() // On an invalid procedural pose retain the last valid mesh.
	for _, id := range s.order {
		n := s.nodes[id]
		if n.geometry == nil || !s.includedInBounds(id) {
			continue
		}
		world := s.world(id)
		if len(n.lod) > 0 {
			for i := range n.lod {
				if box := geometryWorldBounds(&n.lod[i].geometry.Geometry, world); box.IsValid() {
					b.Include(box.Min)
					b.Include(box.Max)
				}
			}
			continue
		}
		if box := geometryWorldBounds(&n.geometry.Geometry, world); box.IsValid() {
			b.Include(box.Min)
			b.Include(box.Max)
		}
	}
	return
}

func (s *Scene) includedInBounds(id NodeID) bool {
	for {
		n := s.nodes[id]
		if !n.Visible || n.boundsExcluded {
			return false
		}
		if id == Root {
			return true
		}
		id = n.Parent
	}
}

func geometryWorldBounds(g *Geometry, world nt3dmath.Mat4) nt3dmath.AABB {
	box := g.Bounds.Transformed(world)
	if style := g.Billboard; style != nil {
		anchor := world.Point(nt3dmath.Vec3{})
		if style.Pixels {
			// Pixel extents have no camera-independent world size.
			box = nt3dmath.AABB{}
			box.Include(anchor)
		} else if !style.Fixed {
			// A camera-facing quad can turn in every direction about its anchor.
			radius := float32(0)
			for _, v := range g.Vertices {
				radius = max(radius, float32(math.Sqrt(float64(v.Position.Dot(v.Position)))))
			}
			extent := nt3dmath.Vec3{X: radius, Y: radius, Z: radius}
			box = nt3dmath.AABB{}
			box.Include(anchor.Sub(extent))
			box.Include(anchor.Add(extent))
		}
	}
	return box
}
func (s *Scene) visible(id NodeID) bool {
	for {
		n := s.nodes[id]
		if !n.Visible {
			return false
		}
		if id == Root {
			return true
		}
		id = n.Parent
	}
}
