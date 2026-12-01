// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"runtime"
	"testing"
	"time"
)

// The many-batch scene builds distinct textured meshes with 1,400 triangles
// apiece, so 450 batches total 630,000 triangles and stay separate draws.
func TestBatchSceneHoldsDistinctTexturedMeshes(t *testing.T) {
	w := newWorld()
	if err := w.setBatches(12); err != nil {
		t.Fatal(err)
	}
	if w.batches != 12 || w.triangles != 12*trianglesPerBatch {
		t.Fatalf("got %d batches and %d triangles, want 12 and %d", w.batches, w.triangles, 12*trianglesPerBatch)
	}
	frame, err := w.scene.Frame(w.flight.camera(), 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) != 12 {
		t.Fatalf("frame holds %d draws, want 12", len(frame.Draws))
	}
	tris := 0
	for i, d := range frame.Draws {
		if d.Shared != 0 {
			t.Fatalf("draw %d is shared (%d); batches would collapse", i, d.Shared)
		}
		if d.Geometry.Material == nil || d.Geometry.Material.Texture == nil {
			t.Fatalf("draw %d lacks a textured material", i)
		}
		if err := d.Geometry.Validate(); err != nil {
			t.Fatalf("draw %d invalid: %v", i, err)
		}
		wb := d.Geometry.Bounds.Transformed(d.World)
		if frame.Matrix.Outside(wb.Min, wb.Max, 0, 0) {
			t.Fatalf("draw %d lies outside the flight camera's view volume", i)
		}
		tris += len(d.Geometry.Indices) / 3
		if i > 0 && &d.Geometry.Vertices[0] == &frame.Draws[i-1].Geometry.Vertices[0] {
			t.Fatalf("draws %d and %d share vertex storage", i-1, i)
		}
	}
	if tris != 12*trianglesPerBatch {
		t.Fatalf("frame draws %d triangles, want %d", tris, 12*trianglesPerBatch)
	}
	if defaultBatches*trianglesPerBatch != 630_000 {
		t.Fatalf("defaultBatches (%d) * trianglesPerBatch (%d) = %d, want 630000",
			defaultBatches, trianglesPerBatch, defaultBatches*trianglesPerBatch)
	}
}

// Replacing a slice of tiles swaps their geometries in place without changing
// the draw count, and clearing the world removes every draw from the frame.
func TestWorldReplacesBatchSliceAndClears(t *testing.T) {
	w := newWorld()
	if err := w.setBatches(6); err != nil {
		t.Fatal(err)
	}
	before, err := w.scene.Frame(w.flight.camera(), 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	rev0 := before.Draws[1].Revision
	tiles := makeBatchChunk(2, 100)
	if err := w.replaceBatchSlice(1, tiles); err != nil {
		t.Fatal(err)
	}
	after, err := w.scene.Frame(w.flight.camera(), 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Draws) != 6 {
		t.Fatalf("after replacement %d draws, want 6", len(after.Draws))
	}
	if after.Draws[1].Revision == rev0 || after.Draws[2].Revision == before.Draws[2].Revision {
		t.Fatal("replaced batch nodes kept their old geometry revision")
	}
	if err := w.clear(); err != nil {
		t.Fatal(err)
	}
	empty, err := w.scene.Frame(w.flight.camera(), 320, 240)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Draws) != 0 {
		t.Fatalf("cleared world still holds %d draws", len(empty.Draws))
	}
}

// A run records the mean frame-build and GPU-encode CPU times of its counted
// frames, ignoring work done while settling.
func TestRunSplitsFrameAndEncodeWork(t *testing.T) {
	r := newRun(batchBenchPlan(defaultBatches))
	s, ok := r.begin()
	if !ok || s.batches != defaultBatches || s.scale != 1 {
		t.Fatalf("first batch step = %+v, %v", s, ok)
	}
	// Settling work must not enter the averages.
	r.recordWork(50*time.Millisecond, 80*time.Millisecond)
	if r.frame(settle) != nil {
		t.Fatal("ended while settling")
	}
	var done *result
	for done == nil {
		r.recordWork(2*time.Millisecond, 3*time.Millisecond)
		done = r.frame(10 * time.Millisecond)
	}
	if done.FrameMs < 1.9 || done.FrameMs > 2.1 || done.EncodeMs < 2.9 || done.EncodeMs > 3.1 {
		t.Fatalf("got frameMs=%v encodeMs=%v, want 2 and 3", done.FrameMs, done.EncodeMs)
	}
}

func TestPhysFootprintReportsPositiveMegabytesOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		t.Skip("Mach task_vm_info is Darwin-only")
	}
	if mb := physFootprintMB(); mb <= 0.5 || mb > 100_000 {
		t.Fatalf("physFootprintMB() = %v MB", mb)
	}
}
