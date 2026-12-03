// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"context"
	"errors"
	"fmt"
	"image"

	"github.com/gogpu/gpucontext"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	gpuimage "nimbleterminal.dev/ntgpuimage"
)

// GPUTarget describes a caller-owned render target view that a GPUSession
// resolves a Frame into.
type GPUTarget struct {
	// Color is the destination texture view for the final resolve pass.
	Color *wgpu.TextureView
	// Format is the texture format of Color (RGBA8Unorm, RGBA8UnormSrgb,
	// BGRA8Unorm, BGRA8UnormSrgb, or RGBA16Float).
	Format gputypes.TextureFormat
	// Width and Height are the pixel dimensions of Color. When Viewport is
	// zero, they must match Frame.Width and Frame.Height.
	Width, Height int
	// Viewport is an optional sub-rectangle of Color, in pixel coordinates
	// within (0, 0)-(Width, Height), to resolve the Frame into. When zero,
	// the Frame resolves into the full (0, 0)-(Width, Height) bounds of
	// Color. When non-zero, Viewport must lie within (0, 0)-(Width, Height)
	// and its dimensions (Viewport.Dx(), Viewport.Dy()) must match
	// Frame.Width and Frame.Height.
	Viewport image.Rectangle
	// Load preserves existing pixels in the resolved region of Color and
	// alpha-composites the resolved scene over them when true; otherwise the
	// resolve pass overwrites the resolved region. Pixels outside a
	// sub-rectangle Viewport are always preserved.
	Load bool
}

// GPUSession renders Frames into caller-supplied targets on a host-owned
// WebGPU device, retaining uploaded geometry, textures, and pipelines across
// frames without owning a swapchain or reading pixels back to the CPU.
// Calls are serialized; Close releases NT3D's GPU resources while leaving the
// caller's Device open.
type GPUSession struct {
	dev   *wgpu.Device
	g     gpuRenderer
	picks gpuPicker // GPU picking (pick_gpu.go).
}

// NewGPUSession creates a GPU rendering session on a caller-owned device.
func NewGPUSession(dev *wgpu.Device) (*GPUSession, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrGPUUnavailable)
	}
	r, err := gpuimage.NewFromDevice(dev, gpuimage.Options{Label: "nt3d"})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	s := &GPUSession{dev: dev}
	s.g.r = r
	s.g.session = true
	if err := s.g.setupDevice(dev); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	return s, nil
}

// NewGPUSessionFromProvider creates a GPU rendering session from a
// gpucontext.DeviceProvider (such as gogpu.App.GPUContextProvider()).
func NewGPUSessionFromProvider(provider gpucontext.DeviceProvider) (*GPUSession, error) {
	if provider == nil {
		return nil, fmt.Errorf("%w: nil device provider", ErrGPUUnavailable)
	}
	dev := provider.Device()
	if dev.IsNil() {
		return nil, fmt.Errorf("%w: nil device handle", ErrGPUUnavailable)
	}
	return NewGPUSession(wgpu.DeviceFromHandle(dev))
}

// NewView creates a secondary GPU rendering session on the same device that
// shares compiled pipelines, bind group layouts, shaders, and uploaded
// geometry, splat, and texture caches with s while maintaining its own
// per-view uniforms, instance transforms, depth sort buffers, shadow maps, and
// supersampling target. Either session may continue rendering after the other
// is closed; shared device resources are released when the last view closes.
func (s *GPUSession) NewView() (*GPUSession, error) {
	s.g.mu.Lock()
	if s.g.closed || s.dev == nil {
		s.g.mu.Unlock()
		return nil, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	dev := s.dev
	r, err := gpuimage.NewFromDevice(dev, gpuimage.Options{Label: "nt3d"})
	if err != nil {
		s.g.mu.Unlock()
		return nil, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	v := &GPUSession{dev: dev}
	v.g.r = r
	v.g.session = true
	err = v.g.setupView(dev, &s.g)
	s.g.mu.Unlock()
	if err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	return v, nil
}

// BindingLimit returns the bytes one storage binding on the session's device
// holds, at most MaxBindingLimit; see SetBindingLimit.
func (s *GPUSession) BindingLimit() (int, error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	return min(s.g.deviceLimit, MaxBindingLimit), nil
}

// SetReleaseCPU controls whether s (and views created from s with NewView)
// releases scene-owned CPU geometry slices and texture pixel/mip chains once
// GPU upload succeeds in Encode, Render, Upload, Warm, or RenderToImage.
//
// Set Geometry.KeepCPU or Texture.SetKeepCPU on assets that must remain
// available to Scene.Pick / Scene.TryPick or software rendering. Unuploaded
// hidden or off-screen nodes keep their CPU data until uploaded. Any later
// operation that requires released CPU data returns an error wrapping
// ErrCPUReleased naming the node.
func (s *GPUSession) SetReleaseCPU(release bool) {
	if s == nil {
		return
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	if sh != nil {
		sh.releaseCPU.Store(release)
	}
}

// ReleaseCPU reports whether s releases scene CPU copies after GPU upload.
func (s *GPUSession) ReleaseCPU() bool {
	if s == nil {
		return false
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	return sh != nil && sh.releaseCPU.Load()
}

// ReleasedCPUBytes returns the cumulative CPU geometry and texture byte count
// released by s and any views sharing s via NewView.
func (s *GPUSession) ReleasedCPUBytes() int64 {
	if s == nil {
		return 0
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	if sh == nil {
		return 0
	}
	return sh.releasedCPUBytes.Load()
}

// Encode uploads any changed scene resources and records the frame's compute,
// shadow, scene, and resolve passes into enc, resolving the final image into
// target, then the pick pass for the GPU picks queued for target
// (RequestPick). The caller finishes and submits enc, then marks it with
// MarkSubmitted when it extracted picks.
func (s *GPUSession) Encode(f Frame, enc *wgpu.CommandEncoder, target GPUTarget) error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if enc == nil {
		return errors.New("nt3d: nil GPU command encoder")
	}
	drawn, err := validateFrameDrawn(f, s.g.drawnScratch[:0])
	if err != nil {
		return err
	}
	s.g.drawnScratch = drawn
	if err := validateTarget(f, target); err != nil {
		return err
	}
	s.picks.retake()
	if err := s.g.encodeWithDrawn(s.dev, enc, f, target, drawn); err != nil {
		return err
	}
	return s.encodePicks(enc, f, target)
}

// Render encodes f into target on a fresh command encoder and submits the
// command buffer to the session's device queue.
func (s *GPUSession) Render(f Frame, target GPUTarget) error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	drawn, err := validateFrameDrawn(f, s.g.drawnScratch[:0])
	if err != nil {
		return err
	}
	s.g.drawnScratch = drawn
	if err := validateTarget(f, target); err != nil {
		return err
	}
	enc, err := s.dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "nt3d session"})
	if err != nil {
		return err
	}
	s.picks.retake()
	if err := s.g.encodeWithDrawn(s.dev, enc, f, target, drawn); err != nil {
		enc.DiscardEncoding()
		return err
	}
	if err := s.encodePicks(enc, f, target); err != nil {
		enc.DiscardEncoding()
		return err
	}
	cmd, err := enc.Finish()
	if err != nil {
		return err
	}
	if _, err := s.dev.Queue().Submit(cmd); err != nil {
		cmd.Release()
		return err
	}
	s.dev.Poll(wgpu.PollWait)
	s.dev.FreeCommandBuffer(cmd)
	return s.picks.submitted()
}

// Upload uploads GPU geometry buffers, textures, and material bind groups for
// draws in f (such as one produced by Scene.UploadFrame), including hidden and
// off-screen draws, without allocating a render target or encoding a render
// pass. Views created with s.NewView share the uploaded geometry and textures.
//
// When budgetBytes <= 0, every unuploaded item in f is uploaded in one call.
// When budgetBytes > 0, Upload stops after uploading at least budgetBytes of
// new GPU data and returns the bytes uploaded in this call together with the
// number of items in f that still need uploading; pass the same Frame again on
// subsequent frames until remaining reaches 0.
func (s *GPUSession) Upload(f Frame, budgetBytes int64) (uploadedBytes int64, remaining int, err error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return 0, 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if _, err := validateFrameDrawn(f, s.g.drawnScratch[:0]); err != nil {
		return 0, 0, err
	}
	return s.g.uploadFrame(s.dev, f, budgetBytes)
}

// Warm draws f into a target of the session's own and throws the picture
// away, so that everything f needs exists before a frame that is shown needs
// it: the pipelines it draws with, compiled, and its geometry and textures,
// uploaded. A session makes each pipeline when a frame first draws with it,
// and a browser compiles pipelines before it shows another frame, which on a
// phone takes seconds; Warm spends that time when the host chooses, behind a
// loading screen say, and not in the first frame or in the frame that first
// shows a new kind of thing.
//
// What is made depends on what f holds and on its Look, not on its size: a
// small frame of the scene warms as much as a large one. format is the
// format of the target later frames resolve into (GPUTarget.Format), whose
// resolve pipeline is made too; zero is RGBA8Unorm. A kind of geometry f
// does not hold stays unmade until a frame draws it.
//
// Warm submits its own command buffer, like Render, and extracts no picks.
func (s *GPUSession) Warm(f Frame, format gputypes.TextureFormat) error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if err := validateFrame(f); err != nil {
		return err
	}
	if format == gputypes.TextureFormatUndefined {
		format = gputypes.TextureFormatRGBA8Unorm
	}
	tex, err := s.dev.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "nt3d warm",
		Size:          wgpu.Extent3D{Width: uint32(f.Width), Height: uint32(f.Height), DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        format,
		Usage:         wgpu.TextureUsageRenderAttachment,
	})
	if err != nil {
		return err
	}
	defer tex.Release()
	view, err := s.dev.CreateTextureView(tex, nil)
	if err != nil {
		return err
	}
	defer view.Release()
	enc, err := s.dev.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "nt3d warm"})
	if err != nil {
		return err
	}
	s.g.warming = true
	err = s.g.encode(s.dev, enc, f, GPUTarget{Color: view, Format: format, Width: f.Width, Height: f.Height})
	s.g.warming = false
	if err != nil {
		enc.DiscardEncoding()
		return err
	}
	cmd, err := enc.Finish()
	if err != nil {
		return err
	}
	if _, err := s.dev.Queue().Submit(cmd); err != nil {
		cmd.Release()
		return err
	}
	s.dev.Poll(wgpu.PollWait)
	s.dev.FreeCommandBuffer(cmd)
	return nil
}

// Close releases all GPU buffers, textures, bind groups, and pipelines
// retained by the session. Close is idempotent and does not close the caller's
// Device.
func (s *GPUSession) Close() error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	s.g.closed = true
	if s.dev == nil {
		return nil
	}
	s.picks.close(s.dev)
	s.g.releaseResources()
	var err error
	if s.g.r != nil {
		err = s.g.r.Close()
		s.g.r = nil
	}
	s.dev = nil
	return err
}

// RenderToImage encodes and renders f into an internal offscreen target on the
// session's device and reads the resolved RGBA8 pixels back into an
// *image.NRGBA, reusing all geometry, splat, texture, and pipeline caches held
// by the session.
func (s *GPUSession) RenderToImage(f Frame) (*image.NRGBA, error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return nil, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if err := validateFrame(f); err != nil {
		return nil, err
	}
	if w, h := s.g.r.Size(); w != f.Width || h != f.Height {
		if err := s.g.r.Resize(f.Width, f.Height); err != nil {
			return nil, err
		}
	}
	img, _, err := s.g.r.Render(context.Background(), func(frame *gpuimage.Frame) error {
		return s.g.encode(frame.Device, frame.Encoder, f, GPUTarget{
			Color:  frame.Color,
			Format: gputypes.TextureFormatRGBA8Unorm,
			Width:  f.Width,
			Height: f.Height,
		})
	})
	return img, err
}

// RenderToImageInto encodes and renders f into an internal offscreen target on
// the session's device and reads the resolved RGBA8 pixels back into dst,
// avoiding a per-frame image allocation during multi-frame captures.
func (s *GPUSession) RenderToImageInto(f Frame, dst *image.NRGBA) error {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if err := validateFrame(f); err != nil {
		return err
	}
	if dst == nil {
		return fmt.Errorf("nt3d: nil destination image")
	}
	if dst.Bounds().Dx() != f.Width || dst.Bounds().Dy() != f.Height {
		return fmt.Errorf("nt3d: destination image size %dx%d does not match frame size %dx%d",
			dst.Bounds().Dx(), dst.Bounds().Dy(), f.Width, f.Height)
	}
	if w, h := s.g.r.Size(); w != f.Width || h != f.Height {
		if err := s.g.r.Resize(f.Width, f.Height); err != nil {
			return err
		}
	}
	if _, err := s.g.r.RenderToTexture(context.Background(), func(frame *gpuimage.Frame) error {
		return s.g.encode(frame.Device, frame.Encoder, f, GPUTarget{
			Color:  frame.Color,
			Format: gputypes.TextureFormatRGBA8Unorm,
			Width:  f.Width,
			Height: f.Height,
		})
	}); err != nil {
		return err
	}
	_, err := s.g.r.ReadPixelsInto(context.Background(), dst)
	return err
}
