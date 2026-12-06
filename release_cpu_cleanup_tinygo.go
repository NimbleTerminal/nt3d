// Copyright (c) 2026 Neomantra Corp.

//go:build tinygo

package nt3d

// registerCleanup is a no-op. TinyGo has no runtime.AddCleanup, so a
// CPU-released texture or shared geometry is not reclaimed when it is
// collected. GPUSession.Close drops the session's retain and frees that
// GPU memory; ReleaseTexture and ReleaseSharedGeometry still drop an
// upload pin that was the last reference.
func registerCleanup[T, S any](_ *T, _ func(S), _ S) {}
