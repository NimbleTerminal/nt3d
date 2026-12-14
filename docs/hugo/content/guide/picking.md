---
title: "Picking"
weight: 80
---

# Picking

`Scene.Pick` finds what lies under a point on the screen: the node, the kind and index of the primitive, your application's datum ID, and the world position hit. In the [widget](../widget/), a click sends you a `PickMsg` with the same answer.

```go
hit := scene.Pick(camera, frame, x, y, tolerance)
if hit != nil {
	fmt.Println(hit.Name, hit.Index, hit.Position)
}
```

- `hit.Data` is whatever you attached to the node with [`SetNodeData`](../scenes/#nodes), so a hit leads straight to your own record.
- Meshes are hit on their front faces (or both faces when [`Material.DoubleSided`](../materials/#textures) is set). Picking sees through a cutout's holes to what's behind them, and treats transparent surfaces as solid.
- Hidden nodes, and nodes outside the view, are never hit.
- Points, boxes, and lines are tested one by one. A draw whose points cannot reach the pixel, by its bounds, is skipped whole, so a frame of many clouds, such as streamed splat tiles, tests only the ones under the cursor. A picker of your own can make the same test: `frame.PointsReach(i, x, y, tolerance)` says whether any point of `frame.Draws[i]` may be picked at the pixel. False is certain, so those points need not be looked at; true means look.
- `Scene.TryPick(camera, frame, x, y, tolerance)` performs the same CPU pick and also returns an error when a candidate draw had its CPU geometry or cutout/sprite texture freed by [`GPUSession.SetReleaseCPU`](../host-gpu/#releasing-cpu-copies-setreleasecpu) (`errors.Is(err, nt3d.ErrCPUReleased)`) or when `frame.DrawOrder` is not a valid permutation (`Scene.Pick` returns `nil` in both cases rather than panicking or hitting behind a released node).

A [`GPUSession`](../rendering/#host-owned-gpu-targets-gpusession) can also ask the GPU, asynchronously, what its frame shows at a pixel: `RequestPick`, `MarkSubmitted` and `PollPick`, which see boxes and opaque points whose records only the GPU holds. See [GPU picking](../host-gpu/#gpu-picking).

## Fast picking on big meshes

Testing every triangle takes a few milliseconds even for a 1.5-million-triangle mesh, so a click is answered at once. The first pick of a mesh over 256 triangles also starts building an index (a bounding volume hierarchy) in the background, and after that picks, such as following the mouse for hover, take about a microsecond (`Scene.WarmPickIndices()` starts building indexes for all eligible static meshes ahead of the first click and returns a channel that closes when finished). The index lasts until the node's geometry changes.

An index takes about 28 bytes a triangle. Where picks are rare, `Scene.SetPickIndexing(false)` turns indexing off, and `Scene.SetNodePickIndexing(id, false)` turns it off for one node, such as terrain that's never picked.

<img class="poster" src="../../posters/large.png" alt="A lumpy gray asteroid lit from one side">

The [dense mesh demo](../demos/#dense-mesh) picks triangles on a 735,000-triangle asteroid; `i` turns indexing off to compare.
