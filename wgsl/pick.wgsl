// GPU picking (pick_gpu.go). A pick pass draws the frame's opaque meshes,
// boxes, GPU boxes and unsorted opaque points again, through the scene's
// vertex code, into an RGBA32Uint ID target of one pixel per pick (column),
// depth tested as the scene is. The draw's first vertex carries the column
// in its four high bits, as shadow faces do; u.picks[column] is the pick's
// pixel centre in the frame's NDC (xy) and the frame's size (zw), and
// pickClip maps that pixel to the column's whole one-pixel viewport,
// leaving z and w, and so depth, as the scene has them. Pixel sizes (point
// radii) come from u.viewport, the frame's, as in the scene pass.
//
// The ID is (tag | kind<<24, index, datum, depth bits): tag is the instance
// record's last element, the frame geometry index plus one (0 is a miss),
// kind the Primitive, index the triangle, box or point, and datum a GPU
// box record's b.w bits. Flat u32 vertex outputs carry it, so the pick adds
// no storage binding to any stage.
struct PickOut { @builtin(position) clip:vec4<f32>, @location(0) uv:vec2<f32>, @location(1) cut:f32, @location(2) @interpolate(flat) repeat:f32, @location(3) @interpolate(flat) full:f32, @location(4) @interpolate(flat) id:vec4<u32>, @location(5) world:vec3<f32>, @location(6) @interpolate(flat) cutSet:f32, @location(7) @interpolate(flat) layer:u32 };
const pickVertexMask:u32 = 0x0fffffffu;
fn pickOut(o:Out,vi:u32,slot:u32,kind:u32,index:u32,datum:u32)->PickOut {
 let p=u.picks[(vi>>28u)&7u];
 var r:PickOut;
 r.clip=vec4<f32>((o.clip.x-p.x*o.clip.w)*p.z,(o.clip.y-p.y*o.clip.w)*p.w,o.clip.z,o.clip.w);
 r.uv=o.uv;r.cut=o.cut;r.repeat=o.flags.y;r.full=o.flags.z;r.layer=o.layer;
 // A mesh's clip planes cut its picks as they cut its picture.
 r.world=o.world;r.cutSet=o.rect.w;
 r.id=vec4<u32>(min(u32(instances[slot].normal[3][3]),0xFFFFFFu)|(kind<<24u),index,datum,0u);
 return r;
}
@vertex fn vs_pick_mesh(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->PickOut {
 let v=vi&pickVertexMask;return pickOut(meshOutput(v,ii,1.0),vi,ii,1u,v/3u,v/3u);
}
@vertex fn vs_pick_texture(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->PickOut {
 let v=vi&pickVertexMask;return pickOut(mapOutput(v,ii,1.0),vi,ii,1u,v/3u,v/3u);
}
@vertex fn vs_pick_box(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->PickOut {
 let b=items[ii];return pickOut(boxOutput(vi&pickVertexMask,ii),vi,u32(b.color.w),2u,ii,bitcast<u32>(b.b.w));
}
// BEGIN_POINT_ONLY
// A point on top of everything is drawn, and depth tested, at the near
// plane; its ID carries its own depth, for its place. full, which only a
// cutout's texture reads, says it is one.
fn pickTop(o:PickOut)->PickOut {var r=o;r.full=select(0.0,1.0,onTop(instances[0].normal[3].z));return r;}
@vertex fn vs_pick_point(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->PickOut {
 return pickTop(pickOut(pointOutput(vi&pickVertexMask,ii),vi,0u,0u,ii,ii));
}
@vertex fn vs_pick_point_indexed(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->PickOut {
 let v=vi&pickVertexMask;let packed=order[ii];let idx=packed & 0xFFFFFFu;
 if idx>=run.count {var r:PickOut;r.clip=vec4<f32>(0.0,0.0,2.0,1.0);return r;}
 return pickTop(pickOut(pointOutput(v,packed),vi,0u,0u,idx,idx));
}
// END_POINT_ONLY
fn pickID(o:PickOut)->vec4<u32> {return vec4<u32>(o.id.xyz,bitcast<u32>(o.clip.z));}
@fragment fn fs_pick(o:PickOut)->@location(0) vec4<u32> {if clipCuts(u32(o.cutSet),o.world) {discard;} return pickID(o);}
// BEGIN_POINT_ONLY
@fragment fn fs_pick_point(o:PickOut)->@location(0) vec4<u32> {if dot(o.uv,o.uv)>1.0 {discard;} if clipCuts(u32(o.cutSet),o.world) {discard;}
 var id=pickID(o);
 if o.full>0.5 {let c=u.matrix*vec4<f32>(o.world,1.0);id.w=bitcast<u32>(c.z/c.w);}
 return id;}
// END_POINT_ONLY
// As fs_cutout: the texture's alpha against the threshold, here sampled at
// the pick pass's one sample a frame pixel.
@fragment fn fs_pick_cutout(o:PickOut)->@location(0) vec4<u32> {
 let k=1.0-o.full;
 let t=sampleMap(o.layer,o.uv,dpdx(o.uv)*k,dpdy(o.uv)*k,o.repeat);
 if t.a<o.cut {discard;}
 if clipCuts(u32(o.cutSet),o.world) {discard;}
 return pickID(o);
}
