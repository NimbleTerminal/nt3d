// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package main

import (
	"context"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
)

// One dispatch of the example's compute writes the ground pattern (not
// left zero, as a miscompiled entry point would) and every box record.
func TestGPUExampleCompute(t *testing.T) {
	inst := must(wgpu.CreateInstance(nil))
	defer inst.Release()
	adapter := must(inst.RequestAdapter(&wgpu.RequestAdapterOptions{PowerPreference: gputypes.PowerPreferenceHighPerformance}))
	defer adapter.Release()
	dev := must(adapter.RequestDevice(nil))
	defer dev.Release()
	g := newGPU(dev)
	defer g.release()
	const n, size = 16, 64
	f := g.newField(n, size)
	defer f.release()

	const row = size * 4 // 256 bytes, the copy alignment.
	staging := must(dev.CreateBuffer(&wgpu.BufferDescriptor{Size: row*size + n*n*nt3d.GPUBoxRecordBytes, Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead}))
	defer staging.Release()
	enc := must(dev.CreateCommandEncoder(nil))
	if err := g.compute(enc, f, 1.5, 7); err != nil {
		t.Fatal(err)
	}
	enc.TransitionTextures([]wgpu.TextureBarrier{{Texture: f.tex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageStorageBinding, NewUsage: gputypes.TextureUsageCopySrc}}})
	enc.CopyTextureToBuffer(f.tex, staging, []wgpu.BufferTextureCopy{{
		TextureBase:  wgpu.ImageCopyTexture{Texture: f.tex, Aspect: gputypes.TextureAspectAll},
		BufferLayout: wgpu.ImageDataLayout{BytesPerRow: row, RowsPerImage: size},
		Size:         wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
	}})
	enc.CopyBufferToBuffer(f.records, 0, staging, row*size, n*n*nt3d.GPUBoxRecordBytes)
	cmd := must(enc.Finish())
	if _, err := dev.Queue().Submit(cmd); err != nil {
		t.Fatal(err)
	}
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cmd)
	if err := staging.Map(context.Background(), wgpu.MapModeRead, 0, staging.Size()); err != nil {
		t.Fatal(err)
	}
	mapped := must(staging.MappedRange(0, staging.Size()))
	raw := slices.Clone(mapped.Bytes())
	_ = staging.Unmap()

	pattern, records := raw[:row*size], raw[row*size:]
	distinct := map[[4]byte]bool{}
	for i := 0; i < len(pattern); i += 4 {
		if pattern[i+3] != 255 {
			t.Fatalf("pattern texel %d alpha %d: not written", i/4, pattern[i+3])
		}
		distinct[[4]byte(pattern[i:i+4])] = true
	}
	if len(distinct) < 8 {
		t.Fatalf("pattern has %d distinct texels; want a pattern", len(distinct))
	}
	for i := range n * n {
		r := records[i*nt3d.GPUBoxRecordBytes:]
		aw := math.Float32frombits(binary.LittleEndian.Uint32(r[12:]))
		height := math.Float32frombits(binary.LittleEndian.Uint32(r[24:]))
		if datum := binary.LittleEndian.Uint32(r[28:]); aw != 1 || datum != uint32(i) || height <= 0 {
			t.Fatalf("record %d: a.w %v, datum %d, height %v", i, aw, datum, height)
		}
	}
	if c := records[7*nt3d.GPUBoxRecordBytes+32:]; math.Float32frombits(binary.LittleEndian.Uint32(c)) != 1 {
		t.Fatal("the selected box (datum 7) is not highlighted")
	}
}
