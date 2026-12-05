// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"image/color"

	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d"
	nt3dhost "nimbleterminal.dev/nt3d/host"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// hostGPUExtras holds scratch buffers used during the "cloud" demo so browser
// WGSL compilers also verify GPUPointRecordWGSL, GPUBoxRecordWGSL, indirect
// clamp shaders, indexed GPU point pipelines, and GPU pick shaders.
type hostGPUExtras struct {
	buffers []*wgpu.Buffer
	module  *wgpu.ShaderModule
	scene   *nt3d.Scene
	drawn   bool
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
	ex := &hostGPUExtras{module: mod, scene: nt3d.NewScene()}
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
	return ex, nil
}

func (ex *hostGPUExtras) encodeOnce(session *nt3d.GPUSession, f *nt3dhost.Frame) error {
	if ex == nil || ex.drawn {
		return nil
	}
	ex.drawn = true
	frame, err := ex.scene.Frame(nt3d.DefaultCamera(), f.Size.Width, f.Size.Height)
	if err != nil {
		return err
	}
	target := nt3d.GPUTarget{Color: f.Target, Format: f.Format, Width: f.Size.Width, Height: f.Size.Height}
	if _, err := session.RequestPick(nt3d.GPUTarget{Width: f.Size.Width, Height: f.Size.Height}, f.Size.Width/2, f.Size.Height/2); err != nil {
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
	if ex.module != nil {
		ex.module.Release()
		ex.module = nil
	}
}
