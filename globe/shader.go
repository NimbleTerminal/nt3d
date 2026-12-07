// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"image/color"
	"math"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

const (
	defaultNightShade = 0.34
	defaultTwilight   = 0.12

	lightsModeSame       = 0.0
	lightsModeMercToEqui = 1.0
	lightsModeEquiToMerc = 2.0
	shaderModeSurface    = 0.0
	shaderModeAtmosphere = 2.0
)

// globeMaterialWGSL is the single WGSL MaterialShader shared across all globe
// surface patches, polar caps, and the outer 3D horizon atmosphere annulus so a
// GPUSession compiles only one hook ShaderModule.
//
// Parameter layout:
//
//	param(0): (sunDir.x, sunDir.y, sunDir.z, shadingOn)
//	param(1): (nightShade, twilight, lightsStrength, opacity)
//	param(2): (lightsScale.x, lightsScale.y, lightsOffset.x, lightsOffset.y)
//	param(3): (mode, lightsMode, rimStrength, atmoAlpha)
//	param(4): (auxScaleX, auxOffsetX, 0, 0)
//	param(5): (atmoColorLinear.r, atmoColorLinear.g, atmoColorLinear.b, 0)
const globeMaterialWGSL = `
const nt3dGlobePi: f32 = 3.141592653589793;

fn nt3dGlobeSmooth(x: f32) -> f32 {
 let t = clamp(x, 0.0, 1.0);
 return t * t * (3.0 - 2.0 * t);
}

fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> {
 let p0 = nt3dMaterialParam(0u);
 let p1 = nt3dMaterialParam(1u);
 let p2 = nt3dMaterialParam(2u);
 let p3 = nt3dMaterialParam(3u);
 let p4 = nt3dMaterialParam(4u);
 let p5 = nt3dMaterialParam(5u);

 let sunDir = p0.xyz;
 let shadingOn = p0.w;
 let atmoColor = p5.xyz;

 var n = vec3<f32>(0.0, 0.0, 1.0);
 if dot(in.normal, in.normal) > 1e-12 {
  n = normalize(in.normal);
 }

 // Mode 2: outer 3D horizon limb atmosphere annulus.
 if p3.x > 1.0 {
  let t = clamp((in.uv.y - 0.16) / 0.84, 0.0, 1.0);
  let fadeOut = 1.0 - t;
  let density = exp(-3.6 * t) * fadeOut * fadeOut;
  var sunWeight = 1.0;
  var rimRGB = atmoColor;
  if shadingOn > 0.5 {
   let sinH = dot(n, sunDir);
   sunWeight = 0.04 + 0.96 * nt3dGlobeSmooth((sinH + 0.24) / 0.56);
   let duskBand = max(0.0, 1.0 - abs(sinH - 0.02) / 0.22);
   let warmTint = vec3<f32>(0.85, 0.42, 0.16);
   rimRGB = mix(atmoColor, warmTint, 0.28 * duskBand * duskBand);
  }
  let alpha = clamp(density * sunWeight * p3.w * 0.85, 0.0, 1.0);
  return vec4<f32>(rimRGB, alpha);
 }

 // Mode 0: globe surface (Mercator patches and polar caps).
 var rgb = in.color.rgb;
 let nightShade = p1.x;
 let twilight = max(p1.y, 1e-4);
 let lightsStrength = p1.z;
 let opacity = clamp(p1.w, 0.0, 1.0);

 var day = 1.0;
 if shadingOn > 0.5 {
  let sinH = dot(n, sunDir);
  day = nt3dGlobeSmooth((sinH + twilight) / (2.0 * twilight));
  let shade = nightShade + (1.0 - nightShade) * day;
  rgb = rgb * pow(max(shade, 0.0), 2.2);

  if lightsStrength > 0.0 && day < 1.0 {
   var uvL = in.uv * p2.xy + p2.zw;
   var gxL = in.uvDX * p2.xy;
   var gyL = in.uvDY * p2.xy;
   if p3.y > 0.5 && p3.y < 1.5 {
    // Surface is Web Mercator tile; Lights fell back to Equirectangular Overview.
    let xMerc = uvL.x;
    let yMerc = clamp(uvL.y, 0.0, 1.0);
    let psi = nt3dGlobePi * (1.0 - 2.0 * yMerc);
    let ePos = exp(clamp(psi, -20.0, 20.0));
    let vEq = 1.0 - (2.0 / nt3dGlobePi) * atan(ePos);
    let dvDy = 4.0 / (ePos + 1.0 / ePos);
    uvL = vec2<f32>(p4.y + xMerc * p4.x, vEq);
    gxL = vec2<f32>(gxL.x * p4.x, gxL.y * dvDy);
    gyL = vec2<f32>(gyL.x * p4.x, gyL.y * dvDy);
   } else if p3.y >= 1.5 {
    // Surface is Equirectangular Overview; Lights is a Web Mercator tile.
    let uEq = in.uv.x * p4.x + p4.y;
    let vEq = clamp(in.uv.y, 0.0549876, 0.9450124);
    let phi = nt3dGlobePi * (0.5 - vEq);
    let s = clamp(sin(phi), -0.9999, 0.9999);
    let yMerc = 0.5 - (0.25 / nt3dGlobePi) * log((1.0 + s) / (1.0 - s));
    let dyDv = 0.5 / max(cos(phi), 0.08);
    uvL = vec2<f32>(uEq, yMerc) * p2.xy + p2.zw;
    gxL = vec2<f32>(in.uvDX.x * p4.x * p2.x, in.uvDX.y * dyDv * p2.y);
    gyL = vec2<f32>(in.uvDY.x * p4.x * p2.x, in.uvDY.y * dyDv * p2.y);
   }
   let lit = nt3dSampleTexture(uvL, gxL, gyL);
   let a = clamp(lit.a * (1.0 - day) * lightsStrength, 0.0, 1.0);
   rgb = mix(rgb, lit.rgb, a);
  }
 }

 // Subtle Rayleigh scatter along the lit planet horizon so the surface blends
 // seamlessly into the outer atmosphere annulus.
 if p3.z > 0.0 {
  var vDir = vec3<f32>(0.0, 0.0, 1.0);
  if dot(in.view, in.view) > 1e-12 {
   vDir = normalize(in.view);
  }
  let ndv = clamp(dot(n, vDir), 0.0, 1.0);
  var sunRim = 1.0;
  if shadingOn > 0.5 {
   sunRim = 0.06 + 0.94 * nt3dGlobeSmooth((dot(n, sunDir) + 0.22) / 0.55);
  }
  let fresnel = pow(1.0 - ndv, 3.5);
  rgb = rgb + atmoColor * (p3.z * fresnel * sunRim);
 }

 return vec4<f32>(rgb, opacity);
}
`

func smoothstep01(x float32) float32 {
	t := min(1, max(0, x))
	return t * t * (3 - 2*t)
}

func globeMaterialFallback(in nt3d.MaterialColorInput) [4]float32 {
	p0 := in.Params[0]
	p1 := in.Params[1]
	p2 := in.Params[2]
	p3 := in.Params[3]
	p4 := in.Params[4]
	p5 := in.Params[5]

	sunDir := nt3dmath.Vec3{X: p0[0], Y: p0[1], Z: p0[2]}
	shadingOn := p0[3] > 0.5
	atmoColor := [3]float32{p5[0], p5[1], p5[2]}

	n := nt3dmath.Vec3{Z: 1}
	if in.Normal.Dot(in.Normal) > 1e-12 {
		n = in.Normal.Normalize()
	}

	if p3[0] > 1.0 {
		t := min(1, max(0, (in.UV.V-0.16)/0.84))
		fadeOut := 1.0 - t
		density := float32(math.Exp(float64(-3.6*t))) * fadeOut * fadeOut
		sunWeight := float32(1.0)
		rimRGB := atmoColor
		if shadingOn {
			sinH := n.Dot(sunDir)
			sunWeight = 0.04 + 0.96*smoothstep01((sinH+0.24)/0.56)
			duskBand := max(0, 1.0-float32(math.Abs(float64(sinH-0.02)))/0.22)
			w := 0.28 * duskBand * duskBand
			warm := [3]float32{0.85, 0.42, 0.16}
			for k := range 3 {
				rimRGB[k] = rimRGB[k]*(1-w) + warm[k]*w
			}
		}
		alpha := min(1, max(0, density*sunWeight*p3[3]*0.85))
		return [4]float32{rimRGB[0], rimRGB[1], rimRGB[2], alpha}
	}

	rgb := [3]float32{in.Color[0], in.Color[1], in.Color[2]}
	nightShade := p1[0]
	twilight := max(p1[1], 1e-4)
	lightsStrength := p1[2]
	opacity := min(1, max(0, p1[3]))

	if shadingOn {
		sinH := n.Dot(sunDir)
		day := smoothstep01((sinH + twilight) / (2.0 * twilight))
		shade := nightShade + (1.0-nightShade)*day
		linShade := float32(math.Pow(max(0, float64(shade)), 2.2))
		for k := range 3 {
			rgb[k] *= linShade
		}

		if lightsStrength > 0 && day < 1.0 {
			uvL := nt3d.UV{U: in.UV.U*p2[0] + p2[2], V: in.UV.V*p2[1] + p2[3]}
			gxL := nt3d.UV{U: in.UVDX.U * p2[0], V: in.UVDX.V * p2[1]}
			gyL := nt3d.UV{U: in.UVDY.U * p2[0], V: in.UVDY.V * p2[1]}

			if p3[1] > 0.5 && p3[1] < 1.5 {
				xMerc := float64(uvL.U)
				yMerc := min(1.0, max(0.0, float64(uvL.V)))
				psi := math.Pi * (1.0 - 2.0*yMerc)
				ePos := math.Exp(min(20.0, max(-20.0, psi)))
				vEq := float32(1.0 - (2.0/math.Pi)*math.Atan(ePos))
				dvDy := float32(4.0 / (ePos + 1.0/ePos))
				uvL = nt3d.UV{U: p4[1] + float32(xMerc)*p4[0], V: vEq}
				gxL = nt3d.UV{U: gxL.U * p4[0], V: gxL.V * dvDy}
				gyL = nt3d.UV{U: gyL.U * p4[0], V: gyL.V * dvDy}
			} else if p3[1] >= 1.5 {
				uEq := float64(in.UV.U*p4[0] + p4[1])
				vEq := min(0.9450124, max(0.0549876, float64(in.UV.V)))
				phi := math.Pi * (0.5 - vEq)
				s := min(0.9999, max(-0.9999, math.Sin(phi)))
				yMerc := 0.5 - (0.25/math.Pi)*math.Log((1.0+s)/(1.0-s))
				dyDv := float32(0.5 / max(0.08, math.Cos(phi)))
				uvL = nt3d.UV{
					U: float32(uEq)*p2[0] + p2[2],
					V: float32(yMerc)*p2[1] + p2[3],
				}
				gxL = nt3d.UV{U: in.UVDX.U * p4[0] * p2[0], V: in.UVDX.V * dyDv * p2[1]}
				gyL = nt3d.UV{U: in.UVDY.U * p4[0] * p2[0], V: in.UVDY.V * dyDv * p2[1]}
			}

			lit := in.SampleTexture(uvL, gxL, gyL)
			a := min(1, max(0, lit[3]*(1.0-day)*lightsStrength))
			for k := range 3 {
				rgb[k] = rgb[k]*(1.0-a) + lit[k]*a
			}
		}
	}

	if p3[2] > 0 {
		vDir := nt3dmath.Vec3{Z: 1}
		if in.View.Dot(in.View) > 1e-12 {
			vDir = in.View.Normalize()
		}
		ndv := min(1, max(0, n.Dot(vDir)))
		sunRim := float32(1.0)
		if shadingOn {
			sunRim = 0.06 + 0.94*smoothstep01((n.Dot(sunDir)+0.22)/0.55)
		}
		fresnel := float32(math.Pow(float64(1.0-ndv), 3.5))
		scale := p3[2] * fresnel * sunRim
		for k := range 3 {
			rgb[k] += atmoColor[k] * scale
		}
	}

	return [4]float32{rgb[0], rgb[1], rgb[2], opacity}
}

func newBaseGlobeShader() (*nt3d.MaterialShader, error) {
	return nt3d.NewMaterialShader(globeMaterialWGSL, globeMaterialFallback)
}

func srgbByteToLinear(b uint8) float32 {
	v := float64(b) / 255.0
	if v <= 0.04045 {
		return float32(v / 12.92)
	}
	return float32(math.Pow((v+0.055)/1.055, 2.4))
}

func atmoColorToLinear(c color.RGBA) [4]float32 {
	if c == (color.RGBA{}) {
		c = color.RGBA{R: 0x5c, G: 0xa8, B: 0xff, A: 0xff}
	}
	return [4]float32{
		srgbByteToLinear(c.R),
		srgbByteToLinear(c.G),
		srgbByteToLinear(c.B),
		0,
	}
}
