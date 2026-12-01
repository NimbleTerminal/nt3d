// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import "testing"

// A key reaches the app as it was given, and an app with no use for keys
// need not ask for them.
func TestHostHandsKeysToTheApp(t *testing.T) {
	var got []Key
	h := newHost(App{Key: func(k Key) { got = append(got, k) }}, Options{})
	h.key(Key{Code: "KeyR", Down: true, Shift: true})
	h.key(Key{Code: "KeyR"})
	if len(got) != 2 || got[0] != (Key{Code: "KeyR", Down: true, Shift: true}) || got[1].Down {
		t.Fatalf("the app was handed %+v", got)
	}
	newHost(App{}, Options{}).key(Key{Code: "KeyR", Down: true}) // No handler: nothing happens.

	// A key the platform has no name for is not passed on: an app could
	// tell it from nothing.
	h.key(Key{Down: true})
	if len(got) != 2 {
		t.Fatalf("a key with no code reached the app: %+v", got[2:])
	}
}
