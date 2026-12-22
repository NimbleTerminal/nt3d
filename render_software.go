// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image"
	"image/color"

	"nimbleterminal.dev/nt3d/math"
)

// softwareRender draws a frame, at its supersampling factor if it has one:
// the scene at that multiple of its size, averaged back down, with overlays
// drawn after, at the frame's own size.
func softwareRender(f Frame) image.Image {
	img, _ := softwareRenderDepth(f)
	return img
}

// softwareRenderScratch uses private raster depth; it never returns that slice.
// Unlike RenderSoftware, image-only rendering needs no reduced depth result.
func softwareRenderScratch(f Frame, depth []float32) image.Image {
	s := supersampleFactor(f)
	if f.PostProcess.on() {
		if s == 1 {
			scene := f
			scene.Overlays = nil
			img, _, acc := softwareDrawDepthHDR(scene, 1, depth, true)
			applyPostSoftware(f, img, acc)
			drawOverlays(img, f)
			return img
		}
		big := f
		big.Width, big.Height, big.Overlays = f.Width*s, f.Height*s, nil
		_, bigDepth, bigAcc := softwareDrawDepthHDR(big, s, depth, true)
		acc1x, _ := shrinkPost(f.Width, f.Height, s, bigAcc, bigDepth, f.Linear)
		img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
		fLin := f
		fLin.Linear = true
		applyPostSoftware(fLin, img, acc1x)
		drawOverlays(img, f)
		return img
	}
	if s == 1 {
		img, _ := softwareDrawDepth(f, 1, depth)
		return img
	}
	big := f
	big.Width, big.Height, big.Overlays = f.Width*s, f.Height*s, nil
	bigImg, _ := softwareDrawDepth(big, s, depth)
	img := shrink(bigImg, s, f.Linear)
	drawOverlays(img, f)
	return img
}

// softwareRenderDepth is softwareRender with its depth buffer, at the
// frame's size: each pixel's depth, or noDepth where nothing is. A
// supersampled pixel's is the nearest of its block.
func softwareRenderDepth(f Frame) (*image.RGBA, []float32) {
	s := supersampleFactor(f)
	if f.PostProcess.on() {
		if s == 1 {
			scene := f
			scene.Overlays = nil
			img, depth, acc := softwareDrawDepthHDR(scene, 1, make([]float32, f.Width*f.Height), true)
			applyPostSoftware(f, img, acc)
			drawOverlays(img, f)
			return img, depth
		}
		big := f
		big.Width, big.Height, big.Overlays = f.Width*s, f.Height*s, nil
		_, bigDepth, bigAcc := softwareDrawDepthHDR(big, s, make([]float32, big.Width*big.Height), true)
		acc1x, depth := shrinkPost(f.Width, f.Height, s, bigAcc, bigDepth, f.Linear)
		img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
		fLin := f
		fLin.Linear = true
		applyPostSoftware(fLin, img, acc1x)
		drawOverlays(img, f)
		return img, depth
	}
	if s == 1 {
		return softwareDraw(f, 1)
	}
	big := f
	big.Width, big.Height, big.Overlays = f.Width*s, f.Height*s, nil
	bigImg, bigDepth := softwareDraw(big, s)
	img := shrink(bigImg, s, f.Linear)
	depth := make([]float32, f.Width*f.Height)
	for y := range f.Height {
		for x := range f.Width {
			d := float32(noDepth)
			for j := range s {
				for i := range s {
					d = min(d, bigDepth[(y*s+j)*big.Width+x*s+i])
				}
			}
			depth[y*f.Width+x] = d
		}
	}
	drawOverlays(img, f)
	return img, depth
}

// noDepth is the depth buffer's value where nothing is drawn: past the far
// plane, at 1.
const noDepth = 2

// softwareDraw draws a frame whose pixel sizes (points, line widths, arrow
// heads) are scaled by scale, as a supersampled frame's are.
func softwareDraw(f Frame, scale int) (*image.RGBA, []float32) {
	return softwareDrawDepth(f, scale, make([]float32, f.Width*f.Height))
}

// depth is exactly Width*Height values and is reset even on equal-area resizes.
func softwareDrawDepth(f Frame, scale int, depth []float32) (*image.RGBA, []float32) {
	img, d, _ := softwareDrawDepthHDR(f, scale, depth, false)
	return img, d
}

func softwareDrawDepthHDR(f Frame, scale int, depth []float32, wantHDR bool) (*image.RGBA, []float32, []float32) {
	var ao []float32
	if f.PostProcess.SSAO.on() && f.Complete {
		_, d, _ := softwareDrawWithAO(f, scale, depth, false, nil, true)
		ao = softwareSSAO(f, d)
	}
	return softwareDrawWithAO(f, scale, depth, wantHDR, ao, false)
}

// softwareDrawing is one software draw of a frame: what its passes share.
// softwareDrawWithAO runs the passes in order. Each pass is a method, in the
// file named for what it draws: points in software_points.go, outline hulls
// and crease lines in software_outline.go, drop shadows in
// software_dropshadow.go, and blended work in software_blend.go.
type softwareDrawing struct {
	f     *Frame
	img   *image.RGBA
	depth []float32
	dst   softwareTarget
	mesh  softwareMeshPass
	// drawn is the draws the frame's culling leaves at this scale.
	drawn []bool
	// px is the frame's scale as a factor: pixel sizes (points, line
	// widths, arrow heads) are multiplied by it.
	px             float32
	linear, fogged bool
}

// seen reports whether draw gi is drawn: culling left it, and the camera's
// occlusion test did not hide it.
func (sd *softwareDrawing) seen(gi int) bool {
	return sd.drawn[gi] && !sd.f.Draws[gi].state.cameraOccluded
}

// fogColor is a pixel color at distance d from the eye, mixed toward the
// fog's color in the working space.
func (sd *softwareDrawing) fogColor(c color.RGBA, d float32) color.RGBA {
	if !sd.fogged {
		return c
	}
	dst := &sd.dst
	rgb := [3]float32{dst.fromPixel(c.R), dst.fromPixel(c.G), dst.fromPixel(c.B)}
	sd.mesh.fogRGB(&rgb, d)
	return color.RGBA{dst.toPixel(rgb[0]), dst.toPixel(rgb[1]), dst.toPixel(rgb[2]), c.A}
}

// strokeFog fogs a stroke from world points a to b, or is nil.
func (sd *softwareDrawing) strokeFog(a, b nt3dmath.Vec3) func(color.RGBA, float32) color.RGBA {
	if !sd.fogged {
		return nil
	}
	return func(c color.RGBA, t float32) color.RGBA {
		return sd.fogColor(c, sd.f.eyeDistance(a.Add(b.Sub(a).Scale(t))))
	}
}

// softwareDrawWithAO draws a frame in software: the passes, in order. A
// prepass draws only what writes depth, for ambient occlusion to read; ao is
// what that found, for the draw that follows it.
func softwareDrawWithAO(f Frame, scale int, depth []float32, wantHDR bool, ao []float32, prepass bool) (*image.RGBA, []float32, []float32) {
	px := float32(scale)
	inverseScene, _ := f.Matrix.Inverse()
	right, up, _ := f.skyBasis()
	right, up = right.Normalize(), up.Normalize()
	img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	for i := range depth {
		depth[i] = noDepth
		off := i * 4
		img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = f.Background.R, f.Background.G, f.Background.B, 255
	}
	// Surfaces are shaded in 0..255, in linear light or as encoded, as the
	// frame works; pixels are 8-bit sRGB.
	linear, rig := f.Linear, newRig(&f)
	drawn := f.drawn(px)
	if rig.shadowLight >= 0 && !prepass {
		rig.shadow = buildShadowMap(&f, drawn, softwareShadowSize(&f))
	}
	sd := &softwareDrawing{f: &f, img: img, depth: depth, drawn: drawn, px: px, linear: linear, fogged: f.Fog.on()}
	sd.dst = softwareTarget{img: img, depth: depth, width: f.Width, height: f.Height, scale: scale, linear: linear}
	dst := &sd.dst
	sd.mesh = softwareMeshPass{frame: &f, dst: dst, rig: &rig, scale: px, aniso: f.anisotropy(),
		prepass: prepass, ao: ao, inverseScene: inverseScene, right: right, up: up}
	if !prepass && (wantHDR || (f.Environment != nil && f.Environment.hdr && linear)) {
		dst.accumulate()
	}
	if f.Environment != nil && !prepass {
		sd.fillSky()
	}
	// Fog mixes toward its color, in the working space.
	fc := f.Fog.color(&f)
	sd.mesh.fogColor = [3]float32{dst.fromPixel(fc.R), dst.fromPixel(fc.G), dst.fromPixel(fc.B)}
	dynWidth := lineWidth(f.DynamicLineWidth) * px
	for i := 0; i+1 < len(f.DynamicLines); i += 2 {
		rasterStroke(f, f.DynamicLines[i], f.DynamicLines[i+1], 0, 1, dynWidth, 0, .00002, dst.put, sd.strokeFog(f.DynamicLines[i].Position, f.DynamicLines[i+1].Position))
	}
	sd.drawOpaque()
	if prepass {
		return img, depth, dst.acc
	}

	// Opaque hulls, then the crease lines of opaque and cutout surfaces.
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if !transparent(&f.Draws[gi].Geometry) && !holdout(&f.Draws[gi].Geometry) {
			sd.drawOutline(gi, outlineOpaque)
		}
	}
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if !transparent(&f.Draws[gi].Geometry) && !transmitting(&f.Draws[gi].Geometry) && !holdout(&f.Draws[gi].Geometry) {
			sd.drawCrease(gi)
		}
	}
	sd.drawDropShadows()
	if needsSceneSnapshot(f, drawn) {
		sd.drawTransmitting()
	}
	if hasOITWork(f, drawn) {
		sd.drawOIT()
	}
	sd.drawBlended()
	// Holdouts' hulls and crease lines go over the blended work.
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if holdout(&f.Draws[gi].Geometry) {
			sd.drawOutline(gi, outlineOpaque)
		}
	}
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if holdout(&f.Draws[gi].Geometry) {
			sd.drawCrease(gi)
		}
	}
	drawOverlays(img, f)
	return img, depth, dst.acc
}

// fillSky fills the picture with the frame's environment, as seen along each
// pixel's ray.
func (sd *softwareDrawing) fillSky() {
	f, img, dst := sd.f, sd.img, &sd.dst
	right, up, forward := f.skyBasis()
	for y := 0; y < f.Height; y++ {
		row := forward.Add(up.Scale(1 - 2*(float32(y)+.5)/float32(f.Height)))
		for x := 0; x < f.Width; x++ {
			ray := row.Add(right.Scale(2*(float32(x)+.5)/float32(f.Width) - 1)).Normalize()
			c := f.Environment.sample(ray)
			px := color.RGBA{encode8(c[0]), encode8(c[1]), encode8(c[2]), 255}
			img.SetRGBA(x, y, px)
			if dst.acc != nil {
				i := (y*f.Width + x) * 3
				if sd.linear {
					dst.acc[i], dst.acc[i+1], dst.acc[i+2] = max(0, c[0])*255, max(0, c[1])*255, max(0, c[2])*255
				} else {
					dst.acc[i], dst.acc[i+1], dst.acc[i+2] = float32(px.R), float32(px.G), float32(px.B)
				}
			}
		}
	}
}

// drawOpaque draws what writes depth, draw by draw in the frame's order:
// each draw's opaque points, then its mesh and the cap of a cut, its boxes,
// its lines, and its arrows.
func (sd *softwareDrawing) drawOpaque() {
	f, dst, mesh := sd.f, &sd.dst, &sd.mesh
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := f.Draws[gi].Geometry
		if !sd.seen(gi) {
			continue
		}
		world := f.Draws[gi].world()
		// Transform as primitives are drawn rather than copying the scene.
		local := *f
		local.Matrix = f.Matrix.Mul(world)
		inverse, _ := world.InverseAffine()
		normals := inverse.Transpose()
		clip := f.Draws[gi].Clip
		// A draw on top has its lines and points drawn at the near plane.
		put := dst.put
		if f.Draws[gi].OnTop {
			put = func(x, y int, _ float32, c color.RGBA) { dst.put(x, y, 0, c) }
		}
		if !blendedPoints(&f.Draws[gi].Geometry) {
			sd.drawPointsUnsorted(&f.Draws[gi].Geometry, world, &local.Matrix, clip, f.Draws[gi].OnTop)
		}
		if !transparent(&f.Draws[gi].Geometry) && !transmitting(&f.Draws[gi].Geometry) {
			verts := displacedVertices(&g, world)
			faceSide := opaqueFaces
			if g.Material.doubleSided() {
				faceSide = bothFaces
			}
			mesh.clip = f.Draws[gi].Clip
			mesh.drawMeshSpans(&local.Matrix, &world, &normals, &f.Draws[gi], &g, verts, g.Material, faceSide)
			if f.Draws[gi].capped() {
				// The backs of its faces, where a cut shows them, as its cap.
				mesh.cap = f.Draws[gi].ClipCap.Color
				mesh.drawMeshSpans(&local.Matrix, &world, &normals, &f.Draws[gi], &g, verts, nil, capFaces)
			}
		}
		mesh.clip = clip
		for _, b := range g.Boxes {
			v := boxVertices(b)
			for j := 0; j < len(v); j += 3 {
				mesh.drawTriangle(&local.Matrix, &world, &normals, v, [3]uint32{uint32(j), uint32(j + 1), uint32(j + 2)}, nil, nil, nil, nil, nil, nil, opaqueFaces, OutlineStyle{}, false)
			}
		}
		lineStep := 2 * sd.sampled(len(g.Lines)/2, 20000)
		for i := 0; i+1 < len(g.Lines); i += lineStep {
			a, b := g.Lines[i], g.Lines[i+1]
			from, to, ok := clipSpan(clip, &world, a.Position, b.Position)
			if !ok {
				continue
			}
			rasterStroke(local, a, b, from, to, lineWidth(g.LineWidth)*sd.px, 0, lineBias, put, sd.strokeFog(world.Point(a.Position), world.Point(b.Position)))
		}
		arrowStep := sd.sampled(len(g.Arrows), 10000)
		for i := 0; i < len(g.Arrows); i += arrowStep {
			a := g.Arrows[i]
			from, to, ok := clipSpan(clip, &world, a.Start, a.End)
			if !ok {
				continue
			}
			rasterStroke(local, Vertex{Position: a.Start, Color: a.Color}, Vertex{Position: a.End, Color: a.Color}, from, to, lineWidth(a.Width)*sd.px, a.HeadSize*sd.px, 0, put, sd.strokeFog(world.Point(a.Start), world.Point(a.End)))
		}
	}
}

// drawTransmitting captures the opaque color and depth once, and draws the
// transmitting surfaces, which read them, and then their crease lines.
// Transmitters write scene depth but never sample one another, independent
// of geometry submission order.
func (sd *softwareDrawing) drawTransmitting() {
	f, mesh := sd.f, &sd.mesh
	mesh.opaqueColor = append([]byte(nil), sd.img.Pix...)
	mesh.opaqueDepth = append([]float32(nil), sd.depth...)
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := &f.Draws[gi].Geometry
		if !sd.seen(gi) || !transmitting(g) {
			continue
		}
		world := f.Draws[gi].world()
		verts := displacedVertices(g, world)
		m := f.Matrix.Mul(world)
		inv, _ := world.InverseAffine()
		normals := inv.Transpose()
		faceSide := opaqueFaces
		if g.Material.doubleSided() {
			faceSide = bothFaces
		}
		mesh.clip = f.Draws[gi].Clip
		mesh.drawMeshSpans(&m, &world, &normals, &f.Draws[gi], g, verts, g.Material, faceSide)
	}
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		if transmitting(&f.Draws[gi].Geometry) {
			sd.drawCrease(gi)
		}
	}
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
