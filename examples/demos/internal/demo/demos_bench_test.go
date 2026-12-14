// Copyright (c) 2026 Neomantra Corp.

package demo

import (
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
)

// benchDemoWidth and benchDemoHeight are the size each demo is drawn at:
// four times the reference pictures' pixels, so a frame's fixed costs do not
// hide the per-pixel ones.
const benchDemoWidth, benchDemoHeight = 480, 320

var benchDemoSink image.Image

// BenchmarkDemos draws each gallery demo's still picture with the software
// renderer, the scene built once outside the timer. An op is what the
// --snapshot picture costs: a still frame of the scene and its look, drawn
// with lighting, shadows, splats, fur, water and post-processing as the demo
// uses them. It runs wherever the demos build, so it compares compilers on
// the same scenes the reference pictures hold steady.
func BenchmarkDemos(b *testing.B) {
	for _, d := range referenceDemos {
		b.Run(d.name, func(b *testing.B) {
			benchDemo(b, d.procedural, d.kind, d.files)
		})
	}
}

func benchDemo(b *testing.B, procedural bool, kind sceneMode, files fs.FS) {
	args, commandLine, sample, size, hook := os.Args, pflag.CommandLine, SampleFiles, snapshotSize, snapshotHook
	stdout := os.Stdout
	defer func() {
		os.Args, pflag.CommandLine, SampleFiles, snapshotSize, snapshotHook, os.Stdout = args, commandLine, sample, size, hook, stdout
	}()
	os.Args = []string{"demo", "--render-mode", "software", "--snapshot", filepath.Join(b.TempDir(), "unused.png")}
	pflag.CommandLine = pflag.NewFlagSet("demo", pflag.ContinueOnError)
	SampleFiles, snapshotSize = files, [2]int{benchDemoWidth, benchDemoHeight}
	// What the demos print while setting up would land among the results.
	output, err := os.CreateTemp(b.TempDir(), "demo-output")
	if err != nil {
		b.Fatal(err)
	}
	defer output.Close()
	os.Stdout = output
	ran := false
	snapshotHook = func(d *demo, width, height int) error {
		ran = true
		b.ReportAllocs()
		var img image.Image
		for b.Loop() {
			var err error
			img, _, err = d.view.Snapshot(width, height)
			if err != nil {
				b.Fatal(err)
			}
		}
		benchDemoSink = img
		b.ReportMetric(float64(width*height), "pixels/op")
		return nil
	}
	if err := run(procedural, kind); err != nil {
		b.Fatal(err)
	}
	if !ran {
		b.Fatal("the demo took no snapshot")
	}
}
