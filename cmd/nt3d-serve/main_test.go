// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// serve answers one request from a handler over a directory holding app.wasm
// and index.html, and returns the response with what the handler recorded.
func serve(t *testing.T, method, path, body string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"app.wasm": "\x00asm", "index.html": "<!doctype html>", "manifest.webmanifest": "{}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var reports bytes.Buffer
	h := newHandler(dir, &reports, func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) })
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("User-Agent", "test-agent")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reports.String()
}

// A browser refuses to stream-compile WebAssembly served as anything but
// application/wasm, so the type does not depend on the machine's MIME table.
func TestWasmIsServedAsApplicationWasm(t *testing.T) {
	rec, _ := serve(t, http.MethodGet, "/app.wasm", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/wasm" {
		t.Fatalf("Content-Type %q, want application/wasm", got)
	}
}

// A web app manifest is served as one: a browser may pass over a manifest
// served as text when the page is added to a home screen.
func TestManifestIsServedAsAManifest(t *testing.T) {
	rec, _ := serve(t, http.MethodGet, "/manifest.webmanifest", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/manifest+json" {
		t.Fatalf("Content-Type %q, want application/manifest+json", got)
	}
}

// A rebuilt example must be what the phone loads next, so nothing is cached.
func TestFilesAreServedUncached(t *testing.T) {
	for _, path := range []string{"/", "/app.wasm"} {
		rec, _ := serve(t, http.MethodGet, path, "")
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", path, got)
		}
	}
}

// A posted report becomes one line of JSON holding the report as sent, when
// it arrived, and the browser that sent it.
func TestReportIsRecordedAsOneLine(t *testing.T) {
	rec, got := serve(t, http.MethodPost, "/report", "{\n  \"frames\": 60,\n  \"error\": \"\"\n}")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Fatalf("want one line, got %q", got)
	}
	var line struct {
		Received  string
		UserAgent string
		Report    struct{ Frames int }
	}
	if err := json.Unmarshal([]byte(got), &line); err != nil {
		t.Fatal(err)
	}
	if line.Received != "2026-11-30T12:00:00Z" || line.UserAgent != "test-agent" || line.Report.Frames != 60 {
		t.Fatalf("recorded %+v", line)
	}
}

// What is not JSON is refused and nothing is recorded: the file stays one
// JSON value per line whatever a page sends.
func TestReportRefusesWhatIsNotJSON(t *testing.T) {
	for _, body := range []string{"", "not json", `{"a":1} {"b":2}`, `{"a":`} {
		rec, got := serve(t, http.MethodPost, "/report", body)
		if rec.Code != http.StatusBadRequest || got != "" {
			t.Errorf("%q: status %d, recorded %q", body, rec.Code, got)
		}
	}
}

// A report over the size limit is refused and nothing is recorded.
func TestReportRefusesAnOversizedBody(t *testing.T) {
	body := `{"pad":"` + strings.Repeat("x", maxReportBytes) + `"}`
	rec, got := serve(t, http.MethodPost, "/report", body)
	if rec.Code != http.StatusRequestEntityTooLarge || got != "" {
		t.Fatalf("status %d, recorded %d bytes", rec.Code, len(got))
	}
}

// Only POST records a report, and only GET and HEAD read files.
func TestMethodsAreHeldToTheirPaths(t *testing.T) {
	if rec, got := serve(t, http.MethodGet, "/report", ""); rec.Code != http.StatusMethodNotAllowed || got != "" {
		t.Errorf("GET /report: status %d, recorded %q", rec.Code, got)
	}
	if rec, _ := serve(t, http.MethodPost, "/app.wasm", "{}"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /app.wasm: status %d", rec.Code)
	}
}

// Without -addr, nt3d-serve binds loopback only so serving "." or /report on a
// developer laptop does not expose the working tree to the local network unless
// -addr :8443 is passed deliberately.
func TestDefaultAddrListensOnLoopbackOnly(t *testing.T) {
	host, port, err := net.SplitHostPort(defaultAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", defaultAddr, err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		t.Fatalf("defaultAddr %q host %q is not a loopback address", defaultAddr, host)
	}
	if port != "8443" {
		t.Fatalf("defaultAddr %q port = %q, want 8443", defaultAddr, port)
	}
	if got := addresses("http", defaultAddr); !slices.Equal(got, []string{"http://127.0.0.1:8443/"}) {
		t.Fatalf("addresses(http, defaultAddr) = %v, want [http://127.0.0.1:8443/]", got)
	}
	if got := addresses("https", ":8443"); len(got) == 0 || got[0] != "https://localhost:8443/" {
		t.Fatalf("addresses(https, :8443) = %v, want https://localhost:8443/ first", got)
	}
}
