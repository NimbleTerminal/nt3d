# Volume labels

Overlay takes an unscaled slice and a matching plane of byte labels. Surface
extracts a selected label using binary marching cubes. Labels use the volume's
x-fastest order. Geometry includes the grid-to-local transform exactly once.
Add the resulting geometry beside the volume in a Scene. Surface closes the
outer boundary against background and rejects meshes beyond MeshIndexLimit.
The package is experimental, as volumes are.

`SurfaceGridWith` takes `Options`: `Smooth` passes take the steps off the
surface without shrinking it and give it shared corners with a normal at each;
`Simplify` merges the corners within cells of so many samples a side; and `Lo`
and `Hi` make one piece of the surface, the cubes from one to the other, which
joins its neighbors exactly. A surface kept in pieces is made again after a
brush stroke a piece at a time: `Pieces` says which pieces a changed box of
labels alters.

To draw labels without making a surface of them, give the labels to the volume
itself: `nt3d.NewVolumeLabels`, `Geometry.VolumeLabels` and
`VolumeStyle.Labels` mark them on sections and draw them in the volume, and
`VolumeLabels.Update` uploads only the box a brush changed. `nt3d.SectionCap`
closes a label's surface where a clip plane cuts it.
