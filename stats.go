// Copyright (c) 2026 Neomantra Corp.

package nt3d

import "unsafe"

type statsBatchKey struct {
	geometry     geometryKey
	outline      OutlineStyle
	texture      *Texture
	normal       *Texture
	layers       *LayerTable
	displacement *VertexDisplacement
	shader       *MaterialShader
	doubleSided  bool
}

var _ [128 - unsafe.Sizeof(statsBatchKey{})]byte

// StatsScratch holds reusable buffers for Frame.StatsInto and
// Frame.SplatSelectionInto so per-frame HUD and telemetry counters allocate
// zero heap memory after warmup. Do not share one StatsScratch concurrently
// across goroutines.
type StatsScratch struct {
	drawn        []bool
	batches      map[statsBatchKey]struct{}
	clusterWants []uint32
}

// FrameStats summarizes what renderers draw for a Frame after visibility,
// frustum culling, shared-geometry instancing, and splat budgeting.
type FrameStats struct {
	// Instances is the total number of geometry entries in Frame (len(Frame.Draws)).
	Instances int
	// VisibleInstances is the number of draws that are not Hidden
	// (after Scene.SetVisible, Scene.SetLOD distance cutoffs, and billboard depth checks).
	VisibleInstances int
	// DrawnInstances is the number of non-empty visible entries that remain after
	// frustum culling when Frame.Cull is true.
	DrawnInstances int
	// Batches is the number of geometry draw groups across DrawnInstances: opaque
	// shared instances with matching outline and textures batch together, while
	// unshared or blended instances each form their own group.
	Batches int
	// DrawSpans is the total number of indexed mesh draw spans across
	// DrawnInstances: 1 per unsplit mesh batch, or the number of coalesced
	// visible spans for draws partly occluded by FrameOptions.Occlude.
	DrawSpans int
	// Triangles is the total mesh and box triangle count across DrawnInstances
	// (3 indices per indexed triangle, 3 vertices per unindexed triangle, and 12 per Box).
	Triangles int
	// Lines is the total line segment and arrow count across DrawnInstances plus
	// world-space segments in Frame.DynamicLines.
	Lines int
	// Points is the total point and Gaussian splat count selected for drawing across
	// DrawnInstances, honoring Frame.SplatBudget on clustered alpha-blended clouds.
	Points int
	// LODTierInstances counts DrawnInstances selected from Scene.SetLOD nodes by
	// 0-based tier index; tiers 7 and coarser are folded into index 7. Non-LOD
	// instances do not contribute to these counts.
	LODTierInstances [8]int
	// OcclusionTested is the number of draw bounds and sub-mesh cluster bounds
	// tested against the hierarchical depth pyramid when FrameOptions.Occlude is
	// enabled (0 otherwise).
	OcclusionTested int
	// OccludedDraws is the number of whole in-frustum draws hidden from the
	// camera by FrameOptions.Occlude (0 otherwise).
	OccludedDraws int
	// OccludedClusters is the number of sub-mesh triangle clusters (and
	// unclustered draws) hidden from the camera by FrameOptions.Occlude.
	OccludedClusters int
	// OccludedTriangles is the number of in-frustum triangles skipped in the
	// camera pass by FrameOptions.Occlude (Triangles reports those still drawn).
	OccludedTriangles int
}

// hasPrimitives reports whether g holds something to draw. GPU boxes count:
// their number is the GPU's to know, but the node is drawn. So does a volume.
func hasPrimitives(g *Geometry) bool {
	return len(g.Vertices) > 0 || len(g.Boxes) > 0 || len(g.Lines) > 0 || len(g.Arrows) > 0 || len(g.Points) > 0 || g.GPUBoxes != nil || g.GPUPoints != nil || g.Volume != nil
}

func geometryTriangles(g *Geometry) int {
	tris := len(g.Boxes) * 12
	if len(g.Indices) > 0 {
		tris += len(g.Indices) / 3
	} else {
		tris += len(g.Vertices) / 3
	}
	return tris
}

// Stats reports the instances, batches, and primitives that renderers select
// for drawing from f, using the same visibility, frustum-culling, batching, and
// splat-budget rules as WebGPU and Software. A frame with invalid dimensions
// reports zeros.
func (f Frame) Stats() FrameStats {
	return f.StatsInto(nil)
}

// StatsInto is Frame.Stats reusing scratch's buffers so steady-state callers
// allocate zero bytes per frame. Passing nil scratch allocates temporary
// buffers like Stats.
func (f Frame) StatsInto(scratch *StatsScratch) FrameStats {
	if f.Width < 1 || f.Height < 1 ||
		!validFloat(f.Matrix[:]...) ||
		len(f.DynamicLines)%2 != 0 ||
		validateDrawOrder(f.DrawOrder, len(f.Draws)) != nil {
		return FrameStats{}
	}
	var local StatsScratch
	if scratch == nil {
		scratch = &local
	}
	scratch.drawn = f.drawnInto(scratch.drawn[:0], 1)
	return f.statsWithDrawn(scratch.drawn, scratch, false, 0)
}

func (f Frame) statsWithDrawn(drawn []bool, scratch *StatsScratch, precomputedSplats bool, splatDrawn int) FrameStats {
	if f.Width < 1 || f.Height < 1 ||
		!validFloat(f.Matrix[:]...) ||
		len(f.DynamicLines)%2 != 0 ||
		validateDrawOrder(f.DrawOrder, len(f.Draws)) != nil {
		return FrameStats{}
	}
	stats := FrameStats{
		Instances:         len(f.Draws),
		Lines:             len(f.DynamicLines) / 2,
		OcclusionTested:   f.occludedStats.occlusionTested,
		OccludedDraws:     f.occludedStats.occludedDraws,
		OccludedClusters:  f.occludedStats.occludedClusters,
		OccludedTriangles: f.occludedStats.occludedTriangles,
	}
	if scratch.batches != nil {
		clear(scratch.batches)
	}
	nonAlphaPoints := 0
	hasAlphaPoints := false
	for i := range f.Draws {
		d := &f.Draws[i]
		if d.state.cameraOccluded {
			continue
		}
		if !d.Hidden {
			stats.VisibleInstances++
		}
		if !drawn[i] {
			continue
		}
		geom := &d.Geometry
		if !d.hasPrimitives() {
			continue
		}
		stats.DrawnInstances++
		if at := d.state.lodTierPlusOne; at > 0 {
			tier := min(at-1, len(stats.LODTierInstances)-1)
			stats.LODTierInstances[tier]++
		}
		stats.Triangles += d.triangles()
		stats.Lines += d.lineCount()/2 + d.arrowCount()
		if np := d.pointCount(); np > 0 {
			if d.blendedPoints() && geom.PointStyle.Blend == AlphaBlend {
				hasAlphaPoints = true
			} else {
				nonAlphaPoints += np
			}
		}
		if d.transparent() || d.blendedPoints() {
			stats.Batches++
			if d.state.hasVisSpans {
				stats.DrawSpans += len(d.state.visSpans)
			} else if d.indexCount() > 0 {
				stats.DrawSpans++
			}
			continue
		}
		if d.state.hasVisSpans {
			stats.Batches++
			stats.DrawSpans += len(d.state.visSpans)
			continue
		}
		if scratch.batches == nil {
			scratch.batches = make(map[statsBatchKey]struct{}, 64)
		}
		k := statsBatchKey{geometry: frameGeometryKey(f, i), outline: geom.Outline, displacement: geom.Displacement}
		if geom.Material != nil {
			k.shader = geom.Material.Shader
			k.doubleSided = geom.Material.DoubleSided
			k.layers = geom.Material.Layers
		}
		if mapped(*geom) {
			k.texture = baseMap(geom.Material)
			k.normal = normalMap(geom.Material)
		}
		if _, ok := scratch.batches[k]; !ok {
			scratch.batches[k] = struct{}{}
			stats.Batches++
			if d.indexCount() > 0 {
				stats.DrawSpans++
			}
		}
	}
	if hasAlphaPoints {
		if precomputedSplats {
			stats.Points = nonAlphaPoints + splatDrawn
		} else {
			sd, _, ok := f.splatCountsWithDrawn(drawn, scratch)
			if !ok {
				return FrameStats{}
			}
			stats.Points = nonAlphaPoints + sd
		}
	} else {
		stats.Points = nonAlphaPoints
	}
	return stats
}
