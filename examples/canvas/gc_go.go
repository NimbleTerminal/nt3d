// Copyright (c) 2026 Neomantra Corp.

//go:build thin && js && wasm && !tinygo

package main

import (
	"fmt"
	"runtime"
)

// collections says when the garbage collector last ran, to set against the
// waits between frames the page records: in a browser it runs on the
// frame's own thread.
func collections() string {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	ends := ""
	for i := uint32(0); i < min(mem.NumGC, 12); i++ {
		ends += fmt.Sprintf("%d ", mem.PauseEnd[(mem.NumGC-1-i)%256]/1e6)
	}
	return fmt.Sprintf("%d collections, %.1f ms paused in all, heap %.1f MB, allocated %.1f MB in all; ended at %s", mem.NumGC, float64(mem.PauseTotalNs)/1e6, float64(mem.HeapAlloc)/(1<<20), float64(mem.TotalAlloc)/(1<<20), ends)
}
