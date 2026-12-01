// Copyright (c) 2026 Neomantra Corp.

// Command video draws a moving picture on a screen in a scene: each frame
// the picture's current frame is put into a texture on the app's device,
// which nt3d samples in place (NewExternalTexture). It runs on the host
// module (nimbleterminal.dev/nt3d/host).
//
// Built for the browser (GOOS=js GOARCH=wasm) the picture is a page's video
// element, copied on the GPU with wgpu's Queue.CopyExternalImageToTexture:
// the device's camera with ?camera in the address, a video file with
// ?video=URL, and otherwise a stream the page animates itself. The frame
// never passes through WebAssembly memory. In a native window, where there
// is no video element, the picture is a pattern the app paints and uploads.
//
// A drag turns the camera about the screen and a pinch or the wheel moves
// it nearer or farther. The page (web/) shows what happens over the canvas
// and posts it to the server that served it (cmd/nt3d-serve).
package main

import (
	"flag"
	"image"
	"image/color"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"nimbleterminal.dev/nt3d"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
)

// picture is where the frames come from: a page's video element, or a
// window's painted pattern.
type picture interface {
	// size is the picture's size in pixels now; zero while it has none. A
	// phone's camera changes shape when the phone is turned.
	size() (width, height int)
	// copyTo puts the picture's current frame into tex, which is its size.
	copyTo(q *wgpu.Queue, tex *wgpu.Texture) error
}

// target is the texture the picture is copied into, and what draws it.
type target struct {
	width, height int
	tex           *wgpu.Texture
	view          *wgpu.TextureView
	retiredAt     int // The frames drawn when it was replaced.
}

func (t *target) release() {
	if t.view != nil {
		t.view.Release()
	}
	if t.tex != nil {
		t.tex.Release()
	}
}

func main() {
	maxFrames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()
	pic, err := openPicture()
	if err != nil {
		fail(err)
		return
	}
	var (
		host    *nt3dhost.Host
		session *nt3d.GPUSession
		scene   = nt3d.NewScene()
		node    nt3d.NodeID
		placed  bool
		cur     target
		retired []target // Replaced; released once the frames that drew them are submitted.
		frames  int
		refused int
		held    bool
		seconds float64
		turned  float64 // Degrees the hand has added.
	)
	camera := nt3d.DefaultCamera()
	camera.Elevation, camera.Distance = 8, 7 // Far enough for a screen two units wide on an upright phone.
	look := nt3d.DefaultLook()
	look.Background = color.RGBA{20, 22, 28, 255} // The page's own color.
	scene.SetLook(look)

	// resize makes the texture the picture's size, and the screen its shape.
	resize := func(width, height int) error {
		dev := host.Device()
		tex, err := dev.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "video frame",
			Size:          wgpu.Extent3D{Width: uint32(width), Height: uint32(height), DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     wgpu.TextureDimension2D,
			// sRGB, so nt3d samples it in place. A copy from a video needs
			// the texture to be a render attachment as well as a copy's
			// destination: the browser draws the frame into it.
			Format: gputypes.TextureFormatRGBA8UnormSrgb,
			Usage:  wgpu.TextureUsageCopyDst | wgpu.TextureUsageRenderAttachment | wgpu.TextureUsageTextureBinding,
		})
		if err != nil {
			return err
		}
		next := target{width: width, height: height, tex: tex}
		if next.view, err = dev.CreateTextureView(tex, nil); err != nil {
			next.release()
			return err
		}
		texture, err := nt3d.NewExternalTexture(next.view, gputypes.TextureFormatRGBA8UnormSrgb, image.NewNRGBA(image.Rect(0, 0, 2, 2)))
		if err != nil {
			next.release()
			return err
		}
		g := screen(width, height, texture)
		if placed {
			err = scene.SetNodeGeometry(node, g)
		} else {
			node, err = scene.SetGeometry("screen", g)
		}
		if err != nil {
			next.release()
			return err
		}
		if placed {
			cur.retiredAt = frames
			retired = append(retired, cur)
		}
		cur, placed = next, true
		note("texture", [2]int{width, height})
		return nil
	}

	err = nt3dhost.Run(nt3dhost.App{
		Setup: func(h *nt3dhost.Host) error {
			host = h
			var err error
			session, err = nt3d.NewGPUSession(h.Device())
			return err
		},
		Frame: func(f *nt3dhost.Frame) error {
			seconds += f.Step.Seconds()
			if width, height := pic.size(); width > 0 && height > 0 {
				if width != cur.width || height != cur.height {
					if err := resize(width, height); err != nil {
						return err
					}
				}
				// A video with no frame to give yet refuses the copy: count
				// it and draw what the texture holds.
				if err := pic.copyTo(host.Device().Queue(), cur.tex); err != nil {
					refused++
					note("refused", refused)
					note("lastRefusal", err.Error())
				}
			}
			if !held {
				camera.Azimuth = -90 + turned + 25*math.Sin(seconds*0.5)
			}
			frame, err := scene.Frame(camera, f.Size.Width, f.Size.Height)
			if err != nil {
				return err
			}
			if err := session.Encode(frame, f.Encoder, nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height}); err != nil {
				return err
			}
			frames++
			note("frames", frames)
			if *maxFrames > 0 && frames >= *maxFrames {
				host.Stop()
			}
			return nil
		},
		// A replaced texture was last drawn by the frame before the one
		// that replaced it, so once that later frame is submitted nothing
		// still to be submitted uses it.
		Submitted: func() {
			kept := retired[:0]
			for _, t := range retired {
				if frames > t.retiredAt {
					t.release()
				} else {
					kept = append(kept, t)
				}
			}
			retired = kept
		},
		Gesture: func(g nt3dhost.Gesture) {
			switch g.Type {
			case nt3dgesture.DragStart:
				held = true
			case nt3dgesture.Drag:
				camera.Azimuth -= g.DX * 0.4
				camera.Elevation = min(max(camera.Elevation+g.DY*0.4, -60), 80)
			case nt3dgesture.DragEnd:
				held = false
				turned = camera.Azimuth + 90 - 25*math.Sin(seconds*0.5)
			case nt3dgesture.Pinch:
				camera.Distance = min(max(camera.Distance/g.Scale, 1.5), 30)
			}
		},
	}, nt3dhost.Options{Title: "nt3d video", Width: 960, Height: 640, Canvas: "#out"})
	if session != nil {
		_ = session.Close()
	}
	for _, t := range retired {
		t.release()
	}
	cur.release()
	if err != nil {
		note("stopped", err.Error()) // The host has already written it over the page.
	}
}
