// nt3d - Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"github.com/rivo/uniseg"
	"image"
	"image/color"
	"strings"

	"nimbleterminal.dev/nt3d/math"
	ntcanvasgrid "nimbleterminal.dev/ntcanvas/grid"
)

func wireRender(f Frame, cols, rows int) string {
	c := ntcanvasgrid.NewGraphemeGrid(cols, rows)
	styleFor := func(ink color.Color) ntcanvasgrid.CellStyle {
		if ink == nil {
			return ntcanvasgrid.CellStyle{}
		}
		rgb := color.RGBAModel.Convert(ink).(color.RGBA)
		return ntcanvasgrid.CellStyle{Foreground: ntcanvasgrid.RGBColor(rgb.R, rgb.G, rgb.B)}
	}
	// visible, when set, keeps the cells of a stroke that no surface hides.
	drawCells := func(x, y, xx, yy float32, ink color.Color, visible func(ntcanvasgrid.Point) bool) {
		style := styleFor(ink)
		ntcanvasgrid.RasterLine(c.Bounds(),
			ntcanvasgrid.Float64Point{X: float64(x), Y: float64(y)},
			ntcanvasgrid.Float64Point{X: float64(xx), Y: float64(yy)},
			func(p ntcanvasgrid.Point) {
				if visible == nil || visible(p) {
					c.SetGrapheme(p, "·", style)
				}
			},
		)
	}
	cellFrame := f
	cellFrame.Width, cellFrame.Height = cols, rows
	depth := newWireDepth(f, cols, rows)
	// Mesh edges are hidden behind nearer surfaces; decorations are not.
	drawLine := func(cells Frame, a, b nt3dmath.Vec3, ink color.Color, occluded bool) {
		s, ok := projectStroke(cells, a, b)
		if !ok {
			return
		}
		var visible func(ntcanvasgrid.Point) bool
		if occluded {
			dx, dy := s.b.x-s.a.x, s.b.y-s.a.y
			length := dx*dx + dy*dy
			visible = func(p ntcanvasgrid.Point) bool {
				t := float32(0)
				if length > 0 {
					t = min(1, max(0, ((float32(p.X)+.5-s.a.x)*dx+(float32(p.Y)+.5-s.a.y)*dy)/length))
				}
				// Depth as the buffer keeps it: perspective-correct view distance,
				// or the depth coordinate, which is affine without perspective.
				at := s.a.z*(1-t) + s.b.z*t
				if depth.projective {
					at = 1 / ((1-t)/s.a.w + t/s.b.w)
				}
				return !depth.hidden(p.X, p.Y, at)
			}
		}
		drawCells(s.a.x, s.a.y, s.b.x, s.b.y, ink, visible)
	}
	depth.features(func(x, y int) { c.SetGrapheme(ntcanvasgrid.Point{X: x, Y: y}, "·", ntcanvasgrid.CellStyle{}) })
	for i := 0; i+1 < len(f.DynamicLines); i += 2 {
		drawLine(cellFrame, f.DynamicLines[i].Position, f.DynamicLines[i+1].Position, f.DynamicLines[i].Color, false)
	}
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := f.Draws[gi].Geometry
		if !depth.drawn[gi] || edgeOn(g) || g.Billboard != nil && (g.Billboard.Text != "" || len(g.Vertices) > 0 && g.Vertices[0].Color.A == 0) {
			continue
		}
		inst := &f.Draws[gi]
		g.Vertices = displacedVertices(&g, inst.world())
		// Project local coordinates through the node's transform.
		local, cells := f, cellFrame
		local.Matrix = f.Matrix.Mul(inst.world())
		cells.Matrix = local.Matrix
		line := func(a, b nt3dmath.Vec3) { drawLine(cells, a, b, nil, true) }
		step := max(1, (len(g.Points)+1999)/2000)
		for i := 0; i < len(g.Points); i += step {
			p := g.Points[i]
			if g.PointStyle.Blend != OpaqueBlend && p.Color.A == 0 {
				continue
			}
			x, y, _, ok := local.Matrix.Project(p.Position, cols, rows)
			if ok {
				c.SetGrapheme(ntcanvasgrid.Point{X: int(x), Y: int(y)}, "•", ntcanvasgrid.CellStyle{})
			}
		}
		if g.WireGrid != ([2]int{}) {
			wireGrid(local, g, cols, rows, line)
		} else if !depth.dense(gi) {
			// Triangles large enough to read: their front faces' edges.
			// Dense meshes are drawn by their feature lines instead.
			for i := 0; i+2 < len(g.Indices); i += 3 {
				a, b, cc := g.Vertices[g.Indices[i]].Position, g.Vertices[g.Indices[i+1]].Position, g.Vertices[g.Indices[i+2]].Position
				if g.Material.doubleSided() || frontFacing(cells, a, b, cc) {
					line(a, b)
					line(b, cc)
					line(cc, a)
				}
			}
		}
		for _, b := range g.Boxes {
			lo, hi := b.Min, b.Min.Add(b.Size)
			corner := func(i int) nt3dmath.Vec3 {
				p := lo
				if i&1 != 0 {
					p.X = hi.X
				}
				if i&2 != 0 {
					p.Y = hi.Y
				}
				if i&4 != 0 {
					p.Z = hi.Z
				}
				return p
			}
			for i := range 8 {
				for _, bit := range []int{1, 2, 4} {
					if i&bit == 0 {
						line(corner(i), corner(i|bit))
					}
				}
			}
		}
		if v := g.Volume; v != nil && v.id != 0 {
			// A volume shows as the edges of its field's box, as it lies.
			for i := range 8 {
				for _, bit := range []int{1, 2, 4} {
					if i&bit == 0 {
						line(v.gridToLocal.Point(v.corner(i)), v.gridToLocal.Point(v.corner(i|bit)))
					}
				}
			}
		}
		for i := 0; i+1 < len(g.Lines); i += 2 {
			drawLine(cells, g.Lines[i].Position, g.Lines[i+1].Position, g.Lines[i].Color, false)
		}
		arrowStep := max(1, (len(g.Arrows)+1999)/2000)
		for i := 0; i < len(g.Arrows); i += arrowStep {
			a := g.Arrows[i]
			s, ok := projectStroke(local, a.Start, a.End)
			if !ok {
				continue
			}
			sx, sy := float32(cols)/float32(f.Width), float32(rows)/float32(f.Height)
			draw := func(x, y, xx, yy float32) { drawCells(x*sx, y*sy, xx*sx, yy*sy, a.Color, nil) }
			draw(s.a.x, s.a.y, s.b.x, s.b.y)
			hl, hw := s.head(a.HeadSize, lineWidth(a.Width))
			if hl > 0 {
				x, y := s.b.x-s.dx*hl, s.b.y-s.dy*hl
				draw(s.b.x, s.b.y, x-s.dy*hw, y+s.dx*hw)
				draw(s.b.x, s.b.y, x+s.dy*hw, y-s.dx*hw)
			}
		}
	}
	// Text uses terminal graphemes, depth-tested per occupied cell. Its own
	// textured quad is omitted from wire depth: transparent glyph gaps must
	// not become a solid rectangular occluder in this fallback.
	for pos := range f.Draws {
		gi := f.drawIndex(pos)
		g := f.Draws[gi].Geometry
		b := g.Billboard
		if b == nil || b.Text == "" || !depth.drawn[gi] || len(g.Vertices) == 0 || g.Vertices[0].Color.A == 0 {
			continue
		}
		m := f.Matrix.Mul(f.Draws[gi].world())
		local := f
		local.Matrix = m
		if len(g.Indices) >= 3 && !frontFacing(local, g.Vertices[g.Indices[0]].Position, g.Vertices[g.Indices[1]].Position, g.Vertices[g.Indices[2]].Position) {
			continue
		}
		x, y, z, w := m.Transform(nt3dmath.Vec3{})
		if w <= 0 || z < 0 || z > w {
			continue
		}
		cx, cy := int((x/w+1)*float32(cols)/2), int((1-y/w)*float32(rows)/2)
		at := z / w
		if depth.projective {
			at = w
		}
		lines := strings.Split(b.Text, "\n")
		for row, line := range lines {
			xx, yy := cx-uniseg.StringWidth(line)/2, cy-len(lines)/2+row
			clusters := uniseg.NewGraphemes(line)
			for clusters.Next() {
				width := clusters.Width()
				visible := yy >= 0 && yy < rows && xx >= 0 && xx+width <= cols
				for dx := 0; dx < width; dx++ {
					if depth.hidden(xx+dx, yy, at) {
						visible = false
					}
				}
				if visible {
					c.SetGrapheme(ntcanvasgrid.Point{X: xx, Y: yy}, clusters.Str(), styleFor(b.Color))
					for dx := 0; dx < width; dx++ {
						depth.far[yy*cols+xx+dx] = at
					}
				}
				xx += width
			}
		}
	}
	for _, label := range f.CellText {
		c.SetTextWithStyle(ntcanvasgrid.Point{X: label.X, Y: label.Y}, label.Text, styleFor(label.Color))
	}
	if f.Environment != nil {
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				p := ntcanvasgrid.Point{X: x, Y: y}
				cell := c.Cell(p)
				if cell.Continuation {
					continue
				}
				sky := f.skyPixel((2*x+1)*f.Width/(2*cols), (2*y+1)*f.Height/(2*rows))
				style := cell.Style
				if style.Background == 0 {
					style.Background = ntcanvasgrid.RGBColor(sky.R, sky.G, sky.B)
				}
				if style.Foreground == 0 {
					ink := uint8(235)
					if int(sky.R)+int(sky.G)+int(sky.B) > 384 {
						ink = 32
					}
					style.Foreground = ntcanvasgrid.RGBColor(ink, ink, ink)
				}
				c.SetStyleRect(image.Rect(x, y, x+max(1, cell.Width), y+1), style)
			}
		}
	}
	return c.Render(c.Bounds())
}

// Retain every vertex along each chosen row/column, preserving hills rather
// than connecting widely separated samples by flat chords. Always draw borders.
func wireGrid(f Frame, g Geometry, cols, rows int, draw func(nt3dmath.Vec3, nt3dmath.Vec3)) {
	nx, ny := g.WireGrid[0], g.WireGrid[1]
	f.Width, f.Height = cols, rows
	point := func(x, y int) nt3dmath.Vec3 { return g.Vertices[y*nx+x].Position }
	// Estimate each axis' on-screen extent using three cross-sections. Cell
	// spacing accounts for terminal cells being taller than they are wide.
	extent := func(a, b nt3dmath.Vec3) float32 {
		s, ok := projectStroke(f, a, b)
		if !ok {
			return 0
		}
		return max(min(abs(s.b.x-s.a.x), float32(cols))/7, min(abs(s.b.y-s.a.y), float32(rows))/3.5)
	}
	var ex, ey float32
	for _, y := range []int{0, ny / 2, ny - 1} {
		ex = max(ex, extent(point(0, y), point(nx-1, y)))
	}
	for _, x := range []int{0, nx / 2, nx - 1} {
		ey = max(ey, extent(point(x, 0), point(x, ny-1)))
	}
	selectLines := func(n int, e float32, visit func(int)) {
		intervals := min(n-1, max(1, int(e)))
		for i := 0; i <= intervals; i++ {
			visit((i*(n-1) + intervals/2) / intervals)
		}
	}
	selectLines(ny, ey, func(y int) {
		for x := 0; x < nx-1; x++ {
			draw(point(x, y), point(x+1, y))
		}
	})
	selectLines(nx, ex, func(x int) {
		for y := 0; y < ny-1; y++ {
			draw(point(x, y), point(x, y+1))
		}
	})
}

// frontFacing reports whether a triangle faces the viewer, as culling decides.
// The determinant of homogeneous screen coordinates has the sign of the
// projected area for corners before the eye, and stays right when some lie
// behind it, where dividing by w would not.
func frontFacing(f Frame, a, b, c nt3dmath.Vec3) bool {
	x0, y0, _, w0 := f.Matrix.Transform(a)
	x1, y1, _, w1 := f.Matrix.Transform(b)
	x2, y2, _, w2 := f.Matrix.Transform(c)
	return x0*(y1*w2-w1*y2)-y0*(x1*w2-w1*x2)+w0*(x1*y2-y1*x2) > 0
}
