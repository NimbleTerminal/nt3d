// Copyright (c) 2026 Neomantra Corp.

//go:build !(darwin && cgo)

package main

import "runtime"

func physFootprintMB() float64 { return 0 }

func reclaimMemory() { runtime.GC() }
