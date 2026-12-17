// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"image/color"
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// volumeCasterClips is the most planes that cut a volume draw: its style's
// and its node's.
const volumeCasterClips = MaxVolumeClips + MaxClipPlanes

// volumeFar stands for no far end: a ray that nothing stops.
const volumeFar = 1e30

// volumeCaster is a volume draw prepared for a frame: everything a ray
// through a pixel reads. The software renderer casts with it, and the GPU
// renderer writes it as the volume shader's uniform (see uniform), whose
// fs_volume is cast written again in WGSL: change both.
//
// A ray is cast in four spaces. A pixel gives a ray in frame space: from the
// eye through the pixel for a perspective frame, along the view from the
// pixel's point on the near plane otherwise. It runs from the near plane to
// the nearest opaque surface the depth buffer holds, or the far plane.
// toLocal takes it to the volume's local coordinates, where clip planes cut
// it and where its length is measured, so steps and opacity keep the
// volume's own measure under any camera and any node transform. toGrid
// takes it on to grid coordinates, where the field's box bounds it and the
// samples are read.
type volumeCaster struct {
	vol                *Volume
	inverse            nt3dmath.Mat4 // Clip space to frame space.
	toLocal            nt3dmath.Mat4 // Frame space to local.
	toGrid             nt3dmath.Mat4 // Local to grid.
	eye                nt3dmath.Vec3
	right, up, forward nt3dmath.Vec3 // A perspective pixel's ray is forward + nx·right + ny·up.
	perspective        bool
	width, height      float32
	mode               VolumeMode
	lo, scale          float32 // A sample s maps to (s-lo)·scale, held to 0..1.
	step               float32
	clips              [volumeCasterClips][4]float32 // The style's planes, then the draw's.
	clipCount          int
	sections           [MaxVolumeSections]casterSection
	sectionCount       int
	linear             bool // The frame works in linear light.
	// The outlines, as line segments on the screen, in the frame's pixels
	// whatever the target's: frameScale takes the target's to them.
	edges      [MaxVolumeOutlineEdges]casterEdge
	edgeCount  int
	frameScale [2]float32
	frame      [2]float32
	// lut is the transfer function. Its alpha is the opacity itself for
	// VolumeMIP and, for VolumeComposite, what one whole step absorbs,
	// 1-(1-a)^stepLengths, so that a ray raises nothing to a power as it
	// goes. Only a ray's odd last step, or the longer steps of a ray held to
	// MaxVolumeSteps, work from the opacity itself, which opacity holds:
	// what a whole step absorbs is too near 0 or 1 to scale again.
	lut         [volumeLUTSize][4]float32
	opacity     [volumeLUTSize]float32
	sectionLUT  [volumeLUTSize][4]float32 // The transfer function sections take their color from.
	stepLengths float32                   // A whole step, in opacity lengths.
	// Lighting: lit says it is on. A gradient in grid coordinates is taken
	// to local ones by gradLocal, where its steepness is measured, and on to
	// the frame's space by gradWorld, where it meets the light.
	lit                  bool
	gradLocal, gradWorld [3]nt3dmath.Vec3
	light                nt3dmath.Vec3 // Toward the light, a unit vector; zero when it is at the camera.
	ambient, diffuse     float32
	specular, shininess  float32
	// The draw's labels, if any of them is drawn, and each one's style;
	// labelSolid says some label is drawn in the volume itself.
	labels          *VolumeLabels
	palette         [MaxVolumeLabels]casterLabel
	labelSolid      bool
	edgeScale       float32 // One over the gradient, of mapped values to a local unit, that is lit in full.
	gradientOpacity float32
	scatter         casterScatter
	// next is the volume the samples are blended toward, by blend, when they
	// are at all.
	next  *Volume
	blend float32
	// style is the draw's, and toward the normal its Facing planes have.
	style  *VolumeStyle
	toward nt3dmath.Vec3
	// bricked says the samples are read through the volume's bricks: those
	// of a VolumeSource, or, when absent is set, a volume drawn as a GPU
	// renderer that holds only some of its bricks draws it, for comparison.
	bricked bool
	absent  []bool
	coarse  *coarseView // What that renderer draws the bricks it does not hold from.
}

// newVolumeCaster prepares a frame's volume draw for casting at a target of
// width by height pixels, and reports whether there is anything to cast.
func newVolumeCaster(f *Frame, d *Draw, width, height int) (c volumeCaster, ok bool) {
	return newVolumeCasterAt(f, d, width, height, 1)
}

// newVolumeCasterAt is newVolumeCaster for a target with so many pixels to
// each of the picture's, as a supersampled one has: what is measured in
// pixels, an outline's width, is measured in the picture's.
func newVolumeCasterAt(f *Frame, d *Draw, width, height, pixels int) (c volumeCaster, ok bool) {
	return makeVolumeCaster(f, d, width, height, pixels, false)
}

// makeVolumeCaster is newVolumeCasterAt, resting as it works the volume's
// light out if it is to: see parallelRows.
func makeVolumeCaster(f *Frame, d *Draw, width, height, pixels int, rest bool) (c volumeCaster, ok bool) {
	v := d.Geometry.Volume
	if v == nil || v.id == 0 || width < 1 || height < 1 {
		return c, false
	}
	style := &d.Geometry.VolumeStyle
	c.vol, c.style = v, style
	if c.absent = volumeAbsentBricks(v); c.absent != nil {
		c.coarse = volumeCoarseView(v)
	}
	c.bricked = v.source != nil || c.absent != nil
	if c.inverse, ok = f.Matrix.Inverse(); !ok {
		return c, false
	}
	if c.toLocal, ok = d.world().InverseAffine(); !ok {
		return c, false
	}
	if next := d.Geometry.VolumeNext; style.Blend > 0 && !c.bricked && v.blendsToward(next) {
		c.next, c.blend = next, style.Blend
	}
	c.toGrid = v.localToGrid
	c.eye, c.perspective = f.Eye, f.Perspective
	c.right, c.up, c.forward = f.skyBasis()
	c.width, c.height = float32(width), float32(height)
	c.mode = style.Mode
	c.linear = f.Linear
	c.lo, c.scale = style.scalarRange(v)
	var opacityLength float32
	c.step, opacityLength = style.lengths(v)
	toward := facingNormal(d.world(), f.Forward)
	c.toward = toward
	plane := func(clip VolumeClip) [4]float32 {
		clip = clip.Resolve(v.bounds, toward)
		return [4]float32{clip.Normal.X, clip.Normal.Y, clip.Normal.Z, clip.Offset}
	}
	for _, clip := range style.Clip {
		if c.clipCount == len(c.clips) {
			break
		}
		c.clips[c.clipCount] = plane(clip)
		c.clipCount++
	}
	// The planes that cut the draw's node, which are in the frame's space.
	for _, clip := range d.Clip {
		if local, ok := clip.Transformed(c.toLocal); ok && c.clipCount < len(c.clips) {
			c.clips[c.clipCount] = [4]float32{local.Normal.X, local.Normal.Y, local.Normal.Z, local.Offset}
			c.clipCount++
		}
	}
	section := func(sec VolumeSection) {
		if c.sectionCount == len(c.sections) {
			return
		}
		s := &c.sections[c.sectionCount]
		c.sectionCount++
		s.plane = plane(sec.Plane)
		s.opacity = sec.Opacity
		if s.opacity == 0 {
			s.opacity = 1
		}
		// The slab's other face: Thickness beyond the plane, along a normal
		// that need not be a unit one.
		n := nt3dmath.Vec3{X: s.plane[0], Y: s.plane[1], Z: s.plane[2]}
		s.far = s.plane[3] + sec.Thickness*float32(math.Sqrt(float64(n.Dot(n))))
		s.slab, s.transfer = sec.Slab, sec.Transfer
		s.lo, s.scale = c.lo, c.scale
		if sec.Range != ([2]float32{}) {
			s.lo, s.scale = sec.Range[0], 1/(sec.Range[1]-sec.Range[0])
		}
		s.tint = [3]float32{1, 1, 1}
		if sec.Color != (color.RGBA{}) {
			s.tint = [3]float32{float32(sec.Color.R) / 255, float32(sec.Color.G) / 255, float32(sec.Color.B) / 255}
		}
	}
	if style.SectionOpacity > 0 && len(style.Clip) > 0 {
		section(VolumeSection{Plane: style.Clip[0], Opacity: style.SectionOpacity})
	}
	for _, sec := range style.Sections {
		if !sec.Hollow {
			section(sec)
		}
	}
	c.frame = [2]float32{c.width / float32(max(pixels, 1)), c.height / float32(max(pixels, 1))}
	c.frameScale = [2]float32{c.frame[0] / c.width, c.frame[1] / c.height}
	c.outline(f, d, style, toward)
	c.lut = style.lut(f.Linear)
	c.sectionLUT = c.lut
	if style.SectionTransfer != nil {
		c.sectionLUT = transferTable(style.SectionTransfer, f.Linear)
	}
	if l := &style.Lighting; l.on() && c.mode == VolumeComposite {
		c.lit = true
		// The transposes of the grid's and the node's inverse matrices: a
		// gradient is taken from one space to another by them.
		world := c.toLocal
		for k := range 3 {
			c.gradLocal[k] = nt3dmath.Vec3{X: c.toGrid[4*k], Y: c.toGrid[4*k+1], Z: c.toGrid[4*k+2]}
			c.gradWorld[k] = nt3dmath.Vec3{X: world[4*k], Y: world[4*k+1], Z: world[4*k+2]}
		}
		c.light = l.Direction.Normalize()
		c.ambient, c.diffuse, c.specular, c.shininess = l.Ambient, l.Diffuse, l.Specular, l.Shininess
		if c.shininess == 0 {
			c.shininess = 32
		}
		edge := l.Edge
		if edge == 0 {
			edge = .25 / min(v.spacing.X, v.spacing.Y, v.spacing.Z)
		}
		c.edgeScale, c.gradientOpacity = abs(c.scale)/edge, l.GradientOpacity
	}
	c.stepLengths = c.step / opacityLength
	c.setLabels(d)
	for i := range c.lut {
		c.opacity[i] = c.lut[i][3]
		if c.mode == VolumeComposite {
			c.lut[i][3] = stepOpacity(c.lut[i][3], c.stepLengths)
		}
	}
	c.setScatter(d, opacityLength, rest)
	if !validFloat(c.inverse[:]...) || !validFloat(c.toLocal[:]...) || !validFloat(c.step, c.scale, c.lo, c.stepLengths) || !(c.step > 0) {
		return c, false
	}
	return c, true
}

// stepOpacity is what a stretch absorbs that is lengths times as long as one
// that absorbs a.
func stepOpacity(a, lengths float32) float32 {
	if a >= 1 {
		return 1
	}
	if !(a > 0) {
		return 0
	}
	return float32(1 - math.Pow(1-float64(a), float64(lengths)))
}

// unproject takes a point of clip space to frame space, and reports whether
// it is anywhere: the far plane of a projection without one is not.
func (c *volumeCaster) unproject(nx, ny, z float32) (nt3dmath.Vec3, bool) {
	x, y, zz, w := c.inverse.Transform(nt3dmath.Vec3{X: nx, Y: ny, Z: z})
	if !(w > 1e-30) {
		return nt3dmath.Vec3{}, false
	}
	return nt3dmath.Vec3{X: x / w, Y: y / w, Z: zz / w}, true
}

// cast returns what the volume adds to the pixel whose center is (px, py),
// as a color premultiplied by its coverage: depth is the depth buffer's
// value there, 1 or more where nothing opaque is.
func (c *volumeCaster) cast(px, py, depth float32) (out [4]float32) {
	var m brickMemo
	return c.castWith(&m, px, py, depth)
}

// castWith is cast for a caller that casts many rays: m remembers the brick
// the last one read, and holds the error of a read that failed.
func (c *volumeCaster) castWith(m *brickMemo, px, py, depth float32) (out [4]float32) {
	out = c.march(m, px, py, depth)
	if c.edgeCount > 0 {
		out = c.lines(out, px, py, depth)
	}
	return out
}

// volumeSpan is the stretch of a pixel's ray that lies in the volume as it
// is drawn: between the near plane and whatever stops the ray, inside the
// clip planes and the field's box. The ray is origin + t·dir in the frame's
// space, ol + t·dl in local coordinates and og + t·dg in the grid's, for t
// from t0 to t1; length is the local units of one t.
type volumeSpan struct {
	origin, dir    nt3dmath.Vec3
	ol, dl, og, dg nt3dmath.Vec3
	t0, t1, length float32
}

// span is the stretch of the ray through the pixel whose center is (px,
// py) that lies in the volume, if any does: depth is the depth buffer's
// value there, 1 or more where nothing opaque is.
func (c *volumeCaster) span(px, py, depth float32) (s volumeSpan, ok bool) {
	nx, ny := 2*px/c.width-1, 1-2*py/c.height
	near, ok := c.unproject(nx, ny, 0)
	if !ok {
		return s, false
	}
	// The ray, in frame space, and the stretch of it between the near plane
	// and whatever stops it.
	var origin, dir nt3dmath.Vec3
	t0, t1 := float32(0), float32(volumeFar)
	if c.perspective {
		origin = c.eye
		dir = c.forward.Add(c.right.Scale(nx)).Add(c.up.Scale(ny)).Normalize()
		t0 = max(0, near.Sub(origin).Dot(dir))
	} else {
		origin = near
		ahead, ok := c.unproject(nx, ny, 1)
		if !ok {
			if ahead, ok = c.unproject(nx, ny, .5); !ok {
				return s, false
			}
		}
		dir = ahead.Sub(near).Normalize()
	}
	if stop, ok := c.unproject(nx, ny, min(depth, 1)); ok {
		t1 = stop.Sub(origin).Dot(dir)
	}
	ol, dl := c.toLocal.Point(origin), c.toLocal.Direction(dir)
	for i := range c.clipCount {
		n := nt3dmath.Vec3{X: c.clips[i][0], Y: c.clips[i][1], Z: c.clips[i][2]}
		a, b := n.Dot(ol)-c.clips[i][3], n.Dot(dl)
		switch {
		case b > 0:
			t0 = max(t0, -a/b)
		case b < 0:
			t1 = min(t1, -a/b)
		case a < 0:
			return s, false
		}
	}
	og, dg := c.toGrid.Point(ol), c.toGrid.Direction(dl)
	size := c.vol.size
	t0, t1, ok = nt3dmath.Ray{Origin: og, Direction: dg}.Probe().Span(
		nt3dmath.Vec3{X: -.5, Y: -.5, Z: -.5},
		nt3dmath.Vec3{X: float32(size[0]) - .5, Y: float32(size[1]) - .5, Z: float32(size[2]) - .5}, t0, t1)
	length := float32(math.Sqrt(float64(dl.Dot(dl)))) // Local units for each unit of t.
	if !ok || !(t1 > t0) || !(length > 0) {
		return s, false
	}
	return volumeSpan{origin: origin, dir: dir, ol: ol, dl: dl, og: og, dg: dg, t0: t0, t1: t1, length: length}, true
}

// steps is how a span is walked: count whole steps of stride local units,
// each absorbing as weight steps of the style's do, then one of rest.
func (c *volumeCaster) steps(s *volumeSpan) (count, stride, weight, rest float32) {
	// Whole steps, sampled at their middles, then what is left over as one
	// shorter step: together they cover the stretch exactly, whatever the
	// step. A stretch of more than MaxVolumeSteps steps is covered by that
	// many longer ones.
	span := (s.t1 - s.t0) * s.length
	stride, count = c.step, span/c.step
	weight, rest = 1, 0
	if count >= MaxVolumeSteps {
		count = MaxVolumeSteps
		stride = span / MaxVolumeSteps
		weight = stride / c.step
	} else {
		count = float32(math.Floor(float64(count)))
		rest = span - count*stride
	}
	return count, stride, weight, rest
}

// march is what the field and its sections add to a pixel.
func (c *volumeCaster) march(m *brickMemo, px, py, depth float32) (out [4]float32) {
	span, ok := c.span(px, py, depth)
	if !ok {
		return out
	}
	ol, dl, og, dg, t0, t1, length := span.ol, span.dl, span.og, span.dg, span.t0, span.t1, span.length
	count, stride, weight, rest := c.steps(&span)
	ray := volumeRay{og: og, dg: dg, start: og.Add(dg.Scale(t0)), along: dg.Scale(1 / length), length: length, view: span.dir.Scale(-1)}
	// The sections the ray meets between its ends, nearest first.
	for i := range c.sectionCount {
		s := &c.sections[i]
		n := nt3dmath.Vec3{X: s.plane[0], Y: s.plane[1], Z: s.plane[2]}
		a, b := n.Dot(ol), n.Dot(dl)
		if b == 0 {
			continue
		}
		// Where the ray meets the plane and, for a slab, its other face.
		ta := -(a - s.plane[3]) / b
		tb := -(a - s.far) / b
		ta, tb = min(ta, tb), max(ta, tb)
		if s.far == s.plane[3] {
			if !(ta >= t0 && ta <= t1) {
				continue
			}
		} else if ta, tb = max(ta, t0), min(tb, t1); !(tb > ta) {
			continue
		}
		at := ray.count
		for at > 0 && ray.hits[at-1].ta > ta {
			ray.hits[at] = ray.hits[at-1]
			at--
		}
		ray.hits[at] = sectionHit{index: i, ta: ta, tb: tb, at: (ta - t0) * length}
		ray.count++
	}
	n := int(count)
	next := c.next
	if next == nil {
		next = &noVolume
	}
	switch c.vol.format {
	case VolumeUint8:
		return castSamples(c, m, c.vol.u8, next.u8, &ray, n, stride, weight, rest)
	case VolumeInt16:
		return castSamples(c, m, c.vol.i16, next.i16, &ray, n, stride, weight, rest)
	case VolumeUint16:
		return castSamples(c, m, c.vol.u16, next.u16, &ray, n, stride, weight, rest)
	}
	return castSamples(c, m, c.vol.f32, next.f32, &ray, n, stride, weight, rest)
}

// casterSection is a section prepared for a frame: its plane, resolved, and
// its slab's far face as an offset along the same normal; its window; and
// its tint, as encoded.
type casterSection struct {
	plane     [4]float32
	far       float32
	opacity   float32
	slab      VolumeSlab
	transfer  bool
	lo, scale float32
	tint      [3]float32
}

// sectionHit is where a ray meets a section: from ta to tb along it, the
// same for a section without thickness, at local units from the ray's start.
type sectionHit struct {
	index  int
	ta, tb float32
	at     float32
}

// volumeRay is a ray's stretch inside the field, in grid coordinates: p at
// t is og + t·dg, start is where the stretch begins, along is the grid
// coordinates of one local unit, and length the local units of one t. hits
// are the sections it meets, nearest first.
type volumeRay struct {
	og, dg, start, along nt3dmath.Vec3
	length               float32
	view                 nt3dmath.Vec3 // Toward the eye, in the frame's space: a unit vector.
	hits                 [MaxVolumeSections]sectionHit
	count                int
}

// volumeSlabSteps is the most samples a ray takes across a section's slab.
const volumeSlabSteps = 32

// sectionColor is what a section shows where a ray meets it: its color, and
// its opacity, which is zero where there is no sample to show.
func (c *volumeCaster) sectionColor(m *brickMemo, ray *volumeRay, h *sectionHit) (rgba [4]float32) {
	s := &c.sections[h.index]
	var value float32
	seen := false
	if h.tb > h.ta {
		// A slab: samples at the middles of equal steps across it, as many
		// as the style's step asks for, within volumeSlabSteps.
		n := int(min(max(float32(math.Ceil(float64((h.tb-h.ta)*ray.length/c.step))), 1), volumeSlabSteps))
		sum := float32(0)
		count := float32(0)
		for k := range n {
			t := h.ta + (h.tb-h.ta)*(float32(k)+.5)/float32(n)
			x, ok := c.sample(m, ray.og.Add(ray.dg.Scale(t)))
			if !ok {
				continue
			}
			switch {
			case !seen:
				value = x
			case s.slab == VolumeSlabMax:
				value = max(value, x)
			case s.slab == VolumeSlabMin:
				value = min(value, x)
			}
			sum, count, seen = sum+x, count+1, true
		}
		if seen && s.slab == VolumeSlabMean {
			value = sum / count
		}
	} else {
		value, seen = c.sample(m, ray.og.Add(ray.dg.Scale(h.ta)))
	}
	if !seen {
		return rgba
	}
	if c.labels != nil {
		// The label of the place on the section's plane, laid over its
		// color once that is found.
		defer c.mark(&rgba, ray.og.Add(ray.dg.Scale(h.ta)))
	}
	x := min(max((value-s.lo)*s.scale, 0), 1)
	if s.transfer {
		// The transfer function's color where the section's own window puts
		// the sample, tinted in the light the frame works in.
		at := x * (volumeLUTSize - 1)
		i := min(int(at), volumeLUTSize-2)
		f := at - float32(i)
		a, b := &c.sectionLUT[i], &c.sectionLUT[i+1]
		for k := range 3 {
			rgba[k] = (a[k] + (b[k]-a[k])*f) * c.working(s.tint[k])
		}
	} else {
		// Gray as it is displayed: a sample half way up the window is half
		// gray on the screen.
		for k := range 3 {
			rgba[k] = c.working(x * s.tint[k])
		}
	}
	rgba[3] = s.opacity
	return rgba
}

// working takes an encoded color component to the light the frame works in.
func (c *volumeCaster) working(encoded float32) float32 {
	if c.linear {
		return float32(decodeSRGB(float64(encoded)))
	}
	return encoded
}

// noVolume stands for no next volume.
var noVolume Volume

// castSamples walks a ray's stretch inside the field: n steps of stride
// local units from start, each absorbing as weight whole steps do, then one
// of rest. The sections the ray meets are laid over what is behind them as
// the walk reaches each: in front of the samples beyond it, and behind
// those before. A section divides a maximum intensity projection, which
// has no depth of its own, in two: the maximum of what is in front of the
// section is drawn over it, and that of what is behind shows through what
// the two leave.
func castSamples[T volumeSample](c *volumeCaster, m *brickMemo, data, next []T, ray *volumeRay, n int, stride, weight, rest float32) (out [4]float32) {
	size := c.vol.size
	start, along := ray.start, ray.along
	most, seen := float32(-math.MaxFloat32), false
	through := float32(1) // How much of what is behind still shows.
	last := n
	if rest > 1e-4*c.step {
		last++
	}
	// field is the samples at a place, mixed with the next volume's.
	field := func(x, y, z float32) float32 {
		s := trilinear(data, size, x, y, z)
		if next != nil {
			s += (trilinear(next, size, x, y, z) - s) * c.blend
		}
		return s
	}
	reached := 0 // The first section not yet reached.
	var phases [scatterOrders]float32
	pace := float32(0) // Cells of the light to a step, when a ray may leap through clear air.
	if c.scatter.on {
		phases = c.scatter.phases(ray.view.Scale(-1))
		c.scatter.read()
		if !c.labelSolid {
			pace = c.scatter.pace(size, along.Scale(stride))
		}
	}
walk:
	for i := 0; i < last; i++ {
		at, w := (float32(i)+.5)*stride, weight
		if i == n {
			at, w = float32(n)*stride+rest/2, rest/c.step
		}
		for reached < ray.count && ray.hits[reached].at <= at {
			// The maximum met since the last section, then the section.
			if seen {
				out, through = layOver(out, through, c.transfer(c.mapped(most)))
				most, seen = -math.MaxFloat32, false
			}
			out, through = layOver(out, through, c.sectionColor(m, ray, &ray.hits[reached]))
			reached++
			if through < volumeOpaque {
				break walk
			}
		}
		p := start.Add(along.Scale(at))
		if c.labelSolid {
			// A label drawn in the volume: a haze of its color, in front of
			// the field at the same place.
			if label, _, _, _ := c.labelAt(p); label != 0 {
				if st := &c.palette[label]; st.solid > 0 {
					a := st.solidStep
					if w != 1 {
						a = stepOpacity(st.solid, w*c.stepLengths)
					}
					a *= through
					out[0], out[1], out[2] = out[0]+st.rgb[0]*a, out[1]+st.rgb[1]*a, out[2]+st.rgb[2]*a
					through -= a
				}
			}
		}
		var s float32
		if c.bricked {
			// A brick that is not held adds nothing to the ray.
			var ok bool
			if s, ok = c.vol.brickSampleCoarse(m, c.absent, c.coarse, p.X, p.Y, p.Z); !ok {
				continue
			}
		} else {
			s = field(p.X, p.Y, p.Z)
		}
		if c.mode == VolumeMIP {
			most, seen = max(most, s), true
			continue
		}
		entry, f := c.mapped(s)
		rgba := c.transfer(entry, f)
		a := rgba[3]
		if w != 1 {
			a = stepOpacity(c.opacity[entry]+(c.opacity[entry+1]-c.opacity[entry])*f, w*c.stepLengths)
		}
		if pace > 0 && a == 0 {
			i += c.scatter.leap(size, p, pace)
			continue
		}
		if c.lit && a > 0 {
			// The field's gradient here, by central differences a sample
			// to either side, over what the field's edge leaves of them.
			var g nt3dmath.Vec3
			for k, axis := range [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {Z: 1}} {
				at := [3]float32{p.X, p.Y, p.Z}[k]
				last := float32(size[k] - 1)
				lo, hi := min(max(at-1, 0), last), min(max(at+1, 0), last)
				if !(hi > lo) {
					continue
				}
				below, above := s, s
				if c.bricked {
					if x, ok := c.vol.brickSampleCoarse(m, c.absent, c.coarse, p.X+axis.X*(lo-at), p.Y+axis.Y*(lo-at), p.Z+axis.Z*(lo-at)); ok {
						below = x
					}
					if x, ok := c.vol.brickSampleCoarse(m, c.absent, c.coarse, p.X+axis.X*(hi-at), p.Y+axis.Y*(hi-at), p.Z+axis.Z*(hi-at)); ok {
						above = x
					}
				} else {
					below = field(p.X+axis.X*(lo-at), p.Y+axis.Y*(lo-at), p.Z+axis.Z*(lo-at))
					above = field(p.X+axis.X*(hi-at), p.Y+axis.Y*(hi-at), p.Z+axis.Z*(hi-at))
				}
				d := (above - below) / (hi - lo)
				switch k {
				case 0:
					g.X = d
				case 1:
					g.Y = d
				default:
					g.Z = d
				}
			}
			local := nt3dmath.Vec3{X: c.gradLocal[0].Dot(g), Y: c.gradLocal[1].Dot(g), Z: c.gradLocal[2].Dot(g)}
			steep := min(float32(math.Sqrt(float64(local.Dot(local))))*c.edgeScale, 1)
			if c.gradientOpacity > 0 {
				a = stepOpacity((c.opacity[entry]+(c.opacity[entry+1]-c.opacity[entry])*f)*(1-c.gradientOpacity*(1-steep)), w*c.stepLengths)
			}
			if steep > 0 {
				n := nt3dmath.Vec3{X: c.gradWorld[0].Dot(local), Y: c.gradWorld[1].Dot(local), Z: c.gradWorld[2].Dot(local)}.Normalize()
				l := c.light
				if l == (nt3dmath.Vec3{}) {
					l = ray.view
				}
				shade := c.ambient + c.diffuse*abs(n.Dot(l))
				gloss := float32(0)
				if c.specular > 0 {
					gloss = c.specular * float32(math.Pow(float64(abs(n.Dot(l.Add(ray.view).Normalize()))), float64(c.shininess)))
				}
				for k := range 3 {
					rgba[k] = rgba[k]*(1+(shade-1)*steep) + gloss*steep
				}
			}
		}
		if c.scatter.on && a > 0 {
			light := c.scatter.at(size, &phases, p)
			for k := range 3 {
				rgba[k] *= light[k]
			}
		}
		a *= through
		out[0], out[1], out[2] = out[0]+rgba[0]*a, out[1]+rgba[1]*a, out[2]+rgba[2]*a
		through -= a
		if through < volumeOpaque {
			break
		}
	}
	if seen {
		out, through = layOver(out, through, c.transfer(c.mapped(most)))
	}
	for ; reached < ray.count && through >= volumeOpaque; reached++ {
		out, through = layOver(out, through, c.sectionColor(m, ray, &ray.hits[reached]))
	}
	out[3] = 1 - through
	return out
}

// layOver lays a color of some opacity behind what a ray has gathered:
// through is how much of what is behind still shows.
func layOver(out [4]float32, through float32, rgba [4]float32) ([4]float32, float32) {
	a := rgba[3] * through
	out[0], out[1], out[2] = out[0]+rgba[0]*a, out[1]+rgba[1]*a, out[2]+rgba[2]*a
	return out, through - a
}

// sample reads the field at grid coordinates, and reports whether there is
// a sample there to read.
func (c *volumeCaster) sample(m *brickMemo, p nt3dmath.Vec3) (float32, bool) {
	if c.bricked {
		return c.vol.brickSampleCoarse(m, c.absent, c.coarse, p.X, p.Y, p.Z)
	}
	s := c.vol.sample(p.X, p.Y, p.Z)
	if c.next != nil {
		s += (c.next.sample(p.X, p.Y, p.Z) - s) * c.blend
	}
	return s, true
}

// mapped is where a sample falls in the transfer function's table, through
// the style's range: the entry at or below it and how far it is toward the
// next. The last entry is never the first of a pair.
func (c *volumeCaster) mapped(s float32) (int, float32) {
	x := (s - c.lo) * c.scale
	if !(x > 0) {
		return 0, 0
	}
	if x >= 1 {
		return volumeLUTSize - 2, 1
	}
	x *= volumeLUTSize - 1
	i := min(int(x), volumeLUTSize-2)
	return i, x - float32(i)
}

// transfer is the table's color and opacity at a mapped sample.
func (c *volumeCaster) transfer(i int, f float32) [4]float32 {
	a, b := &c.lut[i], &c.lut[i+1]
	return [4]float32{a[0] + (b[0]-a[0])*f, a[1] + (b[1]-a[1])*f, a[2] + (b[2]-a[2])*f, a[3] + (b[3]-a[3])*f}
}

// screenRect is the pixels the volume's box and its lines can cover, x0..x1 and y0..y1
// exclusive of the last: the whole target when a corner of the box is at or
// behind the camera.
func (c *volumeCaster) screenRect(clip nt3dmath.Mat4) (x0, y0, x1, y1 int) {
	w, h := int(c.width), int(c.height)
	loX, loY, hiX, hiY := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for corner := range 8 {
		x, y, _, cw := clip.Transform(c.vol.gridToLocal.Point(c.vol.corner(corner)))
		if !(cw > 1e-6) {
			return 0, 0, w, h
		}
		sx, sy := (x/cw+1)*c.width*.5, (1-y/cw)*c.height*.5
		loX, loY, hiX, hiY = min(loX, sx), min(loY, sy), max(hiX, sx), max(hiY, sy)
	}
	if !validFloat(loX, loY, hiX, hiY) {
		return 0, 0, w, h
	}
	// Room for the outlines and lines, which may reach beyond the box, and
	// for their width.
	margin := float32(0)
	for i := range c.edgeCount {
		for _, end := range [2][3]float32{c.edges[i].a, c.edges[i].b} {
			sx, sy := end[0]/c.frameScale[0], end[1]/c.frameScale[1]
			loX, loY, hiX, hiY = min(loX, sx), min(loY, sy), max(hiX, sx), max(hiY, sy)
		}
		margin = max(margin, (c.edges[i].half+1)/c.frameScale[0])
	}
	clampInt := func(v float32, most int) int { return int(max(0, min(float32(most), v))) }
	return clampInt(loX-1-margin, w), clampInt(loY-1-margin, h), clampInt(hiX+2+margin, w), clampInt(hiY+2+margin, h)
}

// facingNormal is the normal, in a draw's local coordinates, of the planes
// that world takes to ones square to a direction: a normal goes from world
// to local coordinates by world's transpose, as a direction does not when
// the scale is uneven.
func facingNormal(world nt3dmath.Mat4, forward nt3dmath.Vec3) nt3dmath.Vec3 {
	return nt3dmath.Vec3{
		X: world[0]*forward.X + world[1]*forward.Y + world[2]*forward.Z,
		Y: world[4]*forward.X + world[5]*forward.Y + world[6]*forward.Z,
		Z: world[8]*forward.X + world[9]*forward.Y + world[10]*forward.Z,
	}
}

// VolumeView is the way a plane square to the frame's view faces, as a unit
// vector in the local coordinates of the draw of a scene node: the normal
// of a Facing plane of a volume on that node, for VolumeClip.Resolve. It is
// the direction the frame looks in, but for a node with an uneven scale,
// where a plane square to that would not look square. It reports false when the frame has no draw of the node, or the node's transform
// cannot be inverted.
func (f Frame) VolumeView(node NodeID) (nt3dmath.Vec3, bool) {
	for i := range f.Draws {
		if d := &f.Draws[i]; d.Node == node {
			_, ok := d.world().InverseAffine()
			toward := facingNormal(d.world(), f.Forward).Normalize()
			if !ok || toward == (nt3dmath.Vec3{}) || !finiteVec(toward) {
				return nt3dmath.Vec3{}, false
			}
			return toward, true
		}
	}
	return nt3dmath.Vec3{}, false
}
