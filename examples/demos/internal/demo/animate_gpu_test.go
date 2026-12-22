// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package demo

import (
	"nimbleterminal.dev/nt3d"
	"testing"
)

func TestGPUAnimatedSamples(t *testing.T) {
	d := newAnimateDemo(t)
	renderer := nt3d.NewGPURenderer()
	defer renderer.Close()
	for i, sample := range animatedSamples {
		t.Run(sample.title, func(t *testing.T) {
			if err := d.loadAnimatedSample(i, 0); err != nil {
				t.Fatal(err)
			}
			d.frameAnimatedSample()
			for _, fraction := range []float64{0, .37, .75} {
				if err := d.animation.Sample(d.animation.Clip.Duration() * fraction); err != nil {
					t.Fatal(err)
				}
				f, err := d.scene.Frame(d.view.Camera(), 160, 120)
				if err != nil {
					t.Fatal(err)
				}
				img, err := renderer.Render(f)
				if err != nil {
					t.Fatal(err)
				}
				assertAnimatedSampleVisible(t, img, f.Background)
			}
		})
	}
}

func TestGPUGobkitCharacters(t *testing.T) {
	d := newCharactersDemo(t)
	renderer := nt3d.NewGPURenderer()
	defer renderer.Close()
	for i := range characterSamples {
		if err := d.loadAnimatedSample(i, 0); err != nil {
			t.Fatal(err)
		}
		for j := range d.animatedSamples.clips {
			if err := d.loadAnimatedSample(i, j); err != nil {
				t.Fatal(err)
			}
			d.frameAnimatedSample()
			for _, fraction := range []float64{0, .37, .75} {
				if err := d.animation.Sample(d.animation.Clip.Duration() * fraction); err != nil {
					t.Fatal(err)
				}
				f, err := d.scene.Frame(d.view.Camera(), 160, 120)
				if err != nil {
					t.Fatal(err)
				}
				img, err := renderer.Render(f)
				if err != nil {
					t.Fatal(err)
				}
				assertAnimatedSampleVisible(t, img, f.Background)
			}
		}
	}
}

func TestGPUAssemblyCameras(t *testing.T) {
	d := newAnimateDemo(t)
	renderer := nt3d.NewGPURenderer()
	defer renderer.Close()
	for i := 0; i < 3; i++ {
		f, err := d.scene.Frame(d.view.Camera(), 160, 120)
		if err != nil {
			t.Fatal(err)
		}
		img, err := renderer.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		assertAnimatedSampleVisible(t, img, f.Background)
		d.cycleSampleCamera()
	}
}

func TestGPUSpotlightStageShadows(t *testing.T) {
	d := newAnimateDemo(t)
	if err := d.loadAnimatedSample(1, 0); err != nil {
		t.Fatal(err)
	}
	d.frameAnimatedSample()
	renderer := nt3d.NewGPURenderer()
	defer renderer.Close()
	for _, ts := range []float64{0, 1.1, 2.3} {
		if err := d.animation.Sample(ts); err != nil {
			t.Fatal(err)
		}
		f, err := d.scene.Frame(d.view.Camera(), 160, 120)
		if err != nil {
			t.Fatal(err)
		}
		d.decorate(&f)
		img, err := renderer.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		assertAnimatedSampleVisible(t, img, f.Background)
	}
}
