// BEGIN_POINT_ONLY
// A Gaussian cloud's spherical harmonics, read by the scene shader and by the
// frame's splat resolve pass alike: each declares gaussianSH and compactSH at
// bindings of its own.
//
// Header, 16 floats: [0..8] the 3x3 SH-from-local transform; [9] RGB
// entries a point at its own (1 with a palette); [10] coefficients evaluated;
// [11] the layout flag (1 compact, 0 precise); [12] palette centroids (0
// without one); [13] the labels' byte offset at binding 8; [14] the
// palette's offset, bytes at binding 8 (compact) or a float index here
// (precise); [15] 0. Precise coefficients follow it as packed RGB floats in
// point-major order, then a precise palette's, centroid-major; compact ones
// are bytes in the same order at binding 8, SPZ-quantized, then 16-bit
// labels and the palette's band bytes. A coefficient k at or past [9] is
// coefficient k-1 of the splat's labelled centroid.
fn compactSHByte(at:u32)->f32 {return f32((compactSH[at/4u]>>(8u*(at%4u)))&255u);}
// gaussianSHValue is a splat's color along a ray to it, given in the cloud's
// own space: 0.5 plus its harmonics, not clamped, posterized, or decoded.
fn gaussianSHValue(index:u32,local:vec3<f32>)->vec3<f32> {
 let m=mat3x3<f32>(vec3<f32>(gaussianSH[0],gaussianSH[1],gaussianSH[2]),vec3<f32>(gaussianSH[3],gaussianSH[4],gaussianSH[5]),vec3<f32>(gaussianSH[6],gaussianSH[7],gaussianSH[8]));
 let d=m*local;let rayLength=length(d);var direction=vec3<f32>(0.0);
 if rayLength>0.0 {direction=d/rayLength;}
 let perPoint=u32(gaussianSH[9]);let count=u32(gaussianSH[10]);
 var rgb=vec3<f32>(0.5);
 let compact=gaussianSH[11]>0.5;
 let paletteCount=u32(gaussianSH[12]);let paletteAt=u32(gaussianSH[14]);
 var label=0u;
 if paletteCount>0u {
  let labelsAt=u32(gaussianSH[13])+index*2u;
  label=u32(compactSHByte(labelsAt))|(u32(compactSHByte(labelsAt+1u))<<8u);
 }
 let stride=count-1u; // A palette's bands: all but the DC.
 for(var k=0u;k<count;k++) {
  if k>=perPoint {
   if paletteCount==0u {break;}
   let at=paletteAt+(label*stride+k-1u)*3u;
   if compact {
    let b=vec3<f32>(compactSHByte(at),compactSHByte(at+1u),compactSHByte(at+2u));
    rgb+=nt3dSHBasis(k,direction)*(b-128.0)/128.0;
   } else {
    rgb+=nt3dSHBasis(k,direction)*vec3<f32>(gaussianSH[at],gaussianSH[at+1u],gaussianSH[at+2u]);
   }
   continue;
  }
  if compact {
   let at=(index*perPoint+k)*3u;
   let b=vec3<f32>(compactSHByte(at),compactSHByte(at+1u),compactSHByte(at+2u));
   var c=(b-128.0)/128.0;
   if k==0u {c=(b/255.0-0.5)/0.15;}
   rgb+=nt3dSHBasis(k,direction)*c;
   continue;
  }
  let at=16u+(index*perPoint+k)*3u;rgb+=nt3dSHBasis(k,direction)*vec3<f32>(gaussianSH[at],gaussianSH[at+1u],gaussianSH[at+2u]);
 }
 return rgb;
}
// END_POINT_ONLY
