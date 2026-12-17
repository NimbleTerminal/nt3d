// The volume shader: a ray marcher over a 3D texture of a Volume's samples,
// drawn as one triangle over the target and blended, premultiplied, over
// what the scene pass has drawn. It is a module of its own, its bindings
// from 0. fs_volume is volumeCaster.cast (volume_cast.go) written again:
// change both, and TestGPUVolume… compares them.
//
// The module is compiled once for each kind of sample texture. Between
// FILTERED markers is what an 8-bit volume held whole uses: an r8unorm
// texture the sampler filters. Between LOADED markers is what the others
// held whole use: samples read eight at a time and mixed here, since no
// 16-bit or float format that keeps every value is filterable on every
// device. They read an r16uint texture holding 16-bit samples' bits (UINT)
// or an r32float texture (FLOAT). Between BRICKED markers is what a volume
// drawn in bricks uses, whatever its format (UNORM for 8 bits): an atlas of
// bricks, each a brick's edge and one more samples a side, and a page table
// with a texel for each brick of the volume, holding the brick's slot in
// the atlas and whether the atlas has it. field is the sample at a grid
// position, and whether there is one: a brick the atlas does not have adds
// nothing to a ray.
const maxSteps: f32 = MAX_STEPS;
const lutSize: u32 = LUT_SIZE;
const lutQuarter: u32 = LUT_QUARTER;
const maxClips: u32 = MAX_CLIPS;
const maxSections: u32 = MAX_SECTIONS;
const slabSteps: f32 = SLAB_STEPS;
const maxEdges: u32 = MAX_EDGES;
const maxLabels: u32 = MAX_LABELS;
const halfLabels: u32 = HALF_LABELS;
const farAway: f32 = 1e30;
const scatterOrders: i32 = SCATTER_ORDERS;
// inverse takes clip space to frame space, toLocal frame space to the
// volume's local coordinates, and toGrid those to grid coordinates. The
// spare component of each vector holds a scalar: eye.w is 1 for a
// perspective frame; right.w the mode, 0 MIP or 1 composite; up.w how many
// clip planes; forward.w 1 when the samples are signed; size.w the step, in
// local units. map is the range's low end, one over its width, a step in
// opacity lengths and how many sections. brick.x is a brick's edge, in
// cells, brick.y is 1 when the frame works in linear light, and brick.z is
// how many samples a side one sample of a bricked volume's coarse copy
// stands for, or 0 when it has none;
// brick.w is how far every sample is blended toward the next volume's. opacity
// packs the table's straight opacities four to a vector.
//
// light is the direction toward the light, in the frame's space, or zero
// when the light is at the camera, with 1 in w when the volume is lit;
// shade its ambient, diffuse and specular strengths and its shininess; and
// edge one over the gradient that is lit in full, and how far the
// gradient thins the volume. sectionLut is the transfer function the
// sections take their color from.
//
// edge.z says how the draw's labels are drawn: 0 not at all, 1 on
// sections, 2 in the volume as well. labels is each label's color and how
// strongly it marks a section, negative when it marks its edge alone;
// solids is each label's opacity in the volume, straight and over one
// whole step, two labels to a vector.
//
// sun is the direction toward the light that scatters in the volume, in the
// frame's space, with 1 in w when any does; sunlight its strength in each
// color, and how strongly it scatters forward; and skylight and
// groundlight the strengths of the light from above and from below.
// skylight.w is 1 when rays may not leap through clear air.
//
// A Section is a plane the field is drawn on: its plane, as a clip plane
// is; look, its opacity, the offset of its slab's far face along the same
// normal, how the slab reduces its samples (0 mean, 1 largest, 2 smallest)
// and 1 when it takes the transfer function's color; window, its range's
// low end and one over its width; and tint, as encoded.
//
// An Edge is one line segment of an outline, on the screen: its ends in
// the frame's pixels and their depths, with half its width in a.w and, in
// b.w, twice the number of the outline it is part of, plus 1 if it shows
// through surfaces in front of it; and its color. view is the frame's size
// in pixels and how many edges there are.
struct Edge {
 a: vec4<f32>,
 b: vec4<f32>,
 color: vec4<f32>,
};
struct Section {
 plane: vec4<f32>,
 look: vec4<f32>,
 window: vec4<f32>,
 tint: vec4<f32>,
};
struct VolumeUniforms {
 inverse: mat4x4<f32>,
 toLocal: mat4x4<f32>,
 toGrid: mat4x4<f32>,
 eye: vec4<f32>,
 right: vec4<f32>,
 up: vec4<f32>,
 forward: vec4<f32>,
 size: vec4<f32>,
 map: vec4<f32>,
 brick: vec4<f32>,
 view: vec4<f32>,
 light: vec4<f32>,
 shade: vec4<f32>,
 edge: vec4<f32>,
 sun: vec4<f32>,
 sunlight: vec4<f32>,
 skylight: vec4<f32>,
 groundlight: vec4<f32>,
 clips: array<vec4<f32>, maxClips>,
 sections: array<Section, maxSections>,
 edges: array<Edge, maxEdges>,
 lut: array<vec4<f32>, lutSize>,
 sectionLut: array<vec4<f32>, lutSize>,
 labels: array<vec4<f32>, maxLabels>,
 solids: array<vec4<f32>, halfLabels>,
 opacity: array<vec4<f32>, lutQuarter>,
};
@group(0) @binding(0) var<uniform> v: VolumeUniforms;
@group(0) @binding(1) var sceneDepth: texture_depth_2d;
// The draw's labels, one a sample of the volume's grid, or a single zero
// when it has none: a label is its nearest sample's, never mixed.
@group(0) @binding(4) var labelField: texture_3d<u32>;
fn labelOf(c: vec3<i32>) -> i32 {
 return i32(textureLoad(labelField, clamp(c, vec3<i32>(0), vec3<i32>(v.size.xyz) - 1), 0).r);
}
// labelAt is the sample nearest grid coordinates, and its label in w.
fn labelAt(g: vec3<f32>) -> vec4<i32> {
 let c = vec3<i32>(clamp(g + 0.5, vec3<f32>(0.0), v.size.xyz - 1.0));
 return vec4<i32>(c, labelOf(c));
}
// mark lays a place's label over a section's color there.
fn mark(color: vec3<f32>, g: vec3<f32>) -> vec3<f32> {
 let at = labelAt(g);
 if at.w == 0 {return color;}
 let style = v.labels[at.w];
 var fill = style.a;
 if fill == 0.0 {return color;}
 if fill < 0.0 {
  // Its edge alone: a sample with a neighbor of another label.
  let c = at.xyz;
  if labelOf(c - vec3<i32>(1, 0, 0)) == at.w && labelOf(c + vec3<i32>(1, 0, 0)) == at.w &&
     labelOf(c - vec3<i32>(0, 1, 0)) == at.w && labelOf(c + vec3<i32>(0, 1, 0)) == at.w &&
     labelOf(c - vec3<i32>(0, 0, 1)) == at.w && labelOf(c + vec3<i32>(0, 0, 1)) == at.w {return color;}
  fill = -fill;
 }
 return mix(color, style.rgb, fill);
}
// The light over the volume, on a coarser grid of cells, or a single one when
// nothing scatters: the optical depth toward the sun; and in volumeAir how
// much of the light from above and from below gets there, and how many cells
// a ray may leap through clear air (clearAir in volume_scatter.go).
@group(1) @binding(0) var sunDepth: texture_3d<f32>;
@group(1) @binding(2) var volumeAir: texture_3d<f32>;
@group(1) @binding(1) var lightFilter: sampler;
// The same of the volume blended toward, when one is.
@group(2) @binding(0) var nextDepth: texture_3d<f32>;
@group(2) @binding(2) var nextAir: texture_3d<f32>;
// scatterPhase is how much of its light a place sends along a ray whose
// cosine with the direction to the light is c, next to an even scattering.
fn scatterPhase(g: f32, c: f32) -> f32 {
 let b = -0.35 * g;
 return 0.82 * (1.0 - g * g) / pow(1.0 + g * g - 2.0 * g * c, 1.5) + 0.18 * (1.0 - b * b) / pow(1.0 + b * b - 2.0 * b * c, 1.5);
}
// scattered is the light a white sample at grid coordinates sends to the
// eye, given what each order of scattering sends along the ray.
fn scattered(p: vec3<f32>, phases: vec4<f32>) -> vec3<f32> {
 let at = (p + 0.5) / v.size.xyz;
 var depth = textureSampleLevel(sunDepth, lightFilter, at, 0.0).r;
 var air = textureSampleLevel(volumeAir, lightFilter, at, 0.0).rg;
 if v.brick.w > 0.0 {
  depth = mix(depth, textureSampleLevel(nextDepth, lightFilter, at, 0.0).r, v.brick.w);
  air = mix(air, textureSampleLevel(nextAir, lightFilter, at, 0.0).rg, v.brick.w);
 }
 var direct = 0.0;
 var reach = 1.0;
 for (var i = 0; i < scatterOrders; i++) {
  direct += phases[i] * exp(-depth * reach);
  reach *= SCATTER_REACH;
 }
 return v.sunlight.rgb * direct + v.skylight.rgb * air.x + v.groundlight.rgb * air.y;
}
// BEGIN_FILTERED
@group(0) @binding(2) var samples: texture_3d<f32>;
@group(0) @binding(3) var sampleFilter: sampler;
// The sampler holds coordinates to the outermost sample centers.
@group(0) @binding(5) var nextSamples: texture_3d<f32>;
fn field(g: vec3<f32>) -> vec2<f32> {
 let p = (clamp(g, vec3<f32>(0.0), v.size.xyz - 1.0) + 0.5) / v.size.xyz;
 var s = textureSampleLevel(samples, sampleFilter, p, 0.0).r;
 if v.brick.w > 0.0 {s = mix(s, textureSampleLevel(nextSamples, sampleFilter, p, 0.0).r, v.brick.w);}
 return vec2<f32>(s * 255.0, 1.0);
}
// END_FILTERED
// BEGIN_UNORM
@group(0) @binding(2) var samples: texture_3d<f32>;
fn stored(c: vec3<i32>) -> f32 {return textureLoad(samples, c, 0).r * 255.0;}
// END_UNORM
// BEGIN_UINT
@group(0) @binding(2) var samples: texture_3d<u32>;
fn stored(c: vec3<i32>) -> f32 {
 let bits = textureLoad(samples, c, 0).r;
 if v.forward.w > 0.5 && bits >= 32768u {return f32(bits) - 65536.0;}
 return f32(bits);
}
// END_UINT
// BEGIN_FLOAT
@group(0) @binding(2) var samples: texture_3d<f32>;
fn stored(c: vec3<i32>) -> f32 {return textureLoad(samples, c, 0).r;}
// END_FLOAT
// BEGIN_COARSE_UNORM
@group(0) @binding(5) var coarseSamples: texture_3d<f32>;
fn coarseStored(c: vec3<i32>) -> f32 {return textureLoad(coarseSamples, c, 0).r * 255.0;}
// END_COARSE_UNORM
// BEGIN_COARSE_UINT
@group(0) @binding(5) var coarseSamples: texture_3d<u32>;
fn coarseStored(c: vec3<i32>) -> f32 {
 let bits = textureLoad(coarseSamples, c, 0).r;
 if v.forward.w > 0.5 && bits >= 32768u {return f32(bits) - 65536.0;}
 return f32(bits);
}
// END_COARSE_UINT
// BEGIN_COARSE_FLOAT
@group(0) @binding(5) var coarseSamples: texture_3d<f32>;
fn coarseStored(c: vec3<i32>) -> f32 {return textureLoad(coarseSamples, c, 0).r;}
// END_COARSE_FLOAT
// BEGIN_LOADED
// loaded is a sample, mixed with the one blended toward.
fn loaded(c: vec3<i32>) -> f32 {
 let s = stored(c);
 if v.brick.w > 0.0 {return mix(s, storedNext(c), v.brick.w);}
 return s;
}
fn field(g: vec3<f32>) -> vec2<f32> {
 let last = v.size.xyz - 1.0;
 let p = clamp(g, vec3<f32>(0.0), last);
 let below = floor(p);
 let a = vec3<i32>(below);
 let b = min(a + 1, vec3<i32>(last));
 let f = p - below;
 let x00 = mix(loaded(vec3<i32>(a.x, a.y, a.z)), loaded(vec3<i32>(b.x, a.y, a.z)), f.x);
 let x10 = mix(loaded(vec3<i32>(a.x, b.y, a.z)), loaded(vec3<i32>(b.x, b.y, a.z)), f.x);
 let x01 = mix(loaded(vec3<i32>(a.x, a.y, b.z)), loaded(vec3<i32>(b.x, a.y, b.z)), f.x);
 let x11 = mix(loaded(vec3<i32>(a.x, b.y, b.z)), loaded(vec3<i32>(b.x, b.y, b.z)), f.x);
 return vec2<f32>(mix(mix(x00, x10, f.y), mix(x01, x11, f.y), f.z), 1.0);
}
// BEGIN_NEXT_UINT
@group(0) @binding(5) var nextSamples: texture_3d<u32>;
fn storedNext(c: vec3<i32>) -> f32 {
 let bits = textureLoad(nextSamples, c, 0).r;
 if v.forward.w > 0.5 && bits >= 32768u {return f32(bits) - 65536.0;}
 return f32(bits);
}
// END_NEXT_UINT
// BEGIN_NEXT_FLOAT
@group(0) @binding(5) var nextSamples: texture_3d<f32>;
fn storedNext(c: vec3<i32>) -> f32 {return textureLoad(nextSamples, c, 0).r;}
// END_NEXT_FLOAT
// END_LOADED
// BEGIN_BRICKED
@group(0) @binding(3) var pages: texture_3d<u32>;
// Each brick's smallest and largest sample.
@group(0) @binding(6) var brickRanges: texture_3d<f32>;
// coarseField reads a brick the atlas does not hold from the volume's
// coarse copy: the means of every few samples each way, mixed within the
// brick's own part of the copy and never with a neighbor's, which may not
// be there, and held to the brick's own range, so that a brick the style
// leaves transparent stays so.
fn coarseField(p: vec3<f32>, brick: vec3<i32>) -> f32 {
 let factor = v.brick.z;
 let m = i32(v.brick.x / factor);
 let lo = brick * m;
 let hi = min(lo + m, vec3<i32>(textureDimensions(coarseSamples))) - 1;
 let at = clamp((p - (factor - 1.0) * 0.5) / factor, vec3<f32>(lo), vec3<f32>(hi));
 let below = floor(at);
 let a = vec3<i32>(below);
 let b = min(a + 1, hi);
 let f = at - below;
 let x00 = mix(coarseStored(vec3<i32>(a.x, a.y, a.z)), coarseStored(vec3<i32>(b.x, a.y, a.z)), f.x);
 let x10 = mix(coarseStored(vec3<i32>(a.x, b.y, a.z)), coarseStored(vec3<i32>(b.x, b.y, a.z)), f.x);
 let x01 = mix(coarseStored(vec3<i32>(a.x, a.y, b.z)), coarseStored(vec3<i32>(b.x, a.y, b.z)), f.x);
 let x11 = mix(coarseStored(vec3<i32>(a.x, b.y, b.z)), coarseStored(vec3<i32>(b.x, b.y, b.z)), f.x);
 let bounds = textureLoad(brickRanges, brick, 0).rg;
 return clamp(mix(mix(x00, x10, f.y), mix(x01, x11, f.y), f.z), bounds.x, bounds.y);
}
fn field(g: vec3<f32>) -> vec2<f32> {
 let last = v.size.xyz - 1.0;
 let p = clamp(g, vec3<f32>(0.0), last);
 let below = floor(p);
 let cell = vec3<i32>(below);
 let edge = i32(v.brick.x);
 // The brick that holds the cell: the last one also holds the grid's last
 // samples, which begin no cell.
 let brick = min(cell / edge, vec3<i32>(textureDimensions(pages)) - 1);
 let page = textureLoad(pages, brick, 0);
 if page.a == 0u {return vec2<f32>(0.0);}
 if page.a == 2u {
  if v.brick.z < 1.5 {return vec2<f32>(0.0);}
  return vec2<f32>(coarseField(p, brick), 1.0);
 }
 let a = vec3<i32>(page.rgb) * (edge + 1) + cell - brick * edge;
 let b = a + min(cell + 1, vec3<i32>(last)) - cell;
 let f = p - below;
 let x00 = mix(stored(vec3<i32>(a.x, a.y, a.z)), stored(vec3<i32>(b.x, a.y, a.z)), f.x);
 let x10 = mix(stored(vec3<i32>(a.x, b.y, a.z)), stored(vec3<i32>(b.x, b.y, a.z)), f.x);
 let x01 = mix(stored(vec3<i32>(a.x, a.y, b.z)), stored(vec3<i32>(b.x, a.y, b.z)), f.x);
 let x11 = mix(stored(vec3<i32>(a.x, b.y, b.z)), stored(vec3<i32>(b.x, b.y, b.z)), f.x);
 return vec2<f32>(mix(mix(x00, x10, f.y), mix(x01, x11, f.y), f.z), 1.0);
}
// END_BRICKED
@vertex fn vs_volume(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
 let x = f32((i << 1u) & 2u);
 let y = f32(i & 2u);
 return vec4<f32>(x * 2.0 - 1.0, y * 2.0 - 1.0, 0.0, 1.0);
}
// unproject takes a point of clip space to frame space; w is 0 where it is
// nowhere, as the far plane of a projection without one is.
fn unproject(ndc: vec2<f32>, z: f32) -> vec4<f32> {
 let p = v.inverse * vec4<f32>(ndc, z, 1.0);
 if !(p.w > 1e-30) {return vec4<f32>(0.0);}
 return vec4<f32>(p.xyz / p.w, 1.0);
}
// mapped is where a sample falls in the transfer function's table: the
// entry at or below it, and how far it is toward the next.
fn mapped(s: f32) -> vec2<f32> {
 let x = (s - v.map.x) * v.map.y;
 if !(x > 0.0) {return vec2<f32>(0.0);}
 if x >= 1.0 {return vec2<f32>(f32(lutSize - 2u), 1.0);}
 let at = x * f32(lutSize - 1u);
 let i = min(floor(at), f32(lutSize - 2u));
 return vec2<f32>(i, at - i);
}
fn transfer(m: vec2<f32>) -> vec4<f32> {
 let i = u32(m.x);
 return mix(v.lut[i], v.lut[i + 1u], m.y);
}
fn straightOpacity(m: vec2<f32>) -> f32 {
 let i = u32(m.x);
 let j = i + 1u;
 return mix(v.opacity[i / 4u][i % 4u], v.opacity[j / 4u][j % 4u], m.y);
}
// stepOpacity is what a stretch absorbs that is lengths times as long as
// one that absorbs a.
fn stepOpacity(a: f32, lengths: f32) -> f32 {
 if a >= 1.0 {return 1.0;}
 if !(a > 0.0) {return 0.0;}
 return 1.0 - pow(1.0 - a, lengths);
}
// working takes an encoded color to the light the frame works in.
fn working(c: vec3<f32>) -> vec3<f32> {
 if v.brick.y < 0.5 {return c;}
 return select(pow((c + 0.055) / 1.055, vec3<f32>(2.4)), c / 12.92, c <= vec3<f32>(0.04045));
}
// sectionColor is what section i shows where a ray, og + t·dg in grid
// coordinates with scale local units to a t, meets it from ta to tb: its
// color and opacity, the opacity 0 where there is no sample to show.
fn sectionColor(i: u32, og: vec3<f32>, dg: vec3<f32>, scale: f32, ta: f32, tb: f32) -> vec4<f32> {
 let s = v.sections[i];
 var value = 0.0;
 var seen = false;
 if tb > ta {
  let n = clamp(ceil((tb - ta) * scale / v.size.w), 1.0, slabSteps);
  var sum = 0.0;
  var count = 0.0;
  for (var k = 0.0; k < n; k += 1.0) {
   let read = field(og + dg * (ta + (tb - ta) * (k + 0.5) / n));
   if read.y == 0.0 {continue;}
   if !seen {value = read.x;}
   else if s.look.z == 1.0 {value = max(value, read.x);}
   else if s.look.z == 2.0 {value = min(value, read.x);}
   sum += read.x;
   count += 1.0;
   seen = true;
  }
  if seen && s.look.z == 0.0 {value = sum / count;}
 } else {
  let read = field(og + dg * ta);
  value = read.x;
  seen = read.y != 0.0;
 }
 if !seen {return vec4<f32>(0.0);}
 let x = clamp((value - s.window.x) * s.window.y, 0.0, 1.0);
 var rgb = working(x * s.tint.rgb);
 if s.look.w > 0.5 {
  let at = x * f32(lutSize - 1u);
  let below = min(floor(at), f32(lutSize - 2u));
  let entry = u32(below);
  rgb = mix(v.sectionLut[entry], v.sectionLut[entry + 1u], at - below).rgb * working(s.tint.rgb);
 }
 if v.edge.z > 0.5 {rgb = mark(rgb, og + dg * ta);}
 return vec4<f32>(rgb, s.look.x);
}
// lay puts an outline over a pixel, by how much of the pixel it covers.
fn lay(under: vec4<f32>, color: vec4<f32>, cover: f32) -> vec4<f32> {
 let a = color.a * cover;
 return vec4<f32>(color.rgb * a + under.rgb * (1.0 - a), a + under.a * (1.0 - a));
}
@fragment fn fs_volume(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
 let dims = vec2<f32>(textureDimensions(sceneDepth));
 let depth = textureLoad(sceneDepth, vec2<i32>(pos.xy), 0);
 var result = march(pos, dims, depth);
 // The outlines, over what the field added: each by how much of the pixel
 // its nearest segment covers, less where a surface is in front of it.
 let edgeCount = u32(v.view.z);
 if edgeCount == 0u {return result;}
 let at = pos.xy * v.view.xy / dims;
 var cover = 0.0;
 for (var i = 0u; i < edgeCount; i++) {
  let e = v.edges[i];
  if i > 0u && floor(v.edges[i - 1u].b.w / 2.0) != floor(e.b.w / 2.0) {
   result = lay(result, v.edges[i - 1u].color, cover);
   cover = 0.0;
  }
  let d = e.b.xy - e.a.xy;
  let l = dot(d, d);
  var u = 0.0;
  if l > 0.0 {u = clamp(dot(at - e.a.xy, d) / l, 0.0, 1.0);}
  var k = clamp(e.a.w + 0.5 - length(at - (e.a.xy + u * d)), 0.0, 1.0);
  let through = e.b.w - 2.0 * floor(e.b.w / 2.0) > 0.5;
  if k > 0.0 && !through && e.a.z + u * (e.b.z - e.a.z) - EDGE_BIAS > depth {k = 0.0;}
  cover = max(cover, k);
 }
 return lay(result, v.edges[edgeCount - 1u].color, cover);
}
// march is what the field and its sections add to a pixel.
fn march(pos: vec4<f32>, dims: vec2<f32>, depth: f32) -> vec4<f32> {
 let none = vec4<f32>(0.0);
 let ndc = vec2<f32>(2.0 * pos.x / dims.x - 1.0, 1.0 - 2.0 * pos.y / dims.y);
 let near = unproject(ndc, 0.0);
 if near.w == 0.0 {return none;}
 // The ray, in frame space, and the stretch of it between the near plane
 // and whatever stops it.
 var origin = near.xyz;
 var dir = vec3<f32>(0.0);
 var t0 = 0.0;
 var t1 = farAway;
 if v.eye.w > 0.5 {
  origin = v.eye.xyz;
  dir = normalize(v.forward.xyz + v.right.xyz * ndc.x + v.up.xyz * ndc.y);
  t0 = max(0.0, dot(near.xyz - origin, dir));
 } else {
  var ahead = unproject(ndc, 1.0);
  if ahead.w == 0.0 {ahead = unproject(ndc, 0.5);}
  if ahead.w == 0.0 {return none;}
  dir = normalize(ahead.xyz - near.xyz);
 }
 let stop = unproject(ndc, min(depth, 1.0));
 if stop.w != 0.0 {t1 = dot(stop.xyz - origin, dir);}
 let ol = (v.toLocal * vec4<f32>(origin, 1.0)).xyz;
 let dl = (v.toLocal * vec4<f32>(dir, 0.0)).xyz;
 let clipCount = u32(v.up.w);
 for (var i = 0u; i < clipCount; i++) {
  let plane = v.clips[i];
  let a = dot(plane.xyz, ol) - plane.w;
  let b = dot(plane.xyz, dl);
  if b > 0.0 {t0 = max(t0, -a / b);}
  else if b < 0.0 {t1 = min(t1, -a / b);}
  else if a < 0.0 {return none;}
 }
 let og = (v.toGrid * vec4<f32>(ol, 1.0)).xyz;
 let dg = (v.toGrid * vec4<f32>(dl, 0.0)).xyz;
 // The field's box, in grid coordinates: half a voxel beyond the samples.
 let lo = vec3<f32>(-0.5);
 let hi = v.size.xyz - 0.5;
 for (var k = 0; k < 3; k++) {
  if dg[k] == 0.0 {
   if og[k] < lo[k] || og[k] > hi[k] {return none;}
  } else {
   let ta = (lo[k] - og[k]) / dg[k];
   let tb = (hi[k] - og[k]) / dg[k];
   t0 = max(t0, min(ta, tb));
   t1 = min(t1, max(ta, tb));
  }
 }
 let scale = sqrt(dot(dl, dl)); // Local units for each unit of t.
 if !(t1 > t0) || !(scale > 0.0) {return none;}
 // Whole steps, sampled at their middles, then what is left over as one
 // shorter step; or, for a stretch of more than maxSteps, that many longer.
 let pace = v.size.w;
 let span = (t1 - t0) * scale;
 var stride = pace;
 var count = span / pace;
 var weight = 1.0;
 var rest = 0.0;
 if count >= maxSteps {
  count = maxSteps;
  stride = span / maxSteps;
  weight = stride / pace;
 } else {
  count = floor(count);
  rest = span - count * stride;
 }
 let start = og + dg * t0;
 let along = dg / scale;
 // The sections the ray meets between its ends, nearest first: each one's
 // index, where it is met (ta to tb) and how far that is from the start.
 var hits: array<vec4<f32>, maxSections>;
 var hitCount = 0u;
 let sectionCount = u32(v.map.w);
 for (var i = 0u; i < sectionCount; i++) {
  let plane = v.sections[i].plane;
  let far = v.sections[i].look.y;
  let a = dot(plane.xyz, ol);
  let b = dot(plane.xyz, dl);
  if b == 0.0 {continue;}
  let ua = -(a - plane.w) / b;
  let ub = -(a - far) / b;
  var ta = min(ua, ub);
  var tb = max(ua, ub);
  if far == plane.w {
   if !(ta >= t0 && ta <= t1) {continue;}
  } else {
   ta = max(ta, t0);
   tb = min(tb, t1);
   if !(tb > ta) {continue;}
  }
  var at = hitCount;
  while at > 0u && hits[at - 1u].y > ta {
   hits[at] = hits[at - 1u];
   at -= 1u;
  }
  hits[at] = vec4<f32>(f32(i), ta, tb, (ta - t0) * scale);
  hitCount += 1u;
 }
 var next = 0u;
 let n = i32(count);
 var last = n;
 if rest > 1e-4 * pace {last = n + 1;}
 let composite = v.right.w > 0.5;
 let lit = v.light.w > 0.5;
 let toEye = -dir;
 let gradLocal = mat3x3<f32>(v.toGrid[0].xyz, v.toGrid[1].xyz, v.toGrid[2].xyz);
 let gradWorld = mat3x3<f32>(v.toLocal[0].xyz, v.toLocal[1].xyz, v.toLocal[2].xyz);
 let scatters = v.sun.w > 0.5;
 var phases = vec4<f32>(0.0);
 if scatters {
  let c = clamp(dot(dir, v.sun.xyz), -1.0, 1.0);
  var gain = 1.0;
  var g = v.sunlight.w;
  for (var i = 0; i < scatterOrders; i++) {
   phases[i] = gain * scatterPhase(g, c);
   gain *= SCATTER_GAIN;
   g *= SCATTER_SPREAD;
  }
 }
 // Cells of the light to a step, along the axis a ray crosses most of them
 // on, or 0 where it may not leap: a label's own haze is in no grid.
 var cells = 0.0;
 if scatters && v.edge.z < 1.5 && v.skylight.w < 0.5 {
  let each = abs(along) * stride * vec3<f32>(textureDimensions(volumeAir)) / v.size.xyz;
  cells = max(max(each.x, max(each.y, each.z)), 1e-6);
 }
 var most = -3.0e38;
 var seen = false;
 var through = 1.0;
 var color = vec3<f32>(0.0);
 for (var i = 0; i < last; i++) {
  var at = (f32(i) + 0.5) * stride;
  var w = weight;
  if i == n {
   at = f32(n) * stride + rest / 2.0;
   w = rest / pace;
  }
  // The sections the walk has reached: a maximum met before one is laid
  // first, then the section, over what is behind.
  var opaque = false;
  while next < hitCount && hits[next].w <= at {
   if seen {
    let rgba = transfer(mapped(most));
    color += rgba.rgb * rgba.a * through;
    through -= rgba.a * through;
    most = -3.0e38;
    seen = false;
   }
   let h = hits[next];
   let rgba = sectionColor(u32(h.x), og, dg, scale, h.y, h.z);
   color += rgba.rgb * rgba.a * through;
   through -= rgba.a * through;
   next += 1u;
   if through < OPAQUE {opaque = true; break;}
  }
  if opaque {break;}
  if v.edge.z > 1.5 {
   // A label drawn in the volume: a haze of its color, in front of the
   // field at the same place.
   let here = labelAt(start + along * at);
   if here.w != 0 {
    let pair = v.solids[here.w / 2];
    var solid = pair.xy;
    if (here.w & 1) == 1 {solid = pair.zw;}
    if solid.x > 0.0 {
     var la = solid.y;
     if w != 1.0 {la = stepOpacity(solid.x, w * v.map.z);}
     la *= through;
     color += v.labels[here.w].rgb * la;
     through -= la;
    }
   }
  }
  let read = field(start + along * at);
  if read.y == 0.0 {continue;}
  let s = read.x;
  if !composite {
   most = max(most, s);
   seen = true;
   continue;
  }
  let m = mapped(s);
  var rgba = transfer(m);
  var a = rgba.a;
  if w != 1.0 {a = stepOpacity(straightOpacity(m), w * v.map.z);}
  if cells > 0.0 && a == 0.0 {
   let here = (start + along * at + 0.5) / v.size.xyz;
   var clear = textureSampleLevel(volumeAir, lightFilter, here, 0.0).b;
   if v.brick.w > 0.0 {clear = min(clear, textureSampleLevel(nextAir, lightFilter, here, 0.0).b);}
   i += i32(clear / cells);
   continue;
  }
  if lit && a > 0.0 {
   // The field's gradient here, by central differences a sample to
   // either side, over what the field's edge leaves of them.
   let p = start + along * at;
   let edgeOfField = v.size.xyz - 1.0;
   var g = vec3<f32>(0.0);
   for (var k = 0; k < 3; k++) {
    var axis = vec3<f32>(0.0);
    axis[k] = 1.0;
    let lo = clamp(p[k] - 1.0, 0.0, edgeOfField[k]);
    let hi = clamp(p[k] + 1.0, 0.0, edgeOfField[k]);
    if !(hi > lo) {continue;}
    let below = field(p + axis * (lo - p[k]));
    let above = field(p + axis * (hi - p[k]));
    var fb = s;
    var fa = s;
    if below.y != 0.0 {fb = below.x;}
    if above.y != 0.0 {fa = above.x;}
    g[k] = (fa - fb) / (hi - lo);
   }
   // Taken to local coordinates, where its steepness is measured, and
   // on to the frame's space, where it meets the light.
   let local = g * gradLocal;
   let steep = min(length(local) * v.edge.x, 1.0);
   if v.edge.y > 0.0 {a = stepOpacity(straightOpacity(m) * (1.0 - v.edge.y * (1.0 - steep)), w * v.map.z);}
   if steep > 0.0 {
    let n = normalize(local * gradWorld);
    var l = v.light.xyz;
    if dot(l, l) == 0.0 {l = toEye;}
    let shade = v.shade.x + v.shade.y * abs(dot(n, l));
    var gloss = 0.0;
    if v.shade.z > 0.0 {gloss = v.shade.z * pow(abs(dot(n, normalize(l + toEye))), v.shade.w);}
    rgba = vec4<f32>(rgba.rgb * (1.0 + (shade - 1.0) * steep) + gloss * steep, rgba.a);
   }
  }
  if scatters && a > 0.0 {rgba = vec4<f32>(rgba.rgb * scattered(start + along * at, phases), rgba.a);}
  a *= through;
  color += rgba.rgb * a;
  through -= a;
  if through < OPAQUE {break;}
 }
 if seen {
  let rgba = transfer(mapped(most));
  color += rgba.rgb * rgba.a * through;
  through -= rgba.a * through;
 }
 while next < hitCount && through >= OPAQUE {
  let h = hits[next];
  let rgba = sectionColor(u32(h.x), og, dg, scale, h.y, h.z);
  color += rgba.rgb * rgba.a * through;
  through -= rgba.a * through;
  next += 1u;
 }
 return vec4<f32>(color, 1.0 - through);
}
