// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"
	"slices"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// ErrClip reports clip planes that cannot mean anything: too many of them,
// one without a normal, or more different sets in a frame than a frame
// draws with.
var ErrClip = errors.New("nt3d: invalid clip planes")

const (
	// MaxClipPlanes is the most clip planes a node, or a draw, has.
	MaxClipPlanes = 6
	// MaxClipSets is the most different sets of clip planes one frame draws
	// with. A set is one node's planes: every draw under that node shares
	// it, however many they are.
	MaxClipSets = 8
)

// ClipPlane is a plane that cuts what is drawn: only where Normal·p ≥ Offset
// is anything drawn. Normal need not be a unit vector. It is in the local
// coordinates of what it clips: a volume's, as VolumeStyle.Clip, or a
// node's, as Scene.SetNodeClip.
//
// A volume's plane that is Facing turns with the camera instead of staying
// with the volume: it is square to the view, Normal is not read, and
// Offset is how far beyond the center of the volume's bounds it lies along
// the view, in local units: what is nearer the camera than that is cut
// away. Resolve gives the fixed plane a facing one is for a camera, to
// lock it in place, or to give to a node, whose planes are fixed.
type ClipPlane struct {
	Normal nt3dmath.Vec3
	Offset float32
	Facing bool
}

// VolumeClip is a ClipPlane, under the name it had when only volumes were
// clipped.
type VolumeClip = ClipPlane

func (c ClipPlane) validate() error {
	if !finiteVec(c.Normal) || !validFloat(c.Offset) || c.Normal == (nt3dmath.Vec3{}) && !c.Facing {
		return fmt.Errorf("%w: a plane needs a finite, nonzero normal, unless it is Facing, and a finite offset", ErrVolume)
	}
	return nil
}

// Resolve is the plane as it lies in a volume's local coordinates when
// seen along a direction: a plane that is not Facing is itself, and one
// that is becomes the fixed plane square to toward, the view direction in
// the volume's local coordinates, at its Offset beyond the center of
// bounds. Frame.VolumeView gives a frame's view direction for a node.
func (c ClipPlane) Resolve(bounds nt3dmath.AABB, toward nt3dmath.Vec3) ClipPlane {
	if !c.Facing {
		return c
	}
	n := toward.Normalize()
	return ClipPlane{Normal: n, Offset: n.Dot(bounds.Min.Add(bounds.Max).Scale(.5)) + c.Offset}
}

// Transformed is the plane as it lies after m moves what it clips: the
// plane of the points m takes the plane's own to. It reports false when m
// cannot be inverted. A Facing plane has no place of its own to move.
func (c ClipPlane) Transformed(m nt3dmath.Mat4) (ClipPlane, bool) {
	inverse, ok := m.InverseAffine()
	if !ok || c.Facing {
		return c, false
	}
	// Normal·(inverse·p) ≥ Offset, as a plane of p.
	n := nt3dmath.Vec3{
		X: c.Normal.X*inverse[0] + c.Normal.Y*inverse[1] + c.Normal.Z*inverse[2],
		Y: c.Normal.X*inverse[4] + c.Normal.Y*inverse[5] + c.Normal.Z*inverse[6],
		Z: c.Normal.X*inverse[8] + c.Normal.Y*inverse[9] + c.Normal.Z*inverse[10],
	}
	offset := c.Offset - (c.Normal.X*inverse[12] + c.Normal.Y*inverse[13] + c.Normal.Z*inverse[14])
	if !finiteVec(n) || !validFloat(offset) || n == (nt3dmath.Vec3{}) {
		return c, false
	}
	return ClipPlane{Normal: n, Offset: offset}, true
}

// cuts reports whether the plane cuts a point away.
func (c *ClipPlane) cuts(p nt3dmath.Vec3) bool { return c.Normal.Dot(p) < c.Offset }

// validateClip checks a node's or a draw's clip planes.
func validateClip(planes []ClipPlane) error {
	if len(planes) > MaxClipPlanes {
		return fmt.Errorf("%w: %d planes, more than MaxClipPlanes (%d)", ErrClip, len(planes), MaxClipPlanes)
	}
	for _, p := range planes {
		if !finiteVec(p.Normal) || !validFloat(p.Offset) || p.Normal == (nt3dmath.Vec3{}) {
			return fmt.Errorf("%w: a plane needs a finite, nonzero normal and a finite offset", ErrClip)
		}
		if p.Facing {
			return fmt.Errorf("%w: a node's planes are fixed: Resolve a Facing one against the volume it follows", ErrClip)
		}
	}
	return nil
}

// SetNodeClip cuts id, and every node under it that has no planes of its
// own, by planes in id's local coordinates: at most MaxClipPlanes, and nil
// for none. Where a plane cuts, nothing of the node is drawn, picked or
// casts a shadow: triangles, boxes and volumes are cut across, with
// everything along the cut as it would be on the whole surface; lines and
// arrows end where the plane crosses them; a point is cut whole, where its
// center is; and an outline is cut with the surface it outlines. Gaussian
// splats are not cut, and a geometry with a shader hook casts its whole
// shadow.
//
// The planes are drawing state, like a transform. Setting them uploads no
// geometry, however large the meshes under id, so a plane can follow a
// pointer. A volume and the surfaces that belong with it are cut together
// by clipping a node above them all; the volume's own VolumeStyle.Clip
// planes cut it besides.
func (s *Scene) SetNodeClip(id NodeID, planes []ClipPlane) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: invalid node %d", id)
	}
	if err := validateClip(planes); err != nil {
		return err
	}
	if slices.Equal(n.clip, planes) {
		return nil
	}
	switch {
	case len(n.clip) == 0 && len(planes) > 0:
		s.clipped++
	case len(n.clip) > 0 && len(planes) == 0:
		s.clipped--
	}
	n.clip, n.clipWorld = slices.Clone(planes), nil
	s.changed(false, false)
	return nil
}

// SetNodeOnTop draws a node's lines, arrows and points over everything
// else in the picture, whatever is in front of them, surfaces and volumes
// alike: a mark that must stay in sight, such as a crosshair or the
// handle of a control. They are drawn as if at the camera's near plane,
// in the order the scene draws them among themselves, and are picked
// before anything they are drawn over. A node's triangles, boxes and
// Gaussian splats are drawn where they are whatever this says. It applies
// to the node alone, not to those under it.
func (s *Scene) SetNodeOnTop(id NodeID, onTop bool) error {
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("nt3d: invalid node %d", id)
	}
	if n.onTop != onTop {
		n.onTop = onTop
		s.changed(false, false)
	}
	return nil
}

// NodeOnTop reports whether SetNodeOnTop has put id's lines and points on top.
func (s *Scene) NodeOnTop(id NodeID) (bool, error) {
	n, ok := s.nodes[id]
	if !ok {
		return false, fmt.Errorf("nt3d: invalid node %d", id)
	}
	return n.onTop, nil
}

// NodeClip returns the planes SetNodeClip set on id itself: nil when it is
// cut by an ancestor's, or not at all.
func (s *Scene) NodeClip(id NodeID) ([]ClipPlane, error) {
	n, ok := s.nodes[id]
	if !ok {
		return nil, fmt.Errorf("nt3d: invalid node %d", id)
	}
	return slices.Clone(n.clip), nil
}

// clipOf is the planes that cut id, in the frame's space: its own, or its
// nearest ancestor's that has any. The slice is not written to again: a
// frame keeps it.
func (s *Scene) clipOf(id NodeID, frameOrigin [3]float64) []ClipPlane {
	for {
		n := s.nodes[id]
		if n == nil {
			return nil
		}
		if len(n.clip) > 0 {
			world := s.worldRelative(id, frameOrigin)
			if n.clipWorld != nil && n.clipAt == world {
				return n.clipWorld
			}
			planes := make([]ClipPlane, 0, len(n.clip))
			for _, p := range n.clip {
				if w, ok := p.Transformed(world); ok {
					planes = append(planes, w)
				}
			}
			n.clipWorld, n.clipAt = planes, world
			return planes
		}
		if id == Root {
			return nil
		}
		id = n.Parent
	}
}

// clipSets are the different sets of clip planes a frame's draws have, each
// by its first plane's address or, for sets held apart, their values.
type clipSets struct {
	sets  [MaxClipSets][]ClipPlane
	count int
}

// index is a set's place among the frame's sets, from 1, or 0 for no
// planes: the same planes are the same set. It reports false when the
// frame has more sets than MaxClipSets.
func (c *clipSets) index(planes []ClipPlane) (int, bool) {
	if len(planes) == 0 {
		return 0, true
	}
	for i := range c.count {
		if s := c.sets[i]; len(s) == len(planes) && (&s[0] == &planes[0] || slices.Equal(s, planes)) {
			return i + 1, true
		}
	}
	if c.count == len(c.sets) {
		return 0, false
	}
	c.sets[c.count] = planes
	c.count++
	return c.count, true
}

// validateFrameClip checks every draw's clip planes, and that the frame has
// no more sets of them than it can draw with.
func validateFrameClip(f *Frame) error {
	var sets clipSets
	for i := range f.Draws {
		d := &f.Draws[i]
		if len(d.Clip) == 0 {
			continue
		}
		if err := validateClip(d.Clip); err != nil {
			return err
		}
		if _, ok := sets.index(d.Clip); !ok {
			return fmt.Errorf("%w: more than MaxClipSets (%d) different sets of planes in one frame", ErrClip, MaxClipSets)
		}
	}
	return nil
}

// clipStroke is the part of a segment, in a draw's local coordinates, that
// its clip planes leave, and whether they leave any: its ends moved along
// it, their colors with them.
func clipStroke(planes []ClipPlane, world *nt3dmath.Mat4, a, b Vertex) (Vertex, Vertex, bool) {
	if len(planes) == 0 {
		return a, b, true
	}
	wa, wb := world.Point(a.Position), world.Point(b.Position)
	t0, t1 := float32(0), float32(1)
	for i := range planes {
		da, db := planes[i].Normal.Dot(wa)-planes[i].Offset, planes[i].Normal.Dot(wb)-planes[i].Offset
		switch {
		case da < 0 && db < 0:
			return a, b, false
		case da < 0:
			t0 = max(t0, da/(da-db))
		case db < 0:
			t1 = min(t1, da/(da-db))
		}
	}
	if !(t1 > t0) {
		return a, b, false
	}
	from, to := a, b
	if t0 > 0 {
		from = interpolateVertex(a, b, float64(t0))
	}
	if t1 < 1 {
		to = interpolateVertex(a, b, float64(t1))
	}
	return from, to, true
}

// clipCorners is the part of a polygon, given by corners that know their
// world positions, that clip planes leave: its corners along the cuts
// mixed from their neighbors as corners along the near plane are.
func clipCorners(polygon []clipCorner, planes []ClipPlane) []clipCorner {
	for i := range planes {
		if len(polygon) < 3 {
			return nil
		}
		out := make([]clipCorner, 0, len(polygon)+1)
		previous := polygon[len(polygon)-1]
		dp := planes[i].Normal.Dot(previous.world) - planes[i].Offset
		for _, current := range polygon {
			dc := planes[i].Normal.Dot(current.world) - planes[i].Offset
			if (dp >= 0) != (dc >= 0) {
				out = append(out, lerpCorner(previous, current, dp/(dp-dc)))
			}
			if dc >= 0 {
				out = append(out, current)
			}
			previous, dp = current, dc
		}
		polygon = out
	}
	return polygon
}

// clipped reports whether a draw's planes cut a point of the frame's space
// away.
func (d *Draw) clipped(p nt3dmath.Vec3) bool {
	for i := range d.Clip {
		if d.Clip[i].cuts(p) {
			return true
		}
	}
	return false
}
