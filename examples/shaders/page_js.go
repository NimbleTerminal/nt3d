// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package main

import (
	"strings"
	"syscall/js"
)

// page is the object the app tells where the walk is (web/shaders.js); the
// page itself hears what the browser's compiler says.
var page = js.Global().Get("nt3dShaders")

func call(name string, args ...any) {
	if page.Truthy() {
		page.Call(name, args...)
	}
}

// only is the demos named in the page's address, ?demo=a,b; none means all.
func only() []string {
	q := js.Global().Get("URLSearchParams").New(js.Global().Get("location").Get("search"))
	if v := q.Call("get", "demo"); v.Type() == js.TypeString && v.String() != "" {
		return strings.Split(v.String(), ",")
	}
	return nil
}

// resume is the demo to start at, ?from=N: the page sets it when it loads
// itself again after a demo stopped the app.
func resume() int {
	q := js.Global().Get("URLSearchParams").New(js.Global().Get("location").Get("search"))
	n := js.Global().Call("parseInt", q.Call("get", "from")).Float()
	if n != n || n < 0 || n > 1e6 {
		return 0
	}
	return int(n)
}

func note(key string, value any) {
	if page.Truthy() {
		page.Get("app").Set(key, value)
	}
}

func demoBegins(name string, index, count int) { call("begin", name, index, count) }
func variantBegins(name string)                { call("variant", name) }
func problem(demo, text string)                { call("problem", demo, text) }
func demoEnds(name string, ms float64)         { call("end", name, ms) }
func finished(demos, failed int)               { call("finished", demos, failed) }

// exits reports whether the app stops when the walk is over: a page stays,
// showing its list.
func exits() bool { return false }

// fail shows the page why the app cannot go on.
func fail(err error) {
	if page.Truthy() {
		page.Call("fail", err.Error())
		return
	}
	js.Global().Get("console").Call("error", "nt3d shaders: "+err.Error())
}
