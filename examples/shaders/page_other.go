// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package main

import (
	"flag"
	"log"
	"strings"
)

// only is the demos named by -demo a,b; none means all.
func only() []string {
	demo := flag.String("demo", "", "draw only these demos, comma-separated")
	flag.Parse()
	if *demo == "" {
		return nil
	}
	return strings.Split(*demo, ",")
}

// resume is the demo to start at: always the first, in a window.
func resume() int { return 0 }

func note(key string, value any) { log.Printf("%s: %v", key, value) }

func demoBegins(name string, index, count int) { log.Printf("%d of %d: %s", index+1, count, name) }
func variantBegins(string)                     {}
func problem(demo, text string)                { log.Printf("%s FAILED: %s", demo, text) }
func demoEnds(name string, ms float64)         {}
func finished(demos, failed int) {
	log.Printf("%d demos drawn, %d failures the app saw", demos, failed)
}

// exits reports whether the app stops when the walk is over.
func exits() bool { return true }

func fail(err error) { log.Printf("nt3d shaders: %v", err) }
