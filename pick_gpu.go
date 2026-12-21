// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d/math"
)

// maxPicks is the most GPU picks queued and in flight on a session
// together, and so its staging slots and the ID target's columns.
const maxPicks = 8

// pickParamsBytes is the scene uniform's pick pixels, a vec4 a column (see
// pick.wgsl), at pickParamsOffset, its end.
const (
	pickParamsBytes  = maxPicks * 16
	pickParamsOffset = uniformSize - pickParamsBytes
)

// pickSlotBytes is a staging slot's size: one texel row of a texture copy,
// padded to the 256-byte row alignment copies need. A pick reads 16 bytes.
const pickSlotBytes = 256

// ErrPickCapacity reports a RequestPick past the eight picks a session
// holds queued or in flight (not yet delivered by PollPick).
var ErrPickCapacity = errors.New("nt3d: too many pending picks")

// PickTicket identifies one GPU pick request. Tickets increase with each
// request, from 1.
type PickTicket uint64

// GPUHit is the result of a GPU pick (GPUSession.RequestPick): what the
// frame extracting it shows at the pixel, front-most, of what the GPU pick
// covers. X and Y are the pixel as requested, in target coordinates.
//
// When Hit, Node, Name and Data (the node's Scene.SetNodeData value) and
// Primitive name what was hit (TrianglePrimitive,
// BoxPrimitive or PointPrimitive), Index the triangle (its index in the
// geometry's Indices over three), box (for GPU boxes, the record) or
// point, and Datum its data: a box's or point's Datum unchanged, a GPU
// box's record datum bits as int(uint32), and for a triangle its index,
// as Hit has; both are ints, as Hit's are. uint32(Datum) recovers a GPU
// box's record bits whatever the width of int.
// Position is the world point under the pixel centre and Depth its depth,
// 0 at the near plane and 1 at the far one, as Hit.Depth is; WorldPosition
// is Position in float64, the frame's Origin added, as Hit.WorldPosition
// is. Without a hit they are zero.
//
// Generation is the session's pick generation (SetPickGeneration) at the
// Encode that extracted the pick, which the result describes; Stale is set
// when it differs from the generation at the request: the result is then of
// that later frame, not of the one the request was made against. A pick
// stranded by an Encode into another target (see RequestPick) is a Stale
// miss with its request's generation, as is a pick whose readback failed
// (a map fails only when cancelled), with its extraction's.
type GPUHit struct {
	Ticket        PickTicket
	Hit           bool
	Node          NodeID
	Name          string
	Data          any
	Primitive     Primitive
	Index         int
	Datum         int
	Depth         float32
	Position      nt3dmath.Vec3
	WorldPosition [3]float64
	Stale         bool
	Generation    uint64
	X, Y          int
}

// pickRequest is one request: its target, pixel, and the generation it was
// made at.
type pickRequest struct {
	ticket   PickTicket
	color    *wgpu.TextureView
	w, h     int
	viewport image.Rectangle
	x, y     int
	gen      uint64
}

// newPickRequest is a request for pixel (x, y) of target, made at
// generation gen. Its viewport is the rectangle the target draws into, so
// a zero Viewport and the whole target spelled out are one.
func newPickRequest(ticket PickTicket, target GPUTarget, x, y int, gen uint64) pickRequest {
	return pickRequest{ticket: ticket, color: target.Color, w: target.Width, h: target.Height, viewport: targetViewport(target), x: x, y: y, gen: gen}
}

// matches reports whether an Encode into t takes the request: the same
// size and viewport (a zero Viewport being the whole target), and the same
// view unless the request named none.
func (r pickRequest) matches(t GPUTarget) bool {
	return (r.color == nil || r.color == t.Color) && r.w == t.Width && r.h == t.Height && r.viewport == targetViewport(t)
}

// pickFrame is what resolving an extracted pick reads of its frame.
type pickFrame struct {
	draws   []Draw
	origin  [3]float64
	inverse nt3dmath.Mat4
	ok      bool // inverse exists
	w, h    int
}

type pickSlotState uint8

const (
	pickFree      pickSlotState = iota
	pickExtracted               // An Encode recorded its copy into the slot.
	pickMapping                 // MarkSubmitted started its MapAsync.
)

// pickSlot is a staging buffer and the pick it holds, from extraction until
// PollPick delivers it.
type pickSlot struct {
	buf     *wgpu.Buffer // MapRead|CopyDst, pickSlotBytes.
	state   pickSlotState
	req     pickRequest
	gen     uint64 // The generation at extraction.
	fx, fy  int    // The frame pixel.
	frame   *pickFrame
	pending *wgpu.MapPending
}

// gpuPicker is a session's GPU picking: the queue, the staging slots, the
// misses resolved without a pass, the slots the last Encode extracted, and
// the pick pass's targets and pipelines, made at the first pick.
type gpuPicker struct {
	queue     []pickRequest
	slots     [maxPicks]pickSlot
	misses    []GPUHit
	encoded   []int
	last      PickTicket
	gen       uint64
	ids       *wgpu.Texture // RGBA32Uint, maxPicks×1: a column a slot.
	depth     *wgpu.Texture // Depth32Float, maxPicks×1.
	idView    *wgpu.TextureView
	depthView *wgpu.TextureView
	// Meshes, boxes (and GPU boxes), points; textured meshes and
	// cutouts, made with the textured layout, plus lazy double-sided and layered variants.
	mesh, box, point, pointIndexed, texture, cutout                  *wgpu.RenderPipeline
	meshDouble, textureDouble, cutoutDouble                          *wgpu.RenderPipeline
	arrayTexture, arrayCutout, arrayTextureDouble, arrayCutoutDouble *wgpu.RenderPipeline
	mapStarts                                                        int // MapAsync calls, for tests.
}

// pending is the number of picks queued or in flight.
func (p *gpuPicker) pending() int {
	n := len(p.queue) + len(p.misses)
	for _, s := range p.slots {
		if s.state != pickFree {
			n++
		}
	}
	return n
}

// RequestPick asks what the frame shows at pixel (x, y) of target, in the
// target's coordinates (a Viewport's pixels are offset by its origin): the
// front-most opaque mesh triangle, box, GPU box or unsorted opaque point
// there, as the scene pass depth tests them. It returns at once; the next
// Encode into a matching target (the same Width, Height and Viewport, a
// zero Viewport being the whole target however the other spells it, and
// the same Color view unless target.Color is nil, which matches any view)
// extracts it, drawing that frame's pickable geometry again into a one-pixel
// ID and depth target and copying the pixel into a staging slot; the host
// submits the encoder and marks it with MarkSubmitted, which starts the
// slot's MapAsync; PollPick delivers the GPUHit. From extraction until
// delivery the session holds the frame's Draws slice, from which it reads
// the hit's node, name, data and CPU datum: the caller does not reuse or
// rewrite that slice's elements until the pick is delivered. A pixel outside the frame (outside
// a non-empty Viewport) is a miss, delivered by the PollPick after the
// Encode that takes it, with no pass or readback. An Encode into a target
// that does not match a queued pick strands it: a session draws one
// viewport (see the guide's Host GPU data page), so the pick's target is gone,
// and the pick is delivered by the next PollPick as a Stale miss, freeing
// its capacity.
//
// The pass costs, for each pick, the vertex work of the opaque draws that
// may cover its pixel: a draw is skipped for a pick when the frame culls
// (Frame.Cull) and every instance's bounds, widened as frustum culling
// widens them, lie outside the pixel's own frustum.
//
// The pick pass draws at the frame's own resolution, one sample at the
// pixel centre, whatever Frame.Supersample is (the scene's supersampled
// pixels average about that centre). It uses the frame's camera, matrices,
// culling, transforms, vertex code and depth test, so nothing behind the
// front-most covered surface is reported. It covers opaque meshes (an
// AlphaCutout one through its base texture's alpha against its threshold;
// a Material.Shader's alpha is not consulted), boxes, GPU boxes (Index the
// record, Datum its datum bits) and opaque, untextured points that are not
// sorted; lines, arrows, sprites (textured points), billboards and labels,
// transparent meshes, meshes with a Geometry.Displacement, and blended or
// sorted points are neither reported nor occlude. Scene.Pick, on the CPU,
// covers those (but not GPU boxes, whose records only the GPU holds).
//
// An encoder Encode recorded into is submitted, or discarded, before Close:
// Close waits only for maps already started, and releases the session's
// resources, the staging slots an extracted pick copies into among them,
// which that encoder still references.
//
// At most eight picks are queued or in flight together (extracted and not
// yet delivered); RequestPick past them returns ErrPickCapacity. A request
// records the session's pick generation; see GPUHit.Stale.
func (s *GPUSession) RequestPick(target GPUTarget, x, y int) (PickTicket, error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	p := &s.picks
	if s.g.closed || s.dev == nil {
		return 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if target.Width <= 0 || target.Height <= 0 {
		return 0, fmt.Errorf("nt3d: invalid GPU pick target dimensions %dx%d", target.Width, target.Height)
	}
	if n := p.pending(); n >= maxPicks {
		return 0, fmt.Errorf("%w: %d queued or in flight, at most %d", ErrPickCapacity, n, maxPicks)
	}
	p.last++
	p.queue = append(p.queue, newPickRequest(p.last, target, x, y, p.gen))
	return p.last, nil
}

// SetPickGeneration sets the session's pick generation: a value the host
// changes when what a pick would mean changes (its camera, its scene, its
// interpretation of the data). Requests record it, the Encode that extracts
// them records it again, and a result whose two differ is Stale.
func (s *GPUSession) SetPickGeneration(gen uint64) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	s.picks.gen = gen
}

// MarkSubmitted marks that the host has submitted (Queue.Submit) the
// command buffer holding the session's last Encode. It starts the MapAsync
// of each pick that Encode extracted; that is the only place a map starts,
// so no staging slot is mapped while an unsubmitted command buffer copies
// into it. Call it after each submit of an encoder Encode recorded picks
// into; with nothing to map it does nothing. Picks of an Encode not marked
// submitted before the next Encode are extracted again by that one. Render
// marks its own submission.
func (s *GPUSession) MarkSubmitted() error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	s.g.gpuTimer.markSubmitted()
	return s.picks.submitted()
}

func (p *gpuPicker) submitted() error {
	for k, i := range p.encoded {
		slot := &p.slots[i]
		if slot.state != pickExtracted {
			continue
		}
		pending, err := slot.buf.MapAsync(wgpu.MapModeRead, 0, 16)
		if err != nil {
			// Those mapped so far keep mapping; a retry maps the rest.
			p.encoded = p.encoded[k:]
			return fmt.Errorf("nt3d: GPU pick slot %d MapAsync: %w", i, err)
		}
		p.mapStarts++
		slot.state, slot.pending = pickMapping, pending
	}
	p.encoded = nil
	return nil
}

// PollPick drives the device's completed work without blocking
// (Device.Poll(PollPoll)) and returns, by ticket, the picks resolved since
// the last call: those whose readback has finished, and misses resolved
// without one. It frees their slots. It returns nil when there are none, or
// on a closed session.
func (s *GPUSession) PollPick() []GPUHit {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return nil
	}
	p := &s.picks
	out := p.misses
	p.misses = nil
	if slices.ContainsFunc(p.slots[:], func(s pickSlot) bool { return s.state == pickMapping }) {
		s.dev.Poll(wgpu.PollPoll)
	}
	for i := range p.slots {
		slot := &p.slots[i]
		if slot.state != pickMapping {
			continue
		}
		ready, err := slot.pending.Status()
		if !ready {
			continue
		}
		slot.pending.Release()
		hit := GPUHit{Ticket: slot.req.ticket, X: slot.req.x, Y: slot.req.y, Stale: slot.req.gen != slot.gen, Generation: slot.gen}
		if err == nil {
			err = slot.decode(&hit)
			_ = slot.buf.Unmap()
		}
		if err != nil {
			// A map fails only when cancelled; deliver it, a stale miss.
			hit = GPUHit{Ticket: hit.Ticket, X: hit.X, Y: hit.Y, Stale: true, Generation: hit.Generation}
		}
		*slot = pickSlot{buf: slot.buf}
		out = append(out, hit)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b GPUHit) int { return cmp.Compare(a.Ticket, b.Ticket) })
	return out
}

// decode reads a mapped slot's ID and depth (pick.wgsl) into h, through
// its frame.
func (slot *pickSlot) decode(h *GPUHit) error {
	rng, err := slot.buf.MappedRange(0, 16)
	if err != nil {
		return err
	}
	defer rng.Release()
	b := rng.Bytes()
	if len(b) < 16 {
		return fmt.Errorf("nt3d: GPU pick mapped %d bytes, want 16", len(b))
	}
	w0, index, datum, depth := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint32(b[8:]), math.Float32frombits(binary.LittleEndian.Uint32(b[12:]))
	f := slot.frame
	tag, kind := int(w0&0xFFFFFF), Primitive(w0>>24)
	if tag == 0 || tag >= pickTagLimit || tag > len(f.draws) {
		return nil // A miss, a geometry past the tag's reach, or none of this frame.
	}
	d := &f.draws[tag-1]
	g := &d.Geometry
	h.Hit, h.Node, h.Name, h.Data, h.Primitive, h.Index, h.Depth = true, d.Node, d.Name, d.Data, kind, int(index), depth
	switch {
	case kind == PointPrimitive && g.GPUPoints != nil:
		h.Datum = int(datum)
	case kind == PointPrimitive && int(index) < len(g.Points):
		h.Datum = g.Points[index].Datum
	case kind == BoxPrimitive && g.GPUBoxes != nil:
		h.Datum = int(datum)
	case kind == BoxPrimitive && int(index) < len(g.Boxes):
		h.Datum = g.Boxes[index].Datum
	case kind == TrianglePrimitive:
		h.Datum = int(datum)
	}
	if kind == PointPrimitive && d.OnTop && g.PointStyle.Shape != GaussianPoint {
		h.Depth = 0 // Where it is drawn, as Scene.Pick has it; depth is its own.
	}
	if f.ok {
		nx := 2*(float32(slot.fx)+.5)/float32(f.w) - 1
		ny := 1 - 2*(float32(slot.fy)+.5)/float32(f.h)
		x, y, z, w := f.inverse.Transform(nt3dmath.Vec3{X: nx, Y: ny, Z: depth})
		if w != 0 {
			// As Scene.Pick reports it: the frame's Origin added back.
			wp := [3]float64{f.origin[0] + float64(x/w), f.origin[1] + float64(y/w), f.origin[2] + float64(z/w)}
			h.WorldPosition = wp
			h.Position = nt3dmath.Vec3{X: float32(wp[0]), Y: float32(wp[1]), Z: float32(wp[2])}
		}
	}
	return nil
}

// pickTagLimit is the tag that means "past the tag's reach": the 24 bits
// of the ID's first word that carry a tag, all set. An instance record's
// tag, a float, is exact below 2²⁴, so frame geometries 0..pickTagLimit-2
// are reported, and those from pickTagLimit-1 on, tagged pickTagLimit,
// pick as misses (they still occlude), never as another geometry.
const pickTagLimit = 1<<24 - 1

// pickTag is the tag of frame geometry i's instance records: i+1, at most
// pickTagLimit.
func pickTag(i int) uint32 { return uint32(min(i+1, pickTagLimit)) }

// retake returns the picks of an Encode not marked with MarkSubmitted to the
// queue, in ticket order, for this Encode to extract again.
func (p *gpuPicker) retake() {
	for _, i := range p.encoded {
		if slot := &p.slots[i]; slot.state == pickExtracted {
			p.queue = append(p.queue, slot.req)
			*slot = pickSlot{buf: slot.buf}
		}
	}
	p.encoded = nil
	slices.SortFunc(p.queue, func(a, b pickRequest) int { return cmp.Compare(a.ticket, b.ticket) })
}

// encodePicks extracts the queued picks that target matches, after the
// frame's passes: misses outside the frame directly, the rest through the
// pick pass and a copy each into a free slot. It changes no request or slot
// until the pass is recorded, so a failure leaves them queued.
func (s *GPUSession) encodePicks(enc *wgpu.CommandEncoder, f Frame, target GPUTarget) error {
	p := &s.picks
	if len(p.queue) == 0 {
		return nil
	}
	var keep []pickRequest // Not reached: requests and slots are at most maxPicks.
	var misses []GPUHit
	type take struct {
		req    pickRequest
		fx, fy int
		slot   int
	}
	var takes []take
	free := 0
	for _, r := range p.queue {
		if !r.matches(target) {
			// Stranded: the session's target is no longer the pick's.
			misses = append(misses, GPUHit{Ticket: r.ticket, X: r.x, Y: r.y, Stale: true, Generation: r.gen})
			continue
		}
		fx, fy := r.x-target.Viewport.Min.X, r.y-target.Viewport.Min.Y
		if fx < 0 || fy < 0 || fx >= f.Width || fy >= f.Height {
			misses = append(misses, GPUHit{Ticket: r.ticket, X: r.x, Y: r.y, Stale: r.gen != p.gen, Generation: p.gen})
			continue
		}
		for free < maxPicks && p.slots[free].state != pickFree {
			free++
		}
		if free == maxPicks {
			keep = append(keep, r)
			continue
		}
		takes = append(takes, take{r, fx, fy, free})
		free++
	}
	if len(takes) > 0 {
		if err := s.ensurePicks(); err != nil {
			return err
		}
		params := make([]byte, pickParamsBytes)
		columns := make([]int, len(takes))
		for i, t := range takes {
			cx := 2*(float32(t.fx)+.5)/float32(f.Width) - 1
			cy := 1 - 2*(float32(t.fy)+.5)/float32(f.Height)
			copy(params[16*t.slot:], floats(cx, cy, float32(f.Width), float32(f.Height)))
			columns[i] = t.slot
		}
		if err := s.dev.Queue().WriteBuffer(s.g.uniform, pickParamsOffset, params); err != nil {
			return err
		}
		pixels := make([][2]int, len(takes))
		for i, t := range takes {
			pixels[i] = [2]int{t.fx, t.fy}
		}
		if err := s.drawPicks(enc, f, columns, pixels); err != nil {
			return err
		}
		frame := &pickFrame{draws: f.Draws, origin: f.Origin, w: f.Width, h: f.Height}
		frame.inverse, frame.ok = f.Matrix.Inverse()
		for _, t := range takes {
			slot := &p.slots[t.slot]
			slot.state, slot.req, slot.gen, slot.fx, slot.fy, slot.frame = pickExtracted, t.req, p.gen, t.fx, t.fy, frame
			p.encoded = append(p.encoded, t.slot)
		}
	}
	p.queue = keep
	p.misses = append(p.misses, misses...)
	return nil
}

// drawPicks records the pick pass, one column a pick (at frame pixel
// pixels[i] for columns[i]), and the copy of each column into its slot.
func (s *GPUSession) drawPicks(enc *wgpu.CommandEncoder, f Frame, columns []int, pixels [][2]int) error {
	g, p := &s.g, &s.picks
	var needMeshDouble, needTexDouble, needCutDouble, needArrayTexDouble, needArrayCutDouble, needPointIndexed bool
	for _, d := range g.draws {
		fd := &f.Draws[d.index]
		geom := &fd.Geometry
		if d.set.gpuPoints != nil && d.set.gpuPoints.indexed && !fd.blendedPoints() {
			needPointIndexed = true
		}
		if geom.Billboard != nil || fd.transparent() || geom.Displacement != nil || !geom.Material.doubleSided() {
			continue
		}
		if mapped(*geom) {
			if d.geom.batches[slotTextured].count > 0 {
				if geom.Material.layered() {
					if p.arrayTexture != nil {
						if geom.Material != nil && geom.Material.cutout() && !fd.transmitting() {
							needArrayCutDouble = true
						} else {
							needArrayTexDouble = true
						}
					}
				} else if p.texture != nil {
					if geom.Material != nil && geom.Material.cutout() && !fd.transmitting() {
						needCutDouble = true
					} else {
						needTexDouble = true
					}
				}
			}
		} else if d.geom.batches[slotMesh].count > 0 {
			needMeshDouble = true
		}
	}
	if err := p.ensureDoublePipelines(s.dev, g, needMeshDouble, needTexDouble, needCutDouble, needArrayTexDouble, needArrayCutDouble, needPointIndexed); err != nil {
		return err
	}
	pass, err := g.beginRenderPass(enc, &wgpu.RenderPassDescriptor{
		Label:                  "nt3d pick",
		ColorAttachments:       []wgpu.RenderPassColorAttachment{{View: p.idView, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}},
		DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: p.depthView, DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1, StencilReadOnly: true},
	}, gpuStagePost)
	if err != nil {
		return err
	}
	// Lighting is bound after each pipeline, as setScenePipeline binds it:
	// Vulkan binds a group through the current pipeline's layout, so it
	// needs one set, and a change of group 0's layout unbinds group 1.
	setPipeline := func(pipeline *wgpu.RenderPipeline) {
		pass.SetPipeline(pipeline)
		pass.SetBindGroup(1, g.noShadow.bind, nil)
	}
	aniso := f.anisotropy()
	for k, col := range columns {
		pass.SetViewport(gputypes.Viewport{X: float32(col), Width: 1, Height: 1, MaxDepth: 1})
		pass.SetScissorRect(gputypes.ScissorRect{X: uint32(col), Width: 1, Height: 1})
		first := uint32(col) << 28
		for _, d := range g.draws {
			geom := &f.Draws[d.index].Geometry
			// As drawScene draws them opaque, depth writing. A displaced
			// mesh is drawn by a hook shader of its own, which the pick
			// pass does not have: it is neither reported nor occludes.
			fd := &f.Draws[d.index]
			if geom.Billboard != nil || fd.transparent() || geom.Displacement != nil || pickCulled(f, d, pixels[k]) {
				continue
			}
			if d.set.gpuBoxes != nil {
				setPipeline(p.box)
				pass.SetBindGroup(0, d.set.gpuBoxes.bind, nil)
				pass.DrawIndirect(d.set.gpuBoxes.args, uint64(GPUBoxIndirectBytes*(1+col)))
				continue
			}
			if d.set.gpuPoints != nil {
				if !fd.blendedPoints() {
					if d.set.gpuPoints.indexed {
						setPipeline(p.pointIndexed)
					} else {
						setPipeline(p.point)
					}
					pass.SetBindGroup(0, d.set.gpuPoints.bind, noRunOffset)
					pass.DrawIndirect(d.set.gpuPoints.args, uint64(GPUPointIndirectBytes*(1+col)))
				}
				continue
			}
			double := geom.Material.doubleSided()
			if b := d.geom.batches[slotMesh]; b.count > 0 && !mapped(*geom) {
				if double {
					setPipeline(p.meshDouble)
				} else {
					setPipeline(p.mesh)
				}
				pass.SetBindGroup(0, d.set.binds[slotMesh], nil)
				pass.Draw(gputypes.DrawArgs{VertexCount: b.count, InstanceCount: d.count, FirstVertex: first})
			}
			if b := d.geom.batches[slotTextured]; b.count > 0 && mapped(*geom) {
				isLayered := geom.Material.layered()
				hasPipe := (!isLayered && p.texture != nil) || (isLayered && p.arrayTexture != nil)
				if hasPipe {
					if isLayered {
						if geom.Material != nil && geom.Material.cutout() && !fd.transmitting() {
							if double {
								setPipeline(p.arrayCutoutDouble)
							} else {
								setPipeline(p.arrayCutout)
							}
						} else if double {
							setPipeline(p.arrayTextureDouble)
						} else {
							setPipeline(p.arrayTexture)
						}
					} else {
						if geom.Material != nil && geom.Material.cutout() && !fd.transmitting() {
							if double {
								setPipeline(p.cutoutDouble)
							} else {
								setPipeline(p.cutout)
							}
						} else if double {
							setPipeline(p.textureDouble)
						} else {
							setPipeline(p.texture)
						}
					}
					matBind := d.matBind
					if matBind == nil {
						matBind = g.materialBinds[g.materialKey(geom.Material, aniso)]
					}
					pass.SetBindGroup(0, d.set.binds[slotTextured], nil)
					pass.SetBindGroup(2, matBind, nil)
					pass.Draw(gputypes.DrawArgs{VertexCount: b.count, InstanceCount: d.count, FirstVertex: first})
				}
			}
			if b := d.geom.batches[slotBox]; b.count > 0 {
				setPipeline(p.box)
				pass.SetBindGroup(0, d.set.binds[slotBox], nil)
				pass.Draw(gputypes.DrawArgs{VertexCount: 36, InstanceCount: b.count, FirstVertex: first})
			}
			if b := d.geom.batches[slotPoint]; b.count > 0 && !fd.blendedPoints() && geom.PointStyle.Texture == nil {
				setPipeline(p.point)
				pass.SetBindGroup(0, d.set.binds[slotPoint], noRunOffset)
				pass.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: b.count, FirstVertex: first})
			}
		}
	}
	if err := pass.End(); err != nil {
		return err
	}
	enc.TransitionTextures([]wgpu.TextureBarrier{{Texture: p.ids, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageRenderAttachment, NewUsage: gputypes.TextureUsageCopySrc}}})
	for _, col := range columns {
		enc.CopyTextureToBuffer(p.ids, p.slots[col].buf, []wgpu.BufferTextureCopy{{
			BufferLayout: wgpu.ImageDataLayout{BytesPerRow: pickSlotBytes, RowsPerImage: 1},
			TextureBase:  wgpu.ImageCopyTexture{Texture: p.ids, Origin: wgpu.Origin3D{X: uint32(col)}, Aspect: gputypes.TextureAspectAll},
			Size:         wgpu.Extent3D{Width: 1, Height: 1, DepthOrArrayLayers: 1},
		}})
	}
	enc.TransitionTextures([]wgpu.TextureBarrier{{Texture: p.ids, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopySrc, NewUsage: gputypes.TextureUsageRenderAttachment}}})
	return nil
}

// ensurePicks makes the pick pass's targets, slots and pipelines, once,
// and the textured pipelines once the session has textured meshes.
func (s *GPUSession) ensurePicks() (err error) {
	g, p, dev := &s.g, &s.picks, s.dev
	if p.ids == nil {
		target := func(label string, format gputypes.TextureFormat, usage gputypes.TextureUsage) (*wgpu.Texture, *wgpu.TextureView, error) {
			tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{Label: label, Size: wgpu.Extent3D{Width: maxPicks, Height: 1, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: format, Usage: usage})
			if err != nil {
				return nil, nil, err
			}
			view, err := dev.CreateTextureView(tex, nil)
			if err != nil {
				tex.Release()
				return nil, nil, err
			}
			return tex, view, nil
		}
		ids, idView, err := target("nt3d pick IDs", gputypes.TextureFormatRGBA32Uint, gputypes.TextureUsageRenderAttachment|gputypes.TextureUsageCopySrc)
		if err != nil {
			return err
		}
		depth, depthView, err := target("nt3d pick depth", gputypes.TextureFormatDepth32Float, gputypes.TextureUsageRenderAttachment)
		if err != nil {
			idView.Release()
			ids.Release()
			return err
		}
		p.ids, p.idView, p.depth, p.depthView = ids, idView, depth, depthView
	}
	for i := range p.slots {
		if p.slots[i].buf == nil {
			if p.slots[i].buf, err = dev.CreateBuffer(&wgpu.BufferDescriptor{Label: fmt.Sprintf("nt3d pick staging %d", i), Size: pickSlotBytes, Usage: wgpu.BufferUsageMapRead | wgpu.BufferUsageCopyDst}); err != nil {
				return err
			}
		}
	}
	pipeline := func(dst **wgpu.RenderPipeline, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string, cull gputypes.CullMode) error {
		if *dst != nil {
			return nil
		}
		var err error
		*dst, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
			Label: "nt3d pick " + vertex + " " + fragment, Layout: layout,
			Vertex:       wgpu.VertexState{Module: shader, EntryPoint: vertex},
			Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: cull},
			DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
			Multisample:  gputypes.DefaultMultisampleState(),
			Fragment:     &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: gputypes.TextureFormatRGBA32Uint, WriteMask: gputypes.ColorWriteMaskAll}}},
		})
		return err
	}
	if err = pipeline(&p.mesh, g.layout, g.shader, "vs_pick_mesh", "fs_pick", gputypes.CullModeBack); err != nil {
		return err
	}
	if err = pipeline(&p.box, g.layout, g.shader, "vs_pick_box", "fs_pick", gputypes.CullModeBack); err != nil {
		return err
	}
	if err = pipeline(&p.point, g.pointLayout, g.shader, "vs_pick_point", "fs_pick_point", gputypes.CullModeNone); err != nil {
		return err
	}
	if g.textureLayout != nil {
		if err = pipeline(&p.texture, g.textureLayout, g.shader, "vs_pick_texture", "fs_pick", gputypes.CullModeBack); err != nil {
			return err
		}
		if err = pipeline(&p.cutout, g.textureLayout, g.shader, "vs_pick_texture", "fs_pick_cutout", gputypes.CullModeBack); err != nil {
			return err
		}
	}
	if g.arrayTextureLayout != nil && g.arrayShader != nil {
		if err = pipeline(&p.arrayTexture, g.arrayTextureLayout, g.arrayShader, "vs_pick_texture", "fs_pick", gputypes.CullModeBack); err != nil {
			return err
		}
		if err = pipeline(&p.arrayCutout, g.arrayTextureLayout, g.arrayShader, "vs_pick_texture", "fs_pick_cutout", gputypes.CullModeBack); err != nil {
			return err
		}
	}
	return nil
}

func (p *gpuPicker) ensureDoublePipelines(dev *wgpu.Device, g *gpuRenderer, needMesh, needTex, needCutout, needArrayTex, needArrayCutout, needPointIndexed bool) error {
	makePipe := func(dst **wgpu.RenderPipeline, layout *wgpu.PipelineLayout, shader *wgpu.ShaderModule, vertex, fragment string) error {
		if *dst != nil {
			return nil
		}
		var err error
		*dst, err = dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
			Label: "nt3d pick double " + vertex + " " + fragment, Layout: layout,
			Vertex:       wgpu.VertexState{Module: shader, EntryPoint: vertex},
			Primitive:    gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
			DepthStencil: &wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual},
			Multisample:  gputypes.DefaultMultisampleState(),
			Fragment:     &wgpu.FragmentState{Module: shader, EntryPoint: fragment, Targets: []gputypes.ColorTargetState{{Format: gputypes.TextureFormatRGBA32Uint, WriteMask: gputypes.ColorWriteMaskAll}}},
		})
		return err
	}
	if needMesh {
		if err := makePipe(&p.meshDouble, g.layout, g.shader, "vs_pick_mesh", "fs_pick"); err != nil {
			return err
		}
	}
	if needTex && g.textureLayout != nil {
		if err := makePipe(&p.textureDouble, g.textureLayout, g.shader, "vs_pick_texture", "fs_pick"); err != nil {
			return err
		}
	}
	if needCutout && g.textureLayout != nil {
		if err := makePipe(&p.cutoutDouble, g.textureLayout, g.shader, "vs_pick_texture", "fs_pick_cutout"); err != nil {
			return err
		}
	}
	if needArrayTex && g.arrayTextureLayout != nil && g.arrayShader != nil {
		if err := makePipe(&p.arrayTextureDouble, g.arrayTextureLayout, g.arrayShader, "vs_pick_texture", "fs_pick"); err != nil {
			return err
		}
	}
	if needArrayCutout && g.arrayTextureLayout != nil && g.arrayShader != nil {
		if err := makePipe(&p.arrayCutoutDouble, g.arrayTextureLayout, g.arrayShader, "vs_pick_texture", "fs_pick_cutout"); err != nil {
			return err
		}
	}
	if needPointIndexed {
		if err := makePipe(&p.pointIndexed, g.pointLayout, g.shader, "vs_pick_point_indexed", "fs_pick_point"); err != nil {
			return err
		}
	}
	return nil
}

// close waits for every map in flight to finish (Device.Poll(PollWait), so
// no mapping outlives its buffer), unmaps and releases the slots, and
// releases the targets and pipelines. Queued and undelivered picks are
// dropped with the session.
func (p *gpuPicker) close(dev *wgpu.Device) {
	if slices.ContainsFunc(p.slots[:], func(s pickSlot) bool { return s.state == pickMapping }) {
		dev.Poll(wgpu.PollWait)
	}
	for i := range p.slots {
		slot := &p.slots[i]
		if slot.pending != nil {
			slot.pending.Status()
			slot.pending.Release()
		}
		if slot.buf != nil {
			if st := slot.buf.MapState(); st == wgpu.MapStateMapped || st == wgpu.MapStatePending {
				_ = slot.buf.Unmap()
			}
			slot.buf.Release()
		}
		*slot = pickSlot{}
	}
	for _, pl := range []*wgpu.RenderPipeline{
		p.mesh, p.meshDouble, p.box, p.point, p.pointIndexed,
		p.texture, p.textureDouble, p.cutout, p.cutoutDouble,
		p.arrayTexture, p.arrayTextureDouble, p.arrayCutout, p.arrayCutoutDouble,
	} {
		if pl != nil {
			pl.Release()
		}
	}
	if p.idView != nil {
		p.idView.Release()
		p.ids.Release()
	}
	if p.depthView != nil {
		p.depthView.Release()
		p.depth.Release()
	}
	*p = gpuPicker{last: p.last, gen: p.gen}
}

// pickCulled reports whether draw d may be skipped for the pick of frame
// pixel px: the frame culls, and every instance's bounds lie outside the
// pixel's frustum, widened by the geometry's overhang as Frame.drawn widens
// the view's (a frame pixel is two units of the pixel's NDC). The pixel's
// frustum is the view's through the matrix pick.wgsl applies in clip space.
func pickCulled(f Frame, d gpuDraw, px [2]int) bool {
	if !f.Cull || len(d.members) == 0 {
		return false
	}
	w, h := float32(f.Width), float32(f.Height)
	cx := 2*(float32(px[0])+.5)/w - 1
	cy := 1 - 2*(float32(px[1])+.5)/h
	var m nt3dmath.Mat4
	m[0], m[12] = w, -cx*w
	m[5], m[13] = h, -cy*h
	m[10], m[15] = 1, 1
	view := m.Mul(f.Matrix)
	for _, i := range d.members {
		dr := &f.Draws[i]
		g := &dr.Geometry
		if !g.Bounds.IsValid() {
			return false
		}
		pad := 2 * overhang(g, &dr.state)
		clip := view.Mul(dr.world())
		if !clip.Outside(g.Bounds.Min, g.Bounds.Max, pad, pad) {
			return false
		}
	}
	return true
}
