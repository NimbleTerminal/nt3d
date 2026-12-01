// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import (
	"log"
	"time"

	"github.com/gogpu/wgpu"
)

// painted is the picture a window shows, where there is no video element:
// a pattern the app paints and uploads each frame.
type painted struct {
	began time.Time
	pix   []byte
}

const paintedWidth, paintedHeight = 320, 240

func openPicture() (picture, error) {
	return &painted{began: time.Now(), pix: make([]byte, paintedWidth*paintedHeight*4)}, nil
}

func (p *painted) size() (int, int) { return paintedWidth, paintedHeight }

func (p *painted) copyTo(q *wgpu.Queue, tex *wgpu.Texture) error {
	pattern(p.pix, paintedWidth, paintedHeight, time.Since(p.began).Seconds())
	return q.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex},
		p.pix,
		&wgpu.ImageDataLayout{BytesPerRow: paintedWidth * 4, RowsPerImage: paintedHeight},
		&wgpu.Extent3D{Width: paintedWidth, Height: paintedHeight, DepthOrArrayLayers: 1},
	)
}

// note records one thing the app observed. Only the browser build has a
// page to tell; the frame count would only fill a terminal.
func note(key string, value any) {
	if key != "frames" {
		log.Printf("%s: %v", key, value)
	}
}

func fail(err error) { log.Printf("nt3d video: %v", err) }
