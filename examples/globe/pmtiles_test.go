// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	nt3dglobe "nimbleterminal.dev/nt3d/globe"
)

// Hilbert curve IDs round-trip across zoom levels, PMTiles v3 root and leaf
// directories decode uncompressed and gzipped tile runs, and multiArchiveSource
// chains high-zoom orthoimagery ahead of a base surface archive while serving
// night lights from the lights archive.
func TestPMTilesArchiveAndMultiArchiveSource(t *testing.T) {
	// 1. Hilbert ID spot checks against PMTiles v3 specification.
	if got := zxyToHilbertID(0, 0, 0); got != 0 {
		t.Fatalf("zxyToHilbertID(0,0,0) = %d, want 0", got)
	}
	if got := zxyToHilbertID(1, 0, 0); got != 1 {
		t.Fatalf("zxyToHilbertID(1,0,0) = %d, want 1", got)
	}
	if got := zxyToHilbertID(2, 0, 0); got != 5 {
		t.Fatalf("zxyToHilbertID(2,0,0) = %d, want 5", got)
	}

	// 2. Build two synthetic gzipped PMTiles v3 archives:
	//    - baseSurface: (z=2, x=1, y=1) -> "base-z2", (z=9, x=150, y=192) -> "base-z9"
	//    - orthoSurface: (z=9, x=150, y=192) -> "ortho-z9" (overrides base at z=9!)
	//    - lights: (z=2, x=1, y=1) -> "lights-z2"
	baseBytes := buildTestPMTilesV3(t, true, true, map[[3]int][]byte{
		{2, 1, 1}:     []byte("base-z2"),
		{9, 150, 192}: []byte("base-z9"),
	})
	orthoBytes := buildTestPMTilesV3(t, false, false, map[[3]int][]byte{
		{9, 150, 192}: []byte("ortho-z9"),
	})
	lightsBytes := buildTestPMTilesV3(t, true, false, map[[3]int][]byte{
		{2, 1, 1}: []byte("lights-z2"),
	})

	baseArc, err := openPMTilesReaderAt(bytes.NewReader(baseBytes), int64(len(baseBytes)), nil)
	if err != nil {
		t.Fatalf("open base: %v", err)
	}
	orthoArc, err := openPMTilesReaderAt(bytes.NewReader(orthoBytes), int64(len(orthoBytes)), nil)
	if err != nil {
		t.Fatalf("open ortho: %v", err)
	}
	lightsArc, err := openPMTilesReaderAt(bytes.NewReader(lightsBytes), int64(len(lightsBytes)), nil)
	if err != nil {
		t.Fatalf("open lights: %v", err)
	}

	src := &multiArchiveSource{
		surface: []*pmtilesArchive{orthoArc, baseArc},
		lights:  []*pmtilesArchive{lightsArc},
	}
	defer src.Close()

	ctx := context.Background()
	gotZ2, err := src.Tile(ctx, nt3dglobe.SurfaceLayer, 2, 1, 1)
	if err != nil || string(gotZ2) != "base-z2" {
		t.Fatalf("surface (2,1,1) = %q, %v; want base-z2", gotZ2, err)
	}
	gotZ9, err := src.Tile(ctx, nt3dglobe.SurfaceLayer, 9, 150, 192)
	if err != nil || string(gotZ9) != "ortho-z9" {
		t.Fatalf("surface (9,150,192) = %q, %v; want ortho-z9", gotZ9, err)
	}
	gotLights, err := src.Tile(ctx, nt3dglobe.LightsLayer, 2, 1, 1)
	if err != nil || string(gotLights) != "lights-z2" {
		t.Fatalf("lights (2,1,1) = %q, %v; want lights-z2", gotLights, err)
	}
	if _, err := src.Tile(ctx, nt3dglobe.SurfaceLayer, 5, 3, 4); !errors.Is(err, nt3dglobe.ErrNoTile) {
		t.Fatalf("missing tile err = %v, want ErrNoTile", err)
	}
}

// Untrusted PMTiles headers, directories, and payloads never panic.
func FuzzPMTiles(f *testing.F) {
	seed := buildTestPMTilesV3(f, true, true, map[[3]int][]byte{
		{0, 0, 0}: []byte("root"),
		{2, 1, 1}: []byte("leaf"),
	})
	f.Add([]byte(nil))
	f.Add([]byte("PMTiles\x03"))
	f.Add(seed)

	f.Fuzz(func(t *testing.T, data []byte) {
		arc, err := openPMTilesReaderAt(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			return
		}
		defer arc.Close()
		_, _ = arc.Tile(context.Background(), 0, 0, 0)
		_, _ = arc.Tile(context.Background(), 2, 1, 1)
	})
}

func buildTestPMTilesV3(tb testing.TB, gzipInternal, withLeaf bool, tiles map[[3]int][]byte) []byte {
	tb.Helper()
	type item struct {
		id   uint64
		data []byte
	}
	var items []item
	for k, v := range tiles {
		items = append(items, item{
			id:   zxyToHilbertID(uint8(k[0]), uint32(k[1]), uint32(k[2])),
			data: v,
		})
	}
	// Sort by TileID ascending.
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].id < items[i].id {
				items[i], items[j] = items[j], items[i]
			}
		}
	}

	maybeGzip := func(raw []byte) []byte {
		if !gzipInternal {
			return raw
		}
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		if _, err := zw.Write(raw); err != nil {
			tb.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			tb.Fatal(err)
		}
		return b.Bytes()
	}

	var tileData bytes.Buffer
	entries := make([]pmtilesEntry, len(items))
	for i, it := range items {
		payload := maybeGzip(it.data)
		entries[i] = pmtilesEntry{
			TileID:    it.id,
			Offset:    uint64(tileData.Len()),
			Length:    uint32(len(payload)),
			RunLength: 1,
		}
		tileData.Write(payload)
	}

	encodeDir := func(es []pmtilesEntry) []byte {
		var b bytes.Buffer
		var tmp [binary.MaxVarintLen64]byte
		putU := func(v uint64) {
			n := binary.PutUvarint(tmp[:], v)
			b.Write(tmp[:n])
		}
		putU(uint64(len(es)))
		var prev uint64
		for _, e := range es {
			putU(e.TileID - prev)
			prev = e.TileID
		}
		for _, e := range es {
			putU(uint64(e.RunLength))
		}
		for _, e := range es {
			putU(uint64(e.Length))
		}
		for i, e := range es {
			if i > 0 && e.Offset == es[i-1].Offset+uint64(es[i-1].Length) {
				putU(0)
			} else {
				putU(e.Offset + 1)
			}
		}
		return maybeGzip(b.Bytes())
	}

	var rootDir, leafDir []byte
	if withLeaf && len(entries) > 0 {
		leafDir = encodeDir(entries)
		rootDir = encodeDir([]pmtilesEntry{{
			TileID:    entries[0].TileID,
			Offset:    0,
			Length:    uint32(len(leafDir)),
			RunLength: 0, // leaf directory pointer!
		}})
	} else {
		rootDir = encodeDir(entries)
	}

	hdr := make([]byte, pmtilesHeaderSize)
	copy(hdr[:7], "PMTiles")
	hdr[7] = 3 // version 3
	rootOff := uint64(pmtilesHeaderSize)
	leafOff := rootOff + uint64(len(rootDir))
	dataOff := leafOff + uint64(len(leafDir))

	binary.LittleEndian.PutUint64(hdr[8:], rootOff)
	binary.LittleEndian.PutUint64(hdr[16:], uint64(len(rootDir)))
	binary.LittleEndian.PutUint64(hdr[40:], leafOff)
	binary.LittleEndian.PutUint64(hdr[48:], uint64(len(leafDir)))
	binary.LittleEndian.PutUint64(hdr[56:], dataOff)
	binary.LittleEndian.PutUint64(hdr[64:], uint64(tileData.Len()))
	hdr[96] = 1
	comp := uint8(pmtilesCompNone)
	if gzipInternal {
		comp = pmtilesCompGzip
	}
	hdr[97] = comp
	hdr[98] = comp
	hdr[99] = 2 // PNG
	hdr[100] = 0
	hdr[101] = 14

	var out bytes.Buffer
	out.Write(hdr)
	out.Write(rootDir)
	out.Write(leafDir)
	out.Write(tileData.Bytes())
	return out.Bytes()
}
