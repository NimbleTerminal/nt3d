// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

// Package nt3dwebxr renders WebXR views of an nt3d scene in the browser.
package nt3dwebxr

import (
	"errors"
	"image"
	"syscall/js"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
)

// Display draws each eye into its own WebGPU canvas. The WebXR presenter
// copies the canvas into Safari's XRWebGLLayer within the same frame.
type Display struct {
	instance *wgpu.Instance
	adapter  *wgpu.Adapter
	device   *wgpu.Device
	software nt3d.Renderer
	eyes     [2]eyeTarget
}

type eyeTarget struct {
	view            *nt3d.GPUSession
	canvas          js.Value
	surface         *wgpu.Surface
	context, pixels js.Value
	width, height   int
}

// Open requests WebGPU and creates two views sharing scene data. Call from a
// Go goroutine that can yield to JS while the adapter and device are requested.
func Open() (*Display, error) {
	d, err := openGPU()
	if err == nil {
		return d, nil
	}
	js.Global().Get("console").Call("warn", "nt3d WebXR using software: "+err.Error())
	d = &Display{software: nt3d.NewSoftwareRenderer()}
	for i := range d.eyes {
		e := &d.eyes[i]
		e.canvas = js.Global().Get("document").Call("createElement", "canvas")
		e.context = e.canvas.Call("getContext", "2d")
		if !e.context.Truthy() {
			d.Close()
			return nil, errors.New("nt3d: a software canvas is unavailable")
		}
	}
	return d, nil
}

// Size selects render dimensions for one compositor viewport within the
// engine's frame budget and the active renderer's texture limit.
func (d *Display) Size(w, h int) (int, int) {
	if d.software != nil {
		return fitViewport(w, h, 256)
	}
	return fitViewport(w, h, int(d.device.Limits().MaxTextureDimension2D))
}

// Mode reports which renderer is drawing the eyes.
func (d *Display) Mode() nt3d.RenderMode {
	if d.software != nil {
		return nt3d.Software
	}
	return nt3d.WebGPU
}

func openGPU() (*Display, error) {
	d := new(Display)
	var err error
	d.instance, err = wgpu.CreateInstance(nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			d.Close()
		}
	}()
	d.adapter, err = d.instance.RequestAdapter(nil)
	if err != nil {
		return nil, err
	}
	d.device, err = d.adapter.RequestDevice(nil)
	if err != nil {
		return nil, err
	}
	for i := range d.eyes {
		e := &d.eyes[i]
		if i == 0 {
			e.view, err = nt3d.NewGPUSession(d.device)
		} else {
			e.view, err = d.eyes[0].view.NewView()
		}
		if err != nil {
			return nil, err
		}
		e.canvas = js.Global().Get("document").Call("createElement", "canvas")
		e.surface, err = d.instance.CreateSurfaceFromCanvas(e.canvas)
		if err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Render returns a canvas containing the frame for the specified XRView.eye.
func (d *Display) Render(eye string, f nt3d.Frame) (js.Value, error) {
	e := &d.eyes[0]
	switch eye {
	case "left", "none":
	case "right":
		e = &d.eyes[1]
	default:
		return js.Undefined(), errors.New("nt3d: unknown XR eye")
	}
	if d.software != nil {
		img, err := d.software.Render(f)
		if err != nil {
			return js.Undefined(), err
		}
		if e.width != f.Width || e.height != f.Height {
			e.canvas.Set("width", f.Width)
			e.canvas.Set("height", f.Height)
			e.pixels = e.context.Call("createImageData", f.Width, f.Height)
			e.width, e.height = f.Width, f.Height
		}
		js.CopyBytesToJS(e.pixels.Get("data"), img.(*image.RGBA).Pix)
		e.context.Call("putImageData", e.pixels, 0, 0)
		return e.canvas, nil
	}
	const format = gputypes.TextureFormatRGBA8Unorm
	if e.width != f.Width || e.height != f.Height {
		err := e.surface.Configure(d.device, &wgpu.SurfaceConfiguration{Width: uint32(f.Width), Height: uint32(f.Height), Format: format, Usage: gputypes.TextureUsageRenderAttachment, AlphaMode: gputypes.CompositeAlphaModeOpaque})
		if err != nil {
			return js.Undefined(), err
		}
		e.width, e.height = f.Width, f.Height
	}
	t, _, err := e.surface.GetCurrentTexture()
	if err != nil {
		return js.Undefined(), err
	}
	v, err := t.CreateView(nil)
	if err != nil {
		return js.Undefined(), err
	}
	defer v.Release()
	err = e.view.Render(f, nt3d.GPUTarget{Color: v, Width: f.Width, Height: f.Height, Format: format})
	return e.canvas, err
}

// Close releases render targets and their shared device.
func (d *Display) Close() {
	for i := range d.eyes {
		e := &d.eyes[i]
		if e.surface != nil {
			e.surface.Release()
		}
		if e.view != nil {
			e.view.Close()
		}
	}
	if d.software != nil {
		d.software.Close()
	}
	if d.device != nil {
		d.device.Release()
	}
	if d.adapter != nil {
		d.adapter.Release()
	}
	if d.instance != nil {
		d.instance.Release()
	}
	*d = Display{}
}
