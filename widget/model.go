// Copyright (c) 2026 Neomantra Corp.

// Package nt3dwidget presents an nt3d scene through Bubble Tea and Kitty graphics.
package nt3dwidget

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone/v2"
	"image"
	"image/color"
	"image/draw"
	"nimbleterminal.dev/nt3d"
	picture "nimbleterminal.dev/ntpicture"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Frame aliases nt3d.Frame for frame decorators.
type Frame = nt3d.Frame

// RenderMode aliases nt3d.RenderMode.
type RenderMode = nt3d.RenderMode

// Render modes re-exported from nt3d.
const (
	WebGPU    = nt3d.WebGPU
	Software  = nt3d.Software
	Wireframe = nt3d.Wireframe
)

var nextID atomic.Uint64

// Model is a Bubble Tea component that renders and interacts with an nt3d Scene.
type Model struct {
	scene         *nt3d.Scene
	sceneRevision uint64
	camera        nt3d.Camera
	lighting      nt3d.Lighting
	lightingSet   bool
	// The settings the application gave the widget itself, which stand over
	// the scene's look; the rest are left as the scene's frame has them.
	backgroundSet, fogSet, effectsSet bool
	fog                               nt3d.Fog
	background                        color.RGBA
	renderer                          nt3d.Renderer
	decorate                          func(*nt3d.Frame)
	pic                               *picture.Picture
	session                           *picture.TerminalSession
	ownSession                        bool
	nextImageID                       func() (int, error)
	width, height                     int
	medium                            picture.KittyMedium
	kittyFormat                       picture.KittyFormat
	renderMode, requestedRenderMode   RenderMode
	id, seq, wake                     uint64
	started, busy, dirty, closed      bool
	forceGlyph                        bool
	disableDefaultKeyBindings         bool
	keys                              KeyMap
	nearest, farthest                 float64 // Zoom limits, or 0 for none.
	zoomStep                          float64 // Or 0 for a tenth.
	wire                              string
	zones                             *zone.Manager
	ownZones                          bool
	zoneID                            string
	drag, moved                       bool
	lastX, lastY                      int
	lastInput                         time.Time
	lastTick                          time.Time // The last auto-rotate tick, or zero.
	err                               error
	slow                              int
	shrink                            float64
	gpuFailure                        GPUFailure
	failed                            error // A reported GPU failure; rendering waits for a change.
	renderErr                         error // The last frame's, until a frame draws without one.
	supersample                       int
	msaa                              bool
	oit                               bool
	effects                           nt3d.PostProcess
	imageFilter                       func(*image.RGBA)
	shown                             []time.Time   // When frames were shown, over the last second.
	renderTime                        time.Duration // The last frame's render.
}

// Option configures a Model during New.
type Option func(*Model)

// GPUFailure says what the widget does when the GPU fails to render a frame.
// A GPU that cannot be used at all (nt3d.ErrGPUUnavailable: no adapter, or a
// failed setup) always falls back to software, as terminals without one must.
type GPUFailure int

const (
	// ReportGPUFailure, the default, stops drawing and reports the error: the
	// view says so, Failed returns it, and the parent receives RenderFailedMsg.
	// A GPU that ran out of memory for a scene would otherwise fall back to a
	// software rendering far slower than the user expects. Rendering resumes
	// when the scene changes or SetRenderMode is called, as after choosing
	// fewer parts or Software.
	ReportGPUFailure GPUFailure = iota
	// FallBackOnGPUFailure switches to software rendering for good.
	FallBackOnGPUFailure
)

// RenderFailedMsg reports a GPU failure under ReportGPUFailure.
type RenderFailedMsg struct {
	ID  uint64 // The widget's ID.
	Err error
}

// WithSupersample renders GPU frames at n times the size, 1..4, averaged
// down: smoother edges, thin strands, and cutouts, at a cost growing with
// n². Software frames are not supersampled, since their pacing already trades
// resolution for speed; Snapshot supersamples on every backend.
func WithSupersample(n int) Option {
	return func(m *Model) { m.supersample = max(0, min(nt3d.MaxSupersample, n)) }
}

// WithMSAA enables 4x hardware multisampling on GPU frames and snapshots.
// Software and wireframe modes ignore it.
func WithMSAA(enabled bool) Option {
	return func(m *Model) { m.msaa = enabled }
}

// WithOIT enables Weighted Blended Order-Independent Transparency for
// AlphaTransparent meshes on GPU and software frames and snapshots.
func WithOIT(enabled bool) Option {
	return func(m *Model) { m.oit = enabled }
}

// WithPostProcess sets the widget's own nt3d.PostProcess (SSAO, HDR bloom,
// exposure, tone mapping, and vignette), which stands over the scene's look.
// It is applied to rendered frames and snapshots before overlays and any
// WithImageFilter function.
func WithPostProcess(pp nt3d.PostProcess) Option {
	return func(m *Model) { m.effects, m.effectsSet = pp, true }
}

// WithImageFilter runs fn on each rendered image, GPU or software, before it
// is shown, and on snapshots: a blur, a dither, a readout drawn in Go. fn may
// change the pixels in place; it runs on the render goroutine, one frame at a
// time, so it must not touch state the update goroutine changes without
// synchronization. Wireframe text is not passed to it.
func WithImageFilter(fn func(*image.RGBA)) Option { return func(m *Model) { m.imageFilter = fn } }

// WithGPUFailure chooses what a GPU render failure does.
func WithGPUFailure(p GPUFailure) Option { return func(m *Model) { m.gpuFailure = p } }

// WithRenderMode sets the widget's initial render mode.
func WithRenderMode(mode nt3d.RenderMode) Option {
	return func(m *Model) {
		if mode <= nt3d.Wireframe {
			m.renderMode = mode
			m.requestedRenderMode = mode
		}
	}
}

// WithDefaultKeyBindings enables or disables the widget's built-in keyboard
// controls (enabled by default). Mouse orbit, zoom, and picking remain active.
func WithDefaultKeyBindings(enabled bool) Option {
	return func(m *Model) { m.disableDefaultKeyBindings = !enabled }
}

// WithZoomRange keeps the wheel and the zoom keys from bringing the camera
// nearer its target than nearest, or taking it farther than farthest, in world
// units of Camera.Distance. A limit that is not above zero is none. They limit
// what the user does and nothing else: a camera that WithCamera, SetCamera or
// Fit puts beyond them stays there, and can be zoomed back.
func WithZoomRange(nearest, farthest float64) Option {
	return func(m *Model) { m.nearest, m.farthest = max(nearest, 0), max(farthest, 0) }
}

// WithZoomStep sets how much of the camera's distance one notch of the wheel,
// or press of a zoom key, takes away, and a notch back restores: .1, a tenth,
// unless set. A step that is not between 0 and 1 is the usual one. A trackpad
// sends many notches to a swipe, so a small step is smoother there.
func WithZoomStep(step float64) Option {
	return func(m *Model) {
		m.zoomStep = 0
		if step > 0 && step < 1 {
			m.zoomStep = step
		}
	}
}

// WithRenderer transfers lifecycle ownership to the widget.
func WithRenderer(r nt3d.Renderer) Option { return func(m *Model) { m.renderer = r } }

// WithCamera sets the widget's initial camera. One that fails
// nt3d.Camera.Validate draws nothing, and Err reports it.
func WithCamera(c nt3d.Camera) Option { return func(m *Model) { m.camera = adopt(c) } }

// WithBackground sets the widget's initial opaque background color.
func WithBackground(c color.Color) Option {
	return func(m *Model) {
		m.background, m.backgroundSet = color.RGBAModel.Convert(c).(color.RGBA), true
		m.background.A = 255
	}
}

// WithTerminalSession shares discovery with other pictures on the same terminal.
// The caller owns the session and must close it after its widgets are disposed.
func WithTerminalSession(s *picture.TerminalSession) Option { return func(m *Model) { m.session = s } }

// WithImageIDAllocator shares a fresh-ID allocator with other image components.
func WithImageIDAllocator(next func() (int, error)) Option {
	return func(m *Model) { m.nextImageID = next }
}

// WithKittyMedium sets the Kitty graphics transport medium.
func WithKittyMedium(v picture.KittyMedium) Option { return func(m *Model) { m.medium = v } }

// WithKittyFormat sets the Kitty graphics payload format (zlib by default).
func WithKittyFormat(v picture.KittyFormat) Option { return func(m *Model) { m.kittyFormat = v } }

// WithZoneManager requires the parent to Scan its complete View.
func WithZoneManager(z *zone.Manager) Option { return func(m *Model) { m.zones = z } }

// WithFrameDecorator supplies generic lines/overlays before each render, on the
// update goroutine. Do not mutate shared geometry or instances inside it.
func WithFrameDecorator(fn func(*nt3d.Frame)) Option { return func(m *Model) { m.decorate = fn } }

// New creates a widget viewing scene (or a new empty Scene if nil) at width by height terminal cells.
func New(scene *nt3d.Scene, width, height int, opts ...Option) *Model {
	if scene == nil {
		scene = nt3d.NewScene()
	}
	m := &Model{scene: scene, sceneRevision: scene.Revision(), camera: nt3d.DefaultCamera(), lighting: nt3d.DefaultLighting(), background: color.RGBA{235, 238, 242, 255}, renderer: nt3d.NewGPURenderer(), id: nextID.Add(1), dirty: true, kittyFormat: picture.KittyFormatZlib, keys: DefaultKeyMap()}
	for _, o := range opts {
		o(m)
	}
	if m.session == nil {
		m.session = picture.NewTerminalSession(picture.TerminalOptions{})
		m.ownSession = true
	}
	if m.zones == nil {
		m.zones = zone.New()
		m.ownZones = true
	}
	m.zoneID = m.zones.NewPrefix() + "nt3d"
	m.pic = picture.New(picture.Options{Session: m.session, NextID: m.nextImageID, StableID: true, AutoMode: true, Render: picture.Config{KittyZ: -1, Fit: picture.FitFill, Background: m.background, KittyMedium: m.medium, KittyFormat: m.kittyFormat, MaxRasterPixels: nt3d.MaxFramePixels}})
	_ = m.pic.SetVisible(m.renderMode != Wireframe)
	m.SetSize(width, height)
	return m
}

// Scene returns the widget's underlying Scene.
func (m *Model) Scene() *nt3d.Scene { return m.scene }

// Camera returns the widget's current Camera.
func (m *Model) Camera() nt3d.Camera { return m.camera }

// ID returns the widget's unique identifier, matching PickMsg.ModelID and RenderFailedMsg.ID.
func (m *Model) ID() uint64 { return m.id }

// Err is the last frame's render error, until a frame draws without one, or
// else the picture error that changed how frames are shown. A GPU failure
// that software drew the frame for is not an error: RenderMode shows it.
func (m *Model) Err() error {
	if m.renderErr != nil {
		return m.renderErr
	}
	return m.err
}

// Supersample is the GPU supersampling factor; see WithSupersample.
func (m *Model) Supersample() int { return max(1, m.supersample) }

// SetSupersample changes the GPU supersampling factor, 1..4.
func (m *Model) SetSupersample(n int) tea.Cmd {
	m.supersample = max(0, min(nt3d.MaxSupersample, n))
	return m.changed(false)
}

// MSAA reports whether 4x GPU multisampling is enabled; see WithMSAA.
func (m *Model) MSAA() bool { return m.msaa }

// SetMSAA enables or disables 4x GPU multisampling and schedules a render.
func (m *Model) SetMSAA(enabled bool) tea.Cmd {
	m.msaa = enabled
	return m.changed(false)
}

// OIT reports whether Weighted Blended Order-Independent Transparency is
// enabled; see WithOIT.
func (m *Model) OIT() bool { return m.oit }

// SetOIT enables or disables Weighted Blended Order-Independent Transparency
// and schedules a render.
func (m *Model) SetOIT(enabled bool) tea.Cmd {
	m.oit = enabled
	return m.changed(false)
}

// PostProcess returns the widget's own post-processing; see WithPostProcess.
func (m *Model) PostProcess() nt3d.PostProcess { return m.effects }

// SetPostProcess sets the widget's own post-processing and schedules a render.
func (m *Model) SetPostProcess(pp nt3d.PostProcess) tea.Cmd {
	m.effects, m.effectsSet = pp, true
	return m.changed(false)
}

// SetImageFilter replaces the function WithImageFilter set; nil removes it.
func (m *Model) SetImageFilter(fn func(*image.RGBA)) tea.Cmd {
	m.imageFilter = fn
	return m.changed(false)
}

// postProcessed hands a rendered image to fn as RGBA. Renderers return
// opaque images they no longer use, so GPU readbacks, which are NRGBA, are
// viewed as RGBA without a copy.
func postProcessed(img image.Image, fn func(*image.RGBA)) image.Image {
	if fn == nil || img == nil {
		return img
	}
	var rgba *image.RGBA
	switch v := img.(type) {
	case *image.RGBA:
		rgba = v
	case *image.NRGBA:
		rgba = &image.RGBA{Pix: v.Pix, Stride: v.Stride, Rect: v.Rect}
	default:
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	}
	fn(rgba)
	return rgba
}

// Failed returns the GPU failure that has stopped rendering, or nil.
func (m *Model) Failed() error { return m.failed }

// RenderMode returns the currently active render mode (including automatic fallbacks).
func (m *Model) RenderMode() RenderMode { return m.renderMode }

// Renderer returns the GPU renderer the model draws with when its mode is
// the GPU's, for what a renderer may be asked beyond drawing, such as
// nt3d.VolumeHolder. It is replaced when the model falls back from the GPU
// and returns to it.
func (m *Model) Renderer() nt3d.Renderer { return m.renderer }

// FrameRate is how many frames a second the widget has shown, over the last
// second; zero once a second has passed without one. Frames are drawn as the
// scene or camera changes, and at most 30 a second while it turns itself.
func (m *Model) FrameRate() float64 {
	m.prune(time.Now())
	if len(m.shown) < 2 {
		return float64(len(m.shown))
	}
	return float64(len(m.shown)-1) / m.shown[len(m.shown)-1].Sub(m.shown[0]).Seconds()
}

// RenderTime is how long the last frame took to render, from the scene to
// its pixels or wireframe, before the terminal shows it.
func (m *Model) RenderTime() time.Duration { return m.renderTime }

// prune drops shown times more than a second before now.
func (m *Model) prune(now time.Time) {
	i := 0
	for i < len(m.shown) && now.Sub(m.shown[i]) > time.Second {
		i++
	}
	m.shown = m.shown[i:]
}

// frameShown records a frame reaching the terminal.
func (m *Model) frameShown() {
	now := time.Now()
	m.prune(now)
	m.shown = append(m.shown, now)
}

// RequestedRenderMode returns the render mode last requested via WithRenderMode or SetRenderMode.
func (m *Model) RequestedRenderMode() RenderMode { return m.requestedRenderMode }

// PictureStatus returns the underlying ntpicture presentation status.
func (m *Model) PictureStatus() picture.Status { return m.pic.Status() }

// PictureMode returns the active ntpicture terminal presentation mode.
func (m *Model) PictureMode() picture.PictureMode { return m.pic.Mode() }

// Init starts terminal capability discovery and schedules the initial frame render.
func (m *Model) Init() tea.Cmd { m.started = true; return tea.Batch(m.pic.Init(), m.schedule()) }

// Busy reports whether rendering or picture presentation is in flight.
// Animation drivers can skip intermediate updates until it becomes false.
func (m *Model) Busy() bool { return m.busy || m.pic.Status().Busy }

// Refresh schedules scene edits made by a parent. Execute the returned command.
func (m *Model) Refresh() tea.Cmd { return m.changed(true) }

// Fit aims the camera at the visible scene and backs it off until all of it
// shows, keeping the viewing direction and projection.
func (m *Model) Fit() tea.Cmd {
	aspect := m.pic.RasterGeometry().DisplayAspect
	if !(aspect > 0) {
		aspect = float64(m.width) / float64(2*m.height)
	}
	return m.SetCamera(m.camera.Fit(m.scene.Bounds(), aspect))
}

// ToggleProjection switches the widget's camera between Orthographic and
// Perspective projection and schedules a render.
func (m *Model) ToggleProjection() tea.Cmd {
	if m.camera.Projection == nt3d.Orthographic {
		m.camera.Projection = nt3d.Perspective
	} else {
		m.camera.Projection = nt3d.Orthographic
	}
	m.camera = adopt(m.camera)
	m.lastInput = time.Now()
	return m.changed(false)
}

// AutoRotate reports whether automatic camera rotation is enabled.
func (m *Model) AutoRotate() bool { return m.camera.AutoRotate }

// SetAutoRotate turns automatic camera rotation on or off and schedules a
// render.
func (m *Model) SetAutoRotate(enabled bool) tea.Cmd {
	m.camera.AutoRotate = enabled
	m.camera = adopt(m.camera)
	m.wake++
	m.lastInput = time.Now()
	return m.changed(false)
}

// ForceGlyph reports whether terminal output is forced to glyph rendering
// instead of following the session's Kitty graphics capability.
func (m *Model) ForceGlyph() bool { return m.forceGlyph }

// SetForceGlyph forces glyph rendering on (true) or returns the picture to
// automatic Kitty/glyph selection (false), scheduling a re-render when changed.
func (m *Model) SetForceGlyph(force bool) tea.Cmd {
	if m.forceGlyph == force {
		return nil
	}
	m.forceGlyph = force
	m.lastInput = time.Now()
	cleanup := m.togglePicture()
	render := m.changed(false)
	return tea.Batch(cleanup, render)
}

// adopt is the camera the widget keeps for one it is given: as it is used,
// with defaults filled in, when it is sound, and unchanged when it is not, so
// that the frame taken with it reports what is wrong.
func adopt(c nt3d.Camera) nt3d.Camera {
	if c.Validate() != nil {
		return c
	}
	return c.Valid()
}

// SetCamera updates the widget's camera and schedules a render. A camera
// that fails nt3d.Camera.Validate draws nothing: Err reports it until a
// sound one is set.
func (m *Model) SetCamera(c nt3d.Camera) tea.Cmd {
	m.camera = adopt(c)
	m.wake++
	return m.changed(false)
}

// SetSize sets the widget's viewport dimensions in terminal cells and schedules a render.
func (m *Model) SetSize(w, h int) tea.Cmd {
	w = max(1, min(4096, w))
	// Glyphs require two pixel rows per cell; keep their fixed raster in budget.
	h = max(1, min(2160, nt3d.MaxFramePixels/(2*w), h))
	if m.width == w && m.height == h {
		return nil
	}
	m.width, m.height = w, h
	return tea.Batch(m.pic.SetSize(w, h), m.changed(false))
}

// SetRenderMode switches the requested and active render mode and schedules a render.
func (m *Model) SetRenderMode(mode RenderMode) tea.Cmd {
	if mode > Wireframe {
		return nil
	}
	m.renderMode, m.requestedRenderMode = mode, mode
	m.slow, m.shrink = 0, 0
	m.failed = nil
	m.wire = ""
	m.wake++
	if mode == WebGPU && m.renderer == nil {
		m.renderer = nt3d.NewGPURenderer()
	}
	return tea.Batch(m.pic.SetVisible(mode != Wireframe), m.changed(false))
}

// Snapshot renders a full-quality image of w by h pixels using the widget's camera,
// lighting, fog, background, decorator, supersampling, and post-processing.
func (m *Model) Snapshot(w, h int) (image.Image, RenderMode, error) {
	if m.closed {
		return nil, m.requestedRenderMode, fmt.Errorf("nt3dwidget: closed")
	}
	f, err := m.scene.StillFrame(m.camera, w, h)
	if err != nil {
		return nil, m.requestedRenderMode, err
	}
	m.dress(&f)
	img, mode, err := nt3d.Snapshot(f, m.requestedRenderMode, m.renderer)
	return postProcessed(img, m.imageFilter), mode, err
}

// Keep stops the widget for good while leaving its last presented frame on
// screen, as ntpicture.Picture.Keep does, for a viewer that quits and leaves
// its picture behind. Auto-rotation stops, and renders still running or
// pending are discarded, so nothing newer is presented; the last frame
// keeps its placement, and View keeps returning it. A Kitty image sent
// through shared memory is sent again directly by the returned command, as
// its buffer is released; one sent directly stays in place.
//
// Call Keep from Update as the program quits, and run its command before
// quitting, after any final layout:
//
//	return m, tea.Sequence(view.Keep(), tea.Quit)
//
// Then call Close after the program returns, to release the GPU renderer
// and an owned terminal session; it leaves the kept image alone, and the
// returned command stays valid. Keep after Keep or Dispose, and Dispose
// after Keep, do nothing, and Keep with nothing yet presented keeps an empty
// view. To remove the widget's images instead, use Dispose. An image outlasts
// the program only on the main screen: the alternate screen is cleared on
// exit, so a program on it uses KeepOnMainScreen instead.
func (m *Model) Keep() tea.Cmd { return m.keep(m.pic.Keep) }

// KeepOnMainScreen is Keep for a program leaving the alternate screen: its
// command sends the last frame again, after the switch, so it stays on the
// main screen. Set the View's AltScreen to false, with the widget's view
// still in its content, and quit after the command:
//
//	return m, tea.Sequence(view.KeepOnMainScreen(), tea.Quit)
func (m *Model) KeepOnMainScreen() tea.Cmd { return m.keep(m.pic.KeepOnMainScreen) }

func (m *Model) keep(pictureKeep func() tea.Cmd) tea.Cmd {
	if m.closed {
		return nil
	}
	m.closed = true
	m.wake++ // Pending auto-rotation ticks are stale.
	m.seq++  // So are renders in flight.
	m.dirty, m.busy = false, false
	return pictureKeep()
}

// Dispose clears terminal resources while the event loop is still running.
// Call Close after the program exits to release GPU resources as well.
func (m *Model) Dispose() tea.Cmd {
	if m.closed {
		return nil
	}
	m.closed = true
	m.wake++
	cmd := m.pic.Close()
	if m.ownSession {
		m.session.Close()
	}
	return cmd
}

// Close disposes terminal resources if owned and closes the underlying renderer.
func (m *Model) Close() error {
	m.Dispose()
	if m.ownSession {
		m.session.Close() // Again after Dispose does nothing; after Keep it is due.
	}
	if m.ownZones {
		m.zones.Close()
	}
	if m.renderer != nil {
		return m.renderer.Close()
	}
	return nil
}

// View returns the Bubble Tea View containing the presented picture, wireframe, or error state.
func (m *Model) View() tea.View {
	body := m.pic.View()
	if m.renderMode == Wireframe {
		body = m.wire
	}
	if m.failed != nil {
		body = failedView(m.failed, m.width, m.height)
	}
	if body == "" {
		body = strings.Repeat(strings.Repeat(" ", m.width)+"\n", m.height-1) + strings.Repeat(" ", m.width)
	}
	body = m.zones.Mark(m.zoneID, body)
	if m.ownZones {
		body = m.zones.Scan(body)
	}
	v := tea.NewView(body)
	v.MouseMode = tea.MouseModeAllMotion
	return v
}

// SetBackground sets the widget's opaque background color and schedules a render.
func (m *Model) SetBackground(c color.Color) tea.Cmd {
	if c == nil {
		return nil
	}
	m.background, m.backgroundSet = color.RGBAModel.Convert(c).(color.RGBA), true
	m.background.A = 255
	return m.changed(false)
}

// SetLighting sets how the scene is lit: ambient light and up to
// nt3d.MaxLights directional, point, or spot lights. The lights are copied, so
// the caller may change its own while frames render.
func (m *Model) SetLighting(l nt3d.Lighting) tea.Cmd {
	m.lighting = l
	m.lighting.Lights = slices.Clone(l.Lights)
	m.lightingSet = true
	return m.changed(false)
}

// SetFog fades the scene toward a color with distance from the camera; the
// zero Fog is none. Distances are in world units, so a fog that should keep
// its look as the camera zooms is better set by WithFrameDecorator, from the
// camera's distance.
func (m *Model) SetFog(f nt3d.Fog) tea.Cmd { m.fog, m.fogSet = f, true; return m.changed(false) }

// failedView fills the viewport with the reason nothing is drawn.
func failedView(err error, width, height int) string {
	lines := make([]string, height)
	words := strings.Fields("Not rendered: " + err.Error())
	for i, row := 0, height/2; i < len(words) && row < height; row++ {
		line := words[i]
		for i++; i < len(words) && len([]rune(line))+1+len([]rune(words[i])) <= width; i++ {
			line += " " + words[i]
		}
		lines[row] = ansi.Truncate(line, width, "…")
	}
	for i, line := range lines {
		lines[i] = line + strings.Repeat(" ", max(0, width-ansi.StringWidth(line)))
	}
	return strings.Join(lines, "\n")
}
