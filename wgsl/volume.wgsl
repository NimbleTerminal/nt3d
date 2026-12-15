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
const farAway: f32 = 1e30;
// inverse takes clip space to frame space, toLocal frame space to the
// volume's local coordinates, and toGrid those to grid coordinates. The
// spare component of each vector holds a scalar: eye.w is 1 for a
// perspective frame; right.w the mode, 0 MIP or 1 composite; up.w how many
// clip planes; forward.w 1 when the samples are signed; size.w the step, in
// local units. map is the range's low end, one over its width, a step in
// opacity lengths and section opacity. brick.x is a brick's edge, in cells.
// opacity packs the table's straight opacities four to a vector.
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
 clips: array<vec4<f32>, maxClips>,
 lut: array<vec4<f32>, lutSize>,
 opacity: array<vec4<f32>, lutQuarter>,
};
@group(0) @binding(0) var<uniform> v: VolumeUniforms;
@group(0) @binding(1) var sceneDepth: texture_depth_2d;
// BEGIN_FILTERED
@group(0) @binding(2) var samples: texture_3d<f32>;
@group(0) @binding(3) var sampleFilter: sampler;
// The sampler holds coordinates to the outermost sample centers.
fn field(g: vec3<f32>) -> vec2<f32> {
 let p = clamp(g, vec3<f32>(0.0), v.size.xyz - 1.0);
 return vec2<f32>(textureSampleLevel(samples, sampleFilter, (p + 0.5) / v.size.xyz, 0.0).r * 255.0, 1.0);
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
// BEGIN_LOADED
fn field(g: vec3<f32>) -> vec2<f32> {
 let last = v.size.xyz - 1.0;
 let p = clamp(g, vec3<f32>(0.0), last);
 let below = floor(p);
 let a = vec3<i32>(below);
 let b = min(a + 1, vec3<i32>(last));
 let f = p - below;
 let x00 = mix(stored(vec3<i32>(a.x, a.y, a.z)), stored(vec3<i32>(b.x, a.y, a.z)), f.x);
 let x10 = mix(stored(vec3<i32>(a.x, b.y, a.z)), stored(vec3<i32>(b.x, b.y, a.z)), f.x);
 let x01 = mix(stored(vec3<i32>(a.x, a.y, b.z)), stored(vec3<i32>(b.x, a.y, b.z)), f.x);
 let x11 = mix(stored(vec3<i32>(a.x, b.y, b.z)), stored(vec3<i32>(b.x, b.y, b.z)), f.x);
 return vec2<f32>(mix(mix(x00, x10, f.y), mix(x01, x11, f.y), f.z), 1.0);
}
// END_LOADED
// BEGIN_BRICKED
@group(0) @binding(3) var pages: texture_3d<u32>;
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
@fragment fn fs_volume(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
 let none = vec4<f32>(0.0);
 let dims = vec2<f32>(textureDimensions(sceneDepth));
 let ndc = vec2<f32>(2.0 * pos.x / dims.x - 1.0, 1.0 - 2.0 * pos.y / dims.y);
 let depth = textureLoad(sceneDepth, vec2<i32>(pos.xy), 0);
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
 var sectionT = 0.0;
 var sectionDir = 0.0;
 let clipCount = u32(v.up.w);
 for (var i = 0u; i < clipCount; i++) {
  let plane = v.clips[i];
  let a = dot(plane.xyz, ol) - plane.w;
  let b = dot(plane.xyz, dl);
  if i == 0u && v.map.w > 0.0 && b != 0.0 {sectionT = -a / b; sectionDir = b;}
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
 let n = i32(count);
 var last = n;
 if rest > 1e-4 * pace {last = n + 1;}
 let composite = v.right.w > 0.5;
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
  let read = field(start + along * at);
  if read.y == 0.0 {continue;}
  let s = read.x;
  if !composite {
   most = max(most, s);
   seen = true;
   continue;
  }
  let m = mapped(s);
  let rgba = transfer(m);
  var a = rgba.a;
  if w != 1.0 {a = stepOpacity(straightOpacity(m), w * v.map.z);}
  a *= through;
  color += rgba.rgb * a;
  through -= a;
  if through < OPAQUE {break;}
 }
 if !composite {
  if !seen {return none;}
  let rgba = transfer(mapped(most));
  color = rgba.rgb * rgba.a;
  through = 1.0 - rgba.a;
 }
 if sectionDir != 0.0 && sectionT >= t0 && sectionT <= t1 {
  let cut = field(og + dg * sectionT);
  if cut.y != 0.0 {
   let face = vec3<f32>(clamp((cut.x - v.map.x) * v.map.y, 0.0, 1.0));
   if sectionDir > 0.0 {color = mix(color, face, v.map.w);}
   else {color += face * v.map.w * through;}
   through *= 1.0 - v.map.w;
  }
 }
 return vec4<f32>(color, 1.0 - through);
}
