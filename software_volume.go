// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"runtime"
	"sync"
)

// drawVolume ray marches a frame's volume draw over what the target holds:
// each pixel's ray stops at the depth buffer's surface, so the volume lies
// in front of, behind and around opaque geometry as it should, and what it
// leaves of the pixel shows through. It writes no depth. Rows are cast on
// several goroutines, each pixel being its own.
//
// A volume with a VolumeSource reads the bricks its rays pass through, and
// waits for them; the picture is without a brick whose read fails, and the
// renderer returns the error (see volumeSourceError).
func (dst *softwareTarget) drawVolume(f *Frame, d *Draw) {
	c, ok := newVolumeCasterAt(f, d, dst.width, dst.height, dst.scale)
	if !ok {
		return
	}
	x0, y0, x1, y1 := c.screenRect(f.Matrix.Mul(d.world()))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	dst.accumulate()
	workers := min(runtime.GOMAXPROCS(0), 8, y1-y0)
	memos := make([]brickMemo, max(workers, 1))
	rows := func(first, step int, m *brickMemo) {
		for y := first; y < y1; y += step {
			for x := x0; x < x1; x++ {
				i := y*dst.width + x
				rgba := c.castWith(m, float32(x)+.5, float32(y)+.5, dst.depth[i])
				if rgba == ([4]float32{}) {
					continue
				}
				off, a := i*4, dst.acc[i*3:i*3+3]
				for k := range 3 {
					a[k] = rgba[k]*255 + a[k]*(1-rgba[3])
					dst.img.Pix[off+k] = dst.toPixel(a[k])
				}
			}
		}
	}
	if workers < 2 {
		rows(y0, 1, &memos[0])
		return
	}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows(y0+w, workers, &memos[w])
		}()
	}
	wg.Wait()
}

// retryVolumeSources has the frame's volumes try again the reads of their
// sources that failed, before a picture that waits for them.
func retryVolumeSources(f *Frame) {
	for i := range f.Draws {
		if v := f.Draws[i].Geometry.Volume; v != nil && v.source != nil {
			v.cache.retry()
		}
	}
}

// volumeSourceError is the error of a read that a volume of the frame could
// not make of its source, if there is one.
func volumeSourceError(f *Frame) error {
	for i := range f.Draws {
		if v := f.Draws[i].Geometry.Volume; v != nil && v.source != nil {
			if err := v.cache.failure(); err != nil {
				return fmt.Errorf("nt3d: reading a volume's source: %w", err)
			}
		}
	}
	return nil
}
