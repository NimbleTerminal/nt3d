// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

// readParams reads the command line.
func readParams() params {
	var p params
	flag.StringVar(&p.splat, "splat", "", "a cloud file to draw: Gaussian PLY, compressed PLY, SPZ or SOG")
	flag.StringVar(&p.up, "up", "", `"y" when the file's up axis is Y`)
	flag.IntVar(&p.n, "n", 0, "draw a synthetic cloud of this many splats")
	flag.Float64Var(&p.scale, "scale", 0, "the render scale, above 0 and at most 1 (0 = 1)")
	flag.IntVar(&p.budget, "budget", 0, "the most splats to draw (0 = all)")
	flag.BoolVar(&p.bench, "bench", false, "measure every cloud size")
	flag.BoolVar(&p.grow, "grow", false, "add splats until the device gives up")
	flag.IntVar(&p.frames, "frames", 0, "exit after N frames (0 = run until closed)")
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
	budget := "all"
	if s.Budget > 0 {
		budget = fmt.Sprint(s.Budget)
	}
	line := fmt.Sprintf("%.0f frames/s · median %.1f, p95 %.1f, worst %.1f ms · %d of %d missed · %d×%d · %d of %d splats (budget %s) · %.2f ms in the app · heap %.0f MB",
		s.FPS, s.MedianMs, s.P95Ms, s.WorstMs, s.Missed, s.Window, s.Width, s.Height, s.Drawn, s.Loaded, budget, s.CostMs, s.HeapMB)
	h.SetTitle("nt3d splats · " + line)
	if s.Frames%600 == 0 {
		log.Print(line)
	}
}

func status(text string) { log.Print(text) }

func send(reason string) { log.Print(reason) }

// fail reports why the app cannot go on.
func fail(err error) { log.Printf("nt3d splats: %v", err) }

// fetch reads a file.
func fetch(name string) ([]byte, error) { return os.ReadFile(name) }

// panel reports that a window has none.
func panel(float64, int, int) bool { return false }

func onControl(func(string, float64)) {}
