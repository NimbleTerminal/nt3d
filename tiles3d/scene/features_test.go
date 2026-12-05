// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3dscene

import (
	"encoding/binary"
	"fmt"
	"testing"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
)

// Picking a streamed 3D Tile resolves per-feature IDs and property table rows
// from EXT_mesh_features and EXT_structural_metadata in the tile's glTF,
// including external schemaUri files beside the tile and georeferenced ENU
// node origins, while keeping *Tile as every node's data.
func TestPickingATileResolvesMeshFeaturesAndPropertyTables(t *testing.T) {
	schemaJSON := []byte(`{
		"id": "city_buildings",
		"classes": {
			"Building": {
				"properties": {
					"name": {"type": "STRING"},
					"floors": {"type": "SCALAR", "componentType": "UINT16"}
				}
			}
		}
	}`)

	// Three horizontal quads in Z-up tile space at up=2 (glTF Y=2), centered at
	// east = -30 (Building 0), -25 (nullFeatureId=99 road), and -20 (Building 1).
	// Each quad is 4 m x 4 m in (east, north); glTF is (east, up, -north).
	quads := [3]float32{-30, -25, -20}
	featIDs := [3]uint16{0, 99, 1}
	var posRaw, fidRaw, idxRaw []byte
	for q, cx := range quads {
		base := uint16(q * 4)
		// Counter-clockwise when viewed from +Z (glTF +Y):
		// (-2,-2)->glTF(cx-2, 2, +2), (+2,-2)->(cx+2, 2, +2), (+2,+2)->(cx+2, 2, -2), (-2,+2)->(cx-2, 2, -2)
		posRaw = append(posRaw, floatBytes(
			cx-2, 2, 2,
			cx+2, 2, 2,
			cx+2, 2, -2,
			cx-2, 2, -2,
		)...)
		for range 4 {
			fidRaw = binary.LittleEndian.AppendUint16(fidRaw, featIDs[q])
		}
		for _, c := range [6]uint16{0, 1, 2, 0, 2, 3} {
			idxRaw = binary.LittleEndian.AppendUint16(idxRaw, base+c)
		}
	}

	// PropertyTable binary columns for 2 buildings:
	// names: "West Tower" (10 bytes), "Annex" (5 bytes)
	strVals := []byte("West TowerAnnex")
	var strOffs []byte
	for _, off := range []uint32{0, 10, 15} {
		strOffs = binary.LittleEndian.AppendUint32(strOffs, off)
	}
	var floorsVals []byte
	for _, fl := range []uint16{18, 4} {
		floorsVals = binary.LittleEndian.AppendUint16(floorsVals, fl)
	}

	var binBuf []byte
	addChunk := func(b []byte) (off, length int) {
		for len(binBuf)%4 != 0 {
			binBuf = append(binBuf, 0)
		}
		off, length = len(binBuf), len(b)
		binBuf = append(binBuf, b...)
		return off, length
	}
	pOff, pLen := addChunk(posRaw)
	fOff, fLen := addChunk(fidRaw)
	iOff, iLen := addChunk(idxRaw)
	svOff, svLen := addChunk(strVals)
	soOff, soLen := addChunk(strOffs)
	flOff, flLen := addChunk(floorsVals)

	westJSON := fmt.Sprintf(`{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["EXT_mesh_features", "EXT_structural_metadata"],
		"extensions": {
			"EXT_structural_metadata": {
				"schemaUri": "../schema.json",
				"propertyTables": [{
					"name": "parcels",
					"class": "Building",
					"count": 2,
					"properties": {
						"name": {"values": 3, "stringOffsets": 4},
						"floors": {"values": 5}
					}
				}]
			}
		},
		"buffers": [{"byteLength": %d}],
		"bufferViews": [
			{"buffer": 0, "byteOffset": %d, "byteLength": %d},
			{"buffer": 0, "byteOffset": %d, "byteLength": %d},
			{"buffer": 0, "byteOffset": %d, "byteLength": %d},
			{"buffer": 0, "byteOffset": %d, "byteLength": %d},
			{"buffer": 0, "byteOffset": %d, "byteLength": %d},
			{"buffer": 0, "byteOffset": %d, "byteLength": %d}
		],
		"accessors": [
			{"bufferView": 0, "componentType": 5126, "count": 12, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5123, "count": 12, "type": "SCALAR"},
			{"bufferView": 2, "componentType": 5123, "count": 18, "type": "SCALAR"}
		],
		"meshes": [{
			"primitives": [{
				"attributes": {"POSITION": 0, "_FEATURE_ID_0": 1},
				"indices": 2,
				"extensions": {
					"EXT_mesh_features": {
						"featureIds": [{
							"featureCount": 2,
							"nullFeatureId": 99,
							"label": "buildings",
							"attribute": 0,
							"propertyTable": 0
						}]
					}
				}
			}]
		}],
		"nodes": [{"mesh": 0}],
		"scenes": [{"nodes": [0]}],
		"scene": 0
	}`, len(binBuf), pOff, pLen, fOff, fLen, iOff, iLen, svOff, svLen, soOff, soLen, flOff, flLen)

	data := block("REPLACE")
	data["city/schema.json"] = schemaJSON
	data["city/tiles/west.glb"] = glb(westJSON, binBuf)
	// Give east.glb a flat horizontal quad at (25, 0, 2) with no metadata.
	eastPos := floatBytes(23, 2, 2, 27, 2, 2, 27, 2, -2)
	data["city/tiles/east.glb"] = glb(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":36}],"bufferViews":[{"buffer":0,"byteLength":36}],"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0}`, eastPos)

	scene := nt3d.NewScene()
	f := newFiles(data)
	ts := open(t, scene, f, "city/tileset.json", Options{})

	// Orthographic top-down camera covering both west (-30..-20) and east (+25) children up close.
	cam := nt3d.DefaultCamera()
	cam.Projection = nt3d.Orthographic
	cam.Xmag, cam.Ymag = 40, 40
	cam.Elevation = 89
	cam.Azimuth = -90
	cam.Distance = 20
	cam.Target = nt3dmath.Vec3{X: 0, Y: 0, Z: 2}

	if err := ts.Settle(t.Context(), cam, 200, 200); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if f.count("city/schema.json") == 0 {
		t.Fatal("expected external schemaUri city/schema.json to be fetched")
	}

	frame, err := scene.Frame(cam, 200, 200)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}

	pickAt := func(wx, wy, wz float32) (*Tile, *nt3d.Hit) {
		t.Helper()
		cx, cy, _, cw := frame.Matrix.Transform(nt3dmath.Vec3{X: wx, Y: wy, Z: wz})
		px := (cx/cw + 1) * 0.5 * 200
		py := (1 - cy/cw) * 0.5 * 200
		hit := scene.Pick(cam, frame, px, py, 1)
		if hit == nil {
			t.Fatalf("Pick missed at (%v, %v, %v) pixel (%v, %v)", wx, wy, wz, px, py)
		}
		tile, ok := hit.Data.(*Tile)
		if !ok || tile == nil {
			t.Fatalf("hit.Data = %T, want *Tile", hit.Data)
		}
		return tile, hit
	}

	// Building 0 at east = -30: "West Tower", 18 floors.
	westTile, hit0 := pickAt(-30, 0, 2)
	if len(westTile.Structural) != len(westTile.URIs) || westTile.Structural[0] == nil {
		t.Fatalf("westTile.Structural = %v, want 1 non-nil entry", westTile.Structural)
	}
	pm0 := westTile.FeaturesAt(scene, hit0)
	b0, ok := pm0.First("buildings")
	if !ok || b0.ID != 0 {
		t.Fatalf("west X=-30 features = %+v, want ID 0", pm0)
	}
	if name, _ := b0.Entity.String("name"); name != "West Tower" {
		t.Fatalf("Building 0 name = %q, want West Tower", name)
	}
	if floors, _ := b0.Entity.Uint64("floors"); floors != 18 {
		t.Fatalf("Building 0 floors = %d, want 18", floors)
	}

	// GPUFeaturesAt resolves the identical metadata from an asynchronous GPUHit.
	gpuHit := nt3d.GPUHit{
		Hit:           true,
		Node:          hit0.Node,
		Data:          hit0.Data,
		Primitive:     hit0.Primitive,
		Index:         hit0.Index,
		Position:      hit0.Position,
		WorldPosition: hit0.WorldPosition,
	}
	if gpuPM := westTile.GPUFeaturesAt(scene, gpuHit); len(gpuPM.Features) != 1 || gpuPM.Features[0].ID != 0 {
		t.Fatalf("GPUFeaturesAt = %+v, want ID 0", gpuPM)
	}
	gpuHit.Stale = true
	if !westTile.GPUFeaturesAt(scene, gpuHit).Empty() {
		t.Fatal("stale GPUHit should return empty PickedMetadata")
	}

	// nullFeatureId = 99 quad at east = -25 resolves no feature.
	_, hitRoad := pickAt(-25, 0, 2)
	if pmRoad := westTile.FeaturesAt(scene, hitRoad); !pmRoad.Empty() {
		t.Fatalf("nullFeatureId quad returned %+v, want empty", pmRoad)
	}

	// Building 1 at east = -20: "Annex", 4 floors.
	_, hit1 := pickAt(-20, 0, 2)
	pm1 := westTile.FeaturesAt(scene, hit1)
	b1, ok := pm1.First("buildings")
	if !ok || b1.ID != 1 {
		t.Fatalf("west X=-20 features = %+v, want ID 1", pm1)
	}
	if name, _ := b1.Entity.String("name"); name != "Annex" {
		t.Fatalf("Building 1 name = %q, want Annex", name)
	}
	if floors, _ := b1.Entity.Uint64("floors"); floors != 4 {
		t.Fatalf("Building 1 floors = %d, want 4", floors)
	}

	// Plain east.glb has nil Structural[0] and empty FeaturesAt; cross-tile lookup also returns empty.
	eastTile, hitEast := pickAt(25, 0, 2)
	if len(eastTile.Structural) != 1 || eastTile.Structural[0] != nil {
		t.Fatalf("eastTile.Structural = %v, want [nil]", eastTile.Structural)
	}
	if !eastTile.FeaturesAt(scene, hitEast).Empty() {
		t.Fatal("plain tile returned non-empty FeaturesAt")
	}
	if !westTile.FeaturesAt(scene, hitEast).Empty() {
		t.Fatal("cross-tile FeaturesAt returned non-empty metadata")
	}
	var nilTile *Tile
	if !nilTile.FeaturesAt(scene, hit0).Empty() || !westTile.FeaturesAt(scene, nil).Empty() {
		t.Fatal("nil tile or nil hit should return empty PickedMetadata")
	}
}
