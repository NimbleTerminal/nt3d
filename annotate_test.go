// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"errors"
	"image/color"
	"math"
	"testing"

	nt3dmath "nimbleterminal.dev/nt3d/math"
)

func segmentLength(v []Vertex, i int) float32 {
	d := v[2*i+1].Position.Sub(v[2*i].Position)
	return float32(math.Sqrt(float64(d.Dot(d))))
}

// The mark builders give line segments in the coordinates of their points:
// a crosshair's three axes, a polyline's joins, a box's twelve edges under
// any transform, a rectangle's four, a circle's ring, and a ruler with its
// length and a tick at each division.
func TestMarkLines(t *testing.T) {
	c := color.RGBA{255, 200, 0, 255}
	cross := CrosshairLines(nt3dmath.Vec3{X: 1, Y: 2, Z: 3}, 4, c)
	if len(cross) != 6 || cross[0].Position != (nt3dmath.Vec3{X: -3, Y: 2, Z: 3}) || cross[5].Position != (nt3dmath.Vec3{X: 1, Y: 2, Z: 7}) || cross[3].Color != c {
		t.Errorf("a crosshair is %v", cross)
	}
	points := []nt3dmath.Vec3{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}}
	if open, shut := PolylineLines(points, false, c), PolylineLines(points, true, c); len(open) != 6 || len(shut) != 8 || shut[7].Position != points[0] {
		t.Errorf("a polyline of four points has %d and, closed, %d vertices", len(open), len(shut))
	}
	if got := PolylineLines(points[:1], true, c); got != nil {
		t.Errorf("a polyline of one point is %v", got)
	}
	m := nt3dmath.Translation(nt3dmath.Vec3{X: 5}).Mul(nt3dmath.RotationZ(.5)).Mul(nt3dmath.Scaling(nt3dmath.Vec3{X: 2, Y: 1, Z: 1}))
	box := BoxLines(nt3dmath.Vec3{X: -1, Y: -2, Z: -3}, nt3dmath.Vec3{X: 1, Y: 2, Z: 3}, m, c)
	lengths := map[int]int{}
	for i := range len(box) / 2 {
		lengths[int(segmentLength(box, i)+.5)]++
	}
	if len(box) != 24 || lengths[4] != 8 || lengths[6] != 4 {
		t.Errorf("a box of 4 by 4 by 6, once stretched, has %d vertices and edges of %v", len(box), lengths)
	}
	rect := RectangleLines(nt3dmath.Vec3{Z: 2}, nt3dmath.Vec3{X: 3}, nt3dmath.Vec3{Y: 1}, c)
	if len(rect) != 8 || segmentLength(rect, 0) != 6 || segmentLength(rect, 1) != 2 || rect[0].Position.Z != 2 {
		t.Errorf("a rectangle is %v", rect)
	}
	circle := CircleLines(nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{X: 1, Y: 1, Z: 1}, 2, 0, c)
	if len(circle) != 96 {
		t.Fatalf("a circle has %d vertices; want 48 segments", len(circle))
	}
	for _, v := range circle {
		d := v.Position.Sub(nt3dmath.Vec3{X: 1})
		if !near32(d.Dot(d), 4, 1e-3) || !near32(d.Dot(nt3dmath.Vec3{X: 1, Y: 1, Z: 1}), 0, 1e-3) {
			t.Fatalf("a circle's vertex is %v from its center", d)
		}
	}
	ruler, length := RulerLines(nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{X: 1, Y: 10}, nt3dmath.Vec3{X: 1, Y: 5}, 2.5, .5, c)
	// The segment, and ticks at 0, 2.5, 5, 7.5 and 10: each across it, along x.
	if length != 10 || len(ruler) != 2+2*5 {
		t.Fatalf("a ruler of 10 with ticks every 2.5 is %v long with %d vertices", length, len(ruler))
	}
	for i := 1; i < 6; i++ {
		a, b := ruler[2*i].Position, ruler[2*i+1].Position
		if a.Y != b.Y || !near32(b.X-a.X, 1, 1e-5) || !near32(a.Y, float32(i-1)*2.5, 1e-4) {
			t.Errorf("tick %d runs from %v to %v", i, a, b)
		}
	}
	if _, length := RulerLines(nt3dmath.Vec3{}, nt3dmath.Vec3{}, nt3dmath.Vec3{X: 1}, 1, 1, c); length != 0 {
		t.Errorf("a ruler between one point and itself is %v long", length)
	}
	lines := VolumeLines(cross, 3, true)
	if len(lines) != 3 || lines[1].A != cross[2].Position || lines[1].B != cross[3].Position || lines[1].Width != 3 || !lines[1].Through || lines[1].Color != c {
		t.Errorf("a crosshair as a volume's lines is %+v", lines)
	}
}

// A volume's lines are drawn by its pass over the volume: a segment as a
// line of its width with a soft edge, one whose ends meet as a round dot,
// a polyline no denser at its joints, hidden by a nearer surface unless
// they show through, and not cut by the volume's clip planes.
func TestVolumeLinesAreDrawnOverTheVolume(t *testing.T) {
	white := color.RGBA{255, 255, 255, 255}
	// As rampOutlineFrame: 8 pixels to a unit, the box at pixels 16..48,
	// local x = 1.5 at column 32 and, the camera's right being -x, more to
	// the left.
	style := VolumeStyle{
		Clip: []VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 100}},
		Lines: append(VolumeLines(PolylineLines([]nt3dmath.Vec3{{X: 0, Y: 0, Z: 3}, {X: 3, Y: 0, Z: 3}, {X: 3, Y: 3, Z: 3}}, false, color.RGBA{255, 255, 255, 128}), 4, false),
			VolumeLine{A: nt3dmath.Vec3{X: 1.5, Y: 2, Z: 3}, B: nt3dmath.Vec3{X: 1.5, Y: 2, Z: 3}, Color: white, Width: 6}),
	}
	f := rampOutlineFrame(t, style)
	// The polyline's first segment is y = 0: row 44, from column 44 to 20.
	for _, c := range []struct {
		x, y, want float32
	}{
		{32, 44, 128. / 255}, {32, 45.5, 128. / 255}, {32, 46, 64. / 255}, {32, 48, 0},
		{20, 44, 128. / 255}, {20, 30, 128. / 255}, // The joint, and up the second segment.
		{32, 28, 1}, {34.5, 28, 1}, {35, 28, .5}, {32, 31, .5}, {36, 28, 0}, // The dot, 6 across, about (32, 28).
	} {
		if got := castAt(t, f, c.x, c.y)[3]; !near32(got, c.want, 2e-3) {
			t.Errorf("at (%v, %v) the lines cover %v; want %v", c.x, c.y, got, c.want)
		}
	}
	c, ok := newVolumeCaster(&f, &f.Draws[0], f.Width, f.Height)
	if !ok {
		t.Fatal("no caster")
	}
	if got := c.cast(32, 28, .1)[3]; got != 0 {
		t.Errorf("behind a surface, the dot still covers %v", got)
	}
	style.Lines[2].Through = true
	f = rampOutlineFrame(t, style)
	c, _ = newVolumeCaster(&f, &f.Draws[0], f.Width, f.Height)
	if got := c.cast(32, 28, .1)[3]; got != 1 {
		t.Errorf("a dot that shows through covers %v behind a surface", got)
	}
	if err := (&VolumeStyle{Lines: make([]VolumeLine, MaxVolumeLines+1)}).validate(); !errors.Is(err, ErrVolume) {
		t.Errorf("too many lines: %v", err)
	}
	if err := (&VolumeStyle{Lines: []VolumeLine{{A: nt3dmath.Vec3{X: float32(math.Inf(1))}}}}).validate(); !errors.Is(err, ErrVolume) {
		t.Errorf("a line with no end: %v", err)
	}
}

// Project puts a point of the frame's space, or of a node's local
// coordinates, on the screen where the picture has it: a pick's place
// projects back to the pixel picked, with the pick's depth, and a point
// behind the camera or beside the frame is not in view.
func TestFrameProjectsPointsToTheScreen(t *testing.T) {
	v := brightVoxel(t, VolumeGrid{Size: [3]int{9, 7, 5}, Spacing: nt3dmath.Vec3{X: 1, Y: 1.5, Z: 2}}, [3]int{6, 2, 3})
	s, id, _ := volumeFrame(t, v, VolumeStyle{}, DefaultCamera(), 96, 96)
	check(t, s.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: 1, Y: -2}).Mul(nt3dmath.RotationZ(.7))))
	camera := Camera{Projection: Perspective, Elevation: 25, Azimuth: 60}.Fit(s.Bounds(), 1)
	f, err := s.StillFrame(camera, 96, 96)
	check(t, err)
	hit, ok := f.PickVolume(40.5, 52.5, VolumePick{})
	if !ok {
		t.Fatal("no pick")
	}
	for name, at := range map[string]func() (float32, float32, float32, bool){
		"its position":    func() (float32, float32, float32, bool) { return f.Project(hit.Position) },
		"its local place": func() (float32, float32, float32, bool) { return f.ProjectLocal(id, hit.Local) },
	} {
		if x, y, depth, visible := at(); !visible || !near32(x, 40.5, .05) || !near32(y, 52.5, .05) || !near32(depth, hit.Depth, 1e-4) {
			t.Errorf("a pick at (40.5, 52.5) of depth %v projects by %s to (%v, %v) at %v, visible %v", hit.Depth, name, x, y, depth, visible)
		}
	}
	if _, _, _, visible := f.Project(f.Eye.Sub(f.Forward.Scale(5))); visible {
		t.Error("a point behind the camera is in view")
	}
	if x, _, _, visible := f.Project(hit.Position.Add(nt3dmath.Vec3{X: 500})); visible {
		t.Errorf("a point far to one side is in view at x = %v", x)
	}
	if _, _, _, visible := f.ProjectLocal(id+99, hit.Local); visible {
		t.Error("a point of a node the frame does not draw is in view")
	}
}

// A node on top has its lines, arrows and points drawn over whatever is in
// front of them, and picked before it; its triangles and boxes stay where
// they are; and a node that is not on top is hidden as ever.
func TestNodeOnTopDrawsLinesAndPointsOverEverything(t *testing.T) {
	s := NewScene()
	s.SetLook(Look{Lighting: even, Background: color.RGBA{A: 255}})
	// A blue wall at z = 1, between the camera and the marks at z = 0.
	_, err := s.SetGeometry("wall", quad(3, 1, color.RGBA{0, 0, 255, 255}, nil, false))
	check(t, err)
	white := color.RGBA{255, 255, 255, 255}
	marks := Geometry{
		LineWidth: 4,
		Lines:     []Vertex{{Position: nt3dmath.Vec3{X: -2, Y: 2}, Color: white}, {Position: nt3dmath.Vec3{X: 2, Y: 2}, Color: white}},
		Arrows:    []Arrow{{Start: nt3dmath.Vec3{X: -2}, End: nt3dmath.Vec3{X: 2}, Width: 4, HeadSize: 8, Color: white}},
		Boxes:     []Box{{Min: nt3dmath.Vec3{X: -2, Y: -3, Z: -.2}, Size: nt3dmath.Vec3{X: 4, Y: .6, Z: .2}, Color: white}},
	}
	id, err := s.SetGeometry("marks", marks)
	check(t, err)
	dots, err := s.SetGeometry("dots", Geometry{PointStyle: PointStyle{Units: PixelUnits}, Points: []Point{{Position: nt3dmath.Vec3{Y: -1.5}, Radius: 5, Color: white}}})
	check(t, err)
	camera := lookAlong(nt3dmath.Vec3{Z: 20}, nt3dmath.Vec3{Z: -1}, nt3dmath.Vec3{Y: 1}, 4, 100)
	// 16 pixels to a unit: the line at row 32, the arrow at 64, the point at
	// 88, the box at about 108.
	rows := map[string]int{"line": 32, "arrow": 64, "point": 88, "box": 108}
	see := func() map[string]bool {
		img := clipPicture(t, s, camera)
		out := map[string]bool{}
		for name, y := range rows {
			out[name] = at(img, 64, y).R > 200
		}
		return out
	}
	if got := see(); got["line"] || got["arrow"] || got["point"] || got["box"] {
		t.Fatalf("behind the wall, the marks show: %v", got)
	}
	check(t, s.SetNodeOnTop(id, true))
	check(t, s.SetNodeOnTop(dots, true))
	if got := see(); !got["line"] || !got["arrow"] || !got["point"] || got["box"] {
		t.Errorf("on top, the marks that show are %v; want the line, the arrow and the point, and not the box", got)
	}
	f, err := s.StillFrame(camera, 128, 128)
	check(t, err)
	for name, y := range rows {
		hit := s.Pick(camera, f, 64.5, float32(y)+.5, 1)
		want := map[string]string{"line": "marks", "arrow": "marks", "point": "dots", "box": "wall"}[name]
		if hit == nil || hit.Name != want {
			t.Errorf("a pick of the %s found %+v; want %s", name, hit, want)
		}
	}
	if on, err := s.NodeOnTop(id); err != nil || !on {
		t.Errorf("NodeOnTop = %v, %v", on, err)
	}
	check(t, s.SetNodeOnTop(id, false))
	if got := see(); got["line"] || got["arrow"] || !got["point"] {
		t.Errorf("with the marks' node no longer on top, what shows is %v", got)
	}
	if err := s.SetNodeOnTop(9999, true); err == nil {
		t.Error("a node there is none of was put on top")
	}
}
