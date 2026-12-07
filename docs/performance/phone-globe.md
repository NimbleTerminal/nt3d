# Tiled WGS84 globe and orbit-to-ground fall in iPhone Safari

Measured on 2026-12-07 with `examples/globe` at `338e55d`, built for `js/wasm`
with Go 1.26.8 (`8.35 MB` uncompressed WebAssembly) and served over HTTPS.
Every figure comes from the JSON reports posted by `examples/globe/web/globe.js`;
six sanitized reports are stored in
[`phone-globe/reports.jsonl`](phone-globe/reports.jsonl) with the serving host
removed.

- Device: an iPhone reporting a `440×956` screen at pixel ratio `3`, in a
  Safari `27.2` tab (`1320×2226` canvas at render scale `1`, `660×1113` at
  render scale `0.5`, `BGRA8Unorm` surface).
- Workload: continuous `28 s` looping fall from `11,500 km` orbit down to
  `5.5 m` street eye height (fading the globe out from `2,400 m` to `750 m`
  onto a `228`-triangle lit local `ENU` city block), `2 s` street dwell, and
  ascent back to orbit, across four consecutive cycles (`120 s`, ~`7,000`
  frames per run).

## Shader compilation and pipeline budget

| Metric | iPhone Safari (`?cold`, full `1320×2226`) |
| --- | --- |
| Shader modules compiled | `4` (`0` compiler warnings or errors) |
| Total GPU pipelines created | `7` (`3` globe hook pipelines + `4` scene/box pipelines, all pre-compiled in `Setup` via `Globe.Warm` + `GPUSession.Warm`) |
| Mid-flight pipeline compilations | `0` (zero frame gaps after frame 1 across `120 s` of orbit, atmosphere, fade-out, and street hand-off) |
| WebAssembly fetch + compile | `267–340 ms` fetch, `21–25 ms` `WebAssembly.instantiate` |
| Cold pipeline wait (`?cold`) | `3.06–4.01 s` (`3.70–4.54 s` to first shown frame) |

## Frame rate, tile streaming, and memory across 2-minute loops

| Run | Canvas | FPS (drawn / offered) | Frame ms (median / p95 / worst steady) | App CPU ms/frame (orbit → street) | Resident tiles (`MaxTileBytes = 32 MiB`) | Overview GPU | Peak WASM memory / Go heap |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Bundled Natural Earth overviews only (`?scale=0.5`) | `660×1113` | `60 / 60` | `17 / 19 / 53 ms` | `3.8 ms` → `1.2 ms` | `0` (`0 MB`) | `5.34 MB` | `46.0 MiB` / `23.2 MiB` |
| `z0..8` PMTiles (`?cold&surface=toon-dusk.pmtiles&duration=120`) | `1320×2226` | `60 / 60` | `17 / 17 / 29 ms` (`40–44 ms` 30 s bucket worst) | `5.8–6.1 ms` → `1.6 ms` | `113` (`28.25 MiB`, peak `28.25 MiB`) | `5.34 MB` | `106.5 MiB` / `46–73 MiB` |
| `z0..8` + `z9..17` ortho PMTiles (`?cold&surface=toon-dusk.pmtiles&ortho=ortho.pmtiles&duration=120`) | `1320×2226` | `60 / 60` | `17 / 17 / 21 ms` (`26–43 ms` 30 s bucket worst) | `5.3–6.4 ms` → `1.3 ms` | `127` (`31.75 MiB`, peak `31.75 MiB`) | `5.34 MB` | `146.0 MiB` / `52–83 MiB` |

### 30-second flight buckets (`z0..17` PMTiles at full `1320×2226` retina resolution)

| Bucket | Frames | FPS | Median / p95 / worst frame ms | Resident tiles | GPU tile memory (current / peak) | Go heap |
| --- | --- | --- | --- | --- | --- | --- |
| `1` (`0–30 s`, includes `?cold` compile on frame 1) | `1,616` | `58.8` (`60` steady) | `17 / 17 / 3060 ms` | `127` | `31.75 / 31.75 MiB` | `62.0 MiB` |
| `2` (`30–60 s`) | `1,800` | `58.8` (`60` steady) | `17 / 17 / 26 ms` | `127` | `31.75 / 31.75 MiB` | `82.8 MiB` |
| `3` (`60–90 s`) | `1,799` | `58.8` (`60` steady) | `17 / 17 / 43 ms` | `127` | `31.75 / 31.75 MiB` | `75.8 MiB` |
| `4` (`90–120 s`) | `1,798` | `58.8` (`60` steady) | `17 / 17 / 27 ms` | `127` | `31.75 / 31.75 MiB` | `51.6 MiB` |

## Findings

- **Steady 60 fps at full `1320×2226` phone resolution:** Across `7,014` frames
  (`120 s`, four complete orbit-to-street-to-orbit cycles streaming `z0..17`
  PMTiles over HTTP `Range`), `rates` held `60 fps` in `114` of `116` post-load
  seconds (`58–59 fps` in the other two), with `17 ms` median and `17 ms` 95th
  percentile frame time (`16.67 ms` display period rounded to integer
  milliseconds by the browser clock).
- **Atmosphere and quadtree CPU/GPU cost:** At `1320×2226` with up to `126`
  active quadtree patches (`64,480` triangles) plus the `256`-triangle 3D
  horizon limb annulus, total Go per-frame work (`Globe.Update` + `Scene.Frame`
  + `GPUSession.Encode`) stays between `5.3 ms` and `6.4 ms` in orbit/mid-descent
  and drops to `1.2–1.6 ms` below `750 m` once the globe hides (`0` globe draws).
- **Tile memory cap holds across repeated descents and ascents:** With
  `MaxDecodesPerFrame = 2` and `MaxTileBytes = 32 MiB`, `z0..17` streaming
  plateaued at `127` resident `256×256` mipmapped RGBA tiles (`31.75 MiB`
  current and peak) by `10 s` and never grew across subsequent loops;
  WebAssembly linear memory plateaued at `146 MiB` (well below iPhone Safari's
  `~1 GB` page limit), and Go heap cycled cleanly between `51.6 MiB` and
  `82.8 MiB`.
