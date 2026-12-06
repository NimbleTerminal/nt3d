// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d/math"
)

// GPUPointRecordBytes is the size of one GPU point record, nt3d's own
// PointRecord: three f32 local coordinates, a signed f32 radius (pixels in
// 1..32 when positive, -worldRadius when negative), and one little-endian
// RGBA8 u32 (R | G<<8 | B<<16 | A<<24, sRGB-encoded RGB and straight alpha).
// EncodeGPUPointRecords packs CPU Points in Go; GPUPointRecordWGSL declares
// the struct and packer for WGSL compute shaders.
const GPUPointRecordBytes = 20

// GPUPointIndirectBytes is the size of a GPU point draw's indirect arguments,
// four u32: vertexCount, instanceCount, firstVertex, firstInstance. nt3d reads
// only instanceCount; see GPUPoints.
const GPUPointIndirectBytes = 16

// ErrGPUPoints reports invalid GPU points: missing buffers, wrong usages or
// sizes, zero or oversized capacities, bounds that are not finite, an
// unsupported PointStyle, or a Geometry combining GPUPoints with other content.
var ErrGPUPoints = errors.New("nt3d: invalid GPU points")

// GPUPoints draws points whose records, optional item-index selection, and
// count live in caller-owned storage buffers on a GPUSession's device, with no
// copy through Go memory. Geometry.GPUPoints holds them.
//
// Two shapes are supported:
//   - Clustered LOD selection (such as nt3dclod.GPU): Records holds Capacity
//     20-byte point records (written once via EncodeGPUPointRecords or by a
//     compute shader), Items holds selected u32 indices into Records (such as
//     clodGPU.Items()), and Indirect holds draw arguments whose instanceCount
//     is the selected count (such as clodGPU.Indirect()). ItemsCapacity bounds
//     how many indices Items holds; zero means Capacity.
//   - Dense compute particles: Items is nil, Records holds up to Capacity
//     point records, and Indirect holds the active count in word 1.
//
// Each frame, a compute pass of nt3d's clamps word 1 of Indirect to the draw
// capacity (ItemsCapacity when Items != nil and ItemsCapacity is not zero,
// otherwise Capacity) and writes
// {6, clampedCount, 0, 0} (plus per-column pick arguments) into an nt3d-owned
// indirect buffer, while indexed draws also guard every read of Records by
// Capacity. All caller buffers need BufferUsageStorage; Indirect needs no
// BufferUsageIndirect.
//
// Geometry.PointStyle selects HardPoint or SoftPoint, PixelUnits or WorldUnits
// (used for culling overhang; each record's radius sign governs screen vs
// world sizing), OpaqueBlend or AdditiveBlend, ToonBands, and SoftDistance.
// Opaque GPU points participate in asynchronous GPU picking
// (GPUSession.RequestPick), reporting the selected record index in GPUHit.Index
// and GPUHit.Datum. Non-session renderers and CPU Scene.Pick skip GPUPoints
// while still honoring Bounds in camera fit and culling.
type GPUPoints struct {
	Records       *wgpu.Buffer // Storage; caller-owned; at least Capacity·GPUPointRecordBytes bytes.
	Items         *wgpu.Buffer // Optional storage u32 indices (e.g. nt3dclod.GPU.Items); at least ItemsCapacity·4 bytes.
	Indirect      *wgpu.Buffer // Storage; caller-owned; draw arguments at offset 0 (e.g. nt3dclod.GPU.Indirect).
	Capacity      uint32       // Point records in Records (1..GPUPointLimit).
	ItemsCapacity uint32       // Max item indices drawn when Items != nil (0 means Capacity).
	Bounds        nt3dmath.AABB
}

// GPUPointRecordWGSL declares, for a caller's compute shader, the 20-byte GPU
// point record as struct GPUPointRecord and pack_gpu_point(pos, radius,
// rgba_srgb), where radius is pixels in 1..32 when positive or -worldRadius
// when negative, and rgba_srgb is in 0..1. It declares only GPUPointRecord and
// pack_gpu_point so caller shaders keep their own PointRecord and Item names.
const GPUPointRecordWGSL = `
// nt3d GPU point record, GPUPointRecordBytes (20) bytes.
// radius > 0 is pixels (1..32); radius < 0 is -worldRadius in world units.
struct GPUPointRecord { x: f32, y: f32, z: f32, radius: f32, color: u32 };
fn pack_gpu_point(pos: vec3<f32>, radius: f32, rgba_srgb: vec4<f32>) -> GPUPointRecord {
	let c = vec4<u32>(clamp(rgba_srgb, vec4<f32>(0.0), vec4<f32>(1.0)) * 255.0 + 0.5);
	return GPUPointRecord(pos.x, pos.y, pos.z, radius, c.r | (c.g << 8u) | (c.b << 16u) | (c.a << 24u));
}
`

// EncodeGPUPointRecords appends points to dst in the 20-byte GPUPointRecordBytes
// layout expected by GPUPoints.Records, negating each radius when units is
// WorldUnits. Invalid coordinates, radii, or units return ErrGPUPoints.
func EncodeGPUPointRecords(dst []byte, points []Point, units PointUnits) ([]byte, error) {
	if units > WorldUnits {
		return nil, fmt.Errorf("%w: unknown point units %d", ErrGPUPoints, units)
	}
	need := len(points) * GPUPointRecordBytes
	if cap(dst)-len(dst) < need {
		grown := make([]byte, len(dst), len(dst)+need)
		copy(grown, dst)
		dst = grown
	}
	for i, p := range points {
		if !finiteVec(p.Position) || !validPointRadius(units, p.Radius) {
			return nil, fmt.Errorf("%w: invalid point at index %d", ErrGPUPoints, i)
		}
		r := p.Radius
		if units == WorldUnits {
			r = -r
		}
		col := uint32(p.Color.R) | uint32(p.Color.G)<<8 | uint32(p.Color.B)<<16 | uint32(p.Color.A)<<24
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(p.Position.X))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(p.Position.Y))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(p.Position.Z))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(r))
		dst = binary.LittleEndian.AppendUint32(dst, col)
	}
	return dst, nil
}

func (p *GPUPoints) drawCapacity() uint32 {
	if p.Items != nil && p.ItemsCapacity != 0 {
		return p.ItemsCapacity
	}
	return p.Capacity
}

// Validate checks the buffers, usages, sizes, capacities, and bounds,
// returning ErrGPUPoints for any fault.
func (p *GPUPoints) Validate() error {
	if p == nil {
		return fmt.Errorf("%w: nil", ErrGPUPoints)
	}
	if p.Records == nil || p.Indirect == nil {
		return fmt.Errorf("%w: nil records or indirect buffer", ErrGPUPoints)
	}
	if p.Capacity < 1 {
		return fmt.Errorf("%w: zero capacity", ErrGPUPoints)
	}
	limit := GPUPointLimit()
	if p.Capacity > limit {
		return fmt.Errorf("%w: capacity %d exceeds GPUPointLimit (%d)", ErrGPUPoints, p.Capacity, limit)
	}
	if p.Items == nil && p.ItemsCapacity != 0 {
		return fmt.Errorf("%w: ItemsCapacity set without an Items buffer", ErrGPUPoints)
	}
	need := uint64(p.Capacity) * GPUPointRecordBytes
	records, indirect := gpuBufferInfo(p.Records), gpuBufferInfo(p.Indirect)
	if records.usage&gputypes.BufferUsageStorage == 0 || indirect.usage&gputypes.BufferUsageStorage == 0 {
		return fmt.Errorf("%w: records and indirect buffers need BufferUsageStorage", ErrGPUPoints)
	}
	if records.size < need {
		return fmt.Errorf("%w: records buffer of %d bytes holds fewer than %d records", ErrGPUPoints, records.size, p.Capacity)
	}
	if indirect.size < GPUPointIndirectBytes {
		return fmt.Errorf("%w: indirect buffer of %d bytes, under %d", ErrGPUPoints, indirect.size, GPUPointIndirectBytes)
	}
	if p.Items != nil {
		ic := p.drawCapacity()
		if ic > limit {
			return fmt.Errorf("%w: ItemsCapacity %d exceeds GPUPointLimit (%d)", ErrGPUPoints, ic, limit)
		}
		itemsNeed := uint64(ic) * 4
		items := gpuBufferInfo(p.Items)
		if items.usage&gputypes.BufferUsageStorage == 0 {
			return fmt.Errorf("%w: items buffer needs BufferUsageStorage", ErrGPUPoints)
		}
		if items.size < itemsNeed {
			return fmt.Errorf("%w: items buffer of %d bytes holds fewer than %d indices", ErrGPUPoints, items.size, ic)
		}
	}
	if !p.Bounds.IsValid() || !finiteVec(p.Bounds.Min) || !finiteVec(p.Bounds.Max) || p.Bounds.Min.X > p.Bounds.Max.X || p.Bounds.Min.Y > p.Bounds.Max.Y || p.Bounds.Min.Z > p.Bounds.Max.Z {
		return fmt.Errorf("%w: bounds must be finite and valid", ErrGPUPoints)
	}
	return nil
}

func validateGPUPointGeometry(g *Geometry) error {
	if err := g.GPUPoints.Validate(); err != nil {
		return err
	}
	if g.GPUBoxes != nil ||
		len(g.Points)+len(g.Vertices)+len(g.Indices)+len(g.Boxes)+len(g.Lines)+len(g.Arrows)+len(g.UV)+len(g.NormalUV)+len(g.Tangents)+len(g.GaussianSH)+len(g.GaussianSHLabels) != 0 ||
		g.GaussianSHPalette != nil || g.Clusters != nil || g.Material != nil || g.DropShadow.Strength != 0 || g.Outline.Width != 0 ||
		g.Displacement != nil || g.Billboard != nil || len(g.LightMapUV) != 0 || g.WireGrid != ([2]int{}) || g.LineWidth != 0 {
		return fmt.Errorf("%w: a geometry with GPU points holds no other primitives or surface attributes", ErrGPUPoints)
	}
	if err := validPointStyle(g.PointStyle); err != nil {
		return fmt.Errorf("%w: %w", ErrGPUPoints, err)
	}
	if g.PointStyle.Shape == GaussianPoint || g.PointStyle.Blend == AlphaBlend || g.PointStyle.Texture != nil || g.PointStyle.Precise || g.PointStyle.SHDCOnly {
		return fmt.Errorf("%w: GPU points support untextured HardPoint or SoftPoint with OpaqueBlend or AdditiveBlend", ErrGPUPoints)
	}
	return nil
}
