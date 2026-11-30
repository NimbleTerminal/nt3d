// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import "log"

// note records one thing the app observed. Only the browser build has a page
// to tell; the frame count would only fill a terminal.
func note(key string, value any) {
	if key != "frames" {
		log.Printf("%s: %v", key, value)
	}
}

// fail reports why the app cannot go on.
func fail(err error) { log.Printf("nt3d canvas: %v", err) }
