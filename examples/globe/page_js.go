// Copyright (c) 2026 Neomantra Corp.

//go:build js && wasm

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	nt3dhost "nimbleterminal.dev/nt3d/host"
)

const (
	initialRangeBytes = 64 << 10 // 64 KiB initial probe covering header + typical root directory
)

// page is the JavaScript state object in web/globe.js.
var page = js.Global().Get("nt3dGlobe")

func readParams() params {
	q := js.Global().Get("URLSearchParams").New(js.Global().Get("location").Get("search"))
	text := func(key string) string {
		if v := q.Call("get", key); v.Type() == js.TypeString {
			return strings.TrimSpace(v.String())
		}
		return ""
	}
	firstText := func(keys ...string) string {
		for _, k := range keys {
			if s := text(k); s != "" {
				return s
			}
		}
		return ""
	}
	signedNumber := func(key string, def float64) float64 {
		raw := text(key)
		if raw == "" {
			return def
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return def
		}
		return v
	}
	posNumber := func(keys ...string) float64 {
		raw := firstText(keys...)
		if raw == "" {
			return 0
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		return v
	}

	decodes := int(min(posNumber("decodes"), 64))
	if decodes <= 0 {
		decodes = 2
	}
	tileMB := int(min(posNumber("tile_mb", "tile-mb"), 1024))
	if tileMB <= 0 {
		tileMB = 32
	}
	feather := 0.45
	if q.Call("has", "feather").Bool() {
		feather = max(0.0, min(1.0, signedNumber("feather", 0.45)))
	}

	return params{
		lat:            signedNumber("lat", defaultFocusLat),
		lon:            signedNumber("lon", defaultFocusLon),
		surface:        text("surface"),
		ortho:          text("ortho"),
		lights:         text("lights"),
		overview:       text("overview"),
		lightsOverview: firstText("lights_overview", "lights-overview"),
		scale:          min(posNumber("scale"), 1),
		feather:        feather,
		maxDecodes:     decodes,
		tileMB:         tileMB,
		unlit:          q.Call("has", "unlit").Bool(),
		frames:         int(min(posNumber("frames"), 1e9)),
		duration:       time.Duration(min(posNumber("duration"), 3600) * float64(time.Second)),
		exit:           q.Call("has", "exit").Bool(),
	}
}

func note(key string, value any) {
	if page.Truthy() {
		page.Get("app").Set(key, value)
	}
}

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
	app.Set("lat", s.Lat)
	app.Set("lon", s.Lon)
	app.Set("altitudeM", s.AltitudeM)
	app.Set("speed", s.Speed)
	app.Set("paused", s.Paused)
	app.Set("unlit", s.Unlit)
	app.Set("globeOpacity", s.GlobeOpacity)
	app.Set("patches", s.Patches)
	app.Set("triangles", s.Triangles)
	app.Set("tilesResident", s.TilesResident)
	app.Set("pendingTiles", s.PendingTiles)
	app.Set("tileMB", s.TileMB)
	app.Set("peakTileMB", s.PeakTileMB)
	app.Set("overviewMB", s.OverviewMB)
	app.Set("globePipelines", s.GlobePipelines)
	app.Set("sources", s.Sources)
	if s.Attribution != "" {
		app.Set("attribution", s.Attribution)
	}
	app.Set("costMs", s.CostMs)
	app.Set("updateMs", s.UpdateMs)
	app.Set("frameMs", s.FrameMs)
	app.Set("encodeMs", s.EncodeMs)
	app.Set("acquireMs", s.AcquireMs)
	app.Set("submitMs", s.SubmitMs)
	app.Set("presentMs", s.PresentMs)
	app.Set("heapMB", s.HeapMB)
	app.Set("footprintMB", s.FootprintMB)
}

func status(text string) {
	if page.Truthy() {
		page.Call("status", text)
		time.Sleep(40 * time.Millisecond)
	}
}

func send(reason string) {
	if page.Truthy() {
		page.Call("announce", reason)
	}
}

func fail(err error) {
	if page.Truthy() {
		page.Call("fail", err.Error())
		return
	}
	js.Global().Get("console").Call("error", "nt3d globe: "+err.Error())
}

func panel(scale, speed float64, unlit, paused bool) bool {
	if !page.Truthy() {
		return false
	}
	page.Call("panel", scale, speed, unlit, paused)
	return true
}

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

type jsFetchResponse struct {
	data         []byte
	status       int
	contentRange string
	err          error
}

func jsFetch(url, rangeHdr string) jsFetchResponse {
	done := make(chan jsFetchResponse, 1)
	var status int
	var contentRange string

	failed := js.FuncOf(func(_ js.Value, args []js.Value) any {
		msg := "fetch error"
		if len(args) > 0 {
			msg = args[0].Call("toString").String()
		}
		done <- jsFetchResponse{err: fmt.Errorf("fetching %s: %s", url, msg)}
		return nil
	})
	defer failed.Release()

	got := js.FuncOf(func(_ js.Value, args []js.Value) any {
		array := js.Global().Get("Uint8Array").New(args[0])
		data := make([]byte, array.Length())
		js.CopyBytesToGo(data, array)
		done <- jsFetchResponse{
			data:         data,
			status:       status,
			contentRange: contentRange,
		}
		return nil
	})
	defer got.Release()

	answered := js.FuncOf(func(_ js.Value, args []js.Value) any {
		res := args[0]
		status = res.Get("status").Int()
		if !res.Get("ok").Bool() {
			done <- jsFetchResponse{status: status, err: fmt.Errorf("fetching %s: HTTP %d", url, status)}
			return nil
		}
		hdrs := res.Get("headers")
		if hdrs.Truthy() {
			if cr := hdrs.Call("get", "Content-Range"); cr.Type() == js.TypeString {
				contentRange = cr.String()
			}
		}
		return res.Call("arrayBuffer").Call("then", got, failed)
	})
	defer answered.Release()

	if rangeHdr != "" {
		hdrObj := js.Global().Get("Object").New()
		hdrObj.Set("Range", rangeHdr)
		opts := js.Global().Get("Object").New()
		opts.Set("headers", hdrObj)
		js.Global().Call("fetch", url, opts).Call("then", answered, failed)
	} else {
		js.Global().Call("fetch", url).Call("then", answered, failed)
	}
	return <-done
}

func fetchBytes(url string) ([]byte, error) {
	r := jsFetch(url, "")
	if r.err != nil {
		return nil, r.err
	}
	if len(r.data) == 0 {
		return nil, errors.New("fetching " + url + ": the file is empty")
	}
	return r.data, nil
}

func openArchive(url string) (*pmtilesArchive, bool, error) {
	r := jsFetch(url, fmt.Sprintf("bytes=0-%d", initialRangeBytes-1))
	if r.err != nil {
		return nil, false, r.err
	}
	switch r.status {
	case 200:
		// Server ignored Range and returned the full archive.
		arc, err := openPMTilesReaderAt(bytes.NewReader(r.data), int64(len(r.data)), nil)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", url, err)
		}
		return arc, false, nil

	case 206:
		total := parseContentRangeTotal(r.contentRange)
		if total > 0 && total <= int64(len(r.data)) {
			arc, err := openPMTilesReaderAt(bytes.NewReader(r.data[:total]), total, nil)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", url, err)
			}
			return arc, false, nil
		}
		ra := &jsRangeReaderAt{
			url:  url,
			size: total,
			head: r.data,
		}
		arc, err := openPMTilesReaderAt(ra, total, nil)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", url, err)
		}
		return arc, true, nil

	default:
		return nil, false, fmt.Errorf("opening %s: HTTP %d", url, r.status)
	}
}

type jsRangeReaderAt struct {
	url  string
	size int64
	head []byte
}

func (r *jsRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if off < 0 {
		return 0, errors.New("pmtiles fetch: negative offset")
	}
	if off+int64(len(p)) <= int64(len(r.head)) {
		return copy(p, r.head[off:off+int64(len(p))]), nil
	}
	res := jsFetch(r.url, fmt.Sprintf("bytes=%d-%d", off, off+int64(len(p))-1))
	if res.err != nil {
		return 0, res.err
	}
	if res.status == 200 {
		if off >= int64(len(res.data)) {
			return 0, io.EOF
		}
		n := copy(p, res.data[off:])
		if n < len(p) {
			return n, io.ErrUnexpectedEOF
		}
		return n, nil
	}
	n := copy(p, res.data)
	if n < len(p) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

func parseContentRangeTotal(hdr string) int64 {
	i := strings.LastIndexByte(hdr, '/')
	if i < 0 || i+1 >= len(hdr) {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(hdr[i+1:]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
