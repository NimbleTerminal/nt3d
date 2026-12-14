// Copyright (c) 2026 Neomantra Corp.

package nt3dglobe

import (
	"context"
	"errors"
	"image"
	"math"
	"sort"
	"sync"

	"nimbleterminal.dev/nt3d"
)

var srgbToLinLUT [256]float32

func init() {
	for i := range 256 {
		srgbToLinLUT[i] = srgbByteToLinear(uint8(i))
	}
}

func linToSRGBByte(x float32) uint8 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 255
	}
	var s float64
	if x <= 0.0031308 {
		s = float64(x) * 12.92
	} else {
		s = 1.055*math.Pow(float64(x), 1.0/2.4) - 0.055
	}
	return uint8(min(255.0, max(0.0, s*255.0+0.5)))
}

var neighborOffsets = [8][2]int{
	{-1, 0},  // bit 0: West
	{+1, 0},  // bit 1: East
	{0, -1},  // bit 2: North
	{0, +1},  // bit 3: South
	{-1, -1}, // bit 4: NW
	{+1, -1}, // bit 5: NE
	{-1, +1}, // bit 6: SW
	{+1, +1}, // bit 7: SE
}

type tileKey struct {
	Layer Layer
	Coord Coord
}

type tileEntry struct {
	key       tileKey
	tex       *nt3d.Texture
	cpu       *image.NRGBA // retained on SurfaceLayer entries for descendant alpha/feather compositing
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
// lookups, optional background fetching, frame-budgeted decoding, surface alpha
// and sparse-border feather compositing, and LRU memory eviction of zoom levels
// the camera has left.
type tileCache struct {
	src                Source
	maxZoom            int
	maxDecodesPerFrame int
	maxTileBytes       int64
	hasLights          bool
	overviewCPU        *image.NRGBA
	edgeFeather        float64

	epoch     uint64
	totalByte int64
	peakByte  int64

	resident       map[tileKey]*tileEntry
	knownPresent   map[tileKey]struct{}
	missing        map[tileKey]struct{}
	failed         map[tileKey]int // transient failure count (capped at 3)
	rawReady       map[tileKey][]byte
	budgetBytes    map[tileKey]int64 // measured GPU byte cost of tiles rejected by full budget
	layerTileBytes [2]int64          // smallest observed GPU byte cost per Layer (0 until first decode)

	// Optional background fetch workers (when Workers > 0).
	workers  int
	ctx      context.Context
	cancel   context.CancelFunc
	reqCh    chan tileKey
	resCh    chan rawTileResult
	inFlight map[tileKey]struct{}
	wg       sync.WaitGroup
}

func newTileCache(src Source, maxZoom, maxDecodes int, maxBytes int64, workers int, hasLights bool, overviewCPU *image.NRGBA, edgeFeather float64) *tileCache {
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
		overviewCPU:        overviewCPU,
		edgeFeather:        edgeFeather,
		resident:           make(map[tileKey]*tileEntry),
		knownPresent:       make(map[tileKey]struct{}),
		missing:            make(map[tileKey]struct{}),
		failed:             make(map[tileKey]int),
		rawReady:           make(map[tileKey][]byte),
		budgetBytes:        make(map[tileKey]int64),
	}
	if src != nil && workers > 0 {
		c.workers = workers
		c.ctx, c.cancel = context.WithCancel(context.Background())
		c.reqCh = make(chan tileKey, 512)
		c.resCh = make(chan rawTileResult, 512)
		c.inFlight = make(map[tileKey]struct{})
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
	clear(c.rawReady)
	clear(c.budgetBytes)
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

	// 1. Drain completed async fetches into rawReady / knownPresent / missing.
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
				c.knownPresent[res.key] = struct{}{}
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

	// Drop any prefetched neighbor bytes that are not actively wanted, keeping
	// only their compact presence record in knownPresent.
	for k := range c.rawReady {
		if _, wanted := wantDist[k]; !wanted {
			delete(c.rawReady, k)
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

	availBytes := max(0, c.maxTileBytes-c.activeBytes())
	queuedAvail := availBytes
	if c.workers > 0 {
		for k := range c.inFlight {
			if _, wanted := wantDist[k]; wanted {
				queuedAvail -= c.tileCostEstimate(k)
			}
		}
		for k := range c.rawReady {
			if _, wanted := wantDist[k]; wanted {
				queuedAvail -= c.tileCostEstimate(k)
			}
		}
	}

	maxProbes := max(64, c.maxDecodesPerFrame*32)
	probes := 0

	for _, req := range reqs {
		key := req.key
		if c.workers > 0 {
			raw, ready := c.rawReady[key]
			if !ready {
				if !c.fitsBudget(key, availBytes) || !c.fitsBudget(key, queuedAvail) {
					continue
				}
				if c.enqueueAsync(key) {
					queuedAvail -= c.tileCostEstimate(key)
				}
				if c.edgeFeather > 0 && key.Layer == SurfaceLayer && key.Coord.Z > 0 {
					c.enqueueUnknownNeighborsAsync(key.Coord)
				}
				continue
			}
			if !c.fitsBudget(key, availBytes) {
				continue
			}
			if key.Layer == SurfaceLayer && key.Coord.Z > 0 {
				if !c.ancestorsSettled(key) {
					continue
				}
				if c.edgeFeather > 0 && !c.neighborsSettledAsync(key.Coord) {
					continue
				}
			}
			if decodes >= c.maxDecodesPerFrame {
				continue
			}
			var mask uint8
			if c.edgeFeather > 0 && key.Layer == SurfaceLayer && key.Coord.Z > 0 {
				mask = c.knownNeighborMissingMask(key.Coord)
			}
			stored, budgetBlocked := c.decodeAndStore(key, raw, mask, session)
			if budgetBlocked {
				availBytes = max(0, c.maxTileBytes-c.activeBytes())
				continue
			}
			delete(c.rawReady, key)
			if stored {
				decodes++
				availBytes = max(0, c.maxTileBytes-c.activeBytes())
			}
			continue
		}

		// Synchronous mode (Workers == 0): fetch and decode up to maxDecodesPerFrame.
		if decodes >= c.maxDecodesPerFrame || probes >= maxProbes {
			break
		}
		if !c.fitsBudget(key, availBytes) {
			continue
		}
		if key.Layer == SurfaceLayer && key.Coord.Z > 0 && !c.ancestorsSettled(key) {
			continue
		}
		raw, hadReady := c.rawReady[key]
		if hadReady {
			delete(c.rawReady, key)
		} else {
			probes++
			var err error
			raw, err = c.src.Tile(context.Background(), key.Layer, key.Coord.Z, key.Coord.X, key.Coord.Y)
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
			c.knownPresent[key] = struct{}{}
		}

		var mask uint8
		if c.edgeFeather > 0 && key.Layer == SurfaceLayer && key.Coord.Z > 0 {
			mask = c.probeNeighborMissingMaskSync(key.Coord, wantDist)
		}
		stored, budgetBlocked := c.decodeAndStore(key, raw, mask, session)
		if budgetBlocked {
			c.rawReady[key] = raw
			availBytes = max(0, c.maxTileBytes-c.activeBytes())
			continue
		}
		if stored {
			decodes++
			availBytes = max(0, c.maxTileBytes-c.activeBytes())
		}
	}

	// Prune any neighbor raw bytes not in wantDist.
	for k := range c.rawReady {
		if _, wanted := wantDist[k]; !wanted {
			delete(c.rawReady, k)
		}
	}

	// Re-mark active working set (now including newly decoded tiles, dropping
	// any ancestors superseded this frame) and enforce budget.
	c.epoch++
	c.markUsed(leaves)
	c.evict(session)
	availBytes = max(0, c.maxTileBytes-c.activeBytes())

	// Recompute remaining pending wanted tiles that can fit within the budget.
	for _, req := range reqs {
		k := req.key
		if _, ok := c.resident[k]; ok {
			continue
		}
		if _, miss := c.missing[k]; miss {
			continue
		}
		if !c.fitsBudget(k, availBytes) {
			continue
		}
		pending++
	}
	if len(c.inFlight) > pending {
		pending = len(c.inFlight)
	}
	return decodes, pending
}

func (c *tileCache) enqueueAsync(key tileKey) bool {
	if _, ok := c.resident[key]; ok {
		return false
	}
	if _, miss := c.missing[key]; miss {
		return false
	}
	if _, ready := c.rawReady[key]; ready {
		return false
	}
	if _, busy := c.inFlight[key]; busy {
		return false
	}
	select {
	case c.reqCh <- key:
		c.inFlight[key] = struct{}{}
		return true
	default:
		return false
	}
}

func (c *tileCache) ancestorsSettled(key tileKey) bool {
	for az := key.Coord.Z - 1; az >= 0; az-- {
		ak := tileKey{Layer: key.Layer, Coord: key.Coord.Ancestor(az)}
		if _, ok := c.resident[ak]; ok {
			return true
		}
		if _, miss := c.missing[ak]; miss {
			continue
		}
		return false
	}
	return true
}

func (c *tileCache) enqueueUnknownNeighborsAsync(coord Coord) {
	n := 1 << coord.Z
	for _, d := range neighborOffsets {
		ny := coord.Y + d[1]
		if ny < 0 || ny >= n {
			continue
		}
		nx := ((coord.X+d[0])%n + n) % n
		nk := tileKey{Layer: SurfaceLayer, Coord: Coord{Z: coord.Z, X: nx, Y: ny}}
		if _, pres := c.knownPresent[nk]; pres {
			continue
		}
		c.enqueueAsync(nk)
	}
}

func (c *tileCache) neighborsSettledAsync(coord Coord) bool {
	n := 1 << coord.Z
	allKnown := true
	for _, d := range neighborOffsets {
		ny := coord.Y + d[1]
		if ny < 0 || ny >= n {
			continue
		}
		nx := ((coord.X+d[0])%n + n) % n
		nk := tileKey{Layer: SurfaceLayer, Coord: Coord{Z: coord.Z, X: nx, Y: ny}}
		if _, pres := c.knownPresent[nk]; pres {
			continue
		}
		if _, res := c.resident[nk]; res {
			continue
		}
		if _, miss := c.missing[nk]; miss {
			continue
		}
		c.enqueueAsync(nk)
		allKnown = false
	}
	return allKnown
}

func (c *tileCache) knownNeighborMissingMask(coord Coord) uint8 {
	n := 1 << coord.Z
	var mask uint8
	for bit, d := range neighborOffsets {
		ny := coord.Y + d[1]
		if ny < 0 || ny >= n {
			continue
		}
		nx := ((coord.X+d[0])%n + n) % n
		nk := tileKey{Layer: SurfaceLayer, Coord: Coord{Z: coord.Z, X: nx, Y: ny}}
		if _, miss := c.missing[nk]; miss {
			mask |= 1 << bit
		}
	}
	return mask
}

func (c *tileCache) probeNeighborMissingMaskSync(coord Coord, wantDist map[tileKey]float64) uint8 {
	n := 1 << coord.Z
	var mask uint8
	for bit, d := range neighborOffsets {
		ny := coord.Y + d[1]
		if ny < 0 || ny >= n {
			continue
		}
		nx := ((coord.X+d[0])%n + n) % n
		nk := tileKey{Layer: SurfaceLayer, Coord: Coord{Z: coord.Z, X: nx, Y: ny}}
		if _, pres := c.knownPresent[nk]; pres {
			continue
		}
		if _, res := c.resident[nk]; res {
			continue
		}
		if _, miss := c.missing[nk]; miss {
			mask |= 1 << bit
			continue
		}
		raw, err := c.src.Tile(context.Background(), SurfaceLayer, nk.Coord.Z, nk.Coord.X, nk.Coord.Y)
		if errors.Is(err, ErrNoTile) || (err == nil && len(raw) == 0) {
			c.missing[nk] = struct{}{}
			mask |= 1 << bit
			continue
		}
		if err != nil {
			continue
		}
		c.knownPresent[nk] = struct{}{}
		if _, wanted := wantDist[nk]; wanted {
			c.rawReady[nk] = raw
		}
	}
	return mask
}

func (c *tileCache) recordLayerTileBytes(layer Layer, bytes int64) {
	if bytes <= 0 {
		return
	}
	idx := 0
	if layer == LightsLayer {
		idx = 1
	}
	if cur := c.layerTileBytes[idx]; cur == 0 || bytes < cur {
		c.layerTileBytes[idx] = bytes
	}
}

func (c *tileCache) tileCostEstimate(key tileKey) int64 {
	if need, ok := c.budgetBytes[key]; ok && need > 0 {
		return need
	}
	idx := 0
	if key.Layer == LightsLayer {
		idx = 1
	}
	if c.layerTileBytes[idx] > 0 {
		return c.layerTileBytes[idx]
	}
	return 0
}

func (c *tileCache) fitsBudget(key tileKey, availBytes int64) bool {
	if availBytes <= 0 {
		return false
	}
	if need, ok := c.budgetBytes[key]; ok && availBytes < need {
		return false
	}
	idx := 0
	if key.Layer == LightsLayer {
		idx = 1
	}
	if minLayer := c.layerTileBytes[idx]; minLayer > 0 && availBytes < minLayer {
		return false
	}
	return true
}

func (c *tileCache) activeBytes() int64 {
	var sum int64
	for _, e := range c.resident {
		if e.usedEpoch >= c.epoch {
			sum += e.gpuBytes
		}
	}
	return sum
}

func (c *tileCache) decodeAndStore(key tileKey, raw []byte, missingNeighbors uint8, session *nt3d.GPUSession) (stored, budgetBlocked bool) {
	img, err := decodeTileImage(raw)
	if err != nil {
		// Corrupted tile payload will never decode on retry.
		c.missing[key] = struct{}{}
		return false, false
	}
	if key.Layer == SurfaceLayer {
		img = c.compositeSurfaceTile(key.Coord, img, missingNeighbors)
	}
	b := img.Bounds()
	estBytes := estimateTextureGPUBytes(b.Dx(), b.Dy())
	c.recordLayerTileBytes(key.Layer, estBytes)
	if estBytes > c.maxTileBytes {
		c.missing[key] = struct{}{}
		return false, false
	}

	// Ensure space under maxTileBytes by evicting unused tiles before inserting.
	for c.totalByte+estBytes > c.maxTileBytes {
		if !c.evictOneUnused(session) {
			// Active working set fills the entire budget; skip finer additions.
			c.budgetBytes[key] = estBytes
			return false, true
		}
	}

	tex, err := nt3d.NewTextureWithOptions(img, nt3d.TextureOptions{GPUMipmaps: true})
	if err != nil {
		c.missing[key] = struct{}{}
		return false, false
	}
	if session != nil {
		if uploaded, upErr := session.UploadTexture(tex); upErr == nil && uploaded > 0 {
			estBytes = uploaded
			c.recordLayerTileBytes(key.Layer, estBytes)
			for c.totalByte+estBytes > c.maxTileBytes {
				if !c.evictOneUnused(session) {
					session.ReleaseTexture(tex)
					c.budgetBytes[key] = estBytes
					return false, true
				}
			}
		}
	}

	delete(c.budgetBytes, key)
	var keepCPU *image.NRGBA
	if key.Layer == SurfaceLayer {
		keepCPU = img
	}
	c.resident[key] = &tileEntry{
		key:       key,
		tex:       tex,
		cpu:       keepCPU,
		gpuBytes:  estBytes,
		usedEpoch: c.epoch,
	}
	c.totalByte += estBytes
	if c.totalByte > c.peakByte {
		c.peakByte = c.totalByte
	}
	return true, false
}

func imageIsFullyOpaque(img *image.NRGBA) bool {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 3; x < len(row); x += 4 {
			if row[x] != 255 {
				return false
			}
		}
	}
	return true
}

// sparseEdgeWeight computes the continuous [0, 1] smoothstep blend weight from
// a pixel's local [0, 1]^2 tile UV to the union of absent 8-neighbors in
// missingMask across feather width feather in (0, 1].
func sparseEdgeWeight(u, v float64, missingMask uint8, feather float64) float64 {
	d := feather
	if missingMask&(1<<0) != 0 && u < d {
		d = u
	}
	if missingMask&(1<<1) != 0 && 1.0-u < d {
		d = 1.0 - u
	}
	if missingMask&(1<<2) != 0 && v < d {
		d = v
	}
	if missingMask&(1<<3) != 0 && 1.0-v < d {
		d = 1.0 - v
	}
	if missingMask&(1<<4) != 0 {
		if h := math.Hypot(u, v); h < d {
			d = h
		}
	}
	if missingMask&(1<<5) != 0 {
		if h := math.Hypot(1.0-u, v); h < d {
			d = h
		}
	}
	if missingMask&(1<<6) != 0 {
		if h := math.Hypot(u, 1.0-v); h < d {
			d = h
		}
	}
	if missingMask&(1<<7) != 0 {
		if h := math.Hypot(1.0-u, 1.0-v); h < d {
			d = h
		}
	}
	if d >= feather {
		return 1.0
	}
	t := max(0.0, min(1.0, d/feather))
	return t * t * (3.0 - 2.0*t)
}

func sampleNRGBALinearClamped(src *image.NRGBA, u, v float64) (r, g, b float32) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	fx := max(0.0, min(float64(w-1), u*float64(w)-0.5))
	fy := max(0.0, min(float64(h-1), v*float64(h)-0.5))
	x0 := int(fx)
	y0 := int(fy)
	x1 := min(w-1, x0+1)
	y1 := min(h-1, y0+1)
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))

	read := func(x, y int) (float32, float32, float32) {
		o := y*src.Stride + x*4
		return srgbToLinLUT[src.Pix[o]], srgbToLinLUT[src.Pix[o+1]], srgbToLinLUT[src.Pix[o+2]]
	}
	r00, g00, b00 := read(x0, y0)
	r10, g10, b10 := read(x1, y0)
	r01, g01, b01 := read(x0, y1)
	r11, g11, b11 := read(x1, y1)

	r0 := r00 + (r10-r00)*tx
	g0 := g00 + (g10-g00)*tx
	b0 := b00 + (b10-b00)*tx
	r1 := r01 + (r11-r01)*tx
	g1 := g01 + (g11-g01)*tx
	b1 := b01 + (b11-b01)*tx
	return r0 + (r1-r0)*ty, g0 + (g1-g0)*ty, b0 + (b1-b0)*ty
}

func sampleNRGBALinearEquirect(src *image.NRGBA, uEq, vEq float64) (r, g, b float32) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	// Wrap horizontally across +-180 deg, clamp vertically at +-90 deg poles.
	uWrap := uEq - math.Floor(uEq)
	fx := uWrap*float64(w) - 0.5
	x0Floor := math.Floor(fx)
	tx := float32(fx - x0Floor)
	x0 := ((int(x0Floor) % w) + w) % w
	x1 := (x0 + 1) % w

	fy := max(0.0, min(float64(h-1), vEq*float64(h)-0.5))
	y0 := int(fy)
	y1 := min(h-1, y0+1)
	ty := float32(fy - float64(y0))

	read := func(x, y int) (float32, float32, float32) {
		o := y*src.Stride + x*4
		return srgbToLinLUT[src.Pix[o]], srgbToLinLUT[src.Pix[o+1]], srgbToLinLUT[src.Pix[o+2]]
	}
	r00, g00, b00 := read(x0, y0)
	r10, g10, b10 := read(x1, y0)
	r01, g01, b01 := read(x0, y1)
	r11, g11, b11 := read(x1, y1)

	r0 := r00 + (r10-r00)*tx
	g0 := g00 + (g10-g00)*tx
	b0 := b00 + (b10-b00)*tx
	r1 := r01 + (r11-r01)*tx
	g1 := g01 + (g11-g01)*tx
	b1 := b01 + (b11-b01)*tx
	return r0 + (r1-r0)*ty, g0 + (g1-g0)*ty, b0 + (b1-b0)*ty
}

func (c *tileCache) compositeSurfaceTile(coord Coord, img *image.NRGBA, missingMask uint8) *image.NRGBA {
	hasAlpha := !imageIsFullyOpaque(img)
	needFeather := c.edgeFeather > 0 && coord.Z > 0 && missingMask != 0
	if !hasAlpha && !needFeather {
		return img
	}

	var ancEntry *tileEntry
	var ancUV nt3d.UVStyle
	for az := coord.Z - 1; az >= 0; az-- {
		anc := coord.Ancestor(az)
		if e, ok := c.resident[tileKey{Layer: SurfaceLayer, Coord: anc}]; ok && e.cpu != nil {
			ancEntry = e
			ancUV = AncestorUV(coord, anc)
			break
		}
	}
	if ancEntry == nil && c.overviewCPU == nil {
		return img
	}

	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	invW := 1.0 / float64(w)
	invH := 1.0 / float64(h)
	invN := 1.0 / math.Ldexp(1.0, coord.Z)

	for py := range h {
		v := (float64(py) + 0.5) * invH
		var vEq float64
		if ancEntry == nil {
			yMerc := (float64(coord.Y) + v) * invN
			vEq = (90.0 - MercatorYToLat(yMerc)) / 180.0
		}
		srcRow := img.Pix[py*img.Stride : py*img.Stride+w*4]
		dstRow := out.Pix[py*out.Stride : py*out.Stride+w*4]
		for px := range w {
			u := (float64(px) + 0.5) * invW
			fgA := float64(srcRow[px*4+3]) * (1.0 / 255.0)
			if needFeather {
				fgA *= sparseEdgeWeight(u, v, missingMask, c.edgeFeather)
			}
			if fgA >= 1.0-1.0/512.0 {
				dstRow[px*4] = srcRow[px*4]
				dstRow[px*4+1] = srcRow[px*4+1]
				dstRow[px*4+2] = srcRow[px*4+2]
				dstRow[px*4+3] = 255
				continue
			}

			var bgR, bgG, bgB float32
			if ancEntry != nil {
				uAnc := u*float64(ancUV.ScaleU) + float64(ancUV.OffsetU)
				vAnc := v*float64(ancUV.ScaleV) + float64(ancUV.OffsetV)
				bgR, bgG, bgB = sampleNRGBALinearClamped(ancEntry.cpu, uAnc, vAnc)
			} else {
				uEq := (float64(coord.X) + u) * invN
				bgR, bgG, bgB = sampleNRGBALinearEquirect(c.overviewCPU, uEq, vEq)
			}

			if fgA <= 1.0/512.0 {
				dstRow[px*4] = linToSRGBByte(bgR)
				dstRow[px*4+1] = linToSRGBByte(bgG)
				dstRow[px*4+2] = linToSRGBByte(bgB)
				dstRow[px*4+3] = 255
				continue
			}

			a32 := float32(fgA)
			invA := 1.0 - a32
			fgR := srgbToLinLUT[srcRow[px*4]]
			fgG := srgbToLinLUT[srcRow[px*4+1]]
			fgB := srgbToLinLUT[srcRow[px*4+2]]
			dstRow[px*4] = linToSRGBByte(fgR*a32 + bgR*invA)
			dstRow[px*4+1] = linToSRGBByte(fgG*a32 + bgG*invA)
			dstRow[px*4+2] = linToSRGBByte(fgB*a32 + bgB*invA)
			dstRow[px*4+3] = 255
		}
	}
	return out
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
