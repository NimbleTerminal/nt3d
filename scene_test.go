// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"math"
	"nimbleterminal.dev/nt3d/math"
	"strconv"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func frame(t *testing.T, s *Scene) Frame {
	t.Helper()
	f, err := s.Frame(DefaultCamera(), 200, 120)
	check(t, err)
	return f
}
func pointGeometry() Geometry {
	return Geometry{Points: []Point{{Radius: 4, Color: color.RGBA{255, 0, 0, 255}, Datum: 42}}}
}
func TestHierarchyAndTransactions(t *testing.T) {
	s := NewScene()
	parent, err := s.Add(Root, "group")
	check(t, err)
	id, err := s.SetGeometry("point", pointGeometry())
	check(t, err)
	check(t, s.Reparent(id, parent))
	check(t, s.SetTransform(parent, nt3dmath.Translation(nt3dmath.Vec3{X: 2})))
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{Y: 3})))
	f := frame(t, s)
	if p := f.Draws[0].World.Point(nt3dmath.Vec3{}); p != (nt3dmath.Vec3{X: 2, Y: 3}) {
		t.Fatal(p)
	}
	revision := s.Revision()
	if err = s.Reparent(parent, id); err == nil {
		t.Fatal("cycle accepted")
	}
	if revision != s.Revision() {
		t.Fatal("failed edit changed scene")
	}
	for _, m := range []nt3dmath.Mat4{{}, nt3dmath.Scaling(nt3dmath.Vec3{X: -1, Y: 1, Z: 1})} {
		if s.SetTransform(id, m) == nil {
			t.Fatal("invalid transform accepted")
		}
	}
	node, _ := s.Node(parent)
	node.Children[0] = 999
	if n, _ := s.Node(parent); n.Children[0] != id {
		t.Fatal("mutable children escaped")
	}
	check(t, s.SetVisible(parent, false))
	hidden := frame(t, s)
	if !hidden.Draws[0].Hidden || s.Bounds().IsValid() {
		t.Fatal("hidden parent")
	}
	if hidden.Revision != f.Revision {
		t.Fatal("visibility invalidated meshes")
	}
	check(t, s.SetVisible(parent, true))
	check(t, s.SetTransform(parent, nt3dmath.Identity()))
	moved := frame(t, s)
	if moved.Revision != f.Revision {
		t.Fatal("transform invalidated meshes")
	}
	if f.Draws[0].World[12] != 2 {
		t.Fatal("old frame mutated")
	}
	check(t, s.Remove(parent))
	if _, ok := s.Node(id); ok {
		t.Fatal("subtree survived")
	}
	newID, err := s.Add(Root, "point")
	check(t, err)
	if newID == id {
		t.Fatal("ID reused")
	}
	if s.Remove(Root) == nil {
		t.Fatal("root removed")
	}
}
func TestGeometryAndTextureSnapshotOwnership(t *testing.T) {
	s := NewScene()
	g, err := BuildHeightfield(Heightfield{NX: 3, NY: 3, MinX: -1, MaxX: 1, MinY: -1, MaxY: 1, Sampler: func(x, y float32) float32 { return x + y }, Material: &Material{Shading: ShadeUnlit, Texture: testTexture(t, color.RGBA{255, 0, 0, 255})}})
	check(t, err)
	_, err = s.SetGeometry("terrain", g)
	check(t, err)
	before := frame(t, s)
	g.Vertices[0].Position.X = 999
	g.Indices[0] = 999
	g.Material.Shading = ShadePhong
	if before.Draws[0].Geometry.Vertices[0].Position.X == 999 || before.Draws[0].Geometry.Indices[0] == 999 || !before.Draws[0].Geometry.Material.unlit() {
		t.Fatal("caller storage retained")
	}
	green := testTexture(t, color.RGBA{0, 255, 0, 255})
	check(t, s.SetNodeTexture(named(t, s, "terrain"), green))
	after := frame(t, s)
	if before.Revision != after.Revision || before.TextureRevision == after.TextureRevision {
		t.Fatal("wrong texture revisions")
	}
	if before.Draws[0].Geometry.Material.Texture == green || after.Draws[0].Geometry.Material.Texture != green {
		t.Fatal("texture snapshot mutated")
	}
	if &before.Draws[0].Geometry.Vertices[0] != &after.Draws[0].Geometry.Vertices[0] {
		t.Fatal("texture change copied mesh")
	}
	revision := s.Revision()
	bad := pointGeometry()
	bad.Points[0].Position.X = float32(math.NaN())
	if _, err = s.SetGeometry("bad", bad); err == nil {
		t.Fatal("NaN accepted")
	}
	if _, ok := s.Find("bad"); ok || s.Revision() != revision {
		t.Fatal("failed setter mutated scene")
	}
	other := NewScene()
	_, err = other.SetGeometry("terrain", pointGeometry())
	check(t, err)
	if frame(t, other).Revision == after.Revision {
		t.Fatal("cross-scene GPU cache collision")
	}
}
func TestHeightfieldNormalsAndClippedUV(t *testing.T) {
	g, err := BuildHeightfield(Heightfield{NX: 4, NY: 3, MinX: -1, MaxX: 1, MinY: -1, MaxY: 1, Sampler: func(x, y float32) float32 { return x + y }})
	check(t, err)
	if len(g.Vertices) != 12 || len(g.Indices) != 36 {
		t.Fatal("topology")
	}
	want := nt3dmath.Vec3{X: -1, Y: -1, Z: 1}.Normalize()
	for _, v := range g.Vertices {
		if v.Normal.Sub(want).Dot(v.Normal.Sub(want)) > 1e-6 {
			t.Fatal(v.Normal)
		}
	}
	if g.UV[0] != (UV{0, 1}) || g.UV[len(g.UV)-1] != (UV{1, 0}) {
		t.Fatal("UV orientation")
	}
	var box nt3dmath.AABB
	box.Include(nt3dmath.Vec3{X: -.5, Y: -.5, Z: -2})
	box.Include(nt3dmath.Vec3{X: .5, Y: .5, Z: 2})
	clipped, err := Clip(g, box)
	check(t, err)
	if len(clipped.Vertices) == 0 || len(clipped.UV) != len(clipped.Vertices) {
		t.Fatal("clipped UVs missing")
	}
	for _, v := range clipped.Vertices {
		if !contains(box, v.Position) {
			t.Fatal(v.Position)
		}
	}
}
func TestPickTransformedPrimitives(t *testing.T) {
	for _, kind := range []Primitive{PointPrimitive, TrianglePrimitive, BoxPrimitive, LinePrimitive, ArrowPrimitive} {
		t.Run([]string{"point", "triangle", "box", "line", "arrow"}[kind], func(t *testing.T) {
			s := NewScene()
			g := Geometry{}
			white := color.RGBA{255, 255, 255, 255}
			switch kind {
			case PointPrimitive:
				g = pointGeometry()
			case TrianglePrimitive:
				g.Vertices = []Vertex{{Position: nt3dmath.Vec3{X: -.3, Y: -.3}, Color: white}, {Position: nt3dmath.Vec3{X: .3, Y: -.3}, Color: white}, {Position: nt3dmath.Vec3{Y: .3}, Color: white}}
				g.Indices = []uint32{0, 1, 2}
			case BoxPrimitive:
				g.Boxes = []Box{{Min: nt3dmath.Vec3{X: -.1, Y: -.1, Z: -.1}, Size: nt3dmath.Vec3{X: .2, Y: .2, Z: .2}, Datum: 42}}
			case LinePrimitive:
				g.Lines = []Vertex{{Position: nt3dmath.Vec3{X: -.3}}, {Position: nt3dmath.Vec3{X: .3}}}
			case ArrowPrimitive:
				g.Arrows = []Arrow{{Start: nt3dmath.Vec3{X: -.3}, End: nt3dmath.Vec3{X: .3}, Width: 2, HeadSize: 8, Datum: 42}}
			}
			id, err := s.SetGeometry("object", g)
			check(t, err)
			transform := nt3dmath.Translation(nt3dmath.Vec3{X: .4, Y: .1}).Mul(nt3dmath.RotationZ(.7)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 1.4, Y: .8, Z: 2}))
			check(t, s.SetTransform(id, transform))
			camera := DefaultCamera()
			camera.Elevation = 70
			f, err := s.Frame(camera, 320, 240)
			check(t, err)
			x, y, _, ok := f.Matrix.Project(transform.Point(nt3dmath.Vec3{}), 320, 240)
			if !ok {
				t.Fatal("target outside")
			}
			hit := s.Pick(camera, f, x, y, 3)
			if hit == nil || hit.Node != id || hit.Primitive != kind {
				t.Fatalf("wrong pick %#v", hit)
			}
			if kind == PointPrimitive || kind == BoxPrimitive || kind == ArrowPrimitive {
				if hit.Datum != 42 {
					t.Fatal("lost datum")
				}
			}
			check(t, s.SetVisible(id, false))
			f, err = s.Frame(camera, 320, 240)
			check(t, err)
			if s.Pick(camera, f, x, y, 3) != nil {
				t.Fatal("hidden pick")
			}
		})
	}
}

// frameScene is a scene of n nodes showing one shared mesh, two groups deep,
// and with origin, placed by float64 node origins as geographic scenes are.
func frameScene(tb testing.TB, n int, origin bool) *Scene {
	tb.Helper()
	fail := func(err error) {
		tb.Helper()
		if err != nil {
			tb.Fatal(err)
		}
	}
	box, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}})
	fail(err)
	shared, err := NewSharedGeometry(box)
	fail(err)
	s := NewScene()
	outer, err := s.Add(Root, "outer")
	fail(err)
	inner, err := s.Add(outer, "inner")
	fail(err)
	for i := range n {
		id, err := s.Add(inner, "node"+strconv.Itoa(i))
		fail(err)
		fail(s.SetNodeShared(id, shared))
		if origin {
			fail(s.SetNodeOrigin(id, [3]float64{float64(i), 500_000, 4_000_000}))
		}
	}
	return s
}

// A frame allocates its slices once, whatever the scene holds: a node costs
// its entries in them, and nothing of its own. Frames are made every time a
// view is drawn, so a per-node allocation is garbage at the frame rate.
func TestSceneFrameAllocationsDoNotGrowWithNodes(t *testing.T) {
	for _, origin := range []bool{false, true} {
		camera := DefaultCamera()
		if origin {
			camera.Origin = [3]float64{0, 500_000, 4_000_000}
		}
		allocs := func(n int) float64 {
			s := frameScene(t, n, origin)
			return testing.AllocsPerRun(5, func() {
				if f, err := s.Frame(camera, 200, 120); err != nil || len(f.Draws) != n {
					t.Fatalf("frame of %d: %v", n, err)
				}
			})
		}
		// A handful of slices, a hundred nodes or a thousand.
		if few, many := allocs(100), allocs(1000); few > 8 || many > 8 {
			t.Errorf("origin=%v: %v allocations for 1000 nodes, %v for 100", origin, many, few)
		}
	}
}

func BenchmarkSceneFrame(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		for _, origin := range []bool{false, true} {
			b.Run(fmt.Sprintf("nodes=%d/origin=%v", n, origin), func(b *testing.B) {
				s := frameScene(b, n, origin)
				camera := DefaultCamera()
				b.ReportAllocs()
				for b.Loop() {
					if _, err := s.Frame(camera, 640, 480); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// A tree deeper than the array world transforms walk ancestors in still
// composes every level, with and without float64 node origins.
func TestWorldTransformOfDeepTree(t *testing.T) {
	const depth = 40
	for _, origin := range []bool{false, true} {
		s := NewScene()
		parent := Root
		for i := range depth {
			id, err := s.Add(parent, "level"+strconv.Itoa(i))
			check(t, err)
			check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 1})))
			if origin {
				check(t, s.SetNodeOrigin(id, [3]float64{0, 2, 0}))
			}
			parent = id
		}
		n, ok := s.Node(parent)
		want := nt3dmath.Vec3{X: depth}
		if origin {
			want.Y = 2 * depth
		}
		if got := n.World.Point(nt3dmath.Vec3{}); !ok || got != want {
			t.Fatalf("origin=%v: deepest node at %v, want %v", origin, got, want)
		}
		if p, ok := s.NodeWorldPosition(parent); !ok || p != [3]float64{float64(want.X), float64(want.Y), 0} {
			t.Fatalf("origin=%v: deepest node world position %v", origin, p)
		}
	}
}

func TestNonCloningNodeAccessorsZeroAllocs(t *testing.T) {
	s := NewScene()
	topo0 := s.TopologyRevision()
	group, err := s.Add(Root, "parent-group")
	check(t, err)
	if s.TopologyRevision() == topo0 {
		t.Fatal("Add did not advance TopologyRevision")
	}
	child, err := s.SetGeometry("leaf-mesh", pointGeometry())
	check(t, err)
	topo1 := s.TopologyRevision()
	check(t, s.Reparent(child, group))
	topo2 := s.TopologyRevision()
	if topo2 == topo1 {
		t.Fatal("Reparent did not advance TopologyRevision")
	}
	local := nt3dmath.Translation(nt3dmath.Vec3{X: 3, Y: -2, Z: 5})
	check(t, s.SetTransform(group, local))
	check(t, s.SetVisible(group, false))
	if s.TopologyRevision() != topo2 {
		t.Fatal("SetTransform/SetVisible advanced TopologyRevision")
	}

	if p, ok := s.NodeParent(Root); !ok || p != Root {
		t.Fatalf("NodeParent(Root) = (%d, %v), want (Root, true)", p, ok)
	}
	if p, ok := s.NodeParent(child); !ok || p != group {
		t.Fatalf("NodeParent(child) = (%d, %v), want (%d, true)", p, ok, group)
	}
	if name, ok := s.NodeName(group); !ok || name != "parent-group" {
		t.Fatalf("NodeName(group) = (%q, %v), want (\"parent-group\", true)", name, ok)
	}
	if m, ok := s.NodeTransform(group); !ok || m != local {
		t.Fatalf("NodeTransform(group) = (%v, %v), want (%v, true)", m, ok, local)
	}
	if _, ok := s.NodeParent(999999); ok {
		t.Fatal("NodeParent accepted unknown NodeID")
	}
	if _, ok := s.NodeName(999999); ok {
		t.Fatal("NodeName accepted unknown NodeID")
	}
	if _, ok := s.NodeTransform(999999); ok {
		t.Fatal("NodeTransform accepted unknown NodeID")
	}

	allocs := testing.AllocsPerRun(20, func() {
		_, _ = s.NodeParent(group)
		_, _ = s.NodeParent(child)
		_, _ = s.NodeName(group)
		_, _ = s.NodeTransform(group)
		_, _ = s.NodeWorldTransform(child)
	})
	if allocs != 0 {
		t.Fatalf("non-cloning node accessors allocated %.1f objects/run, want 0", allocs)
	}

	check(t, s.Remove(child))
	topo3 := s.TopologyRevision()
	if topo3 == topo2 {
		t.Fatal("Remove did not advance TopologyRevision")
	}
	s.Clear()
	topo4 := s.TopologyRevision()
	if topo4 == topo3 {
		t.Fatal("Clear of non-empty scene did not advance TopologyRevision")
	}
	s.Clear()
	if s.TopologyRevision() != topo4 {
		t.Fatal("Clear of empty scene advanced TopologyRevision")
	}
}

// SetTransform on a multi-child hierarchy reuses internal validation scratch
// memory with zero heap allocations per call, short-circuits unchanged local
// matrices without advancing Scene.Revision, and restores the previous local
// matrix atomically on singular or overflowing transforms.
func TestSetTransformMultiChildZeroAllocAndNoOpShortCircuit(t *testing.T) {
	s := NewScene()
	chassis, err := s.Add(Root, "chassis")
	check(t, err)
	for i := range 4 {
		wheel, err := s.Add(chassis, fmt.Sprintf("wheel-%d", i))
		check(t, err)
		check(t, s.SetTransform(wheel, nt3dmath.Translation(nt3dmath.Vec3{X: float32(i)})))
		hub, err := s.Add(wheel, fmt.Sprintf("hub-%d", i))
		check(t, err)
		check(t, s.SetTransform(hub, nt3dmath.Scaling(nt3dmath.Vec3{X: 0.5, Y: 0.5, Z: 0.5})))
	}

	pose := nt3dmath.Translation(nt3dmath.Vec3{X: 4, Y: -2, Z: 1})
	check(t, s.SetTransform(chassis, pose))
	rev := s.Revision()

	// Writing an identical local transform is a no-op and leaves Revision unchanged.
	check(t, s.SetTransform(chassis, pose))
	if s.Revision() != rev {
		t.Fatalf("unchanged SetTransform advanced Revision from %d to %d", rev, s.Revision())
	}

	step := float32(0)
	allocs := testing.AllocsPerRun(100, func() {
		step += 0.01
		if err := s.SetTransform(chassis, nt3dmath.Translation(nt3dmath.Vec3{X: step, Y: 1, Z: 2})); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("multi-child SetTransform AllocsPerRun = %v, want 0", allocs)
	}

	lastValid, _ := s.NodeTransform(chassis)
	if s.SetTransform(chassis, nt3dmath.Mat4{}) == nil {
		t.Fatal("SetTransform accepted zero matrix")
	}
	if got, _ := s.NodeTransform(chassis); got != lastValid {
		t.Fatalf("failed SetTransform mutated Local: got %v, want %v", got, lastValid)
	}
}

// SetNodeBoundsExcluded excludes a node and its descendants from Scene.Bounds
// while keeping them visible in rendered frames, and NodeBoundsExcluded reports
// the node's own exclusion flag.
func TestSetNodeBoundsExcludedSubtreeAndVisibility(t *testing.T) {
	s := NewScene()
	cube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, Color: white})
	check(t, err)
	_, err = s.SetGeometry("subject", cube)
	check(t, err)

	debugGroup, err := s.Add(Root, "debug")
	check(t, err)
	grid := Geometry{
		Lines: []Vertex{
			{Position: nt3dmath.Vec3{X: -1000, Y: -1000}, Color: white},
			{Position: nt3dmath.Vec3{X: 1000, Y: 1000}, Color: white},
		},
	}
	gridID, err := s.Add(debugGroup, "grid")
	check(t, err)
	check(t, s.SetNodeGeometry(gridID, grid))

	lodGizmo, err := s.Add(debugGroup, "lod-gizmo")
	check(t, err)
	farCube, err := BuildCuboid(Cuboid{Size: nt3dmath.Vec3{X: 2, Y: 2, Z: 2}, Color: white})
	check(t, err)
	check(t, s.SetLOD(lodGizmo, []LODLevel{{MaxDistance: 0, Geometry: farCube}}))
	check(t, s.SetTransform(lodGizmo, nt3dmath.Translation(nt3dmath.Vec3{X: 500})))

	if b := s.Bounds(); b.Min.X > -999 || b.Max.X < 999 {
		t.Fatalf("initial Bounds = %+v, want grid extent [-1000, 1000]", b)
	}
	if ex, err := s.NodeBoundsExcluded(debugGroup); err != nil || ex {
		t.Fatalf("initial NodeBoundsExcluded = (%v, %v), want (false, nil)", ex, err)
	}

	check(t, s.SetNodeBoundsExcluded(debugGroup, true))
	revAfter := s.Revision()
	// No-op repeat does not advance Revision.
	check(t, s.SetNodeBoundsExcluded(debugGroup, true))
	if s.Revision() != revAfter {
		t.Fatal("unchanged SetNodeBoundsExcluded advanced Revision")
	}
	if ex, err := s.NodeBoundsExcluded(debugGroup); err != nil || !ex {
		t.Fatalf("NodeBoundsExcluded(debugGroup) = (%v, %v), want (true, nil)", ex, err)
	}
	if ex, err := s.NodeBoundsExcluded(gridID); err != nil || ex {
		t.Fatalf("NodeBoundsExcluded(gridID) = (%v, %v), want local (false, nil)", ex, err)
	}

	// Children added under an excluded parent inherit bounds exclusion automatically.
	lateGizmo, err := s.Add(debugGroup, "late-gizmo")
	check(t, err)
	check(t, s.SetNodeGeometry(lateGizmo, farCube))
	check(t, s.SetTransform(lateGizmo, nt3dmath.Translation(nt3dmath.Vec3{Y: 800})))

	wantSubject := nt3dmath.AABB{
		Min: nt3dmath.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		Max: nt3dmath.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	}
	if got := s.Bounds(); got.Min != wantSubject.Min || got.Max != wantSubject.Max {
		t.Fatalf("Bounds with excluded debug subtree = %+v, want %+v", got, wantSubject)
	}

	// Excluded nodes still appear visible in rendered frames.
	f, err := s.StillFrame(DefaultCamera(), 64, 64)
	check(t, err)
	seenGrid := false
	for _, d := range f.Draws {
		if d.Node == gridID && !d.Hidden {
			seenGrid = true
		}
	}
	if !seenGrid {
		t.Fatal("bounds-excluded grid node was hidden from StillFrame")
	}

	// Clearing exclusion restores the full scene bounds.
	check(t, s.SetNodeBoundsExcluded(debugGroup, false))
	if b := s.Bounds(); b.Min.X > -999 || b.Max.X < 999 || b.Max.Y < 800 {
		t.Fatalf("restored Bounds = %+v, want debug extents restored", b)
	}

	if s.SetNodeBoundsExcluded(999999, true) == nil {
		t.Fatal("SetNodeBoundsExcluded accepted unknown node")
	}
	if _, err := s.NodeBoundsExcluded(999999); err == nil {
		t.Fatal("NodeBoundsExcluded accepted unknown node")
	}
}
