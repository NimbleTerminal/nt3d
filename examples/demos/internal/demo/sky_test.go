// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"nimbleterminal.dev/ntalmanac/astro"

	"nimbleterminal.dev/nt3d"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
)

// The sky demo opens on an evening in Miami with the sun low in the west,
// and its keys move the clock, the day, the place and the cloud, each with
// the sun where it then is.
func TestSkyFollowsTheSun(t *testing.T) {
	r, err := NewRunner("sky", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	d := r.d
	s := d.sky
	if s.sun.Altitude < 3 || s.sun.Altitude > 12 || s.sun.Azimuth < 280 || s.sun.Azimuth > 305 {
		t.Errorf("a June evening's sun in Miami is at %+v", s.sun)
	}
	press := func(key string) {
		t.Helper()
		if handled, err := d.skyKey(key); !handled || err != nil {
			t.Fatalf("%s: handled %v, %v", key, handled, err)
		}
	}
	before := s.sun.Altitude
	press("]")
	if fell := before - s.sun.Altitude; fell < 2 || fell > 4.5 {
		t.Errorf("the sun fell %.1f° in a quarter of an hour", fell)
	}
	press("[")
	if math.Abs(s.sun.Altitude-before) > 1e-6 {
		t.Error("a quarter of an hour back is not where it was")
	}
	for i, up := range []bool{true, false, true} { // Before it sets, after, and its next rising.
		press("s")
		if (s.sun.Altitude > 0) != up {
			t.Errorf("event %d: the sun is at %+v", i, s.sun)
		}
	}
	cloud := s.cloud
	press("n")
	if s.cloud == cloud {
		t.Error("another cloud is the same one")
	}
	// Each place by its own clock, on a solstice.
	for _, c := range []struct {
		place    string
		noon     float64 // The sun's height at its highest on 21 June.
		midnight string  // What the report says of a day it does not rise or set on.
	}{{"Reykjavík", 49.3, ""}, {"Quito", 66.4, ""}, {"Sydney", 32.7, ""}, {"McMurdo", -11.3, "polar night"}} {
		press("f")
		if got := skyPlaces[s.place].name; got != c.place {
			t.Fatalf("at %s, want %s", got, c.place)
		}
		s.at = s.times.Noon.In(skyPlaces[s.place].zone)
		if err := d.showSky(true); err != nil {
			t.Fatal(err)
		}
		if math.Abs(s.sun.Altitude-c.noon) > .3 {
			t.Errorf("%s: the sun is %.1f° up at noon; want %.1f", c.place, s.sun.Altitude, c.noon)
		}
		if c.midnight != "" && !strings.Contains(s.report(), c.midnight) {
			t.Errorf("%s: %q does not say %s", c.place, s.report(), c.midnight)
		}
	}
	press("d")
	press("d")
	if !strings.Contains(s.report(), "midnight sun") || s.at.Month() != time.December {
		t.Errorf("McMurdo in December: %q", s.report())
	}
}

// The sky is bluer overhead than at the horizon, reddens as the sun goes
// down and goes dark after; and the sunlight that gets through reddens and
// fades with it.
func TestSkyOfTheSunsHeight(t *testing.T) {
	at := func(height float64) (skyLight, vec3d) {
		h := height * math.Pi / 180
		sun := vec3d{math.Cos(h), 0, math.Sin(h)}
		s, err := buildSky(sun)
		if err != nil {
			t.Fatal(err)
		}
		return s, sun
	}
	day, sun := at(60)
	over, low := skyToward(vec3d{0, 0, 1}, sun), skyToward(vec3d{0, math.Cos(.03), math.Sin(.03)}, sun)
	if over[2] < 2.5*over[0] || low[2]/low[0] > .75*over[2]/over[0] {
		t.Errorf("by day the zenith is %v and the horizon %v; want blue over pale", over, low)
	}
	evening, _ := at(3)
	if evening.sun[2]/evening.sun[0] > .5*day.sun[2]/day.sun[0] || evening.sun[0] > day.sun[0] {
		t.Errorf("sunlight is %v by day and %v at evening; want it redder and weaker", day.sun, evening.sun)
	}
	night, _ := at(-14)
	if night.sun != (vec3d{}) || night.sky[1] > day.sky[1]/500 {
		t.Errorf("at night the sun gives %v and the sky %v", night.sun, night.sky)
	}
}

// The table of sunlight agrees with working it out, at every height and with
// the sun anywhere in the sky, down to the horizon and behind the Earth.
func TestSunTableIsTheSunlightThroughTheAir(t *testing.T) {
	table := sunTable()
	for _, h := range []float64{.01, .03, .8, 1.5, 4, 11, 26, 47, 79} {
		r := earthRadius + h
		for degrees := -20.; degrees <= 90; degrees += .37 {
			cos := math.Sin(degrees * math.Pi / 180)
			want := sunThrough(vec3d{0, 0, r}, vec3d{math.Sqrt(1 - cos*cos), 0, cos})
			got := sunAt(table, r, cos)
			for k := range want {
				if math.Abs(got[k]-want[k]) > .02 {
					t.Errorf("%g km up, the sun at %.2f°: %.3f gets through; want %.3f", h, degrees, got, want)
					break
				}
			}
		}
	}
}

// The panorama, mixed from a few bearings about the sun, is the sky worked out
// for each of its pixels, near the sun's glow and away from it, with the sun
// anywhere.
func TestSkyPanoramaIsTheSky(t *testing.T) {
	for _, at := range [][2]float64{{250, 70}, {95, 25}, {301, 4}, {10, .5}, {180, -4}} {
		az, el := at[0]*math.Pi/180, at[1]*math.Pi/180
		sun := vec3d{math.Sin(az) * math.Cos(el), math.Cos(az) * math.Cos(el), math.Sin(el)}
		pixels := skyPanorama(sun)
		brightest := 0.
		for _, p := range pixels {
			brightest = max(brightest, p[0], p[1], p[2])
		}
		worst, sum, n := 0., 0., 0
		for y := 0; y < skyHeight/2; y += 3 {
			for x := 0; x < skyWidth; x += 5 {
				e, a := (.5-(float64(y)+.5)/skyHeight)*math.Pi, ((float64(x)+.5)/skyWidth-.5)*2*math.Pi
				want := skyToward(vec3d{math.Cos(a) * math.Cos(e), math.Sin(a) * math.Cos(e), math.Sin(e)}, sun)
				for k := range want {
					off := math.Abs(pixels[y*skyWidth+x][k]-want[k]) / brightest
					worst, sum, n = max(worst, off), sum+off, n+1
				}
			}
		}
		if worst > .03 || sum/float64(n) > .001 {
			t.Errorf("the sun at %v: off by %.4f of the brightest at worst and %.5f in the mean", at, worst, sum/float64(n))
		}
	}
}

// A cumulus has, all its life, a flat base and clear air all around it, and is neither empty nor full.
func TestCumulusStandsInClearAir(t *testing.T) {
	for seed := range uint64(12) {
		form := newCumulus(seed)
		for _, age := range [2]float32{[4]float32{0, 17, 33, 71}[seed%4], 4000 + float32(seed)} {
			v, err := form.at(age, false)
			if err != nil {
				t.Fatal(err)
			}
			size := v.Size()
			cloudy, base := 0, size[2]
			for k := range size[2] {
				for j := range size[1] {
					for i := range size[0] {
						s, _ := v.At(i, j, k)
						if s <= 127 {
							continue // Outside the surface.
						}
						cloudy++
						base = min(base, k)
						if i == 0 || j == 0 || k == 0 || i == size[0]-1 || j == size[1]-1 || k == size[2]-1 {
							t.Fatalf("seed %d, %v s old: the cloud is cut off at %d, %d, %d", seed, age, i, j, k)
						}
					}
				}
			}
			share := float64(cloudy) / float64(size[0]*size[1]*size[2])
			if share < .03 || share > .5 {
				t.Errorf("seed %d, %v s old: cloud fills %.0f%% of its grid", seed, age, share*100)
			}
			if z := float64(base)*cumulusVoxel - .2; z < -.2 || z > .12 {
				t.Errorf("seed %d, %v s old: the base is at %.2f km", seed, age, z)
			}
		}
	}
}

// A seed and a time are one cloud, worked out with rests or without.
func TestCumulusIsTheSameAgain(t *testing.T) {
	picture := func(rest bool) *image.RGBA {
		v, err := newCumulus(3).at(21, rest)
		if err != nil {
			t.Fatal(err)
		}
		size := v.Size()
		img := image.NewRGBA(image.Rect(0, 0, size[0], size[1]*size[2]))
		for k := range size[2] {
			for j := range size[1] {
				for i := range size[0] {
					s, _ := v.At(i, j, k)
					img.Pix[4*i+img.Stride*(j+size[1]*k)] = uint8(s)
				}
			}
		}
		return img
	}
	if !bytes.Equal(picture(false).Pix, picture(true).Pix) {
		t.Error("one seed and time made two clouds")
	}
}

// The cloud changes as time passes, without a jump: each step is a little of
// the way from one moment to the next, the moment come is the one it went
// toward, and one that is late is waited for. e holds the cloud as it is, and
// n starts another.
func TestSkyCloudChangesWithoutAJump(t *testing.T) {
	r, err := NewRunner("sky", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	d := r.d
	s := d.sky
	// shown is the two moments the scene has, and how far between.
	shown := func() (*nt3d.Volume, *nt3d.Volume, float32) {
		t.Helper()
		f, err := d.scene.Frame(d.view.Camera(), 8, 8)
		if err != nil {
			t.Fatal(err)
		}
		for i := range f.Draws {
			if g := &f.Draws[i].Geometry; g.Volume != nil {
				return g.Volume, g.VolumeNext, g.VolumeStyle.Blend
			}
		}
		t.Fatal("no cloud is drawn")
		return nil, nil, 0
	}
	step := func(seconds float64) {
		t.Helper()
		d.animationTime += seconds
		if err := d.stepSky(); err != nil {
			t.Fatal(err)
		}
	}
	// ready waits for the moment being worked out, and leaves it to be taken.
	ready := func() {
		m := <-s.growing
		s.growing <- m
	}
	born, next, blend := shown()
	if next != nil || blend != 0 {
		t.Fatal("the cloud goes somewhere before any time has passed")
	}
	step(.1)
	ready()
	step(.1)
	ready()
	var last float32
	was, toward, _ := shown()
	if was != born || toward == nil {
		t.Fatal("the cloud's next moment came and was not taken")
	}
	moments := 0
	for range 30 {
		step(.5)
		now, next, blend := shown()
		moved := blend - last
		if now != was {
			if now != toward {
				t.Fatal("the cloud became another than the one it went toward")
			}
			moments++
			moved++
			ready()
		}
		if next == nil || moved <= 0 || float64(moved) > .5/cloudGap+1e-4 {
			t.Fatalf("half a second took the cloud %v of the way to its next moment", moved)
		}
		was, toward, last = now, next, blend
	}
	if moments < int(15/cloudGap)-1 || moments > int(15/cloudGap)+1 {
		t.Errorf("%d moments came in 15 seconds, %v apart", moments, cloudGap)
	}
	// Held, through any time; and let go, on from where it was.
	if _, err := d.skyKey("e"); err != nil {
		t.Fatal(err)
	}
	step(20)
	if now, _, blend := shown(); now != was || blend != last {
		t.Error("the cloud changed while it was held")
	}
	if _, err := d.skyKey("e"); err != nil {
		t.Fatal(err)
	}
	// A moment that does not come is waited for at the one before it.
	<-s.growing
	step(cloudGap * 3)
	step(1)
	if now, next, blend := shown(); now != was || next != toward || blend != 1 {
		t.Errorf("with no moment to go on to, the cloud went %v of the way", blend)
	}
	if _, err := d.skyKey("n"); err != nil {
		t.Fatal(err)
	}
	if now, next, _ := shown(); now == was || now == toward || next != nil {
		t.Error("n left the last cloud's moments")
	}
}

// While time passes, it goes from the last of the dusk to the first of the
// next dawn, at every place and season with a dawn to go to; a polar night
// passes as any other time does, and a clock that is stopped stays where it
// is put, in the dark too.
func TestSkySkipsTheNight(t *testing.T) {
	r, err := NewRunner("sky", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	d := r.d
	s := d.sky
	for s.place = range skyPlaces {
		for s.day = range skyDays {
			s.setClock(12, 0)
			polar := astro.SunEvents(s.at, skyPlaces[s.place].zone, skyPlaces[s.place].lat, skyPlaces[s.place].lon)
			never := astro.Sun(polar.Noon, skyPlaces[s.place].lat, skyPlaces[s.place].lon).Altitude < skyDawn
			begun, darkest, skips := s.at, 90., 0
			for s.at.Sub(begun) < 48*time.Hour {
				before := s.at
				s.pass(.5) // Three minutes of the day.
				up := astro.Sun(s.at, skyPlaces[s.place].lat, skyPlaces[s.place].lon).Altitude
				darkest = min(darkest, up)
				if step := s.at.Sub(before); step > 10*time.Minute {
					skips++
					// Into a dawn, at its beginning, and rising.
					later := astro.Sun(s.at.Add(10*time.Minute), skyPlaces[s.place].lat, skyPlaces[s.place].lon).Altitude
					if math.Abs(up-skyDawn) > .5 || later <= up {
						t.Errorf("%s, season %d: skipped %v to %.1f°, and then %.1f°", skyPlaces[s.place].name, s.day, step, up, later)
					}
				} else if step <= 0 {
					t.Fatalf("time went from %v to %v", before, s.at)
				}
			}
			switch {
			case never && skips != 0:
				t.Errorf("%s, season %d: skipped %d times in a polar night", skyPlaces[s.place].name, s.day, skips)
			case !never && darkest < skyDusk-.01:
				t.Errorf("%s, season %d: the sun was shown %.1f° down", skyPlaces[s.place].name, s.day, -darkest)
			}
			if s.place == 0 && skips != 2 {
				t.Errorf("Miami, season %d: %d nights were skipped in two days", s.day, skips)
			}
		}
	}
	// The demo's own clock does so, and draws the dawn it comes to.
	s.place, s.day = 0, 0
	s.setClock(23, 0)
	d.animationTime += .1
	if err := d.stepSky(); err != nil || s.at.Day() != 22 || s.at.Hour() > 5 || math.Abs(s.sun.Altitude-skyDawn) > .5 {
		t.Errorf("from eleven at night the demo went to %v, the sun at %+v (%v)", s.at, s.sun, err)
	}
	s.setClock(23, 0)
	if _, err := d.skyKey("]"); err != nil || s.at.Hour() != 23 || s.at.Minute() != 15 {
		t.Errorf("a quarter past eleven at night, by hand, is %v (%v)", s.at, err)
	}
}

// The chart has the zenith in its middle, the horizon at its rim, north up
// and east on the right; and what is to the left of the way the camera looks
// is to the left of its wedge.
func TestSunChartIsLaidOutAsAMap(t *testing.T) {
	for _, c := range []struct{ altitude, azimuth, x, y float64 }{
		{90, 123, 0, 0}, {0, 0, 0, -1}, {0, 90, 1, 0}, {0, 180, 0, 1}, {0, 270, -1, 0}, {30, 90, .5774, 0},
	} {
		if x, y := chartPlace(c.altitude, c.azimuth); math.Hypot(x-c.x, y-c.y) > 1e-3 {
			t.Errorf("%v° up at %v° is at %.3f, %.3f; want %v, %v", c.altitude, c.azimuth, x, y, c.x, c.y)
		}
	}
	r, err := NewRunner("sky", nil, nil, nt3dmesh.ZUp, false)
	if err != nil {
		t.Fatal(err)
	}
	s := r.d.sky
	shot := func() *image.RGBA {
		t.Helper()
		img, _, err := r.d.view.Snapshot(300, 300)
		if err != nil {
			t.Fatal(err)
		}
		return img.(*image.RGBA)
	}
	with := shot()
	c := s.chart.Load()
	if c == nil {
		t.Fatal("no chart was made for the frame")
	}
	// The camera looks a little west of north and the evening sun is in the
	// west of northwest, to its left.
	if bearing := math.Mod(c.heading+360, 360); math.Abs(bearing-350) > .5 {
		t.Errorf("the camera looks on %.1f°; want 350", bearing)
	}
	sunX, sunY := chartPlace(0, c.sun.Azimuth)
	aheadX, aheadY := chartPlace(0, c.heading)
	if aheadX*sunY-aheadY*sunX >= 0 {
		t.Error("the sun is not to the left of the way the camera looks")
	}
	if c.now <= 0 || c.now >= len(c.path) || math.Abs(c.path[c.now].Altitude-c.sun.Altitude) > 2.5 {
		t.Errorf("%d of %d steps of the sun's path are past, at %+v with the sun at %+v", c.now, len(c.path), c.path[c.now], c.sun)
	}
	// It is drawn in its corner and nowhere else, and v puts it away.
	if _, err := r.d.skyKey("v"); err != nil {
		t.Fatal(err)
	}
	without := shot()
	var corner, elsewhere int
	for y := range 300 {
		for x := range 300 {
			if with.RGBAAt(x, y) != without.RGBAAt(x, y) {
				if x > 190 && y > 190 {
					corner++
				} else {
					elsewhere++
				}
			}
		}
	}
	if corner < 3000 || elsewhere > 0 {
		t.Errorf("the chart changed %d pixels of its corner and %d elsewhere", corner, elsewhere)
	}
	// A picture too small for it, and the sun below the horizon, all year
	// round and everywhere.
	for _, size := range []int{1, 60, 199, 200, 900} {
		(&sunChart{sun: astro.Position{Altitude: -20, Azimuth: 300}}).draw(image.NewRGBA(image.Rect(0, 0, size, size)))
	}
}
