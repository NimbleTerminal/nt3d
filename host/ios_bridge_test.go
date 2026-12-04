// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	nt3dgesture "nimbleterminal.dev/nt3d/host/gesture"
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

// Backgrounding on iOS cancels active touches, pauses the clock so returning
// minutes later produces a zero Step rather than a jump, caps long frame steps
// to MaxStep, and redraws at the new pixel size and insets upon rotation.
func TestIOSBridgeLifecycleAndRotationRedraw(t *testing.T) {
	b := newIOSBridge()
	b.attachLayer(0xCAFE, 1032, 1376, 2, 24, 0, 20, 0)

	var (
		rec    recorded
		steps  []time.Duration
		sizes  []Size
		insets []Insets
	)
	app := rec.app()
	h := newHost(app, Options{})
	var touches iosTouchTable

	_ = b.beginRun("Lifecycle")
	done := make(chan struct{})
	go func() {
		defer close(done)
		hiddenBefore := b.markReady()
		var local []iosEvent
		for {
			var (
				doFrame bool
				frameAt time.Duration
				vp      Viewport
				ins     Insets
				ok      bool
			)
			local, doFrame, frameAt, vp, ins, ok = b.nextBatch(local[:0], &h.done)
			if !ok {
				return
			}
			sawHidden := false
			for i := range local {
				ev := &local[i]
				switch ev.kind {
				case iosEvTouch:
					if !hiddenBefore {
						if p, ok := touches.event(ev.rawID, ev.rawKind, ev.phase, ev.primary, ev.x, ev.y, ev.at); ok {
							h.pointer(p)
						}
					}
				case iosEvHidden:
					sawHidden = true
					if !hiddenBefore {
						hiddenBefore = true
						touches.reset()
						h.hidden(ev.at)
					}
				case iosEvShown:
					if hiddenBefore {
						hiddenBefore = false
						h.shown()
					}
				}
			}
			if sawHidden {
				b.markHiddenDone()
			}
			if doFrame {
				drew := false
				if !h.done && !hiddenBefore {
					step, _, err := h.begin(frameAt, vp, ins)
					if err != nil {
						h.Fail(err)
					} else {
						steps = append(steps, step)
						sizes = append(sizes, h.Size())
						insets = append(insets, h.Insets())
						drew = true
					}
				}
				b.finishFrame(drew)
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !b.isReady() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	// Portrait frames at t = 0 and t = 8ms.
	if rc := b.tick(0); rc != 1 {
		t.Fatalf("tick(0) = %d, want 1", rc)
	}
	if rc := b.tick(0.008); rc != 1 {
		t.Fatalf("tick(8ms) = %d, want 1", rc)
	}

	// Start a drag, then background the app at t = 20ms.
	b.enqueueInput(iosEvent{kind: iosEvTouch, rawID: 1, rawKind: iosTouchDirect, phase: iosPhaseDown, primary: true, x: 100, y: 100, at: 10 * ms})
	b.enqueueInput(iosEvent{kind: iosEvTouch, rawID: 1, rawKind: iosTouchDirect, phase: iosPhaseMove, primary: true, x: 180, y: 100, at: 16 * ms})
	b.lifecycle(true, 0.020) // Blocks until host goroutine cancels drag and marks hiddenDone.

	// Return from background 5 minutes later (t = 300s): first step must be 0,
	// next 8ms step is 8ms, and a 2s stall is capped at 100ms.
	b.lifecycle(false, 300.0)
	if rc := b.tick(300.008); rc != 1 {
		t.Fatalf("tick after return = %d, want 1", rc)
	}
	if rc := b.tick(300.016); rc != 1 {
		t.Fatalf("second tick after return = %d, want 1", rc)
	}
	if rc := b.tick(302.016); rc != 1 {
		t.Fatalf("stalled tick = %d, want 1", rc)
	}

	// Rotate to landscape (1376x1032 @ 2x) with widened top/bottom occlusion insets.
	b.updateLayout(1376, 1032, 2, 24, 0, 26, 0)
	if rc := b.tick(302.024); rc != 1 {
		t.Fatalf("rotated tick = %d, want 1", rc)
	}

	h.Stop()
	b.mu.Lock()
	b.cond.Broadcast()
	b.mu.Unlock()
	<-done
	b.endRun()

	wantSteps := []time.Duration{0, 8 * ms, 0, 8 * ms, 100 * ms, 8 * ms}
	if len(steps) != len(wantSteps) {
		t.Fatalf("steps = %v, want %v", steps, wantSteps)
	}
	for i := range wantSteps {
		if steps[i] != wantSteps[i] {
			t.Fatalf("step[%d] = %v, want %v (all=%v)", i, steps[i], wantSteps[i], steps)
		}
	}
	if got := sizes[0]; got.Width != 2064 || got.Height != 2752 {
		t.Fatalf("portrait size = %+v, want 2064x2752", got)
	}
	if got := sizes[len(sizes)-1]; got.Width != 2752 || got.Height != 2064 {
		t.Fatalf("landscape rotated size = %+v, want 2752x2064", got)
	}
	if got := insets[len(insets)-1]; got != (Insets{Top: 24, Bottom: 26}) {
		t.Fatalf("landscape insets = %+v, want Top=24 Bottom=26", got)
	}
	if len(rec.gestures) == 0 || rec.gestures[len(rec.gestures)-1].Type != nt3dgesture.DragEnd || !rec.gestures[len(rec.gestures)-1].Canceled {
		t.Fatalf("gestures on background = %+v, want trailing canceled DragEnd", rec.gestures)
	}
}

// FailBanner logs the full underlying error while showing a separate user
// banner, SimulateDeviceLost triggers Event{Type: DeviceLost} + ErrDeviceLost,
// and Frame.SkipPresent marks the frame to discard presentation without failing.
func TestHostFailBannerSimulateDeviceLostAndSkipPresent(t *testing.T) {
	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prev)

	h := newHost(App{}, Options{})
	techErr := errors.New("shader compile line 412: unexpected token")
	h.FailBanner(techErr, "Graphics setup could not finish on this device.")
	if !errors.Is(h.err, techErr) || !h.done {
		t.Fatalf("FailBanner state: err=%v done=%v", h.err, h.done)
	}
	if !strings.Contains(logBuf.String(), "shader compile line 412") {
		t.Fatalf("FailBanner did not log full technical error: %q", logBuf.String())
	}

	var gotLost Event
	h2 := newHost(App{
		Event: func(e Event) {
			if e.Type == DeviceLost {
				gotLost = e
			}
		},
	}, Options{})
	h2.SimulateDeviceLost("watchdog timeout")
	if gotLost.Type != DeviceLost || !errors.Is(gotLost.Err, ErrDeviceLost) || !errors.Is(h2.err, ErrDeviceLost) {
		t.Fatalf("SimulateDeviceLost: event=%+v err=%v", gotLost, h2.err)
	}

	var f Frame
	if f.SkippedPresent() {
		t.Fatal("fresh Frame reported SkippedPresent")
	}
	f.SkipPresent()
	if !f.SkippedPresent() {
		t.Fatal("SkipPresent did not mark Frame")
	}
}

// Scene deactivation (UIScene.willDeactivateNotification) delivers Deactivated
// and synchronously draws one immediate frame before returning so a privacy
// cover is presented before the OS app-switcher snapshot, then delivers
// Activated on return.
func TestIOSBridgeDeactivatedDrawsImmediateFrameBeforeReturning(t *testing.T) {
	b := newIOSBridge()
	b.attachLayer(0xBEEF, 1032, 1376, 2, 32, 0, 20, 0)

	var events []EventType
	framesAfterDeactivate := 0
	sawDeactivated := false

	h := newHost(App{
		Event: func(e Event) {
			events = append(events, e.Type)
			if e.Type == Deactivated {
				sawDeactivated = true
			}
		},
	}, Options{})

	_ = b.beginRun("Privacy")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = b.markReady()
		var local []iosEvent
		for {
			var (
				doFrame bool
				frameAt time.Duration
				vp      Viewport
				ins     Insets
				ok      bool
			)
			local, doFrame, frameAt, vp, ins, ok = b.nextBatch(local[:0], &h.done)
			if !ok {
				return
			}
			for i := range local {
				switch local[i].kind {
				case iosEvDeactivated:
					h.deactivated(local[i].at)
				case iosEvActivated:
					h.activated()
				}
			}
			if doFrame {
				_, _, _ = h.begin(frameAt, vp, ins)
				if sawDeactivated {
					framesAfterDeactivate++
				}
				b.finishFrame(true)
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !b.isReady() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	// setActive(false) must deliver Deactivated AND complete 1 frame before returning!
	b.setActive(false, 0.5)
	if framesAfterDeactivate != 1 {
		t.Fatalf("frames drawn synchronously during setActive(false) = %d, want 1", framesAfterDeactivate)
	}
	b.setActive(true, 1.0)
	// Tick once to flush Activated event batch.
	_ = b.tick(1.016)

	h.Stop()
	b.mu.Lock()
	b.cond.Broadcast()
	b.mu.Unlock()
	<-done
	b.endRun()

	hasDeact, hasAct := false, false
	for _, et := range events {
		if et == Deactivated {
			hasDeact = true
		}
		if et == Activated {
			hasAct = true
		}
	}
	if !hasDeact || !hasAct {
		t.Fatalf("lifecycle events = %v, want both Deactivated and Activated", events)
	}
}
