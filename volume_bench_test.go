// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// benchVolumeGrids are the grids the volume benchmarks draw: a scan's
// proportions, 128×128 samples in 48 slices two and a half times as far
// apart, and a larger grid with four times the samples a side of it.
var benchVolumeGrids = []struct {
	name    string
	format  VolumeFormat
	size    [3]int
	spacing nt3dmath.Vec3
}{
	{"128x128x48", VolumeInt16, [3]int{128, 128, 48}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}},
	{"256x256x128", VolumeUint16, [3]int{256, 256, 128}, nt3dmath.Vec3{X: 1, Y: 1, Z: 2}},
}

// benchVolumeTransfer is a transfer function with some of everything: clear
// low values, a faint haze, and an opaque top that ends rays early.
var benchVolumeTransfer = []VolumeStop{
	{0, color.RGBA{0, 0, 0, 0}},
	{.15, color.RGBA{60, 130, 255, 24}},
	{.5, color.RGBA{250, 170, 60, 90}},
	{1, color.RGBA{255, 255, 255, 255}},
}

// benchVolumeScene is a scene of one phantom volume and the camera that
// frames it.
func benchVolumeScene(tb testing.TB, grid int, style VolumeStyle) (*Scene, NodeID, *Volume, Camera) {
	tb.Helper()
	g := benchVolumeGrids[grid]
	v := testPhantom(tb, g.format, g.size, g.spacing)
	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{A: 255}})
	id, err := s.SetGeometry("volume", Geometry{Volume: v, VolumeStyle: style})
	if err != nil {
		tb.Fatal(err)
	}
	return s, id, v, Camera{Projection: Perspective, Elevation: 20, Azimuth: 30}.Fit(v.Bounds(), 1)
}

// benchSoftwareVolume draws a volume in software at 320×320, the size the
// first application to use volumes draws at: the frame, and every ray. The
// camera turns between frames, as in use, which a volume pays nothing for.
func benchSoftwareVolume(b *testing.B, grid int, style VolumeStyle) {
	s, _, v, c := benchVolumeScene(b, grid, style)
	r := NewSoftwareRenderer()
	defer r.Close()
	const w, h = 320, 320
	b.ReportAllocs()
	var img image.Image
	for b.Loop() {
		c = c.Orbit(3, 0)
		f, err := s.Frame(c, w, h)
		benchFatal(b, err)
		img, err = r.Render(f)
		benchFatal(b, err)
	}
	benchImageSink = img
	size := v.Size()
	b.ReportMetric(float64(size[0]*size[1]*size[2]), "samples")
	b.ReportMetric(float64(v.Bytes())/(1<<20), "MB")
}

// BenchmarkSoftwareVolumeMIP is a maximum intensity projection, which
// samples every ray's whole stretch inside the field.
func BenchmarkSoftwareVolumeMIP(b *testing.B) {
	for grid, g := range benchVolumeGrids {
		b.Run(g.name, func(b *testing.B) { benchSoftwareVolume(b, grid, VolumeStyle{}) })
	}
}

// BenchmarkSoftwareVolumeComposite composites through a transfer function,
// which maps every sample and stops a ray once it is opaque.
func BenchmarkSoftwareVolumeComposite(b *testing.B) {
	for grid, g := range benchVolumeGrids {
		b.Run(g.name, func(b *testing.B) {
			benchSoftwareVolume(b, grid, VolumeStyle{Mode: VolumeComposite, Transfer: benchVolumeTransfer, OpacityLength: 4})
		})
	}
}

// BenchmarkVolumeStyleEdit changes a volume's style on its scene and takes
// the next frame, without drawing it: what a transfer function or range
// edit costs the scene, which copies a few stops and never the samples.
func BenchmarkVolumeStyleEdit(b *testing.B) {
	s, id, v, c := benchVolumeScene(b, 0, VolumeStyle{})
	lo, hi := v.Range()
	style := VolumeStyle{Mode: VolumeComposite, Transfer: benchVolumeTransfer}
	b.ReportAllocs()
	var f Frame
	i := 0
	for b.Loop() {
		i++
		style.Range = [2]float32{lo, lo + (hi-lo)*float32(1+i%8)/8}
		benchFatal(b, s.SetNodeGeometry(id, Geometry{Volume: v, VolumeStyle: style}))
		var err error
		f, err = s.Frame(c, 320, 320)
		benchFatal(b, err)
	}
	benchFrameSink = f
}

// BenchmarkNewVolume makes a volume of samples already in memory: the
// checks, and the one pass that finds the samples' range. Nothing is copied.
func BenchmarkNewVolume(b *testing.B) {
	for _, g := range benchVolumeGrids {
		b.Run(g.name, func(b *testing.B) {
			grid := VolumeGrid{Size: g.size, Spacing: g.spacing, Int16: make([]int16, g.size[0]*g.size[1]*g.size[2])}
			for i := range grid.Int16 {
				grid.Int16[i] = int16(i)
			}
			b.ReportAllocs()
			var v *Volume
			for b.Loop() {
				var err error
				v, err = NewVolume(grid)
				benchFatal(b, err)
			}
			benchVolumeSink = v
		})
	}
}

var benchVolumeSink *Volume

// BenchmarkSoftwareVolumeLit is BenchmarkSoftwareVolumeComposite with
// gradient lighting: each sample that is not transparent reads six more
// around it for its gradient.
func BenchmarkSoftwareVolumeLit(b *testing.B) {
	for i, g := range benchVolumeGrids {
		b.Run(g.name, func(b *testing.B) {
			benchSoftwareVolume(b, i, VolumeStyle{Mode: VolumeComposite, Transfer: benchVolumeTransfer,
				Lighting: VolumeLighting{Ambient: .3, Diffuse: .7, Specular: .2}})
		})
	}
}
