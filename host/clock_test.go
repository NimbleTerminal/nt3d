// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"testing"
	"time"
)

const ms = time.Millisecond

// The first frame has no time before it; each one after gets the time
// since the frame before.
func TestClockSteps(t *testing.T) {
	var c Clock
	if dt := c.Step(5 * time.Second); dt != 0 {
		t.Fatalf("first step %v, want 0", dt)
	}
	if dt := c.Step(5*time.Second + 16*ms); dt != 16*ms {
		t.Fatalf("second step %v, want 16ms", dt)
	}
}

// A long frame does not hand the app a long step: motion slows down for a
// moment and nothing jumps.
func TestClockClampsTheStep(t *testing.T) {
	var c Clock
	c.Step(0)
	if dt := c.Step(3 * time.Second); dt != 100*ms {
		t.Fatalf("step after three seconds %v, want the default limit of 100ms", dt)
	}
	if dt := c.Step(3*time.Second + 20*ms); dt != 20*ms {
		t.Fatalf("step after the long one %v, want 20ms", dt)
	}
	c = Clock{MaxStep: 40 * ms}
	c.Step(0)
	if dt := c.Step(time.Second); dt != 40*ms {
		t.Fatalf("step %v, want the limit of 40ms", dt)
	}
}

// Time the page was hidden is not the app's: the frame after a pause
// starts over, with no step.
func TestClockPause(t *testing.T) {
	var c Clock
	c.Step(0)
	c.Step(16 * ms)
	c.Pause()
	if dt := c.Step(10 * time.Minute); dt != 0 {
		t.Fatalf("step after a pause %v, want 0", dt)
	}
	if dt := c.Step(10*time.Minute + 8*ms); dt != 8*ms {
		t.Fatalf("step after resuming %v, want 8ms", dt)
	}
}

// A clock that runs backwards gives no step, never a negative one.
func TestClockNeverStepsBackwards(t *testing.T) {
	var c Clock
	c.Step(time.Second)
	if dt := c.Step(900 * ms); dt != 0 {
		t.Fatalf("step backwards %v, want 0", dt)
	}
	if dt := c.Step(910 * ms); dt != 10*ms {
		t.Fatalf("step %v, want 10ms from the earlier time", dt)
	}
}
