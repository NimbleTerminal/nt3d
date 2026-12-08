// Copyright (c) 2026 Neomantra Corp.

//go:build !(js && wasm) && !ios && !darwin && !windows

package nt3dhost

type windowVisibility struct{}

func (*windowVisibility) hidden(bool) bool { return false }
