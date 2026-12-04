// Copyright (c) 2026 Neomantra Corp.

//go:build webgpu

package nt3d

import (
	"image/color"
	"testing"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// GPUSession.Encode and RequestPick honor FrameInto pruning and Frame.DrawOrder
// without moving elements of Frame.Draws, matching software rendering.
func TestGPUFrameIntoAndDrawOrderMatchSoftware(t *testing.T) {
	_, _, dev := newTestHostDevice(t)
	session, err := NewGPUSession(dev)
	check(t, err)
	defer session.Close()

	s := NewScene()
	s.SetLook(Look{Background: color.RGBA{R: 12, G: 14, B: 18, A: 255}})
	redSphere, err := BuildSphere(Sphere{Radius: 0.7, Segments: 24, Rings: 12, Color: color.RGBA{R: 255, G: 0, B: 0, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)
	blueSphere, err := BuildSphere(Sphere{Radius: 0.7, Segments: 24, Rings: 12, Color: color.RGBA{R: 0, G: 0, B: 255, A: 255}, Material: &Material{Shading: ShadeUnlit}})
	check(t, err)

	redID, err := s.SetGeometry("red", redSphere)
	check(t, err)
	blueID, err := s.SetGeometry("blue", blueSphere)
	check(t, err)
	hidID, err := s.SetGeometry("hidden", redSphere)
	check(t, err)
	check(t, s.SetVisible(hidID, false))

	const w, h = 64, 64
	const format = gputypes.TextureFormatRGBA8Unorm
	texTarget, viewTarget := createHostTarget(t, dev, w, h, format)
	target := GPUTarget{Color: viewTarget, Format: format, Width: w, Height: h}

	cam := DefaultCamera()
	f, err := s.StillFrameInto(nil, cam, w, h, FrameOptions{SkipHidden: true, SkipCulled: true})
	check(t, err)
	if len(f.Draws) != 2 || f.Draws[0].Node != redID || f.Draws[1].Node != blueID {
		t.Fatalf("Draws = %d", len(f.Draws))
	}

	// Reorder in-place so red (index 0) draws after blue (index 1).
	f.DrawOrder = []int32{1, 0}

	ticket, err := session.RequestPick(target, w/2, h/2)
	check(t, err)
	enc, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	check(t, session.Encode(f, enc, target))
	cb, err := enc.Finish()
	check(t, err)
	_, err = dev.Queue().Submit(cb)
	check(t, err)
	check(t, session.MarkSubmitted())
	dev.Poll(wgpu.PollWait)
	dev.FreeCommandBuffer(cb)

	got := readHostTarget(t, dev, texTarget, w, h, format, f.Linear)
	want := softwareRender(f)
	if !closeRGB(at(got, w/2, h/2), at(want, w/2, h/2), 2) {
		t.Fatalf("center GPU pixel = %v, want %v", at(got, w/2, h/2), at(want, w/2, h/2))
	}

	hits := session.PollPick()
	if len(hits) != 1 || hits[0].Ticket != ticket || !hits[0].Hit || hits[0].Node != redID {
		t.Fatalf("PollPick = %+v; want red node %d", hits, redID)
	}

	// Invalid DrawOrder must fail GPUSession.Encode before touching the encoder.
	bad := f
	bad.DrawOrder = []int32{0, 0}
	encBad, err := dev.CreateCommandEncoder(nil)
	check(t, err)
	defer encBad.DiscardEncoding()
	if err := session.Encode(bad, encBad, target); err == nil {
		t.Fatal("GPUSession.Encode accepted duplicate DrawOrder")
	}

	// GPUSession.LastFrameStats reports the exact FrameStats of the last encoded frame.
	if gotStats, wantStats := session.LastFrameStats(), f.Stats(); gotStats != wantStats {
		t.Fatalf("LastFrameStats() = %+v, want %+v", gotStats, wantStats)
	}
}
