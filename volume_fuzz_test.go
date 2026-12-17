// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"context"
	"errors"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// fuzzSizes are the sizes a fuzzed grid is given along an axis: the ones
// that fit, and the ones whose products overflow or are refused.
var fuzzSizes = [...]int{1, 1, 2, 2, 3, 4, 5, 8, 0, -1, MaxVolumeDimension, MaxVolumeDimension + 1, 1 << 20, 1 << 31, math.MaxInt, math.MinInt}

// fuzzGridSamples is the most samples a fuzzed grid is given: its sizes may
// claim any number, but nothing larger is allocated for them.
const fuzzGridSamples = 4096

// grid is any grid at all, over at most fuzzGridSamples samples: its sizes
// may not match them, or multiply past an int.
func (r *fuzzStream) grid() VolumeGrid {
	g := VolumeGrid{Size: [3]int{fuzzSizes[int(r.u8())%len(fuzzSizes)], fuzzSizes[int(r.u8())%len(fuzzSizes)], fuzzSizes[int(r.u8())%len(fuzzSizes)]}}
	// Usually as many samples as the sizes ask for, when that is few.
	n := int(r.u8()) * 16
	if count := int64(g.Size[0]) * int64(g.Size[1]) * int64(g.Size[2]); r.u8() < 224 && g.Size[0] > 0 && g.Size[1] > 0 && g.Size[2] > 0 &&
		g.Size[0] <= 64 && g.Size[1] <= 64 && g.Size[2] <= 64 && count <= fuzzGridSamples {
		n = int(count)
	}
	kind := r.u8()
	if kind%4 == 0 || kind >= 250 {
		g.Uint8 = make([]uint8, n)
		for i := range g.Uint8 {
			g.Uint8[i] = r.u8()
		}
	}
	if kind%4 == 1 || kind >= 250 {
		g.Int16 = make([]int16, n)
		for i := range g.Int16 {
			g.Int16[i] = int16(uint16(r.u8())<<8 | uint16(r.u8()))
		}
	}
	if kind%4 == 2 {
		g.Uint16 = make([]uint16, n)
		for i := range g.Uint16 {
			g.Uint16[i] = uint16(r.u8())<<8 | uint16(r.u8())
		}
	}
	if kind%4 == 3 && kind < 250 {
		g.Float32 = make([]float32, n)
		for i := range g.Float32 {
			g.Float32[i] = r.f32() // Sometimes not a number, which is refused.
		}
	}
	if r.bit() {
		g.Spacing = r.vec()
	}
	if r.bit() {
		g.Origin = r.vec()
	}
	switch r.u8() % 4 {
	case 1:
		g.Axes = [3]nt3dmath.Vec3{{Y: 1}, {X: -1}, {Z: 1}}
	case 2:
		g.Axes = [3]nt3dmath.Vec3{{X: 1}, {Y: 1}, {Y: .6, Z: -.8}}
	case 3:
		g.Axes = [3]nt3dmath.Vec3{r.vec(), r.vec(), r.vec()}
	}
	return g
}

// volumeStyle is any style at all.
func (r *fuzzStream) volumeStyle() VolumeStyle {
	s := VolumeStyle{Mode: VolumeMode(r.u8() % 3), Step: r.f32(), OpacityLength: r.f32()}
	if r.bit() {
		s.Range = [2]float32{r.f32(), r.f32()}
	}
	for range r.u8() % 5 {
		s.Transfer = append(s.Transfer, VolumeStop{Value: float32(r.u8()) / 200, Color: r.rgba()})
	}
	for range r.u8() % 4 {
		s.Clip = append(s.Clip, VolumeClip{Normal: r.vec(), Offset: r.f32(), Facing: r.bit()})
	}
	for range r.u8() % 6 {
		s.Sections = append(s.Sections, VolumeSection{
			Plane: VolumeClip{Normal: r.vec(), Offset: r.f32(), Facing: r.bit()}, Opacity: float32(r.u8()) / 200, Color: r.rgba(),
			Transfer: r.bit(), Range: [2]float32{r.f32(), r.f32()}, Thickness: r.f32(), Slab: VolumeSlab(r.u8() % 4),
			Outline: VolumeOutline{Color: r.rgba(), Width: float32(r.u8()) / 8, Through: r.bit()}, Hollow: r.bit(),
		})
	}
	if r.bit() {
		s.Box = VolumeOutline{Color: r.rgba(), Width: float32(r.u8() % 40)}
		s.SectionOpacity = float32(r.u8()) / 200
	}
	if r.bit() {
		s.Lighting = VolumeLighting{Ambient: float32(r.u8()) / 100, Diffuse: float32(r.u8()) / 100, Specular: float32(r.u8()) / 100,
			Shininess: float32(r.u8()), Direction: r.vec(), Edge: r.f32(), GradientOpacity: float32(r.u8()) / 200}
		for range r.u8() % 4 {
			s.Opacity = append(s.Opacity, VolumeOpacityStop{Value: float32(r.u8()) / 200, Opacity: float32(r.u8()) / 200})
			s.SectionTransfer = append(s.SectionTransfer, VolumeStop{Value: float32(r.u8()) / 200, Color: r.rgba()})
		}
	}
	if r.bit() {
		s.Scattering = VolumeScattering{Direction: r.vec(), Color: r.rgba(), Intensity: float32(r.u8()) / 20, Sky: r.rgba(), SkyIntensity: float32(r.u8()) / 100,
			Ground: r.rgba(), GroundIntensity: float32(r.u8()) / 100, Forward: float32(r.u8()) / 200}
	}
	return s
}

// fuzzSource is a source that fills what it is asked for from the fuzzer's
// bytes, or fails, or leaves it as it was.
type fuzzSource struct {
	data []byte
	mode uint8
}

func (s fuzzSource) ReadVolume(ctx context.Context, start, size [3]int, dst VolumeSamples) error {
	if s.mode%5 == 4 {
		return errors.New("fuzz: no samples")
	}
	at := func(i int) byte {
		if len(s.data) == 0 {
			return 0
		}
		return s.data[(i+start[0]+7*start[1]+31*start[2])%len(s.data)]
	}
	for i := range dst.Uint8 {
		dst.Uint8[i] = at(i)
	}
	for i := range dst.Int16 {
		dst.Int16[i] = int16(uint16(at(i))<<8 | uint16(at(i+1)))
	}
	for i := range dst.Uint16 {
		dst.Uint16[i] = uint16(at(i))<<8 | uint16(at(i+1))
	}
	for i := range dst.Float32 {
		// Sometimes not a number, which the volume refuses.
		dst.Float32[i] = math.Float32frombits(uint32(at(i))<<24 | uint32(at(i+1))<<16 | uint32(at(i+2))<<8)
	}
	return nil
}

// A volume with a source, of any size a grid may claim, is checked, read
// and drawn without panicking and without holding more than its cache
// allows, whatever the source fills its bricks with or fails to; the
// samples it reads are the source's.
func FuzzVolumeSource(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{40, 33, 70, 1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add([]byte{200, 2, 2, 3, 4, 250, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 255, 128})
	renderer := NewSoftwareRenderer()
	f.Cleanup(func() { renderer.Close() })
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}
		size := func() int {
			n := int(r.u8())
			switch {
			case n >= 250:
				return fuzzSizes[n%len(fuzzSizes)]
			case n >= 240:
				return MaxVolumeSourceDimension - 250 + n
			}
			return n % 100
		}
		g := VolumeGrid{Size: [3]int{size(), size(), size()}, Format: VolumeFormat(r.u8() % 5), CacheBytes: int64(r.u8()) * 20000}
		src := fuzzSource{mode: r.u8()}
		g.Source = src
		g.Range = [2]float32{r.f32(), r.f32()}
		if r.bit() {
			g.Range = [2]float32{0, 255}
		}
		if r.bit() {
			g.Spacing = r.vec()
		}
		style := r.volumeStyle()
		src.data = r.data
		g.Source = src
		v, err := NewVolume(g)
		if err != nil {
			if !errors.Is(err, ErrVolume) {
				t.Fatalf("NewVolume: %v, not ErrVolume", err)
			}
			return
		}
		last := v.Size()
		if value, ok := v.At(last[0]-1, last[1]-1, last[2]-1); ok && v.Format() == VolumeUint8 && (value < 0 || value > 255) {
			t.Fatalf("a byte sample reads as %v", value)
		}
		v.Sample(nt3dmath.Vec3{X: r.f32(), Y: r.f32(), Z: r.f32()})
		s := NewScene()
		if _, err := s.SetGeometry("v", Geometry{Volume: v, VolumeStyle: style}); err != nil {
			if !errors.Is(err, ErrVolume) {
				t.Fatalf("SetGeometry: %v, not ErrVolume", err)
			}
			return
		}
		camera := DefaultCamera().Fit(v.Bounds(), 1)
		if r.bit() {
			camera.Projection = Perspective
		}
		frame, err := s.StillFrame(camera, 12, 12)
		if err != nil {
			return
		}
		_, _ = renderer.Render(frame) // A failing source is an error, not a panic.
		if c := v.cache; c.bytes > max(c.budget, int64(v.brickBytes())) {
			t.Fatalf("the cache holds %d bytes, over its budget of %d", c.bytes, c.budget)
		}
	})
}

// NewVolume checks any grid without panicking or allocating for sizes it
// was not given samples for, whatever the sizes multiply to; and a volume it
// makes can be read anywhere, in or out of its field.
func FuzzNewVolume(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{2, 2, 2, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Add([]byte{10, 10, 10, 0, 255, 1})                                            // 2048³ of int16: past MaxVolumeBytes.
	f.Add([]byte{14, 14, 14, 3, 255, 2})                                            // MaxInt cubed.
	f.Add([]byte{3, 4, 5, 0, 0, 1, 9, 9, 9, 9, 1, 3, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}) // Spacing and axes.
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1024 {
			return
		}
		r := &fuzzStream{data}
		g := r.grid()
		v, err := NewVolume(g)
		if err != nil {
			if !errors.Is(err, ErrVolume) {
				t.Fatalf("NewVolume: %v is not ErrVolume", err)
			}
			return
		}
		size := v.Size()
		if n := len(g.Uint8) + len(g.Int16) + len(g.Uint16) + len(g.Float32); size != g.Size || size[0]*size[1]*size[2] != n || v.Bytes() != n*v.Format().Bytes() {
			t.Fatalf("a volume of %v over %d samples", size, n)
		}
		b := v.Bounds()
		if !b.IsValid() || !finiteVec(b.Min) || !finiteVec(b.Max) {
			t.Fatalf("bounds %v..%v", b.Min, b.Max)
		}
		lo, hi := v.Range()
		for range 8 {
			p := r.vec()
			if s, ok := v.Sample(p); ok && !(s >= lo && s <= hi) {
				t.Fatalf("Sample(%v) = %v, outside the samples' range %v..%v", p, s, lo, hi)
			}
			if s, ok := v.Sample(v.LocalToGrid().Point(p)); ok && !(s >= lo && s <= hi) {
				t.Fatalf("Sample through LocalToGrid(%v) = %v, outside %v..%v", p, s, lo, hi)
			}
			v.At(int(r.u8())-4, int(r.u8())-4, int(r.u8())-4)
		}
		if err := (Geometry{Volume: v}).Validate(); err != nil {
			t.Fatalf("a geometry of a valid volume: %v", err)
		}
	})
}

// A scene takes a volume with any style, transform and camera, or refuses
// them with an error; what it takes, the software renderer and the
// wireframe draw without panicking, in bounded work, and a frame built by
// hand around the same volume is drawn or refused the same way.
func FuzzVolumeFrame(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{2, 2, 2, 0, 0, 0, 10, 20, 30, 40, 50, 60, 70, 80, 0, 0, 0, 0, 1, 0, 0, 0})
	f.Add([]byte{3, 3, 3, 0, 0, 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3, 0, 0, 0, 0, 1, 5, 5, 1, 2, 3, 2, 100, 9, 9, 9, 255, 1, 3, 3, 3, 5})
	renderer := NewSoftwareRenderer()
	f.Cleanup(func() { renderer.Close() })
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		r := &fuzzStream{data}
		v, err := NewVolume(r.grid())
		if err != nil {
			return
		}
		g := Geometry{Volume: v, VolumeStyle: r.volumeStyle()}
		if blend := r.u8(); blend > 0 {
			// Toward another, which may not suit it.
			g.VolumeStyle.Blend = float32(blend) / 250
			if next, err := NewVolume(r.grid()); err == nil && blend%4 > 0 {
				g.VolumeNext = next
			} else {
				g.VolumeNext = v
			}
		}
		s := NewScene()
		id, err := s.SetGeometry("volume", g)
		if err != nil {
			if !errors.Is(err, ErrVolume) {
				t.Fatalf("SetGeometry: %v is not ErrVolume", err)
			}
			return
		}
		if r.bit() {
			var m nt3dmath.Mat4
			for i := range m {
				m[i] = r.f32()
			}
			if s.SetTransform(id, m) != nil {
				_ = s.SetTransform(id, nt3dmath.Scaling(nt3dmath.Vec3{X: .5, Y: 2, Z: 1}))
			}
		}
		if r.bit() {
			// Something opaque for the rays to stop at.
			if box, err := s.SetGeometry("box", Geometry{Boxes: []Box{{Min: r.vec(), Size: nt3dmath.Vec3{X: 1, Y: 1, Z: 1}}}}); err == nil {
				_ = box
			}
		}
		camera := Camera{
			Projection: Projection(r.u8() % 2), Elevation: r.f64(), Azimuth: r.f64(), Distance: r.f64(),
			Target: r.vec(), Near: r.f64(), Far: r.f64(), FOV: r.f64(), Xmag: r.f64(), Ymag: r.f64(),
		}
		if r.bit() {
			camera = DefaultCamera().Fit(s.Bounds(), 1)
			camera.Projection = Projection(r.u8() % 2)
		}
		w, h := 1+int(r.u8()%12), 1+int(r.u8()%12)
		frame, err := s.StillFrame(camera, w, h)
		if err == nil {
			if _, err := renderer.Render(frame); err != nil {
				t.Fatalf("a scene's frame was refused: %v", err)
			}
			if _, err := RenderWireframe(frame, 8, 4); err != nil {
				t.Fatalf("wireframe: %v", err)
			}
			frame.Stats()
			_, _ = s.TryPick(camera, frame, float32(w)/2, float32(h)/2, 1)
		}
		// By hand: any matrix, and no word from a scene about the geometry.
		manual := Frame{Width: w, Height: h, Perspective: r.bit(), Eye: r.vec(), Forward: r.vec(), Linear: r.bit(), Draws: []Draw{{Geometry: g}}}
		for i := range manual.Matrix {
			manual.Matrix[i] = r.f32()
		}
		if r.bit() {
			manual.Draws[0].Geometry.VolumeStyle = r.volumeStyle()
		}
		_, _ = renderer.Render(manual)
		_, _ = RenderWireframe(manual, 8, 4)
	})
}

// A plane cuts any triangles at all, with any indices, without panicking:
// the contour's vertices come in pairs, and the cap, when there is one, is
// valid geometry on the plane.
func FuzzSection(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{4, 6, 0, 1, 2, 0, 2, 3, 10, 20, 30, 200, 20, 30, 200, 220, 30, 10, 220, 30, 1, 0, 0, 128})
	f.Add([]byte{8, 36, 0, 1, 2, 1, 3, 2, 4, 6, 5, 5, 6, 7, 0, 4, 1, 1, 4, 5, 2, 3, 6, 3, 7, 6, 0, 2, 4, 2, 6, 4, 1, 5, 3, 3, 5, 7,
		0, 0, 0, 255, 0, 0, 0, 255, 0, 255, 255, 0, 0, 0, 255, 255, 0, 255, 0, 255, 255, 255, 255, 255, 3, 1, 2, 90})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1024 {
			return
		}
		r := &fuzzStream{data}
		var g Geometry
		vertices, indices := int(r.u8())%64, int(r.u8())%192
		for range indices {
			g.Indices = append(g.Indices, uint32(r.u8())%uint32(vertices+2))
		}
		for range vertices {
			g.Vertices = append(g.Vertices, Vertex{Position: nt3dmath.Vec3{X: float32(r.u8()) / 16, Y: float32(r.u8()) / 16, Z: float32(r.u8()) / 16}})
		}
		plane := ClipPlane{Normal: nt3dmath.Vec3{X: float32(int8(r.u8())), Y: float32(int8(r.u8())), Z: float32(int8(r.u8()))}, Offset: float32(r.u8()) / 8, Facing: r.u8() > 250}
		if r.u8() > 250 {
			plane.Normal = r.vec()
		}
		if lines := SectionContour(g, plane, r.rgba()); len(lines)%2 != 0 {
			t.Fatalf("%d contour vertices", len(lines))
		}
		top, err := SectionCap(g, plane, r.rgba())
		if err != nil {
			if !errors.Is(err, ErrClip) {
				t.Fatalf("SectionCap: %v, not ErrClip", err)
			}
			return
		}
		if len(top.Indices) > 0 {
			if err := top.Validate(); err != nil {
				t.Fatalf("a cap that is not valid geometry: %v", err)
			}
		}
	})
}
