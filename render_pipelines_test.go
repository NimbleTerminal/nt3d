// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// A pipeline spec that says only what it draws draws into the scene's
// passes as most pipelines do: triangles from either side, the nearest
// winning, at one sample, replacing every channel of the color.
func TestPipelineSpecLeavesOutWhatIsUsual(t *testing.T) {
	layout, shader := new(wgpu.PipelineLayout), new(wgpu.ShaderModule)
	d := pipelineSpec{label: "plain", layout: layout, shader: shader, vertex: "vs", fragment: "fs"}.descriptor()
	if d.Label != "plain" || d.Layout != layout || d.Vertex.Module != shader || d.Vertex.EntryPoint != "vs" {
		t.Errorf("the spec's own words are lost: %+v", d)
	}
	if want := (gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone}); d.Primitive != want {
		t.Errorf("primitive %+v, want %+v", d.Primitive, want)
	}
	if want := (wgpu.DepthStencilState{Format: gputypes.TextureFormatDepth32Float, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLessEqual}); d.DepthStencil == nil || *d.DepthStencil != want {
		t.Errorf("depth %+v, want %+v", d.DepthStencil, want)
	}
	if d.Multisample != gputypes.DefaultMultisampleState() {
		t.Errorf("multisample %+v, want one sample", d.Multisample)
	}
	if f := d.Fragment; f == nil || f.Module != shader || f.EntryPoint != "fs" || len(f.Targets) != 1 || f.Targets[0] != (gputypes.ColorTargetState{Format: sceneFormat, WriteMask: gputypes.ColorWriteMaskAll}) {
		t.Errorf("fragment %+v, want the scene's color target, written whole", f)
	}
}

// What a spec does say reaches the pipeline: the pass's depth and how it is
// used, the target's format and blending, or targets of its own.
func TestPipelineSpecSaysWhatIsNot(t *testing.T) {
	for _, c := range []struct {
		use     depthUse
		none    bool
		write   bool
		compare gputypes.CompareFunction
	}{
		{use: depthNearest, write: true, compare: gputypes.CompareFunctionLessEqual},
		{use: depthTested, compare: gputypes.CompareFunctionLessEqual},
		{use: depthIgnored, compare: gputypes.CompareFunctionAlways},
		{use: depthReplaced, write: true, compare: gputypes.CompareFunctionAlways},
		{use: depthAbsent, none: true},
	} {
		d := pipelineSpec{depth: c.use}.descriptor().DepthStencil
		if (d == nil) != c.none || d != nil && (d.DepthWriteEnabled != c.write || d.DepthCompare != c.compare) {
			t.Errorf("depth use %d gives %+v", c.use, d)
		}
	}
	ms := multisampleState(4)
	blend := gputypes.BlendStateAlpha()
	d := pipelineSpec{fragment: "fs", cull: gputypes.CullModeFront, ms: ms, format: gputypes.TextureFormatRGBA8Unorm, blend: &blend}.descriptor()
	if d.Primitive.CullMode != gputypes.CullModeFront || d.Multisample != ms {
		t.Errorf("culling %v and samples %+v are not the spec's", d.Primitive.CullMode, d.Multisample)
	}
	if got := d.Fragment.Targets[0]; got.Format != gputypes.TextureFormatRGBA8Unorm || got.Blend == nil || *got.Blend != blend || got.WriteMask != gputypes.ColorWriteMaskAll {
		t.Errorf("target %+v is not the spec's", got)
	}
	// Depth alone: with no fragment stage, or with one that only discards.
	if d := (pipelineSpec{vertex: "vs"}).descriptor(); d.Fragment != nil {
		t.Errorf("a spec with no fragment entry has a fragment stage: %+v", d.Fragment)
	}
	if d := (pipelineSpec{fragment: "fs", targets: noColor}).descriptor(); d.Fragment == nil || len(d.Fragment.Targets) != 0 {
		t.Errorf("a spec with no color has targets: %+v", d.Fragment)
	}
	if d := (pipelineSpec{fragment: "fs", targets: oitFragmentTargets()}).descriptor(); len(d.Fragment.Targets) != 2 {
		t.Errorf("a spec's own targets are lost: %+v", d.Fragment)
	}
}
