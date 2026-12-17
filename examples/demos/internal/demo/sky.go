// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync/atomic"
	"time"

	"nimbleterminal.dev/ntalmanac/astro"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// SkyMain shows a cumulus lit by the sun of a place and a time: a Volume
// that scatters light, under a sky worked out from where the sun is.
func SkyMain() { mainDemo(false, sceneSky) }

// skyPlace is somewhere to look up from. Its clock keeps standard time all
// year.
type skyPlace struct {
	name     string
	lat, lon float64
	zone     *time.Location
}

var skyPlaces = []skyPlace{
	{"Miami", 25.76, -80.19, time.FixedZone("EST", -5*3600)},
	{"Reykjavík", 64.15, -21.94, time.FixedZone("GMT", 0)},
	{"Quito", -.18, -78.47, time.FixedZone("ECT", -5*3600)},
	{"Sydney", -33.87, 151.21, time.FixedZone("AEST", 10*3600)},
	{"McMurdo", -77.85, 166.67, time.FixedZone("NZST", 12*3600)},
}

// skyDays are the solstices and equinoxes of 2026, as the year goes.
var skyDays = [4][2]int{{6, 21}, {9, 23}, {12, 21}, {3, 20}}

// skyPace is how many seconds of the day pass in one of the demo's.
const skyPace = 360

// skyDusk is how high the sun is, in degrees, when the demo has seen enough of
// an evening, its glow down to a band, and skyDawn when it takes up the next
// morning. By 10 degrees down the picture is black.
const skyDusk, skyDawn = -7., -6.

// cloudGap is how many seconds the demo's moments of the cloud are apart. The
// nearer they are the truer the cloud between two of them; the farther, the
// less there is to work out, which a browser has one processor for.
var cloudGap = map[bool]float64{true: 2, false: 4}[runtime.GOMAXPROCS(0) > 1]

// moment is the cloud at a time of its life, as it comes from a goroutine.
type moment struct {
	cloud *nt3d.Volume
	err   error
}

type skyScene struct {
	node nt3d.NodeID
	form *cumulus
	// cloud is the cloud at began, in seconds of its life, and next cloudGap
	// later, when there is one yet; age is between them. The moment after
	// next comes from growing.
	cloud, next *nt3d.Volume
	began, age  float64
	growing     chan moment
	still       bool // The cloud is kept as it is.
	scatter     nt3d.VolumeScattering
	seed        uint64
	place       int
	day         int
	at          time.Time // By the place's clock.
	sun         astro.Position
	times       astro.SunTimes
	drawn       vec3d // Where the sun was when the sky was last made.
	lastTime    float64
	path        []astro.Position // The sun's, on the day and at the place of pathOf.
	pathOf      [2]int
	glow        color.RGBA
	noChart     bool
	// chart is the chart of the last frame taken, for the goroutine that
	// draws it.
	chart atomic.Pointer[sunChart]
}

func skyCamera(c *nt3d.Camera) {
	// Looking north of northwest and a little up, where a June evening's
	// sun comes from the left.
	c.Elevation, c.Azimuth, c.Distance, c.FOV, c.Projection = -7, -80, 4.9, 40, nt3d.Perspective
	c.Near, c.Far = .05, 100
}

// zoomRange is how near the wheel and the keys may bring the camera to the
// middle of the scene, and how far they may take it, or zeros for as near and
// far as they like. The cloud reaches 2.4 km from its middle: any nearer is
// inside it, and much farther it is lost in the sky.
func (d *demo) zoomRange() (nearest, farthest float64) {
	if d.sky == nil {
		return 0, 0
	}
	return 2.8, 14
}

// zoomStep is how much of its distance a notch of the wheel moves the camera,
// or 0 for the usual tenth.
func (d *demo) zoomStep() float64 {
	if d.sky == nil {
		return 0
	}
	return .06
}

func (d *demo) setupSky() (err error) {
	s := &skyScene{seed: 5}
	d.sky = s
	if s.node, err = d.scene.Add(d.group, "cumulus"); err != nil {
		return err
	}
	if err = s.newCloud(); err != nil {
		return err
	}
	if err = d.scene.SetTransform(s.node, cloudPlace()); err != nil {
		return err
	}
	s.setClock(18, 40)
	return d.showSky(true)
}

// setClock puts the demo at an hour of its day, by the place's clock.
func (s *skyScene) setClock(hour, minute int) {
	day := skyDays[s.day]
	s.at = time.Date(2026, time.Month(day[0]), day[1], hour, minute, 0, 0, skyPlaces[s.place].zone)
}

// sunDirection is toward a place in the sky: x east, y north and z up.
func sunDirection(p astro.Position) vec3d {
	az, el := p.Azimuth*math.Pi/180, p.Altitude*math.Pi/180
	return vec3d{math.Sin(az) * math.Cos(el), math.Cos(az) * math.Cos(el), math.Sin(el)}
}

// showSky looks up the sun and, if it has moved enough to see or always is
// set, makes its sky and lights the cloud by it.
func (d *demo) showSky(always bool) error {
	s := d.sky
	place := skyPlaces[s.place]
	s.sun = astro.Sun(s.at, place.lat, place.lon)
	s.times = astro.SunEvents(s.at, place.zone, place.lat, place.lon)
	if of := [2]int{s.place, s.at.YearDay()}; s.path == nil || s.pathOf != of {
		s.path, s.pathOf = sunPath(s.at, place.lat, place.lon), of
	}
	sun := sunDirection(s.sun)
	if !always && sun.dot(s.drawn) > math.Cos(.25*math.Pi/180) {
		return nil
	}
	s.drawn = sun
	light, err := buildSky(sun)
	if err != nil {
		return err
	}
	// An eye, or a camera, opens as the light goes, but only part of the
	// way: dusk is dim, and night dark.
	bright := .22*max(light.sun[0], light.sun[1]) + 1.3*light.sky[1]
	exposure := math.Log2(.62 / (bright + .004))
	if exposure > 0 {
		exposure *= .55
	}
	d.scene.SetLook(nt3d.Look{
		Environment: light.environment, EnvironmentBackgroundOnly: true,
		PostProcess: nt3d.PostProcess{ToneMap: nt3d.ACESToneMap, Exposure: float32(exposure), Bloom: nt3d.Bloom{Strength: .12, Threshold: 1, Radius: 1}},
	})
	opaque := func(l vec3d) (color.RGBA, float32) {
		c, strength := tint(l)
		return color.RGBA{c[0], c[1], c[2], 255}, float32(strength)
	}
	scatter := nt3d.VolumeScattering{Direction: nt3dmath.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])}, Forward: .75}
	scatter.Color, scatter.Intensity = opaque(light.sun)
	s.glow = scatter.Color
	scatter.Sky, scatter.SkyIntensity = opaque(light.sky)
	scatter.Ground, scatter.GroundIntensity = opaque(light.ground)
	// What the cloud's few orders of scattering leave out, by eye.
	scatter.Intensity, scatter.SkyIntensity, scatter.GroundIntensity = .5*scatter.Intensity, .8*scatter.SkyIntensity, .6*scatter.GroundIntensity
	s.scatter = scatter
	return d.showCloud()
}

// newCloud makes the cloud of the seed, at the beginning of its life.
func (s *skyScene) newCloud() (err error) {
	s.form = newCumulus(s.seed)
	s.cloud, err = s.form.at(0, false)
	// A moment of the last cloud still on its way is for nobody.
	s.next, s.growing, s.began, s.age = nil, nil, 0, 0
	return err
}

// cloudPlace is the cloud's node's: its middle at the center of the view.
func cloudPlace() nt3dmath.Mat4 { return nt3dmath.Translation(nt3dmath.Vec3{Z: -.8}) }

// grow begins working out the moment after the last there is, and its light,
// for growCloud to find when it is done.
func (s *skyScene) grow() {
	t := s.began + cloudGap
	if s.next != nil {
		t += cloudGap
	}
	done, form, style := make(chan moment, 1), s.form, s.cloudStyle()
	s.growing = done
	go func() {
		cloud, err := form.at(float32(t), true)
		if err == nil {
			cloud.PrepareLight(style, cloudPlace())
		}
		done <- moment{cloud, err}
	}()
}

// growCloud takes the cloud on by seconds of its life. Where the moment after
// the one it goes toward is not ready, it waits at the one it has come to.
func (s *skyScene) growCloud(seconds float64) error {
	if s.still {
		return nil
	}
	if s.growing == nil {
		s.grow()
	}
	if s.next != nil {
		s.age += seconds
		if s.age < s.began+cloudGap {
			return nil
		}
	}
	select {
	case m := <-s.growing:
		if m.err != nil {
			return m.err
		}
		if s.next != nil {
			s.cloud, s.began = s.next, s.began+cloudGap
		}
		s.next = m.cloud
		s.grow()
	default:
	}
	if s.next != nil {
		s.age = min(s.age, s.began+cloudGap)
	}
	return nil
}

// showCloud gives the scene the cloud as it is now, lit as it was last.
func (d *demo) showCloud() error {
	s := d.sky
	g := nt3d.Geometry{Volume: s.cloud, VolumeNext: s.next, VolumeStyle: s.cloudStyle()}
	if s.next != nil {
		g.VolumeStyle.Blend = float32((s.age - s.began) / cloudGap)
	}
	return d.scene.SetNodeGeometry(s.node, g)
}

// cloudStyle is how the cloud is drawn, as it is lit now.
func (s *skyScene) cloudStyle() nt3d.VolumeStyle {
	return nt3d.VolumeStyle{
		Mode: nt3d.VolumeComposite,
		// White water, of which 60 m of the thickest hides nine tenths.
		Transfer:      []nt3d.VolumeStop{{Value: 0, Color: color.RGBA{255, 255, 255, 255}}},
		Range:         [2]float32{0, 255},
		Opacity:       cumulusOpacity(),
		OpacityLength: .06,
		Scattering:    s.scatter,
	}
}

// chartSky makes the chart of the frame being taken, which looks where the
// camera does.
func (d *demo) chartSky(f *nt3d.Frame) {
	s := d.sky
	if s.noChart {
		s.chart.Store(nil)
		return
	}
	camera := d.view.Camera()
	half := math.Atan(math.Tan(camera.FOV*math.Pi/360) * float64(f.Width) / float64(max(f.Height, 1)))
	s.chart.Store(&sunChart{
		path: s.path, now: int(s.at.Sub(time.Date(s.at.Year(), s.at.Month(), s.at.Day(), 0, 0, 0, 0, s.at.Location())) / skyPathStep),
		sun: s.sun, glow: s.glow,
		heading: math.Atan2(float64(f.Forward.X), float64(f.Forward.Y)) * 180 / math.Pi, half: half * 180 / math.Pi,
	})
}

// imageFilter draws over a finished picture, on the goroutine that rendered
// it: nil for the demos that have nothing to add.
func (d *demo) imageFilter() func(*image.RGBA) {
	s := d.sky
	if s == nil {
		return nil
	}
	return func(img *image.RGBA) {
		if c := s.chart.Load(); c != nil {
			c.draw(img)
		}
	}
}

func (d *demo) stepSky() error {
	s := d.sky
	seconds := d.animationTime - s.lastTime
	s.pass(seconds)
	s.lastTime = d.animationTime
	if err := s.growCloud(seconds); err != nil {
		return err
	}
	if err := d.showSky(false); err != nil {
		return err
	}
	return d.showCloud()
}

// pass moves the clock on by seconds of the demo's, and, once it is all but
// dark, to the next dawn. A polar night, with none in the day
// ahead, is left to pass.
func (s *skyScene) pass(seconds float64) {
	s.at = s.at.Add(time.Duration(seconds * skyPace * float64(time.Second)))
	place := skyPlaces[s.place]
	height := func(t time.Time) float64 { return astro.Sun(t, place.lat, place.lon).Altitude }
	if height(s.at) >= skyDusk {
		return
	}
	for t := time.Minute; t <= 24*time.Hour; t += time.Minute {
		if dawn := s.at.Add(t); height(dawn) >= skyDawn {
			s.at = dawn
			return
		}
	}
}

// nextSunEvent is the first of the sun's events after a time: its rise, its
// height, its setting, and dusk.
func (s *skyScene) nextSunEvent() time.Time {
	place := skyPlaces[s.place]
	for ahead := range 3 {
		t := astro.SunEvents(s.at.AddDate(0, 0, ahead), place.zone, place.lat, place.lon)
		var events []time.Time
		if t.HasRise {
			events = append(events, t.Rise.Add(8*time.Minute))
		}
		events = append(events, t.Noon)
		if t.HasSet {
			// Just before it goes, and the afterglow.
			events = append(events, t.Set.Add(-12*time.Minute), t.Set.Add(12*time.Minute))
		}
		for _, e := range events {
			if !e.IsZero() && e.After(s.at.Add(time.Minute)) {
				return e.In(place.zone)
			}
		}
	}
	return s.at.Add(12 * time.Hour)
}

// skyKey answers the demo's own keys.
func (d *demo) skyKey(key string) (bool, error) {
	s := d.sky
	switch key {
	case "[", "]":
		step := 15 * time.Minute
		if key == "[" {
			step = -step
		}
		s.at = s.at.Add(step)
	case "s":
		s.at = s.nextSunEvent()
	case "f":
		s.place = (s.place + 1) % len(skyPlaces)
		s.setClock(s.at.Hour(), s.at.Minute())
	case "d":
		s.day = (s.day + 1) % len(skyDays)
		s.setClock(s.at.Hour(), s.at.Minute())
	case "v":
		s.noChart = !s.noChart
		return true, nil
	case "n":
		s.seed++
		if err := s.newCloud(); err != nil {
			return true, err
		}
	case "e":
		s.still = !s.still
		return true, nil
	default:
		return false, nil
	}
	return true, d.showSky(true)
}

var compass = [16]string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}

// report is where and when the demo is, and where the sun.
func (s *skyScene) report() string {
	place := skyPlaces[s.place]
	height := "up"
	if s.sun.Altitude < 0 {
		height = "down"
	}
	line := fmt.Sprintf("%s · %s · sun %.1f° %s, %s (%.0f°)", place.name, s.at.Format("2 Jan 15:04 MST"), math.Abs(s.sun.Altitude), height,
		compass[int(s.sun.Azimuth/22.5+.5)%16], s.sun.Azimuth)
	switch {
	case s.times.HasRise && s.times.HasSet:
		line += fmt.Sprintf(" · rises %s, sets %s", s.times.Rise.In(place.zone).Format("15:04"), s.times.Set.In(place.zone).Format("15:04"))
	case !s.times.HasRise && !s.times.HasSet && astro.Sun(s.times.Noon, place.lat, place.lon).Altitude > 0:
		line += " · midnight sun"
	case !s.times.HasRise && !s.times.HasSet:
		line += " · polar night"
	}
	return line
}

func (d *demo) skyView(content string) string {
	passing := "stopped"
	if d.animate {
		passing = fmt.Sprintf("%d minutes a second", skyPace/60)
	}
	cloud := fmt.Sprintf("cloud %d", d.sky.seed)
	if d.sky.still {
		cloud += " held still"
	}
	return fmt.Sprintf("nt3d sky · [ ] quarter hour · s next sun event · f place · d season · n cloud · e cloud changes · v sun chart · a time · c fit · 1/2/3 backend · q quit\n%s\n%s · %s · %s · %s · %s",
		content, d.rendering(), d.sky.report(), passing, cloud, d.status)
}
