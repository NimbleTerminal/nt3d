# Bundled Whole-Earth Overviews

Two `1,024 × 512` equirectangular PNG pictures (`180° W` at the left edge,
`90° N` at the top) embedded by `../earth.go` so `examples/globe` runs with no
external tile archives:

| File | Layer | Bytes | SHA-256 |
| --- | --- | --- | --- |
| `toon-dusk.png` | opaque surface (dusk cartoon palette) | 216,937 | `843bbc3094128da19441b478bf6c01235d6a967e28cd886ba67a6964957428a5` |
| `toon-lights.png` | city lights on a transparent background | 40,248 | `f72a03542a9d205681d5286e9e90b9632506f3d94f25e4ae27a1a207e1962ef4` |

## Terms and provenance

- **Data source and license:** Derived solely from [Natural Earth](https://www.naturalearthdata.com)
  `1:110m`, `1:50m`, and `1:10m` vector datasets (retrieved 2026-11-30 from
  `nvkelso/natural-earth-vector`). Natural Earth places all of its data in the
  **public domain** with no redistribution restrictions; Natural Earth asks for
  the credit **"Made with Natural Earth"**, which the example displays in its
  readout and window title.
- **How they were baked:** Produced by `ntmaps-pyramid` (`recipes/earth` jobs
  `toon-dusk` and `toon-lights` in `nimbleterminal.dev/ntmaps` at `overview`
  size `1,024 × 512`). Replace them at run time with `-overview` and
  `-lights-overview` (`?overview=` and `?lights_overview=` in a page), and add
  detail pyramids with `-surface`, `-lights`, and `-ortho` (`?surface=`,
  `?lights=`, and `?ortho=`).
