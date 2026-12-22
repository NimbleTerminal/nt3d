// Copyright (c) 2026 Neomantra Corp.

package nt3d

// A gpuResource is anything wgpu hands out that is to be released, once: a
// buffer, a texture, a pipeline, a layout. Releasing a nil one panics.
type gpuResource[T any] interface {
	*T
	Release()
}

// release releases each resource there is, and forgets it.
func release[T any, R gpuResource[T]](held ...*R) {
	for _, r := range held {
		if *r != nil {
			(*r).Release()
			*r = nil
		}
	}
}

// releaseEach releases a slice's resources, leaving its places empty.
func releaseEach[T any, R gpuResource[T]](held []R) {
	for i := range held {
		release(&held[i])
	}
}

// releaseMap releases a map's resources, leaving it empty.
func releaseMap[K comparable, T any, R gpuResource[T]](held map[K]R) {
	for k, r := range held {
		release(&r)
		delete(held, k)
	}
}
