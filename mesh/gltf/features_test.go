// Copyright (c) 2026 Neomantra Corp.

package nt3dgltf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/qmuntal/gltf"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dmesh "nimbleterminal.dev/nt3d/mesh"
)

func pad4Bytes(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// EXT_mesh_features (_FEATURE_ID_n attribute + nullFeatureId) and
// EXT_structural_metadata (inline schema + binary propertyTables, required in
// extensionsRequired) resolve picked building features across flat Objects,
// AssetOnly SceneAsset instances, multi-piece splits, and mirrored nodes.
func TestGLTFMeshFeaturesByAttributeAndPropertyTable(t *testing.T) {
	// Three horizontal quads in glTF Y-up space (y = 0 -> Z-up z = 0, facing +Z after turn):
	// Quad 0 (x in [-3, -1], z_gltf in [-1, 1]): featureId = 0 ("City Hall", 42.5m)
	// Quad 1 (x in [ 1,  3], z_gltf in [-1, 1]): featureId = 1 ("Library", 18.0m)
	// Quad 2 (x in [-1,  1], z_gltf in [-1, 1]): featureId = 65535 (nullFeatureId)
	positions := [][3]float32{
		{-3, 0, -1}, {-3, 0, 1}, {-1, 0, 1}, {-1, 0, -1},
		{1, 0, -1}, {1, 0, 1}, {3, 0, 1}, {3, 0, -1},
		{-1, 0, -1}, {-1, 0, 1}, {1, 0, 1}, {1, 0, -1},
	}
	indices := []uint16{
		0, 1, 2, 0, 2, 3,
		4, 5, 6, 4, 6, 7,
		8, 9, 10, 8, 10, 11,
	}
	featureIDs := []uint16{
		0, 0, 0, 0,
		1, 1, 1, 1,
		65535, 65535, 65535, 65535,
	}

	var binBuf []byte
	addView := func(raw []byte) (off, length int) {
		off = len(binBuf)
		length = len(raw)
		binBuf = pad4Bytes(append(binBuf, raw...))
		return off, length
	}

	var posRaw, idxRaw, fidRaw, heightRaw, strOffRaw []byte
	for _, p := range positions {
		posRaw = binary.LittleEndian.AppendUint32(posRaw, math.Float32bits(p[0]))
		posRaw = binary.LittleEndian.AppendUint32(posRaw, math.Float32bits(p[1]))
		posRaw = binary.LittleEndian.AppendUint32(posRaw, math.Float32bits(p[2]))
	}
	for _, idx := range indices {
		idxRaw = binary.LittleEndian.AppendUint16(idxRaw, idx)
	}
	for _, fid := range featureIDs {
		fidRaw = binary.LittleEndian.AppendUint16(fidRaw, fid)
	}
	for _, h := range []float32{42.5, 18.0} {
		heightRaw = binary.LittleEndian.AppendUint32(heightRaw, math.Float32bits(h))
	}
	strRaw := []byte("City Hall" + "Library")
	for _, so := range []uint32{0, 9, 16} {
		strOffRaw = binary.LittleEndian.AppendUint32(strOffRaw, so)
	}

	posOff, posLen := addView(posRaw)
	idxOff, idxLen := addView(idxRaw)
	fidOff, fidLen := addView(fidRaw)
	strValOff, strValLen := addView(strRaw)
	strOffOff, strOffLen := addView(strOffRaw)
	hOff, hLen := addView(heightRaw)

	docJSON := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["EXT_mesh_features", "EXT_structural_metadata"],
		"extensionsRequired": ["EXT_mesh_features", "EXT_structural_metadata"],
		"extensions": {
			"EXT_structural_metadata": {
				"schema": {
					"id": "buildings_schema",
					"classes": {
						"Building": {
							"properties": {
								"name":   {"type": "STRING", "required": true},
								"height": {"type": "SCALAR", "componentType": "FLOAT32", "required": true}
							}
						}
					}
				},
				"propertyTables": [{
					"name": "buildings",
					"class": "Building",
					"count": 2,
					"properties": {
						"name":   {"values": 3, "stringOffsets": 4},
						"height": {"values": 5}
					}
				}]
			}
		},
		"buffers": [{"uri": "tile.bin", "byteLength": ` + itoaTest(len(binBuf)) + `}],
		"bufferViews": [
			{"buffer": 0, "byteOffset": ` + itoaTest(posOff) + `, "byteLength": ` + itoaTest(posLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(idxOff) + `, "byteLength": ` + itoaTest(idxLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(fidOff) + `, "byteLength": ` + itoaTest(fidLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(strValOff) + `, "byteLength": ` + itoaTest(strValLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(strOffOff) + `, "byteLength": ` + itoaTest(strOffLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(hOff) + `, "byteLength": ` + itoaTest(hLen) + `}
		],
		"accessors": [
			{"bufferView": 0, "componentType": 5126, "count": 12, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5123, "count": 18, "type": "SCALAR"},
			{"bufferView": 2, "componentType": 5123, "count": 12, "type": "SCALAR"}
		],
		"meshes": [{
			"name": "Block",
			"primitives": [{
				"attributes": {"POSITION": 0, "_FEATURE_ID_0": 2},
				"indices": 1,
				"extensions": {
					"EXT_mesh_features": {
						"featureIds": [{
							"featureCount": 2,
							"nullFeatureId": 65535,
							"label": "buildings",
							"attribute": 0,
							"propertyTable": 0
						}]
					}
				}
			}]
		}],
		"nodes": [
			{"name": "NormalBlock", "mesh": 0},
			{"name": "MirroredBlock", "mesh": 0, "translation": [0, 0, -6], "scale": [-1, 1, 1]}
		],
		"scenes": [{"nodes": [0, 1]}],
		"scene": 0
	}`

	// Force piece splitting at 2 triangles per piece so multi-piece primitives are exercised too.
	savedLimit := pieceTriangles
	pieceTriangles = func() int { return 2 }
	defer func() { pieceTriangles = savedLimit }()

	open := func(name string) ([]byte, error) { return binBuf, nil }
	m, err := Decode([]byte(docJSON), &nt3dmesh.Options{Open: open})
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if m.Structural == nil || m.Structural.Schema == nil || len(m.Structural.PropertyTables) != 1 {
		t.Fatalf("missing Structural metadata: %+v", m.Structural)
	}
	sets := m.Structural.ObjectFeatureSets(0)
	if len(sets) != 1 || sets[0].FeatureCount != 2 || sets[0].NullFeatureID != 65535 || sets[0].Label != "buildings" {
		t.Fatalf("ObjectFeatureSets(0) = %+v", sets)
	}

	// Test AssetOnly decode + Scene.Pick across both normal and mirrored nodes.
	am, err := Decode([]byte(docJSON), &nt3dmesh.Options{Open: open, AssetOnly: true})
	if err != nil {
		t.Fatalf("AssetOnly Decode: %v", err)
	}
	s := nt3d.NewScene()
	inst, err := am.Asset.Instantiate(s, nt3d.Root, "city")
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	bound := am.Structural.BindInstance(inst)
	if bound == nil {
		t.Fatal("BindInstance returned nil")
	}

	// Orthographic top-down camera looking down onto the Z=0 quads.
	cam := nt3d.DefaultCamera()
	cam.Projection = nt3d.Orthographic
	cam.Xmag, cam.Ymag = 6, 6
	cam.Elevation = 89
	cam.Azimuth = -90 // camera at -Y, up is +Y: world +X right, world +Y up
	cam.Distance = 10
	cam.Target = nt3dmath.Vec3{Y: 3} // NormalBlock at Y=0, MirroredBlock at Y=6 (since glTF z=-6 -> nt3d Y=+6)

	const w, h = 240, 240
	frame, err := s.Frame(cam, w, h)
	if err != nil {
		t.Fatalf("Frame: %v", err)
	}

	pickWorld := func(wx, wy float32) (nt3dmesh.PickedMetadata, *nt3d.Hit) {
		t.Helper()
		// Project (wx, wy, 0) to pixel coordinates.
		cx, cy, _, cw := frame.Matrix.Transform(nt3dmath.Vec3{X: wx, Y: wy, Z: 0})
		px := (cx/cw + 1) * 0.5 * float32(w)
		py := (1 - cy/cw) * 0.5 * float32(h)
		hit := s.Pick(cam, frame, px, py, 1)
		if hit == nil {
			t.Fatalf("Pick missed at world (%v, %v) pixel (%v, %v)", wx, wy, px, py)
		}
		return bound.AtHit(s, hit), hit
	}

	// NormalBlock (Y=0): X=-2 is Building 0 ("City Hall"), X=0 is nullFeatureId, X=+2 is Building 1 ("Library").
	pm0, _ := pickWorld(-2, 0)
	f0, ok := pm0.First("buildings")
	if !ok || f0.ID != 0 {
		t.Fatalf("NormalBlock X=-2 got %+v, want ID 0", pm0)
	}
	if name, _ := f0.Entity.String("name"); name != "City Hall" {
		t.Fatalf("ID 0 name = %q, want City Hall", name)
	}
	if height, _ := f0.Entity.Float64("height"); math.Abs(height-42.5) > 1e-5 {
		t.Fatalf("ID 0 height = %v, want 42.5", height)
	}

	pmNull, _ := pickWorld(0, 0)
	if !pmNull.Empty() {
		t.Fatalf("nullFeatureId quad returned non-empty metadata: %+v", pmNull)
	}

	pm1, _ := pickWorld(2, 0)
	f1, ok := pm1.First("buildings")
	if !ok || f1.ID != 1 {
		t.Fatalf("NormalBlock X=+2 got %+v, want ID 1", pm1)
	}
	if name, _ := f1.Entity.String("name"); name != "Library" {
		t.Fatalf("ID 1 name = %q, want Library", name)
	}

	// MirroredBlock (scale [-1, 1, 1] at Y=+6): X=-2 is now Building 1 ("Library") and X=+2 is Building 0 ("City Hall")!
	pmMirrorLeft, _ := pickWorld(-2, 6)
	fmL, ok := pmMirrorLeft.First("buildings")
	if !ok || fmL.ID != 1 {
		t.Fatalf("MirroredBlock X=-2 got %+v, want ID 1 (mirrored)", pmMirrorLeft)
	}
	pmMirrorRight, _ := pickWorld(2, 6)
	fmR, ok := pmMirrorRight.First("buildings")
	if !ok || fmR.ID != 0 {
		t.Fatalf("MirroredBlock X=+2 got %+v, want ID 0 (mirrored)", pmMirrorRight)
	}

	// Verify BindRoot works on Model.AddTo as well.
	s2 := nt3d.NewScene()
	root2, err := m.AddTo(s2, nt3d.Root, "added")
	if err != nil {
		t.Fatalf("AddTo: %v", err)
	}
	if m.Structural.BindRoot(s2, root2) == nil {
		t.Fatal("BindRoot after AddTo returned nil")
	}
}

// Feature ID textures (multi-channel little-endian with straight-alpha A==0 and
// KHR_texture_transform), implicit vertex feature IDs, external schemaUri,
// propertyTextures, and propertyAttributes all resolve accurately.
func TestGLTFMeshFeaturesTextureImplicitAndPropertySources(t *testing.T) {
	// 2x1 PNG image with A=0 to ensure straight-alpha texel bytes are preserved:
	// Left texel (0,0): R=2, G=1, B=50, A=0 -> channels [0,1] = 2 + 256*1 = 258; channel [2] = 50
	// Right texel (1,0): R=9, G=0, B=200, A=0 -> channels [0,1] = 9; channel [2] = 200
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 2, G: 1, B: 50, A: 0})
	img.SetNRGBA(1, 0, color.NRGBA{R: 9, G: 0, B: 200, A: 0})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	// One quad spanning X in [-2, 2], Z_gltf in [-1, 1], with UVs [0..0.5] scaled 2x by KHR_texture_transform -> [0..1].
	positions := [][3]float32{{-2, 0, -1}, {-2, 0, 1}, {2, 0, 1}, {2, 0, -1}}
	uvs := [][2]float32{{0, 0}, {0, 0.5}, {0.5, 0.5}, {0.5, 0}}
	temps := []float32{10, 10, 30, 30} // _TEMP attribute: left corners 10, right corners 30; offset 100, scale 2 -> 120 vs 160
	indices := []uint16{0, 1, 2, 0, 2, 3}

	var binBuf []byte
	addView := func(raw []byte) (off, length int) {
		off = len(binBuf)
		length = len(raw)
		binBuf = pad4Bytes(append(binBuf, raw...))
		return off, length
	}
	var posRaw, uvRaw, tempRaw, idxRaw []byte
	for _, p := range positions {
		for _, c := range p {
			posRaw = binary.LittleEndian.AppendUint32(posRaw, math.Float32bits(c))
		}
	}
	for _, u := range uvs {
		uvRaw = binary.LittleEndian.AppendUint32(uvRaw, math.Float32bits(u[0]))
		uvRaw = binary.LittleEndian.AppendUint32(uvRaw, math.Float32bits(u[1]))
	}
	for _, tp := range temps {
		tempRaw = binary.LittleEndian.AppendUint32(tempRaw, math.Float32bits(tp))
	}
	for _, idx := range indices {
		idxRaw = binary.LittleEndian.AppendUint16(idxRaw, idx)
	}
	pOff, pLen := addView(posRaw)
	uOff, uLen := addView(uvRaw)
	tOff, tLen := addView(tempRaw)
	iOff, iLen := addView(idxRaw)

	extSchema := `{
		"id": "surf_schema",
		"classes": {
			"TexSurf": {
				"properties": {
					"albedoByte": {"type": "SCALAR", "componentType": "UINT8"}
				}
			},
			"VertSurf": {
				"properties": {
					"kelvin": {"type": "SCALAR", "componentType": "FLOAT32", "offset": 100.0, "scale": 2.0}
				}
			}
		}
	}`

	docJSON := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["EXT_mesh_features", "EXT_structural_metadata", "KHR_texture_transform"],
		"extensions": {
			"EXT_structural_metadata": {
				"schemaUri": "schema.json",
				"propertyTextures": [{
					"class": "TexSurf",
					"properties": {
						"albedoByte": {
							"index": 0,
							"texCoord": 0,
							"channels": [2],
							"extensions": {"KHR_texture_transform": {"scale": [2, 2]}}
						}
					}
				}],
				"propertyAttributes": [{
					"class": "VertSurf",
					"properties": {
						"kelvin": {"attribute": "_TEMP"}
					}
				}]
			}
		},
		"buffers": [{"uri": "data.bin", "byteLength": ` + itoaTest(len(binBuf)) + `}],
		"bufferViews": [
			{"buffer": 0, "byteOffset": ` + itoaTest(pOff) + `, "byteLength": ` + itoaTest(pLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(uOff) + `, "byteLength": ` + itoaTest(uLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(tOff) + `, "byteLength": ` + itoaTest(tLen) + `},
			{"buffer": 0, "byteOffset": ` + itoaTest(iOff) + `, "byteLength": ` + itoaTest(iLen) + `}
		],
		"accessors": [
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 2, "componentType": 5126, "count": 4, "type": "SCALAR"},
			{"bufferView": 3, "componentType": 5123, "count": 6, "type": "SCALAR"}
		],
		"images": [{"uri": "` + pngURI + `"}],
		"samplers": [{"wrapS": 33071, "wrapT": 33071}],
		"textures": [{"source": 0, "sampler": 0}],
		"meshes": [{
			"primitives": [{
				"attributes": {"POSITION": 0, "TEXCOORD_0": 1, "_TEMP": 2},
				"indices": 3,
				"extensions": {
					"EXT_mesh_features": {
						"featureIds": [
							{
								"featureCount": 300,
								"label": "texId",
								"texture": {
									"index": 0,
									"texCoord": 0,
									"channels": [0, 1],
									"extensions": {"KHR_texture_transform": {"scale": [2, 2]}}
								}
							},
							{
								"featureCount": 4,
								"label": "implicitVertex"
							}
						]
					},
					"EXT_structural_metadata": {
						"propertyTextures": [0],
						"propertyAttributes": [0]
					}
				}
			}]
		}],
		"nodes": [{"mesh": 0}],
		"scenes": [{"nodes": [0]}],
		"scene": 0
	}`

	m, err := Decode([]byte(docJSON), &nt3dmesh.Options{
		Open: func(name string) ([]byte, error) {
			if name == "schema.json" {
				return []byte(extSchema), nil
			}
			return binBuf, nil
		},
	})
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}

	// Left side of quad (local X = -1.8, near corner 0 on triangle 0):
	left := m.Structural.AtObject(0, nt3d.TrianglePrimitive, 0, nt3dmath.Vec3{X: -1.8, Y: 0.8, Z: 0})
	if fTex, ok := left.First("texId"); !ok || fTex.ID != 258 {
		t.Fatalf("left texId = %+v, want 258 (2 + 256*1 with A=0 preserved)", left.Features)
	}
	if fImp, ok := left.First("implicitVertex"); !ok || (fImp.ID != 0 && fImp.ID != 1) {
		t.Fatalf("left implicitVertex = %+v, want corner 0 or 1", left.Features)
	}
	if len(left.PropertyTextures) != 1 {
		t.Fatalf("left PropertyTextures = %+v", left.PropertyTextures)
	}
	if ab, ok := left.PropertyTextures[0].Uint64("albedoByte"); !ok || ab != 50 {
		t.Fatalf("left albedoByte = (%d, %v), want 50", ab, ok)
	}
	if len(left.PropertyAttributes) != 1 {
		t.Fatalf("left PropertyAttributes = %+v", left.PropertyAttributes)
	}
	if k, ok := left.PropertyAttributes[0].Float64("kelvin"); !ok || math.Abs(k-120.0) > 5.0 {
		t.Fatalf("left kelvin = (%v, %v), want ~120", k, ok)
	}

	// Right side of quad (local X = +1.8, near corner 2 on triangle 0):
	right := m.Structural.AtObject(0, nt3d.TrianglePrimitive, 0, nt3dmath.Vec3{X: 1.8, Y: -0.8, Z: 0})
	if fTex, ok := right.First("texId"); !ok || fTex.ID != 9 {
		t.Fatalf("right texId = %+v, want 9", right.Features)
	}
	if fImp, ok := right.First("implicitVertex"); !ok || fImp.ID != 2 {
		t.Fatalf("right implicitVertex = %+v, want 2", right.Features)
	}
	if ab, _ := right.PropertyTextures[0].Uint64("albedoByte"); ab != 200 {
		t.Fatalf("right albedoByte = %d, want 200", ab)
	}
	if k, _ := right.PropertyAttributes[0].Float64("kelvin"); math.Abs(k-160.0) > 5.0 {
		t.Fatalf("right kelvin = %v, want ~160", k)
	}
}

// Invalid EXT_mesh_features or EXT_structural_metadata payloads return errors.
func TestGLTFStructuralMetadataRejectsInvalidDocuments(t *testing.T) {
	posBin := make([]byte, 36)
	binary.LittleEndian.PutUint32(posBin[12:16], math.Float32bits(1))
	binary.LittleEndian.PutUint32(posBin[28:32], math.Float32bits(1))

	cases := map[string]string{
		"both schema and schemaUri": `{
			"asset":{"version":"2.0"},
			"extensionsUsed":["EXT_structural_metadata"],
			"extensions":{"EXT_structural_metadata":{"schema":{"classes":{}},"schemaUri":"s.json"}},
			"buffers":[{"uri":"b.bin","byteLength":36}],"bufferViews":[{"buffer":0,"byteLength":36}],
			"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],
			"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0
		}`,
		"attribute and texture together": `{
			"asset":{"version":"2.0"},
			"extensionsUsed":["EXT_mesh_features"],
			"buffers":[{"uri":"b.bin","byteLength":36}],"bufferViews":[{"buffer":0,"byteLength":36}],
			"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],
			"meshes":[{"primitives":[{"attributes":{"POSITION":0},"extensions":{"EXT_mesh_features":{"featureIds":[{"featureCount":3,"attribute":0,"texture":{"index":0}}]}}}]}],
			"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0
		}`,
		"propertyTable out of range": `{
			"asset":{"version":"2.0"},
			"extensionsUsed":["EXT_mesh_features"],
			"buffers":[{"uri":"b.bin","byteLength":36}],"bufferViews":[{"buffer":0,"byteLength":36}],
			"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],
			"meshes":[{"primitives":[{"attributes":{"POSITION":0},"extensions":{"EXT_mesh_features":{"featureIds":[{"featureCount":3,"propertyTable":0}]}}}]}],
			"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0
		}`,
		"byteStride on propertyTable bufferView": `{
			"asset":{"version":"2.0"},
			"extensionsUsed":["EXT_structural_metadata"],
			"extensions":{"EXT_structural_metadata":{
				"schema":{"classes":{"C":{"properties":{"x":{"type":"SCALAR","componentType":"FLOAT32"}}}}},
				"propertyTables":[{"class":"C","count":1,"properties":{"x":{"values":0}}}]
			}},
			"buffers":[{"uri":"b.bin","byteLength":36}],
			"bufferViews":[{"buffer":0,"byteLength":12,"byteStride":4},{"buffer":0,"byteLength":36}],
			"accessors":[{"bufferView":1,"componentType":5126,"count":3,"type":"VEC3"}],
			"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0
		}`,
	}
	for name, doc := range cases {
		_, err := Decode([]byte(doc), &nt3dmesh.Options{
			Open: func(string) ([]byte, error) { return posBin, nil },
		})
		if err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

// A schemaUri's query is where a key travels. The error names the path,
// including when the file was fetched and then refused by the byte budget.
func TestSchemaURIErrorsLeaveOutTheQuery(t *testing.T) {
	posBin := make([]byte, 36)
	doc := `{
		"asset":{"version":"2.0"},
		"extensionsUsed":["EXT_structural_metadata"],
		"extensions":{"EXT_structural_metadata":{"schemaUri":"schema.json?key=SECRET#frag"}},
		"buffers":[{"uri":"b.bin","byteLength":36}],
		"bufferViews":[{"buffer":0,"byteLength":36}],
		"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],
		"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],
		"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0
	}`
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "schema.json") {
			t.Fatalf("schema error %v, want the path and not the query", err)
		}
	}
	t.Run("open", func(t *testing.T) {
		_, err := Decode([]byte(doc), &nt3dmesh.Options{Open: func(name string) ([]byte, error) {
			if strings.Contains(name, "schema.json") {
				return nil, errors.New("missing side file")
			}
			return posBin, nil
		}})
		check(t, err)
	})
	t.Run("budget", func(t *testing.T) {
		_, err := Decode([]byte(doc), &nt3dmesh.Options{
			MaxBytes: int64(len(doc) + len(posBin) + 64),
			Open: func(name string) ([]byte, error) {
				if strings.Contains(name, "schema.json") {
					return bytes.Repeat([]byte{'x'}, 4096), nil
				}
				return posBin, nil
			},
		})
		check(t, err)
	})
}

// Sparse accessors override the base, and a sparse-only accessor is not left
// as zeros. An index past the accessor is an error.
func TestSparseFeatureIDsAndPropertyAttributes(t *testing.T) {
	var bin []byte
	view := func(raw []byte) int {
		off := len(bin)
		bin = append(bin, raw...)
		return off
	}
	baseOff := view([]byte{1, 1, 1, 1})
	idxOff := view([]byte{2})
	valOff := view([]byte{9})
	onlyIdx := view([]byte{0})
	onlyVal := view([]byte{4})
	badOff := view([]byte{9})
	d := &gltfDecoder{doc: &gltf.Document{
		Buffers: []*gltf.Buffer{{Data: bin}},
		BufferViews: []*gltf.BufferView{
			{Buffer: 0, ByteOffset: baseOff, ByteLength: 4},
			{Buffer: 0, ByteOffset: idxOff, ByteLength: 1},
			{Buffer: 0, ByteOffset: valOff, ByteLength: 1},
			{Buffer: 0, ByteOffset: onlyIdx, ByteLength: 1},
			{Buffer: 0, ByteOffset: onlyVal, ByteLength: 1},
			{Buffer: 0, ByteOffset: badOff, ByteLength: 1},
		},
	}}
	bv := 0
	got, err := d.readFeatureIDAccessor(&gltf.Accessor{
		BufferView: &bv, ComponentType: gltf.ComponentUbyte, Count: 4, Type: gltf.AccessorScalar,
		Sparse: &gltf.Sparse{
			Count:   1,
			Indices: gltf.SparseIndices{BufferView: 1, ComponentType: gltf.ComponentUbyte},
			Values:  gltf.SparseValues{BufferView: 2},
		},
	}, 4, "feature ids")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{1, 1, 9, 1}; !sameIDs(got, want) {
		t.Fatalf("feature ids %v, want %v", got, want)
	}

	only, err := d.readFeatureIDAccessor(&gltf.Accessor{
		ComponentType: gltf.ComponentUbyte, Count: 4, Type: gltf.AccessorScalar,
		Sparse: &gltf.Sparse{
			Count:   1,
			Indices: gltf.SparseIndices{BufferView: 3, ComponentType: gltf.ComponentUbyte},
			Values:  gltf.SparseValues{BufferView: 4},
		},
	}, 4, "sparse-only feature ids")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{4, 0, 0, 0}; !sameIDs(only, want) {
		t.Fatalf("sparse-only feature ids %v, want %v", only, want)
	}

	_, err = d.readFeatureIDAccessor(&gltf.Accessor{
		ComponentType: gltf.ComponentUbyte, Count: 4, Type: gltf.AccessorScalar,
		Sparse: &gltf.Sparse{
			Count:   1,
			Indices: gltf.SparseIndices{BufferView: 5, ComponentType: gltf.ComponentUbyte},
			Values:  gltf.SparseValues{BufferView: 4},
		},
	}, 4, "bad sparse feature ids")
	if err == nil {
		t.Fatal("an index past the accessor was accepted")
	}

	// A property attribute with a base and one sparse VEC2 override.
	var nums []byte
	put := func(f float32) { nums = binary.LittleEndian.AppendUint32(nums, math.Float32bits(f)) }
	for range 4 {
		put(1)
		put(2)
	}
	put(3)
	put(4)
	numOff := len(bin)
	bin = append(bin, nums...)
	d.doc.Buffers[0].Data = bin
	d.doc.BufferViews = append(d.doc.BufferViews,
		&gltf.BufferView{Buffer: 0, ByteOffset: numOff, ByteLength: 4 * 8},
		&gltf.BufferView{Buffer: 0, ByteOffset: numOff + 4*8, ByteLength: 8},
	)
	baseView := len(d.doc.BufferViews) - 2
	valView := baseView + 1
	rows, err := d.readNumericPropertyAccessor(&gltf.Accessor{
		BufferView: &baseView, ComponentType: gltf.ComponentFloat, Count: 4, Type: gltf.AccessorVec2,
		Sparse: &gltf.Sparse{
			Count:   1,
			Indices: gltf.SparseIndices{BufferView: 1, ComponentType: gltf.ComponentUbyte},
			Values:  gltf.SparseValues{BufferView: valView},
		},
	}, 4, 2, "temperature")
	if err != nil {
		t.Fatal(err)
	}
	if rows[2][0] != 3 || rows[2][1] != 4 || rows[0][0] != 1 || rows[0][1] != 2 {
		t.Fatalf("property attribute %v, want the third element overridden to 3,4", rows)
	}
}

// Negative or overflowing bufferView and accessor byte offsets on feature-ID
// and property-attribute accessors return an error from Decode instead of
// panicking on slice bounds.
func TestGLTFDecodeRejectsNegativeFeatureBufferViewOffsets(t *testing.T) {
	// 3 vertices (36 bytes of float32 positions) + 12 bytes of padding/feature data.
	var bin []byte
	for _, v := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
	}
	bin = append(bin, make([]byte, 16)...)
	dataURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)

	makeFeatureIDDoc := func(bvOffset, bvLen, accOffset string) string {
		return `{
			"asset": {"version": "2.0"},
			"extensionsUsed": ["EXT_mesh_features"],
			"buffers": [{"uri": "` + dataURI + `", "byteLength": 52}],
			"bufferViews": [
				{"buffer": 0, "byteOffset": 0, "byteLength": 36},
				{"buffer": 0, "byteOffset": ` + bvOffset + `, "byteLength": ` + bvLen + `}
			],
			"accessors": [
				{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
				{"bufferView": 1, "byteOffset": ` + accOffset + `, "componentType": 5121, "count": 3, "type": "SCALAR"}
			],
			"meshes": [{
				"primitives": [{
					"attributes": {"POSITION": 0, "_FEATURE_ID_0": 1},
					"extensions": {"EXT_mesh_features": {"featureIds": [{"featureCount": 2, "attribute": 0}]}}
				}]
			}],
			"nodes": [{"mesh": 0}],
			"scenes": [{"nodes": [0]}],
			"scene": 0
		}`
	}

	makePropAttrDoc := func(bvOffset, bvLen, accOffset string) string {
		return `{
			"asset": {"version": "2.0"},
			"extensionsUsed": ["EXT_structural_metadata"],
			"extensions": {
				"EXT_structural_metadata": {
					"schema": {"id": "s", "classes": {"C": {"properties": {"temp": {"type": "SCALAR", "componentType": "FLOAT32"}}}}},
					"propertyAttributes": [{"class": "C", "properties": {"temp": {"attribute": "_TEMP"}}}]
				}
			},
			"buffers": [{"uri": "` + dataURI + `", "byteLength": 52}],
			"bufferViews": [
				{"buffer": 0, "byteOffset": 0, "byteLength": 36},
				{"buffer": 0, "byteOffset": ` + bvOffset + `, "byteLength": ` + bvLen + `}
			],
			"accessors": [
				{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
				{"bufferView": 1, "byteOffset": ` + accOffset + `, "componentType": 5126, "count": 3, "type": "SCALAR"}
			],
			"meshes": [{
				"primitives": [{
					"attributes": {"POSITION": 0, "_TEMP": 1},
					"extensions": {"EXT_structural_metadata": {"propertyAttributes": [0]}}
				}]
			}],
			"nodes": [{"mesh": 0}],
			"scenes": [{"nodes": [0]}],
			"scene": 0
		}`
	}

	cases := []struct {
		name string
		doc  string
	}{
		{name: "feature-ID negative bufferView.byteOffset", doc: makeFeatureIDDoc("-4", "8", "0")},
		{name: "feature-ID negative bufferView.byteLength", doc: makeFeatureIDDoc("36", "-4", "0")},
		{name: "feature-ID negative accessor.byteOffset", doc: makeFeatureIDDoc("36", "12", "-4")},
		{name: "property-attr negative bufferView.byteOffset", doc: makePropAttrDoc("-12", "24", "0")},
		{name: "property-attr negative accessor.byteOffset", doc: makePropAttrDoc("36", "16", "-4")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.doc), nil); err == nil {
				t.Fatalf("%s: Decode succeeded, want error", tc.name)
			}
		})
	}
}

func sameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
