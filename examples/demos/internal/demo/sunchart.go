// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"time"

	"golang.org/x/image/vector"
	"nimbleterminal.dev/ntalmanac/astro"
)

// sunChart is a map of the whole sky for the corner of the picture, in the
// projection of ntalmanac's skydome example: the zenith in the middle and the
// horizon around it, north up. East is on the right, as on a map of the
// ground and not as on a star chart held overhead, so that what is to the
// left of the way the camera looks is to its left here too. It has the sun's path over the day, the sun, and the way the camera
// looks. One is made for each frame and never changed, since the picture is
// drawn on another goroutine.
type sunChart struct {
	path []astro.Position // Over the day, skyPathStep apart.
	now  int              // How many of them are past.
	sun  astro.Position
	glow color.RGBA // The color of its light.
	// heading is the bearing the camera looks on, and half what it sees to
	// either side, in degrees.
	heading, half float64
}

// skyPathStep is the time between the places the sun's path goes through.
const skyPathStep = 10 * time.Minute

// sunPath is where the sun goes on a day, from one midnight to the next.
func sunPath(at time.Time, lat, lon float64) []astro.Position {
	begins := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
	path := make([]astro.Position, 0, 24*time.Hour/skyPathStep+1)
	for t := time.Duration(0); t <= 24*time.Hour; t += skyPathStep {
		path = append(path, astro.Sun(begins.Add(t), lat, lon))
	}
	return path
}

// chartPlace is where a place in the sky is on the chart: stereographic, 0, 0
// the zenith and the horizon 1 from it.
func chartPlace(altitude, azimuth float64) (x, y float64) {
	alt, az := altitude*math.Pi/180, azimuth*math.Pi/180
	r := math.Cos(alt) / (1 + math.Sin(alt))
	return r * math.Sin(az), -r * math.Cos(az)
}

// leastChart is the shortest picture, in pixels, with room for a chart.
const leastChart = 200

// chartPen strokes and fills antialiased shapes on a picture, in pixels from
// a center, r to the unit.
type chartPen struct {
	img   *image.RGBA
	ras   vector.Rasterizer
	x, y  float64
	scale float64
}

// fill fills the shape inside its rings, touching no pixels but those of the
// box around it: most of a chart's shapes are a few pixels across.
func (p *chartPen) fill(c color.RGBA, rings ...[][2]float64) {
	loX, loY, hiX, hiY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, ring := range rings {
		for _, at := range ring {
			loX, hiX = min(loX, at[0]), max(hiX, at[0])
			loY, hiY = min(loY, at[1]), max(hiY, at[1])
		}
	}
	b := image.Rect(int(math.Floor(p.x+loX*p.scale)), int(math.Floor(p.y+loY*p.scale)), int(math.Ceil(p.x+hiX*p.scale))+1, int(math.Ceil(p.y+hiY*p.scale))+1).Intersect(p.img.Bounds())
	if b.Empty() {
		return
	}
	p.ras.Reset(b.Dx(), b.Dy())
	p.ras.DrawOp = draw.Over
	for _, ring := range rings {
		for i, at := range ring {
			x, y := float32(p.x+at[0]*p.scale)-float32(b.Min.X), float32(p.y+at[1]*p.scale)-float32(b.Min.Y)
			if i == 0 {
				p.ras.MoveTo(x, y)
			} else {
				p.ras.LineTo(x, y)
			}
		}
		p.ras.ClosePath()
	}
	p.ras.Draw(p.img, b, image.NewUniform(c), image.Point{})
}

// arc is points around a circle, from one angle to another.
func arc(x, y, r, from, to float64) [][2]float64 { return arcOf(72, x, y, r, from, to) }

func arcOf(n int, x, y, r, from, to float64) [][2]float64 {
	out := make([][2]float64, n+1)
	for i := range out {
		a := from + (to-from)*float64(i)/float64(n)
		out[i] = [2]float64{x + r*math.Cos(a), y + r*math.Sin(a)}
	}
	return out
}

func (p *chartPen) disc(x, y, r float64, c color.RGBA) { p.fill(c, arc(x, y, r, 0, 2*math.Pi)) }

func (p *chartPen) ring(x, y, r, width float64, c color.RGBA) {
	p.fill(c, arc(x, y, r+width/2, 0, 2*math.Pi), arc(x, y, r-width/2, 2*math.Pi, 0))
}

// line joins points by strokes with round ends.
func (p *chartPen) line(width float64, c color.RGBA, points ...[2]float64) {
	for i := 0; i+1 < len(points); i++ {
		a, b := points[i], points[i+1]
		turn := math.Atan2(b[1]-a[1], b[0]-a[0])
		p.fill(c, append(arcOf(6, b[0], b[1], width/2, turn-math.Pi/2, turn+math.Pi/2), arcOf(6, a[0], a[1], width/2, turn+math.Pi/2, turn+3*math.Pi/2)...))
	}
}

// chartLetters are the compass's, as strokes in a box one high.
var chartLetters = []struct {
	x, y    float64
	strokes [][2]float64
}{
	{0, -1, [][2]float64{{-.32, .5}, {-.32, -.5}, {.32, .5}, {.32, -.5}}},
	{0, 1, [][2]float64{{.3, -.36}, {.12, -.5}, {-.14, -.5}, {-.3, -.34}, {-.28, -.12}, {.26, .12}, {.3, .34}, {.14, .5}, {-.14, .5}, {-.32, .36}}},
	{1, 0, [][2]float64{{.28, -.5}, {-.28, -.5}, {-.28, 0}, {.18, 0}, {-.28, 0}, {-.28, .5}, {.28, .5}}},
	{-1, 0, [][2]float64{{-.45, -.5}, {-.22, .5}, {0, -.25}, {.22, .5}, {.45, -.5}}},
}

// draw lays the chart over the lower right corner of a picture, if it has
// room for one.
func (c *sunChart) draw(img *image.RGBA) {
	b := img.Bounds()
	if b.Dy() < leastChart || b.Dx() < leastChart {
		return
	}
	r := min(float64(min(b.Dx(), b.Dy()))*.12, 160)
	side := int(r * 2.75)
	layer := image.NewRGBA(image.Rect(0, 0, side, side))
	p := &chartPen{img: layer, x: float64(side) / 2, y: float64(side) / 2, scale: r}
	px := max(1/r, .011) // A line's width: a pixel, or more on a large picture.

	sky := color.RGBA{7, 11, 20, 255}
	switch h := c.sun.Altitude; {
	case h > 0:
		sky = color.RGBA{24, 44, 75, 255}
	case h > -6:
		sky = color.RGBA{19, 32, 59, 255}
	case h > -12:
		sky = color.RGBA{12, 21, 40, 255}
	}
	grid, rim, letters := color.RGBA{62, 84, 118, 255}, color.RGBA{150, 176, 210, 255}, color.RGBA{232, 240, 250, 255}
	p.disc(0, 0, 1, sky)
	// What the camera sees, as a wedge of the horizon.
	x, y := chartPlace(0, c.heading)
	ahead := math.Atan2(y, x)
	half := min(c.half, 89) * math.Pi / 180
	p.fill(color.RGBA{52, 58, 68, 70}, append(arc(0, 0, 1, ahead-half, ahead+half), [2]float64{}))
	for _, altitude := range []float64{30, 60} {
		_, y := chartPlace(altitude, 0)
		p.ring(0, 0, -y, px, grid)
	}
	p.line(px, grid, [2]float64{-1, 0}, [2]float64{1, 0})
	p.line(px, grid, [2]float64{0, -1}, [2]float64{0, 1})
	// The sun's path while it is up, brighter as far as it has come.
	past, coming := color.RGBA{255, 200, 92, 255}, color.RGBA{150, 122, 74, 255}
	for i := 0; i+1 < len(c.path); i++ {
		a, b := c.path[i], c.path[i+1]
		if a.Altitude < 0 || b.Altitude < 0 {
			continue
		}
		ink, width := coming, 2*px
		if i < c.now {
			ink, width = past, 2.6*px
		}
		ax, ay := chartPlace(a.Altitude, a.Azimuth)
		bx, by := chartPlace(b.Altitude, b.Azimuth)
		p.line(width, ink, [2]float64{ax, ay}, [2]float64{bx, by})
	}
	p.ring(0, 0, 1, 2*px, rim)
	if c.sun.Altitude > 0 {
		x, y := chartPlace(c.sun.Altitude, c.sun.Azimuth)
		p.disc(x, y, .15, color.RGBA{c.glow.R / 4, c.glow.G / 4, c.glow.B / 4, 64})
		p.disc(x, y, .085, c.glow)
		p.ring(x, y, .085, px, color.RGBA{255, 255, 255, 255})
	} else {
		// Below the horizon: hollow, at the rim over where it is.
		x, y := chartPlace(0, c.sun.Azimuth)
		p.disc(x, y, .075, sky)
		p.ring(x, y, .075, 2*px, past)
	}
	for _, l := range chartLetters {
		const size = .17
		points := make([][2]float64, len(l.strokes))
		for i, s := range l.strokes {
			points[i] = [2]float64{l.x*1.2 + s[0]*size, l.y*1.2 + s[1]*size}
		}
		p.line(max(1.4*px, .022), letters, points...)
	}
	gap := int(r * .02)
	corner := image.Pt(b.Max.X-side-gap, b.Max.Y-side-gap)
	draw.DrawMask(img, layer.Bounds().Add(corner), layer, image.Point{}, image.NewUniform(color.Alpha{226}), image.Point{}, draw.Over)
}
