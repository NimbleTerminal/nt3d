// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"github.com/gogpu/gpucontext"
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	gpuimage "nimbleterminal.dev/ntgpuimage"
)

// GPUUploadStats counts GPU geometry and texture uploads performed by a
// GPUSession (and views created from it with NewView), separating uploads
// triggered during frame rendering (Encode, Render, RenderToImage,
// RenderToImageInto) from ahead-of-time staging calls (Upload, Warm,
// UploadTexture, UploadSharedGeometry).
type GPUUploadStats struct {
	// EncodeBytes, EncodeGeometries, and EncodeTextures count GPU uploads
	// performed lazily while rendering frames.
	EncodeBytes      int64
	EncodeGeometries int64
	EncodeTextures   int64
	// UploadBytes, UploadGeometries, and UploadTextures count GPU uploads
	// performed ahead of time by Upload, Warm, UploadTexture, and
	// UploadSharedGeometry.
	UploadBytes      int64
	UploadGeometries int64
	UploadTextures   int64
	// DeferredGPUTextures counts procedural shader or external GPU texture slots
	// encountered during Upload that cannot be bound until a frame prepares or
	// renders them.
	DeferredGPUTextures int64
	// UploadDuration is the cumulative CPU wall time spent in ahead-of-time
	// uploads that transferred > 0 bytes, allowing callers to compute the
	// device's observed upload rate (float64(UploadBytes)/UploadDuration.Seconds()).
	UploadDuration time.Duration
	// SkippedReleasedCPU counts draws skipped when SetSkipReleasedCPU(true) is
	// enabled and a draw required CPU data already released by another session.
	SkippedReleasedCPU int64
}

type gpuTimingStage uint8

const (
	gpuStageCompute gpuTimingStage = iota
	gpuStageShadow
	gpuStageScene
	gpuStagePost
)

// GPUPassTimes reports median GPU execution durations across recent completed
// frames for GPUSession's major pass groups when SetGPUTiming(true) is enabled
// on a device supporting gputypes.FeatureTimestampQuery. All fields are zero
// when GPU timing is disabled, unsupported by the backend (such as Metal or
// WebAssembly today), or before the first timed frame finishes readback.
type GPUPassTimes struct {
	Compute time.Duration
	Shadow  time.Duration
	Scene   time.Duration
	Post    time.Duration
	Total   time.Duration
}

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
//
// Views may be used from different goroutines, but on Metal no two of them
// should wait for the device at once, as RenderToImage does: gogpu/wgpu can
// then stop for good.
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
// Geometry slices are the scene's, which lets go of them on its own goroutine
// when it next makes a frame or an upload frame, or reports HeldCPUBytes; a
// Frame made earlier holds them for as long as it is kept.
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

// SetSkipReleasedCPU controls whether s (and views sharing s via NewView)
// skips individual draws whose CPU data was already released elsewhere instead
// of failing Encode or Upload with ErrCPUReleased. The default is false (strict
// error). Skipped draws increment GPUUploadStats.SkippedReleasedCPU.
func (s *GPUSession) SetSkipReleasedCPU(skip bool) {
	if s == nil {
		return
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	if sh != nil {
		sh.skipReleasedCPU.Store(skip)
	}
}

// SkipReleasedCPU reports whether s skips draws that fail with ErrCPUReleased.
func (s *GPUSession) SkipReleasedCPU() bool {
	if s == nil {
		return false
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	return sh != nil && sh.skipReleasedCPU.Load()
}

// HasGPUTiming reports whether s's device offers GPU pass timestamp queries
// (gputypes.FeatureTimestampQuery).
func (s *GPUSession) HasGPUTiming() bool {
	if s == nil {
		return false
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return false
	}
	return deviceSupportsGPUTiming(s.dev)
}

// SetGPUTiming enables or disables automatic per-stage GPU timestamp queries on
// s. When s.HasGPUTiming() is false, enabling GPU timing is a safe no-op and
// GPUTimes returns zero durations.
func (s *GPUSession) SetGPUTiming(enabled bool) error {
	if s == nil {
		return nil
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	if !enabled {
		s.g.gpuTimer.close()
		return nil
	}
	return s.g.gpuTimer.enable(s.dev)
}

// GPUTimes returns the running median GPU execution durations for s's pass
// groups when SetGPUTiming(true) is active and HasGPUTiming() is true.
func (s *GPUSession) GPUTimes() GPUPassTimes {
	if s == nil {
		return GPUPassTimes{}
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return GPUPassTimes{}
	}
	return s.g.gpuTimer.times(s.dev)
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
	s.g.gpuTimer.retake()
	if err := s.g.encodeWithDrawn(s.dev, enc, f, target, drawn); err != nil {
		return err
	}
	if err := s.encodePicks(enc, f, target); err != nil {
		return err
	}
	s.g.gpuTimer.resolve(s.dev, enc)
	return nil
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
	s.g.gpuTimer.retake()
	if err := s.g.encodeWithDrawn(s.dev, enc, f, target, drawn); err != nil {
		enc.DiscardEncoding()
		return err
	}
	if err := s.encodePicks(enc, f, target); err != nil {
		enc.DiscardEncoding()
		return err
	}
	s.g.gpuTimer.resolve(s.dev, enc)
	cmd, err := enc.Finish()
	if err != nil {
		return err
	}
	if _, err := s.dev.Queue().Submit(cmd); err != nil {
		cmd.Release()
		return err
	}
	s.g.gpuTimer.markSubmitted()
	s.dev.Poll(wgpu.PollWait)
	s.dev.FreeCommandBuffer(cmd)
	s.g.gpuTimer.times(s.dev)
	return s.picks.submitted()
}

// LastFrameStats returns the FrameStats of the most recent frame encoded by s
// (via Encode, Render, or RenderToImage), reusing the culling and splat-budget
// pass already performed during encoding with zero per-frame allocations.
func (s *GPUSession) LastFrameStats() FrameStats {
	if s == nil {
		return FrameStats{}
	}
	s.g.mu.Lock()
	st := s.g.lastStats
	s.g.mu.Unlock()
	return st
}

// UploadStats returns cumulative GPU geometry and texture upload counters for s
// and views sharing s via NewView, split between frame rendering (Encode) and
// ahead-of-time staging (Upload, Warm, UploadTexture, UploadSharedGeometry).
func (s *GPUSession) UploadStats() GPUUploadStats {
	if s == nil {
		return GPUUploadStats{}
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	return sh.uploadStats()
}

// ResetUploadStats zeroes the session's cumulative UploadStats counters so an
// application or test can assert zero uploads over a subsequent run.
func (s *GPUSession) ResetUploadStats() {
	if s == nil {
		return
	}
	s.g.mu.Lock()
	sh := s.g.shared
	s.g.mu.Unlock()
	sh.resetUploadStats()
}

// SetVolumeBudget sets what the session's device spends on volumes: the
// texture memory one volume may take, and how much of a volume's bricks a
// frame uploads. It holds for every view of the device, from the next
// frame that draws a volume; a volume the device already holds otherwise
// than the new budget would is then uploaded again. See VolumeBudget.
func (s *GPUSession) SetVolumeBudget(b VolumeBudget) {
	if s == nil {
		return
	}
	s.g.mu.Lock()
	s.g.setVolumeBudget(b)
	s.g.mu.Unlock()
}

// VolumeResidency reports what the session's device holds of a volume, as of
// the last frame that drew it, and whether it holds anything of it. A frame
// draws a volume from the bricks it has, so a picture may be incomplete
// while bricks are still arriving: draw again until Complete, or stage them
// all first with Upload.
func (s *GPUSession) VolumeResidency(v *Volume) (VolumeResidency, bool) {
	if s == nil {
		return VolumeResidency{}, false
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	return s.g.volumeResidency(v)
}

// UploadRemaining reports the estimated GPU bytes and item count in f that have
// not yet been uploaded to s (or views sharing s via NewView), without
// uploading, evicting, or mutating any GPU state. An item whose outline's
// crease edges are yet to be made is counted, and the edges' bytes are not:
// they are known once the edges are found, which Upload does.
func (s *GPUSession) UploadRemaining(f Frame) (remainingBytes int64, remainingItems int, err error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return 0, 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	var valErr error
	s.g.drawnScratch, valErr = validateFrameDrawn(f, s.g.drawnScratch[:0])
	if valErr != nil {
		return 0, 0, valErr
	}
	return s.g.uploadRemaining(f)
}

// UploadTexture uploads tex onto the GPU ahead of time without requiring a
// scene node and pins it on s (shared across NewView sessions) so scene
// evictions never drop it until ReleaseTexture(tex) is called or the last view
// of s closes. When s.ReleaseCPU() is enabled and !tex.KeepCPU(), tex's CPU
// pixel copy is released once uploaded.
func (s *GPUSession) UploadTexture(tex *Texture) (uploadedBytes int64, err error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	return s.g.uploadPinnedTexture(s.dev, tex)
}

// ReleaseTexture removes the pin placed by UploadTexture(tex). If no Scene or
// manual frame still references tex on s, its GPU texture and bind groups are
// released immediately; otherwise it remains resident until those scenes retire
// it.
func (s *GPUSession) ReleaseTexture(tex *Texture) {
	if s == nil || tex == nil {
		return
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed {
		return
	}
	s.g.releasePinnedTexture(tex)
}

// UploadSharedGeometry uploads sg onto the GPU ahead of time without requiring
// a scene node and pins it on s (shared across NewView sessions) until
// ReleaseSharedGeometry(sg) is called or the last view of s closes. When
// s.ReleaseCPU() is enabled and !sg.KeepCPU(), sg's CPU mesh arrays are
// released once uploaded.
func (s *GPUSession) UploadSharedGeometry(sg *SharedGeometry) (uploadedBytes int64, err error) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed || s.dev == nil {
		return 0, fmt.Errorf("%w: session closed", ErrGPUUnavailable)
	}
	return s.g.uploadPinnedSharedGeometry(s.dev, sg)
}

// ReleaseSharedGeometry removes the pin placed by UploadSharedGeometry(sg),
// freeing its GPU buffers immediately if no Scene still references sg.
func (s *GPUSession) ReleaseSharedGeometry(sg *SharedGeometry) {
	if s == nil || sg == nil {
		return
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if s.g.closed {
		return
	}
	s.g.releasePinnedSharedGeometry(sg)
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
	var valErr error
	s.g.drawnScratch, valErr = validateFrameDrawn(f, s.g.drawnScratch[:0])
	if valErr != nil {
		return 0, 0, valErr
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
	s.g.stagingUpload = true
	t0 := time.Now()
	beforeBytes := s.g.shared.stageUploadBytes.Load()
	err = s.g.encode(s.dev, enc, f, GPUTarget{Color: view, Format: format, Width: f.Width, Height: f.Height})
	s.g.stagingUpload = false
	s.g.warming = false
	if s.g.shared.stageUploadBytes.Load() > beforeBytes {
		s.g.shared.stageUploadNanos.Add(max(1, time.Since(t0).Nanoseconds()))
	}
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
	s.g.gpuTimer.close()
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
	// A picture that is returned has every brick its volumes want.
	s.g.volumeWait = true
	defer func() { s.g.volumeWait = false }()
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
	s.g.volumeWait = true
	defer func() { s.g.volumeWait = false }()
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
