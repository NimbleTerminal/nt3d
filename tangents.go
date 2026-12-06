// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// GenerateTangents returns a copy of g with a tangent frame at each vertex
// for normal mapping, found from its positions, normals, and normal-map
// coordinates (NormalUV when set, else UV) the way MikkTSpace does, with
// that library's default parameters: Blender, the glTF sample exporters,
// and most bakers produce or assume the same frames, so maps baked for
// them look right. Corners are welded by position, normal, and UV, so the
// result does not depend on how the mesh is indexed; around each vertex,
// faces joined through shared edges with the same UV handedness average
// their U directions, weighted by their angle at the vertex.
//
// Each vertex takes the frame of its first corner in index order. A
// vertex that faces of opposite handedness share, across a mirrored UV
// seam, so gets one side's frame: give such vertices to each side
// separately (the glTF loader does). Faces whose UVs collapse take their
// neighbors' frames, or an arbitrary one perpendicular to the normal
// where they have none.
//
// Scenes generate tangents this way for normal-mapped meshes set without
// them, up to MaxMeshTriangles/2 triangles; the renderers use a
// per-triangle basis past that, or for frames built without a scene.
func GenerateTangents(g Geometry) (Geometry, error) {
	if err := g.Validate(); err != nil {
		return Geometry{}, err
	}
	tangents, err := vertexTangents(g)
	if err != nil {
		return Geometry{}, err
	}
	g = g.Clone()
	g.Tangents = tangents
	return g, nil
}

// GenerateCornerTangents is GenerateTangents for a triangle list given
// corner by corner, as loaders hold meshes before indexing them: the
// slices are per corner, of one length, a multiple of three (else nil is
// returned), and the result has one frame per corner. Corners of one
// vertex may differ where MikkTSpace would split it.
func GenerateCornerTangents(positions, normals []nt3dmath.Vec3, uvs []UV) []Tangent {
	if len(positions)%3 != 0 || len(normals) != len(positions) || len(uvs) != len(positions) {
		return nil
	}
	corners := make([]tangentCorner, len(positions))
	for i := range corners {
		corners[i] = tangentCorner{positions[i], normals[i], uvs[i]}
	}
	return cornerTangents(corners)
}

// maxGeneratedIndices is the largest mesh a scene generates tangents
// for: the extension record halves the binding limit in force. Tests lower it.
var maxGeneratedIndices = func() int { return MeshIndexLimit() / 2 }

// generateTangentsOnUpload gives a normal-mapped mesh set on a scene its
// tangents, when it has UVs and none of its own and fits the extension
// record.
func generateTangentsOnUpload(g *Geometry) {
	if g.Material == nil || g.Material.Normal.Map == nil || len(g.Tangents) != 0 || len(g.UV) != len(g.Vertices) || len(g.Indices) == 0 || len(g.Indices) > maxGeneratedIndices() {
		return
	}
	if tangents, err := vertexTangents(*g); err == nil {
		g.Tangents = tangents
	}
}

func canonBits(f float32) uint32 {
	b := math.Float32bits(f)
	if b == 0x80000000 { // -0.0 compares equal to +0.0.
		return 0
	}
	return b
}

func hashCornerAttrs(p, n nt3dmath.Vec3, uv UV) uint64 {
	h := uint64(0x9e3779b97f4a7c15)
	mix := func(v float32) {
		h ^= uint64(canonBits(v))
		h *= 0xbf58476d1ce4e5b9
		h ^= h >> 31
	}
	mix(p.X)
	mix(p.Y)
	mix(p.Z)
	mix(n.X)
	mix(n.Y)
	mix(n.Z)
	mix(uv.U)
	mix(uv.V)
	return h
}

func nextPow2AtLeast(n int) int {
	capPow := 16
	for capPow < n {
		capPow <<= 1
	}
	return capPow
}

// vertexTangents is a valid geometry's generated frames, one per vertex.
func vertexTangents(g Geometry) ([]Tangent, error) {
	if len(g.UV) != len(g.Vertices) || len(g.Indices) == 0 {
		return nil, errors.New("nt3d: tangents need vertex UVs and triangles")
	}
	uv := g.UV
	if len(g.NormalUV) > 0 {
		uv = g.NormalUV
	}

	// Weld the V unique vertices once rather than hashing all 3*F index corners.
	nVerts := len(g.Vertices)
	vertWeld := make([]int32, nVerts)
	var repVerts []int32
	tableSize := nextPow2AtLeast(nVerts * 2)
	mask := uint64(tableSize - 1)
	buckets := make([]int32, tableSize)
	for i := range buckets {
		buckets[i] = -1
	}
	repVerts = make([]int32, 0, nVerts)
	for vi := range nVerts {
		p := g.Vertices[vi].Position
		nrm := g.Vertices[vi].Normal
		tuv := uv[vi]
		slot := hashCornerAttrs(p, nrm, tuv) & mask
		var id int32 = -1
		for {
			cur := buckets[slot]
			if cur < 0 {
				id = int32(len(repVerts))
				repVerts = append(repVerts, int32(vi))
				buckets[slot] = id
				break
			}
			rv := repVerts[cur]
			if g.Vertices[rv].Position == p && g.Vertices[rv].Normal == nrm && uv[rv] == tuv {
				id = cur
				break
			}
			slot = (slot + 1) & mask
		}
		vertWeld[vi] = id
	}

	nCorners := len(g.Indices)
	welded := make([]int32, nCorners)
	for k, idx := range g.Indices {
		welded[k] = vertWeld[idx]
	}

	byCorner := computeWeldedTangents(
		nCorners/3,
		len(repVerts),
		welded,
		func(c int) nt3dmath.Vec3 { return g.Vertices[g.Indices[c]].Position },
		func(c int) nt3dmath.Vec3 { return g.Vertices[g.Indices[c]].Normal },
		func(c int) UV { return uv[g.Indices[c]] },
	)

	out := make([]Tangent, nVerts)
	set := make([]bool, nVerts)
	for k, i := range g.Indices {
		if !set[i] {
			set[i], out[i] = true, byCorner[k]
		}
	}
	for i := range out {
		if !set[i] {
			out[i] = Tangent{perpendicular(g.Vertices[i].Normal), 1}
		}
	}
	return out, nil
}

// tangentCorner is a triangle corner as the tangent generator sees it.
type tangentCorner struct {
	position, normal nt3dmath.Vec3
	uv               UV
}

// tangentFace is what the generator knows of one triangle.
type tangentFace struct {
	os         nt3dmath.Vec3 // Unit dP/du; zero when the UVs collapse.
	orient     bool          // Positive UV area: the frame is right-handed.
	any        bool          // Collapsed UVs: joins any group, contributes nothing.
	degenerate bool          // Two corners at one position: set aside.
	neighbor   [3]int32      // The face across each edge (corner k to k+1), or -1.
	group      [3]int32      // Each corner's group, or -1.
}

type tangentGroup struct {
	tangent nt3dmath.Vec3
	orient  bool
}

// cornerTangents is the frame at each corner of a triangle list (len a
// multiple of three), as MikkTSpace finds it with its default parameters.
func cornerTangents(corners []tangentCorner) []Tangent {
	n := len(corners) / 3
	if n == 0 {
		return nil
	}
	nCorners := 3 * n
	welded := make([]int32, nCorners)
	repCorners := make([]int32, 0, nCorners)
	tableSize := nextPow2AtLeast(nCorners * 2)
	mask := uint64(tableSize - 1)
	buckets := make([]int32, tableSize)
	for i := range buckets {
		buckets[i] = -1
	}
	for i, c := range corners {
		slot := hashCornerAttrs(c.position, c.normal, c.uv) & mask
		var id int32 = -1
		for {
			cur := buckets[slot]
			if cur < 0 {
				id = int32(len(repCorners))
				repCorners = append(repCorners, int32(i))
				buckets[slot] = id
				break
			}
			rc := corners[repCorners[cur]]
			if rc == c {
				id = cur
				break
			}
			slot = (slot + 1) & mask
		}
		welded[i] = id
	}

	return computeWeldedTangents(
		n,
		len(repCorners),
		welded,
		func(c int) nt3dmath.Vec3 { return corners[c].position },
		func(c int) nt3dmath.Vec3 { return corners[c].normal },
		func(c int) UV { return corners[c].uv },
	)
}

func computeWeldedTangents(
	nFaces int,
	nWelded int,
	welded []int32,
	posAt func(int) nt3dmath.Vec3,
	normAt func(int) nt3dmath.Vec3,
	uvAt func(int) UV,
) []Tangent {
	faces := make([]tangentFace, nFaces)
	nonDegenerateEdges := 0
	for f := range nFaces {
		face := &faces[f]
		face.neighbor, face.group = [3]int32{-1, -1, -1}, [3]int32{-1, -1, -1}
		c0, c1, c2 := 3*f, 3*f+1, 3*f+2
		p0, p1, p2 := posAt(c0), posAt(c1), posAt(c2)
		face.degenerate = welded[c0] == welded[c1] || welded[c0] == welded[c2] || welded[c1] == welded[c2] || p0 == p1 || p0 == p2 || p1 == p2
		if !face.degenerate {
			nonDegenerateEdges += 3
		}
		uv0, uv1, uv2 := uvAt(c0), uvAt(c1), uvAt(c2)
		d1, d2 := p1.Sub(p0), p2.Sub(p0)
		t21, t31 := UV{uv1.U - uv0.U, uv1.V - uv0.V}, UV{uv2.U - uv0.U, uv2.V - uv0.V}
		area := t21.U*t31.V - t21.V*t31.U
		os := d1.Scale(t31.V).Sub(d2.Scale(t21.V))
		ot := d2.Scale(t21.U).Sub(d1.Scale(t31.U))
		face.orient = area > 0
		face.any = true
		if area != 0 {
			sign := float32(-1)
			if face.orient {
				sign = 1
			}
			if os.Dot(os) > 0 && ot.Dot(ot) > 0 {
				face.os, face.any = os.Normalize().Scale(sign), false
			}
		}
	}

	// Pair opposite directed edges (a -> b with b -> a) in FIFO corner order
	// using flat open-addressed edge buckets + singly-linked half-edge chains.
	if nonDegenerateEdges > 0 {
		edgeTableSize := nextPow2AtLeast(nonDegenerateEdges * 2)
		edgeMask := uint64(edgeTableSize - 1)
		edgeKey := make([]uint64, edgeTableSize)
		edgeHead := make([]int32, edgeTableSize)
		edgeTail := make([]int32, edgeTableSize)
		for i := range edgeHead {
			edgeHead[i] = -1
		}
		edgeNext := make([]int32, 3*nFaces)
		for i := range edgeNext {
			edgeNext[i] = -1
		}

		hashEdge := func(a, b int32) uint64 {
			k := uint64(uint32(a))<<32 | uint64(uint32(b))
			h := (k ^ (k >> 30)) * 0xbf58476d1ce4e5b9
			h = (h ^ (h >> 27)) * 0x94d049bb133111eb
			return h ^ (h >> 31)
		}

		for f := range nFaces {
			if faces[f].degenerate {
				continue
			}
			base := 3 * f
			for k := range 3 {
				he := int32(base + k)
				a, b := welded[base+k], welded[base+(k+1)%3]
				key := uint64(uint32(a))<<32 | uint64(uint32(b))
				slot := hashEdge(a, b) & edgeMask
				for {
					if edgeHead[slot] < 0 {
						edgeKey[slot] = key
						edgeHead[slot] = he
						edgeTail[slot] = he
						break
					}
					if edgeKey[slot] == key {
						edgeNext[edgeTail[slot]] = he
						edgeTail[slot] = he
						break
					}
					slot = (slot + 1) & edgeMask
				}
			}
		}

		for f := range nFaces {
			if faces[f].degenerate {
				continue
			}
			base := 3 * f
			for k := range 3 {
				if faces[f].neighbor[k] >= 0 {
					continue
				}
				// Look up reverse directed edge (b -> a).
				b, a := welded[base+(k+1)%3], welded[base+k]
				revKey := uint64(uint32(b))<<32 | uint64(uint32(a))
				slot := hashEdge(b, a) & edgeMask
				// -1 is an empty slot and ends the probe. -2 is a consumed
				// key left in place so the chain stays intact: keep walking.
				for {
					if edgeHead[slot] == -1 {
						break
					}
					if edgeHead[slot] == -2 {
						slot = (slot + 1) & edgeMask
						continue
					}
					if edgeKey[slot] == revKey {
						for he := edgeHead[slot]; he >= 0; he = edgeNext[he] {
							sf, sk := int(he)/3, int(he)%3
							if sf != f && faces[sf].neighbor[sk] < 0 {
								faces[f].neighbor[k], faces[sf].neighbor[sk] = int32(sf), int32(f)
								// Advance head past consumed prefix so dense multi-edges stay O(1).
								for edgeHead[slot] >= 0 {
									hf, hk := int(edgeHead[slot])/3, int(edgeHead[slot])%3
									if faces[hf].neighbor[hk] < 0 {
										break
									}
									edgeHead[slot] = edgeNext[edgeHead[slot]]
									if edgeHead[slot] < 0 {
										// Keep revKey occupied as sentinel (-2) so linear probe chains remain intact.
										edgeHead[slot] = -2
										break
									}
								}
								break
							}
						}
						break
					}
					slot = (slot + 1) & edgeMask
				}
			}
		}
	}

	// Around each welded corner, faces joined through edges with the same
	// handedness form a group and accumulate their angle-weighted tangent in place.
	groups := make([]tangentGroup, 0, nWelded)
	stack := make([]int32, 0, 16)

	project := func(v, n nt3dmath.Vec3) nt3dmath.Vec3 {
		v = v.Sub(n.Scale(n.Dot(v)))
		if v.Dot(v) > 0 {
			return v.Normalize()
		}
		return v
	}
	cornerOf := func(f int, vertex int32) int {
		base := 3 * f
		if welded[base] == vertex {
			return 0
		}
		if welded[base+1] == vertex {
			return 1
		}
		if welded[base+2] == vertex {
			return 2
		}
		return -1
	}

	for f := range nFaces {
		if faces[f].degenerate || faces[f].any {
			continue
		}
		for i := range 3 {
			if faces[f].group[i] >= 0 {
				continue
			}
			gi := int32(len(groups))
			vtx := welded[3*f+i]
			orient := faces[f].orient
			var sum nt3dmath.Vec3

			stack = append(stack[:0], int32(f))
			for len(stack) > 0 {
				t := int(stack[len(stack)-1])
				stack = stack[:len(stack)-1]
				if t < 0 {
					continue
				}
				j := cornerOf(t, vtx)
				if j < 0 || faces[t].group[j] >= 0 {
					continue
				}
				if faces[t].any && faces[t].group == [3]int32{-1, -1, -1} {
					faces[t].orient = orient
				}
				if faces[t].orient != orient {
					continue
				}
				faces[t].group[j] = gi
				if !faces[t].any {
					cIdx := 3*t + j
					prevIdx := 3*t + (j+2)%3
					nextIdx := 3*t + (j+1)%3
					cPos, cNorm := posAt(cIdx), normAt(cIdx)
					os := project(faces[t].os, cNorm)
					v1 := project(posAt(prevIdx).Sub(cPos), cNorm)
					v2 := project(posAt(nextIdx).Sub(cPos), cNorm)
					angle := math.Acos(float64(min(1, max(-1, v1.Dot(v2)))))
					sum = sum.Add(os.Scale(float32(angle)))
				}
				stack = append(stack, faces[t].neighbor[j], faces[t].neighbor[(j+2)%3])
			}

			var tan nt3dmath.Vec3
			if sum.Dot(sum) > 0 {
				tan = sum.Normalize()
			}
			groups = append(groups, tangentGroup{tangent: tan, orient: orient})
		}
	}

	out := make([]Tangent, 3*nFaces)
	byVertex := make([]Tangent, nWelded)
	hasByVertex := make([]bool, nWelded)

	for f := range nFaces {
		base := 3 * f
		for i := range 3 {
			gi := faces[f].group[i]
			if gi < 0 {
				continue
			}
			corner := base + i
			t := Tangent{Direction: groups[gi].tangent, W: -1}
			if groups[gi].orient {
				t.W = 1
			}
			if t.Direction == (nt3dmath.Vec3{}) {
				t.Direction = perpendicular(normAt(corner))
			}
			out[corner] = t
			w := welded[corner]
			if !hasByVertex[w] {
				hasByVertex[w] = true
				byVertex[w] = t
			}
		}
	}
	for f := range nFaces {
		base := 3 * f
		for i := range 3 {
			if faces[f].group[i] >= 0 {
				continue
			}
			corner := base + i
			w := welded[corner]
			if hasByVertex[w] {
				out[corner] = byVertex[w]
			} else {
				out[corner] = Tangent{Direction: perpendicular(normAt(corner)), W: 1}
			}
		}
	}
	return out
}

// perpendicular is a unit vector perpendicular to n: an arbitrary frame
// where the UVs give none. A zero normal takes +X.
func perpendicular(n nt3dmath.Vec3) nt3dmath.Vec3 {
	if n.Dot(n) == 0 {
		return nt3dmath.Vec3{X: 1}
	}
	axis := nt3dmath.Vec3{X: 1}
	if abs(n.Y) < abs(n.X) && abs(n.Y) <= abs(n.Z) {
		axis = nt3dmath.Vec3{Y: 1}
	} else if abs(n.Z) < abs(n.X) {
		axis = nt3dmath.Vec3{Z: 1}
	}
	return n.Cross(axis).Normalize()
}
