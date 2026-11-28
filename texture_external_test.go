// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// externalPattern is a known sRGB-encoded pattern, distinct in every texel.
func externalPattern(w, h, seed int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((16 + 29*x + seed) % 256),
				G: uint8((16 + 29*y + seed) % 256),
				B: uint8(((x*7+y*13+seed)%8)*32 + 10),
				A: 255,
			})
		}
	}
	return img
}

// externalScene draws an unlit quad textured with tex that fills an
// orthographic size×size frame, one texel a pixel.
func externalScene(t *testing.T, tex *Texture, size int, cutout bool) Frame {
	_, _, f := externalSceneCamera(t, tex, size, cutout)
	return f
}

func externalSceneCamera(t *testing.T, tex *Texture, size int, cutout bool) (*Scene, Camera, Frame) {
	t.Helper()
	s := NewScene()
	g := Geometry{
		Vertices: []Vertex{
			{Position: nt3dmath.Vec3{X: -1, Y: 1, Z: -1}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{255, 255, 255, 255}},
			{Position: nt3dmath.Vec3{X: 1, Y: 1, Z: -1}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{255, 255, 255, 255}},
			{Position: nt3dmath.Vec3{X: 1, Y: -1, Z: -1}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{255, 255, 255, 255}},
			{Position: nt3dmath.Vec3{X: -1, Y: -1, Z: -1}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{255, 255, 255, 255}},
		},
		Indices:  []uint32{3, 2, 1, 3, 1, 0},
		UV:       []UV{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		Material: &Material{Texture: tex, Shading: ShadeUnlit},
	}
	if cutout {
		g.Material.Alpha = AlphaCutout
	}
	g.Bounds = GeometryBounds(g)
	_, err := s.SetGeometry("quad", g)
	check(t, err)
	camera := Camera{Pose: nt3dmath.Identity(), Projection: Orthographic, Xmag: 1, Ymag: 1, Near: .1, Far: 10}
	f, err := s.Frame(camera, size, size)
	check(t, err)
	return s, camera, f
}

// NewExternalTexture refuses a nil view, a format a session cannot sample,
// and a fallback image that is missing, empty or too large, each with
// ErrExternalTexture.
func TestExternalTextureValidate(t *testing.T) {
	view := new(wgpu.TextureView)
	fallback := externalPattern(4, 4, 0)
	for name, c := range map[string]struct {
		view     *wgpu.TextureView
		format   gputypes.TextureFormat
		fallback image.Image
	}{
		"nil view":       {nil, gputypes.TextureFormatRGBA8Unorm, fallback},
		"wrong format":   {view, gputypes.TextureFormatR32Float, fallback},
		"depth format":   {view, gputypes.TextureFormatDepth32Float, fallback},
		"nil fallback":   {view, gputypes.TextureFormatRGBA8Unorm, nil},
		"typed nil":      {view, gputypes.TextureFormatRGBA8Unorm, (*image.NRGBA)(nil)},
		"zero size":      {view, gputypes.TextureFormatRGBA8Unorm, image.NewNRGBA(image.Rect(0, 0, 0, 4))},
		"oversized":      {view, gputypes.TextureFormatRGBA8Unorm, image.NewNRGBA(image.Rect(0, 0, 8193, 1))},
		"undefined zero": {view, 0, fallback},
	} {
		if _, err := NewExternalTexture(c.view, c.format, c.fallback); !errors.Is(err, ErrExternalTexture) {
			t.Errorf("%s: err = %v, want ErrExternalTexture", name, err)
		}
	}
	for _, format := range []gputypes.TextureFormat{
		gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb,
		gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatBGRA8UnormSrgb,
		gputypes.TextureFormatRGBA16Float,
	} {
		tex, err := NewExternalTexture(view, format, fallback)
		if err != nil {
			t.Fatalf("format %v: %v", format, err)
		}
		if tex.Bounds() != image.Rect(0, 0, 4, 4) || tex.At(1, 2) != color.RGBAModel.Convert(fallback.At(1, 2)) {
			t.Fatalf("format %v: fallback not snapshotted", format)
		}
		if err := tex.SetExternalView(nil, format); !errors.Is(err, ErrExternalTexture) {
			t.Errorf("SetExternalView(nil): err = %v", err)
		}
		if err := tex.SetExternalView(view, gputypes.TextureFormatR8Unorm); !errors.Is(err, ErrExternalTexture) {
			t.Errorf("SetExternalView(bad format): err = %v", err)
		}
		if err := tex.SetExternalView(new(wgpu.TextureView), gputypes.TextureFormatRGBA16Float); err != nil {
			t.Errorf("SetExternalView: %v", err)
		}
	}
	// Only external textures take a view.
	plain, err := NewTexture(fallback)
	check(t, err)
	if err := plain.SetExternalView(view, gputypes.TextureFormatRGBA8Unorm); !errors.Is(err, ErrExternalTexture) {
		t.Errorf("SetExternalView on an image texture: err = %v", err)
	}
	var nilTexture *Texture
	if err := nilTexture.SetExternalView(view, gputypes.TextureFormatRGBA8Unorm); !errors.Is(err, ErrExternalTexture) {
		t.Errorf("SetExternalView on nil: err = %v", err)
	}
}

// The software and wireframe renderers, and picking, use the fallback image:
// an external texture renders exactly as NewTexture of its fallback.
func TestSoftwareExternalTextureFallback(t *testing.T) {
	const size = 8
	pattern := externalPattern(size, size, 0)
	external, err := NewExternalTexture(new(wgpu.TextureView), gputypes.TextureFormatRGBA8Unorm, pattern)
	check(t, err)
	plain, err := NewTexture(pattern)
	check(t, err)
	got, err := NewSoftwareRenderer().Render(externalScene(t, external, size, false))
	check(t, err)
	want, err := NewSoftwareRenderer().Render(externalScene(t, plain, size, false))
	check(t, err)
	gotRGBA, wantRGBA := got.(*image.RGBA), want.(*image.RGBA)
	if string(gotRGBA.Pix) != string(wantRGBA.Pix) {
		t.Fatal("software render of an external texture differs from its fallback's")
	}
	// The quad shows the pattern texel for pixel.
	for y := range size {
		for x := range size {
			if d := maxChannelDiff(gotRGBA.RGBAAt(x, y), pattern.NRGBAAt(x, y)); d > 1 {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, gotRGBA.RGBAAt(x, y), pattern.NRGBAAt(x, y))
			}
		}
	}

	// Cutout picking reads the fallback's alpha: a transparent hole picks through.
	holed := externalPattern(size, size, 0)
	for y := 0; y < size/2; y++ {
		for x := 0; x < size/2; x++ {
			holed.SetNRGBA(x, y, color.NRGBA{})
		}
	}
	cut, err := NewExternalTexture(new(wgpu.TextureView), gputypes.TextureFormatRGBA8UnormSrgb, holed)
	check(t, err)
	s, camera, f := externalSceneCamera(t, cut, size, true)
	if hit := s.Pick(camera, f, 1.5, 1.5, 0); hit != nil {
		t.Error("pick through the fallback's transparent texels hit the quad")
	}
	if hit := s.Pick(camera, f, size-1.5, size-1.5, 0); hit == nil {
		t.Error("pick on the fallback's opaque texels missed the quad")
	}
}

func maxChannelDiff(a color.RGBA, b color.NRGBA) int {
	d := 0
	for _, p := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}} {
		d = max(d, int(p[0])-int(p[1]), int(p[1])-int(p[0]))
	}
	return d
}
