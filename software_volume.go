// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"runtime"
	"sync"
)

// drawVolume ray marches a frame's volume draw over what the target holds:
// each pixel's ray stops at the depth buffer's surface, so the volume lies
// in front of, behind and around opaque geometry as it should, and what it
// leaves of the pixel shows through. It writes no depth. Rows are cast on
// several goroutines, each pixel being its own.
func (dst *softwareTarget) drawVolume(f *Frame, d *Draw) {
	c, ok := newVolumeCaster(f, d, dst.width, dst.height)
	if !ok {
		return
	}
	x0, y0, x1, y1 := c.screenRect(f.Matrix.Mul(d.world()))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	dst.accumulate()
	rows := func(first, step int) {
		for y := first; y < y1; y += step {
			for x := x0; x < x1; x++ {
				i := y*dst.width + x
				rgba := c.cast(float32(x)+.5, float32(y)+.5, dst.depth[i])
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
	workers := min(runtime.GOMAXPROCS(0), 8, y1-y0)
	if workers < 2 {
		rows(y0, 1)
		return
	}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows(y0+w, workers)
		}()
	}
	wg.Wait()
}
