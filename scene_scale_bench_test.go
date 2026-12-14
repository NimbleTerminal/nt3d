// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"testing"

	"nimbleterminal.dev/nt3d/clod"
	"nimbleterminal.dev/nt3d/math"
)

// These benchmarks hold the scene-scale figures the changelog quotes, so a
// change that slows them shows in task bench instead of going unnoticed until
// the next measurement by hand. Each scene is a scaled-down copy of the one
// measured, small enough for a WebAssembly runtime's memory.

const (
	benchTiles         = 64    // splat tiles and meshes, as in the pick measurement
	benchSplatsPerTile = 4_096 // 262,144 splats in all
	benchMeshSegments  = 64    // a 64×64 sphere: 8,064 triangles a mesh, 516,096 in all
)

var (
	benchHitSink   *Hit
	benchImageSink image.Image
	benchGeomSink  Geometry
	benchFrameSink Frame
)

func benchFatal(b *testing.B, err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

// benchSplatTile is a square tile of Gaussian splats on the ground, its
// colors and sizes varied by a fixed seed.
func benchSplatTile(rng *rand.Rand, n int) Geometry {
	g := Geometry{PointStyle: PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend}}
	g.Points = make([]Point, n)
	for i := range g.Points {
		r := .01 + .02*rng.Float32()
		g.Points[i] = Point{
			Position:     nt3dmath.Vec3{X: rng.Float32(), Y: rng.Float32(), Z: .05 * rng.Float32()},
			Radius:       1,
			Color:        color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 200},
			GaussianAxes: [3]nt3dmath.Vec3{{X: r}, {Y: r}, {Z: r / 4}},
			Datum:        i,
		}
	}
	g.Bounds = GeometryBounds(g)
	return g
}

// benchTiledScene lays benchTiles splat tiles out on an 8×8 grid with a
// sphere mesh standing on each, as a streamed capture with buildings in it
// would be, and frames it from above at an angle.
func benchTiledScene(b *testing.B) (*Scene, Camera) {
	b.Helper()
	s := NewScene()
	rng := rand.New(rand.NewSource(11))
	sphere, err := BuildSphere(Sphere{Radius: .3, Segments: benchMeshSegments, Rings: benchMeshSegments, Color: color.RGBA{180, 180, 190, 255}})
	benchFatal(b, err)
	for i := range benchTiles {
		x, y := float32(i%8)-4, float32(i/8)-4
		tile, err := s.SetGeometry(fmt.Sprintf("tile %d", i), benchSplatTile(rng, benchSplatsPerTile))
		benchFatal(b, err)
		benchFatal(b, s.SetTransform(tile, nt3dmath.Translation(nt3dmath.Vec3{X: x, Y: y})))
		mesh, err := s.SetGeometry(fmt.Sprintf("mesh %d", i), sphere)
		benchFatal(b, err)
		benchFatal(b, s.SetTransform(mesh, nt3dmath.Translation(nt3dmath.Vec3{X: x + .5, Y: y + .5, Z: .3})))
	}
	c := DefaultCamera()
	c.Projection = Perspective
	c.Elevation, c.Distance = 40, 11
	return s, c
}

// BenchmarkPickTiledSplatsAndMeshes picks 16 pixels spread over a frame of 64
// splat tiles and 64 meshes, the case Scene.Pick's point-reach test speeds
// up: an op is all 16 picks.
func BenchmarkPickTiledSplatsAndMeshes(b *testing.B) {
	s, c := benchTiledScene(b)
	const w, h = 640, 400
	f, err := s.Frame(c, w, h)
	benchFatal(b, err)
	b.ReportAllocs()
	var hit *Hit
	for b.Loop() {
		for i := range 16 {
			x := float32(w) * (float32(i%4) + .5) / 4
			y := float32(h) * (float32(i/4) + .5) / 4
			if got := s.Pick(c, f, x, y, 2); got != nil {
				hit = got
			}
		}
	}
	benchHitSink = hit
	b.ReportMetric(16, "picks/op")
}

// BenchmarkSoftwareSplatTiles draws the same 64 overlapping splat tiles and
// 64 meshes with the software renderer, which blends every cloud's splats
// in one depth order: frame building, the splat sort and the rasterizer.
func BenchmarkSoftwareSplatTiles(b *testing.B) {
	s, c := benchTiledScene(b)
	r := NewSoftwareRenderer()
	defer r.Close()
	const w, h = 480, 320
	b.ReportAllocs()
	var img image.Image
	for b.Loop() {
		f, err := s.Frame(c, w, h)
		benchFatal(b, err)
		img, err = r.Render(f)
		benchFatal(b, err)
	}
	benchImageSink = img
	b.ReportMetric(benchTiles*benchSplatsPerTile, "splats/op")
}

// BenchmarkGaussianCloudPatch inserts a patch of 1,024 splats into a
// clustered cloud of 262,144, takes its Geometry, removes the patch and takes
// it again: what placing and lifting a decal on a captured tile costs.
func BenchmarkGaussianCloudPatch(b *testing.B) {
	rng := rand.New(rand.NewSource(13))
	base := benchSplatTile(rng, benchTiles*benchSplatsPerTile)
	positions := make([]nt3dmath.Vec3, len(base.Points))
	for i, p := range base.Points {
		positions[i] = p.Position
	}
	set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 64})
	benchFatal(b, err)
	base.Clusters = set
	cloud, err := NewGaussianCloud(base)
	benchFatal(b, err)
	patch := benchSplatTile(rng, 1_024).Points
	b.ReportAllocs()
	var g Geometry
	for b.Loop() {
		id, err := cloud.Insert(patch)
		benchFatal(b, err)
		g = cloud.Geometry()
		if !cloud.Remove(id) {
			b.Fatal("the patch was not there to remove")
		}
		g = cloud.Geometry()
	}
	benchGeomSink = g
}

// BenchmarkAnimateUVAndBaseColor scrolls the texture of 1,000 textured
// panels and fades their color, then takes a pruned frame, as an app
// animating signs does each frame: SetNodeUV and SetNodeBaseColor on every
// panel, and FrameInto.
func BenchmarkAnimateUVAndBaseColor(b *testing.B) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 16), B: 128, A: 255})
		}
	}
	tex, err := NewTextureWithOptions(img, TextureOptions{NoMipmaps: true, KeepCPU: true})
	benchFatal(b, err)
	s := NewScene()
	const panels = 1_000
	ids := make([]NodeID, panels)
	for i := range ids {
		panel := Geometry{
			Vertices: []Vertex{{Position: nt3dmath.Vec3{X: -.4, Y: -.4}}, {Position: nt3dmath.Vec3{X: .4, Y: -.4}}, {Position: nt3dmath.Vec3{X: .4, Y: .4}}, {Position: nt3dmath.Vec3{X: -.4, Y: .4}}},
			Indices:  []uint32{0, 1, 2, 0, 2, 3},
			UV:       []UV{{0, 1}, {1, 1}, {1, 0}, {0, 0}},
			Material: &Material{Shading: ShadeUnlit, Texture: tex, Repeat: true},
		}
		ids[i], err = s.SetGeometry(fmt.Sprintf("panel %d", i), panel)
		benchFatal(b, err)
		benchFatal(b, s.SetTransform(ids[i], nt3dmath.Translation(nt3dmath.Vec3{X: float32(i%40) - 20, Y: float32(i/40) - 12})))
	}
	c := DefaultCamera()
	c.Distance = 40
	var dst []Draw
	opts := FrameOptions{SkipHidden: true, SkipCulled: true}
	b.ReportAllocs()
	var f Frame
	for i := 0; b.Loop(); i++ {
		u := float32(i%64) / 64
		for _, id := range ids {
			benchFatal(b, s.SetNodeUV(id, UVStyle{OffsetU: u}))
			benchFatal(b, s.SetNodeBaseColor(id, color.RGBA{255, 255, 255, uint8(128 + i%128)}))
		}
		f, err = s.FrameInto(dst[:0], c, 640, 400, opts)
		benchFatal(b, err)
		dst = f.Draws
	}
	benchFrameSink = f
	b.ReportMetric(panels, "nodes/op")
}
