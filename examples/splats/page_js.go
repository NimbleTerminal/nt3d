// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"syscall/js"
	"time"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

// page is the object the app tells what it observed, and is told what the
// panel asks, through (web/splats.js).
var page = js.Global().Get("nt3dSplats")

// readParams reads the page's address.
func readParams() params {
	q := js.Global().Get("URLSearchParams").New(js.Global().Get("location").Get("search"))
	text := func(key string) string {
		if v := q.Call("get", key); v.Type() == js.TypeString {
			return v.String()
		}
		return ""
	}
	number := func(key string) float64 {
		v := js.Global().Call("parseFloat", text(key)).Float()
		if v != v || v < 0 {
			return 0
		}
		return v
	}
	batches := int(min(number("batches"), 1e5))
	if batches == 0 && q.Call("has", "batches").Bool() {
		batches = defaultBatches
	}
	return params{
		splat: text("splat"), up: text("up"), n: int(min(number("n"), 1e8)),
		sh: int(min(number("sh"), 3)), palette: q.Call("has", "palette").Bool(),
		scale: min(number("scale"), 1), budget: int(min(number("budget"), 1e9)),
		batches: batches, city: q.Call("has", "city").Bool(), bgload: q.Call("has", "bgload").Bool(), memcheck: q.Call("has", "memcheck").Bool(),
		bench: q.Call("has", "bench").Bool(), grow: q.Call("has", "grow").Bool(),
		duration: time.Duration(min(number("duration"), 3600) * float64(time.Second)),
	}
}

// note records one thing the app observed where the page can read it.
func note(key string, value any) {
	if page.Truthy() {
		page.Get("app").Set(key, value)
	}
}

// show hands the page the readout.
func show(_ *nt3dhost.Host, s stats) {
	if !page.Truthy() {
		return
	}
	app := page.Get("app")
	app.Set("fps", s.FPS)
	app.Set("medianMs", s.MedianMs)
	app.Set("p95Ms", s.P95Ms)
	app.Set("worstMs", s.WorstMs)
	app.Set("periodMs", s.PeriodMs)
	app.Set("missedSlots", s.MissedSlots)
	app.Set("window", s.Window)
	app.Set("width", s.Width)
	app.Set("height", s.Height)
	app.Set("pixelsPerCSS", s.PixelsPerCSS)
	app.Set("renderScale", s.RenderScale)
	app.Set("loaded", s.Loaded)
	app.Set("drawn", s.Drawn)
	app.Set("budget", s.Budget)
	app.Set("cloud", s.Cloud)
	app.Set("costMs", s.CostMs)
	app.Set("frameMs", s.FrameMs)
	app.Set("encodeMs", s.EncodeMs)
	app.Set("acquireMs", s.AcquireMs)
	app.Set("submitMs", s.SubmitMs)
	app.Set("presentMs", s.PresentMs)
	app.Set("batches", s.Batches)
	app.Set("triangles", s.Triangles)
	app.Set("heapMB", s.HeapMB)
	app.Set("footprintMB", s.FootprintMB)
}

// status says what the app is busy with before a frame is drawn, and waits
// long enough for the page to paint it: the work that follows holds the
// page's one thread.
func status(text string) {
	if page.Truthy() {
		page.Call("status", text)
		time.Sleep(40 * time.Millisecond)
	}
}

// send has the page post what it knows to the server, in a request that
// leaves even if the page does not survive what comes next.
func send(reason string) {
	if page.Truthy() {
		page.Call("announce", reason)
	}
}

// fail shows the page why the app cannot go on. A console is no place for
// it: nobody can open one on a phone.
func fail(err error) {
	if page.Truthy() {
		page.Call("fail", err.Error())
		return
	}
	js.Global().Get("console").Call("error", "nt3d splats: "+err.Error())
}

// fetch reads a URL. It waits on the browser, so it is for the app's own
// goroutine, before the host runs.
func fetch(url string) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	failed := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{err: fmt.Errorf("fetching %s: %s", url, args[0].Call("toString").String())}
		return nil
	})
	defer failed.Release()
	got := js.FuncOf(func(_ js.Value, args []js.Value) any {
		array := js.Global().Get("Uint8Array").New(args[0])
		data := make([]byte, array.Length())
		js.CopyBytesToGo(data, array)
		done <- result{data: data}
		return nil
	})
	defer got.Release()
	answered := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !args[0].Get("ok").Bool() {
			done <- result{err: fmt.Errorf("fetching %s: HTTP %d", url, args[0].Get("status").Int())}
			return nil
		}
		return args[0].Call("arrayBuffer").Call("then", got, failed)
	})
	defer answered.Release()
	js.Global().Call("fetch", url).Call("then", answered, failed)
	r := <-done
	if r.err == nil && len(r.data) == 0 {
		r.err = errors.New("fetching " + url + ": the file is empty")
	}
	return r.data, r.err
}

// panel opens the page's panel, showing the settings in force.
func panel(scale float64, budget, loaded int) bool {
	if !page.Truthy() {
		return false
	}
	page.Call("panel", scale, budget, loaded)
	return true
}

// onControl hears what the panel asks.
func onControl(apply func(key string, value float64)) {
	if page.Truthy() {
		page.Set("control", js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 2 && args[0].Type() == js.TypeString && args[1].Type() == js.TypeNumber {
				apply(args[0].String(), args[1].Float())
			}
			return nil
		}))
	}
}
