// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"fmt"
	"image/color"
	"sync"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// MaxVolumeLabels is how many labels a VolumeLabels field tells apart: 0,
// which is no label, and 1 to 255.
const MaxVolumeLabels = 256

// VolumeLabels is a field of labels on a volume's grid: one small integer a
// sample, in the grid's own order, saying what the sample belongs to, with
// 0 for nothing. Geometry.VolumeLabels shows one over a Volume of the same
// size, as VolumeStyle.Labels says each label is drawn: a segmentation over
// the scan it was made from. Labels are categories, so they are never
// mixed: a place has the label of its nearest sample.
//
// Unlike a Volume, labels change: Update replaces a box of them, as a
// brush does, and a GPU renderer then uploads that box alone. A frame made
// before an Update draws the labels as they are when it is drawn. Do not
// call Update while a renderer is drawing.
type VolumeLabels struct {
	size     [3]int
	data     []uint8
	id       uint64
	mu       sync.Mutex
	revision uint64
	edits    []labelEdit
}

// labelEdit is a box of labels that an Update replaced, and the revision
// the field reached with it.
type labelEdit struct {
	revision uint64
	lo, hi   [3]int // The box, the last of each axis excluded.
}

// labelEdits is how many updates a field remembers the boxes of. A
// renderer that last drew before them uploads the whole field again.
const labelEdits = 64

// NewVolumeLabels makes a field of labels, size[0]·size[1]·size[2] of them,
// i running fastest as a VolumeGrid's samples do. It copies them. A size
// outside 1..MaxVolumeDimension, or labels of another length, is ErrVolume.
func NewVolumeLabels(size [3]int, labels []uint8) (*VolumeLabels, error) {
	count := int64(1)
	for k, n := range size {
		if n < 1 || n > MaxVolumeDimension {
			return nil, fmt.Errorf("%w: label size %d along axis %d, outside 1..%d", ErrVolume, n, k, MaxVolumeDimension)
		}
		count *= int64(n)
	}
	if count > MaxVolumeBytes || int64(len(labels)) != count {
		return nil, fmt.Errorf("%w: %d labels for a %d×%d×%d grid, which holds %d (at most %d)", ErrVolume, len(labels), size[0], size[1], size[2], count, MaxVolumeBytes)
	}
	l := &VolumeLabels{size: size, data: make([]uint8, len(labels)), id: nextRevision.Add(1), revision: 1}
	copy(l.data, labels)
	return l, nil
}

// Size is the number of labels along i, j and k.
func (l *VolumeLabels) Size() [3]int { return l.size }

// At is the label of sample (i, j, k), or 0 where there is none.
func (l *VolumeLabels) At(i, j, k int) uint8 {
	if l == nil || i < 0 || j < 0 || k < 0 || i >= l.size[0] || j >= l.size[1] || k >= l.size[2] {
		return 0
	}
	return l.data[i+l.size[0]*(j+l.size[1]*k)]
}

// Labels is the labels themselves, i running fastest: the field's own
// slice, not a copy, for reading a surface or a count out of. Change them
// through Update.
func (l *VolumeLabels) Labels() []uint8 { return l.data }

// Update replaces a box of the labels: size[0]·size[1]·size[2] of them from
// sample start, i running fastest. A GPU renderer uploads the box, and no
// more, when it next draws the labels. A box that is not within the field,
// or labels of another length, is ErrVolume.
func (l *VolumeLabels) Update(start, size [3]int, labels []uint8) error {
	count := 1
	var hi [3]int
	for k := range 3 {
		if start[k] < 0 || size[k] < 1 || size[k] > l.size[k]-start[k] {
			return fmt.Errorf("%w: a label update from %v of size %v is not within a %v field", ErrVolume, start, size, l.size)
		}
		count *= size[k]
		hi[k] = start[k] + size[k]
	}
	if len(labels) != count {
		return fmt.Errorf("%w: %d labels for a box that holds %d", ErrVolume, len(labels), count)
	}
	at := 0
	for z := start[2]; z < hi[2]; z++ {
		for y := start[1]; y < hi[1]; y++ {
			row := start[0] + l.size[0]*(y+l.size[1]*z)
			copy(l.data[row:row+size[0]], labels[at:at+size[0]])
			at += size[0]
		}
	}
	l.mu.Lock()
	l.revision++
	if len(l.edits) == labelEdits {
		l.edits = append(l.edits[:0], l.edits[1:]...)
	}
	l.edits = append(l.edits, labelEdit{l.revision, start, hi})
	l.mu.Unlock()
	return nil
}

// since is the box that holds every label changed after a revision, and
// the revision the field is at now. whole reports that the field has
// forgotten some of those changes, or that there were none to remember:
// all of it is then to be taken.
func (l *VolumeLabels) since(revision uint64) (lo, hi [3]int, now uint64, whole bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now = l.revision
	if revision == 0 || now-revision > uint64(len(l.edits)) {
		return lo, l.size, now, true
	}
	lo = l.size
	for _, e := range l.edits {
		if e.revision <= revision {
			continue
		}
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], e.lo[k]), max(hi[k], e.hi[k])
		}
	}
	return lo, hi, now, false
}

// VolumeLabel is how one label of a VolumeLabels field is drawn. The zero
// value draws nothing of it.
type VolumeLabel struct {
	// Color is the label's color, and its alpha how strongly it marks the
	// sections it lies on: laid over the section's own picture, across the
	// label or, with Outline, along its edge. A zero alpha leaves sections
	// unmarked.
	Color color.RGBA
	// Outline marks only the label's edge on sections: the samples of it
	// that have a neighbor of another label.
	Outline bool
	// Solid draws the label in the composited volume itself, as a haze of
	// its color this opaque over one OpacityLength, in front of the field
	// there: a region shown in place, without a surface made of it. Zero
	// draws none. VolumeMIP does not draw it.
	Solid float32
	// Hidden draws nothing of the label, whatever the rest says.
	Hidden bool
}

// casterLabel is a label's style prepared for a frame: its color in the
// light the frame works in, its opacity on sections, negative when it
// marks its edge alone, and in the volume, straight and over one step.
type casterLabel struct {
	rgb              [3]float32
	fill             float32
	solid, solidStep float32
}

// labels prepares the draw's labels for the frame.
func (c *volumeCaster) setLabels(d *Draw) {
	l := d.Geometry.VolumeLabels
	if l == nil || l.size != c.vol.size {
		return
	}
	for i, s := range d.Geometry.VolumeStyle.Labels {
		if i == 0 || i >= MaxVolumeLabels || s.Hidden {
			continue
		}
		p := &c.palette[i]
		p.rgb = [3]float32{c.working(float32(s.Color.R) / 255), c.working(float32(s.Color.G) / 255), c.working(float32(s.Color.B) / 255)}
		if p.fill = float32(s.Color.A) / 255; p.fill > 0 {
			c.labels = l
		}
		if s.Outline {
			p.fill = -p.fill
		}
		if s.Solid > 0 && c.mode == VolumeComposite {
			p.solid, p.solidStep = s.Solid, stepOpacity(s.Solid, c.stepLengths)
			c.labels, c.labelSolid = l, true
		}
	}
}

// labelAt is the label at grid coordinates: that of the nearest sample.
func (c *volumeCaster) labelAt(p nt3dmath.Vec3) (label uint8, i, j, k int) {
	size := c.vol.size
	i = int(min(max(p.X+.5, 0), float32(size[0]-1)))
	j = int(min(max(p.Y+.5, 0), float32(size[1]-1)))
	k = int(min(max(p.Z+.5, 0), float32(size[2]-1)))
	return c.labels.data[i+size[0]*(j+size[1]*k)], i, j, k
}

// labelEdge reports whether a sample of a label has a neighbor, along an
// axis, of another.
func (c *volumeCaster) labelEdge(label uint8, i, j, k int) bool {
	l := c.labels
	return l.At(max(i-1, 0), j, k) != label || l.At(min(i+1, l.size[0]-1), j, k) != label ||
		l.At(i, max(j-1, 0), k) != label || l.At(i, min(j+1, l.size[1]-1), k) != label ||
		l.At(i, j, max(k-1, 0)) != label || l.At(i, j, min(k+1, l.size[2]-1)) != label
}

// mark lays a place's label over a section's color there.
func (c *volumeCaster) mark(rgba *[4]float32, p nt3dmath.Vec3) {
	label, i, j, k := c.labelAt(p)
	s := &c.palette[label]
	if label == 0 || s.fill == 0 {
		return
	}
	fill := s.fill
	if fill < 0 {
		if !c.labelEdge(label, i, j, k) {
			return
		}
		fill = -fill
	}
	for n := range 3 {
		rgba[n] += (s.rgb[n] - rgba[n]) * fill
	}
}
