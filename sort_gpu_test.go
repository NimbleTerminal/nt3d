// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"context"
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d/math"
	gpuimage "nimbleterminal.dev/ntgpuimage"
)

// withSortDevice runs f on a device of its own, with a renderer that has only
// the device's shared state, where the sort keeps its pipelines; both are
// released afterward.
func withSortDevice(t *testing.T, f func(dev *wgpu.Device, g *gpuRenderer) error) {
	t.Helper()
	r, err := gpuimage.New(context.Background(), gpuimage.Options{Width: 1, Height: 1, Label: "nt3d sort test"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	g := &gpuRenderer{shared: &gpuShared{refs: 1}}
	if err := r.Do(func(dev *wgpu.Device) error {
		defer g.shared.release()
		defer g.sort.releaseBuffers()
		if err := g.initSort(dev); err != nil {
			return err
		}
		return f(dev, g)
	}); err != nil {
		t.Fatal(err)
	}
}

// readBuffers submits enc with copies of each buffer's first sizes bytes
// appended, waits, and returns their contents.
func readBuffers(dev *wgpu.Device, enc *wgpu.CommandEncoder, bufs []*wgpu.Buffer, sizes []uint64) ([][]byte, error) {
	var total uint64
	for _, s := range sizes {
		total += s
	}
	staging, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d sort staging", Size: total, Usage: wgpu.BufferUsageMapRead | wgpu.BufferUsageCopyDst})
	if err != nil {
		return nil, err
	}
	defer staging.Release()
	var at uint64
	for i, b := range bufs {
		enc.CopyBufferToBuffer(b, 0, staging, at, sizes[i])
		at += sizes[i]
	}
	commands, err := enc.Finish()
	if err != nil {
		return nil, err
	}
	if _, err := dev.Queue().Submit(commands); err != nil {
		return nil, err
	}
	if err := staging.Map(context.Background(), wgpu.MapModeRead, 0, total); err != nil {
		return nil, err
	}
	defer staging.Unmap()
	mapped, err := staging.MappedRange(0, total)
	if err != nil {
		return nil, err
	}
	data := mapped.Bytes()
	out := make([][]byte, len(bufs))
	at = 0
	for i := range bufs {
		out[i] = slices.Clone(data[at : at+sizes[i]])
		at += sizes[i]
	}
	return out, nil
}

func words(data []byte) []uint32 {
	out := make([]uint32, len(data)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(data[i*4:])
	}
	return out
}

func wordBytes(values []uint32) []byte {
	out := make([]byte, 0, len(values)*4)
	for _, v := range values {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	return out
}

func TestGPURadixSortMatchesCPU(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	// 100,000 keys over even slices and seven slots, of nine the buffers
	// hold, so odd slices and the last two slots are empty runs.
	var keys []uint32
	for i := range 100_000 {
		depth := rng.Uint32N(1024)
		if i%2 == 0 {
			depth = rng.Uint32N(8) * 129 // Few depths, so many keys tie.
		}
		keys = append(keys, rng.Uint32N(blendSlices/2)*2<<22|rng.Uint32N(7)<<10|depth)
	}
	withSortDevice(t, func(dev *wgpu.Device, g *gpuRenderer) error {
		return checkSort(t, dev, &g.sort, withSentinels(rng, keys, 1_000), 9)
	})
}

// The last slot's nearest key, 0x0FFFFBFF, differs from the sentinel in
// the sorted bits, so sentinels still sort after it.
func TestGPURadixSortLastSlotNearest(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	var keys []uint32
	for i := range 20_000 {
		k := uint32(0x0FFFFBFF)
		if i%2 == 0 {
			k = rng.Uint32N(blendSlices)<<22 | rng.Uint32N(maxBlendSlots-1)<<10 | rng.Uint32N(1024)
		}
		keys = append(keys, k)
	}
	if want := (&blendPlan{}).key(maxBlendSlots-1, 0); want != 0x0FFFFBFF {
		t.Fatalf("last slot's nearest key %#x, want 0x0FFFFBFF", want)
	}
	withSortDevice(t, func(dev *wgpu.Device, g *gpuRenderer) error {
		return checkSort(t, dev, &g.sort, withSentinels(rng, keys, 3_000), maxBlendSlots)
	})
}

// withSentinels inserts n sentinel keys at random places.
func withSentinels(rng *rand.Rand, keys []uint32, n int) []uint32 {
	keys = slices.Clone(keys)
	for range n {
		keys = slices.Insert(keys, rng.IntN(len(keys)+1), 0xFFFFFFFF)
	}
	return keys
}

// checkSort sorts keys, payload their indices, with buffers for slots, and
// checks the order and every run against the CPU's.
func checkSort(t *testing.T, dev *wgpu.Device, s *gpuSort, keys []uint32, slots int) error {
	total := len(keys)
	sentinels := 0
	payload := make([]uint32, total)
	for i, k := range keys {
		payload[i] = uint32(i)
		if k == 0xFFFFFFFF {
			sentinels++
		}
	}
	// The stable CPU order, and its runs.
	want := slices.Clone(payload)
	slices.SortStableFunc(want, func(a, b uint32) int {
		switch {
		case keys[a] < keys[b]:
			return -1
		case keys[a] > keys[b]:
			return 1
		}
		return 0
	})
	counts := make([]uint32, blendSlices*slots)
	for _, k := range keys {
		if k < 1<<28 {
			counts[int(k>>22)*slots+int(k>>10&4095)]++
		}
	}
	if err := s.ensure(dev, total, slots); err != nil {
		return err
	}
	if err := dev.Queue().WriteBuffer(s.keys[0], 0, wordBytes(keys)); err != nil {
		return err
	}
	if err := dev.Queue().WriteBuffer(s.payload[0], 0, wordBytes(payload)); err != nil {
		return err
	}
	enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "nt3d sort test"})
	if err != nil {
		return err
	}
	if err := s.encodeSortPasses(dev, enc, total); err != nil {
		return err
	}
	if err := s.encodeRuns(dev, enc, total); err != nil {
		return err
	}
	runs := uint64(blendSlices * slots)
	start := time.Now()
	out, err := readBuffers(dev, enc, []*wgpu.Buffer{s.keys[s.final], s.payload[s.final], s.runs, s.args}, []uint64{uint64(total) * 4, uint64(total) * 4, runs * 256, runs * 16})
	if err != nil {
		return err
	}
	t.Logf("sorted %d keys and built %d runs in %v (submit to readback)", total, runs, time.Since(start))
	gotKeys, gotPayload := words(out[0]), words(out[1])
	seen := make([]bool, total)
	for i, p := range gotPayload {
		if p >= uint32(total) || seen[p] {
			return fmt.Errorf("payload %d is %d: not a permutation", i, p)
		}
		seen[p] = true
		if gotKeys[i] != keys[p] {
			return fmt.Errorf("key %d is %#x, its payload %d's key %#x", i, gotKeys[i], p, keys[p])
		}
		if i > 0 && gotKeys[i-1] > gotKeys[i] {
			return fmt.Errorf("keys %d, %d out of order: %#x > %#x", i-1, i, gotKeys[i-1], gotKeys[i])
		}
		if i > 0 && gotKeys[i-1] == gotKeys[i] && gotPayload[i-1] > p {
			return fmt.Errorf("equal keys at %d, %d lost index order: %d > %d", i-1, i, gotPayload[i-1], p)
		}
	}
	for i := total - sentinels; i < total; i++ {
		if gotKeys[i] != 0xFFFFFFFF {
			return fmt.Errorf("key %d is %#x, want a sentinel among the last %d", i, gotKeys[i], sentinels)
		}
	}
	if !slices.Equal(gotPayload, want) {
		return fmt.Errorf("payload differs from the stable CPU order")
	}
	at, empty := uint32(0), 0
	for slice := range blendSlices {
		for slot := range slots {
			r := slice*slots + slot
			rec := out[2][s.runOffset(slice, slot):]
			args := out[3][s.argsOffset(slice, slot):]
			gotStart, gotCount := binary.LittleEndian.Uint32(rec), binary.LittleEndian.Uint32(rec[4:])
			if gotStart != at || gotCount != counts[r] {
				return fmt.Errorf("run (%d, %d) is %d+%d, want %d+%d", slice, slot, gotStart, gotCount, at, counts[r])
			}
			if a := words(args[:16]); a[0] != 6 || a[1] != counts[r] || a[2] != 0 || a[3] != 0 {
				return fmt.Errorf("run (%d, %d) args %v, want [6 %d 0 0]", slice, slot, a, counts[r])
			}
			if counts[r] == 0 {
				empty++
			}
			for i := at; i < at+counts[r]; i++ {
				if k := gotKeys[i]; int(k>>22) != slice || int(k>>10&4095) != slot {
					return fmt.Errorf("run (%d, %d) holds key %#x at %d", slice, slot, k, i)
				}
			}
			at += counts[r]
		}
	}
	if at != uint32(total-sentinels) {
		return fmt.Errorf("runs cover %d keys, want %d", at, total-sentinels)
	}
	if empty == 0 {
		return fmt.Errorf("no empty runs checked")
	}
	return nil
}

// The key pass quantizes as blendPlan.key does, but for a last bit the
// GPU's arithmetic may round otherwise.
func TestGPUSortKeysMatchPlan(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	inside := nt3dmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, .5, .5, 0, 0, .25, 1.5}
	// Past the far plane (z > w) for z beyond 2, behind the eye (w <= 0)
	// for z below -3.
	past := nt3dmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, .5, .25, 0, 0, .25, .75}
	sizes := []int{3000, 5000}
	withSortDevice(t, func(dev *wgpu.Device, g *gpuRenderer) error {
		s := &g.sort
		total := sizes[0] + sizes[1]
		if err := s.ensure(dev, total, len(sizes)); err != nil {
			return err
		}
		for _, c := range []struct {
			name string
			m    nt3dmath.Mat4
			plan blendPlan
		}{
			{"range", inside, blendPlan{near: .2, far: 1.1}},
			{"past the far plane", past, blendPlan{near: 0, far: .8}},
			{"near == far", inside, blendPlan{near: .5, far: .5}},
			{"degenerate at the near plane", past, blendPlan{}},
		} {
			if err := checkKeys(dev, s, rng, c.m, &c.plan, sizes); err != nil {
				return fmt.Errorf("%s: %w", c.name, err)
			}
		}
		return nil
	})
}

// checkKeys keys random points of slots of sizes through m on the GPU and
// checks them against plan.key.
func checkKeys(dev *wgpu.Device, s *gpuSort, rng *rand.Rand, m nt3dmath.Mat4, plan *blendPlan, sizes []int) error {
	total := 0
	for _, size := range sizes {
		total += size
	}
	var slots []sortSlot
	var want []uint32
	var zs []float32
	for slot, size := range sizes {
		var data []byte
		world := nt3dmath.Identity()
		world[14] = float32(slot) * .1
		mw := m.Mul(world)
		for range size {
			p := nt3dmath.Vec3{X: rng.Float32()*2 - 1, Y: rng.Float32()*2 - 1, Z: rng.Float32()*8 - 4}
			data = appendFloats(data, p.X, p.Y, p.Z, 1)
			data = binary.LittleEndian.AppendUint32(data, 0xFFFFFFFF)
			_, _, z, w := mw.Transform(p)
			k := uint32(0xFFFFFFFF)
			if w > 0 && z >= 0 && z <= w {
				k = plan.key(slot, z)
			}
			want = append(want, k)
			zs = append(zs, z)
		}
		b, err := dev.CreateBuffer(&wgpu.BufferDescriptor{Label: "nt3d sort test points", Size: uint64(len(data)), Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst})
		if err != nil {
			return err
		}
		defer b.Release()
		if err := dev.Queue().WriteBuffer(b, 0, data); err != nil {
			return err
		}
		slots = append(slots, sortSlot{points: b, matrix: mw, count: size, keySlot: len(slots)})
	}
	enc, err := dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "nt3d sort keys test"})
	if err != nil {
		return err
	}
	if err := s.encodeKeys(dev, enc, plan, slots); err != nil {
		return err
	}
	out, err := readBuffers(dev, enc, []*wgpu.Buffer{s.keys[0], s.payload[0]}, []uint64{uint64(total) * 4, uint64(total) * 4})
	if err != nil {
		return err
	}
	gotKeys, gotPayload := words(out[0]), words(out[1])
	depth := func(k uint32) int { return int(65535 - (k>>22<<10 | k&1023)) }
	exact, base, culled := 0, 0, 0
	for slot, size := range sizes {
		for i := range size {
			got, w := gotKeys[base+i], want[base+i]
			if w == 0xFFFFFFFF {
				culled++
			}
			if gotPayload[base+i] != packLOD(uint32(i), 255) {
				return fmt.Errorf("slot %d payload %d is %d", slot, i, gotPayload[base+i])
			}
			if got == w {
				exact++
				continue
			}
			if got == 0xFFFFFFFF || w == 0xFFFFFFFF || got>>10&4095 != w>>10&4095 || absInt(depth(got)-depth(w)) > 1 {
				return fmt.Errorf("slot %d point %d (z %g): key %#x, want %#x", slot, i, zs[base+i], got, w)
			}
		}
		base += size
	}
	if exact < total*99/100 {
		return fmt.Errorf("only %d of %d keys exact", exact, total)
	}
	if culled == 0 || culled == total {
		return fmt.Errorf("%d of %d points culled, want some of each", culled, total)
	}
	return nil
}

func TestGPUSortEnsureGrows(t *testing.T) {
	withSortDevice(t, func(dev *wgpu.Device, g *gpuRenderer) error {
		s := &g.sort
		if err := s.ensure(dev, 1000, 3); err != nil {
			return err
		}
		order, generation := s.payload[s.final], s.generation
		if err := s.ensure(dev, 500, 2); err != nil {
			return err
		}
		if s.payload[s.final] != order || s.generation != generation || s.capacity != 1000 || s.slots != 3 {
			return fmt.Errorf("ensure shrank or rebuilt: capacity %d, slots %d, generation %d", s.capacity, s.slots, s.generation)
		}
		if err := s.ensure(dev, 500, 5); err != nil {
			return err
		}
		if s.payload[s.final] != order || s.generation != generation || s.capacity != 1000 || s.slots != 5 {
			return fmt.Errorf("more slots rebuilt the order: capacity %d, slots %d, generation %d", s.capacity, s.slots, s.generation)
		}
		if err := s.ensure(dev, 4000, 1); err != nil {
			return err
		}
		if s.generation != generation+1 || s.capacity != 4000 || s.slots != 5 {
			return fmt.Errorf("growth gave capacity %d, slots %d, generation %d", s.capacity, s.slots, s.generation)
		}
		if err := s.ensure(dev, BindingLimit()/4+1, 1); err == nil {
			return fmt.Errorf("ensure took more keys than a binding holds")
		}
		return nil
	})
}

// gpuOff renders f on r and in software, and counts the pixels that differ
// by more than 4 in a channel.
func gpuOff(t *testing.T, r *gpuRenderer, f Frame) int {
	t.Helper()
	f.Revision = nextRevision.Add(1)
	gpu, err := r.Render(f)
	check(t, err)
	sw := softwareRender(f)
	off := 0
	for y := range f.Height {
		for x := range f.Width {
			if !closeRGB(at(gpu, x, y), at(sw, x, y), 4) {
				off++
			}
		}
	}
	return off
}

// randomCloud is n Gaussian splats in a box of half-size s, of random
// shapes, colors and alpha.
func randomCloud(rng *rand.Rand, n int, s float32) Geometry {
	points := make([]Point, n)
	for i := range points {
		r := func() float32 { return (rng.Float32()*2 - 1) * s }
		a := func() float32 { return .01 + rng.Float32()*.04 }
		points[i] = Point{
			Position:     nt3dmath.Vec3{X: r(), Y: r(), Z: r()},
			Radius:       1,
			Color:        color.RGBA{uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(40 + rng.IntN(180))},
			GaussianAxes: [3]nt3dmath.Vec3{{X: a()}, {Y: a()}, {Z: a()}},
		}
	}
	return styled(PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend}, points...)
}

// alongX looks along world X, turned by yaw about Y: clip x is world z, y
// is y, and depth runs .2 to .8 over x in -1..1.
func alongX(yaw float64) nt3dmath.Mat4 {
	c, s := float32(math.Cos(yaw)), float32(math.Sin(yaw))
	turn := nt3dmath.Mat4{c, 0, -s, 0, 0, 1, 0, 0, s, 0, c, 0, 0, 0, 0, 1}
	view := nt3dmath.Mat4{0, 0, .3, 0, 0, 1, 0, 0, 1, 0, 0, 0, 0, 0, .5, 1}
	return view.Mul(turn)
}

// The GPU blends alpha points across geometries, and transparent meshes
// between them, by the frame-wide sort, as the software renderer does.
func TestGPUGlobalBlendOrderMatchesSoftware(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	red, green, blue := color.RGBA{255, 0, 0, 128}, color.RGBA{0, 255, 0, 128}, color.RGBA{0, 0, 255, 128}
	splat := func(z float32, c color.RGBA) Geometry {
		return styled(PointStyle{Shape: GaussianPoint, Units: WorldUnits, Blend: AlphaBlend},
			Point{Position: nt3dmath.Vec3{Z: z}, Radius: 1, Color: c, GaussianAxes: [3]nt3dmath.Vec3{{X: 20}, {Y: 20}, {Z: .03}}})
	}
	straddle := splat(-1, red)
	straddle.Points = append(straddle.Points, splat(-3, blue).Points...)
	pane := quad(3, -2.5, color.RGBA{255, 255, 255, 128}, glass, false)
	over := func(layers ...color.RGBA) color.RGBA {
		out := white
		for _, c := range layers {
			out = mixRGB(c, float32(c.A)/255, out)
		}
		return out
	}
	for _, c := range []struct {
		name     string
		want     color.RGBA
		geometry []Geometry
	}{
		{"nearest first", over(blue, green, red), []Geometry{splat(-1, red), splat(-2, green), splat(-3, blue)}},
		{"farthest first", over(blue, green, red), []Geometry{splat(-3, blue), splat(-2, green), splat(-1, red)}},
		{"straddled", over(blue, green, red), []Geometry{straddle, splat(-2, green)}},
		{"straddled last", over(blue, green, red), []Geometry{splat(-2, green), straddle}},
		{"pane first", over(blue, color.RGBA{255, 255, 255, 128}, green, red), []Geometry{pane, splat(-1, red), splat(-2, green), splat(-3, blue)}},
		{"pane last", over(blue, color.RGBA{255, 255, 255, 128}, green, red), []Geometry{splat(-1, red), splat(-2, green), splat(-3, blue), pane}},
	} {
		// Mirrored, the camera is turned about Y to look up +Z at the
		// geometry moved to +z: the same picture from the other side.
		for _, mirrored := range []bool{false, true} {
			for _, cull := range []bool{false, true} {
				f := depthFrame(24, 24, c.geometry...)
				if mirrored {
					f = depthFrame(24, 24, mirror(c.geometry)...)
					f.Matrix[0], f.Matrix[10] = -1, .25
				}
				f.Background, f.Cull = white, cull
				f.Revision = nextRevision.Add(1)
				img, err := r.Render(f)
				check(t, err)
				got, sw := at(img, 12, 12), at(softwareRender(f), 12, 12)
				if !closeRGB(got, sw, 4) || !closeRGB(got, c.want, 4) {
					t.Errorf("%s (mirrored %v, cull %v): gpu %v, software %v, want %v", c.name, mirrored, cull, got, sw, c.want)
				}
			}
		}
	}
}

// mirror turns geometry about Y: x and z negated, its triangles keeping
// their winding.
func mirror(geometry []Geometry) []Geometry {
	out := make([]Geometry, len(geometry))
	for i, g := range geometry {
		g.Points, g.Vertices = slices.Clone(g.Points), slices.Clone(g.Vertices)
		for j := range g.Points {
			g.Points[j].Position.X, g.Points[j].Position.Z = -g.Points[j].Position.X, -g.Points[j].Position.Z
		}
		for j := range g.Vertices {
			g.Vertices[j].Position.X, g.Vertices[j].Position.Z = -g.Vertices[j].Position.X, -g.Vertices[j].Position.Z
			g.Vertices[j].Normal.X, g.Vertices[j].Normal.Z = -g.Vertices[j].Normal.X, -g.Vertices[j].Normal.Z
		}
		out[i] = g
	}
	return out
}

// A cloud split in two geometries at its median X blends as one across the
// seam, seen along X and obliquely.
func TestGPUSlabsBlendAcrossSeam(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	cloud := randomCloud(rand.New(rand.NewPCG(5, 6)), 20000, .7)
	slices.SortFunc(cloud.Points, func(a, b Point) int {
		switch {
		case a.Position.X < b.Position.X:
			return -1
		case a.Position.X > b.Position.X:
			return 1
		}
		return 0
	})
	near, far := cloud, cloud
	near.Points, far.Points = cloud.Points[:10000], cloud.Points[10000:]
	// Seen from the other side (yaw π), the far slab is the near one. A
	// culling frame trusts the bounds, so each slab draws only in the slices
	// they span. A slab may be Precise while the other is compact, and the
	// frame's sort orders their records alike.
	for _, mix := range []string{"compact", "near precise", "far precise"} {
		n, f := near, far
		n.PointStyle.Precise = mix == "near precise"
		f.PointStyle.Precise = mix == "far precise"
		for _, cull := range []bool{false, true} {
			for _, yaw := range []float64{0, .5, math.Pi} {
				fr := flatFrame(120, 120, n, f)
				fr.Matrix, fr.Cull = alongX(yaw), cull
				if off := gpuOff(t, r, fr); off > 12 {
					t.Errorf("%s, yaw %g, cull %v: %d pixels differ", mix, yaw, cull, off)
				}
			}
		}
	}
}

// Alpha sprites in one geometry threaded through a Gaussian cloud in
// another blend point by point between its splats.
func TestGPUSpritesAndGaussiansInterleave(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	cloud := randomCloud(rand.New(rand.NewPCG(7, 8)), 3000, .6)
	var sprites []Point
	for i := range 40 {
		v := float32(i)/39*1.6 - .8
		sprites = append(sprites, Point{Position: nt3dmath.Vec3{X: v, Y: v * .5, Z: v}, Radius: .12, Color: white, Frame: uint32(i % 3)})
	}
	emitter := styled(PointStyle{Texture: spriteAtlas(t), Columns: 2, Rows: 2, Units: WorldUnits, Blend: AlphaBlend}, sprites...)
	for _, yaw := range []float64{0, 1} {
		f := flatFrame(80, 80, emitter, cloud)
		f.Matrix = alongX(yaw)
		if off := gpuOff(t, r, f); off > 12 {
			t.Errorf("yaw %g: %d pixels differ", yaw, off)
		}
	}
}

func TestGPUSortEdgeCases(t *testing.T) {
	r := &gpuRenderer{}
	defer r.Close()
	rng := rand.New(rand.NewPCG(9, 10))
	// (a) An opaque frame after a blended one sorts nothing.
	f := flatFrame(80, 80, randomCloud(rng, 2000, .6))
	f.Matrix = alongX(0)
	if off := gpuOff(t, r, f); off > 12 {
		t.Errorf("blended: %d pixels differ", off)
	}
	f = flatFrame(80, 80, quad(.5, .5, white, nil, false), styled(PointStyle{}, Point{Position: nt3dmath.Vec3{X: .3, Z: .25}, Radius: 5, Color: blue}))
	if off := gpuOff(t, r, f); off > 12 {
		t.Errorf("opaque after blended: %d pixels differ", off)
	}
	// A kept geometry's draw rebinds the sort's buffers as they grow: more
	// slots and no more points grow the run table alone, more points the
	// order.
	kept := randomCloud(rng, 300, .6)
	for _, c := range []struct{ more, points int }{{0, 0}, {1, 1000}, {1, 5000}} {
		f := flatFrame(80, 80, kept)
		f.Draws[0].Shared = 1 << 50
		for i := range c.more {
			f.Draws = append(f.Draws, flatFrame(1, 1, randomCloud(rng, c.points, .6)).Draws...)
			f.Draws[len(f.Draws)-1].Shared = 1<<50 + uint64(c.points+i) // A key for each geometry.
		}
		f.Matrix = alongX(.3)
		if off := gpuOff(t, r, f); off > 12 {
			t.Errorf("kept cloud and %d of %d: %d pixels differ", c.more, c.points, off)
		}
	}
	// (b) A larger cloud grows the sort's buffers; draws rebind them.
	for _, n := range []int{1000, 50000} {
		f := flatFrame(80, 80, randomCloud(rng, n, .6))
		f.Matrix = alongX(.3)
		if off := gpuOff(t, r, f); off > 12 {
			t.Errorf("%d splats: %d pixels differ", n, off)
		}
	}
	// (c) Every splat in front of the near plane (clip z < 0), or behind
	// the eye (w <= 0) with a camera turned away from the cloud, or behind
	// it by w alone, its z in range: only the background shows.
	// The camera sits at x = 2 looking toward -x; the cloud is moved to x = 4.
	turned := Camera{Projection: Perspective, Distance: 2}.Matrix(1).Mul(nt3dmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 4, 0, 0, 1})
	for _, c := range []struct {
		name string
		m    nt3dmath.Mat4
	}{
		{"in front of the near plane", nt3dmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, -1, 1}},
		{"behind the eye", turned},
		{"behind by w alone", nt3dmath.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, -1, 0, 0, 1, -1}},
	} {
		f = flatFrame(40, 40, randomCloud(rng, 500, .4))
		f.Matrix = c.m
		for _, p := range f.Draws[0].Geometry.Points {
			if _, _, z, w := c.m.Transform(p.Position); w > 0 && z >= 0 && z <= w || c.name != "in front of the near plane" && w > 0 {
				t.Fatalf("%s: a splat at clip z %g, w %g", c.name, z, w)
			}
		}
		f.Revision = nextRevision.Add(1)
		img, err := r.Render(f)
		check(t, err)
		for y := range 40 {
			for x := range 40 {
				if got := at(img, x, y); got != f.Background {
					t.Fatalf("%s: pixel %d,%d is %v", c.name, x, y, got)
				}
			}
		}
		if off := gpuOff(t, r, f); off != 0 {
			t.Errorf("%s: %d pixels differ", c.name, off)
		}
	}
	// (d) A transparent pane and an additive emitter, no alpha points.
	emitter := styled(PointStyle{Units: WorldUnits, Blend: AdditiveBlend}, Point{Position: nt3dmath.Vec3{X: -.2, Z: .3}, Radius: .2, Color: color.RGBA{200, 80, 20, 160}}, Point{Position: nt3dmath.Vec3{X: .2, Z: .7}, Radius: .2, Color: color.RGBA{20, 80, 200, 160}})
	f = flatFrame(80, 80, quad(.6, .5, color.RGBA{255, 255, 255, 128}, glass, false), emitter)
	if off := gpuOff(t, r, f); off > 12 {
		t.Errorf("pane and emitter: %d pixels differ", off)
	}
	// (e) More alpha point geometries than the sort has slots.
	var many []Geometry
	for i := range maxBlendSlots + 1 {
		many = append(many, styled(PointStyle{Blend: AlphaBlend}, Point{Position: nt3dmath.Vec3{X: float32(i%64)/32 - 1, Z: .5}, Radius: 2, Color: color.RGBA{255, 0, 0, 128}}))
	}
	f = flatFrame(32, 32, many...)
	f.Revision = nextRevision.Add(1)
	if _, err := r.Render(f); err == nil || !strings.Contains(err.Error(), "frame exceeds GPU binding limit") {
		t.Errorf("%d alpha geometries: %v", len(many), err)
	}
}
