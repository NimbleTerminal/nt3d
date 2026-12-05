// Copyright (c) 2026 Neomantra Corp.

package main

import (
	_ "embed"
	"fmt"
	"image/color"
	"math"
	"math/rand/v2"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
	_ "nimbleterminal.dev/nt3d/mesh/sog" // SOG clouds.
	_ "nimbleterminal.dev/nt3d/mesh/spz" // SPZ clouds.
	nt3dsh "nimbleterminal.dev/nt3d/sh"
)

// ring is the bundled cloud, drawn when nothing else is asked for.
//
//go:embed ring.sog
var ring []byte

// synthetic builds a cloud of n splats, the same one each time: a knotted
// tube of small, turned, half-transparent Gaussians, colored along its
// length. The tube keeps its size and the splats shrink as n grows, so
// every size is a cloud of about the same density, and a device can be
// measured at any size without a capture file.
func synthetic(n int) nt3d.Geometry {
	g := nt3d.Geometry{PointStyle: nt3d.PointStyle{Shape: nt3d.GaussianPoint, Units: nt3d.WorldUnits, Blend: nt3d.AlphaBlend}}
	g.Points = make([]nt3d.Point, n)
	rng := rand.New(rand.NewPCG(3, 1415926535))
	// The tube holds about 25 cubic units: a splat's largest sigma is half
	// the mean distance between neighbours.
	sigma := 0.5 * math.Cbrt(25/float64(max(n, 1)))
	scale := [3]float64{sigma, sigma * 0.6, sigma * 0.3}
	for i := range g.Points {
		t := 2 * math.Pi * rng.Float64()
		// A (2,3) torus knot, with the splats scattered about it.
		r := 2 + math.Cos(3*t)
		pos := nt3dmath.Vec3{
			X: float32(r*math.Cos(2*t) + 0.28*rng.NormFloat64()),
			Y: float32(r*math.Sin(2*t) + 0.28*rng.NormFloat64()),
			Z: float32(math.Sin(3*t) + 0.28*rng.NormFloat64()),
		}
		// A turn chosen evenly among all turns: a unit quaternion.
		w, x, y, z := rng.NormFloat64(), rng.NormFloat64(), rng.NormFloat64(), rng.NormFloat64()
		norm := math.Sqrt(w*w + x*x + y*y + z*z)
		if norm == 0 {
			w, norm = 1, 1
		}
		w, x, y, z = w/norm, x/norm, y/norm, z/norm
		axes := [3][3]float64{
			{1 - 2*(y*y+z*z), 2 * (x*y + w*z), 2 * (x*z - w*y)},
			{2 * (x*y - w*z), 1 - 2*(x*x+z*z), 2 * (y*z + w*x)},
			{2 * (x*z + w*y), 2 * (y*z - w*x), 1 - 2*(x*x+y*y)},
		}
		p := nt3d.Point{Position: pos, Radius: 1, Datum: i}
		for k, a := range axes {
			p.GaussianAxes[k] = nt3dmath.Vec3{X: float32(a[0] * scale[k]), Y: float32(a[1] * scale[k]), Z: float32(a[2] * scale[k])}
		}
		p.Color = hue(t/(2*math.Pi), 0.55+0.45*rng.Float64())
		p.Color.A = uint8(120 + rng.IntN(120))
		g.Points[i] = p
	}
	g.Bounds = nt3d.GeometryBounds(g)
	return g
}

// hue is a fully saturated color a fraction h of the way around the color
// wheel, at brightness v.
func hue(h, v float64) color.RGBA {
	channel := func(offset float64) uint8 {
		k := math.Mod(offset+h*6, 6)
		return uint8(255 * v * (1 - max(0, min(k, 4-k, 1))))
	}
	return color.RGBA{R: channel(5), G: channel(3), B: channel(1), A: 255}
}

// world is what the app draws: a scene holding one cloud, and the flight
// around it.
type world struct {
	scene       *nt3d.Scene
	flight      *flight
	node        nt3d.NodeID
	batchNodes  []nt3d.NodeID
	cityPreload nt3d.NodeID
	cityMode    bool
	held        bool    // The scene holds a cloud or mesh grid at node.
	loaded      int     // Splats in the cloud.
	batches     int     // Mesh batches when in -batches mode.
	triangles   int     // Mesh triangles when in -batches mode.
	name        string  // What the cloud or scene is, for the readout.
	madeMs      float64 // What building or decoding it, and clustering it, took.
}

// newWorld is an empty scene that draws every splat it is given.
func newWorld() *world {
	w := &world{scene: nt3d.NewScene()}
	look := nt3d.DefaultLook()
	look.Background = color.RGBA{16, 18, 24, 255} // The page's own color.
	w.scene.SetLook(look)
	w.setBudget(0)
	return w
}

// syntheticSH builds synthetic(n) and, when shDegree is in 1..3, attaches
// deterministic spherical harmonics of that degree (4, 9, or 16 RGB
// coefficients per splat).
func syntheticSH(n, shDegree int) nt3d.Geometry {
	g := synthetic(n)
	if shDegree < 1 {
		return g
	}
	shDegree = min(shDegree, nt3dsh.MaxDegree)
	stride := nt3dsh.Count(shDegree)
	g.GaussianSH = make([]nt3dsh.RGB, len(g.Points)*stride)
	rng := rand.New(rand.NewPCG(271828, 314159))
	for i, p := range g.Points {
		base := i * stride
		g.GaussianSH[base] = nt3dsh.RGB{
			float32(nt3d.SHDCFromColor(float64(p.Color.R) / 255)),
			float32(nt3d.SHDCFromColor(float64(p.Color.G) / 255)),
			float32(nt3d.SHDCFromColor(float64(p.Color.B) / 255)),
		}
		for c := 1; c < stride; c++ {
			amp := float32(0.08 / float64(1+c/4))
			g.GaussianSH[base+c] = nt3dsh.RGB{
				float32(rng.Float64()*2-1) * amp,
				float32(rng.Float64()*2-1) * amp,
				float32(rng.Float64()*2-1) * amp,
			}
		}
	}
	return g
}

// setSynthetic replaces the cloud with a synthetic one of n splats.
func (w *world) setSynthetic(n int) error {
	return w.setSyntheticSH(n, 0, false)
}

// setSyntheticSH replaces the cloud with a synthetic one of n splats and
// optional spherical harmonics of shDegree (1..3), optionally quantized into a
// shared SH palette.
func (w *world) setSyntheticSH(n, shDegree int, palette bool) error {
	if n < 1 {
		return fmt.Errorf("a cloud of %d splats", n)
	}
	began := time.Now()
	var o *nt3dmesh.Options
	if shDegree > 0 && palette {
		o = &nt3dmesh.Options{SHPalette: nt3dmesh.SHPaletteBuild}
	}
	label := "synthetic"
	if shDegree > 0 {
		if palette {
			label = fmt.Sprintf("synthetic-sh%d-palette", min(shDegree, nt3dsh.MaxDegree))
		} else {
			label = fmt.Sprintf("synthetic-sh%d", min(shDegree, nt3dsh.MaxDegree))
		}
	}
	m, err := nt3dmesh.GaussianModel(nt3dmesh.Format(label), syntheticSH(n, shDegree), o)
	if err != nil {
		return err
	}
	return w.set(m, label, began)
}

// setFile replaces the cloud with the one a file holds: a Gaussian PLY, a
// compressed PLY, an SPZ or a SOG, told apart by name and then by content.
// up is "y" for a file whose up axis is Y; SPZ says its own.
func (w *world) setFile(name string, data []byte, up string) error {
	began := time.Now()
	format, ok := nt3dmesh.FormatOf(name, data)
	if !ok {
		return fmt.Errorf("%s: not a format this app reads (PLY, SPZ, SOG)", name)
	}
	o := &nt3dmesh.Options{}
	if up == "y" {
		o.Up = nt3dmesh.YUp
	}
	m, err := nt3dmesh.Decode(data, format, o)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return w.set(m, name, began)
}

func (w *world) set(m *nt3dmesh.Model, name string, began time.Time) error {
	splats := 0
	for _, o := range m.Objects {
		if o.Geometry.PointStyle.Shape == nt3d.GaussianPoint {
			splats += len(o.Geometry.Points)
		}
	}
	if splats == 0 {
		return fmt.Errorf("%s holds no Gaussian splats", name)
	}
	flight, err := newFlight(m.Bounds())
	if err != nil {
		return err
	}
	if w.held {
		if err := w.scene.Remove(w.node); err != nil {
			return err
		}
		w.held = false
	}
	node, err := m.AddTo(w.scene, nt3d.Root, "cloud")
	if err != nil {
		return err
	}
	w.batchNodes, w.batches, w.triangles = nil, 0, 0
	w.cityMode, w.cityPreload = false, 0
	w.node, w.held, w.flight, w.loaded, w.name = node, true, flight, splats, name
	w.madeMs = float64(time.Since(began).Microseconds()) / 1000
	return nil
}

// setBudget limits the splats a frame draws; zero or less draws them all.
func (w *world) setBudget(n int) {
	if n <= 0 {
		n = -1
	}
	w.scene.SetSplatBudget(n)
}
