// Copyright (c) 2026 Neomantra Corp.

//go:build !tinygo

package nt3d

import "runtime"

func registerCleanup[T, S any](ptr *T, fn func(S), arg S) {
	runtime.AddCleanup(ptr, fn, arg)
}
