// Copyright (c) 2026 Neomantra Corp.

// Package nt3dhost is what an app drawing with WebGPU needs around it: a
// surface sized to the display, a frame loop with a steady clock, frame-time
// figures, and gestures (package nt3dgesture).
//
// This file's neighbors are the plain-Go core, with no browser or window in
// them: Fit sizes a target to a display within a render scale, a pixel
// budget and a texture limit; Clock turns frame times into steps an app can
// move by; Meter keeps running frame-time figures.
package nt3dhost
