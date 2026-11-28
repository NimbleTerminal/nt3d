// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"fmt"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d/math"
)

// GPUBoxRecordBytes is the size of one GPU box record, nt3d's own box
// record: three vec4<f32>, a = (min.xyz, 1), b = (size.xyz,
// bitcast<f32>(datum)), color = (r, g, b, 0), the color sRGB-encoded in
// 0..1 as Box.Color's bytes over 255. color.w must be 0: the box shader
// reads it as the index of the instance transform slot, and a GPU box draw
// binds one slot, the node's, at 0. GPUBoxRecordWGSL declares the record.
const GPUBoxRecordBytes = 48

// GPUBoxIndirectBytes is the size of a GPU box draw's indirect arguments,
// four u32: vertexCount, instanceCount, firstVertex, firstInstance. nt3d
// reads only instanceCount; see GPUBoxes.
const GPUBoxIndirectBytes = 16

// ErrGPUBoxes reports invalid GPU boxes: missing buffers, wrong usages or
// sizes, a zero capacity, bounds that are not finite, or a Geometry with GPU
// boxes and any other content.
var ErrGPUBoxes = errors.New("nt3d: invalid GPU boxes")

// GPUBoxes are boxes whose records live in a caller-owned storage buffer on
// a GPUSession's device, written by the caller's own compute shaders, with
// their count in a caller-owned indirect buffer: drawn in place, with no
// CPU copy. Geometry.GPUBoxes holds them.
//
// Records holds Capacity records of GPUBoxRecordBytes from offset 0 (it may
// be larger; only Capacity·48 bytes are bound). Capacity is at most
// GPUBoxLimit, and its records must fit the session device's storage
// binding limit (GPUSession.BindingLimit); Validate checks the first and
// GPUSession.Encode the second. SetBindingLimit plays no part. Indirect holds draw
// arguments at offset 0, of which nt3d reads only the instance count, word
// 1: each frame, a compute pass of nt3d's writes {36, min(count, Capacity),
// 0, 0} into an indirect buffer nt3d owns and draws from at offset 0. So a
// count past Capacity draws Capacity boxes and never reads past them, and
// the caller's other words are ignored (a nonzero first vertex or first
// instance would otherwise break the box shader's corner indexing, or shift
// its records past the capacity). Both buffers need BufferUsageStorage;
// Indirect needs no BufferUsageIndirect, as nt3d never draws from it.
//
// Bounds is the caller's promise of local bounds holding every box the
// buffers may hold: it is the geometry's Bounds (GeometryBounds includes
// it), used for frustum culling, camera fit and shadow fitting, through the
// node's transform. Boxes outside it may be culled while visible.
//
// GPU boxes draw opaque and lit, as Geometry.Boxes do, at the node's
// transform. They cast no shadows (they receive them), and take no outline,
// drop shadow, material or transparency: a Geometry with GPUBoxes holds
// nothing else (no other primitive, and no Displacement, Billboard,
// LightMapUV, WireGrid, PointStyle or LineWidth), or is ErrGPUBoxes, so it
// stays one draw, and one a GPU pick can reach. Frame.Stats counts its
// node as a drawn instance, and none of its boxes, whose number only the
// GPU knows.
//
// Only a GPUSession on the buffers' device draws them. NewGPURenderer,
// which owns a device of its own, the software and wireframe renderers, and
// Scene.Pick have no records to read, and draw or pick no box of them. The
// geometry is not absent there, though: its Bounds still count where bounds
// do, in camera fit, shadow fitting and culling, so a frame may be framed,
// or its shadow map fitted, around boxes it does not show.
//
// A Frame holds the GPUBoxes value, so the buffers, not their contents: a
// session reads the records and count when the frame's command buffer
// runs. The caller keeps both buffers alive, and their contents written (by
// earlier submissions, or by passes recorded earlier into the frame's
// encoder), until the frames that draw them are submitted.
type GPUBoxes struct {
	Records  *wgpu.Buffer // Storage; caller-owned; at least Capacity·GPUBoxRecordBytes.
	Indirect *wgpu.Buffer // Storage; caller-owned; arguments at offset 0.
	Capacity uint32       // Records available; the count is clamped to it on the GPU.
	Bounds   nt3dmath.AABB
}

// GPUBoxRecordWGSL declares, for a caller's compute shader, the GPU box
// record as struct GPUBoxRecord and pack_gpu_box, which makes one: min and
// size in local units, rgba_srgb a color in 0..1, sRGB-encoded, as
// Box.Color's bytes over 255 (alpha is ignored: boxes are opaque), and
// datum the box's application identifier, kept bit for bit in b.w (NaN
// patterns included). pack_gpu_box writes color.w = 0, which the box
// shader requires (see GPUBoxRecordBytes). Its names are GPUBoxRecord and
// pack_gpu_box alone, so a shader may declare its own Item or the like.
const GPUBoxRecordWGSL = `
// nt3d GPU box record, GPUBoxRecordBytes (48) bytes.
// color.w is 0: the box shader reads it as the instance transform slot.
struct GPUBoxRecord { a: vec4<f32>, b: vec4<f32>, color: vec4<f32> };
fn pack_gpu_box(min: vec3<f32>, size: vec3<f32>, rgba_srgb: vec4<f32>, datum: u32) -> GPUBoxRecord {
	return GPUBoxRecord(vec4<f32>(min, 1.0), vec4<f32>(size, bitcast<f32>(datum)), vec4<f32>(rgba_srgb.rgb, 0.0));
}
`

// gpuBufferFacts is what Validate reads of a buffer.
type gpuBufferFacts struct {
	size  uint64
	usage gputypes.BufferUsage
}

// gpuBufferInfo reads a buffer's size and usage; tests stand in for it.
var gpuBufferInfo = func(b *wgpu.Buffer) gpuBufferFacts {
	return gpuBufferFacts{size: b.Size(), usage: b.Usage()}
}

// Validate checks the buffers, their usages and sizes, the capacity, and
// the bounds, returning ErrGPUBoxes for any fault. The capacity is held to
// GPUBoxLimit, MaxBindingLimit's worth of records, and not to BindingLimit:
// the records live on the caller's device, which the caller sized, so the
// process-wide limit that measures nt3d's own uploads does not apply. The
// device's own storage binding limit is checked where it is known, when a
// GPUSession encodes the frame: Encode returns ErrGPUBoxes for a capacity
// whose records the device cannot bind.
func (b *GPUBoxes) Validate() error {
	if b == nil {
		return fmt.Errorf("%w: nil", ErrGPUBoxes)
	}
	if b.Records == nil || b.Indirect == nil {
		return fmt.Errorf("%w: nil records or indirect buffer", ErrGPUBoxes)
	}
	if b.Capacity < 1 {
		return fmt.Errorf("%w: zero capacity", ErrGPUBoxes)
	}
	need := uint64(b.Capacity) * GPUBoxRecordBytes
	if need > MaxBindingLimit {
		return fmt.Errorf("%w: %d records need %d bytes, past MaxBindingLimit (%d bytes; GPUBoxLimit is %d records)", ErrGPUBoxes, b.Capacity, need, MaxBindingLimit, GPUBoxLimit())
	}
	records, indirect := gpuBufferInfo(b.Records), gpuBufferInfo(b.Indirect)
	if records.usage&gputypes.BufferUsageStorage == 0 || indirect.usage&gputypes.BufferUsageStorage == 0 {
		return fmt.Errorf("%w: records and indirect buffers need BufferUsageStorage", ErrGPUBoxes)
	}
	if records.size < need {
		return fmt.Errorf("%w: records buffer of %d bytes holds fewer than %d records", ErrGPUBoxes, records.size, b.Capacity)
	}
	if indirect.size < GPUBoxIndirectBytes {
		return fmt.Errorf("%w: indirect buffer of %d bytes, under %d", ErrGPUBoxes, indirect.size, GPUBoxIndirectBytes)
	}
	if !b.Bounds.IsValid() || !finiteVec(b.Bounds.Min) || !finiteVec(b.Bounds.Max) || b.Bounds.Min.X > b.Bounds.Max.X || b.Bounds.Min.Y > b.Bounds.Max.Y || b.Bounds.Min.Z > b.Bounds.Max.Z {
		return fmt.Errorf("%w: bounds must be finite and valid", ErrGPUBoxes)
	}
	return nil
}

// validateGPUBoxGeometry checks a geometry's GPU boxes, and that it holds
// nothing else.
func validateGPUBoxGeometry(g *Geometry) error {
	if err := g.GPUBoxes.Validate(); err != nil {
		return err
	}
	if len(g.Points)+len(g.Vertices)+len(g.Indices)+len(g.Boxes)+len(g.Lines)+len(g.Arrows)+len(g.UV)+len(g.NormalUV)+len(g.Tangents)+len(g.GaussianSH)+len(g.GaussianSHLabels) != 0 ||
		g.GaussianSHPalette != nil || g.Clusters != nil || g.Material != nil || g.DropShadow.Strength != 0 || g.Outline.Width != 0 ||
		g.Displacement != nil || g.Billboard != nil || len(g.LightMapUV) != 0 || g.WireGrid != ([2]int{}) || g.PointStyle != (PointStyle{}) || g.LineWidth != 0 {
		return fmt.Errorf("%w: a geometry with GPU boxes holds nothing else", ErrGPUBoxes)
	}
	return nil
}
