// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

// ShowFailure ignores empty text and logs non-empty failure messages without
// needing a running Host.
func TestShowFailureLogsNonEmptyMessage(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)

	ShowFailure("")
	if buf.Len() != 0 {
		t.Fatalf("empty ShowFailure logged %q", buf.String())
	}

	ShowFailure("missing scene archive")
	if !strings.Contains(buf.String(), "missing scene archive") {
		t.Fatalf("ShowFailure output = %q, want message logged", buf.String())
	}
}

// A program that calls ShowFailure before or instead of Run exposes the
// message to the Swift shell's next display-link tick without blocking.
func TestIOSBridgeShowsFailureBeforeAndWithoutRun(t *testing.T) {
	b := newIOSBridge()
	if seq := b.currentFailureSeq(); seq != 0 {
		t.Fatalf("initial failureSeq = %d, want 0", seq)
	}
	if rc := b.tick(0.016); rc != 0 {
		t.Fatalf("idle tick before failure = %d, want 0", rc)
	}

	b.recordFailure("missing required data directory", false)
	if seq := b.currentFailureSeq(); seq != 1 {
		t.Fatalf("failureSeq after ShowFailure = %d, want 1", seq)
	}
	if msg := b.currentFailure(); msg != "missing required data directory" {
		t.Fatalf("currentFailure = %q, want missing data message", msg)
	}
	if rc := b.tick(0.032); rc != -1 {
		t.Fatalf("tick after pre-Run failure = %d, want -1", rc)
	}

	// If the program still enters Run after an explicit ShowFailure before Run,
	// becoming ready does not erase the caller's explicit banner.
	_ = b.beginRun("App")
	_ = b.markReady()
	if msg := b.currentFailure(); msg != "missing required data directory" {
		t.Fatalf("explicit pre-Run failure was cleared on markReady: %q", msg)
	}
	b.endRun()
}

// A failure inside a running frame updates the banner immediately, and a
// second Run after a host failure (such as ErrDeviceLost) clears the host
// failure once ready and drives frames again on the same bridge.
func TestIOSBridgeMidFrameFailureAndSecondRunRecovery(t *testing.T) {
	b := newIOSBridge()
	b.attachLayer(0xBEEF, 1376, 1032, 2, 24, 0, 24, 0)

	// First Run: draw one frame that calls ShowFailure, then fail with a host
	// device-loss error and exit Run.
	run1 := b.beginRun("First")
	lossReady := make(chan struct{})
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		_ = b.markReady()

		b.mu.Lock()
		for !b.framePending {
			b.cond.Wait()
		}
		b.mu.Unlock()

		b.recordFailure("shader fallback warning", false)
		b.finishFrame(true)

		<-lossReady
		// Simulate device loss ending Run #1.
		b.enqueueDeviceEvent(run1, iosEvLost, "simulated GPU reset")
		b.recordFailure("nt3dhost: the GPU device was lost: simulated GPU reset", true)
		b.endRun()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !b.isReady() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if rc := b.tick(1.0); rc != 1 {
		t.Fatalf("first Run frame tick = %d, want 1", rc)
	}
	if got := b.currentFailure(); got != "shader fallback warning" {
		t.Fatalf("mid-frame failure = %q, want shader fallback warning", got)
	}
	close(lossReady)
	<-done1

	if got := b.currentFailure(); !strings.Contains(got, "simulated GPU reset") {
		t.Fatalf("after Run #1 loss, failure = %q, want device lost message", got)
	}
	seqAfterLoss := b.currentFailureSeq()
	if rc := b.tick(1.016); rc != -1 {
		t.Fatalf("tick between runs = %d, want -1", rc)
	}

	// Stale device callback from Run #1 must be ignored once Run #2 begins.
	run2 := b.beginRun("Second")
	b.enqueueDeviceEvent(run1, iosEvLost, "late callback from old device")
	b.mu.Lock()
	staleEvents := len(b.events)
	b.mu.Unlock()
	if staleEvents != 0 || run2 == run1 {
		t.Fatalf("stale callback from Run #1 queued %d events in Run #2", staleEvents)
	}

	framesRun2 := 0
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		_ = b.markReady()
		for range 2 {
			b.mu.Lock()
			for !b.framePending {
				b.cond.Wait()
			}
			b.mu.Unlock()
			framesRun2++
			b.finishFrame(true)
		}
		b.endRun()
	}()

	// Wait briefly for Run #2's goroutine to markReady before ticking.
	deadline = time.Now().Add(2 * time.Second)
	for !b.isReady() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	if got := b.currentFailure(); got != "" {
		t.Fatalf("Run #2 markReady left old host failure %q", got)
	}
	if b.currentFailureSeq() <= seqAfterLoss {
		t.Fatalf("failureSeq did not advance when clearing Run #1 failure")
	}
	if rc := b.tick(2.0); rc != 1 {
		t.Fatalf("Run #2 first tick = %d, want 1", rc)
	}
	if rc := b.tick(2.008); rc != 1 {
		t.Fatalf("Run #2 second tick = %d, want 1", rc)
	}
	<-done2
	if framesRun2 != 2 {
		t.Fatalf("Run #2 drew %d frames, want 2", framesRun2)
	}
}
