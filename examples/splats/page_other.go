// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

// readParams reads the command line.
func readParams() params {
	var p params
	flag.StringVar(&p.splat, "splat", "", "a cloud file to draw: Gaussian PLY, compressed PLY, SPZ or SOG")
	flag.StringVar(&p.up, "up", "", `"y" when the file's up axis is Y`)
	flag.IntVar(&p.n, "n", 0, "draw a synthetic cloud of this many splats")
	flag.IntVar(&p.sh, "sh", 0, "attach spherical harmonics of degree 1..3 to synthetic clouds")
	flag.BoolVar(&p.palette, "palette", false, "build a shared SH palette for synthetic -sh clouds")
	flag.Float64Var(&p.scale, "scale", 0, "the render scale, above 0 and at most 1 (0 = 1)")
	flag.IntVar(&p.budget, "budget", 0, "the most splats to draw (0 = all)")
	flag.IntVar(&p.batches, "batches", 0, "draw N distinct textured mesh batches instead of splats (e.g. 450)")
	flag.BoolVar(&p.city, "city", false, "draw a 4,081-node normal-mapped city scene with a background sky")
	flag.BoolVar(&p.bgload, "bgload", false, "stream mesh batches on a background goroutine while drawing")
	flag.BoolVar(&p.memcheck, "memcheck", false, "measure memory footprint before, during, and after 2M splats")
	flag.BoolVar(&p.bench, "bench", false, "measure every cloud size (or batch scale)")
	flag.BoolVar(&p.grow, "grow", false, "add splats until the device gives up")
	flag.BoolVar(&p.exit, "exit", false, "exit when bench, memcheck, or duration completes")
	flag.IntVar(&p.frames, "frames", 0, "exit after N frames (0 = run until closed)")
	flag.DurationVar(&p.duration, "duration", 0, "fly for this wall-clock duration and log 30s buckets (e.g. 5m)")
	flag.Parse()
	return p
}

// note records one thing the app observed. Only the browser build has a
// page to tell; the frame count would only fill a terminal.
func note(key string, value any) {
	if key != "frames" && key != "deviceLimits" {
		log.Printf("%s: %v", key, value)
	}
}

// show puts the readout in the window's title, and in the log every ten
// seconds or so.
func show(h *nt3dhost.Host, s stats) {
	line := fmt.Sprintf("%.0f frames/s · median %.1f, p95 %.1f, worst %.1f ms · %d missed slots (%d frames) · %d×%d · %s · %.2f ms in the app (frame %.2f, encode %.2f) · heap %.0f MB",
		s.FPS, s.MedianMs, s.P95Ms, s.WorstMs, s.MissedSlots, s.Window, s.Width, s.Height, s.Cloud, s.CostMs, s.FrameMs, s.EncodeMs, s.HeapMB)
	if s.AcquireMs > 0 || s.SubmitMs > 0 || s.PresentMs > 0 {
		line += fmt.Sprintf(" · host %.2f/%.2f/%.2f ms", s.AcquireMs, s.SubmitMs, s.PresentMs)
	}
	if s.FootprintMB > 0 {
		line += fmt.Sprintf(" · footprint %.0f MB", s.FootprintMB)
	}
	h.SetTitle("nt3d splats · " + line)
	if s.Frames%600 == 0 {
		log.Print(line)
	}
}

func status(text string) { log.Print(text) }

func send(reason string) { log.Print(reason) }

// fail reports why the app cannot go on.
func fail(err error) { log.Printf("nt3d splats: %v", err) }

// fetch reads a file, falling back to bundled iOS app resources when relative.
func fetch(name string) ([]byte, error) {
	data, err := os.ReadFile(name)
	if err != nil && errors.Is(err, os.ErrNotExist) && !filepath.IsAbs(name) {
		if dir := nt3dhost.ResourceDir(); dir != "" && dir != "." {
			if b, rerr := os.ReadFile(filepath.Join(dir, name)); rerr == nil {
				return b, nil
			}
		}
	}
	return data, err
}

// panel reports that a window has none.
func panel(float64, int, int) bool { return false }

func onControl(func(string, float64)) {}
