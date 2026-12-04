// Copyright (c) 2026 Neomantra Corp.

//go:build ios && !cgo

package nt3dhost

import "errors"

type platform struct{}

// Run requires cgo on iOS: an iOS app links the Go program as a C archive
// (-buildmode=c-archive, CGO_ENABLED=1) into a Swift UIKit shell.
func Run(App, Options) error {
	return errors.New("nt3dhost: iOS builds require CGO_ENABLED=1 (-buildmode=c-archive)")
}

func (h *Host) SetTitle(string) {}

func (h *Host) showBanner(string, string) {}

func (h *Host) simulateDeviceLost(reason string) { h.lost(reason) }

func showFailure(string) {}

func resourceDir() string { return "." }

func availableMemory() int64 { return 0 }
