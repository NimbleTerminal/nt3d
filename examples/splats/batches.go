// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sync/atomic"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
)

const (
	defaultBatches    = 450
	batchNX           = 26
	batchNY           = 29
	trianglesPerBatch = (batchNX - 1) * (batchNY - 1) * 2 // 1,400 triangles; 450 * 1,400 = 630,000.
)

func makeTileTexture(seed int, side int) (*nt3d.Texture, error) {
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	baseA := hue(math.Mod(float64(seed)*0.061803398875, 1), 0.82)
	baseB := hue(math.Mod(float64(seed)*0.061803398875+0.14, 1), 0.46)
	cell := max(1, side/8)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			c := baseA
			if ((x/cell)+(y/cell))%2 == 1 {
				c = baseB
			}
			if x%cell == 0 || y%cell == 0 {
				c = color.RGBA{R: c.R / 2, G: c.G / 2, B: c.B / 2, A: 255}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255})
		}
	}
	return nt3d.NewTexture(img)
}

func makeBatchTile(seed int, texSide int) (nt3d.Geometry, error) {
	tex, err := makeTileTexture(seed, texSide)
	if err != nil {
		return nt3d.Geometry{}, err
	}
	phaseX := float32(seed%17) * 0.37
	phaseY := float32(seed/17) * 0.29
	amp := float32(0.18 + 0.14*math.Sin(float64(seed)*0.73))
	uv := make([]nt3d.UV, batchNX*batchNY)
	for y := 0; y < batchNY; y++ {
		for x := 0; x < batchNX; x++ {
			uv[y*batchNX+x] = nt3d.UV{
				U: float32(x) / float32(batchNX-1) * 2,
				V: float32(y) / float32(batchNY-1) * 2,
			}
		}
	}
	return nt3d.BuildHeightfield(nt3d.Heightfield{
		NX: batchNX, NY: batchNY,
		MinX: -0.46, MaxX: 0.46,
		MinY: -0.46, MaxY: 0.46,
		UV: uv,
		Sampler: func(x, y float32) float32 {
			ridge := float32(math.Sin(float64(x*5.2+phaseX)) * math.Cos(float64(y*4.8+phaseY)))
			step := float32(math.Floor(float64((x+0.5)*3))) * 0.04
			return amp*ridge + step
		},
		Material: &nt3d.Material{
			Texture: tex,
			Repeat:  true,
		},
	})
}

func makeBatchChunk(count, seed int) []nt3d.Geometry {
	out := make([]nt3d.Geometry, count)
	for i := range out {
		g, err := makeBatchTile(seed+i, 64)
		if err == nil {
			out[i] = g
		}
	}
	return out
}

// setBatches replaces the scene with n distinct textured mesh tiles of
// 1,400 triangles each (n=450 gives 630,000 triangles across 450 GPU draws).
func (w *world) setBatches(n int) error {
	if n < 1 {
		return fmt.Errorf("%d mesh batches", n)
	}
	began := time.Now()
	if err := w.clear(); err != nil {
		return err
	}
	root, err := w.scene.Add(nt3d.Root, "batches")
	if err != nil {
		return err
	}
	cols := max(1, int(math.Ceil(math.Sqrt(float64(n)*1.25))))
	rows := (n + cols - 1) / cols
	const spacing = 1.05
	halfX := float32(cols-1) * spacing * 0.5
	halfY := float32(rows-1) * spacing * 0.5

	nodes := make([]nt3d.NodeID, n)
	for i := 0; i < n; i++ {
		g, err := makeBatchTile(i+1, 32)
		if err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		col, row := i%cols, i/cols
		tx := float32(col)*spacing - halfX
		ty := float32(row)*spacing - halfY
		tz := float32(math.Sin(float64(col)*0.35)*math.Cos(float64(row)*0.35)) * 0.6
		xf := nt3dmath.Translation(nt3dmath.Vec3{X: tx, Y: ty, Z: tz})
		id, err := w.scene.Add(root, fmt.Sprintf("tile-%d", i))
		if err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		if err := w.scene.SetNodeGeometry(id, g); err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		if err := w.scene.SetTransform(id, xf); err != nil {
			_ = w.scene.Remove(root)
			return err
		}
		nodes[i] = id
	}
	flight, err := newFlight(w.scene.Bounds())
	if err != nil {
		_ = w.scene.Remove(root)
		return err
	}
	w.node = root
	w.held = true
	w.batchNodes = nodes
	w.batches = n
	w.triangles = n * trianglesPerBatch
	w.loaded = 0
	w.flight = flight
	w.name = fmt.Sprintf("%d batches (%dk tris)", n, (n*trianglesPerBatch)/1000)
	w.madeMs = float64(time.Since(began).Microseconds()) / 1000
	return nil
}

// replaceBatchSlice swaps newly built textured tiles into existing batch nodes
// starting at start, exercising per-frame mesh and texture upload.
func (w *world) replaceBatchSlice(start int, tiles []nt3d.Geometry) error {
	if len(w.batchNodes) == 0 {
		return nil
	}
	for i, g := range tiles {
		id := w.batchNodes[(start+i)%len(w.batchNodes)]
		if err := w.scene.SetNodeGeometry(id, g); err != nil {
			return err
		}
	}
	return nil
}

// clear removes whatever cloud or mesh grid the world currently holds.
func (w *world) clear() error {
	if w.held {
		if err := w.scene.Remove(w.node); err != nil {
			return err
		}
		w.held = false
	}
	w.batchNodes = nil
	w.cityMode = false
	w.cityPreload = 0
	w.batches = 0
	w.triangles = 0
	w.loaded = 0
	w.name = "empty"
	if w.flight == nil {
		f, _ := newFlight(nt3dmath.AABB{
			Min: nt3dmath.Vec3{X: -2, Y: -2, Z: -1},
			Max: nt3dmath.Vec3{X: 2, Y: 2, Z: 1},
		})
		w.flight = f
	}
	return nil
}

type bgChunk struct {
	tiles []nt3d.Geometry
}

// bgLoader continuously builds textured mesh chunks on a background goroutine
// while the host goroutine renders frames, handing ready chunks over ch.
type bgLoader struct {
	ch      chan bgChunk
	stop    chan struct{}
	done    chan struct{}
	loads   atomic.Int64
	workUs  atomic.Int64
	chunkSz int
}

func startBgLoader(chunkSz int) *bgLoader {
	if chunkSz < 1 {
		chunkSz = 4
	}
	l := &bgLoader{
		ch:      make(chan bgChunk, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		chunkSz: chunkSz,
	}
	go func() {
		defer close(l.done)
		seed := 10_000
		for {
			select {
			case <-l.stop:
				return
			default:
			}
			began := time.Now()
			// Spend ~150 ms of heavy CPU + allocation work per load (clustering
			// 500k splats plus building new textured mesh tiles), matching the
			// 130-210 ms tile-decode work that stalls single-threaded WASM.
			_, _ = nt3dmesh.GaussianModel("bg", synthetic(500_000), nil)
			tiles := makeBatchChunk(l.chunkSz, seed)
			seed += l.chunkSz
			l.workUs.Add(time.Since(began).Microseconds())
			l.loads.Add(1)
			select {
			case <-l.stop:
				return
			case l.ch <- bgChunk{tiles: tiles}:
			}
		}
	}()
	return l
}

func (l *bgLoader) close() {
	if l == nil {
		return
	}
	select {
	case <-l.stop:
	default:
		close(l.stop)
	}
	<-l.done
}

func (l *bgLoader) stats() (loads int, meanMs float64) {
	if l == nil {
		return 0, 0
	}
	n := int(l.loads.Load())
	if n == 0 {
		return 0, 0
	}
	return n, float64(l.workUs.Load()) / float64(n) / 1000
}
