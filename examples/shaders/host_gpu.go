// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"image"
	"image/color"
	"strings"

	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d"
	nt3dclod "nimbleterminal.dev/nt3d/clod"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// hostGPUExtras holds scratch buffers used during the "cloud" demo so browser
// WGSL compilers also verify GPUPointRecordWGSL, GPUBoxRecordWGSL, indirect
// clamp shaders, indexed GPU point pipelines, GPU pick shaders, layered
// 2D texture-array scene/shadow/pick/OIT/hook shaders, what is drawn for its
// depth alone (holdouts, and the shadows of cutouts and clipped meshes), and
// the compute shader that selects clustered points, and a draw of its choice.
type hostGPUExtras struct {
	dev     *wgpu.Device
	points  *nt3dclod.GPU
	buffers []*wgpu.Buffer
	module  *wgpu.ShaderModule
	scene   *nt3d.Scene
	frames  int
}

const hostRecordVerifyWGSL = nt3d.GPUPointRecordWGSL + "\n" + nt3d.GPUBoxRecordWGSL + `
@group(0) @binding(0) var<storage, read_write> pt_out: array<GPUPointRecord>;
@group(0) @binding(1) var<storage, read_write> box_out: array<GPUBoxRecord>;

@compute @workgroup_size(1)
fn verify_records() {
	pt_out[0] = pack_gpu_point(vec3<f32>(0.0, 0.0, 0.0), 3.0, vec4<f32>(1.0, 0.5, 0.2, 1.0));
	box_out[0] = pack_gpu_box(vec3<f32>(-0.2, -0.2, -0.2), vec3<f32>(0.4, 0.4, 0.4), vec4<f32>(0.2, 0.6, 1.0, 1.0), 9u);
}
`

func newHostGPUExtras(dev *wgpu.Device) (*hostGPUExtras, error) {
	mod, err := dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{
		Label: "nt3d_host_record_verify",
		WGSL:  hostRecordVerifyWGSL,
	})
	if err != nil {
		return nil, err
	}
	ex := &hostGPUExtras{dev: dev, module: mod, scene: nt3d.NewScene()}
	mkBuf := func(label string, size uint64) (*wgpu.Buffer, error) {
		b, err := dev.CreateBuffer(&wgpu.BufferDescriptor{
			Label: label,
			Size:  size,
			Usage: wgpu.BufferUsageStorage | wgpu.BufferUsageCopyDst,
		})
		if err != nil {
			return nil, err
		}
		ex.buffers = append(ex.buffers, b)
		return b, nil
	}
	ptRec, err := mkBuf("pt_rec", nt3d.GPUPointRecordBytes)
	if err != nil {
		ex.release()
		return nil, err
	}
	ptItems, err := mkBuf("pt_items", 4)
	if err != nil {
		ex.release()
		return nil, err
	}
	ptInd, err := mkBuf("pt_ind", nt3d.GPUPointIndirectBytes)
	if err != nil {
		ex.release()
		return nil, err
	}
	boxRec, err := mkBuf("box_rec", nt3d.GPUBoxRecordBytes)
	if err != nil {
		ex.release()
		return nil, err
	}
	raw, err := nt3d.EncodeGPUPointRecords(nil, []nt3d.Point{
		{Position: nt3dmath.Vec3{}, Radius: 3, Color: color.RGBA{255, 180, 90, 255}, Datum: 7},
	}, nt3d.PixelUnits)
	if err != nil {
		ex.release()
		return nil, err
	}
	if err := dev.Queue().WriteBuffer(ptRec, 0, raw); err != nil {
		ex.release()
		return nil, err
	}
	if err := dev.Queue().WriteBuffer(ptInd, 0, []byte{6, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		ex.release()
		return nil, err
	}
	var bounds nt3dmath.AABB
	bounds.Include(nt3dmath.Vec3{X: -1, Y: -1, Z: -1})
	bounds.Include(nt3dmath.Vec3{X: 1, Y: 1, Z: 1})
	gp := &nt3d.GPUPoints{
		Records:       ptRec,
		Items:         ptItems,
		Indirect:      ptInd,
		Capacity:      1,
		ItemsCapacity: 1,
		Bounds:        bounds,
	}
	gb := &nt3d.GPUBoxes{
		Records:  boxRec,
		Indirect: ptInd,
		Capacity: 1,
		Bounds:   bounds,
	}
	if _, err := ex.scene.SetGeometry("gpu_pts_opaque", nt3d.Geometry{
		PointStyle: nt3d.PointStyle{Shape: nt3d.SoftPoint, Units: nt3d.PixelUnits, Blend: nt3d.OpaqueBlend},
		GPUPoints:  gp,
	}); err != nil {
		ex.release()
		return nil, err
	}
	if _, err := ex.scene.SetGeometry("gpu_pts_add", nt3d.Geometry{
		PointStyle: nt3d.PointStyle{Shape: nt3d.SoftPoint, Units: nt3d.PixelUnits, Blend: nt3d.AdditiveBlend},
		GPUPoints:  gp,
	}); err != nil {
		ex.release()
		return nil, err
	}
	if _, err := ex.scene.SetGeometry("gpu_boxes", nt3d.Geometry{GPUBoxes: gb}); err != nil {
		ex.release()
		return nil, err
	}
	if err := addLayeredShaderExtras(ex.scene); err != nil {
		ex.release()
		return nil, err
	}
	if err := addDepthOnlyExtras(ex.scene); err != nil {
		ex.release()
		return nil, err
	}
	if err := ex.addSelectedPoints(mkBuf); err != nil {
		ex.release()
		return nil, err
	}
	return ex, nil
}

// addSelectedPoints adds points that the clod package's compute shader picks
// from every frame.
func (ex *hostGPUExtras) addSelectedPoints(mkBuf func(label string, size uint64) (*wgpu.Buffer, error)) error {
	points := make([]nt3d.Point, 64)
	positions := make([]nt3dmath.Vec3, len(points))
	var bounds nt3dmath.AABB
	for i := range points {
		positions[i] = nt3dmath.Vec3{X: float32(i%4)*0.1 - 0.2, Y: float32(i/4%4)*0.1 - 0.2, Z: float32(i/16)*0.1 - 0.2}
		points[i] = nt3d.Point{Position: positions[i], Radius: 2, Color: color.RGBA{R: 120, G: 200, B: 255, A: 255}}
		bounds.Include(positions[i])
	}
	set, err := nt3dclod.Build(positions, nt3dclod.Options{ClusterSize: 16})
	if err != nil {
		return err
	}
	if ex.points, err = nt3dclod.NewGPU(ex.dev); err != nil {
		return err
	}
	if err := ex.points.Upload(ex.dev, set); err != nil {
		return err
	}
	raw, err := nt3d.EncodeGPUPointRecords(nil, points, nt3d.PixelUnits)
	if err != nil {
		return err
	}
	records, err := mkBuf("clod_rec", uint64(len(raw)))
	if err != nil {
		return err
	}
	if err := ex.dev.Queue().WriteBuffer(records, 0, raw); err != nil {
		return err
	}
	_, err = ex.scene.SetGeometry("clod_pts", nt3d.Geometry{
		PointStyle: nt3d.PointStyle{Shape: nt3d.HardPoint, Units: nt3d.PixelUnits, Blend: nt3d.OpaqueBlend},
		GPUPoints:  &nt3d.GPUPoints{Records: records, Items: ex.points.Items(), Indirect: ex.points.Indirect(), Capacity: uint32(len(points)), Bounds: bounds},
	})
	return err
}

// addDepthOnlyExtras adds what a pass draws with a fragment stage that gives
// no color, which a browser takes only from a pipeline that says so.
func addDepthOnlyExtras(scene *nt3d.Scene) error {
	leaf := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	leaf.SetNRGBA(0, 0, color.NRGBA{R: 90, G: 160, B: 70, A: 255})
	leaf.SetNRGBA(1, 1, color.NRGBA{R: 90, G: 160, B: 70, A: 255})
	tex, err := nt3d.NewTexture(leaf)
	if err != nil {
		return err
	}
	for name, material := range map[string]*nt3d.Material{
		"holdout":         {Shading: nt3d.ShadeUnlit, Alpha: nt3d.AlphaHoldout},
		"holdout_double":  {Shading: nt3d.ShadeUnlit, Alpha: nt3d.AlphaHoldout, DoubleSided: true},
		"cutout":          {Alpha: nt3d.AlphaCutout, Texture: tex},
		"cutout_double":   {Alpha: nt3d.AlphaCutout, Texture: tex, DoubleSided: true},
		"clipped":         {},
		"clipped_double":  {DoubleSided: true},
		"clipped_texture": {Texture: tex},
	} {
		g, err := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}, Material: material})
		if err != nil {
			return err
		}
		id, err := scene.SetGeometry("depth_"+name, g)
		if err != nil {
			return err
		}
		if strings.HasPrefix(name, "clipped") {
			if err := scene.SetNodeClip(id, []nt3d.ClipPlane{{Normal: nt3dmath.Vec3{X: 1}}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func addLayeredShaderExtras(scene *nt3d.Scene) error {
	scene.SetLook(nt3d.Look{
		Lighting: nt3d.Lighting{
			Lights: []nt3d.Light{{
				Kind:      nt3d.DirectionalLight,
				Direction: nt3dmath.Vec3{X: -0.4, Y: -0.5, Z: -0.7},
				Color:     color.RGBA{R: 255, G: 255, B: 255, A: 255},
				Intensity: 1.4,
				Shadows:   true,
			}},
		},
	})
	solid := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	albedo, err := nt3d.NewTextureArray([]image.Image{
		solid(color.NRGBA{R: 200, G: 95, B: 70, A: 255}),
		solid(color.NRGBA{R: 80, G: 110, B: 150, A: 220}),
	}, nt3d.TextureOptions{GPUMipmaps: true})
	if err != nil {
		return err
	}
	normals, err := nt3d.NewNormalMapArray([]image.Image{
		solid(color.NRGBA{R: 128, G: 128, B: 255, A: 255}),
		solid(color.NRGBA{R: 150, G: 128, B: 245, A: 255}),
	}, nt3d.TextureOptions{})
	if err != nil {
		return err
	}
	orm, err := nt3d.NewORMMapArray([]image.Image{
		solid(color.NRGBA{R: 255, G: 180, B: 25, A: 255}),
		solid(color.NRGBA{R: 230, G: 110, B: 90, A: 255}),
	}, nt3d.TextureOptions{})
	if err != nil {
		return err
	}
	layers, err := nt3d.NewLayerTable([]nt3d.LayerStyle{
		{Roughness: 0.9, OutlineWidth: 1.2, OutlineColor: color.RGBA{R: 28, G: 32, B: 38, A: 255}},
		{Roughness: 0.5, NoNormal: true, OutlineWidth: 2.0, OutlineColor: color.RGBA{R: 72, G: 44, B: 30, A: 255}},
	})
	if err != nil {
		return err
	}
	hook, err := nt3d.NewMaterialShader(
		`fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> { return vec4<f32>(in.color.rgb * 0.95, in.color.a); }`,
		func(in nt3d.MaterialColorInput) [4]float32 {
			return [4]float32{in.Color[0] * 0.95, in.Color[1] * 0.95, in.Color[2] * 0.95, in.Color[3]}
		},
	)
	if err != nil {
		return err
	}
	quadMesh := func(z float32, mat *nt3d.Material) nt3d.Geometry {
		white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
		n := nt3dmath.Vec3{Z: 1}
		return nt3d.Geometry{
			Vertices: []nt3d.Vertex{
				{Position: nt3dmath.Vec3{X: -0.6, Y: -0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0, Y: -0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0, Y: 0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: -0.6, Y: 0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0, Y: -0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0.6, Y: -0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0.6, Y: 0.3, Z: z}, Normal: n, Color: white},
				{Position: nt3dmath.Vec3{X: 0, Y: 0.3, Z: z}, Normal: n, Color: white},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
			UV: []nt3d.UV{
				{U: 0, V: 1}, {U: 1, V: 1}, {U: 1, V: 0}, {U: 0, V: 0},
				{U: 0, V: 1}, {U: 1, V: 1}, {U: 1, V: 0}, {U: 0, V: 0},
			},
			Layer:    []uint16{0, 0, 0, 0, 1, 1, 1, 1},
			Material: mat,
		}
	}
	cutoutMesh := quadMesh(-0.2, &nt3d.Material{
		Shading: nt3d.ShadePBR,
		Alpha:   nt3d.AlphaCutout,
		Texture: albedo,
		Repeat:  true,
		Normal:  nt3d.NormalStyle{Map: normals},
		PBR:     nt3d.PBRStyle{Roughness: 1, Metallic: 0.4, ORMMap: orm, ORMRepeat: true},
		Layers:  layers,
	})
	cutoutMesh.Outline = nt3d.OutlineStyle{Width: 1.5, Color: color.RGBA{R: 20, G: 20, B: 25, A: 255}, Crease: 35}
	if _, err := scene.SetGeometry("layered_cutout", cutoutMesh); err != nil {
		return err
	}
	opaqueCreaseMesh := quadMesh(-0.28, &nt3d.Material{
		Shading: nt3d.ShadePBR,
		Texture: albedo,
		Repeat:  true,
		PBR:     nt3d.PBRStyle{Roughness: 0.85},
		Layers:  layers,
	})
	opaqueCreaseMesh.Outline = nt3d.OutlineStyle{Width: 1.5, Color: color.RGBA{R: 20, G: 20, B: 25, A: 255}, Crease: 35}
	if _, err := scene.SetGeometry("layered_opaque_crease", opaqueCreaseMesh); err != nil {
		return err
	}
	if _, err := scene.SetGeometry("layered_hook", quadMesh(-0.35, &nt3d.Material{
		Shading: nt3d.ShadePBR,
		Texture: albedo,
		Repeat:  true,
		PBR:     nt3d.PBRStyle{Roughness: 0.8},
		Layers:  layers,
		Shader:  hook,
	})); err != nil {
		return err
	}
	if _, err := scene.SetGeometry("layered_blend", quadMesh(0.1, &nt3d.Material{
		Shading: nt3d.ShadePBR,
		Alpha:   nt3d.AlphaTransparent,
		Texture: albedo,
		Repeat:  true,
		Normal:  nt3d.NormalStyle{Map: normals},
		PBR:     nt3d.PBRStyle{Roughness: 0.7, ORMMap: orm, ORMRepeat: true},
		Layers:  layers,
	})); err != nil {
		return err
	}
	return nil
}

func (ex *hostGPUExtras) done() bool {
	return ex == nil || ex.frames >= 2
}

func (ex *hostGPUExtras) encodeNext(session *nt3d.GPUSession, f *nt3dhost.Frame) error {
	if ex.done() {
		return nil
	}
	step := ex.frames
	ex.frames++
	if step > 0 {
		_ = session.MarkSubmitted()
		_ = session.PollPick()
	}
	frame, err := ex.scene.Frame(nt3d.DefaultCamera(), f.Size.Width, f.Size.Height)
	if err != nil {
		return err
	}
	frame.OIT = step == 1
	target := nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height}
	if step == 0 {
		if _, err := session.RequestPick(nt3d.GPUTarget{Width: f.Size.Width, Height: f.Size.Height}, f.Size.Width/2, f.Size.Height/2); err != nil {
			return err
		}
	}
	view := nt3dclod.View{Matrix: frame.Matrix, Eye: frame.Eye, Perspective: frame.Perspective, Width: frame.Width, Height: frame.Height, Margin: 2}
	if err := ex.points.Encode(ex.dev, f.Encoder, view, []nt3dclod.Level{{Range: 4, Fraction: 1}, {Fraction: 0.5}}, 6); err != nil {
		return err
	}
	return session.Encode(frame, f.Encoder, target)
}

func (ex *hostGPUExtras) release() {
	if ex == nil {
		return
	}
	for _, b := range ex.buffers {
		b.Release()
	}
	ex.buffers = nil
	if ex.points != nil {
		ex.points.Release()
		ex.points = nil
	}
	if ex.module != nil {
		ex.module.Release()
		ex.module = nil
	}
}
