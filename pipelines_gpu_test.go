// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// scenePipelineCount is how many of the scene shader's own pipelines a
// session's device holds: those drawing each primitive kind, holdouts,
// transparent meshes, blended points, drop shadows, and untextured shadows.
func scenePipelineCount(s *GPUSession) int {
	sh := s.g.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	n := 0
	count := func(ps ...*wgpu.RenderPipeline) {
		for _, p := range ps {
			if p != nil {
				n++
			}
		}
	}
	for i := range sh.msaaSets {
		set := &sh.msaaSets[i]
		count(set.pipelines[:]...)
		count(set.blendPipelines[:]...)
		count(set.pointBlends[0][:]...)
		count(set.pointBlends[1][:]...)
		count(set.meshDoublePipeline, set.holdoutPipeline, set.holdoutDoublePipeline, set.dropPipeline)
		count(set.texturePipeline, set.textureDoublePipeline, set.cutoutPipeline, set.cutoutDoublePipeline)
		count(set.textureBlends[:]...)
		count(set.arrayTexturePipeline, set.arrayTextureDoublePipeline, set.arrayCutoutPipeline, set.arrayCutoutDoublePipeline)
		count(set.arrayTextureBlends[:]...)
		count(set.spritePipelines[:]...)
		count(set.gpuPointIndexedPipeline)
		count(set.gpuPointAddIndexed[:]...)
	}
	count(sh.shadowPipelines[:]...)
	return n
}

func pipelineTestFrames(t *testing.T) (ball, splats Frame) {
	t.Helper()
	scene := NewScene()
	g, err := BuildSphere(Sphere{Radius: .6, Color: color.RGBA{40, 200, 90, 255}})
	check(t, err)
	_, err = scene.SetGeometry("ball", g)
	check(t, err)
	ball, err = scene.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	splats = flatFrame(64, 64, gaussianGeometry())
	splats.Revision = nextRevision.Add(1)
	return ball, splats
}

func renderToHost(t *testing.T, dev *wgpu.Device, s *GPUSession, f Frame) []uint8 {
	t.Helper()
	const format = gputypes.TextureFormatRGBA8Unorm
	tex, view := createHostTarget(t, dev, f.Width, f.Height, format)
	check(t, s.Render(f, GPUTarget{Color: view, Format: format, Width: f.Width, Height: f.Height}))
	return readHostTarget(t, dev, tex, f.Width, f.Height, format, true).Pix
}

// A session compiles a pipeline when a frame first draws with it, not when
// the session is made: a browser compiles each pipeline it is asked for
// before it shows another frame, so a scene pays only for what it holds.
func TestGPUSessionCreatesOnlyThePipelinesAFrameDraws(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	s, err := NewGPUSession(dev)
	check(t, err)
	defer s.Close()
	if n := scenePipelineCount(s); n != 0 {
		t.Fatalf("a new session holds %d scene pipelines, want none", n)
	}

	ball, splats := pipelineTestFrames(t)
	renderToHost(t, dev, s, ball)
	set := &s.g.shared.msaaSets[0]
	if set.pipelines[slotMesh] == nil {
		t.Fatal("drawing a mesh left no mesh pipeline")
	}
	for i, p := range set.pipelines {
		if i != slotMesh && p != nil {
			t.Errorf("drawing a mesh made the pipeline of slot %d", i)
		}
	}
	if set.pointBlends != [2][4]*wgpu.RenderPipeline{} || set.blendPipelines != [2]*wgpu.RenderPipeline{} || set.dropPipeline != nil || set.holdoutPipeline != nil {
		t.Error("drawing an opaque mesh made pipelines for blended points, transparent meshes, drops or holdouts")
	}
	afterBall := scenePipelineCount(s)

	renderToHost(t, dev, s, splats)
	if scenePipelineCount(s) <= afterBall {
		t.Fatal("drawing Gaussians made no pipeline")
	}
	if set.pointBlends[0][GaussianPoint] == nil && set.pointBlends[0][resolvedSplats] == nil {
		t.Fatal("drawing Gaussians left no Gaussian pipeline")
	}
}

// Warm makes what a frame needs at a time the host chooses: the frame then
// draws without making a pipeline, and draws the picture it would have.
func TestGPUSessionWarmLeavesTheFrameNothingToCreate(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	ball, splats := pipelineTestFrames(t)

	cold, err := NewGPUSession(dev)
	check(t, err)
	defer cold.Close()
	wantBall, wantSplats := renderToHost(t, dev, cold, ball), renderToHost(t, dev, cold, splats)

	s, err := NewGPUSession(dev)
	check(t, err)
	defer s.Close()
	check(t, s.Warm(ball, gputypes.TextureFormatRGBA8Unorm))
	check(t, s.Warm(splats, 0)) // A zero format is RGBA8Unorm.
	warmed := scenePipelineCount(s)
	if warmed != scenePipelineCount(cold) {
		t.Fatalf("Warm made %d scene pipelines, drawing the same frames made %d", warmed, scenePipelineCount(cold))
	}
	gotBall, gotSplats := renderToHost(t, dev, s, ball), renderToHost(t, dev, s, splats)
	if n := scenePipelineCount(s); n != warmed {
		t.Fatalf("frames made %d pipelines after Warm", n-warmed)
	}
	if string(gotBall) != string(wantBall) || string(gotSplats) != string(wantSplats) {
		t.Fatal("a warmed session drew a different picture")
	}
}

// Warm refuses what Render refuses: a frame that is not valid, and a closed
// session.
func TestGPUSessionWarmRefusesBadFramesAndClosedSessions(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	s, err := NewGPUSession(dev)
	check(t, err)
	ball, _ := pipelineTestFrames(t)
	bad := ball
	bad.Width = 0
	if err := s.Warm(bad, 0); err == nil {
		t.Fatal("Warm accepted a frame with no width")
	}
	if scenePipelineCount(s) != 0 {
		t.Fatal("a refused Warm made pipelines")
	}
	check(t, s.Close())
	if err := s.Warm(ball, 0); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("Warm on a closed session: %v, want ErrGPUUnavailable", err)
	}
}

// Views of one device share the pipelines either of them makes: the second
// to draw a kind compiles nothing.
func TestGPUViewsShareThePipelinesEitherMakes(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	s, err := NewGPUSession(dev)
	check(t, err)
	defer s.Close()
	v, err := s.NewView()
	check(t, err)
	defer v.Close()

	ball, splats := pipelineTestFrames(t)
	renderToHost(t, dev, s, ball)
	made := scenePipelineCount(s)
	renderToHost(t, dev, v, ball)
	if n := scenePipelineCount(s); n != made {
		t.Fatalf("the view made %d pipelines the session already had", n-made)
	}
	if v.g.set().pipelines[slotMesh] == nil || v.g.set().pipelines[slotMesh] != s.g.set().pipelines[slotMesh] {
		t.Fatal("the view does not draw meshes with the session's pipeline")
	}
	// And the other way: what the view makes first, the session uses.
	renderToHost(t, dev, v, splats)
	made = scenePipelineCount(s)
	renderToHost(t, dev, s, splats)
	if n := scenePipelineCount(s); n != made {
		t.Fatalf("the session made %d pipelines the view already had", n-made)
	}
}

// Drawing a textured mesh compiles only the one textured pipeline it uses, and
// drawing a mesh with a MaterialShader compiles only its hook pipeline and none
// of the scene shader's own pipelines.
func TestGPUSessionCreatesOnlyTheTexturedPipelinesAFrameDraws(t *testing.T) {
	_, _, dev := newTestHostDevice(t)

	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 32), G: uint8(y * 32), B: 180, A: 255})
		}
	}
	tex, err := NewTexture(img)
	check(t, err)
	hook, err := NewMaterialShader(`
fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> {
	return in.color;
}
`, func(in MaterialColorInput) [4]float32 { return in.Color })
	check(t, err)

	// 1. A hooked mesh compiles its hook pipeline and zero scene-shader pipelines.
	sHook, err := NewGPUSession(dev)
	check(t, err)
	defer sHook.Close()
	scHook := NewScene()
	gHook, err := BuildSphere(Sphere{
		Radius:   0.6,
		Material: &Material{Shading: ShadeUnlit, Texture: tex, Shader: hook},
	})
	check(t, err)
	_, err = scHook.SetGeometry("hooked", gHook)
	check(t, err)
	fHook, err := scHook.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	renderToHost(t, dev, sHook, fHook)
	if n := scenePipelineCount(sHook); n != 0 {
		t.Fatalf("drawing a hooked textured mesh made %d scene pipelines, want 0", n)
	}

	// 2. An opaque unhooked textured mesh compiles only texturePipeline.
	sTex, err := NewGPUSession(dev)
	check(t, err)
	defer sTex.Close()
	scTex := NewScene()
	gTex, err := BuildSphere(Sphere{
		Radius:   0.6,
		Material: &Material{Shading: ShadeUnlit, Texture: tex},
	})
	check(t, err)
	_, err = scTex.SetGeometry("textured", gTex)
	check(t, err)
	fTex, err := scTex.Frame(DefaultCamera(), 64, 64)
	check(t, err)
	renderToHost(t, dev, sTex, fTex)
	if n := scenePipelineCount(sTex); n != 1 {
		t.Fatalf("drawing an opaque textured mesh made %d scene pipelines, want 1", n)
	}
	set := &sTex.g.shared.msaaSets[0]
	if set.texturePipeline == nil {
		t.Fatal("drawing an opaque textured mesh left no texturePipeline")
	}
	if set.cutoutPipeline != nil || set.textureBlends != [2]*wgpu.RenderPipeline{} || set.spritePipelines != [3]*wgpu.RenderPipeline{} {
		t.Fatal("drawing an opaque textured mesh compiled cutout, blend, or sprite pipelines")
	}
	if sTex.g.shared.shadowPipelines != [18]*wgpu.RenderPipeline{} {
		t.Fatal("drawing an unshadowed textured mesh compiled shadow pipelines")
	}
	if sTex.g.shared.arrayShader != nil {
		t.Fatal("drawing a single-layer textured mesh compiled the layered texture shader")
	}
}
