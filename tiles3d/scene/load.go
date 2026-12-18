// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3dscene

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/mesh"
	"nimbleterminal.dev/nt3d/mesh/gltf"
	"nimbleterminal.dev/nt3d/tiles3d"
)

// result is what a background load hands back to the scene's goroutine.
type result struct {
	t       *tile
	subtree *nt3dtiles3d.Subtree // a subtree load's
	models  []model
	nested  []nested
	bytes   int64
	err     error
	// transient says err is a failure to fetch that may pass, as against a
	// file that is not there or content that cannot be read.
	transient bool
	stopped   bool // the load was cancelled: nothing failed
	forTree   bool // it was a subtree load
}

// model is one decoded content, and the center its positions are relative
// to, in the tile's space.
type model struct {
	index      int
	asset      *nt3d.SceneAsset
	structural *nt3dmesh.StructuralMetadata
	center     nt3dmath.Vec3d
	// credits are the parts of the glTF's copyright.
	credits []string
}

// nested is a content that turned out to be a tileset.
type nested struct {
	tileset *nt3dtiles3d.Tileset
	uri     string
}

// loading_ is the tiles with a load in flight.
func (ts *Tileset) loading_() map[*tile]struct{} {
	if ts.inflight == nil {
		ts.inflight = map[*tile]struct{}{}
	}
	return ts.inflight
}

// start begins loading what t is missing: its subtree if it is an implicit
// tile that has none, and otherwise its contents.
func (ts *Tileset) start(t *tile) {
	ctx, stop := context.WithCancel(ts.ctx)
	t.stop = stop
	ts.loading++
	ts.loading_()[t] = struct{}{}
	forTree := t.implicit != nil && t.subtree == nil
	if forTree {
		t.subtreeState = loadingNow
	} else {
		t.state = loadingNow
	}
	// What the worker needs is copied out here: it must not read the tile,
	// which belongs to the scene's goroutine.
	uris := append([]string(nil), t.uris...)
	base := t.doc.uri
	implicit, coord := t.implicit, t.coord
	go func() {
		r := result{t: t, forTree: forTree}
		if forTree {
			r.subtree, r.err = ts.loadSubtree(ctx, base, implicit, coord)
		} else {
			r.models, r.nested, r.bytes, r.err = ts.loadContents(ctx, uris)
		}
		r.transient = transient(r.err)
		r.stopped = ctx.Err() != nil
		select {
		case ts.results <- r:
		case <-ts.ctx.Done():
		}
	}()
}

func (ts *Tileset) loadSubtree(ctx context.Context, base string, implicit *nt3dtiles3d.Implicit, root nt3dtiles3d.Coord) (*nt3dtiles3d.Subtree, error) {
	uri, err := nt3dtiles3d.Resolve(base, implicit.SubtreeURI(root))
	if err != nil {
		return nil, err
	}
	data, err := ts.fetch.Fetch(ctx, uri)
	if err != nil {
		return nil, &fetchError{err}
	}
	external := func(ref string) ([]byte, error) {
		buffer, err := nt3dtiles3d.Resolve(uri, ref)
		if err != nil {
			return nil, err
		}
		data, err := ts.fetch.Fetch(ctx, buffer)
		if err != nil {
			return nil, &fetchError{err}
		}
		return data, nil
	}
	return nt3dtiles3d.ParseSubtree(data, implicit, root, external, ts.o.Tiles)
}

// loadContents fetches and decodes a tile's contents. A content that fails
// does not lose the others; the first error is returned beside them.
func (ts *Tileset) loadContents(ctx context.Context, uris []string) (models []model, tilesets []nested, bytes int64, first error) {
	for i, uri := range uris {
		data, err := ts.fetch.Fetch(ctx, uri)
		if err != nil {
			err = &fetchError{err}
		} else {
			bytes += int64(len(data))
			var m *model
			var n *nested
			var beside int64
			m, n, beside, err = ts.decode(ctx, uri, data)
			bytes += beside
			if m != nil {
				m.index = i
				models = append(models, *m)
			} else if n != nil {
				tilesets = append(tilesets, *n)
			}
		}
		if err != nil && first == nil {
			first = fmt.Errorf("nt3dtiles3dscene: %s: %w", nt3dtiles3d.Redact(uri), err)
		}
	}
	return models, tilesets, bytes, first
}

// decode reads one content. beside is the bytes of the files a glTF names
// beside it, its buffers and images, which are part of what the tile holds.
func (ts *Tileset) decode(ctx context.Context, uri string, data []byte) (m *model, n *nested, beside int64, err error) {
	var center nt3dmath.Vec3d
	switch nt3dtiles3d.SniffContent(data) {
	case nt3dtiles3d.ContentTileset:
		parsed, err := nt3dtiles3d.ParseTileset(data, ts.o.Tiles)
		if err != nil {
			return nil, nil, 0, err
		}
		return nil, &nested{tileset: parsed, uri: uri}, 0, nil
	case nt3dtiles3d.ContentB3DM:
		if data, center, err = nt3dtiles3d.UnwrapB3DM(data); err != nil {
			return nil, nil, 0, err
		}
	case nt3dtiles3d.ContentGLB, nt3dtiles3d.ContentGLTF:
	default:
		return nil, nil, 0, errors.New("content is not glTF, b3dm, or a tileset")
	}
	var o nt3dmesh.Options
	if ts.o.Mesh != nil {
		o = *ts.o.Mesh
	}
	o.AssetOnly = true
	// A glTF's buffers and images are beside it. One that could not be
	// fetched fails the decode, as a failure to fetch.
	var unfetched error
	o.Open = func(name string) ([]byte, error) {
		side, err := nt3dtiles3d.Resolve(uri, name)
		if err != nil {
			return nil, err
		}
		file, err := ts.fetch.Fetch(ctx, side)
		if err != nil && unfetched == nil {
			unfetched = &fetchError{err}
		}
		beside += int64(len(file))
		return file, err
	}
	decoded, err := nt3dgltf.Decode(data, &o)
	if err != nil {
		if unfetched != nil {
			err = unfetched
		}
		return nil, nil, beside, err
	}
	if decoded.Asset == nil {
		return nil, nil, beside, errors.New("content has nothing to show")
	}
	// The glb's positions are relative to the b3dm's center and to the
	// model's own origin, both in the tile's Z-up space.
	return &model{asset: decoded.Asset, structural: decoded.Structural, center: center.Add(decoded.Origin), credits: nt3dtiles3d.SplitCredits(decoded.Copyright)}, nil, beside, nil
}

// apply brings a finished load into the scene. It runs on the scene's
// goroutine.
func (ts *Tileset) apply(r result) {
	t := r.t
	ts.loading--
	delete(ts.loading_(), t)
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	if ts.closed {
		return
	}
	fail := ts.fail
	if r.forTree {
		switch {
		case r.stopped:
			t.subtreeState = idle
		case r.err != nil:
			t.subtreeState = failedNow
			ts.failLoad(t, r.err, r.transient)
		default:
			t.clearFailures()
			ts.adopt(t, r.subtree)
		}
		return
	}
	if r.stopped {
		t.state = idle
		return
	}
	if len(r.models) == 0 && len(r.nested) == 0 {
		t.state = failedNow
		if r.err == nil {
			r.err = errors.New("nt3dtiles3dscene: tile has no content that could be read")
		}
		ts.failLoad(t, r.err, r.transient)
		return
	}
	// A transient failure of one content is retried like a failure of the
	// whole tile, and nothing is placed while a retry is still due: the
	// next success would otherwise place a second copy. When the retries
	// are spent, or the failure cannot pass, what arrived is placed and
	// the miss is counted once. A later success clears the attempt count.
	if r.err != nil && r.transient {
		ts.failLoad(t, r.err, true)
		if t.retriable {
			t.state = failedNow
			t.partial = true
			return
		}
	}
	t.stopRetrying()
	if r.err != nil && !r.transient {
		if t.attempts == 0 {
			fail(r.err)
			t.attempts = 1
		} else {
			ts.stats.LastError = r.err
		}
	}
	t.partial = r.err != nil
	// A tile evicted and loaded again already has its nested tilesets'
	// roots among its children.
	had := t.external
	for _, n := range r.nested {
		if had {
			break
		}
		if t.doc.depth+1 > ts.o.maxExternalDepth() {
			nestedErr := fmt.Errorf("nt3dtiles3dscene: %s: tilesets nest deeper than %d", nt3dtiles3d.Redact(n.uri), ts.o.maxExternalDepth())
			if t.attempts == 0 {
				fail(nestedErr)
				t.attempts = 1
			} else {
				ts.stats.LastError = nestedErr
			}
			continue
		}
		// The nested tileset's root continues this tile: in its space, and
		// refining as it does unless it says otherwise.
		ts.expand(t)
		doc := ts.newDocument(n.uri, n.tileset, t.doc.depth+1)
		t.children = append(t.children, ts.explicit(n.tileset.Root, t, doc, t.toECEF, t.refine, t.level+1))
		t.external = true
	}
	t.state = loadedNow
	if len(r.models) == 0 {
		if !t.external {
			// Its only content was a tileset nested too deep.
			t.state = failedNow
		} else if r.err == nil {
			t.clearFailures()
		}
		return
	}
	node, parts, features, splats, err := ts.place(t, r.models)
	if err != nil {
		if len(r.nested) == 0 {
			t.state = failedNow
		}
		placeErr := fmt.Errorf("nt3dtiles3dscene: %s: %w", nt3dtiles3d.Redact(t.uris[0]), err)
		if t.attempts == 0 {
			fail(placeErr)
			t.attempts = 1
		} else {
			ts.stats.LastError = placeErr
		}
		return
	}
	if r.err == nil {
		t.clearFailures()
	}
	t.node, t.visible = node, false
	t.contentCredits = nil
	for _, m := range r.models {
		t.contentCredits = appendCredits(t.contentCredits, m.credits)
		if len(t.contentCredits) > maxCredits {
			t.contentCredits = t.contentCredits[:maxCredits]
			break
		}
	}
	t.record = ts.describe(t, r.models, features, r.bytes, splats)
	// The record rides on the tile's node and on every node under it, so a
	// draw or a pick of any part of the tile says which tile it is.
	_ = ts.scene.SetNodeData(node, t.record)
	for _, part := range parts {
		_ = ts.scene.SetNodeData(part, t.record)
	}
	ts.loaded[t] = struct{}{}
	ts.resident += r.bytes
	if ts.o.OnTileLoaded != nil {
		ts.o.OnTileLoaded(t.record)
	}
}

// place adds a tile's models to the scene, hidden, each where its tile's
// transform puts it in the scene's frame, and counts their splats.
func (ts *Tileset) place(t *tile, models []model) (node nt3d.NodeID, parts []nt3d.NodeID, features *nt3dmesh.InstanceFeatures, splats int, err error) {
	// Every node of a scene needs a name of its own; the tileset's node and
	// a count give one. What a tile is rides on its record, not in its name.
	ts.serial++
	name := fmt.Sprintf("tileset %d tile %d", ts.group, ts.serial)
	if node, err = ts.scene.Add(ts.group, name); err != nil {
		return 0, nil, nil, 0, err
	}
	undo := func(err error) (nt3d.NodeID, []nt3d.NodeID, *nt3dmesh.InstanceFeatures, int, error) {
		_ = ts.scene.Remove(node)
		return 0, nil, nil, 0, err
	}
	if err := ts.scene.SetVisible(node, false); err != nil {
		return undo(err)
	}
	var bound []*nt3dmesh.InstanceFeatures
	for _, m := range models {
		// Tile space to Earth-centered meters, with the model's center
		// added while everything is still float64; then into the scene's
		// frame, split so that only the turn reaches float32.
		toECEF := t.toECEF.Mul(nt3dmath.TRSd(m.center, nt3dmath.Quatd{W: 1}, nt3dmath.Vec3d{X: 1, Y: 1, Z: 1}))
		origin, local, err := ts.placeInFrame(toECEF)
		if err != nil {
			return undo(err)
		}
		content, err := ts.scene.Add(node, fmt.Sprintf("%s content %d", name, len(parts)))
		if err == nil {
			err = ts.scene.SetTransform(content, local)
		}
		if err == nil {
			err = ts.scene.SetNodeOrigin(content, origin)
		}
		if err != nil {
			return undo(err)
		}
		instance, err := m.asset.Instantiate(ts.scene, content, fmt.Sprintf("%s model %d", name, len(parts)))
		if err != nil {
			return undo(err)
		}
		if bf := m.structural.BindInstance(instance); bf != nil {
			bound = append(bound, bf)
		}
		parts = append(append(parts, content), instance.Nodes...)
		for _, n := range m.asset.Nodes {
			if n.Geometry != nil && n.Geometry.PointStyle.Shape == nt3d.GaussianPoint {
				splats += len(n.Geometry.Points)
			}
		}
	}
	return node, parts, nt3dmesh.MergeInstanceFeatures(bound...), splats, nil
}

// placeInFrame splits toECEF, which carries a model into the tileset's
// space, into a node's origin and transform in the scene's frame: as the
// frame on the Earth places it, or, for a tileset drawn in its own
// coordinates, by those coordinates less the tileset's middle.
func (ts *Tileset) placeInFrame(toECEF nt3dmath.Mat4d) (origin [3]float64, local nt3dmath.Mat4, err error) {
	if !ts.local {
		return ts.o.Frame.Place(toECEF)
	}
	if !toECEF.IsFinite() || toECEF[3] != 0 || toECEF[7] != 0 || toECEF[11] != 0 || toECEF[15] != 1 {
		return origin, local, errors.New("nt3dtiles3dscene: transform must be finite and affine")
	}
	a := ts.fromECEF.Mul(toECEF)
	if !a.IsFinite() {
		return origin, local, errors.New("nt3dtiles3dscene: transform is too large to place")
	}
	origin = [3]float64{a[12], a[13], a[14]}
	a[12], a[13], a[14] = 0, 0, 0
	return origin, a.Mat4(), nil
}

// fetchError marks an error as a failure to fetch, as against one to read
// what was fetched.
type fetchError struct{ err error }

func (e *fetchError) Error() string { return e.err.Error() }
func (e *fetchError) Unwrap() error { return e.err }

// transient reports whether err is a failure to fetch that may pass if
// asked again: not a file that is not there, a response too large, or a
// status that says no, and not a failure to read what arrived.
func transient(err error) bool {
	var fetch *fetchError
	if err == nil || !errors.As(err, &fetch) {
		return false
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, nt3dtiles3d.ErrTooLarge) || errors.Is(err, context.Canceled) {
		return false
	}
	var status *nt3dtiles3d.StatusError
	if errors.As(err, &status) {
		return status.Code == 408 || status.Code == 425 || status.Code == 429 || status.Code >= 500
	}
	return true
}

// describe builds the record a tile's node carries.
func (ts *Tileset) describe(t *tile, models []model, features *nt3dmesh.InstanceFeatures, bytes int64, splats int) *Tile {
	record := &Tile{
		URIs:            append([]string(nil), t.uris...),
		Level:           t.level,
		Implicit:        t.implicit != nil,
		Coord:           t.coord,
		GeometricError:  t.geometricError,
		Credits:         tileCredits(t),
		TilesetMetadata: t.doc.metadata,
		Structural:      make([]*nt3dmesh.StructuralMetadata, len(t.uris)),
		features:        features,
		Bytes:           bytes,
		Splats:          splats,
		Node:            t.node,
	}
	for _, m := range models {
		if m.index >= 0 && m.index < len(record.Structural) {
			record.Structural[m.index] = m.structural
		}
	}
	if t.src != nil {
		record.Metadata = t.src.Metadata
	}
	// One entry a URI, nil where there is nothing to say: an implicit
	// tile's contents carry no metadata or group of their own here.
	record.Contents = make([]*nt3dtiles3d.Entity, len(t.uris))
	record.Groups = make([]*nt3dtiles3d.Entity, len(t.uris))
	for i, c := range t.content {
		record.Contents[i] = c.Metadata
		if c.Group >= 0 && c.Group < len(t.doc.groups) {
			record.Groups[i] = &t.doc.groups[c.Group]
		}
	}
	if t.subtree != nil {
		record.Subtree = t.subtree.Metadata
	}
	return record
}

// tileCredits is who a loaded tile is credited to: its content's copyright,
// or its tileset's when the content states none; then the tileset's
// attribution.
func tileCredits(t *tile) []string {
	own := t.contentCredits
	if len(own) == 0 {
		own = t.doc.copyright
	}
	return appendCredits(appendCredits(nil, own), t.doc.attribution)
}
