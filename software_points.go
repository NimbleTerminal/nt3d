// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"math"

	"nimbleterminal.dev/nt3d/math"
)

// Interactive frames sample screen-space marks (points, lines, arrows),
// which stay legible thinned. Every triangle is drawn: sampling surfaces
// leaves dots; the widget lowers resolution when frames are slow instead.
func (sd *softwareDrawing) sampled(n, limit int) int {
	if sd.f.Complete {
		return 1
	}
	return max(1, (n+limit-1)/limit)
}

// pointStep is how many points a geometry's drawing steps over: interactive
// frames draw every step-th point, and a blended one stands for step of
// them, its alpha multiplied (to 1), so a sampled cloud keeps about its
// brightness. Gaussians are never sampled.
func (sd *softwareDrawing) pointStep(g *Geometry) int {
	if g.PointStyle.Shape == GaussianPoint {
		return 1
	}
	return sd.sampled(len(g.Points), 10000)
}

// drawPoint draws point i of a geometry, standing for step points, m
// taking them to clip space and shFromWorld its spherical harmonics'
// directions from world, and a Gaussian's axes grown by scale (a thinned
// cluster's splats grow to keep its coverage): a disc of its radius on screen, covering the
// pixels whose centers it holds, as the GPU's quad does. One whose center
// is off screen may still hang into view; only depth clips it.
// clip is the clip planes of the draw whose point it is: a point is cut,
// whole, where its center is. onTop says that draw's points are drawn over
// everything: as if at the near plane. Gaussian splats are neither cut nor
// drawn on top.
func (sd *softwareDrawing) drawPoint(g *Geometry, world nt3dmath.Mat4, m *nt3dmath.Mat4, i, step int, shFromWorld nt3dmath.Mat4, scale float32, clip []ClipPlane, onTop bool) {
	f, dst, mesh := sd.f, &sd.dst, &sd.mesh
	style := g.PointStyle
	p := g.Points[i]
	if len(clip) > 0 && style.Shape != GaussianPoint {
		center := world.Point(p.Position)
		for k := range clip {
			if clip[k].cuts(center) {
				return
			}
		}
	}
	cx, cy, cz, cw := m.Transform(p.Position)
	if cw <= 0 || cz < 0 || cz > cw {
		return
	}
	x, y, z := (cx/cw+1)*float32(f.Width)*.5, (1-cy/cw)*float32(f.Height)*.5, cz/cw
	if onTop && style.Shape != GaussianPoint {
		z = 0
	}
	r := p.Radius
	if style.Shape != GaussianPoint && scale != 1 {
		r *= scale
		if style.Units == PixelUnits {
			r = min(32, r)
		}
	}
	radius := f.pointRadius(style, r, cw, sd.px)
	var ellipse gaussianEllipse
	if style.Shape == GaussianPoint {
		q := p
		if scale != 1 {
			for k := range q.GaussianAxes {
				q.GaussianAxes[k] = q.GaussianAxes[k].Scale(scale)
			}
		}
		ellipse = projectGaussian(q, m, f.Width, f.Height, sd.px)
		radius = ellipse.radius
	}
	distance := f.eyeDistance(world.Point(p.Position))
	c := p.Color
	var rgb [3]float32
	if len(g.GaussianSH) > 0 {
		rgb = f.gaussianColor(g, i, world, shFromWorld)
		for k := range rgb {
			rgb[k] *= 255
		}
	} else if style.ToonBands >= 2 {
		srgb := posterizeSRGB([3]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255}, style.ToonBands)
		c = color.RGBA{encodeOpaque8(srgb[0]), encodeOpaque8(srgb[1]), encodeOpaque8(srgb[2]), c.A}
		if sd.linear {
			for k := range rgb {
				rgb[k] = float32(decodeSRGB(float64(srgb[k]))) * 255
			}
		} else {
			for k := range rgb {
				rgb[k] = srgb[k] * 255
			}
		}
	} else {
		rgb = [3]float32{dst.fromPixel(c.R), dst.fromPixel(c.G), dst.fromPixel(c.B)}
	}
	alpha := min(1, float32(c.A)/255*float32(step))
	if style.Shape == GaussianPoint {
		alpha = min(.99, alpha)
	}
	if style.Texture == nil {
		switch style.Blend {
		case OpaqueBlend:
			c = sd.fogColor(c, distance)
		case AlphaBlend:
			if sd.fogged {
				mesh.fogRGB(&rgb, distance)
			}
		case AdditiveBlend:
			// Fog fades an additive point out, rather than toward its color.
			alpha *= 1 - f.Fog.amount(distance)
		}
	}
	loX, hiX := max(0, int(math.Floor(float64(x-radius)))), min(f.Width-1, int(math.Ceil(float64(x+radius))))
	loY, hiY := max(0, int(math.Floor(float64(y-radius)))), min(f.Height-1, int(math.Ceil(float64(y+radius))))
	for sy := loY; sy <= hiY; sy++ {
		for sx := loX; sx <= hiX; sx++ {
			dx, dy := float32(sx)+.5-x, float32(sy)+.5-y
			pixelAlpha := alpha
			if style.Blend != OpaqueBlend && style.SoftDistance > 0 && sd.depth[sy*f.Width+sx] < 1 {
				pixelAlpha *= min(1, sceneGap(mesh.inverseScene, float32(sx)+.5, float32(sy)+.5, z, sd.depth[sy*f.Width+sx], f.Width, f.Height)/style.SoftDistance)
			}
			if style.Texture != nil {
				if dx < -radius || dx >= radius || dy < -radius || dy >= radius {
					continue
				}
				tex := style.spriteSample(p, (dx/radius+1)*.5, (dy/radius+1)*.5)
				if style.Blend == OpaqueBlend && tex[3] < .5 {
					continue
				}
				tinted := rgb
				for k := range tinted {
					v := tex[k]
					if !sd.linear {
						v = float32(encodeSRGB(float64(v)))
					}
					tinted[k] *= v
				}
				opacity := pixelAlpha * tex[3]
				if style.Blend == AdditiveBlend {
					dst.add(sx, sy, z, tinted, opacity*(1-f.Fog.amount(distance)))
				} else {
					if sd.fogged {
						mesh.fogRGB(&tinted, distance)
					}
					if style.Blend == AlphaBlend {
						dst.blend(sx, sy, z, tinted, opacity)
					} else {
						dst.putWork(sx, sy, z, tinted)
					}
				}
				continue
			}
			d2 := dx*dx + dy*dy
			if style.Shape == GaussianPoint {
				u := dx / ellipse.a
				v := (dy - ellipse.b*u) / ellipse.c
				d2 = (u*u + v*v) * radius * radius / 9
			}
			if d2 > radius*radius {
				continue
			}
			switch style.Blend {
			case OpaqueBlend:
				dst.put(sx, sy, z, c)
			case AlphaBlend:
				dst.blend(sx, sy, z, rgb, pixelAlpha*softness(style.Shape, d2/(radius*radius)))
			default:
				dst.add(sx, sy, z, rgb, pixelAlpha*softness(style.Shape, d2/(radius*radius)))
			}
		}
	}
}

// drawPointsUnsorted draws a geometry's points in their own order: opaque
// ones with the opaque pass, additive ones where the blended pass puts
// their geometry.
func (sd *softwareDrawing) drawPointsUnsorted(g *Geometry, world nt3dmath.Mat4, m *nt3dmath.Mat4, clip []ClipPlane, onTop bool) {
	inverse, _ := world.InverseAffine()
	shFromWorld := gaussianSHMatrix(g).Mul(inverse)
	step := sd.pointStep(g)
	for i := 0; i < len(g.Points); i += step {
		sd.drawPoint(g, world, m, i, step, shFromWorld, 1, clip, onTop)
	}
}
