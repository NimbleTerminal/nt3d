// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// heldSource is a VolumeSource that reads boxes out of a volume that holds
// its samples: the same field, supplied a brick at a time. fail, if set,
// may refuse a read; gate, if set, holds every read until it is closed or
// the read is canceled.
type heldSource struct {
	v        *Volume
	reads    atomic.Int64
	canceled atomic.Int64
	fail     func(start [3]int) error
	gate     chan struct{}
	mu       sync.Mutex
	starts   [][3]int
}

func (s *heldSource) ReadVolume(ctx context.Context, start, size [3]int, dst VolumeSamples) error {
	s.reads.Add(1)
	s.mu.Lock()
	s.starts = append(s.starts, start)
	s.mu.Unlock()
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			s.canceled.Add(1)
			return ctx.Err()
		}
	}
	if s.fail != nil {
		if err := s.fail(start); err != nil {
			return err
		}
	}
	at := 0
	for z := range size[2] {
		for y := range size[1] {
			row := s.v.size[0]*(start[1]+y+s.v.size[1]*(start[2]+z)) + start[0]
			switch s.v.format {
			case VolumeUint8:
				copy(dst.Uint8[at:at+size[0]], s.v.u8[row:])
			case VolumeInt16:
				copy(dst.Int16[at:at+size[0]], s.v.i16[row:])
			case VolumeUint16:
				copy(dst.Uint16[at:at+size[0]], s.v.u16[row:])
			default:
				copy(dst.Float32[at:at+size[0]], s.v.f32[row:])
			}
			at += size[0]
		}
	}
	return nil
}

// sourced is the same field as a held volume, supplied by a source.
func sourced(t testing.TB, held *Volume, cache int64) (*Volume, *heldSource) {
	t.Helper()
	src := &heldSource{v: held}
	lo, hi := held.Range()
	v, err := NewVolume(VolumeGrid{
		Size: held.size, Source: src, Format: held.format, Range: [2]float32{lo, hi}, CacheBytes: cache,
		Origin:  held.gridToLocal.Point(nt3dmath.Vec3{}),
		Spacing: held.spacing,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v, src
}

func renderVolume(t *testing.T, v *Volume, style VolumeStyle, camera Camera) *image.RGBA {
	t.Helper()
	_, _, f := volumeFrame(t, v, style, camera, 96, 96)
	img, err := NewSoftwareRenderer().Render(f)
	check(t, err)
	return img.(*image.RGBA)
}

// A volume whose samples a source supplies in bricks draws exactly the
// picture of the same samples held whole: in both modes, for every format,
// on a grid whose sides are not whole bricks and one whose side is exactly
// one, across every brick boundary, with clip planes and a section.
func TestVolumeFromASourceDrawsAsTheSamplesHeldWhole(t *testing.T) {
	transfer := []VolumeStop{{0, color.RGBA{}}, {.3, color.RGBA{40, 90, 220, 30}}, {1, color.RGBA{255, 240, 200, 255}}}
	for _, format := range []VolumeFormat{VolumeUint8, VolumeInt16, VolumeUint16, VolumeFloat32} {
		for _, size := range [][3]int{{70, 45, 33}, {33, 34, 65}} {
			held := testPhantom(t, format, size, nt3dmath.Vec3{X: 1, Y: 1.5, Z: 2})
			v, src := sourced(t, held, 0)
			cut := VolumeClip{Normal: nt3dmath.Vec3{X: .3, Y: .2, Z: 1}, Offset: held.Bounds().Min.Add(held.Bounds().Max).Scale(.5).Z}
			for name, style := range map[string]VolumeStyle{
				"MIP":       {},
				"composite": {Mode: VolumeComposite, Transfer: transfer},
				"section":   {Mode: VolumeComposite, Transfer: transfer, Clip: []VolumeClip{cut}, SectionOpacity: .8},
				"slab":      {Transfer: transfer, Sections: []VolumeSection{{Plane: cut, Thickness: 7, Slab: VolumeSlabMax, Opacity: .7}, {Plane: VolumeClip{Facing: true}, Transfer: true}}},
			} {
				for _, camera := range []Camera{
					DefaultCamera().Fit(held.Bounds(), 1),
					Camera{Projection: Perspective, Elevation: 20, Azimuth: 130}.Fit(held.Bounds(), 1),
				} {
					want, got := renderVolume(t, held, style, camera), renderVolume(t, v, style, camera)
					if !bytes.Equal(want.Pix, got.Pix) {
						t.Fatalf("%s %v %s: a volume from a source draws another picture than the samples held whole", format, size, name)
					}
				}
			}
			if src.reads.Load() == 0 {
				t.Fatalf("%s %v: nothing was read from the source", format, size)
			}
			// Every read is a brick's box: from a multiple of the brick's
			// edge, and never beyond the grid.
			for _, start := range src.starts {
				for k := range 3 {
					if start[k]%v.brick != 0 || start[k] >= size[k] {
						t.Fatalf("a read starts at %v, which is no brick of a %v grid", start, size)
					}
				}
			}
		}
	}
}

// Volume.At and Sample read a source's samples as they read held ones,
// everywhere on the grid and between its samples.
func TestVolumeFromASourceIsSampledOnTheCPU(t *testing.T) {
	held := testPhantom(t, VolumeInt16, [3]int{67, 40, 35}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, _ := sourced(t, held, 0)
	for k := 0; k < 35; k += 3 {
		for j := 0; j < 40; j += 3 {
			for i := range 67 {
				want, _ := held.At(i, j, k)
				if got, ok := v.At(i, j, k); !ok || got != want {
					t.Fatalf("At(%d,%d,%d) = %v, %v; held whole it is %v", i, j, k, got, ok, want)
				}
				p := nt3dmath.Vec3{X: float32(i) - .37, Y: float32(j) + .21, Z: float32(k) + .49}
				want, wantOK := held.Sample(p)
				if got, ok := v.Sample(p); ok != wantOK || got != want {
					t.Fatalf("Sample(%v) = %v, %v; held whole it is %v, %v", p, got, ok, want, wantOK)
				}
			}
		}
	}
	if _, ok := v.At(67, 0, 0); ok {
		t.Fatal("a sample beyond the grid was read")
	}
}

// A grid with a source is checked as any other is: it names its format and
// its range, holds no samples of its own, and may be larger than one that
// does; a grid without a source names neither.
func TestNewVolumeChecksASourcesGrid(t *testing.T) {
	src := &heldSource{}
	good := VolumeGrid{Size: [3]int{3000, 100, 100}, Source: src, Format: VolumeUint16, Range: [2]float32{0, 4095}}
	v, err := NewVolume(good)
	check(t, err)
	if !v.Sourced() || v.ByteSize() != 3000*100*100*2 || v.Format() != VolumeUint16 {
		t.Fatalf("a sourced volume reports Sourced %v, %d bytes, %s", v.Sourced(), v.ByteSize(), v.Format())
	}
	if lo, hi := v.Range(); lo != 0 || hi != 4095 {
		t.Fatalf("its range is %v..%v, not the grid's", lo, hi)
	}
	for name, edit := range map[string]func(*VolumeGrid){
		"samples as well":   func(g *VolumeGrid) { g.Uint16 = make([]uint16, 3000*100*100) },
		"no range":          func(g *VolumeGrid) { g.Range = [2]float32{} },
		"a backward range":  func(g *VolumeGrid) { g.Range = [2]float32{5, 1} },
		"an unknown format": func(g *VolumeGrid) { g.Format = 9 },
		"too large a side":  func(g *VolumeGrid) { g.Size[0] = MaxVolumeSourceDimension + 1 },
		"a negative cache":  func(g *VolumeGrid) { g.CacheBytes = -1 },
	} {
		g := good
		edit(&g)
		if _, err := NewVolume(g); !errors.Is(err, ErrVolume) {
			t.Errorf("%s: %v, want ErrVolume", name, err)
		}
	}
	if _, err := NewVolume(VolumeGrid{Size: [3]int{1, 1, 1}, Uint8: []uint8{1}, Range: [2]float32{0, 1}}); !errors.Is(err, ErrVolume) {
		t.Errorf("a range without a source: %v, want ErrVolume", err)
	}
}

// A read that fails is the software renderer's error, and is tried again by
// the next picture; float samples that are not finite are such a failure.
func TestVolumeSourceFailureIsTheRenderersError(t *testing.T) {
	held := testPhantom(t, VolumeFloat32, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	broken := errors.New("disk on fire")
	failing := true
	src.fail = func([3]int) error {
		if failing {
			return broken
		}
		return nil
	}
	_, _, f := volumeFrame(t, v, VolumeStyle{}, DefaultCamera().Fit(held.Bounds(), 1), 48, 48)
	r := NewSoftwareRenderer()
	if _, err := r.Render(f); !errors.Is(err, broken) {
		t.Fatalf("Render with a failing source: %v, want its error", err)
	}
	failing = false
	if _, err := r.Render(f); err != nil {
		t.Fatalf("Render once the source works again: %v", err)
	}

	nan, _ := sourced(t, held, 0)
	nan.source = sourceFunc(func(_ context.Context, _, _ [3]int, dst VolumeSamples) error {
		nanValue := float32(0)
		dst.Float32[0] = nanValue / nanValue
		return nil
	})
	_, _, f = volumeFrame(t, nan, VolumeStyle{}, DefaultCamera().Fit(held.Bounds(), 1), 48, 48)
	if _, err := r.Render(f); !errors.Is(err, ErrVolume) {
		t.Fatalf("Render of samples that are not numbers: %v, want ErrVolume", err)
	}
}

// A snapshot drawn in software is such a picture too: it returns the read's
// error, not a picture with the volume missing, and tries the read again.
func TestVolumeSourceFailureIsSnapshotsError(t *testing.T) {
	held := testPhantom(t, VolumeFloat32, [3]int{40, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	broken := errors.New("disk on fire")
	failing := true
	src.fail = func([3]int) error {
		if failing {
			return broken
		}
		return nil
	}
	_, _, f := volumeFrame(t, v, VolumeStyle{}, DefaultCamera().Fit(held.Bounds(), 1), 48, 48)
	if _, _, err := Snapshot(f, Software, nil); !errors.Is(err, broken) {
		t.Fatalf("Snapshot with a failing source: %v, want its error", err)
	}
	failing = false
	if _, _, err := Snapshot(f, Software, nil); err != nil {
		t.Fatalf("Snapshot once the source works again: %v", err)
	}
}

type sourceFunc func(ctx context.Context, start, size [3]int, dst VolumeSamples) error

func (f sourceFunc) ReadVolume(ctx context.Context, start, size [3]int, dst VolumeSamples) error {
	return f(ctx, start, size, dst)
}

// A volume keeps no more of its source's bricks than its cache allows, reads
// again what it has let go, and draws the same picture however small the
// cache; every brick's range is remembered once read.
func TestVolumeSourceCacheKeepsToItsBudget(t *testing.T) {
	held := testPhantom(t, VolumeUint8, [3]int{100, 70, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	roomy, _ := sourced(t, held, 0)
	tight, src := sourced(t, held, int64(3*roomy.brickBytes()))
	camera := DefaultCamera().Fit(held.Bounds(), 1)
	want, got := renderVolume(t, roomy, VolumeStyle{}, camera), renderVolume(t, tight, VolumeStyle{}, camera)
	if !bytes.Equal(want.Pix, got.Pix) {
		t.Fatal("a small cache changed the picture")
	}
	if tight.cache.bytes > tight.cache.budget {
		t.Fatalf("the cache holds %d bytes, over its budget of %d", tight.cache.bytes, tight.cache.budget)
	}
	if n := int(src.reads.Load()); n <= tight.brickCount() {
		t.Fatalf("%d reads of %d bricks: a cache of three bricks should have read some again", n, tight.brickCount())
	}
	ranges, known := tight.brickRanges(nil, nil)
	whole, _ := held.brickRanges(nil, nil)
	for i := range tight.brickCount() {
		if !known[i] || ranges[2*i] != whole[2*i] || ranges[2*i+1] != whole[2*i+1] {
			t.Fatalf("brick %d: range %v..%v known %v, held whole %v..%v", i, ranges[2*i], ranges[2*i+1], known[i], whole[2*i], whole[2*i+1])
		}
	}
}

// A read a frame asked for is canceled when a later frame no longer wants
// it, a read someone waits on is not, and a canceled brick is read again
// when it is wanted again.
func TestVolumeSourceReadsAreCanceledWhenNoLongerWanted(t *testing.T) {
	held := testPhantom(t, VolumeUint8, [3]int{70, 40, 40}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	src.gate = make(chan struct{})
	frames, others := &gpuBricks{}, &gpuBricks{}
	if _, pending, err := v.cache.get(0, false, frames); !pending || err != nil {
		t.Fatalf("a brick not yet read: pending %v, %v", pending, err)
	}
	waited := make(chan error, 1)
	go func() {
		_, _, err := v.cache.get(1, true, nil)
		waited <- err
	}()
	for src.reads.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	neither := func(int) bool { return false }
	v.cache.cancelUnwanted(frames, func(int) bool { return true })
	v.cache.cancelUnwanted(others, neither) // Not this one's to cancel.
	time.Sleep(20 * time.Millisecond)
	if n := src.canceled.Load(); n != 0 {
		t.Fatalf("%d reads canceled that are still wanted", n)
	}
	v.cache.cancelUnwanted(frames, neither)
	for src.canceled.Load() < 1 {
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-waited:
		t.Fatalf("a read someone waits on ended early: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if n := src.canceled.Load(); n != 1 {
		t.Fatalf("%d reads canceled, want only the frame's", n)
	}
	close(src.gate)
	if err := <-waited; err != nil {
		t.Fatal(err)
	}
	b, _, err := v.cache.get(0, true, nil)
	if err != nil || b == nil {
		t.Fatalf("the canceled brick, wanted again: %v", err)
	}
}

// A source that says context.Canceled of itself, when nobody canceled its
// read, has failed like any other: whoever waits is told so after one read,
// and the read is made again only when failed reads are retried.
func TestVolumeSourceThatCancelsItselfHasFailed(t *testing.T) {
	held := testPhantom(t, VolumeUint8, [3]int{20, 20, 20}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	v, src := sourced(t, held, 0)
	src.fail = func([3]int) error {
		if src.reads.Load() > 100 {
			panic("a canceled read is made over and over")
		}
		return fmt.Errorf("the connection went away: %w", context.Canceled)
	}
	if _, ok := v.At(1, 2, 3); ok {
		t.Error("a sample was read of a source that gives none")
	}
	if _, ok := v.At(1, 2, 3); ok || src.reads.Load() != 1 {
		t.Errorf("%d reads of a brick that failed, want 1", src.reads.Load())
	}
	_, _, f := volumeFrame(t, v, VolumeStyle{}, DefaultCamera().Fit(held.Bounds(), 1), 16, 16)
	if _, err := NewSoftwareRenderer().Render(f); !errors.Is(err, context.Canceled) {
		t.Errorf("a picture of a source that cancels itself: %v, want its error", err)
	}
	src.fail = nil
	if _, err := NewSoftwareRenderer().Render(f); err != nil {
		t.Errorf("a picture once the source works: %v", err)
	}
}

// Bricks left out, as a GPU renderer leaves out those it does not hold, add
// nothing: a ray through only them is empty, and a maximum is taken of what
// remains.
func TestVolumeAbsentBricksAddNothing(t *testing.T) {
	size := [3]int{65, 8, 8}
	data := make([]uint8, size[0]*size[1]*size[2])
	for i := range data {
		if i%size[0] < 32 {
			data[i] = 200
		} else {
			data[i] = 100
		}
	}
	v := newTestVolume(t, VolumeGrid{Size: size, Uint8: data})
	camera := lookAlong(nt3dmath.Vec3{X: -10, Y: 3.5, Z: 3.5}, nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{Y: 1}, 2, 100)
	_, _, f := volumeFrame(t, v, VolumeStyle{Range: [2]float32{0, 255}}, camera, 8, 8)
	cast := func(absent []bool) [4]float32 {
		c, ok := newVolumeCaster(&f, &f.Draws[0], 8, 8)
		if !ok {
			t.Fatal("no caster")
		}
		c.absent, c.bricked = absent, true
		return c.cast(4, 4, noDepth)
	}
	if got := cast([]bool{false, false}); !near32(got[3], 200./255, 1e-3) {
		t.Fatalf("with every brick, the maximum's opacity is %v, want %v", got[3], 200./255)
	}
	if got := cast([]bool{true, false}); !near32(got[3], 100./255, 1e-3) {
		t.Fatalf("without the brighter brick, the opacity is %v, want %v", got[3], 100./255)
	}
	if got := cast([]bool{true, true}); got != ([4]float32{}) {
		t.Fatalf("with no brick, the ray adds %v", got)
	}
}
