// Copyright (c) 2026 Neomantra Corp.

//go:build thin && js && wasm && tinygo

package main

import (
	"fmt"
	"runtime"
)

// collections says what TinyGo's runtime tells of its heap; it keeps no
// record of when its collector ran.
func collections() string {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return fmt.Sprintf("TinyGo: heap %.1f MB, allocated %.1f MB in all", float64(mem.HeapAlloc)/(1<<20), float64(mem.TotalAlloc)/(1<<20))
}
