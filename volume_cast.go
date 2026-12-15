// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"math"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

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
	clips              [MaxVolumeClips][4]float32
	clipCount          int
	sectionOpacity     float32
	// lut is the transfer function. Its alpha is the opacity itself for
	// VolumeMIP and, for VolumeComposite, what one whole step absorbs,
	// 1-(1-a)^stepLengths, so that a ray raises nothing to a power as it
	// goes. Only a ray's odd last step, or the longer steps of a ray held to
	// MaxVolumeSteps, work from the opacity itself, which opacity holds:
	// what a whole step absorbs is too near 0 or 1 to scale again.
	lut         [volumeLUTSize][4]float32
	opacity     [volumeLUTSize]float32
	stepLengths float32 // A whole step, in opacity lengths.
	// bricked says the samples are read through the volume's bricks: those
	// of a VolumeSource, or, when absent is set, a volume drawn as a GPU
	// renderer that holds only some of its bricks draws it, for comparison.
	bricked bool
	absent  []bool
}

// newVolumeCaster prepares a frame's volume draw for casting at a target of
// width by height pixels, and reports whether there is anything to cast.
func newVolumeCaster(f *Frame, d *Draw, width, height int) (c volumeCaster, ok bool) {
	v := d.Geometry.Volume
	if v == nil || v.id == 0 || width < 1 || height < 1 {
		return c, false
	}
	style := &d.Geometry.VolumeStyle
	c.vol = v
	c.absent = volumeAbsentBricks(v)
	c.bricked = v.source != nil || c.absent != nil
	if c.inverse, ok = f.Matrix.Inverse(); !ok {
		return c, false
	}
	if c.toLocal, ok = d.world().InverseAffine(); !ok {
		return c, false
	}
	c.toGrid = v.localToGrid
	c.eye, c.perspective = f.Eye, f.Perspective
	c.right, c.up, c.forward = f.skyBasis()
	c.width, c.height = float32(width), float32(height)
	c.mode = style.Mode
	c.sectionOpacity = style.SectionOpacity
	c.lo, c.scale = style.scalarRange(v)
	var opacityLength float32
	c.step, opacityLength = style.lengths(v)
	for _, clip := range style.Clip {
		if c.clipCount == len(c.clips) {
			break
		}
		c.clips[c.clipCount] = [4]float32{clip.Normal.X, clip.Normal.Y, clip.Normal.Z, clip.Offset}
		c.clipCount++
	}
	c.lut = style.lut(f.Linear)
	c.stepLengths = c.step / opacityLength
	for i := range c.lut {
		c.opacity[i] = c.lut[i][3]
		if c.mode == VolumeComposite {
			c.lut[i][3] = stepOpacity(c.lut[i][3], c.stepLengths)
		}
	}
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
	nx, ny := 2*px/c.width-1, 1-2*py/c.height
	near, ok := c.unproject(nx, ny, 0)
	if !ok {
		return out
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
				return out
			}
		}
		dir = ahead.Sub(near).Normalize()
	}
	if stop, ok := c.unproject(nx, ny, min(depth, 1)); ok {
		t1 = stop.Sub(origin).Dot(dir)
	}
	ol, dl := c.toLocal.Point(origin), c.toLocal.Direction(dir)
	var sectionT, sectionDir float32
	for i := range c.clipCount {
		n := nt3dmath.Vec3{X: c.clips[i][0], Y: c.clips[i][1], Z: c.clips[i][2]}
		a, b := n.Dot(ol)-c.clips[i][3], n.Dot(dl)
		if i == 0 && c.sectionOpacity > 0 && b != 0 {
			sectionT, sectionDir = -a/b, b
		}
		switch {
		case b > 0:
			t0 = max(t0, -a/b)
		case b < 0:
			t1 = min(t1, -a/b)
		case a < 0:
			return out
		}
	}
	og, dg := c.toGrid.Point(ol), c.toGrid.Direction(dl)
	size := c.vol.size
	t0, t1, ok = nt3dmath.Ray{Origin: og, Direction: dg}.Probe().Span(
		nt3dmath.Vec3{X: -.5, Y: -.5, Z: -.5},
		nt3dmath.Vec3{X: float32(size[0]) - .5, Y: float32(size[1]) - .5, Z: float32(size[2]) - .5}, t0, t1)
	length := float32(math.Sqrt(float64(dl.Dot(dl)))) // Local units for each unit of t.
	if !ok || !(t1 > t0) || !(length > 0) {
		return out
	}
	// Whole steps, sampled at their middles, then what is left over as one
	// shorter step: together they cover the stretch exactly, whatever the
	// step. A stretch of more than MaxVolumeSteps steps is covered by that
	// many longer ones.
	span := (t1 - t0) * length
	stride, count := c.step, span/c.step
	weight, rest := float32(1), float32(0)
	if count >= MaxVolumeSteps {
		count = MaxVolumeSteps
		stride = span / MaxVolumeSteps
		weight = stride / c.step
	} else {
		count = float32(math.Floor(float64(count)))
		rest = span - count*stride
	}
	start := og.Add(dg.Scale(t0))
	along := dg.Scale(1 / length) // Grid coordinates for each local unit along the ray.
	n := int(count)
	switch c.vol.format {
	case VolumeUint8:
		out = castSamples(c, m, c.vol.u8, start, along, n, stride, weight, rest)
	case VolumeInt16:
		out = castSamples(c, m, c.vol.i16, start, along, n, stride, weight, rest)
	case VolumeUint16:
		out = castSamples(c, m, c.vol.u16, start, along, n, stride, weight, rest)
	default:
		out = castSamples(c, m, c.vol.f32, start, along, n, stride, weight, rest)
	}
	// A fixed plane may face away from the camera after orbiting.
	if sectionDir != 0 && sectionT >= t0 && sectionT <= t1 {
		p := og.Add(dg.Scale(sectionT))
		s, ok := c.sample(m, p)
		if !ok {
			return out
		}
		gray := min(max((s-c.lo)*c.scale, 0), 1)
		a := c.sectionOpacity
		for k := range 3 {
			if sectionDir > 0 {
				out[k] = a*gray + (1-a)*out[k]
			} else {
				out[k] += a * gray * (1 - out[3])
			}
		}
		out[3] += a * (1 - out[3])
	}
	return out
}

// castSamples walks a ray's stretch inside the field: n steps of stride
// local units from start, each absorbing as weight whole steps do, then one
// of rest.
func castSamples[T volumeSample](c *volumeCaster, m *brickMemo, data []T, start, along nt3dmath.Vec3, n int, stride, weight, rest float32) (out [4]float32) {
	size := c.vol.size
	most, seen := float32(-math.MaxFloat32), false
	through := float32(1) // How much of what is behind still shows.
	last := n
	if rest > 1e-4*c.step {
		last++
	}
	for i := range last {
		at, w := (float32(i)+.5)*stride, weight
		if i == n {
			at, w = float32(n)*stride+rest/2, rest/c.step
		}
		p := start.Add(along.Scale(at))
		var s float32
		if c.bricked {
			// A brick that is not held adds nothing to the ray.
			var ok bool
			if s, ok = c.vol.brickSample(m, c.absent, p.X, p.Y, p.Z); !ok {
				continue
			}
		} else {
			s = trilinear(data, size, p.X, p.Y, p.Z)
		}
		if c.mode == VolumeMIP {
			most, seen = max(most, s), true
			continue
		}
		i, f := c.mapped(s)
		rgba := c.transfer(i, f)
		a := rgba[3]
		if w != 1 {
			a = stepOpacity(c.opacity[i]+(c.opacity[i+1]-c.opacity[i])*f, w*c.stepLengths)
		}
		a *= through
		out[0], out[1], out[2] = out[0]+rgba[0]*a, out[1]+rgba[1]*a, out[2]+rgba[2]*a
		through -= a
		if through < volumeOpaque {
			break
		}
	}
	if c.mode == VolumeMIP {
		if !seen {
			return out
		}
		rgba := c.transfer(c.mapped(most))
		return [4]float32{rgba[0] * rgba[3], rgba[1] * rgba[3], rgba[2] * rgba[3], rgba[3]}
	}
	out[3] = 1 - through
	return out
}

// sample reads the field at grid coordinates, and reports whether there is
// a sample there to read.
func (c *volumeCaster) sample(m *brickMemo, p nt3dmath.Vec3) (float32, bool) {
	if c.bricked {
		return c.vol.brickSample(m, c.absent, p.X, p.Y, p.Z)
	}
	return c.vol.sample(p.X, p.Y, p.Z), true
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

// screenRect is the pixels the volume's box can cover, x0..x1 and y0..y1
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
	clampInt := func(v float32, most int) int { return int(max(0, min(float32(most), v))) }
	return clampInt(loX-1, w), clampInt(loY-1, h), clampInt(hiX+2, w), clampInt(hiY+2, h)
}
