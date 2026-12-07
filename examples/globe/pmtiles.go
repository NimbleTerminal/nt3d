// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"

	nt3dglobe "nimbleterminal.dev/nt3d/globe"
)

const (
	pmtilesHeaderSize   = 127
	pmtilesCompUnknown  = 0
	pmtilesCompNone     = 1
	pmtilesCompGzip     = 2
	maxPMTilesDirBytes  = 16 << 20 // 16 MiB directory decompression limit
	maxPMTilesTileBytes = 8 << 20  // 8 MiB single-tile decompression limit
	maxCachedLeafDirs   = 64
)

type pmtilesHeader struct {
	Version             uint8
	RootOffset          uint64
	RootLength          uint64
	LeafOffset          uint64
	LeafLength          uint64
	TileDataOffset      uint64
	TileDataLength      uint64
	InternalCompression uint8
	TileCompression     uint8
	TileType            uint8
	MinZoom, MaxZoom    uint8
}

type pmtilesEntry struct {
	TileID    uint64
	Offset    uint64
	Length    uint32
	RunLength uint32
}

type pmtilesArchive struct {
	r      io.ReaderAt
	size   int64
	closer io.Closer
	hdr    pmtilesHeader
	root   []pmtilesEntry

	mu        sync.Mutex
	leafCache map[uint64][]pmtilesEntry
	leafOrder []uint64
}

func openPMTilesReaderAt(r io.ReaderAt, size int64, closer io.Closer) (*pmtilesArchive, error) {
	if r == nil {
		return nil, errors.New("pmtiles: nil reader")
	}
	var hdrBuf [pmtilesHeaderSize]byte
	if _, err := r.ReadAt(hdrBuf[:], 0); err != nil {
		return nil, fmt.Errorf("pmtiles: read header: %w", err)
	}
	hdr, err := parsePMTilesHeader(hdrBuf[:])
	if err != nil {
		return nil, err
	}
	a := &pmtilesArchive{
		r:         r,
		size:      size,
		closer:    closer,
		hdr:       hdr,
		leafCache: make(map[uint64][]pmtilesEntry),
	}
	root, err := a.readDirectory(hdr.RootOffset, hdr.RootLength)
	if err != nil {
		return nil, err
	}
	a.root = root
	return a, nil
}

func parsePMTilesHeader(b []byte) (pmtilesHeader, error) {
	if len(b) < pmtilesHeaderSize || string(b[:7]) != "PMTiles" {
		return pmtilesHeader{}, errors.New("pmtiles: not a PMTiles archive")
	}
	if b[7] != 3 {
		return pmtilesHeader{}, fmt.Errorf("pmtiles: unsupported version %d (want 3)", b[7])
	}
	u64 := func(off int) uint64 { return binary.LittleEndian.Uint64(b[off:]) }
	return pmtilesHeader{
		Version:             b[7],
		RootOffset:          u64(8),
		RootLength:          u64(16),
		LeafOffset:          u64(40),
		LeafLength:          u64(48),
		TileDataOffset:      u64(56),
		TileDataLength:      u64(64),
		InternalCompression: b[97],
		TileCompression:     b[98],
		TileType:            b[99],
		MinZoom:             b[100],
		MaxZoom:             b[101],
	}, nil
}

func (a *pmtilesArchive) Close() error {
	if a == nil || a.closer == nil {
		return nil
	}
	return a.closer.Close()
}

func (a *pmtilesArchive) readSection(offset, length uint64, maxBytes int) ([]byte, error) {
	if length == 0 {
		return nil, nil
	}
	if length > uint64(maxBytes) || offset > math.MaxInt64-length {
		return nil, fmt.Errorf("pmtiles: section length %d exceeds limit %d", length, maxBytes)
	}
	if a.size > 0 && int64(offset+length) > a.size {
		return nil, errors.New("pmtiles: section extends past archive end")
	}
	buf := make([]byte, int(length))
	n, err := a.r.ReadAt(buf, int64(offset))
	if err != nil && !(errors.Is(err, io.EOF) && n == len(buf)) {
		return nil, err
	}
	if n != len(buf) {
		return nil, io.ErrUnexpectedEOF
	}
	return buf, nil
}

func (a *pmtilesArchive) readDirectory(offset, length uint64) ([]pmtilesEntry, error) {
	raw, err := a.readSection(offset, length, maxPMTilesDirBytes)
	if err != nil {
		return nil, fmt.Errorf("pmtiles: read directory: %w", err)
	}
	plain, err := decompressPMTiles(raw, a.hdr.InternalCompression, maxPMTilesDirBytes)
	if err != nil {
		return nil, err
	}
	return decodePMTilesDirectory(plain)
}

func (a *pmtilesArchive) getLeafDirectory(relOffset uint64, length uint32) ([]pmtilesEntry, error) {
	a.mu.Lock()
	if dir, ok := a.leafCache[relOffset]; ok {
		a.mu.Unlock()
		return dir, nil
	}
	a.mu.Unlock()

	if a.hdr.LeafOffset > math.MaxUint64-relOffset {
		return nil, errors.New("pmtiles: leaf offset overflow")
	}
	dir, err := a.readDirectory(a.hdr.LeafOffset+relOffset, uint64(length))
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if _, exists := a.leafCache[relOffset]; !exists {
		if len(a.leafOrder) >= maxCachedLeafDirs {
			evict := a.leafOrder[0]
			a.leafOrder = a.leafOrder[1:]
			delete(a.leafCache, evict)
		}
		a.leafCache[relOffset] = dir
		a.leafOrder = append(a.leafOrder, relOffset)
	}
	a.mu.Unlock()
	return dir, nil
}

// Tile looks up Web Mercator tile (z, x, y) and returns its uncompressed bytes
// or nt3dglobe.ErrNoTile when absent.
func (a *pmtilesArchive) Tile(ctx context.Context, z, x, y int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if z < 0 || z > 26 || x < 0 || y < 0 || x >= (1<<z) || y >= (1<<z) {
		return nil, nt3dglobe.ErrNoTile
	}
	if uint8(z) < a.hdr.MinZoom || (a.hdr.MaxZoom > 0 && uint8(z) > a.hdr.MaxZoom) {
		return nil, nt3dglobe.ErrNoTile
	}
	targetID := zxyToHilbertID(uint8(z), uint32(x), uint32(y))

	dir := a.root
	for depth := 0; depth < 6; depth++ {
		if len(dir) == 0 {
			return nil, nt3dglobe.ErrNoTile
		}
		// Largest entry with TileID <= targetID.
		idx := sort.Search(len(dir), func(i int) bool { return dir[i].TileID > targetID }) - 1
		if idx < 0 {
			return nil, nt3dglobe.ErrNoTile
		}
		e := dir[idx]
		if e.RunLength > 0 {
			if targetID-e.TileID >= uint64(e.RunLength) {
				return nil, nt3dglobe.ErrNoTile
			}
			if a.hdr.TileDataOffset > math.MaxUint64-e.Offset {
				return nil, errors.New("pmtiles: tile data offset overflow")
			}
			raw, err := a.readSection(a.hdr.TileDataOffset+e.Offset, uint64(e.Length), maxPMTilesTileBytes)
			if err != nil {
				return nil, err
			}
			return decompressPMTiles(raw, a.hdr.TileCompression, maxPMTilesTileBytes)
		}
		// RunLength == 0: follow leaf directory pointer.
		nextDir, err := a.getLeafDirectory(e.Offset, e.Length)
		if err != nil {
			return nil, err
		}
		dir = nextDir
	}
	return nil, errors.New("pmtiles: directory depth exceeded")
}

func decodePMTilesDirectory(data []byte) ([]pmtilesEntry, error) {
	rd := bytes.NewReader(data)
	n, err := binary.ReadUvarint(rd)
	if err != nil {
		return nil, fmt.Errorf("pmtiles: directory count: %w", err)
	}
	if n > uint64(rd.Len())/4 {
		return nil, fmt.Errorf("pmtiles: invalid directory entry count %d", n)
	}
	entries := make([]pmtilesEntry, n)
	var lastID uint64
	for i := range entries {
		delta, err := binary.ReadUvarint(rd)
		if err != nil {
			return nil, err
		}
		if delta > math.MaxUint64-lastID {
			return nil, errors.New("pmtiles: tile ID overflow")
		}
		lastID += delta
		entries[i].TileID = lastID
	}
	for i := range entries {
		rl, err := binary.ReadUvarint(rd)
		if err != nil || rl > math.MaxUint32 {
			return nil, errors.New("pmtiles: invalid run length")
		}
		entries[i].RunLength = uint32(rl)
	}
	for i := range entries {
		ln, err := binary.ReadUvarint(rd)
		if err != nil || ln > math.MaxUint32 {
			return nil, errors.New("pmtiles: invalid tile length")
		}
		entries[i].Length = uint32(ln)
	}
	for i := range entries {
		off, err := binary.ReadUvarint(rd)
		if err != nil {
			return nil, err
		}
		if off == 0 && i > 0 {
			prev := entries[i-1]
			if prev.Offset > math.MaxUint64-uint64(prev.Length) {
				return nil, errors.New("pmtiles: offset overflow")
			}
			entries[i].Offset = prev.Offset + uint64(prev.Length)
		} else {
			if off == 0 {
				return nil, errors.New("pmtiles: zero initial offset")
			}
			entries[i].Offset = off - 1
		}
	}
	return entries, nil
}

func decompressPMTiles(data []byte, comp uint8, limit int) ([]byte, error) {
	switch comp {
	case pmtilesCompNone, pmtilesCompUnknown:
		if len(data) > limit {
			return nil, errors.New("pmtiles: uncompressed block exceeds limit")
		}
		return data, nil
	case pmtilesCompGzip:
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("pmtiles: gzip: %w", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
		if err != nil {
			return nil, fmt.Errorf("pmtiles: gzip read: %w", err)
		}
		if len(out) > limit {
			return nil, errors.New("pmtiles: gzip block exceeds limit")
		}
		return out, nil
	default:
		return nil, fmt.Errorf("pmtiles: unsupported compression %d", comp)
	}
}

func zxyToHilbertID(z uint8, x, y uint32) uint64 {
	var acc uint64
	for t := uint8(0); t < z; t++ {
		acc += uint64(1) << (2 * t)
	}
	n := uint64(1) << z
	tx, ty := uint64(x), uint64(y)
	var d uint64
	for s := n / 2; s > 0; s /= 2 {
		var rx, ry uint64
		if tx&s > 0 {
			rx = 1
		}
		if ty&s > 0 {
			ry = 1
		}
		d += s * s * ((3 * rx) ^ ry)
		if ry == 0 {
			if rx == 1 {
				tx = n - 1 - tx
				ty = n - 1 - ty
			}
			tx, ty = ty, tx
		}
	}
	return acc + d
}

// multiArchiveSource implements nt3dglobe.Source across ordered slices of
// PMTiles v3 archives (trying finer/orthoimagery archives ahead of coarser base
// archives on SurfaceLayer).
type multiArchiveSource struct {
	surface []*pmtilesArchive
	lights  []*pmtilesArchive
	remote  bool
}

func (m *multiArchiveSource) MaxZoom() int {
	maxZ := 0
	for _, a := range m.surface {
		if int(a.hdr.MaxZoom) > maxZ {
			maxZ = int(a.hdr.MaxZoom)
		}
	}
	for _, a := range m.lights {
		if int(a.hdr.MaxZoom) > maxZ {
			maxZ = int(a.hdr.MaxZoom)
		}
	}
	if maxZ <= 0 {
		return 17
	}
	return maxZ
}

func (m *multiArchiveSource) Tile(ctx context.Context, layer nt3dglobe.Layer, z, x, y int) ([]byte, error) {
	if m == nil {
		return nil, nt3dglobe.ErrNoTile
	}
	list := m.surface
	if layer == nt3dglobe.LightsLayer {
		list = m.lights
	}
	for _, arc := range list {
		data, err := arc.Tile(ctx, z, x, y)
		if err == nil {
			return data, nil
		}
		if errors.Is(err, nt3dglobe.ErrNoTile) {
			continue
		}
		return nil, err
	}
	return nil, nt3dglobe.ErrNoTile
}

func (m *multiArchiveSource) Close() error {
	if m == nil {
		return nil
	}
	var firstErr error
	for _, a := range m.surface {
		if err := a.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, a := range m.lights {
		if err := a.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
