// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm)

package nt3dhost

// platform is what a native window adds to a Host.
type platform struct{}

// show puts a failure where the user can read it.
func (h *Host) show(string) {}
