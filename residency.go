// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// sceneLiveSet snapshots the geometry keys, textures and volumes owned by a Scene at a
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
	vols    map[*Volume]struct{}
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
	userPin     bool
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
	return !o.pin && !o.userPin && !o.manual && o.ownerScene == 0 && len(o.extraScenes) == 0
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
	var vols map[*Volume]struct{}
	volume := func(g *Geometry) {
		if g.Volume != nil {
			if vols == nil {
				vols = make(map[*Volume]struct{}, 1)
			}
			vols[g.Volume] = struct{}{}
			if g.VolumeNext != nil {
				vols[g.VolumeNext] = struct{}{}
			}
		}
	}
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
				volume(&lvl.geometry.Geometry)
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
		volume(&n.geometry.Geometry)
	}
	s.liveSet = &sceneLiveSet{
		sceneID: s.sceneID,
		seq:     nextRevision.Add(1),
		geoms:   geoms,
		texs:    texs,
		vols:    vols,
	}
	return s.liveSet
}

type uploadCameraView struct {
	relCam     Camera
	origin     [3]float64
	eye        nt3dmath.Vec3
	matrix     nt3dmath.Mat4
	invW, invH float32
}

// UploadScratch holds reusable draw, LOD-tier, and traversal storage for
// Scene.UploadFrameInto and Scene.UploadFrameWith so streaming callers allocate
// nothing per call once warmed. The zero value is ready to use.
type UploadScratch struct {
	Draws   []Draw
	extra   []lodUploadItem
	seen    map[NodeID]bool
	views   []uploadCameraView
	tierSet []bool
	lights  []Light
	probes  []ReflectionProbe
}

// UploadOptions configures Scene.UploadFrameWith. The zero value includes
// every geometry node and every LOD tier in the whole Scene, matching
// Scene.UploadFrame.
type UploadOptions struct {
	// Roots restricts traversal to these subtrees; empty means Root (the whole Scene).
	Roots []NodeID
	// Cameras, when non-empty, restricts Scene.SetLOD nodes to only the LOD
	// tier(s) selected by at least one camera pose in Cameras (evaluated by
	// distance without hysteresis, like StillFrame, and omitting LOD nodes
	// beyond their final finite MaxDistance from every camera). When empty, all
	// LOD tiers are included.
	Cameras []Camera
	// Cull, when true alongside non-empty Cameras, omits nodes and LOD tiers
	// whose world bounds lie wholly outside every camera's view frustum at
	// (Width, Height). Width and Height default to 1 when zero unless Cull is
	// true, in which case they must form a valid frame area (1..MaxFramePixels).
	Cull          bool
	Width, Height int
}

// UploadFrame builds a Frame listing the geometry nodes in the subtrees rooted
// at roots (or the whole Scene when roots is empty), including hidden subtrees,
// off-screen nodes, and all LOD tiers, writing Draws into dst[:0].
//
// Pass the returned Frame to GPUSession.Upload (to upload GPU buffers and
// textures ahead of time, all at once or within a per-frame byte budget) or to
// GPUSession.Warm (to compile shader pipelines as well), so preloaded hidden
// nodes cause no upload stall on the frame that first shows them.
// For zero-allocation multi-LOD reuse or camera-pose LOD filtering, use
// UploadFrameInto or UploadFrameWith.
func (s *Scene) UploadFrame(dst []Draw, roots ...NodeID) (Frame, error) {
	return s.uploadFrame(dst, nil, UploadOptions{Roots: roots})
}

// UploadFrameInto is UploadFrame reusing scratch across calls so multi-root and
// multi-LOD upload snapshots allocate nothing in steady state.
func (s *Scene) UploadFrameInto(scratch *UploadScratch, roots ...NodeID) (Frame, error) {
	return s.UploadFrameWith(scratch, UploadOptions{Roots: roots})
}

// UploadFrameWith builds an upload Frame configured by opts, reusing scratch
// when non-nil. When opts.Cameras is non-empty, only the LOD tiers selected by
// at least one camera pose are staged, avoiding GPU uploads for detail tiers a
// camera path never visits.
func (s *Scene) UploadFrameWith(scratch *UploadScratch, opts UploadOptions) (Frame, error) {
	var dst []Draw
	if scratch != nil {
		dst = scratch.Draws
	}
	return s.uploadFrame(dst, scratch, opts)
}

func (s *Scene) uploadFrame(dst []Draw, scratch *UploadScratch, opts UploadOptions) (Frame, error) {
	for _, r := range opts.Roots {
		if _, ok := s.nodes[r]; !ok {
			return Frame{}, fmt.Errorf("nt3d: unknown node %d", r)
		}
	}
	w, h := opts.Width, opts.Height
	if len(opts.Cameras) > 0 && opts.Cull {
		if w < 1 || h < 1 || w > MaxFramePixels || h > MaxFramePixels/w {
			return Frame{}, fmt.Errorf("nt3d: frame area must be 1..%d pixels", MaxFramePixels)
		}
	} else {
		if w < 1 || h < 1 || w > MaxFramePixels || h > MaxFramePixels/w {
			w, h = 1, 1
		}
	}

	var stackViews [8]uploadCameraView
	var views []uploadCameraView
	if len(opts.Cameras) > 0 {
		if len(opts.Cameras) <= len(stackViews) {
			views = stackViews[:len(opts.Cameras)]
		} else if scratch != nil {
			if cap(scratch.views) < len(opts.Cameras) {
				scratch.views = make([]uploadCameraView, len(opts.Cameras))
			}
			views = scratch.views[:len(opts.Cameras)]
		} else {
			views = make([]uploadCameraView, len(opts.Cameras))
		}
		aspect := float32(w) / float32(h)
		invW, invH := 2/float32(w), 2/float32(h)
		for i, cam := range opts.Cameras {
			if err := cam.Validate(); err != nil {
				return Frame{}, err
			}
			vc := cam.valid()
			orig := vc.Origin
			rel := vc
			rel.Origin = [3]float64{}
			eye, _, _, _ := rel.basis()
			views[i] = uploadCameraView{
				relCam: rel,
				origin: orig,
				eye:    eye,
				matrix: rel.Matrix(aspect),
				invW:   invW,
				invH:   invH,
			}
		}
	}

	s.dropReleasedCPU()
	if err := s.UpdateDeformations(); err != nil {
		return Frame{}, err
	}

	look := s.look
	cam := DefaultCamera()
	f := Frame{
		Width: w, Height: h,
		Matrix:                    cam.Matrix(float32(w) / float32(h)),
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
	if len(views) > 0 {
		f.Matrix = views[0].matrix
		f.Eye = views[0].eye
		f.Origin = views[0].origin
	}
	if scratch != nil {
		if probes := s.reflectionProbesRelativeInto(scratch.probes, f.Origin); len(probes) > 0 {
			scratch.probes = probes
			f.ReflectionProbes = probes
		}
		if lights := s.sceneLightsRelativeInto(scratch.lights, Root, f.Origin); len(lights) > 0 {
			scratch.lights = lights
			f.Lighting.Lights = lights
		} else if len(look.Lighting.Lights) > 0 {
			scratch.lights = lightsRelativeInto(scratch.lights, look.Lighting.Lights, f.Origin)
			f.Lighting.Lights = scratch.lights
		}
	} else {
		f.ReflectionProbes = s.reflectionProbesRelative(f.Origin)
		if lights := s.sceneLightsRelative(Root, f.Origin); len(lights) > 0 {
			f.Lighting.Lights = lights
		} else if len(look.Lighting.Lights) > 0 {
			f.Lighting.Lights = lightsRelative(look.Lighting.Lights, f.Origin)
		}
	}
	s.snapshotEpoch++

	out := dst[:0]
	var extra []lodUploadItem
	if scratch != nil {
		extra = scratch.extra[:0]
	}
	var seen map[NodeID]bool
	if len(opts.Roots) > 1 {
		if scratch != nil {
			if scratch.seen == nil {
				scratch.seen = make(map[NodeID]bool, len(s.order))
			} else {
				clear(scratch.seen)
			}
			seen = scratch.seen
		} else {
			seen = make(map[NodeID]bool, len(s.order))
		}
	}

	lodBias := s.lodBiasValue()
	inAnyFrustum := func(id NodeID, sg *sceneGeometry) bool {
		if !opts.Cull || len(views) == 0 || !sg.Bounds.IsValid() {
			return true
		}
		pad := overhang(&sg.Geometry, &sg.geometryState)
		for i := range views {
			v := &views[i]
			world := s.worldRelative(id, v.origin)
			if sg.Billboard != nil {
				var inDepth bool
				world, inDepth = billboardWorld(Frame{Width: w, Height: h, Matrix: v.matrix, Eye: v.eye}, v.relCam, world, sg.Billboard)
				if !inDepth {
					continue
				}
			}
			clip := v.matrix.Mul(world)
			if !clip.Outside(sg.Bounds.Min, sg.Bounds.Max, pad*v.invW, pad*v.invH) {
				return true
			}
		}
		return false
	}

	s.dirtyStack = s.dirtyStack[:0]
	if len(opts.Roots) == 0 {
		s.dirtyStack = append(s.dirtyStack, Root)
	} else {
		for i := len(opts.Roots) - 1; i >= 0; i-- {
			s.dirtyStack = append(s.dirtyStack, opts.Roots[i])
		}
	}
	var stackTiers [16]bool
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
			if len(n.lod) > 0 {
				var selected []bool
				if len(views) == 0 {
					if len(n.lod) <= len(stackTiers) {
						selected = stackTiers[:len(n.lod)]
					} else if scratch != nil {
						if cap(scratch.tierSet) < len(n.lod) {
							scratch.tierSet = make([]bool, len(n.lod))
						}
						selected = scratch.tierSet[:len(n.lod)]
					} else {
						selected = make([]bool, len(n.lod))
					}
					for k := range selected {
						selected[k] = true
					}
				} else {
					if len(n.lod) <= len(stackTiers) {
						selected = stackTiers[:len(n.lod)]
						clear(selected)
					} else if scratch != nil {
						if cap(scratch.tierSet) < len(n.lod) {
							scratch.tierSet = make([]bool, len(n.lod))
						}
						selected = scratch.tierSet[:len(n.lod)]
						clear(selected)
					} else {
						selected = make([]bool, len(n.lod))
					}
					for vi := range views {
						v := &views[vi]
						lodWorld := s.worldRelative(id, v.origin)
						if n.lodRefBounds.IsValid() && n.lodRefNode != 0 && s.nodes[n.lodRefNode] != nil {
							lodWorld = s.worldRelative(n.lodRefNode, v.origin)
						}
						tierIdx, inRange := n.selectLODIndexStateless(lodWorld, v.eye, lodBias)
						if !inRange {
							continue
						}
						lvl := &n.lod[tierIdx]
						if opts.Cull && lvl.geometry.Bounds.IsValid() {
							pad := overhang(&lvl.geometry.Geometry, &lvl.geometry.geometryState)
							nodeWorld := s.worldRelative(id, v.origin)
							clip := v.matrix.Mul(nodeWorld)
							if clip.Outside(lvl.geometry.Bounds.Min, lvl.geometry.Bounds.Max, pad*v.invW, pad*v.invH) {
								continue
							}
						}
						selected[tierIdx] = true
					}
				}
				firstTier := -1
				for k, ok := range selected {
					if !ok {
						continue
					}
					if firstTier < 0 {
						firstTier = k
						continue
					}
					lk := &n.lod[k]
					var key geometryKey
					if lk.shared != nil {
						key = geometryKey{shared: lk.shared.id}
					} else {
						key = geometryKey{node: id, revision: lk.geometryRevision}
					}
					stExtra := lk.geometry.geometryState
					stExtra.shared = lk.shared
					extra = append(extra, lodUploadItem{
						key:   key,
						geom:  lk.geometry.Geometry,
						state: stExtra,
						node:  id,
						name:  n.Name,
					})
				}
				if firstTier >= 0 {
					lvl := &n.lod[firstTier]
					var sharedID uint64
					if lvl.shared != nil {
						sharedID = lvl.shared.id
					}
					world := s.worldRelative(id, f.Origin)
					st := lvl.geometry.geometryState
					st.shared = lvl.shared
					st.certifiedWorld = world
					st.hasCertifiedWorld = true
					out = append(out, Draw{
						Geometry: lvl.geometry.Geometry,
						World:    world,
						Hidden:   false,
						Node:     id,
						Name:     n.Name,
						Data:     n.Data,
						Revision: lvl.geometryRevision,
						Shared:   sharedID,
						state:    st,
					})
				}
			} else if inAnyFrustum(id, n.geometry) {
				var sharedID uint64
				if n.shared != nil {
					sharedID = n.shared.id
				}
				world := s.worldRelative(id, f.Origin)
				st := n.geometry.geometryState
				st.shared = n.shared
				st.certifiedWorld = world
				st.hasCertifiedWorld = true
				out = append(out, Draw{
					Geometry: n.geometry.Geometry,
					World:    world,
					Hidden:   false,
					Node:     id,
					Name:     n.Name,
					Data:     n.Data,
					Revision: n.geometryRevision,
					Shared:   sharedID,
					state:    st,
				})
			}
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			s.dirtyStack = append(s.dirtyStack, n.Children[i])
		}
	}
	if scratch != nil {
		if len(out) < len(dst) && len(out) <= cap(dst) && (len(out) == 0 || &out[:1][0] == &dst[:1][0]) {
			clear(dst[len(out):len(dst)])
		}
		scratch.Draws = out
		scratch.extra = extra
	}
	f.Draws = out
	f.extraUploads = extra
	return f, nil
}
