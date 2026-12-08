// Copyright (c) 2026 Neomantra Corp.

// Package nt3dglobe draws the WGS84 Earth in a scene from an equirectangular
// overview and an optional Web Mercator raster tile pyramid, with a day side,
// a night side with city lights, and a horizon atmosphere rim.
package nt3dglobe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"

	_ "golang.org/x/image/webp"

	"nimbleterminal.dev/nt3d"
	nt3dgeo "nimbleterminal.dev/nt3d/geo"
)

// MaxMercatorLat is the northern and southern latitude limit (in degrees) of
// square Web Mercator (EPSG:3857) tile pyramids: atan(sinh(pi)) * 180 / pi.
// Polar regions beyond +-MaxMercatorLat are covered by the globe's overview.
const MaxMercatorLat = 85.05112877980659

// maxTileSide bounds the width and height of any decoded raster tile so
// untrusted tile bytes cannot allocate unbounded image buffers.
const maxTileSide = 2048

// ErrNoTile reports that a Source has no raster tile at the requested
// (layer, z, x, y). The globe falls back to the finest available ancestor tile
// or to the overview without treating the missing coordinate as a failure.
var ErrNoTile = errors.New("nt3dglobe: tile not found")

// Layer identifies a raster tile layer on the globe.
type Layer uint8

const (
	// SurfaceLayer is the base surface color layer. Opaque tiles draw directly;
	// transparent or semi-transparent pixels (alpha < 255) composite over the
	// finest available coarser SurfaceLayer ancestor or Overview.
	SurfaceLayer Layer = iota
	// LightsLayer is the optional night-side city lights layer (straight alpha
	// RGBA; transparent where there are no lights).
	LightsLayer
)

func (l Layer) String() string {
	switch l {
	case SurfaceLayer:
		return "surface"
	case LightsLayer:
		return "lights"
	default:
		return fmt.Sprintf("layer(%d)", l)
	}
}

// Coord identifies a Web Mercator tile at zoom Z with column X (0..2^Z-1 from
// 180 W to 180 E) and row Y (0..2^Z-1 from +MaxMercatorLat to -MaxMercatorLat).
type Coord struct {
	Z, X, Y int
}

// Valid reports whether c names a tile inside a Web Mercator pyramid.
func (c Coord) Valid() bool {
	if c.Z < 0 || c.Z > maxQuadtreeZoom {
		return false
	}
	n := 1 << c.Z
	return c.X >= 0 && c.X < n && c.Y >= 0 && c.Y < n
}

// Ancestor returns c's ancestor tile at ancestorZoom (<= c.Z).
func (c Coord) Ancestor(ancestorZoom int) Coord {
	if ancestorZoom >= c.Z {
		return c
	}
	if ancestorZoom <= 0 {
		return Coord{Z: 0, X: 0, Y: 0}
	}
	shift := c.Z - ancestorZoom
	return Coord{Z: ancestorZoom, X: c.X >> shift, Y: c.Y >> shift}
}

// LonBounds returns c's west and east longitudes in degrees [-180, 180].
func (c Coord) LonBounds() (west, east float64) {
	inv := 360.0 / math.Ldexp(1, c.Z)
	return -180.0 + float64(c.X)*inv, -180.0 + float64(c.X+1)*inv
}

// LatBounds returns c's south and north latitudes in degrees [-MaxMercatorLat, +MaxMercatorLat].
func (c Coord) LatBounds() (south, north float64) {
	inv := 1.0 / math.Ldexp(1, c.Z)
	north = MercatorYToLat(float64(c.Y) * inv)
	south = MercatorYToLat(float64(c.Y+1) * inv)
	return south, north
}

// Source supplies encoded raster tiles (PNG, JPEG, or WebP) by layer and Web
// Mercator coordinate. Implementations must be safe to call from multiple
// goroutines and return ErrNoTile (or an error wrapping ErrNoTile) when no tile
// exists at (layer, z, x, y).
type Source interface {
	Tile(ctx context.Context, layer Layer, z, x, y int) ([]byte, error)
}

// SourceFunc adapts a function to Source.
type SourceFunc func(ctx context.Context, layer Layer, z, x, y int) ([]byte, error)

// Tile calls f.
func (f SourceFunc) Tile(ctx context.Context, layer Layer, z, x, y int) ([]byte, error) {
	return f(ctx, layer, z, x, y)
}

// LatToMercatorY maps a WGS84 latitude in degrees within [-MaxMercatorLat,
// +MaxMercatorLat] onto normalized Web Mercator Y in [0, 1] (0 at north, 1 at
// south). Values beyond +-MaxMercatorLat clamp to [0, 1].
func LatToMercatorY(latDeg float64) float64 {
	if latDeg >= MaxMercatorLat {
		return 0
	}
	if latDeg <= -MaxMercatorLat {
		return 1
	}
	if latDeg == 0 {
		return 0.5
	}
	s := math.Sin(latDeg * (math.Pi / 180.0))
	psi := 0.5 * math.Log((1.0+s)/(1.0-s))
	y := 0.5 - psi/(2.0*math.Pi)
	return max(0.0, min(1.0, y))
}

// MercatorYToLat maps normalized Web Mercator Y in [0, 1] (0 at north, 1 at
// south) back to WGS84 latitude in degrees [-MaxMercatorLat, +MaxMercatorLat].
func MercatorYToLat(y float64) float64 {
	if y <= 0 {
		return MaxMercatorLat
	}
	if y >= 1 {
		return -MaxMercatorLat
	}
	if y == 0.5 {
		return 0
	}
	psi := math.Pi * (1.0 - 2.0*y)
	return math.Atan(math.Sinh(psi)) * (180.0 / math.Pi)
}

// TileForGeodetic returns the Web Mercator tile containing g at zoom z, or
// false when z is out of range, g is invalid, or |g.Lat| > MaxMercatorLat.
func TileForGeodetic(g nt3dgeo.Geodetic, z int) (Coord, bool) {
	if z < 0 || z > maxQuadtreeZoom || g.Validate() != nil || math.Abs(g.Lat) > MaxMercatorLat {
		return Coord{}, false
	}
	n := 1 << z
	u := (g.Lon + 180.0) / 360.0
	v := LatToMercatorY(g.Lat)
	x := int(math.Floor(u * float64(n)))
	y := int(math.Floor(v * float64(n)))
	x = max(0, min(n-1, x))
	y = max(0, min(n-1, y))
	return Coord{Z: z, X: x, Y: y}, true
}

// AncestorUV returns the per-instance UVStyle mapping patch's [0, 1]x[0, 1]
// local Web Mercator coordinates onto ancestor's sub-rectangle. When
// ancestor.Z >= patch.Z, it returns the identity zero UVStyle.
func AncestorUV(patch, ancestor Coord) nt3d.UVStyle {
	dz := patch.Z - ancestor.Z
	if dz <= 0 {
		return nt3d.UVStyle{}
	}
	scale := float32(math.Ldexp(1.0, -dz))
	dx := patch.X - (ancestor.X << dz)
	dy := patch.Y - (ancestor.Y << dz)
	return nt3d.UVStyle{
		ScaleU:  scale,
		ScaleV:  scale,
		OffsetU: float32(dx) * scale,
		OffsetV: float32(dy) * scale,
	}
}

// decodeTileImage safely decodes PNG, JPEG, or WebP bytes into straight-alpha
// *image.NRGBA after checking dimensions against maxTileSide.
func decodeTileImage(data []byte) (*image.NRGBA, error) {
	if len(data) == 0 {
		return nil, errors.New("nt3dglobe: empty tile data")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("nt3dglobe: decode tile config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxTileSide || cfg.Height > maxTileSide {
		return nil, fmt.Errorf("nt3dglobe: tile dimensions %dx%d outside 1..%d", cfg.Width, cfg.Height, maxTileSide)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("nt3dglobe: decode tile image: %w", err)
	}
	if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) {
		return nrgba, nil
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst, nil
}

// overviewMapping holds horizontal UV remapping for an equirectangular overview
// padded with 1 wrapped border column on its left and right edges so a clamped
// sampler wraps seamlessly across +-180 degrees while clamping strictly at both
// poles (+90 and -90 degrees) across every mip level.
type overviewMapping struct {
	uOffset float32
	uScale  float32
}

func (m overviewMapping) mapU(uEq float64) float32 {
	return m.uOffset + float32(uEq)*m.uScale
}

func prepareOverviewTexture(src image.Image) (*nt3d.Texture, overviewMapping, *image.NRGBA, error) {
	if src == nil {
		return nil, overviewMapping{}, nil, errors.New("nt3dglobe: nil overview image")
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 2 || h < 1 || w > nt3d.MaxTextureSide || h > nt3d.MaxTextureSide {
		return nil, overviewMapping{}, nil, fmt.Errorf("nt3dglobe: overview dimensions %dx%d outside 2..%d", w, h, nt3d.MaxTextureSide)
	}
	srcNRGBA := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(srcNRGBA, srcNRGBA.Bounds(), src, b.Min, draw.Src)

	// Pad 1 wrapped column on left and right when width+2 fits in MaxTextureSide.
	if w+2 <= nt3d.MaxTextureSide {
		padded := image.NewNRGBA(image.Rect(0, 0, w+2, h))
		for y := range h {
			srcRow := srcNRGBA.Pix[y*srcNRGBA.Stride : y*srcNRGBA.Stride+w*4]
			dstRow := padded.Pix[y*padded.Stride : y*padded.Stride+(w+2)*4]
			copy(dstRow[0:4], srcRow[(w-1)*4:w*4])
			copy(dstRow[4:(w+1)*4], srcRow)
			copy(dstRow[(w+1)*4:(w+2)*4], srcRow[0:4])
		}
		tex, err := nt3d.NewTextureWithOptions(padded, nt3d.TextureOptions{GPUMipmaps: true})
		if err != nil {
			return nil, overviewMapping{}, nil, err
		}
		return tex, overviewMapping{
			uOffset: float32(1.0 / float64(w+2)),
			uScale:  float32(float64(w) / float64(w+2)),
		}, srcNRGBA, nil
	}

	tex, err := nt3d.NewTextureWithOptions(srcNRGBA, nt3d.TextureOptions{GPUMipmaps: true})
	if err != nil {
		return nil, overviewMapping{}, nil, err
	}
	return tex, overviewMapping{uOffset: 0, uScale: 1}, srcNRGBA, nil
}

// estimateTextureGPUBytes estimates RGBA8 GPU memory including a full mipmap chain (~4/3x).
func estimateTextureGPUBytes(w, h int) int64 {
	base := int64(w) * int64(h) * 4
	return base + base/3
}
