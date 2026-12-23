---
title: "3D Tiles"
weight: 84
---

# 3D Tiles

`nt3d/tiles3d` (package `nt3dtiles3d`) reads [OGC 3D Tiles 1.1](https://docs.ogc.org/cs/22-025r4/22-025r4.html): a tree of tiles, coarse at the root and finer toward the leaves, that lets a city too large for one file be loaded a piece at a time. Each tile has bounds, a geometric error that says how wrong it is to stop there, and content, which is glTF.

The package reads and describes. It draws nothing, and fetches only through a `Fetcher` you give it; [`nt3d/tiles3d/scene`](#streaming-into-a-scene) is what streams a tileset into a scene. It imports `nt3d/math`, `nt3d/geo`, and the standard library, so a tool that checks tilesets, or a server that writes them, can use it without a renderer.

Positions are Earth-centered meters in `float64`; [Geographic scenes](../geo/) covers that frame and how to draw in a local one.

## Reading a tileset

```go
fetch := nt3dtiles3d.FS(os.DirFS("city"))          // or &nt3dtiles3d.HTTP{}
data, err := fetch.Fetch(ctx, "tileset.json")
tileset, err := nt3dtiles3d.ParseTileset(data, nil)
```

A `Tileset` is plain data: `Asset`, `GeometricError`, `Root`, and the metadata. A `Tile` has:

| Field | Meaning |
| --- | --- |
| `Transform` | Carries the tile, its content and its children into its parent's space; the identity when the file has none. The product down from the root reaches Earth-centered meters. |
| `Bounds` | A `Volume` holding the tile's content and its children's: a box, a region, or a sphere |
| `GeometricError` | The error, in meters, of drawing this tile and not its children |
| `Refine` | `RefineReplace`, `RefineAdd`, or `RefineInherit` for a tile that does not say: it refines as its parent does, and a root that does not say replaces |
| `Contents` | What the tile draws, each with a `URI`; none for a tile that only groups others |
| `Children` | The finer tiles |
| `Implicit` | Set on the root of an [implicit tree](#implicit-tiling) |
| `Metadata` | The tile's metadata, or nil |

What the specification requires is required: an asset of version 1.0 or 1.1, a geometric error and a bounding volume on every tile, finite numbers, and a transform that is affine and can be inverted. A tileset that lists an extension under `extensionsRequired` that the package does not read is refused. The 1.0 spellings are read too: `content.url`, lower-case `refine`, and the `3DTILES_implicit_tiling` and `3DTILES_multiple_contents` extensions that became part of 1.1.

A content's URI is relative to the tileset that names it. `Resolve(base, ref)` makes it absolute, for URLs and for plain paths alike:

```go
uri, err := nt3dtiles3d.Resolve("https://tiles.example/city/tileset.json", content.URI)
```

## Bounds

`Volume.World(toECEF)` returns a tile's bounds as an oriented box (`nt3dmath.OBBd`) in Earth-centered meters, given the product of the tile's transform and its ancestors'. It is what a selection measures its distance to.

| Kind | In the file | `World` |
| --- | --- | --- |
| `VolumeBox` | a center and three half axes, in the tile's space | carried through the transform |
| `VolumeRegion` | west, south, east, north in radians, and two heights | already on the Earth: the transform is ignored, as the specification says, and the box holds the curved surface ([`Region.Box`](../geo/#bounding-regions)) |
| `VolumeSphere` | a center and a radius, in the tile's space | the box around the sphere, or around the ellipsoid an uneven transform makes of it, so a distance to it is never more than the sphere's |

## Implicit tiling

A tree of a million tiles is not written out. An implicit root says how it divides (`Quadtree` in four, `Octree` in eight) and every tile below follows from its coordinates, a `Coord` of level, X, Y, and Z:

```go
implicit := tileset.Root.Implicit
c := nt3dtiles3d.Coord{Level: 2, X: 3, Y: 0}

implicit.Bounds(c)          // the root's volume, divided
implicit.GeometricError(c)  // the root's, halved each level
implicit.ContentURIs(c)     // the root's content templates, with {level} {x} {y} {z} filled in
implicit.Children(c)        // the four or eight coordinates below
```

Which tiles exist is kept in subtree files, each covering `SubtreeLevels` levels:

```go
root := implicit.SubtreeRoot(c)
data, err := fetch.Fetch(ctx, resolve(implicit.SubtreeURI(root)))
subtree, err := nt3dtiles3d.ParseSubtree(data, implicit, root, nil, nil)

subtree.TileAvailable(c)          // does the tile exist
subtree.ContentAvailable(c, 0)    // and has it its first content
subtree.ChildSubtreeAvailable(d)  // is there a subtree file starting at d, one level below this one's last
```

`ParseSubtree` reads the binary form and the JSON form. A subtree that keeps its availability in a third file names it by URI; pass a function that fetches it, relative to the subtree file, as the fourth argument.

## Metadata

`Tileset.Schema` describes the classes of metadata and their properties, and `Entity` values on the tileset, its groups, tiles, contents, and subtrees carry them, with typed accessors (`String`, `Bool`, `Float64`, `Int64`, `Uint64`, `Strings`, `Floats`) alongside raw `Property` lookup. A schema kept in a file of its own is named by `Tileset.SchemaURI` and read with `ParseSchema`. `Schema.DecodePropertyTable` decodes binary property columns (`SCALAR`, `VEC2..4`, `MAT2..4`, `STRING`, `BOOLEAN` bitstreams, `ENUM`, and fixed or variable-length arrays, applying `noData`, normalization, `offset`/`scale`, and `default` values) into a `*PropertyTable` whose rows are `Entity` values. These types are those of [`nt3d/tiles3d/metadata`](https://pkg.go.dev/nimbleterminal.dev/nt3d/tiles3d/metadata), which a program that reads metadata without tilesets can import alone. Per-feature metadata inside tile glTFs (`EXT_mesh_features` and `EXT_structural_metadata`) is decoded by `nt3d/mesh/gltf` and exposed on streamed tiles via `Tile.Structural`, `Tile.FeaturesAt`, and `Tile.GPUFeaturesAt` (below); binary property tables inside `.subtree` files are not wired yet.

## Content

Tile content is glTF, as a `.glb` or as JSON, which [`nt3d/mesh/gltf`](../meshes/) decodes, [Gaussian splats](../rendering/#gaussian-splats-in-gltf) included. `SniffContent` tells what a fetched content is: `ContentGLB`, `ContentGLTF`, `ContentB3DM`, or `ContentTileset` for a tileset whose root continues the tile.

`UnwrapB3DM` returns the glb inside a legacy batched model, and its `RTC_CENTER` when it has one: a center the glb's positions are relative to. Add it to the tile's transform in `float64`, and the positions stay small enough for `float32`. The glTF decoder reports the same kind of center for `CESIUM_RTC` and for a root node placed far out, as `Model.Origin`; both are in the tile's Z-up space, after glTF's turn from Y-up. The other legacy formats (`i3dm`, `pnts`, `cmpt`) are not read.

## Fetching

A `Fetcher` returns the bytes a URI names. Everything outside the program is reached through one, so a cache, an archive, or a test is a `Fetcher` too.

- `FS(fsys)` reads paths from an `fs.FS`: a directory, or files embedded in the program.
- `HTTP` asks a web server, natively and in a browser build. `Prepare` sees each request before it is sent; `Bearer(token, origin)` is a `Prepare` that sends a token only to `https` URLs on the tileset's own host, so a tile that links to another server is fetched without it. A redirect is treated as a new request: the `Authorization` and `Cookie` headers of the request before are taken off and `Prepare` decides again, so a token never follows a redirect to plain `http` or to another host. `MaxBytes` limits a response.
- `FetcherFunc` makes a function a `Fetcher`.

## Streaming into a scene

`nt3d/tiles3d/scene` (package `nt3dtiles3dscene`) joins the reader to the engine. It keeps a scene showing what the camera needs of a tileset: coarse tiles far off, fine ones near, fetched as they are wanted and removed when they are not.

```go
tileset, err := nt3dtiles3dscene.Open(ctx, scene, fetch, "https://tiles.example/city/tileset.json", nt3dtiles3dscene.Options{
    Frame: nt3dgeo.ENU{Origin: nt3dgeo.Geodetic{Lat: 41.0465, Lon: -73.5418}},
})
defer tileset.Close()

// Each frame, before Scene.Frame:
err = tileset.Update(camera, width, height)
frame, err := scene.Frame(camera, width, height)
```

`Options.Frame` is the [east-north-up frame](../geo/#drawing-in-a-local-frame) the scene is drawn in, and the camera is taken to be in it. Each tile is placed exactly: its transform into Earth-centered meters, its b3dm `RTC_CENTER`, and its glTF's own origin are composed in `float64` and split into a node origin and a `float32` matrix, so a tile 14 km away lands within a millimeter. Keep the camera's own position in `Camera.Origin` when it is far from the frame's origin. To show a tileset whose place you do not know ahead, set `Options.AtCenter`: the scene is drawn around the middle of the root tile's bounds (`nt3dtiles3d.Tileset.Center`), and `Tileset.Frame()` says where that is. A tileset that is not on the Earth at all, a model in coordinates of its own, is drawn in those coordinates about its middle instead, x, y and z as east, north and up; `Tileset.Georeferenced()` reports false for it, and its `Frame()` means nothing. The tiles hang under `Options.Parent`, the scene's root unless you say otherwise. A parent that is moved, turned or scaled carries the tileset with it, and tiles are chosen for where it is drawn, a stretch on the parent counting as the same stretch in the tileset's own transform would, and one that undoes a tile's own stretch leaving its error as written: `Tileset.Bounds()` stays in the frame, relative to that node.

**Threads.** `Update`, `Settle`, and `Close` touch the scene and belong on the goroutine that owns it. Fetching and decoding run on `Options.Workers` background goroutines (4 by default) and never touch the scene. `Update` never waits. `Settle(ctx, camera, width, height)` chooses and waits until nothing is loading or wanted, which is what a still picture, a test, or a first frame needs. It is repeatable: finished tiles are added in the order they were first met, not the order their loads finished, so the same tileset and camera leave the same scene, and the same picture where two tiles meet at one depth.

**What is drawn.** A tile's error on screen is its geometric error seen at the nearest point of its bounds:

```
error in pixels = geometricError × height / (2 × distance × tan(FOV / 2))
```

A tile is refined while that is over `Options.MaxScreenSpaceError` (16 by default), which `SetMaxScreenSpaceError` changes while the tileset runs. The distance is to the nearest point of the bounds, never to their middle, so a large tile the eye stands inside is as near as can be and always refines. An orthographic camera uses its visible height in place of the distance. From 3D Tiles 1.1 a tile's geometric error is in the tile's own units, so a transform that scales a tile scales its error by the same, by its greatest stretch in any direction when the scale is uneven; a 1.0 tileset writes it in meters whatever the transform, and each tileset, nested ones included, is read by the rule of its own version. Tiles wholly outside the view are neither loaded nor drawn, and do not count as in use: a load of one is stopped, and it may be evicted.

- A tile that **replaces** stays on screen until every one of its children that is in view has arrived; then they take its place together. There is never a hole and never half the children. A child whose content fails, whose content URI cannot be read as one, or an implicit branch whose subtree file cannot be read, leaves its parent showing. So does a child that loaded some of its contents and not others: it is drawn only where there is no replaced tile to stand in for it.
- A tile that **adds** is drawn together with its children.
- A tile's own content is loaded before its children are asked for, so refinement arrives a level at a time and there is always something to hold the view.
- A tile of an explicit tileset with nothing of its own to draw is only a way to its children, and is walked through however small its error looks: explicit tilesets group their content under empty tiles with errors of their own. So is a tile whose content is a nested tileset (to `Options.MaxExternalDepth`, 8 by default), whose root is judged by its own error. A tile of an [implicit tree](#implicit-tiling) with nothing to draw refines by its error like any other: within the threshold it stops, draws nothing, asks for nothing below, and counts as arrived for a replacing tile above it, so a tree whose coarse tiles are empty fetches deeper subtree files only as the view comes near enough to need them. One with no error is walked through.

**Budgets.** Loaded tiles the view has left stay loaded, so turning back is instant, until their bytes as fetched, a glTF's buffers and images beside it included, exceed `Options.MaxBytes` (512 MiB by default); then the longest unused are removed. A tile in use, or on the way to one in use, is never removed. `Options.SplatBudget` caps the Gaussian splats in the drawn tiles together: past it the whole selection is made coarser, so whole tiles stay at a lower level rather than every tile being thinned. First the error a tile may show is raised, which keeps near tiles finer than far ones; where that cannot help, because the eye is inside a tile and its error there has no bound, the selection stops refining past a level. A selection made coarser stays as it is while the view does: it is eased back only for a camera or picture size the budget has not already refused, so a still camera never fetches the same tiles over and over. Set the scene's own budget (`Scene.SetSplatBudget`) to the same number.

**What a tile carries.** Every node of a loaded tile has a `*nt3dtiles3dscene.Tile` as its data, so a draw's `Data` and a pick's `Hit.Data` say which tile they belong to: its URIs, level, implicit coordinate, geometric error, credits, the metadata of its tileset, tile, contents, groups, and subtree, and each content's glTF structural metadata in `Structural`. `Contents`, `Groups`, and `Structural` hold one entry for each of `URIs`, in the same order, nil where there is none. When a tile's glTF carries `EXT_mesh_features` or `EXT_structural_metadata`, `tile.FeaturesAt(scene, hit)` (and `tile.GPUFeaturesAt(scene, gpuHit)` for `GPUSession.PollPick`) resolves the feature IDs and property table rows at the picked surface point. `Options.OnTileLoaded` is called with the tile after its nodes are in the scene and before they are first shown, which is the place to restyle a tile or take its triangles for collision; `OnTileUnloaded` is called before they are removed.

```go
OnTileLoaded: func(tile *nt3dtiles3dscene.Tile) {
    _ = scene.ApplyToon(tile.Node, nt3d.ToonStyle{Bands: 3})
},
```

```go
if hit := scene.Pick(camera, frame, x, y, 2); hit != nil {
    if tile, ok := hit.Data.(*nt3dtiles3dscene.Tile); ok {
        picked := tile.FeaturesAt(scene, hit)
        if bldg, ok := picked.First("buildings"); ok {
            name, _ := bldg.Entity.String("name")
            _ = name
        }
    }
}
```

`Stats()` reports the tiles shown, visited, loading and loaded, bytes, evictions, failures with the last error, splats loaded and shown, and the error threshold in use. `Failing` is how many tiles in view are failed now, and goes back to zero when they load: show an error while it is over zero, since `LastError` is the most recent failure there has been and is not cleared.

**When a load fails.** A failure that may pass, such as a dropped connection, a timeout, or a busy server's 408, 425, 429 or 5xx, is tried again: `Options.MaxRetries` more times (3 unless you say; negative for none), waiting `Options.RetryDelay` (a second) and twice as long each time. A file that is not there, any other 4xx, and content that cannot be decoded stay failed. A tile with several contents retries the same way when one of them fails and may pass, and shows what arrived once those retries are spent or the failure cannot pass; it does not take the place of a tile that loaded whole while a content is still missing. Until a tile loads, the tile it would replace stands in for it. `Settle` waits the retries out. Errors name a URL without its query or fragment, where keys travel; `nt3dtiles3d.Redact` does the same for a label of your own, and a `Fetcher` of your own should keep them out of its errors too. An HTTP status other than 200 is a `*nt3dtiles3d.StatusError`. `Credits()` returns who to credit for what is on screen, as CesiumJS credits it: the `asset.copyright` of each glTF a shown tile is made of, split at semicolons, most tiles first; then each tileset's `asset.copyright`, which stands only while none of that tileset's own shown tiles has a copyright (a tileset with no tile of its own shown, such as a root over external tilesets, only while no shown tile at all has one, and the root's also before anything is shown), and its `extras.attribution`, which is always shown for the root and for each nested tileset with a tile shown. At most 256 are returned, and the cap drops the tiles' credits before any attribution. A tile's `Credits` are its own copyright, or its tileset's when it has none, and its tileset's attribution. `Bounds()` is the root's box in the scene's frame, for a first camera.

Each tileset adds its tiles under one node, named `Options.Name` (`"tileset"` by default); node names are unique in a scene, so a second tileset needs its own.

## Limits and untrusted files

Every document is untrusted. `Options` limits what a parse accepts (`MaxBytes`, `MaxTiles`, `MaxDepth`; zero means the default), and a document over a limit returns an error that wraps `ErrTooLarge`. No input panics: the tileset, subtree, binary property-table, and b3dm readers and `Resolve` each have a fuzz target, and another streams arbitrary tilesets and content through `nt3d/tiles3d/scene`, holding that it settles, that its numbers add up, and that closing it leaves the scene empty.

Credits are text from a file, shown on screen. `Asset.Credits()` returns the tileset's `copyright` split at semicolons and its `extras.attribution` (a string or a list of them, each kept whole), each made one line of printable characters. `nt3dtiles3d.SplitCredits` does the same split for any credit string, such as a glTF's `asset.copyright`, which `nt3dmesh.Model.Copyright` keeps as written. A credit is cut to 512 bytes, and a string yields at most 32; `Asset.Copyright` itself keeps up to 16 KiB.
