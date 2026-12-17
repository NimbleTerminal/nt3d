// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"fmt"
	"math"
	"sync"

	"nimbleterminal.dev/nt3d"
)

// The sky of a sun's height: sunlight scattered once on its way through the
// air, which is what makes a day sky blue and a low sun red, by the molecules
// of it and by the haze near the ground. The same air dims and reddens the
// sunlight that gets through, which lights the cloud. Distances are in km.
const (
	earthRadius = 6371.
	airTop      = earthRadius + 80
	airHeight   = 8.0 // Over which the air thins by e, and the haze.
	hazeHeight  = 1.2
	// sunStrength is the sunlight above the air, of which a clear noon's
	// sky comes out at about a fifth.
	sunStrength = 20.
)

var (
	airScatter  = vec3d{5.8e-3, 13.5e-3, 33.1e-3} // To a km at sea level, in red, green and blue.
	hazeScatter = 4e-3
	// Ozone takes some green and red and scatters nothing: it keeps the
	// zenith blue when the sun is down.
	ozone = vec3d{.65e-3, 1.88e-3, .085e-3}
)

type vec3d [3]float64

func (a vec3d) dot(b vec3d) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec3d) along(d vec3d, t float64) vec3d {
	return vec3d{a[0] + d[0]*t, a[1] + d[1]*t, a[2] + d[2]*t}
}

// leaves is how far along d from p, inside a sphere about the Earth's
// center, the sphere's surface is; meets, how far the Earth's own is, or a
// negative number when d misses it.
func leaves(p, d vec3d, radius float64) float64 {
	b := p.dot(d)
	return -b + math.Sqrt(max(b*b-p.dot(p)+radius*radius, 0))
}

func meets(p, d vec3d) float64 {
	b := p.dot(d)
	q := b*b - p.dot(p) + earthRadius*earthRadius
	if q < 0 || b > 0 {
		return -1
	}
	return -b - math.Sqrt(q)
}

// airAt is how dense the air, the haze and the ozone are at a place.
func airAt(p vec3d) vec3d { return airAtHeight(max(math.Sqrt(p.dot(p))-earthRadius, 0)) }

func airAtHeight(h float64) vec3d {
	return vec3d{math.Exp(-h / airHeight), math.Exp(-h / hazeHeight), max(0, 1-math.Abs(h-25)/15)}
}

func airPasses(depth vec3d) (out vec3d) {
	for k := range out {
		out[k] = math.Exp(-airScatter[k]*depth[0] - hazeScatter*1.11*depth[1] - ozone[k]*depth[2])
	}
	return out
}

// sunThrough is how much of the sun's light, in each color, reaches a place:
// none where the Earth is in the way.
func sunThrough(p, sun vec3d) vec3d {
	if meets(p, sun) > 0 {
		return vec3d{}
	}
	const steps = 8
	var depth vec3d
	length := leaves(p, sun, airTop)
	for i := range steps {
		// Closer together at the near end, where the air is.
		a, b := float64(i)/steps, float64(i+1)/steps
		at, d := length*(a*a+b*b)/2, length*(b*b-a*a)
		for k, x := range airAt(p.along(sun, at)) {
			depth[k] += x * d
		}
	}
	return airPasses(depth)
}

// sunTable is sunThrough worked out beforehand, since it depends on nothing
// but a place's height and how high the sun stands there: heights closer
// together near the ground, and the sun's closer together near the horizon,
// where both matter most. A sky asks for it hundreds of thousands of times.
var sunTable = sync.OnceValue(func() *[sunHeights][sunAngles]vec3d {
	t := new([sunHeights][sunAngles]vec3d)
	rowsOf(sunHeights, false, func(i int) {
		r := earthRadius + tableHeight(float64(i)/(sunHeights-1))
		low := horizon(r)
		for j := range sunAngles {
			x := float64(j) / (sunAngles - 1)
			// A hair above the horizon, where the Earth is not yet in the way.
			cos := min(low+(1-low)*x*x+1e-9, 1)
			t[i][j] = sunThrough(vec3d{0, 0, r}, vec3d{math.Sqrt(1 - cos*cos), 0, cos})
		}
	})
	return t
})

const sunHeights, sunAngles = 64, 128

func tableHeight(x float64) float64 { return (airTop - earthRadius) * x * x }

// horizon is the cosine from straight up of the Earth's edge, seen from a
// distance from its center.
func horizon(r float64) float64 { return -math.Sqrt(max(1-earthRadius*earthRadius/(r*r), 0)) }

// sunAt is sunThrough for a place r from the Earth's center, where the cosine
// of the sun's angle from straight up is cos, mixed from the table.
func sunAt(t *[sunHeights][sunAngles]vec3d, r, cos float64) (out vec3d) {
	low := horizon(r)
	if cos <= low {
		return out
	}
	y := min(math.Sqrt(max(r-earthRadius, 0)/(airTop-earthRadius)), 1) * (sunHeights - 1)
	x := min(math.Sqrt((cos-low)/(1-low)), 1) * (sunAngles - 1)
	i, j := min(int(y), sunHeights-2), min(int(x), sunAngles-2)
	fy, fx := y-float64(i), x-float64(j)
	a, b, c, d := &t[i][j], &t[i][j+1], &t[i+1][j], &t[i+1][j+1]
	for k := range out {
		near, far := a[k]+(b[k]-a[k])*fx, c[k]+(d[k]-c[k])*fx
		out[k] = near + (far-near)*fy
	}
	return out
}

// skyToward is the light that comes from a direction of the sky, to an eye
// near the ground.
func skyToward(dir, sun vec3d) (out vec3d) {
	eye := vec3d{0, 0, earthRadius + .8}
	length := leaves(eye, dir, airTop)
	if t := meets(eye, dir); t > 0 {
		length = min(length, t)
	}
	const steps = 20
	cos := dir.dot(sun)
	const g = .78
	air := 3 / (16 * math.Pi) * (1 + cos*cos)
	haze := 3 / (8 * math.Pi) * (1 - g*g) * (1 + cos*cos) / ((2 + g*g) * math.Pow(1+g*g-2*g*cos, 1.5))
	table := sunTable()
	var depth vec3d
	for i := range steps {
		a, b := float64(i)/steps, float64(i+1)/steps
		at, d := length*(a*a+b*b)/2, length*(b*b-a*a)
		p := eye.along(dir, at)
		r := max(math.Sqrt(p.dot(p)), earthRadius)
		here := airAtHeight(r - earthRadius)
		for k := range depth {
			depth[k] += here[k] * d / 2
		}
		seen, lit := airPasses(depth), sunAt(table, r, p.dot(sun)/r)
		for k := range depth {
			depth[k] += here[k] * d / 2
			// Some of it has been scattered before and lost its color, and
			// comes from all around.
			mean := (lit[0] + lit[1] + lit[2]) / 3
			out[k] += sunStrength * seen[k] * (.7*lit[k] + .3*mean) * d * (airScatter[k]*here[0]*(air+.05) + hazeScatter*here[1]*(haze+.03))
		}
	}
	return out
}

// skyLight is a sky and what it sheds: its panorama, the sun's own light
// where the cloud is, and the light of the sky above and the ground below,
// each linear.
type skyLight struct {
	environment      *nt3d.Environment
	sun, sky, ground vec3d
}

const skyWidth, skyHeight = 192, 96

// skyBearings is how many bearings from the sun a sky is worked out for, and
// skyCrowding how they crowd toward it.
const skyBearings, skyCrowding = 41, 1.6

// skyPanorama is the upper half of a sky, in the top rows of a whole one.
func skyPanorama(sun vec3d) []vec3d {
	// The sky is alike to either side of the sun: it is worked out for
	// bearings from the sun's to the one opposite, closer together near it,
	// and every pixel mixed from the two its own lies between.
	var bearings [skyHeight / 2][skyBearings]vec3d
	flat := math.Sqrt(max(1-sun[2]*sun[2], 0))
	rowsOf(skyHeight/2, false, func(y int) {
		e := (.5 - (float64(y)+.5)/skyHeight) * math.Pi
		for i := range skyBearings {
			a := math.Pi * math.Pow(float64(i)/(skyBearings-1), skyCrowding)
			bearings[y][i] = skyToward(vec3d{math.Cos(a) * math.Cos(e), math.Sin(a) * math.Cos(e), math.Sin(e)}, vec3d{flat, 0, sun[2]})
		}
	})
	// The panorama's middle faces +X, and runs toward +Y.
	var between [skyWidth]struct {
		i int
		f float64
	}
	toSun := math.Atan2(sun[1], sun[0])
	for x := range between {
		a := math.Abs(math.Remainder(((float64(x)+.5)/skyWidth-.5)*2*math.Pi-toSun, 2*math.Pi))
		at := math.Pow(min(a/math.Pi, 1), 1/skyCrowding) * (skyBearings - 1)
		between[x].i = min(int(at), skyBearings-2)
		between[x].f = at - float64(between[x].i)
	}
	pixels := make([]vec3d, skyWidth*skyHeight)
	for y := range skyHeight / 2 {
		for x, b := range between {
			p, q := &bearings[y][b.i], &bearings[y][b.i+1]
			for k := range p {
				pixels[y*skyWidth+x][k] = p[k] + (q[k]-p[k])*b.f
			}
		}
	}
	return pixels
}

// buildSky is the sky for a direction to the sun: x east, y north and z up.
func buildSky(sun vec3d) (s skyLight, err error) {
	s.sun = sunThrough(vec3d{0, 0, earthRadius + 1.5}, sun)
	pixels := skyPanorama(sun)
	weight := 0.
	for y := range skyHeight / 2 {
		e := (.5 - (float64(y)+.5)/skyHeight) * math.Pi
		w := math.Sin(e) * math.Cos(e)
		for x := range skyWidth {
			for k := range s.sky {
				s.sky[k] += pixels[y*skyWidth+x][k] * w
			}
			weight += w
		}
	}
	overhead := max(sun[2], 0)
	for k := range s.sky {
		s.sky[k] /= weight
		s.sun[k] *= sunStrength / math.Pi
		// Farmland and woods, lit by both.
		s.ground[k] = [3]float64{.17, .19, .13}[k] * (s.sun[k]*overhead + s.sky[k])
	}
	// Below the horizon, its haze gives way to the ground's.
	for y := skyHeight / 2; y < skyHeight; y++ {
		down := ((float64(y)+.5)/skyHeight - .5) * 2
		mix := 1 - math.Exp(-down*22)
		for x := range skyWidth {
			horizon := pixels[(skyHeight/2-1)*skyWidth+x]
			for k := range horizon {
				pixels[y*skyWidth+x][k] = horizon[k]*(1-mix)*.92 + s.ground[k]*1.1*mix
			}
		}
	}
	s.environment, err = nt3d.NewHDREnvironment(radianceHDR(pixels, skyWidth, skyHeight))
	return s, err
}

// radianceHDR writes linear pixels as a Radiance picture.
func radianceHDR(pixels []vec3d, w, h int) []byte {
	out := fmt.Appendf(nil, "#?RADIANCE\nFORMAT=32-bit_rle_rgbe\n\n-Y %d +X %d\n", h, w)
	for _, p := range pixels {
		most := max(p[0], p[1], p[2])
		if most < 1e-32 {
			out = append(out, 0, 0, 0, 0)
			continue
		}
		f, e := math.Frexp(most)
		scale := f * 256 / most
		out = append(out, byte(p[0]*scale), byte(p[1]*scale), byte(p[2]*scale), byte(e+128))
	}
	return out
}

// tint splits a linear light into an encoded color, its largest part full,
// and how strong it is.
func tint(l vec3d) (rgb [3]uint8, strength float64) {
	strength = max(l[0], l[1], l[2])
	if !(strength > 0) {
		return rgb, 0
	}
	for k := range rgb {
		c := l[k] / strength
		if c <= .0031308 {
			c *= 12.92
		} else {
			c = 1.055*math.Pow(c, 1/2.4) - .055
		}
		rgb[k] = uint8(c*255 + .5)
	}
	return rgb, strength
}
