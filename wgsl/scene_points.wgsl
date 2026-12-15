// BEGIN_POINT_ONLY
// Sprite atlas cells sample level zero and clamp to texel centers, so bilinear
// filtering cannot leak neighboring frames into a sprite.
fn spriteOutput(vi:u32,packed:u32)->Out {
 // A sprite's rectangle takes rect: its clip set moves to flags.w.
 var o=pointOutput(vi,packed);o.flags.w=o.rect.w;o.rect=items[packed & 0xFFFFFFu].a;
 o.uv=vec2<f32>((o.uv.x+1.0)*0.5,(1.0-o.uv.y)*0.5);return o;
}
@vertex fn vs_sprite(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->Out {return spriteOutput(vi,ii);}
@vertex fn vs_sprite_sorted(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->Out {return spriteOutput(vi,order[run.start+ii]);}
fn spriteSample(o:Out)->vec4<f32> {
 let halfTexel=0.5/vec2<f32>(textureDimensions(mapTexture));
 let uv=clamp(o.rect.xy+o.uv*o.rect.zw,o.rect.xy+halfTexel,o.rect.xy+o.rect.zw-halfTexel);
 return textureSampleLevel(mapTexture,mapSampler,uv,0.0);
}
@fragment fn fs_sprite(o:Out)->@location(0) vec4<f32> {
 let t=spriteSample(o);if t.a<0.5 {discard;}
 if clipCuts(u32(o.flags.w),o.world) {discard;}
 return vec4<f32>(finish(o,mapColor(t.rgb)*o.color.rgb),1.0);
}
@fragment fn fs_sprite_alpha(o:Out)->@location(0) vec4<f32> {
 let t=spriteSample(o);if clipCuts(u32(o.flags.w),o.world) {discard;}
 return vec4<f32>(finish(o,mapColor(t.rgb)*o.color.rgb),t.a*(o.cut*softIntersection(o)));
}
@fragment fn fs_sprite_add(o:Out)->@location(0) vec4<f32> {
 let t=spriteSample(o);if clipCuts(u32(o.flags.w),o.world) {discard;}
 return vec4<f32>(mapColor(t.rgb)*o.color.rgb,t.a*(o.cut*softIntersection(o))*(1.0-fogAmount(o.world)));
}

// Covariance axes share the sprite auxiliary buffer, or for compact records
// (the SH header's flag) are nine halves, two a word, six words a splat.
// Project each axis by the homogeneous Jacobian, then use a Cholesky factor
// for the ellipse.
@group(0) @binding(7) var<storage,read> compactAxes:array<u32>;
@vertex fn vs_gaussian(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->Out {
 // The order's top byte is the splat's cluster fraction drawn, in 1/255ths:
 // a thinned cluster's splats grow by 1/sqrt of it to keep its coverage.
 let packed=order[run.start+ii];let index=packed & 0xFFFFFFu;let p=points[index];
 var lodScale=1.0; // Exactly, at full size.
 if (packed>>24u)<255u {lodScale=inverseSqrt(max(f32(packed>>24u),1.0)/255.0);}
 let compact=gaussianSH[11]>0.5;
 var vectors:array<vec3<f32>,3>;
 if compact {
  let at=index*6u;
  let h0=unpack2x16float(compactAxes[at]);let h1=unpack2x16float(compactAxes[at+1u]);let h2=unpack2x16float(compactAxes[at+2u]);
  let h3=unpack2x16float(compactAxes[at+3u]);let h4=unpack2x16float(compactAxes[at+4u]);
  vectors=array<vec3<f32>,3>(vec3<f32>(h0.x,h0.y,h1.x),vec3<f32>(h1.y,h2.x,h2.y),vec3<f32>(h3.x,h3.y,h4.x));
 } else {
  let axes=items[index];
  vectors=array<vec3<f32>,3>(axes.a.xyz,axes.b.xyz,axes.color.xyz);
 }
 for(var k=0u;k<3u;k++) {vectors[k]*=lodScale;}
 var o=pointOutput(vi,index);
 if gaussianSH[9]>0.0 {o.color=vec4<f32>(gaussianSHColor(index,o.world),1.0);}
 let m=u.matrix*instances[0].world;
 let center=m*vec4<f32>(p.x,p.y,p.z,1.0);
 if center.w<=0.0 || center.z<0.0 || center.z>center.w {o.clip=vec4<f32>(2.0,2.0,2.0,1.0);return o;}
 var cov=vec3<f32>(0.3,0.0,0.3);
 for(var k=0u;k<3u;k++) {
  let d=m*vec4<f32>(vectors[k],0.0);
  let s=(d.xy-center.xy/center.w*d.w)/center.w*u.viewport.xy*0.5;
  cov+=vec3<f32>(s.x*s.x,s.x*s.y,s.y*s.y);
 }
 let a=sqrt(cov.x);let b=cov.y/a;let c=sqrt(max(cov.z-b*b,0.000001));
 let scale=min(1.0,maxPointPixels/(3.0*sqrt(max(cov.x,cov.z))));
 let q=o.uv*3.0;
 let offset=vec2<f32>(a*q.x,b*q.x+c*q.y)*scale;
 o.clip=vec4<f32>(center.xy+offset*2.0/u.viewport.xy*center.w,center.zw);
 return o;
}
@fragment fn fs_gaussian(o:Out)->@location(0) vec4<f32> {
 let r2=dot(o.uv,o.uv);if r2>1.0 {discard;}
 return vec4<f32>(finish(o,o.color.rgb),min(0.99,o.cut)*softIntersection(o)*exp(-4.5*r2));
}

// The SH header and coefficients, and compact clouds' SH bytes: the layout
// is described with gaussianSHValue, which reads them.
@group(0) @binding(5) var<storage,read> gaussianSH:array<f32>;
@group(0) @binding(8) var<storage,read> compactSH:array<u32>;
// gaussianSHColor is a splat's color seen from the eye: its harmonics along
// the ray to it, in the cloud's own space, posterized and decoded.
fn gaussianSHColor(index:u32,world:vec3<f32>)->vec3<f32> {
 var ray=u.forward.xyz;if u.eye.w>0.5 {ray=world-u.eye.xyz;}
 let n=instances[0].normal;
 let local=transpose(mat3x3<f32>(n[0].xyz,n[1].xyz,n[2].xyz))*ray;
 return decode(posterizePoint(max(gaussianSHValue(index,local),vec3<f32>(0.0)),instances[0].toonStyle.z));
}
// A splat of the frame's shared slot was resolved once, by the resolve pass
// (splat_resolve.wgsl), into eight words bound in place of compact axes:
// its world position, its soft-intersection distance, its color before
// posterizing and its alpha as halves, the Cholesky factor of its ellipse on
// screen, in pixels, and its cloud's toon bands. The order holds the index
// of its record. An alpha of zero marks one culled.
@vertex fn vs_gaussian_resolved(@builtin(vertex_index) vi:u32,@builtin(instance_index) ii:u32)->Out {
 var corners=array<vec2<f32>,6>(vec2<f32>(-1.,-1.),vec2<f32>(1.,-1.),vec2<f32>(1.,1.),vec2<f32>(-1.,-1.),vec2<f32>(1.,1.),vec2<f32>(-1.,1.));
 let at=order[run.start+ii]*8u;
 let world=vec3<f32>(bitcast<f32>(compactAxes[at]),bitcast<f32>(compactAxes[at+1u]),bitcast<f32>(compactAxes[at+2u]));
 let rg=unpack2x16float(compactAxes[at+4u]);let ba=unpack2x16float(compactAxes[at+5u]);
 let ab=unpack2x16float(compactAxes[at+6u]);let cb=unpack2x16float(compactAxes[at+7u]);
 var o:Out;o.uv=corners[vi];o.flags=vec4<f32>(1.0,0.0,0.0,0.0);o.world=world;o.cut=ba.y;
 o.color=vec4<f32>(decode(posterizePoint(vec3<f32>(rg.x,rg.y,ba.x),cb.y)),1.0);
 o.optics=vec4<f32>(0.0,0.0,bitcast<f32>(compactAxes[at+3u]),0.0);
 let center=u.matrix*vec4<f32>(world,1.0);
 if ba.y<=0.0 || center.w<=0.0 {o.clip=vec4<f32>(2.0,2.0,2.0,1.0);return o;}
 let q=o.uv*3.0;
 let offset=vec2<f32>(ab.x*q.x,ab.y*q.x+cb.x*q.y);
 o.clip=vec4<f32>(center.xy+offset*2.0/u.viewport.xy*center.w,center.zw);
 return o;
}
// END_POINT_ONLY

