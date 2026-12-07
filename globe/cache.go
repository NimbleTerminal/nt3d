// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"context"
	"errors"
	"sort"
	"sync"

	"nimbleterminal.dev/nt3d"
)

type tileKey struct {
	Layer Layer
	Coord Coord
}

type tileEntry struct {
	key       tileKey
	tex       *nt3d.Texture
	gpuBytes  int64
	usedEpoch uint64
}

type rawTileResult struct {
	key  tileKey
	data []byte
	err  error
}

type tileRequest struct {
	key   tileKey
	distM float64
}

// tileCache manages resident GPU/CPU tile textures, negative (ErrNoTile)
// lookups, optional background fetching, frame-budgeted decoding, and LRU
// memory eviction of zoom levels the camera has left.
type tileCache struct {
	src                Source
	maxZoom            int
	maxDecodesPerFrame int
	maxTileBytes       int64
	hasLights          bool

	epoch     uint64
	totalByte int64
	peakByte  int64

	resident map[tileKey]*tileEntry
	missing  map[tileKey]struct{}
	failed   map[tileKey]int // transient failure count (capped at 3)

	// Optional background fetch workers (when Workers > 0).
	workers  int
	ctx      context.Context
	cancel   context.CancelFunc
	reqCh    chan tileKey
	resCh    chan rawTileResult
	inFlight map[tileKey]struct{}
	rawReady map[tileKey][]byte
	wg       sync.WaitGroup
}

func newTileCache(src Source, maxZoom, maxDecodes int, maxBytes int64, workers int, hasLights bool) *tileCache {
	if maxZoom <= 0 {
		maxZoom = 17
	}
	if maxZoom > maxQuadtreeZoom {
		maxZoom = maxQuadtreeZoom
	}
	if maxDecodes <= 0 {
		maxDecodes = 2
	}
	if maxBytes <= 0 {
		maxBytes = 32 << 20 // 32 MiB default GPU tile budget
	}
	c := &tileCache{
		src:                src,
		maxZoom:            maxZoom,
		maxDecodesPerFrame: maxDecodes,
		maxTileBytes:       maxBytes,
		hasLights:          hasLights,
		resident:           make(map[tileKey]*tileEntry),
		missing:            make(map[tileKey]struct{}),
		failed:             make(map[tileKey]int),
	}
	if src != nil && workers > 0 {
		c.workers = workers
		c.ctx, c.cancel = context.WithCancel(context.Background())
		c.reqCh = make(chan tileKey, 256)
		c.resCh = make(chan rawTileResult, 256)
		c.inFlight = make(map[tileKey]struct{})
		c.rawReady = make(map[tileKey][]byte)
		for range workers {
			c.wg.Add(1)
			go c.workerLoop()
		}
	}
	return c
}

func (c *tileCache) workerLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case key, ok := <-c.reqCh:
			if !ok {
				return
			}
			data, err := c.src.Tile(c.ctx, key.Layer, key.Coord.Z, key.Coord.X, key.Coord.Y)
			select {
			case <-c.ctx.Done():
				return
			case c.resCh <- rawTileResult{key: key, data: data, err: err}:
			}
		}
	}
}

func (c *tileCache) close(session *nt3d.GPUSession) {
	if c.cancel != nil {
		c.cancel()
		c.wg.Wait()
	}
	if session != nil {
		for _, e := range c.resident {
			session.ReleaseTexture(e.tex)
		}
	}
	clear(c.resident)
	c.totalByte = 0
}

type resolvedLayer struct {
	hasTile bool
	coord   Coord
	tex     *nt3d.Texture
	uv      nt3d.UVStyle
}

// step advances one frame: drains background fetch results (if any), orders
// missing wanted tiles coarsest-first then nearest-first, decodes and uploads
// up to maxDecodesPerFrame tiles, marks all bound tiles as used in this epoch,
// and evicts departed tiles to keep totalByte <= maxTileBytes.
func (c *tileCache) step(leaves []quadLeaf, session *nt3d.GPUSession) (decodes, pending int) {
	c.epoch++
	if c.src == nil {
		return 0, 0
	}

	// 1. Drain completed async fetches into rawReady / missing.
	if c.workers > 0 {
	drainLoop:
		for {
			select {
			case res := <-c.resCh:
				delete(c.inFlight, res.key)
				if errors.Is(res.err, ErrNoTile) || (res.err == nil && len(res.data) == 0) {
					c.missing[res.key] = struct{}{}
					continue
				}
				if res.err != nil {
					c.failed[res.key]++
					if c.failed[res.key] >= 3 {
						c.missing[res.key] = struct{}{}
					}
					continue
				}
				c.rawReady[res.key] = res.data
			default:
				break drainLoop
			}
		}
	}

	// 2. Collect all missing ancestor-to-target tile keys needed by current leaves.
	wantDist := make(map[tileKey]float64, len(leaves)*4)
	layers := [2]Layer{SurfaceLayer, LightsLayer}
	layerCount := 1
	if c.hasLights {
		layerCount = 2
	}
	for _, lf := range leaves {
		targetZ := min(lf.Coord.Z, c.maxZoom)
		for li := range layerCount {
			layer := layers[li]
			// Walk from targetZ down to 0: once we hit a resident ancestor we
			// still want finer missing levels between that ancestor and targetZ,
			// and if nothing is resident yet we also want one coarse anchor
			// (e.g. z=2 or targetZ's ancestors) so coarse coverage arrives first.
			for z := targetZ; z >= 0; z-- {
				anc := lf.Coord.Ancestor(z)
				key := tileKey{Layer: layer, Coord: anc}
				if _, ok := c.resident[key]; ok {
					break
				}
				if _, miss := c.missing[key]; miss {
					continue
				}
				if prev, seen := wantDist[key]; !seen || lf.DistM < prev {
					wantDist[key] = lf.DistM
				}
			}
		}
	}

	if len(wantDist) == 0 {
		c.markUsed(leaves)
		c.evict(session)
		return 0, len(c.inFlight)
	}

	reqs := make([]tileRequest, 0, len(wantDist))
	for k, d := range wantDist {
		reqs = append(reqs, tileRequest{key: k, distM: d})
	}
	// Coarsest zoom first so broad fallback coverage arrives ahead of fine leaves;
	// within a zoom level, closest to camera first, SurfaceLayer before LightsLayer.
	sort.Slice(reqs, func(i, j int) bool {
		a, b := reqs[i], reqs[j]
		if a.key.Coord.Z != b.key.Coord.Z {
			return a.key.Coord.Z < b.key.Coord.Z
		}
		if a.distM != b.distM {
			return a.distM < b.distM
		}
		if a.key.Layer != b.key.Layer {
			return a.key.Layer < b.key.Layer
		}
		if a.key.Coord.Y != b.key.Coord.Y {
			return a.key.Coord.Y < b.key.Coord.Y
		}
		return a.key.Coord.X < b.key.Coord.X
	})

	// Pre-mark currently resident tiles that leaves will fall back to, and evict
	// departed levels first so fresh budget is open before decoding.
	c.markUsed(leaves)
	c.evict(session)

	maxProbes := max(64, c.maxDecodesPerFrame*32)
	probes := 0

	for _, req := range reqs {
		key := req.key
		if c.workers > 0 {
			raw, ready := c.rawReady[key]
			if !ready {
				if _, busy := c.inFlight[key]; !busy {
					select {
					case c.reqCh <- key:
						c.inFlight[key] = struct{}{}
					default:
					}
				}
				continue
			}
			if decodes >= c.maxDecodesPerFrame {
				continue
			}
			delete(c.rawReady, key)
			if c.decodeAndStore(key, raw, session) {
				decodes++
			}
			continue
		}

		// Synchronous mode (Workers == 0): fetch and decode up to maxDecodesPerFrame.
		if decodes >= c.maxDecodesPerFrame || probes >= maxProbes {
			break
		}
		probes++
		raw, err := c.src.Tile(context.Background(), key.Layer, key.Coord.Z, key.Coord.X, key.Coord.Y)
		if errors.Is(err, ErrNoTile) || (err == nil && len(raw) == 0) {
			c.missing[key] = struct{}{}
			continue
		}
		if err != nil {
			c.failed[key]++
			if c.failed[key] >= 3 {
				c.missing[key] = struct{}{}
			}
			continue
		}
		if c.decodeAndStore(key, raw, session) {
			decodes++
		}
	}

	// Re-mark active working set (now including newly decoded tiles) and enforce budget.
	c.markUsed(leaves)
	c.evict(session)

	// Recompute remaining pending wanted tiles.
	for _, req := range reqs {
		k := req.key
		if _, ok := c.resident[k]; ok {
			continue
		}
		if _, miss := c.missing[k]; miss {
			continue
		}
		pending++
	}
	return decodes, pending
}

func (c *tileCache) decodeAndStore(key tileKey, raw []byte, session *nt3d.GPUSession) bool {
	img, err := decodeTileImage(raw)
	if err != nil {
		// Corrupted tile payload will never decode on retry.
		c.missing[key] = struct{}{}
		return false
	}
	b := img.Bounds()
	estBytes := estimateTextureGPUBytes(b.Dx(), b.Dy())
	if estBytes > c.maxTileBytes {
		c.missing[key] = struct{}{}
		return false
	}

	// Ensure space under maxTileBytes by evicting unused tiles before inserting.
	for c.totalByte+estBytes > c.maxTileBytes {
		if !c.evictOneUnused(session) {
			// Active working set fills the entire budget; skip finer additions.
			return false
		}
	}

	tex, err := nt3d.NewTextureWithOptions(img, nt3d.TextureOptions{GPUMipmaps: true})
	if err != nil {
		c.missing[key] = struct{}{}
		return false
	}
	if session != nil {
		if uploaded, upErr := session.UploadTexture(tex); upErr == nil && uploaded > 0 {
			estBytes = uploaded
		}
	}

	c.resident[key] = &tileEntry{
		key:       key,
		tex:       tex,
		gpuBytes:  estBytes,
		usedEpoch: c.epoch,
	}
	c.totalByte += estBytes
	if c.totalByte > c.peakByte {
		c.peakByte = c.totalByte
	}
	return true
}

func (c *tileCache) resolve(layer Layer, patch Coord) resolvedLayer {
	startZ := min(patch.Z, c.maxZoom)
	for z := startZ; z >= 0; z-- {
		anc := patch.Ancestor(z)
		if e, ok := c.resident[tileKey{Layer: layer, Coord: anc}]; ok {
			e.usedEpoch = c.epoch
			return resolvedLayer{
				hasTile: true,
				coord:   anc,
				tex:     e.tex,
				uv:      AncestorUV(patch, anc),
			}
		}
	}
	return resolvedLayer{}
}

func (c *tileCache) markUsed(leaves []quadLeaf) {
	for _, lf := range leaves {
		c.resolve(SurfaceLayer, lf.Coord)
		if c.hasLights {
			c.resolve(LightsLayer, lf.Coord)
		}
	}
}

func (c *tileCache) evict(session *nt3d.GPUSession) {
	for c.totalByte > c.maxTileBytes {
		if !c.evictOneUnused(session) {
			break
		}
	}
}

func (c *tileCache) evictOneUnused(session *nt3d.GPUSession) bool {
	var victim *tileEntry
	for _, e := range c.resident {
		if e.usedEpoch >= c.epoch {
			continue
		}
		if victim == nil ||
			e.usedEpoch < victim.usedEpoch ||
			(e.usedEpoch == victim.usedEpoch && e.key.Coord.Z > victim.key.Coord.Z) {
			victim = e
		}
	}
	if victim == nil {
		return false
	}
	delete(c.resident, victim.key)
	c.totalByte -= victim.gpuBytes
	if c.totalByte < 0 {
		c.totalByte = 0
	}
	if session != nil {
		session.ReleaseTexture(victim.tex)
	}
	return true
}
