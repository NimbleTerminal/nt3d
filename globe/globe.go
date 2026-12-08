// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/gogpu/gputypes"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	defaultAtmosphereHeightM    = 110_000.0
	defaultAtmosphereFadeStartM = 120_000.0
	defaultAtmosphereFadeEndM   = 15_000.0
)

// AtmosphereOptions configures the globe's lit horizon atmosphere rim.
// A zero value enables the default orbital blue Rayleigh rim that fades out
// smoothly as the camera descends from 120 km to 15 km above the ellipsoid.
type AtmosphereOptions struct {
	// Off disables both the outer horizon rim and surface limb scatter.
	Off bool
	// Color is the atmosphere's sRGB scatter tint; zero defaults to orbital
	// sky blue (#5ca8ff).
	Color color.RGBA
	// Height is the outer atmosphere shell height above the ellipsoid in
	// meters; zero defaults to 110,000 m (110 km).
	Height float64
	// FadeStart and FadeEnd are the camera heights (in meters above the
	// ellipsoid) over which the atmosphere fades from full strength to zero;
	// zeros default to 120,000 m and 15,000 m.
	FadeStart float64
	FadeEnd   float64
}

func (a AtmosphereOptions) normalized() (AtmosphereOptions, error) {
	if a.Height < 0 || math.IsNaN(a.Height) || math.IsInf(a.Height, 0) {
		return a, errors.New("nt3dglobe: invalid atmosphere Height")
	}
	if a.FadeStart < 0 || a.FadeEnd < 0 || math.IsNaN(a.FadeStart) || math.IsNaN(a.FadeEnd) || math.IsInf(a.FadeStart, 0) || math.IsInf(a.FadeEnd, 0) {
		return a, errors.New("nt3dglobe: invalid atmosphere FadeStart or FadeEnd")
	}
	if a.Height == 0 {
		a.Height = defaultAtmosphereHeightM
	}
	if a.FadeStart == 0 && a.FadeEnd == 0 {
		a.FadeStart = defaultAtmosphereFadeStartM
		a.FadeEnd = defaultAtmosphereFadeEndM
	} else if a.FadeStart < a.FadeEnd {
		return a, errors.New("nt3dglobe: atmosphere FadeStart must be >= FadeEnd")
	}
	return a, nil
}

// Options configures a Globe added to a Scene. Zero numeric fields choose
// sensible defaults; Overview is required.
type Options struct {
	// Frame is the local East-North-Up coordinate frame the Scene is drawn in.
	Frame nt3dgeo.ENU
	// Parent is the scene node under which the globe's subtree is added;
	// nt3d.Root when zero.
	Parent nt3d.NodeID
	// Name names the globe's root group node ("globe" when empty).
	Name string

	// Overview is the whole-Earth equirectangular surface image (180 W at left,
	// 90 N at top), covering polar caps beyond +-MaxMercatorLat and serving as
	// the ultimate fallback everywhere. Required.
	Overview image.Image
	// LightsOverview is an optional whole-Earth equirectangular night-lights
	// image (transparent where there are no lights).
	LightsOverview image.Image

	// Source optionally supplies a Web Mercator pyramid of surface and lights
	// tiles; when nil, the globe draws from Overview and LightsOverview alone.
	Source Source
	// MaxZoom is the finest Web Mercator tile zoom requested from Source
	// (default 17 when zero).
	MaxZoom int
	// MaxScreenSpaceError is the target maximum texels-per-screen-pixel ratio
	// before subdividing a tile (default 1.5 when zero).
	MaxScreenSpaceError float64
	// EdgeFeather optionally feathers the outer edges and corners of sparse
	// SurfaceLayer tiles into their coarser fallback (ancestor tile or Overview)
	// across EdgeFeather (in [0, 1], as a fraction of a tile's side) wherever a
	// same-zoom neighbor returns ErrNoTile. Zero performs no synthetic edge
	// feathering (transparent tile alpha < 255 still composites regardless).
	EdgeFeather float64

	// Sun is the point on Earth where the sun is directly overhead (latitude
	// and longitude in degrees). Ignored when Unlit is true.
	Sun nt3dgeo.Geodetic
	// Unlit disables day/night terminator shading and night lights, showing the
	// surface colors unshaded everywhere.
	Unlit bool

	// Atmosphere configures the horizon atmosphere rim.
	Atmosphere AtmosphereOptions

	// FadeStart and FadeEnd optionally fade the globe from opaque (at heights
	// >= FadeStart meters above the ellipsoid) to invisible and hidden (at
	// heights <= FadeEnd meters), handing off cleanly to a local ground scene.
	// Leave both zero to keep the globe opaque at every altitude.
	FadeStart float64
	FadeEnd   float64

	// MaxDecodesPerFrame caps how many raster tiles are decoded and uploaded in
	// a single Update call so the browser frame thread never stalls (default 2).
	MaxDecodesPerFrame int
	// MaxTileBytes caps resident GPU tile memory in bytes, evicting departed
	// zoom levels in LRU order (default 32 MiB).
	MaxTileBytes int64
	// Workers sets the number of background goroutines calling Source.Tile for
	// remote/async sources; 0 (the default) fetches synchronously within Update
	// under MaxDecodesPerFrame.
	Workers int
}

// Stats reports the globe's current rendering, tile residency, and memory state.
type Stats struct {
	PatchesDrawn     int
	TrianglesDrawn   int
	TilesResident    int
	TileGPUBytes     int64
	PeakTileGPUBytes int64
	OverviewGPUBytes int64
	DecodesThisFrame int
	PendingRequests  int
	Opacity          float64
	Pipelines        int
}

type patchNode struct {
	nodeID      nt3d.NodeID
	verts       []nt3d.Vertex
	bounds      nt3dmath.AABB
	overviewUV  []nt3d.UV
	radialBiasM float64

	coarseMask    uint8
	usingOverview bool
	visible       bool
	mat           *nt3d.Material
}

// Globe manages a tiled WGS84 ellipsoid, polar caps, and horizon atmosphere
// inside an nt3d.Scene. Call Update once per frame on the goroutine that owns
// the Scene.
type Globe struct {
	scene  *nt3d.Scene
	frame  nt3dgeo.ENU
	rootID nt3d.NodeID
	name   string
	origin [3]float64

	ovTex       *nt3d.Texture
	ovMap       overviewMapping
	lightsOvTex *nt3d.Texture
	lightsOvMap overviewMapping
	ovGPUBytes  int64

	baseShader *nt3d.MaterialShader
	cache      *tileCache
	session    *nt3d.GPUSession

	maxZoom   int
	maxSSE    float64
	sun       nt3dgeo.Geodetic
	unlit     bool
	atmo      AtmosphereOptions
	atmoLin   [4]float32
	fadeStart float64
	fadeEnd   float64

	patches   map[Coord]*patchNode
	northNode nt3d.NodeID
	southNode nt3d.NodeID
	atmoNode  nt3d.NodeID

	lastLeaves []quadLeaf
	stats      Stats
	closed     bool
}

// PipelineCount is the total number of GPU hook render pipelines used by a
// Globe across opaque rendering, atmosphere rim blending, and ground fade-out
// (1 ShaderModule: hookPipeOpaque + hookPipeBlendBack + hookPipeBlendFront).
const PipelineCount = 3

// New creates a Globe and attaches its root node to scene.
func New(scene *nt3d.Scene, opts Options) (*Globe, error) {
	if scene == nil {
		return nil, errors.New("nt3dglobe: nil scene")
	}
	if err := opts.Frame.Origin.Validate(); err != nil {
		return nil, fmt.Errorf("nt3dglobe: invalid Frame.Origin: %w", err)
	}
	if err := opts.Sun.Validate(); err != nil {
		return nil, fmt.Errorf("nt3dglobe: invalid Sun position: %w", err)
	}
	if opts.Overview == nil {
		return nil, errors.New("nt3dglobe: Overview image is required")
	}
	if opts.FadeStart < 0 || opts.FadeEnd < 0 || math.IsNaN(opts.FadeStart) || math.IsNaN(opts.FadeEnd) || math.IsInf(opts.FadeStart, 0) || math.IsInf(opts.FadeEnd, 0) {
		return nil, errors.New("nt3dglobe: invalid FadeStart or FadeEnd")
	}
	if (opts.FadeStart > 0 || opts.FadeEnd > 0) && opts.FadeStart <= opts.FadeEnd {
		return nil, errors.New("nt3dglobe: FadeStart must exceed FadeEnd")
	}
	if opts.MaxScreenSpaceError < 0 || math.IsNaN(opts.MaxScreenSpaceError) || math.IsInf(opts.MaxScreenSpaceError, 0) {
		return nil, errors.New("nt3dglobe: invalid MaxScreenSpaceError")
	}
	if opts.EdgeFeather < 0 || opts.EdgeFeather > 1 || math.IsNaN(opts.EdgeFeather) || math.IsInf(opts.EdgeFeather, 0) {
		return nil, errors.New("nt3dglobe: EdgeFeather must be within [0, 1]")
	}
	atmo, err := opts.Atmosphere.normalized()
	if err != nil {
		return nil, err
	}

	name := opts.Name
	if name == "" {
		name = "globe"
	}
	rootID, err := scene.Add(opts.Parent, name)
	if err != nil {
		return nil, err
	}

	ovTex, ovMap, ovCPU, err := prepareOverviewTexture(opts.Overview)
	if err != nil {
		_ = scene.Remove(rootID)
		return nil, err
	}
	ovBytes := estimateTextureGPUBytes(ovTex.Bounds().Dx(), ovTex.Bounds().Dy())

	var lightsOvTex *nt3d.Texture
	var lightsOvMap overviewMapping
	if opts.LightsOverview != nil {
		lightsOvTex, lightsOvMap, _, err = prepareOverviewTexture(opts.LightsOverview)
		if err != nil {
			_ = scene.Remove(rootID)
			return nil, err
		}
		ovBytes += estimateTextureGPUBytes(lightsOvTex.Bounds().Dx(), lightsOvTex.Bounds().Dy())
	}

	baseShader, err := newBaseGlobeShader()
	if err != nil {
		_ = scene.Remove(rootID)
		return nil, err
	}

	northID, err := scene.Add(rootID, name+"/north-cap")
	if err != nil {
		_ = scene.Remove(rootID)
		return nil, err
	}
	southID, err := scene.Add(rootID, name+"/south-cap")
	if err != nil {
		_ = scene.Remove(rootID)
		return nil, err
	}
	atmoID, err := scene.Add(rootID, name+"/atmosphere")
	if err != nil {
		_ = scene.Remove(rootID)
		return nil, err
	}
	_ = scene.SetNodePickIndexing(rootID, false)
	// Draw atmosphere after globe and opaque geometry.
	_ = scene.SetNodeDrawOrder(atmoID, nt3d.DrawOrder{Layer: 10})

	maxZoom := opts.MaxZoom
	if maxZoom <= 0 {
		maxZoom = 17
	}
	if maxZoom > maxQuadtreeZoom {
		maxZoom = maxQuadtreeZoom
	}
	maxSSE := opts.MaxScreenSpaceError
	if maxSSE <= 0 {
		maxSSE = 1.5
	}

	hasLights := lightsOvTex != nil || opts.Source != nil
	cache := newTileCache(opts.Source, maxZoom, opts.MaxDecodesPerFrame, opts.MaxTileBytes, opts.Workers, hasLights, ovCPU, opts.EdgeFeather)

	g := &Globe{
		scene:       scene,
		frame:       opts.Frame,
		rootID:      rootID,
		name:        name,
		ovTex:       ovTex,
		ovMap:       ovMap,
		lightsOvTex: lightsOvTex,
		lightsOvMap: lightsOvMap,
		ovGPUBytes:  ovBytes,
		baseShader:  baseShader,
		cache:       cache,
		maxZoom:     maxZoom,
		maxSSE:      maxSSE,
		sun:         opts.Sun,
		unlit:       opts.Unlit,
		atmo:        atmo,
		atmoLin:     atmoColorToLinear(atmo.Color),
		fadeStart:   opts.FadeStart,
		fadeEnd:     opts.FadeEnd,
		patches:     make(map[Coord]*patchNode, 128),
		northNode:   northID,
		southNode:   southID,
		atmoNode:    atmoID,
		stats: Stats{
			OverviewGPUBytes: ovBytes,
			Opacity:          1.0,
			Pipelines:        PipelineCount,
		},
	}
	return g, nil
}

// Root returns the globe's group NodeID in the Scene.
func (g *Globe) Root() nt3d.NodeID { return g.rootID }

// Stats returns the most recent frame's globe metrics.
func (g *Globe) Stats() Stats { return g.stats }

// AttachSession binds a GPUSession so newly decoded tiles and overviews are
// pinned via UploadTexture and departed zoom levels release their GPU textures
// immediately via ReleaseTexture. Pass nil to detach.
func (g *Globe) AttachSession(s *nt3d.GPUSession) error {
	if g.closed {
		return errors.New("nt3dglobe: globe is closed")
	}
	if g.session == s {
		return nil
	}
	if g.session != nil {
		g.session.ReleaseTexture(g.ovTex)
		if g.lightsOvTex != nil {
			g.session.ReleaseTexture(g.lightsOvTex)
		}
		for _, e := range g.cache.resident {
			g.session.ReleaseTexture(e.tex)
		}
	}
	g.session = s
	if s != nil {
		if _, err := s.UploadTexture(g.ovTex); err != nil {
			return err
		}
		if g.lightsOvTex != nil {
			if _, err := s.UploadTexture(g.lightsOvTex); err != nil {
				return err
			}
		}
		for _, e := range g.cache.resident {
			if _, err := s.UploadTexture(e.tex); err != nil {
				return err
			}
		}
	}
	return nil
}

// Warm pre-compiles all 3 GPU hook pipelines (opaque globe + transparent back &
// front faces used by the atmosphere rim and ground fade-out) and uploads the
// overview textures on s so zero pipelines compile during flight.
func (g *Globe) Warm(s *nt3d.GPUSession, cam nt3d.Camera, format gputypes.TextureFormat) error {
	if s == nil {
		return errors.New("nt3dglobe: nil GPUSession")
	}
	if err := g.AttachSession(s); err != nil {
		return err
	}
	if err := g.Update(cam, 64, 64); err != nil {
		return err
	}
	// Ensure a temporary transparent draw using the globe hook shader is present
	// even if Atmosphere.Off is set so ground fade-out never triggers mid-fall
	// pipeline compilation.
	warmNode, err := g.scene.Add(g.rootID, g.name+"/_warm-blend")
	if err != nil {
		return err
	}
	defer func() { _ = g.scene.Remove(warmNode) }()

	warmShader, err := g.baseShader.WithParameters(0, [][4]float32{
		{0, 0, 1, 0},
		{defaultNightShade, defaultTwilight, 0, 0.01},
		{1, 1, 0, 0},
		{shaderModeAtmosphere, 0, 0, 0.01},
		{},
		g.atmoLin,
	})
	if err != nil {
		return err
	}
	tri := nt3d.Geometry{
		Vertices: []nt3d.Vertex{
			{Position: nt3dmath.Vec3{X: 0, Y: 0, Z: 0}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
			{Position: nt3dmath.Vec3{X: 1, Y: 0, Z: 0}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
			{Position: nt3dmath.Vec3{X: 0, Y: 1, Z: 0}, Normal: nt3dmath.Vec3{Z: 1}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
		},
		UV:      []nt3d.UV{{U: 0, V: 0}, {U: 1, V: 0}, {U: 0, V: 1}},
		Indices: []uint32{0, 1, 2},
		Material: &nt3d.Material{
			Shading: nt3d.ShadeUnlit,
			Alpha:   nt3d.AlphaTransparent,
			Texture: g.ovTex,
			Shader:  warmShader,
		},
	}
	if err := g.scene.SetNodeGeometry(warmNode, tri); err != nil {
		return err
	}
	f, err := g.scene.Frame(cam, 64, 64)
	if err != nil {
		return err
	}
	return s.Warm(f, format)
}

// SetSun updates the subsolar point (where the sun is overhead on Earth).
func (g *Globe) SetSun(subsolar nt3dgeo.Geodetic) error {
	if err := subsolar.Validate(); err != nil {
		return err
	}
	g.sun = subsolar
	return nil
}

// SetShading enables or disables day/night terminator shading and night lights.
func (g *Globe) SetShading(enabled bool) error {
	g.unlit = !enabled
	return nil
}

// SetFade updates the height range (in meters above the WGS84 ellipsoid) over
// which the globe fades out to invisible; pass (0, 0) to disable fading.
func (g *Globe) SetFade(startHeight, endHeight float64) error {
	if startHeight < 0 || endHeight < 0 || math.IsNaN(startHeight) || math.IsNaN(endHeight) || math.IsInf(startHeight, 0) || math.IsInf(endHeight, 0) {
		return errors.New("nt3dglobe: invalid fade heights")
	}
	if (startHeight > 0 || endHeight > 0) && startHeight <= endHeight {
		return errors.New("nt3dglobe: FadeStart must exceed FadeEnd")
	}
	g.fadeStart = startHeight
	g.fadeEnd = endHeight
	return nil
}

// Close releases GPU textures pinned by AttachSession and removes the globe's
// subtree from the Scene.
func (g *Globe) Close() error {
	if g.closed {
		return nil
	}
	g.closed = true
	g.cache.close(g.session)
	if g.session != nil {
		g.session.ReleaseTexture(g.ovTex)
		if g.lightsOvTex != nil {
			g.session.ReleaseTexture(g.lightsOvTex)
		}
		g.session = nil
	}
	clear(g.patches)
	return g.scene.Remove(g.rootID)
}

// Update selects the quadtree for camera, runs up to MaxDecodesPerFrame tile
// decodes/uploads, evicts departed zoom levels exceeding MaxTileBytes, and
// updates the globe's scene nodes.
func (g *Globe) Update(camera nt3d.Camera, viewportWidth, viewportHeight int) error {
	if g.closed {
		return errors.New("nt3dglobe: globe is closed")
	}
	eyeENU := cameraWorldEye(camera)
	eyeECEF := g.frame.ToECEF().Point(eyeENU)
	eyeGeo, err := nt3dgeo.FromECEF(eyeECEF)
	heightM := eyeENU.Z
	if err == nil {
		heightM = eyeGeo.Height
	}

	// Evaluate globe fade-out opacity and radial depression bias (0 -> -0.5 m
	// during fade so coplanar local Z=0 ground planes never z-fight near origin).
	opacity := 1.0
	radialBiasM := 0.0
	if g.fadeStart > g.fadeEnd {
		if heightM <= g.fadeEnd {
			opacity = 0
		} else if heightM < g.fadeStart {
			t := (heightM - g.fadeEnd) / (g.fadeStart - g.fadeEnd)
			opacity = t * t * (3.0 - 2.0*t)
			radialBiasM = -0.5 * (1.0 - opacity)
		}
	}

	if opacity <= 0 {
		_ = g.scene.SetVisible(g.rootID, false)
		g.stats = Stats{
			TilesResident:    len(g.cache.resident),
			TileGPUBytes:     g.cache.totalByte,
			PeakTileGPUBytes: g.cache.peakByte,
			OverviewGPUBytes: g.ovGPUBytes,
			Opacity:          0,
			Pipelines:        PipelineCount,
		}
		return nil
	}
	_ = g.scene.SetVisible(g.rootID, true)

	leaves, borderLeaves := selectQuadtreeWithBorder(g.frame, camera, viewportWidth, viewportHeight, g.maxZoom, g.maxSSE)
	g.lastLeaves = leaves

	var decodes, pending int
	if g.cache.src != nil {
		decodes, pending = g.cache.step(leaves, g.session)
	}

	// Sun direction unit vector in the scene's ENU frame.
	sunECEF := (nt3dgeo.Geodetic{Lat: g.sun.Lat, Lon: g.sun.Lon, Height: 0}).ECEF().Normalize()
	sunENU := g.frame.FromECEF().Direction(sunECEF).Normalize()
	shadingFlag := float32(1.0)
	if g.unlit {
		shadingFlag = 0.0
	}

	// Atmosphere fade factor with camera altitude.
	atmoAlpha := float32(0.0)
	if !g.atmo.Off {
		switch {
		case g.atmo.FadeStart <= g.atmo.FadeEnd:
			if heightM > g.atmo.FadeEnd {
				atmoAlpha = 1.0
			}
		case heightM >= g.atmo.FadeStart:
			atmoAlpha = 1.0
		case heightM > g.atmo.FadeEnd:
			t := float32((heightM - g.atmo.FadeEnd) / (g.atmo.FadeStart - g.atmo.FadeEnd))
			atmoAlpha = smoothstep01(t)
		}
	}
	atmoAlpha *= float32(opacity)
	rimStrength := float32(0.0)
	if !g.atmo.Off && atmoAlpha > 0 {
		rimStrength = 0.26 * atmoAlpha
	}

	alphaMode := nt3d.AlphaOpaque
	if opacity < 0.9999 {
		alphaMode = nt3d.AlphaTransparent
	}

	activeCoords := make(map[Coord]struct{}, len(leaves))
	patchesDrawn := 0
	trisDrawn := 0

	for _, lf := range leaves {
		activeCoords[lf.Coord] = struct{}{}
		pn, err := g.ensurePatchNode(lf.Coord, radialBiasM)
		if err != nil {
			return err
		}

		surfRes := g.cache.resolve(SurfaceLayer, lf.Coord)
		var lightsRes resolvedLayer
		if !g.unlit {
			lightsRes = g.cache.resolve(LightsLayer, lf.Coord)
		}

		mat, useOverviewUV, err := g.buildPatchMaterial(lf.Coord, surfRes, lightsRes, sunENU, shadingFlag, float32(opacity), rimStrength, alphaMode)
		if err != nil {
			return err
		}

		needGeomSet := pn.mat == nil ||
			pn.coarseMask != lf.CoarseMask ||
			pn.usingOverview != useOverviewUV ||
			math.Abs(pn.radialBiasM-radialBiasM) > 1e-4

		if math.Abs(pn.radialBiasM-radialBiasM) > 1e-4 {
			pn.verts, pn.bounds = buildMercatorPatchVertices(g.frame, g.origin, lf.Coord, radialBiasM)
			pn.radialBiasM = radialBiasM
			needGeomSet = true
		}

		if needGeomSet {
			uv := canonicalMercatorUV
			if useOverviewUV {
				uv = pn.overviewUV
			}
			geom := nt3d.Geometry{
				Vertices: pn.verts,
				UV:       uv,
				Indices:  stitchedIndexTables[lf.CoarseMask&0x0F],
				Bounds:   pn.bounds,
				Material: mat,
			}
			if err := g.scene.SetNodeGeometry(pn.nodeID, geom); err != nil {
				return err
			}
			pn.coarseMask = lf.CoarseMask
			pn.usingOverview = useOverviewUV
			pn.mat = mat
		} else if !materialsEquivalent(pn.mat, mat) {
			if err := g.scene.ApplyMaterial(pn.nodeID, mat); err != nil {
				return err
			}
			pn.mat = mat
		}

		if !pn.visible {
			_ = g.scene.SetVisible(pn.nodeID, true)
			pn.visible = true
		}
		patchesDrawn++
		trisDrawn += len(stitchedIndexTables[lf.CoarseMask&0x0F]) / 3
	}

	// Hide or prune inactive patch nodes (keep a bounded pool of <= 256 nodes so
	// oscillating zooms don't reallocate meshes).
	for c, pn := range g.patches {
		if _, active := activeCoords[c]; active {
			continue
		}
		if len(g.patches) > 256 {
			_ = g.scene.Remove(pn.nodeID)
			delete(g.patches, c)
			continue
		}
		if pn.visible {
			_ = g.scene.SetVisible(pn.nodeID, false)
			pn.visible = false
		}
	}

	// Update North and South Polar Caps (overview-backed, watertight along +-MaxMercatorLat).
	relCam := camera
	relCam.Origin = [3]float64{}
	aspect := float32(1.0)
	if viewportWidth > 0 && viewportHeight > 0 {
		aspect = float32(viewportWidth) / float32(viewportHeight)
	}
	clip := relCam.Matrix(aspect)
	camOff := nt3dmath.Vec3{
		X: float32(g.origin[0] - camera.Origin[0]),
		Y: float32(g.origin[1] - camera.Origin[1]),
		Z: float32(g.origin[2] - camera.Origin[2]),
	}
	capMat, err := g.buildOverviewMaterial(sunENU, shadingFlag, float32(opacity), rimStrength, alphaMode)
	if err != nil {
		return err
	}
	for _, capSpec := range []struct {
		id    nt3d.NodeID
		north bool
	}{
		{g.northNode, true},
		{g.southNode, false},
	} {
		capGeom := buildPolarCapGeometryMapped(g.frame, g.origin, capSpec.north, borderLeaves, g.ovMap, radialBiasM)
		if clip.Outside(capGeom.Bounds.Min.Add(camOff), capGeom.Bounds.Max.Add(camOff), 0.04, 0.04) {
			_ = g.scene.SetVisible(capSpec.id, false)
			continue
		}
		capGeom.Material = capMat
		if err := g.scene.SetNodeGeometry(capSpec.id, capGeom); err != nil {
			return err
		}
		_ = g.scene.SetVisible(capSpec.id, true)
		patchesDrawn++
		trisDrawn += len(capGeom.Indices) / 3
	}

	// Update outer 3D horizon atmosphere limb annulus.
	if !g.atmo.Off && atmoAlpha > 0.002 {
		if atmoGeom, ok := buildAtmosphereAnnulus(g.frame, g.origin, eyeECEF, g.atmo.Height); ok {
			atmoShader, err := g.baseShader.WithParameters(0, [][4]float32{
				{float32(sunENU.X), float32(sunENU.Y), float32(sunENU.Z), shadingFlag},
				{defaultNightShade, defaultTwilight, 0, 1},
				{1, 1, 0, 0},
				{shaderModeAtmosphere, 0, 0, atmoAlpha},
				{},
				g.atmoLin,
			})
			if err != nil {
				return err
			}
			atmoGeom.Material = &nt3d.Material{
				Shading: nt3d.ShadeUnlit,
				Alpha:   nt3d.AlphaTransparent,
				Texture: g.ovTex,
				Shader:  atmoShader,
			}
			if err := g.scene.SetNodeGeometry(g.atmoNode, atmoGeom); err != nil {
				return err
			}
			_ = g.scene.SetVisible(g.atmoNode, true)
			trisDrawn += len(atmoGeom.Indices) / 3
		} else {
			_ = g.scene.SetVisible(g.atmoNode, false)
		}
	} else {
		_ = g.scene.SetVisible(g.atmoNode, false)
	}

	g.stats = Stats{
		PatchesDrawn:     patchesDrawn,
		TrianglesDrawn:   trisDrawn,
		TilesResident:    len(g.cache.resident),
		TileGPUBytes:     g.cache.totalByte,
		PeakTileGPUBytes: g.cache.peakByte,
		OverviewGPUBytes: g.ovGPUBytes,
		DecodesThisFrame: decodes,
		PendingRequests:  pending,
		Opacity:          opacity,
		Pipelines:        PipelineCount,
	}
	return nil
}

func (g *Globe) ensurePatchNode(c Coord, radialBiasM float64) (*patchNode, error) {
	if pn, ok := g.patches[c]; ok {
		return pn, nil
	}
	nodeName := fmt.Sprintf("%s/z%d-x%d-y%d", g.name, c.Z, c.X, c.Y)
	id, err := g.scene.Add(g.rootID, nodeName)
	if err != nil {
		return nil, err
	}
	verts, bounds := buildMercatorPatchVertices(g.frame, g.origin, c, radialBiasM)
	ovUV := buildMercatorOverviewUV(c, g.ovMap)
	pn := &patchNode{
		nodeID:      id,
		verts:       verts,
		bounds:      bounds,
		overviewUV:  ovUV,
		radialBiasM: radialBiasM,
		visible:     true,
	}
	g.patches[c] = pn
	return pn, nil
}

func (g *Globe) buildOverviewMaterial(sunENU nt3dmath.Vec3d, shadingFlag, opacity, rimStrength float32, alphaMode nt3d.AlphaMode) (*nt3d.Material, error) {
	var lightsTex *nt3d.Texture
	lightsStrength := float32(0.0)
	lightsScaleOffset := [4]float32{1, 1, 0, 0}
	if shadingFlag > 0.5 && g.lightsOvTex != nil {
		lightsTex = g.lightsOvTex
		lightsStrength = 1.0
		// Map ovMap U -> lightsOvMap U: u_eq = (u - ovOff)/ovScale, uL = lOff + u_eq*lScale.
		su := g.lightsOvMap.uScale / g.ovMap.uScale
		ou := g.lightsOvMap.uOffset - g.ovMap.uOffset*su
		lightsScaleOffset = [4]float32{su, 1, ou, 0}
	}

	sh, err := g.baseShader.WithParameters(0, [][4]float32{
		{float32(sunENU.X), float32(sunENU.Y), float32(sunENU.Z), shadingFlag},
		{defaultNightShade, defaultTwilight, lightsStrength, opacity},
		lightsScaleOffset,
		{shaderModeSurface, lightsModeSame, rimStrength, 0},
		{},
		g.atmoLin,
	})
	if err != nil {
		return nil, err
	}
	if lightsTex != nil {
		sh, err = sh.WithTexture(lightsTex, false)
		if err != nil {
			return nil, err
		}
	}
	return &nt3d.Material{
		Shading: nt3d.ShadeUnlit,
		Alpha:   alphaMode,
		Texture: g.ovTex,
		Shader:  sh,
	}, nil
}

func (g *Globe) buildPatchMaterial(
	patch Coord,
	surfRes, lightsRes resolvedLayer,
	sunENU nt3dmath.Vec3d,
	shadingFlag, opacity, rimStrength float32,
	alphaMode nt3d.AlphaMode,
) (*nt3d.Material, bool, error) {
	useOverviewUV := !surfRes.hasTile
	surfTex := g.ovTex
	var surfUV nt3d.UVStyle
	if surfRes.hasTile {
		surfTex = surfRes.tex
		surfUV = surfRes.uv
	}

	var lightsTex *nt3d.Texture
	lightsStrength := float32(0.0)
	lightsMode := float32(lightsModeSame)
	p2 := [4]float32{1, 1, 0, 0}
	p4 := [4]float32{}

	if shadingFlag > 0.5 {
		switch {
		case lightsRes.hasTile && surfRes.hasTile:
			// Both Web Mercator tiles: map surface tile UV -> patch [0,1] -> lights tile UV.
			lightsTex = lightsRes.tex
			lightsStrength = 1.0
			lightsMode = lightsModeSame
			sSu, sSv := uvScaleOrOne(surfUV)
			lSu, lSv := uvScaleOrOne(lightsRes.uv)
			scaleX := lSu / sSu
			scaleY := lSv / sSv
			offX := lightsRes.uv.OffsetU - surfUV.OffsetU*scaleX
			offY := lightsRes.uv.OffsetV - surfUV.OffsetV*scaleY
			p2 = [4]float32{scaleX, scaleY, offX, offY}

		case !lightsRes.hasTile && g.lightsOvTex != nil && surfRes.hasTile:
			// Surface is Web Mercator tile (surfRes.coord); Lights fell back to LightsOverview.
			lightsTex = g.lightsOvTex
			lightsStrength = 1.0
			lightsMode = lightsModeMercToEqui
			invN := float32(1.0 / math.Ldexp(1, surfRes.coord.Z))
			// in.uv is already within surfRes.coord [0, 1], so global Mercator is
			// (surfRes.coord.X + in.uv.x) / 2^z_s!
			p2 = [4]float32{invN, invN, float32(surfRes.coord.X) * invN, float32(surfRes.coord.Y) * invN}
			p4 = [4]float32{g.lightsOvMap.uScale, g.lightsOvMap.uOffset, 0, 0}

		case lightsRes.hasTile && !surfRes.hasTile:
			// Surface is Overview; Lights has a Web Mercator tile (lightsRes.coord).
			lightsTex = lightsRes.tex
			lightsStrength = 1.0
			lightsMode = lightsModeEquiToMerc
			// Recover u_eq from padded overview U: u_eq = in.uv.x*(1/ovScale) - ovOff/ovScale.
			invOvScale := 1.0 / g.ovMap.uScale
			p4 = [4]float32{invOvScale, -g.ovMap.uOffset * invOvScale, 0, 0}
			// Map global Mercator [0, 1] into lightsRes.coord tile UV: uvL = global * 2^z_l - (x_l, y_l).
			nL := float32(math.Ldexp(1, lightsRes.coord.Z))
			p2 = [4]float32{nL, nL, -float32(lightsRes.coord.X), -float32(lightsRes.coord.Y)}

		case !lightsRes.hasTile && g.lightsOvTex != nil && !surfRes.hasTile:
			// Both Overview.
			lightsTex = g.lightsOvTex
			lightsStrength = 1.0
			lightsMode = lightsModeSame
			su := g.lightsOvMap.uScale / g.ovMap.uScale
			ou := g.lightsOvMap.uOffset - g.ovMap.uOffset*su
			p2 = [4]float32{su, 1, ou, 0}
		}
	}

	sh, err := g.baseShader.WithParameters(0, [][4]float32{
		{float32(sunENU.X), float32(sunENU.Y), float32(sunENU.Z), shadingFlag},
		{defaultNightShade, defaultTwilight, lightsStrength, opacity},
		p2,
		{shaderModeSurface, lightsMode, rimStrength, 0},
		p4,
		g.atmoLin,
	})
	if err != nil {
		return nil, false, err
	}
	if lightsTex != nil {
		sh, err = sh.WithTexture(lightsTex, false)
		if err != nil {
			return nil, false, err
		}
	}

	return &nt3d.Material{
		Shading: nt3d.ShadeUnlit,
		Alpha:   alphaMode,
		Texture: surfTex,
		UV:      surfUV,
		Shader:  sh,
	}, useOverviewUV, nil
}

func uvScaleOrOne(u nt3d.UVStyle) (float32, float32) {
	su, sv := u.ScaleU, u.ScaleV
	if su == 0 {
		su = 1
	}
	if sv == 0 {
		sv = 1
	}
	return su, sv
}

func materialsEquivalent(a, b *nt3d.Material) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.Shading != b.Shading || a.Alpha != b.Alpha || a.Texture != b.Texture || a.UV != b.UV {
		return false
	}
	if (a.Shader == nil) != (b.Shader == nil) {
		return false
	}
	if a.Shader != nil {
		ta, ra := a.Shader.Texture()
		tb, rb := b.Shader.Texture()
		if ta != tb || ra != rb || a.Shader.Parameters() != b.Shader.Parameters() {
			return false
		}
	}
	return true
}

// resolvedForPatch exposes the current tile cache fallback resolution for
// internal fallback tests.
func (g *Globe) resolvedForPatch(patch Coord) (surf, lights resolvedLayer) {
	return g.cache.resolve(SurfaceLayer, patch), g.cache.resolve(LightsLayer, patch)
}
