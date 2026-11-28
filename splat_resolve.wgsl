// Copyright (c) 2026 Neomantra Corp.
// The frame's splat resolve. The Gaussian clouds of a frame are keyed as one
// (blendPlan.keySlots), so that they sort splat by splat, and a run of the
// sorted order then mixes clouds: no one cloud's buffers can be bound to draw
// it. So each selected splat of each such cloud is resolved here, once a
// frame, into a record the draw reads in sorted order (vs_gaussian_resolved):
// its world position, its soft-intersection distance, its color along the
// ray from the eye with its harmonics evaluated, its alpha, the Cholesky
// factor of its ellipse on screen, and its cloud's toon bands. It is the
// work vs_gaussian does six times a splat, done once.
//
// resolve takes a cloud that draws every point, 64 a workgroup; a clustered
// cloud's resolveClustered one range of its selection a workgroup, as the
// sort's keysClustered does. Both write records in the order the keys are
// written, from params.base. What precedes this file declares maxPointPixels
// and the harmonics (nt3d/sh's and wgsl/scene_splat_sh.wgsl).
// A cloud's parameters: its space to clip space and to the frame's world;
// the first three columns of its instance record's normal matrix; the eye,
// with whether the view is a perspective in w; the view direction, for an
// orthographic view; the target's size in pixels, then the cloud's toon
// bands and its soft distance; and what to resolve, as the sort's key pass
// is told it.
struct ResolveParams {
 matrix:mat4x4<f32>,
 world:mat4x4<f32>,
 normal0:vec4<f32>,
 normal1:vec4<f32>,
 normal2:vec4<f32>,
 eye:vec4<f32>,
 forward:vec4<f32>,
 viewport:vec4<f32>,
 base:u32, count:u32, rangeBase:u32, rangeCount:u32,
};
struct PointRecord { x:f32, y:f32, z:f32, radius:f32, color:u32 };
struct LODRange { first:u32, count:u32, outBase:u32, f8:u32 };
struct Item { a:vec4<f32>, b:vec4<f32>, color:vec4<f32> };

const fold=65535u;

@group(0) @binding(0) var<uniform> rp:ResolveParams;
@group(0) @binding(1) var<storage,read> points:array<PointRecord>;
@group(0) @binding(2) var<storage,read> order:array<u32>;
@group(0) @binding(3) var<storage,read> ranges:array<LODRange>;
@group(0) @binding(4) var<storage,read> gaussianSH:array<f32>;
@group(0) @binding(5) var<storage,read> compactAxes:array<u32>;
@group(0) @binding(6) var<storage,read> compactSH:array<u32>;
@group(0) @binding(7) var<storage,read> preciseAxes:array<Item>;
@group(0) @binding(8) var<storage,read_write> resolved:array<u32>;

// resolveSplat writes the record of the cloud's point index, drawn at the
// fraction f8 of its cluster (255 the whole), as record out.
fn resolveSplat(index:u32,f8:u32,out:u32) {
 let p=points[index];
 var lodScale=1.0; // Exactly, at full size.
 if f8<255u {lodScale=inverseSqrt(max(f32(f8),1.0)/255.0);}
 var vectors:array<vec3<f32>,3>;
 if gaussianSH[11]>0.5 {
  let at=index*6u;
  let h0=unpack2x16float(compactAxes[at]);let h1=unpack2x16float(compactAxes[at+1u]);let h2=unpack2x16float(compactAxes[at+2u]);
  let h3=unpack2x16float(compactAxes[at+3u]);let h4=unpack2x16float(compactAxes[at+4u]);
  vectors=array<vec3<f32>,3>(vec3<f32>(h0.x,h0.y,h1.x),vec3<f32>(h1.y,h2.x,h2.y),vec3<f32>(h3.x,h3.y,h4.x));
 } else {
  let axes=preciseAxes[index];
  vectors=array<vec3<f32>,3>(axes.a.xyz,axes.b.xyz,axes.color.xyz);
 }
 let local=vec4<f32>(p.x,p.y,p.z,1.0);
 let world=(rp.world*local).xyz;
 let center=rp.matrix*local;
 let c=vec4<f32>(f32(p.color&255u),f32((p.color>>8u)&255u),f32((p.color>>16u)&255u),f32(p.color>>24u))/255.0;
 var rgb=c.rgb;
 if gaussianSH[9]>0.0 {
  var ray=rp.forward.xyz;if rp.eye.w>0.5 {ray=world-rp.eye.xyz;}
  let toLocal=transpose(mat3x3<f32>(rp.normal0.xyz,rp.normal1.xyz,rp.normal2.xyz));
  // Held to what a half holds: harmonics may run far past 1.
  rgb=min(max(gaussianSHValue(index,toLocal*ray),vec3<f32>(0.0)),vec3<f32>(60000.0));
 }
 var alpha=c.a;var factor=vec3<f32>(0.0);
 if center.w<=0.0 || center.z<0.0 || center.z>center.w {
  alpha=0.0; // Culled: the draw reads a zero alpha as nothing to draw.
 } else {
  var cov=vec3<f32>(0.3,0.0,0.3);
  for(var k=0u;k<3u;k++) {
   let d=rp.matrix*vec4<f32>(vectors[k]*lodScale,0.0);
   let s=(d.xy-center.xy/center.w*d.w)/center.w*rp.viewport.xy*0.5;
   cov+=vec3<f32>(s.x*s.x,s.x*s.y,s.y*s.y);
  }
  let a=sqrt(cov.x);let b=cov.y/a;let cc=sqrt(max(cov.z-b*b,0.000001));
  factor=vec3<f32>(a,b,cc)*min(1.0,maxPointPixels/(3.0*sqrt(max(cov.x,cov.z))));
 }
 let at=out*8u;
 resolved[at]=bitcast<u32>(world.x);resolved[at+1u]=bitcast<u32>(world.y);resolved[at+2u]=bitcast<u32>(world.z);
 resolved[at+3u]=bitcast<u32>(rp.viewport.w);
 resolved[at+4u]=pack2x16float(rgb.xy);resolved[at+5u]=pack2x16float(vec2<f32>(rgb.z,alpha));
 resolved[at+6u]=pack2x16float(factor.xy);resolved[at+7u]=pack2x16float(vec2<f32>(factor.z,rp.viewport.z));
}

@compute @workgroup_size(64) fn resolve(@builtin(workgroup_id) wg:vec3<u32>, @builtin(local_invocation_id) lid:vec3<u32>) {
 let i=(wg.x+wg.y*fold)*64u+lid.x;
 if i>=rp.count { return; }
 resolveSplat(i,255u,rp.base+i);
}

@compute @workgroup_size(64) fn resolveClustered(@builtin(workgroup_id) wg:vec3<u32>, @builtin(local_invocation_id) lid:vec3<u32>) {
 let r=wg.x+wg.y*fold;
 if r>=rp.rangeCount { return; }
 let rg=ranges[rp.rangeBase+r];
 for (var j=lid.x; j<rg.count; j+=64u) {
  resolveSplat(order[rg.first+j],rg.f8,rp.base+rg.outBase+j);
 }
}
