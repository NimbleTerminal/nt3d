// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3d

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A tileset is often opened with a key in its URL's query, and viewers show
// errors on screen: no error says the query or the fragment of a URL. A
// status the server answered with is a StatusError, and a request that
// failed still unwraps to what failed.
func TestFetchErrorsLeaveOutTheQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	uri := server.URL + "/tileset.json?key=SECRET#frag"
	_, err := (&HTTP{}).Fetch(context.Background(), uri)
	var status *StatusError
	if err == nil || !errors.As(err, &status) || status.Code != http.StatusServiceUnavailable {
		t.Fatalf("a 503: %v, want a StatusError of 503", err)
	}
	if text := err.Error(); strings.Contains(text, "SECRET") || strings.Contains(text, "key=") || strings.Contains(text, "frag") || !strings.Contains(text, "/tileset.json") {
		t.Fatalf("a 503 reads %q: want the path, and neither the query nor the fragment", text)
	}
	// The server gone: the request itself fails.
	server.Close()
	_, err = (&HTTP{}).Fetch(context.Background(), uri)
	var op *net.OpError
	if err == nil || !errors.As(err, &op) {
		t.Fatalf("a refused connection: %v, want it to unwrap to the network error", err)
	}
	if text := err.Error(); strings.Contains(text, "SECRET") || strings.Contains(text, "key=") || !strings.Contains(text, "/tileset.json") {
		t.Fatalf("a refused connection reads %q: want the path, and not the query", text)
	}
	// A URI that cannot be read as one is not quoted back whole either.
	if _, err := Resolve("https://example.com/a/tileset.json?key=SECRET", "tiles/%zz.glb?key=SECRET"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("a malformed reference: %v, want an error without the query", err)
	}
	for uri, want := range map[string]string{
		"https://user:pass@example.com/a/b.glb?key=SECRET#x": "https://user:xxxxx@example.com/a/b.glb",
		"tiles/b.glb?key=SECRET":                             "tiles/b.glb",
		"plain/path.glb":                                     "plain/path.glb",
	} {
		if got := Redact(uri); got != want {
			t.Errorf("Redact(%q) = %q, want %q", uri, got, want)
		}
	}
	if got := Redact("%zz?key=SECRET"); strings.Contains(got, "SECRET") {
		t.Errorf("Redact of a malformed URI is %q", got)
	}
}

// A tileset written in coordinates of its own, with no transform that puts
// it on the Earth, has its middle near the Earth's center, which is nowhere
// a tileset is. It says so, so that it is not drawn as though it stood at
// latitude and longitude zero six thousand kilometers down.
func TestATilesetOffTheEarthIsNotGeoreferenced(t *testing.T) {
	local, err := ParseTileset([]byte(`{"asset":{"version":"1.1"},"geometricError":10,"root":{"boundingVolume":{"box":[0,0,0,5,0,0,0,5,0,0,0,5]},"geometricError":0,"refine":"REPLACE"}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if local.Georeferenced() {
		t.Fatal("a tileset about the origin of its own coordinates says it is on the Earth")
	}
	placed, err := ParseTileset([]byte(explicitTileset), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !placed.Georeferenced() {
		t.Fatal("a tileset with a transform onto the Earth says it is not on it")
	}
}
