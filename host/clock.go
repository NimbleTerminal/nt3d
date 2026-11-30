// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import "time"

// Clock turns the times frames arrive at into the steps an app moves by. A
// step is never longer than MaxStep, so a late frame slows motion for a
// moment and nothing jumps, and never negative. The zero Clock is ready.
type Clock struct {
	// MaxStep is the longest step handed out; zero means 100 ms.
	MaxStep time.Duration

	last    time.Duration
	running bool
}

// Step is the time since the frame before, for the frame arriving at now:
// zero for the first frame, and for the first after a Pause.
func (c *Clock) Step(now time.Duration) time.Duration {
	last, running := c.last, c.running
	c.last, c.running = now, true
	if !running || now <= last {
		return 0
	}
	limit := c.MaxStep
	if limit <= 0 {
		limit = 100 * time.Millisecond
	}
	return min(now-last, limit)
}

// Pause marks that frames have stopped, as when the page is hidden: the
// time until the next frame is not the app's, and that frame gets no step.
func (c *Clock) Pause() { c.running = false }
