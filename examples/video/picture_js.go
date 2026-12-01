// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package main

import (
	"errors"
	"syscall/js"

	"github.com/gogpu/wgpu"
)

// page is the object the page hands the app its video element through, and
// reads what the app observed from (web/video.js).
var page = js.Global().Get("nt3dVideo")

// video is a page's video element as a picture, or the canvas the page
// draws the video's frames into.
type video struct {
	element js.Value
	// The copy's descriptors, reused: a frame allocates none in Go.
	source wgpu.CopyExternalImageSourceInfo
	dest   wgpu.CopyExternalImageDestInfo
	extent wgpu.Extent3D
}

// openPicture takes what the page has started.
func openPicture() (picture, error) {
	if !page.Truthy() || !page.Get("video").Truthy() {
		return nil, errors.New("the page gave the app no video element")
	}
	v := &video{element: page.Get("video")}
	v.source.Source = v.element
	return v, nil
}

// size is the picture's size now: a video element's videoWidth and
// videoHeight, a canvas's width and height.
func (v *video) size() (int, int) {
	if w := v.element.Get("videoWidth"); w.Type() == js.TypeNumber {
		return w.Int(), v.element.Get("videoHeight").Int()
	}
	return v.element.Get("width").Int(), v.element.Get("height").Int()
}

// copyTo has the browser draw the video's current frame into tex, on the
// GPU. The error is the browser's when the video has no frame to give.
func (v *video) copyTo(q *wgpu.Queue, tex *wgpu.Texture) error {
	width, height := v.size()
	v.dest.Texture = tex
	v.extent = wgpu.Extent3D{Width: uint32(width), Height: uint32(height), DepthOrArrayLayers: 1}
	return q.CopyExternalImageToTexture(&v.source, &v.dest, &v.extent)
}

// note records one thing the app observed where the page can read it.
func note(key string, value any) {
	if !page.Truthy() {
		return
	}
	if size, ok := value.([2]int); ok {
		value = js.ValueOf([]any{size[0], size[1]})
	}
	page.Get("app").Set(key, value)
}

// fail shows the page why the app cannot go on.
func fail(err error) {
	if page.Truthy() {
		page.Call("fail", err.Error())
		return
	}
	js.Global().Get("console").Call("error", "nt3d video: "+err.Error())
}
