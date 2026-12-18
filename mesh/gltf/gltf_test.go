// Copyright (c) 2026 Neomantra Corp.

package nt3dgltf

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"

	"nimbleterminal.dev/nt3d"
	"nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/nt3d/mesh"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fails(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error %v, want one containing %q", err, want)
	}
}

func opener(files map[string][]byte) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return data, nil
		}
		return nil, errors.New("not found")
	}
}

// prim is a test primitive: positions (glTF Y-up), and what else it has.
type prim struct {
	positions [][3]float32
	indices   []uint16
	normals   [][3]float32
	colors    [][4]uint8
	uv        [][2]float32
	material  *int
	mode      gltf.PrimitiveMode
}

// gltfDoc is a document with one mesh of the primitives and one node
// showing it.
func gltfDoc(prims ...prim) *gltf.Document {
	doc := gltf.NewDocument()
	mesh := &gltf.Mesh{Name: "thing"}
	for _, p := range prims {
		attrs := gltf.PrimitiveAttributes{gltf.POSITION: modeler.WritePosition(doc, p.positions)}
		if p.normals != nil {
			attrs[gltf.NORMAL] = modeler.WriteNormal(doc, p.normals)
		}
		if p.colors != nil {
			attrs[gltf.COLOR_0] = modeler.WriteColor(doc, p.colors)
		}
		if p.uv != nil {
			attrs[gltf.TEXCOORD_0] = modeler.WriteTextureCoord(doc, p.uv)
		}
		gp := &gltf.Primitive{Attributes: attrs, Material: p.material, Mode: p.mode}
		if p.indices != nil {
			gp.Indices = gltf.Index(modeler.WriteIndices(doc, p.indices))
		}
		mesh.Primitives = append(mesh.Primitives, gp)
	}
	doc.Meshes = []*gltf.Mesh{mesh}
	doc.Nodes = []*gltf.Node{{Name: "node", Mesh: gltf.Index(0)}}
	doc.Scenes = []*gltf.Scene{{Nodes: []int{0}}}
	doc.Scene = gltf.Index(0)
	return doc
}

func glb(t *testing.T, doc *gltf.Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	check(t, gltf.NewEncoder(&buf).Encode(doc))
	return buf.Bytes()
}

// upTriangle faces +Z in glTF (toward the viewer of its XY plane).
var upTriangle = prim{positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}}

func near(a, b nt3dmath.Vec3) bool {
	d := a.Sub(b)
	return d.Dot(d) < 1e-8
}

// The caps read the binding limit at decode time.
func TestGLTFCapsFollowLimit(t *testing.T) {
	defer nt3d.SetBindingLimit(nt3d.DefaultBindingLimit)
	if maxPoints() != nt3d.MaxPoints || pieceTriangles() != nt3d.MaxMeshTriangles {
		t.Fatalf("default caps %d %d", maxPoints(), pieceTriangles())
	}
	nt3d.SetBindingLimit(nt3d.MaxBindingLimit)
	if maxPoints() != nt3d.MaxPointIndex || pieceTriangles() != 7_456_540 {
		t.Fatalf("caps at the ceiling %d %d", maxPoints(), pieceTriangles())
	}
}

func TestGLTFTriangle(t *testing.T) {
	data := glb(t, gltfDoc(upTriangle))
	if f, ok := nt3dmesh.FormatOf("x.bin", data); !ok || f != GLTF {
		t.Fatalf("binary glTF detected as %q", f)
	}
	for _, name := range []string{"a.gltf", "a.GLB"} {
		if f, _ := nt3dmesh.FormatOf(name, nil); f != GLTF {
			t.Fatalf("%s is %q", name, f)
		}
	}
	m, err := nt3dmesh.Decode(data, GLTF, &nt3dmesh.Options{Color: color.RGBA{9, 8, 7, 255}, Up: nt3dmesh.YUp})
	check(t, err)
	if len(m.Objects) != 1 || m.Triangles() != 1 || m.Objects[0].Name != "node" {
		t.Fatalf("objects %+v", m.Objects)
	}
	g := m.Objects[0].Geometry
	// Y-up turned Z-up (Options.Up ignored): (0, 1, 0) is (0, 0, 1), and the
	// face's +Z normal is -Y.
	if !near(g.Vertices[2].Position, nt3dmath.Vec3{Z: 1}) || !near(g.Vertices[0].Normal, nt3dmath.Vec3{Y: -1}) {
		t.Fatalf("vertices %+v", g.Vertices)
	}
	if g.Vertices[0].Color != (color.RGBA{9, 8, 7, 255}) || !m.Objects[0].Plain[0] || g.Material != nil {
		t.Fatalf("plain triangle: %+v, plain %v, material %v", g.Vertices[0].Color, m.Objects[0].Plain, g.Material)
	}
	if !g.Bounds.IsValid() {
		t.Fatal("no bounds")
	}
}

// Nodes place meshes by their world transforms; a mesh shown by two nodes
// becomes two objects.
func TestGLTFHierarchy(t *testing.T) {
	doc := gltfDoc(upTriangle)
	s := math.Sqrt(.5)
	doc.Nodes = []*gltf.Node{
		{Name: "parent", Translation: [3]float64{10, 0, 0}, Children: []int{1, 2}},
		{Name: "turned", Mesh: gltf.Index(0), Rotation: [4]float64{0, 0, s, s}, Scale: [3]float64{2, 2, 2}}, // 90° about Z.
		{Name: "moved", Mesh: gltf.Index(0), Matrix: [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 5, 0, 1}},
	}
	m, err := Decode(glb(t, doc), nil)
	check(t, err)
	if len(m.Objects) != 2 || m.Objects[0].Name != "turned" || m.Objects[1].Name != "moved" {
		t.Fatalf("objects %+v", m.Objects)
	}
	// glTF (1,0,0), scaled 2 and turned 90° about Z, is (0,2,0), moved to
	// (10,2,0); Z-up, (10,0,2).
	if p := m.Objects[0].Geometry.Vertices[1].Position; !near(p, nt3dmath.Vec3{X: 10, Z: 2}) {
		t.Fatalf("turned vertex at %v", p)
	}
	// glTF (0,1,0) moved by (10,5,0) is (10,6,0); Z-up, (10,0,6).
	if p := m.Objects[1].Geometry.Vertices[2].Position; !near(p, nt3dmath.Vec3{X: 10, Z: 6}) {
		t.Fatalf("moved vertex at %v", p)
	}
}

// A mirroring transform keeps faces facing out: the winding follows the
// normals the file gives.
func TestGLTFMirror(t *testing.T) {
	p := upTriangle
	p.normals = [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
	doc := gltfDoc(p)
	doc.Nodes[0].Scale = [3]float64{1, 1, -1}
	m, err := Decode(glb(t, doc), nil)
	check(t, err)
	g := m.Objects[0].Geometry
	v := g.Vertices
	a, b, c := v[g.Indices[0]].Position, v[g.Indices[1]].Position, v[g.Indices[2]].Position
	face := b.Sub(a).Cross(c.Sub(a))
	if face.Dot(v[0].Normal) <= 0 {
		t.Fatalf("mirrored face %v against normal %v", face, v[0].Normal)
	}
}

func pngTexture(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < 4; i++ {
		img.SetNRGBA(i%2, i/2, c)
	}
	var buf bytes.Buffer
	check(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestGLTFMaterials(t *testing.T) {
	quad := func(material int) prim {
		return prim{
			positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}},
			indices:   []uint16{0, 1, 2, 0, 2, 3},
			uv:        [][2]float32{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
			material:  gltf.Index(material),
		}
	}
	doc := gltfDoc(quad(0), quad(1), quad(2), quad(3), quad(4), quad(5))
	img, err := modeler.WriteImage(doc, "leaf", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{200, 100, 50, 128})))
	check(t, err)
	doc.Samplers = []*gltf.Sampler{{WrapS: gltf.WrapClampToEdge, WrapT: gltf.WrapClampToEdge}}
	doc.Textures = []*gltf.Texture{{Source: gltf.Index(img)}, {Source: gltf.Index(img), Sampler: gltf.Index(0)}}
	pbr := func(c [4]float64, rough float64, texture *int) *gltf.PBRMetallicRoughness {
		p := &gltf.PBRMetallicRoughness{BaseColorFactor: &c, RoughnessFactor: gltf.Float(rough), MetallicFactor: gltf.Float(0)}
		if texture != nil {
			p.BaseColorTexture = &gltf.TextureInfo{Index: *texture}
		}
		return p
	}
	doc.Materials = []*gltf.Material{
		{Name: "gray", PBRMetallicRoughness: pbr([4]float64{.5, .5, .5, 1}, 1, nil)},
		{Name: "leaf", PBRMetallicRoughness: pbr([4]float64{1, 1, 1, 1}, 1, gltf.Index(0)), AlphaMode: gltf.AlphaMask, AlphaCutoff: gltf.Float(.4), DoubleSided: true},
		{Name: "glass", PBRMetallicRoughness: pbr([4]float64{1, 1, 1, .25}, .2, nil), AlphaMode: gltf.AlphaBlend},
		{Name: "flat", PBRMetallicRoughness: pbr([4]float64{1, 0, 0, 1}, .2, nil), Extensions: gltf.Extensions{"KHR_materials_unlit": map[string]any{}}},
		{Name: "tinted", PBRMetallicRoughness: pbr([4]float64{1, 0, 0, 1}, 1, gltf.Index(1))},
		{Name: "missing texture", PBRMetallicRoughness: pbr([4]float64{1, 1, 1, 1}, 1, gltf.Index(7))},
	}
	m, err := Decode(glb(t, doc), nil)
	check(t, err)
	byName := map[string]nt3dmesh.Object{}
	for _, o := range m.Objects {
		byName[o.Material] = o
	}
	// Linear 0.5 is sRGB 188; glTF materials without KHR_materials_unlit decode as PBR.
	if g := byName["gray"].Geometry; g.Vertices[0].Color != (color.RGBA{188, 188, 188, 255}) || g.Material == nil || g.Material.Shading != nt3d.ShadePBR || g.Material.PBR.Roughness != 1 || g.Material.PBR.Metallic != 0 || byName["gray"].Plain[0] {
		t.Errorf("gray: %v, material %+v", g.Vertices[0].Color, g.Material)
	}
	leaf := byName["leaf"].Geometry
	if m := leaf.Material; m == nil || !m.DoubleSided || m.Shading != nt3d.ShadePBR || m.PBR.Roughness != 1 || m.Alpha != nt3d.AlphaCutout || m.Threshold != .4 || m.Texture == nil || !m.Repeat || m.Tint || m.Phong.Specular != 0 {
		t.Errorf("leaf material %+v", m)
	} else if a := m.Texture.At(0, 0).(color.RGBA).A; a != 128 {
		t.Errorf("leaf texture lost its alpha: %d", a)
	}
	// Without authored normals, flat normals use 3 vertices per triangle: 6 vertices and 6 indices (down from 12).
	if len(leaf.Indices) != 6 || len(leaf.Vertices) != 6 {
		t.Errorf("double-sided leaf copied faces: %d indices, %d vertices (want 6 and 6)", len(leaf.Indices), len(leaf.Vertices))
	}
	if g := byName["glass"].Geometry; g.Material == nil || g.Material.Alpha != nt3d.AlphaTransparent || g.Vertices[0].Color.A != 64 || g.Material.Shading != nt3d.ShadePBR || g.Material.PBR.Roughness != .2 || g.Material.PBR.Metallic != 0 {
		t.Errorf("glass: %+v, color %v", g.Material, g.Vertices[0].Color)
	}
	if g := byName["flat"].Geometry; g.Material == nil || g.Material.Shading != nt3d.ShadeUnlit || g.Material.Shading == nt3d.ShadePBR || g.Material.Phong.Specular != 0 || g.Vertices[0].Color != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("unlit: %+v", g.Material)
	}
	if g := byName["tinted"].Geometry; g.Material == nil || !g.Material.Tint || g.Material.Repeat || g.Vertices[0].Color != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("tinted, clamped: %+v", g.Material)
	}
	if g := byName["missing texture"].Geometry; g.Material == nil || g.Material.Texture != nil || g.Material.Shading != nt3d.ShadePBR || len(m.Warnings) == 0 {
		t.Errorf("missing texture: %+v, warnings %v", g.Material, m.Warnings)
	}
	// Every object must be valid nt3d geometry.
	for _, o := range m.Objects {
		check(t, o.Geometry.Validate())
	}
}

func TestGLTFPBRAndExtensions(t *testing.T) {
	quad := func(material int) prim {
		return prim{
			positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}},
			indices:   []uint16{0, 1, 2, 0, 2, 3},
			uv:        [][2]float32{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
			material:  gltf.Index(material),
		}
	}
	doc := gltfDoc(quad(0), quad(1), quad(2), quad(3), quad(4), quad(5), quad(6))
	mrImg, err := modeler.WriteImage(doc, "mr", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{10, 64, 192, 255})))
	check(t, err)
	occImg, err := modeler.WriteImage(doc, "occ", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{80, 200, 30, 255})))
	check(t, err)
	emImg, err := modeler.WriteImage(doc, "em", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{255, 128, 0, 255})))
	check(t, err)
	doc.Textures = []*gltf.Texture{
		{Source: gltf.Index(mrImg)},
		{Source: gltf.Index(occImg)},
		{Source: gltf.Index(emImg)},
	}
	doc.ExtensionsRequired = []string{
		"KHR_materials_emissive_strength",
		"KHR_materials_ior",
		"KHR_materials_transmission",
		"KHR_materials_volume",
		"KHR_materials_clearcoat",
		"KHR_materials_sheen",
	}
	doc.ExtensionsUsed = doc.ExtensionsRequired
	doc.Materials = []*gltf.Material{
		{
			Name: "packed-orm",
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				MetallicFactor:           gltf.Float(.8),
				RoughnessFactor:          gltf.Float(.35),
				MetallicRoughnessTexture: &gltf.TextureInfo{Index: 0},
			},
			OcclusionTexture: &gltf.OcclusionTexture{Index: gltf.Index(0), Strength: gltf.Float(.6)},
		},
		{
			Name: "separate-orm",
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				MetallicRoughnessTexture: &gltf.TextureInfo{Index: 0},
			},
			OcclusionTexture: &gltf.OcclusionTexture{Index: gltf.Index(1), Strength: gltf.Float(.75)},
		},
		{
			Name:            "hdr-emissive",
			EmissiveFactor:  [3]float64{1, .25, 0},
			EmissiveTexture: &gltf.TextureInfo{Index: 2},
			Extensions: gltf.Extensions{
				"KHR_materials_emissive_strength": map[string]any{"emissiveStrength": 4.5},
			},
		},
		{
			Name: "crystal",
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				MetallicFactor:  gltf.Float(0),
				RoughnessFactor: gltf.Float(.05),
			},
			Extensions: gltf.Extensions{
				"KHR_materials_ior":          map[string]any{"ior": 2.0},
				"KHR_materials_transmission": map[string]any{"transmissionFactor": .9},
				"KHR_materials_volume": map[string]any{
					"thicknessFactor":     1.0,
					"attenuationDistance": 2.0,
					"attenuationColor":    []float64{math.Exp(-1), math.Exp(-2), 1},
				},
			},
		},
		{
			Name: "thin-glass",
			Extensions: gltf.Extensions{
				"KHR_materials_transmission": map[string]any{"transmissionFactor": .8},
				"KHR_materials_volume":       map[string]any{"thicknessFactor": 0.0},
				"KHR_materials_ior":          map[string]any{"ior": 0.0},
			},
			OcclusionTexture: &gltf.OcclusionTexture{Index: gltf.Index(1), Strength: gltf.Float(0)},
		},
		{
			Name: "car-paint-velvet",
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				MetallicFactor:  gltf.Float(.7),
				RoughnessFactor: gltf.Float(.4),
			},
			Extensions: gltf.Extensions{
				"KHR_materials_clearcoat": map[string]any{
					"clearcoatFactor":          .95,
					"clearcoatRoughnessFactor": .08,
				},
				"KHR_materials_sheen": map[string]any{
					"sheenColorFactor":     []float64{.5, .25, 1},
					"sheenRoughnessFactor": .35,
				},
			},
		},
		{
			Name: "unlit-coat-ignored",
			Extensions: gltf.Extensions{
				"KHR_materials_unlit":     map[string]any{},
				"KHR_materials_clearcoat": map[string]any{"clearcoatFactor": 1.0, "clearcoatRoughnessFactor": .2},
				"KHR_materials_sheen":     map[string]any{"sheenColorFactor": []float64{1, 1, 1}, "sheenRoughnessFactor": .5},
			},
		},
	}
	m, err := Decode(glb(t, doc), nil)
	check(t, err)
	if len(m.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", m.Warnings)
	}
	byName := map[string]*nt3d.Material{}
	for _, o := range m.Objects {
		check(t, o.Geometry.Validate())
		byName[o.Material] = o.Geometry.Material
	}

	if mat := byName["packed-orm"]; mat == nil || mat.Shading != nt3d.ShadePBR || mat.PBR.Metallic != .8 || mat.PBR.Roughness != .35 || mat.PBR.ORMMap == nil || mat.PBR.OcclusionStrength != .6 {
		t.Fatalf("packed-orm: %+v", mat)
	} else if c := mat.PBR.ORMMap.At(0, 0).(color.RGBA); c != (color.RGBA{10, 64, 192, 255}) {
		t.Fatalf("packed-orm texel %v, want {10 64 192 255}", c)
	}
	if mat := byName["separate-orm"]; mat == nil || mat.PBR.ORMMap == nil || mat.PBR.OcclusionStrength != .75 {
		t.Fatalf("separate-orm: %+v", mat)
	} else if c := mat.PBR.ORMMap.At(0, 0).(color.RGBA); c != (color.RGBA{80, 64, 192, 255}) {
		t.Fatalf("separate-orm merged texel %v, want {80 64 192 255}", c)
	}
	if mat := byName["hdr-emissive"]; mat == nil || mat.Emission.Map == nil || mat.Emission.Intensity != 4.5 || mat.Emission.Color != (color.RGBA{255, srgb8(.25), 0, 255}) {
		t.Fatalf("hdr-emissive: %+v", mat)
	}
	crystal := byName["crystal"]
	if crystal == nil || crystal.PBR.IOR != 2 || crystal.Transmission.Amount != .9 || math.Abs(float64(crystal.Transmission.Refraction)-.06) > 1e-5 {
		t.Fatalf("crystal optics: %+v", crystal)
	}
	if math.Abs(float64(crystal.Transmission.Absorption.X)-.5) > 1e-4 || math.Abs(float64(crystal.Transmission.Absorption.Y)-1) > 1e-4 || crystal.Transmission.Absorption.Z != 0 {
		t.Fatalf("crystal absorption %v, want {0.5 1 0}", crystal.Transmission.Absorption)
	}
	if thin := byName["thin-glass"]; thin == nil || thin.PBR.IOR != 1 || thin.Transmission.Amount != .8 || thin.Transmission.Refraction != 0 || thin.PBR.ORMMap != nil {
		t.Fatalf("thin-glass: %+v", thin)
	}
	wantSheen := color.RGBA{srgb8(.5), srgb8(.25), 255, 255}
	if cp := byName["car-paint-velvet"]; cp == nil || cp.Shading != nt3d.ShadePBR || cp.PBR.Clearcoat.Amount != .95 || cp.PBR.Clearcoat.Roughness != .08 || cp.PBR.Sheen.Color != wantSheen || cp.PBR.Sheen.Roughness != .35 {
		t.Fatalf("car-paint-velvet: %+v, want sheen %v", cp, wantSheen)
	}
	if unlit := byName["unlit-coat-ignored"]; unlit == nil || unlit.Shading != nt3d.ShadeUnlit || unlit.Shading == nt3d.ShadePBR || unlit.PBR.Clearcoat.Amount != 0 || unlit.PBR.Sheen.Color != (color.RGBA{}) {
		t.Fatalf("unlit-coat-ignored: %+v", unlit)
	}
	// Verify SceneAsset preserves Clearcoat and Sheen materials too.
	s := nt3d.NewScene()
	_, err = m.AddTo(s, nt3d.Root, "ext")
	check(t, err)
	fAsset, err := s.Frame(nt3d.DefaultCamera(), 64, 64)
	check(t, err)
	foundAssetCoatSheen := false
	for di := range fAsset.Draws {
		g := fAsset.Draws[di].Geometry
		if g.Material != nil && g.Material.PBR.Clearcoat.Amount == .95 && g.Material.PBR.Sheen.Color == wantSheen {
			foundAssetCoatSheen = true
		}
	}
	if !foundAssetCoatSheen {
		t.Fatal("SceneAsset did not preserve Clearcoat and Sheen material fields")
	}

	// Malformed or out-of-range extension values must be rejected.
	for _, bad := range []gltf.Extensions{
		{"KHR_materials_emissive_strength": map[string]any{"emissiveStrength": -1.0}},
		{"KHR_materials_ior": map[string]any{"ior": -0.5}},
		{"KHR_materials_transmission": map[string]any{"transmissionFactor": 1.5}},
		{"KHR_materials_volume": map[string]any{"attenuationDistance": 0.0}},
		{"KHR_materials_volume": map[string]any{"attenuationColor": []float64{1, 2}}},
		{"KHR_materials_clearcoat": map[string]any{"clearcoatFactor": -0.1}},
		{"KHR_materials_clearcoat": map[string]any{"clearcoatRoughnessFactor": 1.2}},
		{"KHR_materials_sheen": map[string]any{"sheenColorFactor": []float64{1, 2}}},
		{"KHR_materials_sheen": map[string]any{"sheenColorFactor": []float64{1.2, 0, 0}}},
		{"KHR_materials_sheen": map[string]any{"sheenRoughnessFactor": -0.1}},
	} {
		badDoc := gltfDoc(quad(0))
		badDoc.Materials = []*gltf.Material{{Extensions: bad}}
		if _, err := Decode(glb(t, badDoc), nil); err == nil {
			t.Fatalf("accepted invalid extension %v", bad)
		}
	}
}

// Vertex colors are linear, multiplied by the base color.
func TestGLTFVertexColors(t *testing.T) {
	p := upTriangle
	p.colors = [][4]uint8{{255, 0, 0, 255}, {0, 128, 0, 255}, {0, 0, 0, 255}}
	m, err := Decode(glb(t, gltfDoc(p)), nil)
	check(t, err)
	v := m.Objects[0].Geometry.Vertices
	if v[0].Color != (color.RGBA{255, 0, 0, 255}) || v[1].Color.G != srgb8(128./255) || m.Objects[0].Plain[0] {
		t.Fatalf("colors %v %v, plain %v", v[0].Color, v[1].Color, m.Objects[0].Plain)
	}
}

func TestGLTFModes(t *testing.T) {
	// Strips zigzag across the square; fans go around it.
	zigzag := [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {1, 1, 0}}
	around := [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}
	for _, c := range []struct {
		mode            gltf.PrimitiveMode
		triangles, ends int // Ends: line vertices, or points.
	}{
		{gltf.PrimitiveTriangleStrip, 2, 0},
		{gltf.PrimitiveTriangleFan, 2, 0},
		{gltf.PrimitivePoints, 0, 4},
		{gltf.PrimitiveLines, 0, 4},
		{gltf.PrimitiveLineStrip, 0, 6},
		{gltf.PrimitiveLineLoop, 0, 8},
	} {
		square := zigzag
		if c.mode == gltf.PrimitiveTriangleFan {
			square = around
		}
		m, err := Decode(glb(t, gltfDoc(prim{positions: square, mode: c.mode})), nil)
		check(t, err)
		g := m.Objects[0].Geometry
		if m.Triangles() != c.triangles || len(g.Points)+len(g.Lines) != c.ends {
			t.Errorf("mode %v: %d triangles, %d points, %d line ends", c.mode, m.Triangles(), len(g.Points), len(g.Lines))
		}
		// Every strip and fan triangle faces glTF's +Z: Z-up's -Y.
		for i := 0; i+2 < len(g.Indices); i += 3 {
			a, b, d := g.Vertices[g.Indices[i]].Position, g.Vertices[g.Indices[i+1]].Position, g.Vertices[g.Indices[i+2]].Position
			if b.Sub(a).Cross(d.Sub(a)).Y >= 0 {
				t.Errorf("mode %v: triangle %d faces away", c.mode, i/3)
			}
		}
	}
}

// memFS collects what the encoder writes beside a .gltf.
type memFS map[string]*bytes.Buffer

func (m memFS) Open(name string) (fs.File, error) { return nil, fs.ErrNotExist }
func (m memFS) Create(name string) (io.WriteCloser, error) {
	m[name] = new(bytes.Buffer)
	return nopCloser{m[name]}, nil
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// A .gltf's buffers are side files, read through Options.Open within MaxBytes.
func TestGLTFExternalBuffers(t *testing.T) {
	doc := gltfDoc(upTriangle)
	doc.Buffers[0].URI = "thing data.bin"
	files := memFS{}
	var main bytes.Buffer
	e := gltf.NewEncoderFS(&main, files)
	e.AsBinary = false
	check(t, e.Encode(doc))
	side := map[string][]byte{}
	for name, b := range files {
		side[name] = b.Bytes()
	}
	m, err := Decode(main.Bytes(), &nt3dmesh.Options{Open: opener(side)})
	check(t, err)
	if m.Triangles() != 1 {
		t.Fatalf("%d triangles", m.Triangles())
	}
	_, err = Decode(main.Bytes(), nil)
	fails(t, err, "Options.Open")
	_, err = Decode(main.Bytes(), &nt3dmesh.Options{Open: opener(side), MaxBytes: 8})
	if !errors.Is(err, nt3dmesh.ErrTooLarge) {
		t.Fatalf("over MaxBytes: %v", err)
	}
}

func TestGLTFRefusals(t *testing.T) {
	draco := gltfDoc(upTriangle)
	draco.ExtensionsRequired = []string{"KHR_draco_mesh_compression"}
	_, err := Decode(glb(t, draco), nil)
	fails(t, err, "KHR_draco_mesh_compression")

	cycle := gltfDoc(upTriangle)
	cycle.Nodes = append(cycle.Nodes, &gltf.Node{Children: []int{0}})
	cycle.Nodes[0].Children = []int{1}
	_, err = Decode(glb(t, cycle), nil)
	fails(t, err, "its own ancestor")

	bad := gltfDoc(prim{positions: upTriangle.positions, indices: []uint16{0, 1, 9}})
	_, err = Decode(glb(t, bad), nil)
	fails(t, err, "past its 3 vertices")

	_, err = Decode(glb(t, gltfDoc(upTriangle, upTriangle)), &nt3dmesh.Options{MaxTriangles: 1})
	if !errors.Is(err, nt3dmesh.ErrTooManyTriangles) {
		t.Fatalf("over the budget: %v", err)
	}

	empty := gltfDoc(upTriangle)
	empty.Nodes[0].Mesh = nil
	_, err = Decode(glb(t, empty), nil)
	fails(t, err, "no meshes")

	_, err = Decode([]byte("glTF garbage"), nil)
	fails(t, err, "glTF")

	// Faces a mask drops do not count against the limit.
	clear, solid := [4]uint8{255, 255, 255, 0}, [4]uint8{255, 255, 255, 255}
	masked := gltfDoc(prim{
		positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {2, 0, 0}, {3, 0, 0}, {2, 1, 0}},
		colors:    [][4]uint8{clear, clear, clear, solid, solid, solid},
		material:  gltf.Index(0),
	})
	masked.Materials = []*gltf.Material{{AlphaMode: gltf.AlphaMask, AlphaCutoff: gltf.Float(.5)}}
	m, err := Decode(glb(t, masked), &nt3dmesh.Options{MaxTriangles: 1})
	check(t, err)
	if m.Triangles() != 1 {
		t.Fatalf("%d triangles kept", m.Triangles())
	}

	nan := float32(math.NaN())
	_, err = Decode(glb(t, gltfDoc(prim{positions: upTriangle.positions, normals: [][3]float32{{0, 0, 1}, {nan, 0, 1}, {0, 0, 1}}})), nil)
	fails(t, err, "non-finite normal")

	textured := gltfDoc(prim{positions: upTriangle.positions, uv: [][2]float32{{0, 0}, {nan, 0}, {0, 1}}, material: gltf.Index(0)})
	img, err := modeler.WriteImage(textured, "leaf", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{200, 100, 50, 255})))
	check(t, err)
	textured.Textures = []*gltf.Texture{{Source: gltf.Index(img)}}
	textured.Materials = []*gltf.Material{{PBRMetallicRoughness: &gltf.PBRMetallicRoughness{BaseColorTexture: &gltf.TextureInfo{Index: 0}}}}
	_, err = Decode(glb(t, textured), nil)
	fails(t, err, "non-finite texture coordinate")

	// Points and lines count against caps of their own, across primitives.
	// No option raises those caps, so the error is ErrTooComplex, and not
	// ErrTooManyTriangles, which a larger MaxTriangles would cure.
	defer func(n func() int) { maxPoints = n }(maxPoints)
	maxPoints = func() int { return 10 }
	cloud := make([][3]float32, maxPoints()/2+1)
	_, err = Decode(glb(t, gltfDoc(prim{positions: cloud, mode: gltf.PrimitivePoints}, prim{positions: cloud, mode: gltf.PrimitivePoints})), nil)
	if !errors.Is(err, nt3dmesh.ErrTooComplex) || errors.Is(err, nt3dmesh.ErrTooManyTriangles) {
		t.Fatalf("over the point cap: error %v, want ErrTooComplex", err)
	}
	ends := make([][3]float32, maxLineVertices/2+2)
	_, err = Decode(glb(t, gltfDoc(prim{positions: ends, mode: gltf.PrimitiveLines}, prim{positions: ends, mode: gltf.PrimitiveLines})), nil)
	if !errors.Is(err, nt3dmesh.ErrTooComplex) || errors.Is(err, nt3dmesh.ErrTooManyTriangles) {
		t.Fatalf("over the line cap: error %v, want ErrTooComplex", err)
	}
}

// Decoded glTF adds to a scene like any model.
func TestGLTFAddTo(t *testing.T) {
	m, err := Decode(glb(t, gltfDoc(upTriangle)), nil)
	check(t, err)
	s := nt3d.NewScene()
	_, err = m.AddTo(s, nt3d.Root, "gltf")
	check(t, err)
}

// A primitive larger than one geometry may hold is split into objects of
// the same name, sharing vertices within each.
func TestGLTFSplit(t *testing.T) {
	defer func(n func() int) { pieceTriangles = n }(pieceTriangles)
	pieceTriangles = func() int { return 2 }
	p := prim{
		positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}, {2, 0, 0}, {2, 1, 0}},
		indices:   []uint16{0, 1, 2, 0, 2, 3, 1, 4, 5, 1, 5, 2, 0, 1, 3},
		normals:   [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}},
	}
	m, err := Decode(glb(t, gltfDoc(p)), nil)
	check(t, err)
	if len(m.Objects) != 3 || m.Triangles() != 5 {
		t.Fatalf("%d objects, %d triangles", len(m.Objects), m.Triangles())
	}
	if g := m.Objects[0].Geometry; len(g.Vertices) != 4 || m.Objects[1].Name != m.Objects[0].Name {
		t.Fatalf("first piece shares no vertices: %d", len(g.Vertices))
	}
	for _, o := range m.Objects {
		check(t, o.Geometry.Validate())
	}
}

// A normal map coexists with base color and preserves authored normals.
// Missing vertex normals still get the flat fallback.
func TestGLTFNormalMaps(t *testing.T) {
	for _, authored := range []bool{false, true} {
		p := upTriangle
		p.material = gltf.Index(0)
		p.uv = [][2]float32{{0, 0}, {1, 0}, {0, 1}}
		if authored {
			p.normals = [][3]float32{{.6, 0, .8}, {.6, 0, .8}, {.6, 0, .8}}
		}
		doc := gltfDoc(p, p)
		base, err := modeler.WriteImage(doc, "base", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{200, 100, 50, 255})))
		check(t, err)
		normal, err := modeler.WriteImage(doc, "normal", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{128, 128, 255, 255})))
		check(t, err)
		doc.Textures = []*gltf.Texture{{Source: gltf.Index(base)}, {Source: gltf.Index(normal)}}
		doc.Materials = []*gltf.Material{{NormalTexture: &gltf.NormalTexture{Index: gltf.Index(1), Scale: gltf.Float(.5)}, PBRMetallicRoughness: &gltf.PBRMetallicRoughness{BaseColorTexture: &gltf.TextureInfo{Index: 0}}}}
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		if len(m.Warnings) != 0 {
			t.Fatalf("unexpected normal-map warnings: %v", m.Warnings)
		}
		want := nt3dmath.Vec3{Y: -1}
		if authored {
			want = nt3dmath.Vec3{X: .6, Y: -.8}
		}
		for _, obj := range m.Objects {
			g := obj.Geometry
			for _, v := range g.Vertices {
				if !near(v.Normal, want) {
					t.Fatalf("authored=%v: normal %v, want %v", authored, v.Normal, want)
				}
			}
			if g.Material == nil || g.Material.Texture == nil || g.Material.Normal.Map == nil || g.Material.Normal.Strength != .5 {
				t.Fatal("base texture or normal map lost")
			}
			if c := g.Material.Texture.At(0, 0).(color.RGBA); c != (color.RGBA{200, 100, 50, 255}) {
				t.Fatalf("base texture replaced: %v", c)
			}
		}
	}
}

func TestGLTFNormalMapOptions(t *testing.T) {
	for _, kind := range []string{"normal only", "zero scale", "shared image", "missing UV", "different UV", "transform", "authored tangent"} {
		t.Run(kind, func(t *testing.T) {
			p := upTriangle
			p.material = gltf.Index(0)
			p.uv = [][2]float32{{0, 0}, {1, 0}, {0, 1}}
			doc := gltfDoc(p)
			img, err := modeler.WriteImage(doc, "normal", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{180, 128, 230, 255})))
			check(t, err)
			doc.Textures = []*gltf.Texture{{Source: gltf.Index(img)}}
			normal := &gltf.NormalTexture{Index: gltf.Index(0)}
			material := &gltf.Material{NormalTexture: normal}
			doc.Materials = []*gltf.Material{material}
			wantWarning := ""
			switch kind {
			case "zero scale":
				normal.Scale = gltf.Float(0)
			case "shared image":
				material.PBRMetallicRoughness = &gltf.PBRMetallicRoughness{BaseColorTexture: &gltf.TextureInfo{Index: 0}}
			case "missing UV":
				delete(doc.Meshes[0].Primitives[0].Attributes, gltf.TEXCOORD_0)
				wantWarning = "no TEXCOORD_0"
			case "different UV":
				normal.TexCoord = 1
				material.PBRMetallicRoughness = &gltf.PBRMetallicRoughness{BaseColorTexture: &gltf.TextureInfo{Index: 0}}
				wantWarning = "no TEXCOORD_1"
			case "transform":
				normal.Extensions = gltf.Extensions{"KHR_texture_transform": map[string]any{"offset": []float64{.2, 0}}}
			case "authored tangent":
				doc.Meshes[0].Primitives[0].Attributes[gltf.TANGENT] = modeler.WriteTangent(doc, [][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}, {1, 0, 0, 1}})
			}
			m, err := Decode(glb(t, doc), nil)
			check(t, err)
			g := m.Objects[0].Geometry
			check(t, g.Validate())
			if wantWarning != "" && !strings.Contains(strings.Join(m.Warnings, ";"), wantWarning) {
				t.Fatalf("warnings %v lack %q", m.Warnings, wantWarning)
			}
			if kind == "authored tangent" {
				if len(g.Tangents) != 3 || !near(g.Tangents[0].Direction, nt3dmath.Vec3{X: 1}) || g.Tangents[0].W != 1 {
					t.Fatalf("authored tangents %v", g.Tangents)
				}
				if strings.Contains(strings.Join(m.Warnings, ";"), "tangent") {
					t.Fatalf("authored tangents warned: %v", m.Warnings)
				}
			}
			if wantWarning == "" {
				// A map scaled to nothing is left out: nt3d reads a zero
				// strength as 1.
				if kind == "zero scale" {
					if g.Material != nil && g.Material.Normal.Map != nil {
						t.Fatal("a normal map of zero scale was kept")
					}
					return
				}
				if g.Material == nil || g.Material.Normal.Map == nil {
					t.Fatal("normal map missing")
				}
				if g.Material.Normal.Strength != 1 {
					t.Fatal("normal scale lost")
				}
				if kind == "shared image" && g.Material.Texture == g.Material.Normal.Map {
					t.Fatal("color and vector textures share gamma interpretation")
				}
			} else if g.Material != nil && g.Material.Normal.Map != nil {
				t.Fatal("unsupported map was silently sampled")
			}
		})
	}
}

// normalMapped gives doc one normal-mapped material and its primitives
// that material.
func normalMapped(t *testing.T, doc *gltf.Document) {
	t.Helper()
	img, err := modeler.WriteImage(doc, "normal", "image/png", bytes.NewReader(pngTexture(t, color.NRGBA{128, 128, 255, 255})))
	check(t, err)
	doc.Textures = []*gltf.Texture{{Source: gltf.Index(img)}}
	doc.Materials = []*gltf.Material{{NormalTexture: &gltf.NormalTexture{Index: gltf.Index(0)}}}
	for _, p := range doc.Meshes[0].Primitives {
		p.Material = gltf.Index(0)
	}
}

func TestGLTFTangents(t *testing.T) {
	up := upTriangle
	up.uv = [][2]float32{{0, 0}, {1, 0}, {0, 1}}
	up.normals = [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
	t.Run("generated", func(t *testing.T) {
		doc := gltfDoc(up)
		normalMapped(t, doc)
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		g := m.Objects[0].Geometry
		if len(g.Tangents) != 3 {
			t.Fatalf("generated %d tangents: %v", len(g.Tangents), m.Warnings)
		}
		// V grows up this triangle, so its image hangs upside down: a
		// left-handed frame under glTF's image-up convention.
		for _, tan := range g.Tangents {
			if !near(tan.Direction, nt3dmath.Vec3{X: 1}) || tan.W != -1 {
				t.Fatalf("generated tangent %v", tan)
			}
		}
		if strings.Contains(strings.Join(m.Warnings, ";"), "tangent") {
			t.Fatalf("generation warned: %v", m.Warnings)
		}
	})
	t.Run("mirrored node", func(t *testing.T) {
		doc := gltfDoc(up)
		normalMapped(t, doc)
		doc.Meshes[0].Primitives[0].Attributes[gltf.TANGENT] = modeler.WriteTangent(doc, [][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}, {1, 0, 0, 1}})
		doc.Nodes[0].Scale = [3]float64{1, 1, -1}
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		if len(m.Objects[0].Geometry.Tangents) != 3 {
			t.Fatal("authored tangents lost")
		}
		for _, tan := range m.Objects[0].Geometry.Tangents {
			if !near(tan.Direction, nt3dmath.Vec3{X: 1}) || tan.W != -1 {
				t.Fatalf("mirrored tangent %v", tan)
			}
		}
	})
	t.Run("double sided", func(t *testing.T) {
		doc := gltfDoc(up)
		normalMapped(t, doc)
		doc.Materials[0].DoubleSided = true
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		g := m.Objects[0].Geometry
		if g.Material == nil || !g.Material.DoubleSided {
			t.Fatalf("expected Material.DoubleSided on decoded object, got %+v", g.Material)
		}
		if len(g.Tangents) != len(g.Vertices) || len(g.Vertices) != 3 || len(g.Indices) != 3 {
			t.Fatalf("%d tangents, %d vertices, %d indices; want 3 each without face duplication", len(g.Tangents), len(g.Vertices), len(g.Indices))
		}
		for i, v := range g.Vertices {
			if v.Normal.Y >= 0 || g.Tangents[i].W != -1 {
				t.Fatalf("vertex %d (normal %v) W %v, want front-facing -Y normal and W -1", i, v.Normal, g.Tangents[i].W)
			}
		}
	})
	t.Run("seam split", func(t *testing.T) {
		p := prim{positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {1, 1, 0}}, indices: []uint16{0, 1, 2, 1, 3, 2}, uv: [][2]float32{{0, 0}, {1, 0}, {0, 1}, {0, 0}}, normals: [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}}}
		doc := gltfDoc(p)
		normalMapped(t, doc)
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		g := m.Objects[0].Geometry
		if len(g.Vertices) != 6 || len(g.Tangents) != 6 {
			t.Fatalf("%d vertices, %d tangents, want the seam split", len(g.Vertices), len(g.Tangents))
		}
		for f, want := range []float32{-1, 1} {
			for k := range 3 {
				if w := g.Tangents[g.Indices[3*f+k]].W; w != want {
					t.Fatalf("face %d corner %d W %v, want %v", f, k, w, want)
				}
			}
		}
		check(t, g.Validate())
	})
	t.Run("bad tangent", func(t *testing.T) {
		doc := gltfDoc(up)
		normalMapped(t, doc)
		doc.Meshes[0].Primitives[0].Attributes[gltf.TANGENT] = modeler.WriteTangent(doc, [][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}})
		m, err := Decode(glb(t, doc), nil)
		check(t, err)
		if !strings.Contains(strings.Join(m.Warnings, ";"), "unreadable tangents") {
			t.Fatalf("warnings %v", m.Warnings)
		}
		if len(m.Objects[0].Geometry.Tangents) != 3 {
			t.Fatal("tangents not generated after bad data")
		}
	})
}

// Generated frames agree with authored ones under glTF's convention: a
// quad textured upright (V down the image as Y rises) carries +X, W +1.
func TestGLTFGeneratedMatchesAuthored(t *testing.T) {
	p := prim{positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}, indices: []uint16{0, 1, 2, 0, 2, 3}, uv: [][2]float32{{0, 1}, {1, 1}, {1, 0}, {0, 0}}, normals: [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}}}
	doc := gltfDoc(p)
	normalMapped(t, doc)
	generated, err := Decode(glb(t, doc), nil)
	check(t, err)
	doc.Meshes[0].Primitives[0].Attributes[gltf.TANGENT] = modeler.WriteTangent(doc, [][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}, {1, 0, 0, 1}, {1, 0, 0, 1}})
	authored, err := Decode(glb(t, doc), nil)
	check(t, err)
	g, a := generated.Objects[0].Geometry, authored.Objects[0].Geometry
	if len(g.Tangents) != 4 || len(a.Tangents) != 4 {
		t.Fatalf("%d generated, %d authored tangents", len(g.Tangents), len(a.Tangents))
	}
	for i := range g.Tangents {
		if !near(g.Tangents[i].Direction, a.Tangents[i].Direction) || g.Tangents[i].W != a.Tangents[i].W {
			t.Fatalf("vertex %d: generated %v, authored %v", i, g.Tangents[i], a.Tangents[i])
		}
	}
}

// The occlusion-roughness-metallic packer reads source images a pixel at a
// time. Each kind of image gives the pixel the image package's own NRGBA
// conversion does, without boxing a color to get it.
func TestNRGBAPixelMatchesTheStandardConversion(t *testing.T) {
	rect := image.Rect(0, 0, 8, 6)
	ycbcr := image.NewYCbCr(rect, image.YCbCrSubsampleRatio420)
	alpha := image.NewNYCbCrA(rect, image.YCbCrSubsampleRatio420)
	premul := image.NewRGBA(rect)
	gray := image.NewGray(rect)
	wide := image.NewNRGBA64(rect)
	for i := range ycbcr.Y {
		ycbcr.Y[i], alpha.Y[i], alpha.A[i], gray.Pix[i] = byte(i*37), byte(i*11), byte(i*53), byte(i*29)
	}
	for i := range ycbcr.Cb {
		ycbcr.Cb[i], ycbcr.Cr[i], alpha.Cb[i], alpha.Cr[i] = byte(i*71), byte(i*13), byte(i*91), byte(i*7)
	}
	for i := 0; i < len(premul.Pix); i += 4 {
		a := byte(i * 5)
		premul.Pix[i], premul.Pix[i+1], premul.Pix[i+2], premul.Pix[i+3] = a/2, a/3, a, a
	}
	for i := range wide.Pix {
		wide.Pix[i] = byte(i * 17)
	}
	straight := image.NewNRGBA(rect)
	for i := range straight.Pix {
		straight.Pix[i] = byte(i * 23)
	}
	// An image of a kind with no accessor here, whose colors are already straight alpha.
	other := struct{ image.Image }{straight}
	for name, img := range map[string]image.Image{"YCbCr": ycbcr, "NYCbCrA": alpha, "RGBA": premul, "Gray": gray, "NRGBA64": wide, "other": other} {
		for y := range rect.Dy() {
			for x := range rect.Dx() {
				want := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				if got := nrgbaPixel(img, rect, x, y); got != want {
					t.Fatalf("%s at %d,%d: %v, the image converts to %v", name, x, y, got, want)
				}
			}
		}
		if name != "NRGBA64" && name != "other" {
			if allocs := testing.AllocsPerRun(50, func() { _ = nrgbaPixel(img, rect, 3, 2) }); allocs != 0 {
				t.Errorf("%s: %v allocations for one pixel", name, allocs)
			}
		}
	}
}

// A hierarchy deeper than the decoder walks is refused with ErrTooComplex:
// no option raises that limit, and ErrTooLarge would tell a caller to raise
// MaxBytes, which cannot help.
func TestGLTFHierarchyTooDeepIsTooComplex(t *testing.T) {
	doc := gltfDoc(upTriangle)
	mesh := doc.Nodes[0].Mesh
	doc.Nodes[0].Mesh = nil
	for i := 1; i <= 1100; i++ {
		doc.Nodes[i-1].Children = []int{i}
		doc.Nodes = append(doc.Nodes, &gltf.Node{})
	}
	doc.Nodes[len(doc.Nodes)-1].Mesh = mesh
	_, err := Decode(glb(t, doc), nil)
	if !errors.Is(err, nt3dmesh.ErrTooComplex) || errors.Is(err, nt3dmesh.ErrTooLarge) {
		t.Fatalf("1100 levels: error %v, want ErrTooComplex and not ErrTooLarge", err)
	}
}

// Double-sided glTF materials set Material.DoubleSided without duplicating
// faces: MaxTriangles budgets count authored faces once, Model.Triangles and
// Model.DrawnTriangles distinguish authored from two-sided faces, deformed
// assets stay half the size, and KHR_materials_variants can toggle doubleSided
// across shared instances without warnings.
func TestDoubleSidedGLTFWithoutCopyingFaces(t *testing.T) {
	// 1. Two-triangle quad with doubleSided: true fits under MaxTriangles: 2 in both
	// full and AssetOnly decodes, and reports 2 authored / 4 drawn triangles.
	quadDoc := gltfDoc(prim{
		positions: [][3]float32{{-1, 0, -1}, {1, 0, -1}, {1, 0, 1}, {-1, 0, 1}},
		normals:   [][3]float32{{0, 1, 0}, {0, 1, 0}, {0, 1, 0}, {0, 1, 0}},
		indices:   []uint16{0, 2, 1, 0, 3, 2},
	})
	quadDoc.Materials = []*gltf.Material{{
		Name:        "DoubleCanopy",
		DoubleSided: true,
		PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
			BaseColorFactor: &[4]float64{0.2, 0.7, 0.4, 1},
			MetallicFactor:  gltf.Float(0),
			RoughnessFactor: gltf.Float(0.6),
		},
	}}
	quadDoc.Meshes[0].Primitives[0].Material = gltf.Index(0)
	quadGLB := glb(t, quadDoc)

	m, err := Decode(quadGLB, &nt3dmesh.Options{MaxTriangles: 2})
	check(t, err)
	if m.Triangles() != 2 || m.DrawnTriangles() != 4 {
		t.Fatalf("Triangles()=%d DrawnTriangles()=%d, want 2 and 4", m.Triangles(), m.DrawnTriangles())
	}
	if _, err := Decode(quadGLB, &nt3dmesh.Options{MaxTriangles: 1}); !errors.Is(err, nt3dmesh.ErrTooManyTriangles) {
		t.Fatalf("2-triangle doubleSided quad under MaxTriangles=1: err=%v, want ErrTooManyTriangles", err)
	}
	only, err := Decode(quadGLB, &nt3dmesh.Options{AssetOnly: true, MaxTriangles: 2})
	check(t, err)
	if only.Asset == nil || only.Asset.Triangles() != 2 {
		t.Fatalf("AssetOnly doubleSided Asset.Triangles()=%d, want 2", only.Asset.Triangles())
	}

	// 2. Deformed double-sided fixture (testdata/animated.gltf: 6 authored vertices, 4 authored triangles).
	animBytes, err := os.ReadFile("testdata/animated.gltf")
	check(t, err)
	animModel, err := Decode(animBytes, &nt3dmesh.Options{MaxTriangles: 4})
	check(t, err)
	if animModel.Triangles() != 4 || animModel.DrawnTriangles() != 8 || len(animModel.Objects[0].Geometry.Vertices) != 6 {
		t.Fatalf("animated.gltf: tris=%d drawn=%d verts=%d, want 4, 8, 6", animModel.Triangles(), animModel.DrawnTriangles(), len(animModel.Objects[0].Geometry.Vertices))
	}
	if mat := animModel.Objects[0].Geometry.Material; mat == nil || !mat.DoubleSided {
		t.Fatalf("animated.gltf missing Material.DoubleSided: %+v", mat)
	}

	// 3. KHR_materials_variants switching between single-sided and double-sided materials
	// emits zero warnings, keeps SharedGeometry, and renders back faces only on the double-sided variant.
	varDoc := gltfDoc(prim{
		positions: [][3]float32{{-1, -1, 0}, {1, -1, 0}, {1, 1, 0}, {-1, 1, 0}},
		normals:   [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}},
		indices:   []uint16{0, 1, 2, 0, 2, 3},
	})
	varDoc.ExtensionsUsed = []string{"KHR_materials_variants"}
	varDoc.Extensions = gltf.Extensions{
		"KHR_materials_variants": map[string]any{
			"variants": []map[string]any{
				{"name": "Single"},
				{"name": "TwoSided"},
			},
		},
	}
	varDoc.Materials = []*gltf.Material{
		{
			Name:        "OneWay",
			DoubleSided: false,
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				BaseColorFactor: &[4]float64{0.9, 0.2, 0.2, 1},
				MetallicFactor:  gltf.Float(0),
				RoughnessFactor: gltf.Float(0.5),
			},
		},
		{
			Name:        "BothWays",
			DoubleSided: true,
			PBRMetallicRoughness: &gltf.PBRMetallicRoughness{
				BaseColorFactor: &[4]float64{0.2, 0.85, 0.3, 1},
				MetallicFactor:  gltf.Float(0),
				RoughnessFactor: gltf.Float(0.5),
			},
		},
	}
	varDoc.Meshes[0].Primitives[0].Material = gltf.Index(0)
	varDoc.Meshes[0].Primitives[0].Extensions = gltf.Extensions{
		"KHR_materials_variants": map[string]any{
			"mappings": []map[string]any{
				{"material": 0, "variants": []int{0}},
				{"material": 1, "variants": []int{1}},
			},
		},
	}
	varModel, err := Decode(glb(t, varDoc), nil)
	check(t, err)
	if len(varModel.Warnings) != 0 {
		t.Fatalf("unexpected warnings on doubleSided material variant: %v", varModel.Warnings)
	}
	sc := nt3d.NewScene()
	bg := color.RGBA{12, 14, 18, 255}
	sc.SetLook(nt3d.Look{Background: bg, Lighting: nt3d.DefaultLighting()})
	root, err := varModel.AddTo(sc, nt3d.Root, "panel")
	check(t, err)

	// In glTF Y-up -> nt3d Z-up: glTF +Z normal becomes nt3d -Y normal, so Azimuth 90 (+Y looking -Y) views the back face.
	backCam := nt3d.DefaultCamera()
	backCam.Projection = nt3d.Perspective
	backCam.Distance = 2.5
	backCam.Elevation = 0
	backCam.Azimuth = 90

	fDefault, err := sc.Frame(backCam, 48, 48)
	check(t, err)
	if fDefault.Draws[0].Shared == 0 || fDefault.Draws[0].Geometry.Material.DoubleSided {
		t.Fatalf("default variant should be shared and single-sided: shared=%d mat=%+v", fDefault.Draws[0].Shared, fDefault.Draws[0].Geometry.Material)
	}
	imgDefault, err := nt3d.NewSoftwareRenderer().Render(fDefault)
	check(t, err)
	if got := imgDefault.(*image.RGBA).RGBAAt(24, 24); got != bg {
		t.Fatalf("single-sided variant drew back face: %v != %v", got, bg)
	}

	check(t, sc.SetMaterialVariant(root, "TwoSided"))
	fTwo, err := sc.Frame(backCam, 48, 48)
	check(t, err)
	if fTwo.Draws[0].Shared != fDefault.Draws[0].Shared || !fTwo.Draws[0].Geometry.Material.DoubleSided {
		t.Fatalf("TwoSided variant lost SharedGeometry or DoubleSided: shared=%d mat=%+v", fTwo.Draws[0].Shared, fTwo.Draws[0].Geometry.Material)
	}
	imgTwo, err := nt3d.NewSoftwareRenderer().Render(fTwo)
	check(t, err)
	if got := imgTwo.(*image.RGBA).RGBAAt(24, 24); got.G <= got.R || got == bg {
		t.Fatalf("TwoSided variant did not draw back face: %v", got)
	}
}

// The glTF asset's copyright reaches the model as written, with no trimming
// or splitting; a model without one has none.
func TestDecodeCopyright(t *testing.T) {
	for _, tc := range []struct{ name, copyright string }{
		{"written", "A; B"},
		{"absent", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := gltfDoc(upTriangle)
			doc.Asset.Copyright = tc.copyright
			m, err := Decode(glb(t, doc), nil)
			check(t, err)
			if m.Copyright != tc.copyright {
				t.Fatalf("Copyright = %q, want %q", m.Copyright, tc.copyright)
			}
		})
	}
}
