---
title: "The globe"
weight: 85
---

# The globe

`nt3d/globe` (package `nt3dglobe`) draws the WGS84 Earth in a scene from a whole-Earth equirectangular overview and an optional pyramid of Web Mercator raster tiles, with a lit day side, a darkened night side with glowing city lights, and a thin horizon atmosphere rim. Together with `nt3d/cam` and `nt3d/cam/scene`, one continuous camera move can open on the planet in high orbit, fall smoothly through the atmosphere, and fade the globe out onto a flat local scene in an East-North-Up (`nt3dgeo.ENU`) frame.

The package imports only `nt3d`, `nt3d/geo`, `nt3d/math`, `golang.org/x/image/webp`, and the standard library; it links no tile archive reader or terminal UI.

## Placing a globe in a local frame

```go
focus := nt3dgeo.Geodetic{Lat: 40.7570, Lon: -73.9862}
city := nt3dgeo.ENU{Origin: focus}

g, err := nt3dglobe.New(scene, nt3dglobe.Options{
    Frame:              city,
    Overview:           surfaceOverview, // required equirectangular image (180° W left, 90° N top)
    LightsOverview:     lightsOverview,  // optional equirectangular night lights (straight alpha)
    Source:             pyramid,         // optional Web Mercator tile source
    MaxZoom:            16,
    Sun:                nt3dgeo.Geodetic{Lat: 20.0, Lon: -45.0},
    FadeStart:          2_500,           // begin fading out at 2.5 km height
    FadeEnd:            800,             // fully hidden at 800 m height
    MaxDecodesPerFrame: 2,
    MaxTileBytes:       32 << 20,
})
if err != nil { … }
defer g.Close()
```

Each frame, call `g.Update(camera, width, height)` on the goroutine that owns the `Scene`, before `scene.Frame`:

```go
if err := g.Update(camera, width, height); err != nil { … }
frame, err := scene.Frame(camera, width, height)
```

When rendering through a `GPUSession`, call `g.Warm(session, orbitCamera, targetFormat)` during setup. `Warm` attaches the session so tile uploads and LRU evictions pin and release GPU textures directly (`UploadTexture` / `ReleaseTexture`), and pre-compiles all three hook render pipelines ahead of the first shown frame.

## Tiles, layers, and fallback

`Source` is a single method returning encoded PNG, JPEG, or WebP bytes for a layer and Web Mercator coordinate `(z, x, y)`, or `ErrNoTile` when the source has no tile there:

```go
type Source interface {
    Tile(ctx context.Context, layer Layer, z, x, y int) ([]byte, error)
}
```

- **Two layers:** `SurfaceLayer` carries the base map (opaque tiles draw directly, while transparent or semi-transparent pixels composite over the finest available coarser `SurfaceLayer` ancestor or `Overview`); `LightsLayer` carries transparent night-time city lights (`0` alpha where there are no lights).
- **Independent fallback and sparse-border feathering:** At each visible quadtree patch, `SurfaceLayer` and `LightsLayer` resolve independently to the finest resident tile covering that patch (sampling the sub-rectangle via `AncestorUV`), falling back through coarser resident ancestors and finally to `Overview` and `LightsOverview`. Setting `Options.EdgeFeather` (in `(0, 1]`, as a fraction of a tile's side) smoothly feathers the outer edges and corners of sparse focus pyramids into their coarser fallback wherever same-zoom neighbors return `ErrNoTile`.
- **Poles and the date line:** Web Mercator stops at `±MaxMercatorLat` (`±85.05112878°`). Dedicated North and South polar cap meshes cover `[±85.05112878°, ±90°]` from the overview and stitch vertex-for-vertex onto the active top and bottom Mercator rows. Overviews are padded horizontally by one wrapped texel column under a clamped sampler, so bilinear and trilinear filtering wrap seamlessly across `±180°` without bleeding opposite poles across `V = 0 ↔ 1` at any mip level.
- **No cracks without skirts:** The Mercator quadtree balances adjacent patches to within one zoom level and triangulates each `16×16` patch from 16 precomputed edge-stitching index tables over canonical integer grid coordinates. Shared boundary vertices evaluate identical `(lat, lon)` inputs and produce bit-identical `float32` positions and `World` transforms—without vertical skirts that would double-blend during ground fade-out.

## Sun, night lights, and atmosphere

- **Day and night:** `Options.Sun` (and `g.SetSun`) gives the subsolar point (`nt3dgeo.Geodetic`) where the sun is directly overhead; the globe computes no astronomy of its own. Shading uses `ShadeUnlit` so scene lights never fight pre-styled map colors: the day hemisphere keeps full surface color, the night hemisphere darkens smoothly across a `±7°` twilight band, and `LightsLayer` / `LightsOverview` ease in by `(1 - day)` **only on the night and dusk side**. Pass `Options.Unlit: true` or `g.SetShading(false)` to switch terminator shading and night lights off completely.
- **Atmosphere rim:** Unless `Atmosphere.Off` is set, a 128-segment (`256`-triangle) 3D horizon limb annulus fits analytically around the WGS84 tangent horizon cone from the camera eye—its inner ring tucked slightly behind the solid horizon so hardware `Depth32Float` clips cleanly against the true ellipsoid silhouette, and its outer ring extending to `Atmosphere.Height` (default `110 km`)—paired with subtle Rayleigh limb scatter on the globe surface. Because the annulus covers only the thin horizon halo (**~2–4% of screen pixels** rather than a full-screen transparent sphere), it costs **~0.05–0.15 ms** per frame at full phone retina resolution and fades out smoothly between `Atmosphere.FadeStart` (`120 km`) and `Atmosphere.FadeEnd` (`15 km`).

## Budgets and WebGPU default limits

| Budget | Mechanism | Default / Count |
| --- | --- | --- |
| **Pipelines** | One shared WGSL `MaterialShader` (`ShaderModule`) across surface patches, polar caps, atmosphere annulus, and fade-out (`hookPipeOpaque` + `hookPipeBlendBack` + `hookPipeBlendFront`), all compiled upfront by `Globe.Warm` | **`3` hook pipelines** (`0` compiled mid-flight) |
| **Frame-thread decoding** | `Options.MaxDecodesPerFrame` caps raster tiles decoded and uploaded per `Update`, ordering missing tiles coarsest-first so coarse fallback draws immediately without stalling browser frames (`Options.Workers` optionally fetches remote bytes off-thread) | `2` tiles/frame |
| **GPU tile memory** | `Options.MaxTileBytes` evicts unused tiles from departed zoom levels in LRU order (finest zoom first on ties), calling `GPUSession.ReleaseTexture` immediately when attached and tracking `Stats.PeakTileGPUBytes` | `32 MiB` |
| **Device limits** | `256×256` tile textures and `<= 8192` overviews, `15 / 16` fragment sampled textures (`Material.Texture` + `MaterialShader.WithTexture`), `2 / 8` storage buffers | Fits WebGPU defaults |

## Leaving the globe and falling to a local scene

Near the ground, an application typically draws its own city or terrain in the flat `nt3dgeo.ENU` tangent plane (`Z = 0` at `Frame.Origin`) and wants the curved globe gone.

### Ellipsoid departure from the local `ENU` plane

`nt3dglobe.EllipsoidDrop(frame, eastMeters, northMeters)` returns how far the WGS84 ellipsoid drops below `Z = 0` with horizontal distance $d = \sqrt{X^2 + Y^2}$ ($\Delta Z \approx -d^2 / (2 R)$):

| Horizontal distance $d$ | Ellipsoid drop $\Delta Z$ | Surface tilt |
| --- | --- | --- |
| `100 m` | `-0.8 mm` | `0.0009°` |
| `500 m` | `-1.96 cm` | `0.0045°` |
| `1 km` | `-7.85 cm` | `0.009°` |
| `2 km` | `-31.4 cm` | `0.018°` |
| `5 km` | `-1.96 m` | `0.045°` |
| `10 km` | `-7.85 m` | `0.090°` |
| `14 km` | `-15.4 m` | `0.126°` |

Setting `FadeStart` and `FadeEnd` (for example `2,500 m` down to `800 m`, where a `2–5 km` local scene fills the view and the horizon drop is still under `0.3–2 m`) smoothly fades the globe's opacity from `1` to `0` and hides its subtree (`0` draws) at `<= FadeEnd`. While fading, the globe depresses radially from `0` to `-0.5 m`—sub-pixel from `>= 800 m` up, yet `> 100×` larger than the `Depth32Float` quantum—so an opaque local `Z = 0` ground plane cleanly occludes the fading globe beneath it with zero coplanar depth fighting.

### Depth precision and two-frame camera paths

`nt3d` uses a standard `[0, 1]` `Depth32Float` depth buffer (no reversed depth). Scheduling `NearKeys` and `FarKeys` from altitude with `nt3dcamscene.ScheduleENUClipPlanes` (`NearRatio = 0.10`, `MinNear = 0.25 m`, `MaxNear = 1,000 km`) keeps worst-case depth step $\Delta z \approx (z^2 / \text{Near}) \cdot 2^{-23}$ tight across seven orders of magnitude:

| Stage | Camera height | Scheduled `Near` / `Far` | Depth step $\Delta z$ |
| --- | --- | --- | --- |
| High orbit | `12,000 km` | `1,000 km` / `25,210 km` | `17 m` nadir, `35 m` limb |
| Low orbit | `400 km` | `40 km` / `4,900 km` | `0.48 m` nadir, `15.7 m` horizon |
| Hand-off | `1 km` | `100 m` / `250 km` | `1.2 mm` nadir, `3 cm` at `5 km` |
| Street level | `2 m` | `0.25 m` / `15 km` | `0.05 mm` at `10 m`, `4.8 mm` at `100 m` |

Author high-altitude waypoints with `nt3dcamscene.GeodeticPoint` (or `ECEFPoint`) and low-altitude waypoints directly in local `ENU` meters on one `float64` `nt3dcam.PositionTrack`, time the descent with `nt3dcam.HeightTiming` ($ds/dt \propto \max(h, \text{MinHeight})$ so equal time intervals cover equal altitude ratios), and schedule clip planes with `nt3dcamscene.ScheduleENUClipPlanes`:

```go
pos := nt3dcam.PositionTrack{
    Interp: nt3dcam.InterpCatmullRomCentripetal,
    Points: []nt3dcam.Vec3d{
        nt3dcamscene.GeodeticPoint(city, nt3dgeo.Geodetic{Lat: 25.0, Lon: -55.0, Height: 10_000_000}),
        nt3dcamscene.GeodeticPoint(city, nt3dgeo.Geodetic{Lat: 39.8, Lon: -73.2, Height: 150_000}),
        {X: 30, Y: -180, Z: 900}, // local ENU meters through the hand-off
        {X: 0, Y: -25, Z: 3},     // street eye height
    },
}
timing, err := nt3dcam.HeightTiming(pos, 10*time.Second, nt3dcamscene.ENUHeightFunc(city))
prelim, err := nt3dcam.NewPath(nt3dcam.PathConfig{
    Frame:    nt3dcam.FrameENU,
    Origin:   &nt3dcam.GeoOrigin{LatDeg: city.Origin.Lat, LonDeg: city.Origin.Lon, AltM: city.Origin.Height},
    Duration: 10 * time.Second, Position: pos, Timing: timing,
})
nearKeys, farKeys := nt3dcamscene.ScheduleENUClipPlanes(prelim, city)
```

## Measuring on a device (`examples/globe`)

`examples/globe` (`nimbleterminal.dev/nt3d/examples/globe`) runs a looping orbit-to-ground fall and ascent on `nt3d/host` in a native window (`task globe`), on iOS/iPadOS (`task build-globe-ios`), and in a browser canvas (`task build-globe-web`, or `task build-globe-tinygo` with TinyGo):

- Drag looks around during the flight; pinch (or mouse wheel) scales flight speed; a two-finger tap resets look; a long press opens the page's settings panel.
- `-lat` / `-lon` (`?lat=&lon=`) choose the focus point, and `-surface`, `-ortho`, and `-lights` (`?surface=URL&ortho=URL&lights=URL`) stream PMTiles v3 tile pyramids (with HTTP `Range` requests on remote URLs), falling back to small bundled Natural Earth public-domain overviews (`earth/SOURCE.md`) when run with no archives.
- In a browser, `web/` displays frame rate, frame-time percentiles, tiles held, GPU tile memory (current, peak, and overview), pipeline count, and WebAssembly and Go heap memory over the canvas and posts JSON reports to `/report` (`task serve-tls CERT=… KEY=… DIR=dist/globe`).
