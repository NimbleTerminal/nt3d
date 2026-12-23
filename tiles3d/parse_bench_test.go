// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3d

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// Sinks keep each benchmark's last result alive, so a compiler that sees the
// result unused (TinyGo's LLVM) cannot drop the parse.
var (
	tilesetBenchSink *Tileset
	subtreeBenchSink *Subtree
)

// benchTileset is an explicit tileset of a quadtree seven levels deep,
// 5,461 tiles, each with a box, an error, a refinement, and one content, the
// shape of a photogrammetry city's tileset.json.
func benchTileset() (data []byte, tiles int) {
	var b strings.Builder
	b.WriteString(`{"asset":{"version":"1.1","generator":"nt3d benchmark"},"geometricError":4096,"root":`)
	var tile func(level, x, y int)
	tile = func(level, x, y int) {
		tiles++
		side := 4096 / float64(int(1)<<level)
		cx, cy := (float64(x)+.5)*side-2048, (float64(y)+.5)*side-2048
		fmt.Fprintf(&b, `{"boundingVolume":{"box":[%g,%g,%g,%g,0,0,0,%g,0,0,0,%g]},"geometricError":%g,"refine":"REPLACE","content":{"uri":"tiles/%d/%d/%d.glb"}`,
			cx, cy, 40.0, side/2, side/2, 40.0, side/16, level, x, y)
		if level < 6 {
			b.WriteString(`,"children":[`)
			for k := range 4 {
				if k > 0 {
					b.WriteByte(',')
				}
				tile(level+1, 2*x+(k&1), 2*y+(k>>1))
			}
			b.WriteByte(']')
		}
		b.WriteByte('}')
	}
	tile(0, 0, 0)
	b.WriteByte('}')
	return []byte(b.String()), tiles
}

// BenchmarkParseTileset measures ParseTileset on an explicit tileset.json of
// 5,461 tiles (about 0.8 MB): JSON decoding of the whole tree, then its
// checks and bounds.
func BenchmarkParseTileset(b *testing.B) {
	data, tiles := benchTileset()
	ts, err := ParseTileset(data, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		ts, err = ParseTileset(data, nil)
		if err != nil {
			b.Fatal(err)
		}
	}
	tilesetBenchSink = ts
	b.ReportMetric(float64(tiles), "tiles/op")
}

// BenchmarkParseSubtree measures ParseSubtree on a binary subtree of an
// octree eight levels deep (2,396,745 tiles, about 3 MB of bitstreams): tile,
// two contents', and child subtree availability, all random bits, read from
// the file's own buffer.
func BenchmarkParseSubtree(b *testing.B) {
	ts, err := ParseTileset([]byte(`{"asset":{"version":"1.1"},"geometricError":512,"root":{
		"boundingVolume":{"box":[0,0,0,1000,0,0,0,1000,0,0,0,1000]},"geometricError":256,"refine":"REPLACE",
		"contents":[{"uri":"content/{level}/{x}/{y}/{z}.glb"},{"uri":"splats/{level}/{x}/{y}/{z}.glb"}],
		"implicitTiling":{"subdivisionScheme":"OCTREE","subtreeLevels":8,"availableLevels":16,"subtrees":{"uri":"subtrees/{level}/{x}/{y}/{z}.subtree"}}}}`), nil)
	if err != nil {
		b.Fatal(err)
	}
	implicit := ts.Root.Implicit
	tiles, below := Octree.levelOffset(8), Octree.levelCount(8)
	r := rand.New(rand.NewPCG(7, 11))
	var buffer []byte
	var views []string
	for _, bits := range []int64{tiles, tiles, tiles, below} {
		start := len(buffer)
		for range (bits + 7) / 8 {
			buffer = append(buffer, byte(r.Uint32()))
		}
		views = append(views, fmt.Sprintf(`{"buffer":0,"byteOffset":%d,"byteLength":%d}`, start, len(buffer)-start))
		for len(buffer)%8 != 0 {
			buffer = append(buffer, 0)
		}
	}
	document := fmt.Sprintf(`{"buffers":[{"byteLength":%d}],"bufferViews":[%s],"tileAvailability":{"bitstream":0},`+
		`"contentAvailability":[{"bitstream":1},{"bitstream":2}],"childSubtreeAvailability":{"bitstream":3}}`,
		len(buffer), strings.Join(views, ","))
	data := subtreeFile(document, buffer)
	s, err := ParseSubtree(data, implicit, Coord{}, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		s, err = ParseSubtree(data, implicit, Coord{}, nil, nil)
		if err != nil {
			b.Fatal(err)
		}
	}
	subtreeBenchSink = s
	b.ReportMetric(float64(tiles), "tiles/op")
}
