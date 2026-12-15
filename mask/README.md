# Volume labels

Overlay takes an unscaled slice and a matching plane of byte labels. Surface
extracts a selected label using binary marching cubes. Labels use the volume's
x-fastest order. Geometry includes the grid-to-local transform exactly once.
Add the resulting geometry beside the volume in a Scene. Surface closes the
outer boundary against background and rejects meshes beyond MeshIndexLimit.
