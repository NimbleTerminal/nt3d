// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// Draw is one thing a frame draws: a geometry, where it is, and the node it
// came from. A Draw with only its Geometry set draws that geometry where it
// lies, so a frame built by hand needs nothing else.
type Draw struct {
	// Geometry is in local coordinates. Treat a frame's geometry and
	// materials as read-only.
	Geometry Geometry
	// World places Geometry in the frame's space. The zero matrix is the
	// identity.
	World nt3dmath.Mat4
	// Hidden draws nothing and is never picked. Scene.Frame keeps a hidden
	// node's draw, so that showing it again in a frame is one assignment.
	Hidden bool
	// Node and Name are the scene node the draw came from, and Data its
	// Scene.SetNodeData value: what a pick of the draw reports.
	Node NodeID
	Name string
	Data any
	// Revision, when nonzero, caches the draw's uploaded geometry under its
	// Node from frame to frame: Node must then be nonzero and belong to no
	// other such draw, and Revision must change whenever the geometry or its
	// material (except Texture) changes. Scene.Frame supplies it. Zero caches
	// by the frame's Revision and the draw's position in Draws instead.
	Revision uint64
	// Shared, when nonzero, marks geometry several draws show: draws with
	// the same value hold the same geometry, which renderers may upload once
	// and draw together. Scene.Frame supplies it for nodes that show one
	// SharedGeometry.
	Shared uint64
	// Clip cuts the draw's triangles and volume by planes in the frame's
	// space, at most MaxClipPlanes: Scene.Frame supplies a node's, from
	// Scene.SetNodeClip. A frame draws with at most MaxClipSets different
	// sets of planes.
	Clip []ClipPlane
	// ClipCap closes the cuts Clip makes through the draw's mesh: see
	// ClipCap. Scene.Frame supplies a node's, from Scene.SetNodeClipCap.
	ClipCap ClipCap
	// OnTop draws the draw's lines, arrows and points over everything else
	// in the frame, whatever is in front of them: Scene.Frame supplies a
	// node's, from Scene.SetNodeOnTop.
	OnTop bool
	// state is what the scene that made the draw knows about Geometry; see
	// geometryState. To draw other geometry in a draw's place, replace the
	// whole Draw rather than its Geometry.
	state geometryState
}

// world is where the draw's geometry lies: World, or the identity it stands for.
func (d *Draw) world() nt3dmath.Mat4 {
	if d.World == (nt3dmath.Mat4{}) {
		return nt3dmath.Identity()
	}
	return d.World
}

// OverlayRect is an opaque screen-space rectangle in render pixels.
type OverlayRect struct {
	X, Y, Width, Height int
	Color               color.RGBA
}

// CellText is a wireframe-only label in terminal cells.
type CellText struct {
	X, Y  int
	Text  string
	Color color.RGBA
}

// Frame is read-only after submission: one Draw for each thing it shows, in
// the order they are drawn, and how they are viewed, lit, and finished.
// Scene.Frame orders the draws by Scene.SetNodeDrawOrder, and fills
// Background, Lighting, Fog, the Environment fields, and PostProcess from the
// scene's Look; change them on the Scene rather than on each frame.
// One narrow exception to read-only: a Geometry's GPUBoxes are held by
// reference to the caller's buffers, whose contents a GPUSession reads when
// the frame's command buffer runs, not when the frame is made (see GPUBoxes).
// Revision identifies geometry across scenes; transforms and overlays can change
// without it. TextureRevision changes when texture bindings need refreshing.
type Frame struct {
	Width, Height             int
	Matrix                    nt3dmath.Mat4
	Revision, TextureRevision uint64
	// Draws is what the frame shows. The caller owns the slice, and may hide,
	// show, move, or drop its entries before the frame is rendered.
	Draws []Draw
	// DrawOrder optionally specifies the order in which Draws are rendered and
	// picked, as indices into Draws. Nil draws them in slice order (0..len(Draws)-1).
	// When non-nil, DrawOrder must be a permutation of 0..len(Draws)-1, allowing
	// callers to reorder draws without moving Draw values.
	DrawOrder        []int32
	DynamicLines     []Vertex // World-space pairs, depth-tested with a small positive bias.
	DynamicLineWidth float32  // Render pixels for DynamicLines; zero defaults to 1.
	Overlays         []OverlayRect
	CellText         []CellText
	// ReflectionProbes supplies local specular light, in priority order.
	// Positions and bounds are frame-relative; Scene.Frame snapshots and converts them.
	ReflectionProbes []ReflectionProbe
	// Environment supplies a distant sky, diffuse light, and material reflections.
	// Nil preserves the solid Background. EnvironmentStrength scales the light;
	// zero means 1, so EnvironmentBackgroundOnly is how to ask for none: it
	// disables its diffuse light and reflections, leaving it a backdrop. Reflection probes are independent of
	// it: one holding the sky lets surfaces inside its box reflect it.
	Environment               *Environment
	EnvironmentStrength       float32
	EnvironmentBackgroundOnly bool
	Background                color.RGBA
	Lighting                  Lighting
	Complete                  bool // Disable interactive software sampling for full snapshots.
	// Supersample renders at this multiple of Width and Height, 1..4, and
	// averages each block back to one pixel, smoothing edges, thin strands,
	// and cutouts. Zero means 1. Pixel sizes (points, line widths, overlays)
	// keep their size. The factor is lowered until the enlarged frame fits
	// 8192 pixels a side. Costs grow with its square, on the GPU and far more
	// in software.
	Supersample int
	// MSAA multisamples the GPU scene pass at 4 samples per pixel, smoothing
	// polygon, line, and point edges without shading interior fragments four
	// times as Supersample does. Software and wireframe rendering ignore it.
	// It may be combined with Supersample.
	MSAA bool
	// OIT enables McGuire & Bavoil Weighted Blended Order-Independent
	// Transparency for AlphaTransparent meshes on WebGPU (including 4x MSAA)
	// and software, compositing intersecting or overlapping transparent layers
	// in a single unsorted pass without view-dependent popping. Wireframe
	// ignores it.
	OIT bool
	// PostProcess configures SSAO within indirect lighting, followed by HDR
	// bloom, exposure, tone mapping, and vignette before overlays.
	PostProcess PostProcess
	// Eye and Forward are the camera's position and viewing direction, in
	// frame space (relative to Origin), and Perspective whether its view
	// converges at Eye. Origin is the float64 world offset subtracted by
	// Scene.Frame when Camera.Origin is nonzero.
	Eye, Forward  nt3dmath.Vec3
	frustumOffset [2]float32
	eyeRays       nt3dmath.Mat4
	Origin        [3]float64
	Perspective   bool
	// Linear lights, interpolates, blends, and averages colors in linear
	// light, decoding sRGB colors and textures and encoding the result, as
	// light adds physically: lit surfaces turn from the light more gradually,
	// and blends and supersampled edges keep their brightness. Lighting's
	// colors are decoded too.
	// Scene.Frame sets it; without it, colors are mixed as encoded.
	Linear bool
	// Fog fades what is drawn toward a color with distance from the camera.
	Fog Fog
	// Anisotropy is the most samples a texture takes across a surface seen
	// at a slant, where a pixel covers a long, thin run of texels: along the
	// run, at the mip level its width calls for, so a floor keeps detail
	// toward the horizon that mipmapping alone blurs. 1 is mipmapping alone;
	// zero means MaxAnisotropy.
	Anisotropy int
	// Cull skips geometry wholly outside the view, which costs nothing to
	// leave out. It trusts each Geometry's Bounds to contain it, as
	// Scene.Frame's do, and Scene.Frame sets it; geometry without valid
	// Bounds is always drawn. Changing Matrix afterward is fine.
	Cull bool
	// SplatBudget is the most splats a frame draws across every clustered
	// Gaussian geometry: each cluster draws a prefix of its progressive
	// order, longer the more screen it covers, until the budget is shared
	// out. Zero means DefaultSplatBudget; negative draws everything. Points
	// that are not clustered count against the budget first. A cluster in
	// view always draws at least one splat, so a frame can run over by up
	// to one splat per visible cluster. Scene.Frame sets it.
	SplatBudget   int
	sceneLive     *sceneLiveSet
	extraUploads  []lodUploadItem
	omittedHidden int
	omittedCulled int
	occludedStats occlusionStats
	shadowFit     omittedShadowFit
}

// Omitted returns the counts of geometry draws omitted from f.Draws by
// Scene.FrameInto or Scene.StillFrameInto when FrameOptions.SkipHidden and
// FrameOptions.SkipCulled are set. Scene.Frame, Scene.StillFrame, and manual
// frames report (0, 0).
func (f Frame) Omitted() (hidden, culled int) {
	return f.omittedHidden, f.omittedCulled
}

// Occluded returns the count of whole in-frustum visible draws hidden from the
// camera by conservative occlusion culling when Scene.FrameInto or
// Scene.StillFrameInto is called with FrameOptions.Occlude enabled. Frames
// built without Occlude report 0.
func (f Frame) Occluded() int {
	return f.occludedStats.occludedDraws
}

// DefaultSplatBudget is the splat budget a frame gets when it names none.
const DefaultSplatBudget = 1_000_000

// MaxAnisotropy is the most Frame.Anisotropy allows, and its default.
const MaxAnisotropy = 16

// anisotropy is the frame's anisotropy, its default filled in.
func (f Frame) anisotropy() int {
	if f.Anisotropy == 0 {
		return MaxAnisotropy
	}
	return f.Anisotropy
}

// viewAt is the direction from a world point toward the viewer.
func (f Frame) viewAt(p nt3dmath.Vec3) nt3dmath.Vec3 {
	if f.Perspective {
		return f.Eye.Sub(p).Normalize()
	}
	return f.Forward.Scale(-1)
}

// MaxFramePixels is the maximum width*height pixel area of a rendered Frame.
const MaxFramePixels = 4096 * 2160

// FrameOptions selects which draws Scene.FrameInto and Scene.StillFrameInto
// omit when building Frame.Draws. The zero value keeps every geometry node in
// Frame.Draws, matching Scene.Frame while reusing the caller's slice.
type FrameOptions struct {
	// SkipHidden stops scene traversal at any node hidden with
	// Scene.SetVisible(id, false) and omits draws hidden by LOD distance or
	// billboard depth. Hidden subtrees cost one visibility check and produce no
	// Draw in Frame.Draws to inspect or un-hide after the frame is built.
	SkipHidden bool
	// SkipCulled omits visible draws whose world bounds lie wholly outside
	// camera's view frustum at (width, height). Omitted off-screen nodes have no
	// Draw in Frame.Draws; leave SkipCulled false when counting off-screen draws
	// or encoding a second view with a different frustum from the same Frame.
	SkipCulled bool
	// Occlude conservatively skips geometry and sub-mesh triangle clusters hidden
	// behind nearer opaque occluders (Geometry.Occluders, opaque boxes, and near
	// opaque mesh clusters) from camera's viewpoint, while preserving off-camera
	// shadow casters that can shadow visible receivers. Off by default.
	//
	// Meshes are cut into clusters for this when it is first asked for: those
	// already set, by the first frame with Occlude that has them in view, and
	// those set later, as they are set.
	Occlude bool
	// OcclusionScratch optionally supplies reusable CPU hierarchical depth
	// buffers and scratch slices for Occlude so steady-state frame construction
	// allocates zero heap memory.
	OcclusionScratch *OcclusionScratch
}

// drawIndex returns the index into f.Draws at draw-order position pos.
func (f *Frame) drawIndex(pos int) int {
	if f.DrawOrder != nil {
		return int(f.DrawOrder[pos])
	}
	return pos
}

// Frame creates a scene snapshot for interactive drawing. The caller owns its
// header and decoration slices; its geometry and materials must not be
// mutated. Scene edits preserve it.
//
// Frame is one of a run of frames: with Scene.SetLODHysteresis in force, a
// node holds the level of detail it drew last until the camera has moved far
// enough, which Frame remembers in the scene. For a picture that depends on
// the scene and camera alone, use StillFrame.
func (s *Scene) Frame(camera Camera, width, height int) (Frame, error) {
	return s.frameInto(nil, camera, width, height, FrameOptions{}, false, false)
}

// FrameInto is Frame writing into dst[:0] so steady-state frame construction
// reuses the caller's Draw slice capacity without allocating Draws each frame.
//
// Pruning is opt-in through opts:
//   - With zero FrameOptions, every geometry node appears in Frame.Draws, as
//     in Scene.Frame.
//   - With opts.SkipHidden, nodes hidden with Scene.SetVisible(id, false) (and
//     their subtrees) or hidden by LOD/billboard range are omitted; they have
//     no Draw in Frame.Draws to flip Draw.Hidden on.
//   - With opts.SkipCulled, visible nodes outside camera's view frustum at
//     (width, height) are also omitted and have no Draw in Frame.Draws.
func (s *Scene) FrameInto(dst []Draw, camera Camera, width, height int, opts FrameOptions) (Frame, error) {
	return s.frameInto(dst, camera, width, height, opts, false, true)
}

// StillFrame creates a scene snapshot for a picture of its own: a screenshot,
// a thumbnail, a golden image, a render for a model to look at. It is Frame
// except that it reads and writes nothing left by earlier frames. Each level
// of detail is chosen by distance alone, without hysteresis, so the same scene
// and camera always give the same frame, and the interactive frames after it
// draw as if it had never been made. Complete is set, for full sampling.
func (s *Scene) StillFrame(camera Camera, width, height int) (Frame, error) {
	f, err := s.frameInto(nil, camera, width, height, FrameOptions{}, true, false)
	f.Complete = true
	return f, err
}

// StillFrameInto is StillFrame writing into dst[:0] and applying opts; see
// FrameInto and FrameOptions.
func (s *Scene) StillFrameInto(dst []Draw, camera Camera, width, height int, opts FrameOptions) (Frame, error) {
	f, err := s.frameInto(dst, camera, width, height, opts, true, true)
	f.Complete = true
	return f, err
}

func (s *Scene) frameInto(dst []Draw, camera Camera, width, height int, opts FrameOptions, still, reuseDst bool) (Frame, error) {
	if err := camera.Validate(); err != nil {
		return Frame{}, err
	}
	s.dropReleasedCPU()
	if err := s.UpdateDeformations(); err != nil {
		return Frame{}, err
	}
	validCam := camera.valid()
	frameOrigin := validCam.Origin
	relCam := validCam
	relCam.Origin = [3]float64{}

	look := s.look
	f := Frame{
		Width: width, Height: height, Revision: s.revision, TextureRevision: s.textureRevision,
		Background: look.Background, Lighting: Lighting{Ambient: look.Lighting.Ambient}, Fog: look.Fog,
		Environment: look.Environment, EnvironmentStrength: look.EnvironmentStrength, EnvironmentBackgroundOnly: look.EnvironmentBackgroundOnly,
		PostProcess: look.PostProcess,
		Origin:      frameOrigin, Cull: true, Linear: true, SplatBudget: s.splatBudget,
		sceneLive: s.liveAssets(),
	}
	f.ReflectionProbes = s.reflectionProbesRelative(frameOrigin)
	// The scene's light nodes are its lights; without any, the look's are.
	if sceneLights := s.sceneLightsRelative(Root, frameOrigin); len(sceneLights) > 0 {
		f.Lighting.Lights = sceneLights
	} else if len(look.Lighting.Lights) > 0 {
		f.Lighting.Lights = lightsRelative(look.Lighting.Lights, frameOrigin)
	}
	if width < 1 || height < 1 || width > MaxFramePixels || height > MaxFramePixels/width {
		return f, fmt.Errorf("nt3d: frame area must be 1..%d pixels", MaxFramePixels)
	}
	s.snapshotEpoch++
	f.Matrix = relCam.Matrix(float32(width) / float32(height))
	f.Eye, _, _, f.Forward = relCam.basis()
	f.Perspective = relCam.Projection == Perspective
	f.frustumOffset = relCam.FrustumOffset
	if f.Perspective && relCam.eyeRays != (nt3dmath.Mat4{}) {
		f.eyeRays = relCam.eyeToWorld().Mul(relCam.eyeRays)
	}
	lodBias, lodBand, lodEpoch := s.lodBiasValue(), s.lodHysteresis, s.lodEpochValue()
	invW, invH := 2/float32(width), 2/float32(height)

	if opts.SkipHidden {
		nodes := s.visibleGeometryNodes()
		f.omittedHidden = s.geometryCount - len(nodes)
		var out []Draw
		if reuseDst {
			out = dst[:0]
		}
		if !opts.SkipCulled && cap(out) < len(nodes) {
			out = make([]Draw, 0, len(nodes))
		}
		for _, n := range nodes {
			out = s.appendNodeDraw(out, &f, &relCam, frameOrigin, opts, lodBias, lodBand, lodEpoch, invW, invH, n, true, still)
		}
		f.Draws = out
		if opts.Occlude {
			applyFrameOcclusion(&f, opts)
		}
		if reuseDst && len(f.Draws) < len(dst) && len(f.Draws) <= cap(dst) && (len(f.Draws) == 0 || &f.Draws[:1][0] == &dst[:1][0]) {
			clear(dst[len(f.Draws):len(dst)])
		}
		return f, nil
	}

	seq := s.sequence()
	nGeom := s.geometryCount
	var out []Draw
	reusedSame := false
	if reuseDst && cap(dst) >= nGeom {
		out = dst[:0]
		reusedSame = true
	} else {
		out = make([]Draw, 0, nGeom)
	}
	for _, id := range seq {
		n := s.nodes[id]
		if n.geometry == nil {
			continue
		}
		out = s.appendNodeDraw(out, &f, &relCam, frameOrigin, opts, lodBias, lodBand, lodEpoch, invW, invH, n, s.visible(id), still)
	}
	f.Draws = out
	if opts.Occlude {
		applyFrameOcclusion(&f, opts)
	}
	if reusedSame && len(f.Draws) < len(dst) {
		clear(dst[len(f.Draws):len(dst)])
	}
	return f, nil
}

func (s *Scene) appendNodeDraw(out []Draw, f *Frame, relCam *Camera, frameOrigin [3]float64, opts FrameOptions, lodBias, lodBand float32, lodEpoch uint64, invW, invH float32, n *sceneNode, visible, still bool) []Draw {
	id := n.ID
	geom, rev, sg := n.geometry, n.geometryRevision, n.shared
	world := s.worldRelative(id, frameOrigin)
	if len(n.lod) > 0 {
		lodWorld := world
		if n.lodRefBounds.IsValid() && n.lodRefNode != 0 && s.nodes[n.lodRefNode] != nil {
			lodWorld = s.worldRelative(n.lodRefNode, frameOrigin)
		}
		lvl, inRange := n.selectLOD(lodWorld, f.Eye, lodBias, lodBand, lodEpoch, visible, still)
		geom, rev, sg = lvl.geometry, lvl.geometryRevision, lvl.shared
		visible = visible && inRange
	}
	if b := geom.Billboard; b != nil {
		var inDepth bool
		world, inDepth = billboardWorld(*f, *relCam, world, b)
		visible = visible && inDepth
	}
	if opts.SkipHidden && !visible {
		f.omittedHidden++
		return out
	}
	if opts.SkipCulled && visible && geom.Bounds.IsValid() {
		pad := overhang(&geom.Geometry, &geom.geometryState)
		clip := f.Matrix.Mul(world)
		if clip.Outside(geom.Bounds.Min, geom.Bounds.Max, pad*invW, pad*invH) {
			f.omittedCulled++
			return out
		}
	}
	var sharedID uint64
	if sg != nil {
		sharedID = sg.id
	}
	st := geom.geometryState
	st.shared = sg
	st.certifiedWorld = world
	st.hasCertifiedWorld = true
	var clip []ClipPlane
	var clipCap ClipCap
	if s.clipped > 0 {
		clip, clipCap = s.clipOf(id, frameOrigin)
	}
	return append(out, Draw{
		Geometry: geom.Geometry,
		World:    world,
		Hidden:   !visible,
		Node:     id,
		Name:     n.Name,
		Data:     n.Data,
		Revision: rev,
		Shared:   sharedID,
		Clip:     clip,
		ClipCap:  clipCap,
		OnTop:    n.onTop,
		state:    st,
	})
}

func validateDrawOrder(order []int32, n int) error {
	if order == nil {
		return nil
	}
	if len(order) != n {
		return fmt.Errorf("nt3d: DrawOrder has %d indices for %d draws", len(order), n)
	}
	var stackBits [128]uint64 // Covers up to 8,192 draws without heap allocation.
	bits := stackBits[:]
	if words := (n + 63) / 64; words > len(stackBits) {
		bits = make([]uint64, words)
	}
	for _, raw := range order {
		idx := int(raw)
		if idx < 0 || idx >= n {
			return fmt.Errorf("nt3d: DrawOrder index %d out of range 0..%d", idx, n-1)
		}
		word, mask := idx>>6, uint64(1)<<(uint(idx)&63)
		if bits[word]&mask != 0 {
			return fmt.Errorf("nt3d: duplicate DrawOrder index %d", idx)
		}
		bits[word] |= mask
	}
	return nil
}

func validateFrame(f Frame) error {
	_, err := validateFrameDrawn(f, nil)
	return err
}

func validateFrameDrawn(f Frame, drawnBuf []bool) ([]bool, error) {
	if f.Supersample < 0 || f.Supersample > MaxSupersample {
		return nil, fmt.Errorf("nt3d: supersample must be 0..%d", MaxSupersample)
	}
	if f.Width < 1 || f.Height < 1 || f.Width > MaxFramePixels || f.Height > MaxFramePixels/f.Width {
		return nil, fmt.Errorf("nt3d: invalid frame dimensions")
	}
	if f.Anisotropy < 0 || f.Anisotropy > MaxAnisotropy {
		return nil, fmt.Errorf("nt3d: anisotropy must be 0..%d", MaxAnisotropy)
	}
	if !validFog(f.Fog) {
		return nil, fmt.Errorf("nt3d: non-finite fog")
	}
	if err := f.PostProcess.validate(); err != nil {
		return nil, err
	}
	if err := validateDrawOrder(f.DrawOrder, len(f.Draws)); err != nil {
		return nil, err
	}
	if err := validateFrameClip(&f); err != nil {
		return nil, err
	}
	if len(f.Draws) <= 4096 {
		// Open-addressed stack table avoids allocating a map per frame up to 4,096 draws.
		var table [8192]NodeID
		for i := range f.Draws {
			d := &f.Draws[i]
			if d.Revision == 0 {
				continue
			}
			if d.Node == Root {
				return nil, fmt.Errorf("nt3d: per-node caching requires unique nonzero node IDs")
			}
			slot := int((uint64(d.Node) * 0x9e3779b97f4a7c15) >> 51)
			for {
				cur := table[slot]
				if cur == 0 {
					table[slot] = d.Node
					break
				}
				if cur == d.Node {
					return nil, fmt.Errorf("nt3d: per-node caching requires unique nonzero node IDs")
				}
				slot = (slot + 1) & 8191
			}
		}
	} else {
		var seen map[NodeID]bool
		for i := range f.Draws {
			d := &f.Draws[i]
			if d.Revision == 0 {
				continue
			}
			if seen == nil {
				seen = make(map[NodeID]bool, len(f.Draws))
			}
			if d.Node == Root || seen[d.Node] {
				return nil, fmt.Errorf("nt3d: per-node caching requires unique nonzero node IDs")
			}
			seen[d.Node] = true
		}
	}
	if !validFloat(f.Matrix[:]...) || !nt3dmath.IsFinite(f.Origin[0]) || !nt3dmath.IsFinite(f.Origin[1]) || !nt3dmath.IsFinite(f.Origin[2]) {
		return nil, fmt.Errorf("nt3d: non-finite frame")
	}
	if !validFloat(f.EnvironmentStrength) || f.EnvironmentStrength < 0 || (f.Environment != nil && (!f.Environment.valid() || !finiteVec(f.Forward))) {
		return nil, fmt.Errorf("nt3d: invalid environment")
	}
	if err := validReflectionProbes(f.ReflectionProbes); err != nil {
		return nil, err
	}
	if !validLighting(f.Lighting) {
		return nil, fmt.Errorf("nt3d: lighting needs at most %d lights of known kinds, finite, with nonnegative intensity and range, directional and spot lights a direction, and spot lights valid cone angles", MaxLights)
	}
	if len(f.DynamicLines)%2 != 0 {
		return nil, fmt.Errorf("nt3d: incomplete dynamic line")
	}
	if !validWidth(f.DynamicLineWidth) {
		return nil, fmt.Errorf("nt3d: invalid dynamic line width")
	}
	for _, v := range f.DynamicLines {
		if !finiteVec(v.Position) {
			return nil, fmt.Errorf("nt3d: invalid dynamic line")
		}
	}
	// Each geometry has buffers and bindings of its own, so the 128 MiB binding
	// WebGPU guarantees limits each geometry (see Validate), not the frame. The
	// frame's total is bounded by device memory; a GPU that runs out fails the
	// render, without ErrGPUUnavailable. Decorations and overlays
	// share frame-wide buffers and keep frame limits.
	if len(f.Draws)+1 > (128<<20)/128 || len(f.DynamicLines) > (128<<20)/48 || len(f.Overlays) > (128<<20)/48/6 {
		return nil, fmt.Errorf("nt3d: frame exceeds GPU binding limit")
	}
	for i := range f.Draws {
		d := &f.Draws[i]
		g, st := d.Geometry, &d.state
		if err := validateFrameGeometry(g, st); err != nil {
			return nil, err
		}
		if !st.hasCertifiedWorld || d.World != st.certifiedWorld {
			m := d.world()
			if _, ok := m.InverseAffine(); !ok || m.Determinant3() <= 0 {
				return nil, fmt.Errorf("nt3d: invalid instance transform")
			}
		}
	}
	// Alpha points order across geometries, one slot each.
	drawn := f.drawnInto(drawnBuf, 1)
	alphaSlots := 0
	for i := range f.Draws {
		if drawn[i] && f.Draws[i].blendedPoints() && f.Draws[i].Geometry.PointStyle.Blend == AlphaBlend {
			alphaSlots++
			if alphaSlots > maxBlendSlots {
				return drawn, fmt.Errorf("nt3d: frame exceeds GPU binding limit")
			}
		}
	}
	return drawn, nil
}
