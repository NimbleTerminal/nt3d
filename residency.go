// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// sceneLiveSet snapshots the geometry keys and textures owned by a Scene at a
// given asset-retirement sequence. Scene.Frame and Scene.FrameInto attach it to
// Frame without copying: it is rebuilt only when a geometry or texture is
// added, replaced, or removed on the Scene, so steady-state frames (including
// SetVisible, SetTransform, and frustum culling) pay one integer comparison in
// GPUSession and keep uploaded resources resident while culled or hidden.
type sceneLiveSet struct {
	sceneID uint64
	seq     uint64
	geoms   map[geometryKey]struct{}
	texs    map[*Texture]struct{}
}

// lodUploadItem carries an additional LOD tier for Scene.UploadFrame so every
// tier of a preloaded node can be uploaded ahead without duplicating NodeIDs
// in Frame.Draws.
type lodUploadItem struct {
	key   geometryKey
	geom  Geometry
	state geometryState
	node  NodeID
	name  string
}

// assetOwner tracks which Scene(s) or manual Frame keep a GPU resource alive.
// The common single-scene path uses ownerScene without allocating a map.
type assetOwner struct {
	ownerScene  uint64
	extraScenes map[uint64]struct{}
	manual      bool
	pin         bool
}

func (o *assetOwner) addScene(id uint64) {
	if id == 0 || o.ownerScene == id {
		return
	}
	if o.ownerScene == 0 {
		o.ownerScene = id
		return
	}
	if o.extraScenes == nil {
		o.extraScenes = make(map[uint64]struct{}, 2)
	}
	o.extraScenes[id] = struct{}{}
}

func (o *assetOwner) removeScene(id uint64) {
	if id == 0 {
		return
	}
	if o.ownerScene == id {
		o.ownerScene = 0
		for other := range o.extraScenes {
			o.ownerScene = other
			delete(o.extraScenes, other)
			break
		}
		return
	}
	if o.extraScenes != nil {
		delete(o.extraScenes, id)
	}
}

func (o *assetOwner) hasScene(id uint64) bool {
	if id == 0 {
		return false
	}
	if o.ownerScene == id {
		return true
	}
	_, ok := o.extraScenes[id]
	return ok
}

func (o *assetOwner) empty() bool {
	return !o.pin && !o.manual && o.ownerScene == 0 && len(o.extraScenes) == 0
}

func recordMaterialTextures(dst map[*Texture]struct{}, g *Geometry) {
	if g.PointStyle.Texture != nil {
		dst[g.PointStyle.Texture] = struct{}{}
	}
	m := g.Material
	if m == nil {
		return
	}
	for _, tex := range []*Texture{
		m.Texture,
		m.Normal.Map,
		m.PBR.ORMMap,
		m.Emission.Map,
		lightMapTexture(m),
		hookMap(m),
	} {
		if tex != nil && !isStandInTexture(tex) && tex.shader == "" {
			dst[tex] = struct{}{}
		}
	}
}

func (s *Scene) liveAssets() *sceneLiveSet {
	if s.liveSet != nil {
		return s.liveSet
	}
	geoms := make(map[geometryKey]struct{}, len(s.order))
	texs := make(map[*Texture]struct{}, 32)
	for _, id := range s.order {
		n := s.nodes[id]
		if n == nil || n.geometry == nil {
			continue
		}
		if len(n.lod) > 0 {
			for i := range n.lod {
				lvl := &n.lod[i]
				if lvl.shared != nil {
					geoms[geometryKey{shared: lvl.shared.id}] = struct{}{}
				} else {
					geoms[geometryKey{node: id, revision: lvl.geometryRevision}] = struct{}{}
				}
				recordMaterialTextures(texs, &lvl.geometry.Geometry)
			}
			continue
		}
		if p := n.geometry.posed; p != nil {
			geoms[geometryKey{shared: p.identity}] = struct{}{}
		} else if n.shared != nil {
			geoms[geometryKey{shared: n.shared.id}] = struct{}{}
		} else {
			geoms[geometryKey{node: id, revision: n.geometryRevision}] = struct{}{}
		}
		recordMaterialTextures(texs, &n.geometry.Geometry)
	}
	s.liveSet = &sceneLiveSet{
		sceneID: s.sceneID,
		seq:     nextRevision.Add(1),
		geoms:   geoms,
		texs:    texs,
	}
	return s.liveSet
}

// UploadFrame builds a Frame listing the geometry nodes in the subtrees rooted
// at roots (or the whole Scene when roots is empty), including hidden subtrees,
// off-screen nodes, and all LOD tiers, writing Draws into dst[:0].
//
// Pass the returned Frame to GPUSession.Upload (to upload GPU buffers and
// textures ahead of time, all at once or within a per-frame byte budget) or to
// GPUSession.Warm (to compile shader pipelines as well), so preloaded hidden
// nodes cause no upload stall on the frame that first shows them.
func (s *Scene) UploadFrame(dst []Draw, roots ...NodeID) (Frame, error) {
	if len(roots) == 0 {
		roots = []NodeID{Root}
	} else {
		for _, r := range roots {
			if _, ok := s.nodes[r]; !ok {
				return Frame{}, fmt.Errorf("nt3d: unknown node %d", r)
			}
		}
	}
	if err := s.UpdateDeformations(); err != nil {
		return Frame{}, err
	}

	look := s.look
	cam := DefaultCamera()
	f := Frame{
		Width: 1, Height: 1,
		Matrix:                    cam.Matrix(1),
		Revision:                  s.revision,
		TextureRevision:           s.textureRevision,
		Background:                look.Background,
		Lighting:                  Lighting{Ambient: look.Lighting.Ambient},
		Fog:                       look.Fog,
		Environment:               look.Environment,
		EnvironmentStrength:       look.EnvironmentStrength,
		EnvironmentBackgroundOnly: look.EnvironmentBackgroundOnly,
		PostProcess:               look.PostProcess,
		Eye:                       nt3dmath.Vec3{Z: 3.4},
		Forward:                   nt3dmath.Vec3{Z: -1},
		Linear:                    true,
		Cull:                      false,
		SplatBudget:               s.splatBudget,
		sceneLive:                 s.liveAssets(),
	}
	f.ReflectionProbes = s.reflectionProbesRelative([3]float64{})
	if lights := s.sceneLightsRelative(Root, [3]float64{}); len(lights) > 0 {
		f.Lighting.Lights = lights
	} else if len(look.Lighting.Lights) > 0 {
		f.Lighting.Lights = lightsRelative(look.Lighting.Lights, [3]float64{})
	}

	out := dst[:0]
	var extra []lodUploadItem
	var seen map[NodeID]bool
	if len(roots) > 1 {
		seen = make(map[NodeID]bool, len(s.order))
	}
	s.dirtyStack = s.dirtyStack[:0]
	for i := len(roots) - 1; i >= 0; i-- {
		s.dirtyStack = append(s.dirtyStack, roots[i])
	}
	for len(s.dirtyStack) > 0 {
		id := s.dirtyStack[len(s.dirtyStack)-1]
		s.dirtyStack = s.dirtyStack[:len(s.dirtyStack)-1]
		if seen != nil {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		n := s.nodes[id]
		if n == nil {
			continue
		}
		if n.geometry != nil {
			geom, rev, sg := n.geometry, n.geometryRevision, n.shared
			if len(n.lod) > 0 {
				lvl0 := &n.lod[0]
				geom, rev, sg = lvl0.geometry, lvl0.geometryRevision, lvl0.shared
				for k := 1; k < len(n.lod); k++ {
					lk := &n.lod[k]
					var key geometryKey
					if lk.shared != nil {
						key = geometryKey{shared: lk.shared.id}
					} else {
						key = geometryKey{node: id, revision: lk.geometryRevision}
					}
					extra = append(extra, lodUploadItem{
						key:   key,
						geom:  lk.geometry.Geometry,
						state: lk.geometry.geometryState,
						node:  id,
						name:  n.Name,
					})
				}
			}
			var sharedID uint64
			if sg != nil {
				sharedID = sg.id
			}
			world := s.worldRelative(id, [3]float64{})
			st := geom.geometryState
			st.certifiedWorld = world
			st.hasCertifiedWorld = true
			out = append(out, Draw{
				Geometry: geom.Geometry,
				World:    world,
				Hidden:   false,
				Node:     id,
				Name:     n.Name,
				Data:     n.Data,
				Revision: rev,
				Shared:   sharedID,
				state:    st,
			})
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			s.dirtyStack = append(s.dirtyStack, n.Children[i])
		}
	}
	f.Draws = out
	f.extraUploads = extra
	return f, nil
}
