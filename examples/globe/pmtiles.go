// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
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
// PMTiles v3 archives (trying finer orthoimagery archives ahead of coarser base
// archives on SurfaceLayer, and masking opaque white/light-gray WMS/WMTS nodata
// border sheets on ortho tiles to transparent alpha).
type multiArchiveSource struct {
	ortho   []*pmtilesArchive
	surface []*pmtilesArchive
	lights  []*pmtilesArchive
	remote  bool
}

func (m *multiArchiveSource) MaxZoom() int {
	maxZ := 0
	for _, a := range m.ortho {
		if int(a.hdr.MaxZoom) > maxZ {
			maxZ = int(a.hdr.MaxZoom)
		}
	}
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
	if layer == nt3dglobe.SurfaceLayer {
		for _, arc := range m.ortho {
			data, err := arc.Tile(ctx, z, x, y)
			if err == nil {
				masked, merr := maskOrthoNodata(data)
				if merr == nil {
					return masked, nil
				}
				if errors.Is(merr, nt3dglobe.ErrNoTile) {
					continue
				}
				return nil, merr
			}
			if errors.Is(err, nt3dglobe.ErrNoTile) {
				continue
			}
			return nil, err
		}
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
	for _, a := range m.ortho {
		if err := a.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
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

// maskOrthoNodata detects border-connected uniform white or light-gray nodata
// fill sheets in opaque JPEG/WebP orthoimagery tiles (such as state-clipped WMS
// #FFFFFF or coastal WMTS #EAEAEA fill), returning nt3dglobe.ErrNoTile when the
// entire tile is blank fill and converting partial border sheets to feathered
// transparent PNG so nt3dglobe composites them over the coarser base map.
func maskOrthoNodata(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nt3dglobe.ErrNoTile
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 8 || cfg.Height < 8 || cfg.Width > 2048 || cfg.Height > 2048 {
		return raw, nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw, nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), src, b.Min, draw.Src)

	// If the tile already carries explicit alpha transparency, leave it as-is.
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 3; x < len(row); x += 4 {
			if row[x] < 255 {
				return raw, nil
			}
		}
	}

	const cell = 4
	gw := (w + cell - 1) / cell
	gh := (h + cell - 1) / cell
	flatBlank := make([]bool, gw*gh)

	for cy := range gh {
		y0 := cy * cell
		y1 := min(h, y0+cell)
		for cx := range gw {
			x0 := cx * cell
			x1 := min(w, x0+cell)
			minR, minG, minB := uint8(255), uint8(255), uint8(255)
			maxR, maxG, maxB := uint8(0), uint8(0), uint8(0)
			ok := true
			for py := y0; py < y1 && ok; py++ {
				for px := x0; px < x1; px++ {
					o := py*img.Stride + px*4
					r, g, bl := img.Pix[o], img.Pix[o+1], img.Pix[o+2]
					lo := min(r, min(g, bl))
					hi := max(r, max(g, bl))
					if lo < 224 || hi-lo > 10 {
						ok = false
						break
					}
					minR, maxR = min(minR, r), max(maxR, r)
					minG, maxG = min(minG, g), max(maxG, g)
					minB, maxB = min(minB, bl), max(maxB, bl)
				}
			}
			if ok && maxR-minR <= 6 && maxG-minG <= 6 && maxB-minB <= 6 {
				flatBlank[cy*gw+cx] = true
			}
		}
	}

	// Flood-fill 4-connected flatBlank components touching the outer tile border.
	visited := make([]bool, gw*gh)
	nodataCell := make([]bool, gw*gh)
	var queue, comp []int
	totalNodataCells := 0

	for cy := range gh {
		for cx := range gw {
			if cx != 0 && cx != gw-1 && cy != 0 && cy != gh-1 {
				continue
			}
			start := cy*gw + cx
			if !flatBlank[start] || visited[start] {
				continue
			}
			visited[start] = true
			queue = append(queue[:0], start)
			comp = append(comp[:0], start)
			for len(queue) > 0 {
				cur := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				qx, qy := cur%gw, cur/gw
				for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					nx, ny := qx+d[0], qy+d[1]
					if nx < 0 || nx >= gw || ny < 0 || ny >= gh {
						continue
					}
					ni := ny*gw + nx
					if flatBlank[ni] && !visited[ni] {
						visited[ni] = true
						queue = append(queue, ni)
						comp = append(comp, ni)
					}
				}
			}
			// Require >= 3 connected 4x4 cells (>= 48 px of completely flat
			// textureless fill touching the border) so small bright features
			// are preserved while narrow coastal inlets are still masked.
			if len(comp) >= 3 {
				for _, idx := range comp {
					nodataCell[idx] = true
				}
				totalNodataCells += len(comp)
			}
		}
	}

	if totalNodataCells == 0 {
		return raw, nil
	}
	if totalNodataCells >= gw*gh-1 {
		return nil, nt3dglobe.ErrNoTile
	}

	nodataPx := make([]bool, w*h)
	nodataCount := 0
	for py := range h {
		cy := py / cell
		for px := range w {
			if nodataCell[cy*gw+(px/cell)] {
				nodataPx[py*w+px] = true
				nodataCount++
			}
		}
	}

	// Swallow diagonal staircase teeth (up to 16 px of connected flat white/gray
	// pixels touching the 4x4 nodata sheet) plus 3 px of JPEG DCT ringing halo.
	expandWhite := func(steps int, minLo, maxSpan uint8) {
		for range steps {
			var next []int
			for py := range h {
				for px := range w {
					idx := py*w + px
					if nodataPx[idx] {
						continue
					}
					o := py*img.Stride + px*4
					r, g, bl := img.Pix[o], img.Pix[o+1], img.Pix[o+2]
					lo := min(r, min(g, bl))
					hi := max(r, max(g, bl))
					if lo < minLo || hi-lo > maxSpan {
						continue
					}
					if (px > 0 && nodataPx[idx-1]) ||
						(px+1 < w && nodataPx[idx+1]) ||
						(py > 0 && nodataPx[idx-w]) ||
						(py+1 < h && nodataPx[idx+w]) {
						next = append(next, idx)
					}
				}
			}
			if len(next) == 0 {
				break
			}
			for _, idx := range next {
				nodataPx[idx] = true
				nodataCount++
			}
		}
	}
	expandWhite(16, 232, 8)
	expandWhite(3, 208, 16)
	if nodataCount >= w*h-16 {
		return nil, nt3dglobe.ErrNoTile
	}

	// Compute Manhattan distance inward from nodataPx (capped at featherPx = 12)
	// so valid pixels within 12 px of the nodata boundary ramp smoothly 0 -> 255,
	// and propagate dark/colored interior RGB outward across any remaining white
	// edge fringe so zero white halo bleeds into the feather.
	const featherPx = 12
	dist := make([]uint8, w*h)
	var bfs []int
	for i, nd := range nodataPx {
		if nd {
			dist[i] = 0
			bfs = append(bfs, i)
		} else {
			dist[i] = 255
		}
	}
	for head := 0; head < len(bfs); head++ {
		cur := bfs[head]
		cd := dist[cur]
		if cd >= featherPx {
			continue
		}
		px, py := cur%w, cur/w
		for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			nx, ny := px+d[0], py+d[1]
			if nx < 0 || nx >= w || ny < 0 || ny >= h {
				continue
			}
			ni := ny*w + nx
			if dist[ni] > cd+1 {
				dist[ni] = cd + 1
				bfs = append(bfs, ni)
			}
		}
	}

	// De-fringe bright neutral pixels inside the 5-pixel transition zone by
	// borrowing RGB from adjacent darker valid pixels.
	for range 5 {
		for py := range h {
			for px := range w {
				idx := py*w + px
				if dist[idx] == 0 || dist[idx] > 5 {
					continue
				}
				o := py*img.Stride + px*4
				r, g, bl := img.Pix[o], img.Pix[o+1], img.Pix[o+2]
				if min(r, min(g, bl)) < 190 {
					continue
				}
				var sr, sg, sb, cnt int
				for dy := -1; dy <= 1; dy++ {
					ny := py + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := px + dx
						if nx < 0 || nx >= w {
							continue
						}
						ni := ny*w + nx
						if dist[ni] > dist[idx] {
							no := ny*img.Stride + nx*4
							sr += int(img.Pix[no])
							sg += int(img.Pix[no+1])
							sb += int(img.Pix[no+2])
							cnt++
						}
					}
				}
				if cnt > 0 {
					img.Pix[o] = uint8(sr / cnt)
					img.Pix[o+1] = uint8(sg / cnt)
					img.Pix[o+2] = uint8(sb / cnt)
				}
			}
		}
	}

	for py := range h {
		for px := range w {
			d := dist[py*w+px]
			o := py*img.Stride + px*4
			switch {
			case d == 0:
				img.Pix[o+3] = 0
			case d >= featherPx:
				img.Pix[o+3] = 255
			default:
				t := float64(d) / float64(featherPx)
				s := t * t * (3.0 - 2.0*t)
				img.Pix[o+3] = uint8(math.Round(s * 255.0))
			}
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return raw, nil
	}
	return out.Bytes(), nil
}
