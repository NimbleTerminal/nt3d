// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package main

import "syscall/js"

// page is the object the page reads what the app observed from (web/canvas.js).
var page = js.Global().Get("nt3dCanvas")

// note records one thing the app observed where the page can read it.
func note(key string, value any) {
	if page.Truthy() {
		page.Get("app").Set(key, value)
	}
}

// fail shows the page why the app cannot go on. A console is no place for
// it: nobody can open one on a phone.
func fail(err error) {
	if page.Truthy() {
		page.Call("fail", err.Error())
		return
	}
	js.Global().Get("console").Call("error", "nt3d canvas: "+err.Error())
}
