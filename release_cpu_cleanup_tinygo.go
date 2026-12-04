// Copyright (c) 2026 Neomantra Corp.

//go:build tinygo

package nt3d

func registerCleanup[T, S any](_ *T, _ func(S), _ S) {}
