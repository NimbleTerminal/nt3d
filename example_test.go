// Copyright (c) 2026 Neomantra Corp.

package nt3d_test

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
)

// rgba is a pixel of a rendered image.
func rgba(img image.Image, x, y int) color.RGBA {
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

// ball is a sphere painted one flat, unlit color.
func ball(c color.RGBA) nt3d.Geometry {
	g, err := nt3d.BuildSphere(nt3d.Sphere{Radius: .7, Segments: 24, Rings: 12, Color: c, Material: &nt3d.Material{Shading: nt3d.ShadeUnlit}})
	if err != nil {
		panic(err)
	}
	return g
}

// The whole pipeline: a Scene holds nodes, a Frame is a snapshot of it
// through a camera, and a Renderer turns the frame into an image. The scene
// may be edited again as soon as the frame is taken.
func Example() {
	scene := nt3d.NewScene()
	if _, err := scene.SetGeometry("ball", ball(color.RGBA{R: 230, G: 120, B: 40, A: 255})); err != nil {
		panic(err)
	}

	frame, err := scene.StillFrame(nt3d.DefaultCamera(), 64, 48)
	if err != nil {
		panic(err)
	}
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()
	img, err := renderer.Render(frame)
	if err != nil {
		panic(err)
	}

	fmt.Println("image:", img.Bounds().Dx(), "by", img.Bounds().Dy())
	fmt.Println("center:", rgba(img, 32, 24))
	fmt.Println("corner is the background:", rgba(img, 0, 0) == frame.Background)
	// Output:
	// image: 64 by 48
	// center: {230 120 40 255}
	// corner is the background: true
}

// A frame is a list of draws, in the order they are drawn. Nodes are drawn in
// the order they were added unless they are given a DrawOrder; a group's
// order places everything under it.
func ExampleScene_SetNodeDrawOrder() {
	scene := nt3d.NewScene()
	water, _ := scene.Add(nt3d.Root, "water")
	for _, name := range []string{"pond", "hill", "river", "tree"} {
		parent := nt3d.Root
		if name == "pond" || name == "river" {
			parent = water
		}
		id, _ := scene.Add(parent, name)
		_ = scene.SetNodeGeometry(id, ball(color.RGBA{A: 255}))
	}
	// Water is blended, so it must be drawn after the scenery behind it.
	_ = scene.SetNodeDrawOrder(water, nt3d.DrawOrder{Layer: 1})

	frame, _ := scene.Frame(nt3d.DefaultCamera(), 32, 32)
	for _, draw := range frame.Draws {
		fmt.Println(draw.Name)
	}
	// Output:
	// hill
	// tree
	// pond
	// river
}

// SetNodeData attaches an application's own value to a node. It comes back
// from a pick and in every frame's draws, so nothing needs to be encoded in
// node names.
func ExampleScene_SetNodeData() {
	type building struct {
		Address string
		Floors  int
	}
	scene := nt3d.NewScene()
	id, _ := scene.SetGeometry("b-17", ball(color.RGBA{R: 200, G: 200, B: 200, A: 255}))
	_ = scene.SetNodeData(id, building{Address: "17 Canal Street", Floors: 6})

	camera := nt3d.DefaultCamera()
	frame, _ := scene.Frame(camera, 64, 64)
	if hit := scene.Pick(camera, frame, 32, 32, 0); hit != nil {
		b := hit.Data.(building)
		fmt.Println(b.Address, "has", b.Floors, "floors")
	}
	// Output:
	// 17 Canal Street has 6 floors
}

// A scene holds its look: background, lighting, fog, environment, and
// post-processing. Every frame starts out with it, so a scene is lit where
// it is built rather than on each frame.
func ExampleScene_SetLook() {
	scene := nt3d.NewScene()
	look := scene.Look() // DefaultLook, for a new scene
	look.Background = color.RGBA{R: 16, G: 14, B: 20, A: 255}
	look.Fog = nt3d.Fog{Near: 4, Far: 20}
	scene.SetLook(look)

	frame, _ := scene.Frame(nt3d.DefaultCamera(), 32, 32)
	fmt.Println("background:", frame.Background)
	fmt.Println("fog from", frame.Fog.Near, "to", frame.Fog.Far)
	// Output:
	// background: {16 14 20 255}
	// fog from 4 to 20
}

// A frame made by a scene is the caller's to edit before it is rendered:
// hiding a draw in one frame leaves the scene as it was.
func ExampleDraw() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("red", ball(color.RGBA{R: 255, A: 255}))
	frame, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()

	shown, _ := renderer.Render(frame)
	frame.Draws[0].Hidden = true
	hidden, _ := renderer.Render(frame)
	again, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)

	fmt.Println("shown:", rgba(shown, 16, 16))
	fmt.Println("hidden is the background:", rgba(hidden, 16, 16) == frame.Background)
	fmt.Println("the scene still shows it:", !again.Draws[0].Hidden)
	// Output:
	// shown: {255 0 0 255}
	// hidden is the background: true
	// the scene still shows it: true
}

// A frame can be built by hand, without a scene: a draw needs only its
// geometry, and is drawn where the geometry lies unless World moves it.
func ExampleFrame() {
	camera := nt3d.DefaultCamera()
	frame := nt3d.Frame{
		Width: 64, Height: 64,
		Matrix:     camera.Matrix(1),
		Background: color.RGBA{A: 255},
		Draws: []nt3d.Draw{
			{Geometry: ball(color.RGBA{G: 255, A: 255})},
			{Geometry: ball(color.RGBA{B: 255, A: 255}), World: nt3dmath.Translation(nt3dmath.Vec3{X: 100})}, // far out of view
		},
	}
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()
	img, err := renderer.Render(frame)
	if err != nil {
		panic(err)
	}
	fmt.Println("center:", rgba(img, 32, 32))
	// Output:
	// center: {0 255 0 255}
}

// Methods named Apply reach a whole subtree: every mesh under the node they
// are given, as it is when they are called. A node added afterwards is not
// changed.
func ExampleScene_ApplyMaterial() {
	scene := nt3d.NewScene()
	fleet, _ := scene.Add(nt3d.Root, "fleet")
	add := func(name string) {
		id, _ := scene.Add(fleet, name)
		_ = scene.SetNodeGeometry(id, ball(color.RGBA{R: 200, G: 200, B: 200, A: 255}))
	}
	add("tug")
	add("barge")
	_ = scene.ApplyMaterial(fleet, &nt3d.Material{Shading: nt3d.ShadePBR, PBR: nt3d.PBRStyle{Metallic: 1, Roughness: .3}})
	add("ferry")

	frame, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
	for _, draw := range frame.Draws {
		fmt.Println(draw.Name, "is metal:", draw.Geometry.Material.PBR.Metallic == 1)
	}
	// Output:
	// tug is metal: true
	// barge is metal: true
	// ferry is metal: false
}

// A camera that cannot mean what it says is refused where it is used, with
// the field named, instead of drawing some other view. Zeros are not
// mistakes: they mean the defaults.
func ExampleCamera_Validate() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("ball", ball(color.RGBA{A: 255}))

	camera := nt3d.DefaultCamera()
	camera.Projection = nt3d.Perspective
	camera.Near, camera.Far = 10, 5
	_, err := scene.Frame(camera, 32, 32)
	fmt.Println(err)

	fmt.Println("the zero camera:", nt3d.Camera{}.Validate())
	// Output:
	// nt3d: camera Far (5) must be beyond Near (10)
	// the zero camera: <nil>
}

// A zero Intensity means the default, so it cannot say "none": Off does. A
// light that is off keeps its place in the list and its settings.
func ExampleLight() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("ball", ball(color.RGBA{R: 200, G: 200, B: 200, A: 255}))
	_ = scene.ApplyMaterial(nt3d.Root, nil) // Lit, unlike ball's own material.

	look := scene.Look()
	look.Lighting = nt3d.Lighting{
		Ambient: nt3d.Ambient{Off: true},
		Lights:  []nt3d.Light{{Kind: nt3d.DirectionalLight, Direction: nt3dmath.Vec3{X: 1, Y: -1, Z: 2}}},
	}
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()
	center := func() color.RGBA {
		scene.SetLook(look)
		frame, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
		img, _ := renderer.Render(frame)
		return rgba(img, 16, 16)
	}

	fmt.Println("lit:", center().R > 100)
	look.Lighting.Lights[0].Intensity = 0 // Zero means 1: still lit.
	fmt.Println("intensity zero:", center().R > 100)
	look.Lighting.Lights[0].Off = true
	fmt.Println("off:", center())
	// Output:
	// lit: true
	// intensity zero: true
	// off: {0 0 0 255}
}

// A material says what kind of surface it is in two fields, Shading and
// Alpha, and describes each feature in a group that is off while it is zero.
// A group that belongs to another lighting model is refused, not ignored.
func ExampleMaterial() {
	gold := nt3d.Material{
		Shading: nt3d.ShadePBR,
		PBR:     nt3d.PBRStyle{Metallic: 1, Roughness: .3},
	}
	fmt.Println("gold:", gold.Validate())

	glass := nt3d.Material{
		Alpha: nt3d.AlphaTransparent,
		Phong: nt3d.PhongStyle{Specular: .6, Shininess: 96},
	}
	fmt.Println("glass:", glass.Validate())

	// Roughness belongs to ShadePBR, and this material is ShadePhong.
	confused := nt3d.Material{PBR: nt3d.PBRStyle{Roughness: .3}}
	fmt.Println("confused:", confused.Validate())
	// Output:
	// gold: <nil>
	// glass: <nil>
	// confused: nt3d: material sets its PBR group but its Shading is not ShadePBR
}

// BuildDecal clips a target mesh's front-facing triangles to an oriented box
// and assigns planar UVs, lifting the clipped surface slightly off the wall.
func ExampleBuildDecal() {
	wall, _ := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 8, Y: 1, Z: 4}})
	decal, err := nt3d.BuildDecal(wall, nt3d.Decal{
		Center:       nt3dmath.Vec3{Y: -0.5},
		Normal:       nt3dmath.Vec3{Y: -1},
		Up:           nt3dmath.Vec3{Z: 1},
		Width:        2,
		Height:       1.5,
		Depth:        0.4,
		NormalOffset: 0.01,
		Material:     &nt3d.Material{Shading: nt3d.ShadeUnlit, Alpha: nt3d.AlphaTransparent},
	})
	fmt.Println("err:", err, "has triangles:", len(decal.Indices) > 0)
	// Output:
	// err: <nil> has triangles: true
}

// A GaussianCloud holds a splat cloud and the patches added to it, so a mark
// sorts splat by splat with the cloud it sits in. BuildFlatGaussians makes a
// patch from an image; the scene takes the cloud's geometry after each change.
func ExampleGaussianCloud() {
	style := nt3d.PointStyle{Shape: nt3d.GaussianPoint, Units: nt3d.WorldUnits, Blend: nt3d.AlphaBlend}
	cloud, err := nt3d.NewGaussianCloud(nt3d.Geometry{PointStyle: style})
	if err != nil {
		fmt.Println(err)
		return
	}

	// A 4×4 image whose left half is opaque.
	mark := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 2 {
			mark.SetNRGBA(x, y, color.NRGBA{R: 250, G: 40, B: 160, A: 255})
		}
	}
	splats, err := nt3d.BuildFlatGaussians(nt3d.FlatGaussians{
		Image:  mark,
		Center: nt3dmath.Vec3{Y: -0.5},
		Normal: nt3dmath.Vec3{Y: -1},
		Up:     nt3dmath.Vec3{Z: 1},
		Width:  2,
		Height: 2,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	patch, err := cloud.Insert(splats)
	if err != nil {
		fmt.Println(err)
		return
	}

	scene := nt3d.NewScene()
	node, err := scene.SetGeometry("cloud", cloud.Geometry())
	fmt.Println("splats:", cloud.Count(), "err:", err)

	cloud.Remove(patch)
	err = scene.SetNodeGeometry(node, cloud.Geometry())
	fmt.Println("splats:", cloud.Count(), "err:", err)
	// Output:
	// splats: 8 err: <nil>
	// splats: 0 err: <nil>
}

// One ApplyToon toons a subtree of both kinds: meshes take the whole style,
// and points and Gaussian splats, which have no light to band, take its
// Bands for their colors.
func ExampleScene_ApplyToon() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("statue", ball(color.RGBA{R: 200, G: 200, B: 200, A: 255}))
	_, _ = scene.SetGeometry("dust", nt3d.Geometry{Points: []nt3d.Point{{Radius: 2, Color: color.RGBA{R: 255, G: 180, B: 90, A: 255}}}})

	_ = scene.ApplyToon(nt3d.Root, nt3d.ToonStyle{Bands: 3, Rim: .3})

	frame, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
	for _, draw := range frame.Draws {
		if g := draw.Geometry; len(g.Points) > 0 {
			fmt.Println(draw.Name, "color bands:", g.PointStyle.ToonBands)
		} else {
			fmt.Println(draw.Name, "light bands:", g.Material.Toon.Bands, "rim:", g.Material.Toon.Rim)
		}
	}
	// Output:
	// statue light bands: 3 rim: 0.3
	// dust color bands: 3
}

// A holdout is an invisible surface that hides what is behind it and still
// carries ink: a proxy for a building inside a splat capture. Its Holdout
// group belongs to AlphaHoldout alone, as each group belongs to its mode.
func ExampleHoldoutStyle() {
	proxy := nt3d.Material{
		Shading: nt3d.ShadeUnlit,
		Alpha:   nt3d.AlphaHoldout,
		Holdout: nt3d.HoldoutStyle{DepthOffset: .08},
	}
	fmt.Println("proxy:", proxy.Validate())

	// A surface that draws its color has no use for a holdout's depth offset.
	painted := nt3d.Material{Shading: nt3d.ShadeUnlit, Holdout: nt3d.HoldoutStyle{DepthOffset: .08}}
	fmt.Println("painted:", painted.Validate())
	// Output:
	// proxy: <nil>
	// painted: nt3d: Holdout requires AlphaHoldout
}

// The host's GPU objects for the GPU examples, which are compiled and not
// run: a host has them from its window (gogpu's GPUContextProvider) or its
// own wgpu setup.
var (
	hostDevice      *wgpu.Device
	hostView        *wgpu.TextureView // A compute shader's output, RGBA8Unorm, 256×256.
	hostRecords     *wgpu.Buffer      // Storage: Capacity·GPUBoxRecordBytes.
	hostPtRecords   *wgpu.Buffer      // Storage: Capacity·GPUPointRecordBytes.
	hostPtItems     *wgpu.Buffer      // Storage: selected uint32 indices (e.g. nt3dclod.GPU.Items()).
	hostIndirect    *wgpu.Buffer      // Storage: the count at word 1.
	hostTarget      nt3d.GPUTarget    // The swapchain view's target this frame.
	hostSubmit      = func(*wgpu.CommandEncoder) error { return nil }
	hostClickX      = 120
	hostClickY      = 80
	hostScene       = nt3d.NewScene()
	hostFrame       nt3d.Frame
	hostSession     *nt3d.GPUSession
	hostClickTicket nt3d.PickTicket
)

// An external texture samples a host-computed view in place of uploaded
// pixels; the fallback image, the view's size for a decoded unorm view,
// serves every other renderer. A resize or a new buffer swaps the view
// without a new Texture.
func ExampleNewExternalTexture() {
	fallback := image.NewRGBA(image.Rect(0, 0, 256, 256))
	tex, err := nt3d.NewExternalTexture(hostView, gputypes.TextureFormatRGBA8Unorm, fallback)
	if err != nil {
		log.Fatal(err)
	}
	ground, err := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 4, Y: .1, Z: 4}, Color: color.RGBA{255, 255, 255, 255}, Material: &nt3d.Material{Texture: tex}})
	if err != nil {
		log.Fatal(err)
	}
	if _, err := hostScene.SetGeometry("ground", ground); err != nil {
		log.Fatal(err)
	}
	// Later, the host's compute writes another view of the same size: the
	// next Encode samples it; frames already recorded keep the old one.
	var next *wgpu.TextureView
	if err := tex.SetExternalView(next, gputypes.TextureFormatRGBA8Unorm); err != nil {
		log.Fatal(err)
	}
}

// GPU boxes draw box records a host's compute shader writes, with their
// count in an indirect buffer, through a GPUSession on the same device.
func ExampleGeometry_gpuBoxes() {
	var bounds nt3dmath.AABB
	bounds.Include(nt3dmath.Vec3{})
	bounds.Include(nt3dmath.Vec3{X: 64, Y: 8, Z: 64})
	gb := &nt3d.GPUBoxes{
		Records:  hostRecords,
		Indirect: hostIndirect,
		Capacity: 64 * 64,
		Bounds:   bounds, // Every box the buffers may hold.
	}
	if err := gb.Validate(); err != nil {
		log.Fatal(err) // nt3d.ErrGPUBoxes; Capacity is at most nt3d.GPUBoxLimit().
	}
	if _, err := hostScene.SetGeometry("boxes", nt3d.Geometry{GPUBoxes: gb}); err != nil {
		log.Fatal(err)
	}
}

// A GPU pick asks, without stalling, what the session's frame shows at a
// pixel: the request is extracted by the next Encode into a matching
// target, its readback starts when the host marks the encoder submitted,
// and PollPick delivers it a frame or two later.
func ExampleGPUSession_RequestPick() {
	// On a click; a nil Color matches any swapchain view.
	ticket, err := hostSession.RequestPick(nt3d.GPUTarget{Width: hostTarget.Width, Height: hostTarget.Height}, hostClickX, hostClickY)
	if err != nil {
		log.Print(err) // nt3d.ErrPickCapacity: eight picks are in flight.
	}
	hostClickTicket = ticket

	// Each frame:
	enc, err := hostDevice.CreateCommandEncoder(nil)
	if err != nil {
		log.Fatal(err)
	}
	if err := hostSession.Encode(hostFrame, enc, hostTarget); err != nil {
		log.Fatal(err)
	}
	if err := hostSubmit(enc); err != nil {
		log.Fatal(err)
	}
	if err := hostSession.MarkSubmitted(); err != nil { // Starts the readback.
		log.Fatal(err)
	}
	for _, hit := range hostSession.PollPick() { // Never blocks.
		if hit.Ticket == hostClickTicket && hit.Hit && !hit.Stale {
			fmt.Println(hit.Name, hit.Index, hit.Datum)
		}
	}
}

// A session compiles each pipeline when a frame first draws with it, and a
// browser compiles before it shows another frame. Warm pays that at a time
// the host chooses: here, behind a loading screen, with a small frame of the
// scene about to be shown, so the first frame the viewer sees is not late.
func ExampleGPUSession_Warm() {
	small, err := hostScene.Frame(nt3d.DefaultCamera(), 16, 16)
	if err != nil {
		log.Fatal(err)
	}
	if err := hostSession.Warm(small, hostTarget.Format); err != nil {
		log.Fatal(err)
	}
	// Later frames of this scene, at any size, find their pipelines made.
}

// A picker of your own, one that answers in your application's terms,
// can skip the clouds a pixel cannot reach, as Scene.Pick does: PointsReach
// tests a draw's bounds, grown by how large its points look and by the
// tolerance, against the pixel. Here two clouds sit apart, and only the one
// under the pixel has its points looked at.
func ExampleFrame_PointsReach() {
	scene := nt3d.NewScene()
	for i, name := range []string{"left", "right"} {
		cloud := nt3d.Geometry{PointStyle: nt3d.PointStyle{Shape: nt3d.HardPoint}}
		for j := range 100 {
			cloud.Points = append(cloud.Points, nt3d.Point{
				Position: nt3dmath.Vec3{X: float32(j%10) * .1, Y: float32(j/10) * .1},
				Radius:   2, Color: color.RGBA{255, 255, 255, 255}, Datum: j,
			})
		}
		id, err := scene.SetGeometry(name, cloud)
		if err != nil {
			log.Fatal(err)
		}
		if err := scene.SetTransform(id, nt3dmath.Translation(nt3dmath.Vec3{X: float32(4*i - 2)})); err != nil {
			log.Fatal(err)
		}
	}
	camera := nt3d.DefaultCamera()
	camera.Target = nt3dmath.Vec3{X: 2.45, Y: .45} // The middle of the right cloud.
	camera.Distance = 12
	frame, err := scene.Frame(camera, 200, 150)
	if err != nil {
		log.Fatal(err)
	}
	const x, y, tolerance = 100, 75, 4 // The middle of the frame.
	for i, draw := range frame.Draws {
		if draw.Hidden || !frame.PointsReach(i, x, y, tolerance) {
			fmt.Println(draw.Name, "skipped")
			continue
		}
		fmt.Println(draw.Name, "tested:", len(draw.Geometry.Points), "points")
	}
	// Output:
	// left skipped
	// right tested: 100 points
}

// A WebXR view carries the eye's pose relative to the tracking space and
// its own projection, even when both eyes share one scene and drone pose.
func ExampleCamera_WebXREye() {
	eye := nt3dmath.Identity()
	eye[12] = -.032
	projection := nt3dmath.Mat4{0: 1, 5: 1, 8: .1, 10: -1, 11: -1, 14: -.2}
	anchor := nt3d.Camera{Projection: nt3d.Perspective, Pose: nt3dmath.Identity()}
	left, err := anchor.WebXREye(eye, projection)
	if err != nil {
		panic(err)
	}
	fmt.Printf("eye at %.3f m, near plane %.2f m\n", left.Eye().X, left.Near)
	// Output: eye at -0.032 m, near plane 0.10 m
}

// FrameInto reuses a caller-owned Draw slice across frames and optionally omits
// hidden subtrees and frustum-culled nodes so large streaming scenes build only
// the draws that remain in view.
func ExampleScene_FrameInto() {
	scene := nt3d.NewScene()
	near, _ := scene.SetGeometry("near", ball(color.RGBA{R: 220, G: 90, B: 50, A: 255}))
	far, _ := scene.SetGeometry("offscreen", ball(color.RGBA{R: 90, G: 140, B: 220, A: 255}))
	_ = scene.SetTransform(far, nt3dmath.Translation(nt3dmath.Vec3{X: 500}))
	hidden, _ := scene.Add(nt3d.Root, "district-hidden")
	_ = scene.SetVisible(hidden, false)
	hidMesh, _ := scene.Add(hidden, "preloaded")
	_ = scene.SetNodeGeometry(hidMesh, ball(color.RGBA{R: 80, G: 200, B: 100, A: 255}))
	_ = near

	var draws []nt3d.Draw
	opts := nt3d.FrameOptions{SkipHidden: true, SkipCulled: true}
	frame, err := scene.FrameInto(draws, nt3d.DefaultCamera(), 64, 64, opts)
	if err != nil {
		log.Fatal(err)
	}
	draws = frame.Draws
	fmt.Println("drawn:", len(draws), draws[0].Name)
	// Output: drawn: 1 near
}

// Frame.DrawOrder reorders draws by index without copying 912-byte Draw values.
func ExampleFrame_drawOrder() {
	scene := nt3d.NewScene()
	back, _ := scene.SetGeometry("red-back", ball(color.RGBA{R: 220, G: 40, B: 40, A: 255}))
	_ = scene.SetTransform(back, nt3dmath.Translation(nt3dmath.Vec3{X: -0.2}))
	front, _ := scene.SetGeometry("blue-front", ball(color.RGBA{R: 40, G: 90, B: 220, A: 255}))
	_ = scene.SetTransform(front, nt3dmath.Translation(nt3dmath.Vec3{X: 0.2}))

	frame, err := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
	if err != nil {
		log.Fatal(err)
	}
	frame.DrawOrder = []int32{1, 0}
	sw := nt3d.NewSoftwareRenderer()
	defer sw.Close()
	img, err := sw.Render(frame)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("draws:", len(frame.Draws), "ordered:", frame.Draws[frame.DrawOrder[0]].Name, "then", frame.Draws[frame.DrawOrder[1]].Name, "width:", img.Bounds().Dx())
	// Output: draws: 2 ordered: blue-front then red-back width: 32
}

// UploadFrame snapshots hidden or off-screen subtrees so GPUSession.Upload can
// stage their GPU buffers and textures ahead of time without a first-shown hitch.
func ExampleScene_UploadFrame() {
	scene := nt3d.NewScene()
	district, _ := scene.Add(nt3d.Root, "district-next")
	_ = scene.SetVisible(district, false)
	for _, name := range []string{"block-a", "block-b"} {
		id, _ := scene.Add(district, name)
		_ = scene.SetNodeGeometry(id, ball(color.RGBA{R: 180, G: 180, B: 190, A: 255}))
	}

	upload, err := scene.UploadFrame(nil, district)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("upload items:", len(upload.Draws), upload.Draws[0].Name, upload.Draws[1].Name)
	// Output: upload items: 2 block-a block-b
}

// UploadFrameWith reuses an UploadScratch across streaming updates and can
// restrict LOD staging to only the tiers visited by given camera poses.
func ExampleScene_UploadFrameWith() {
	scene := nt3d.NewScene()
	near := ball(color.RGBA{R: 200, G: 200, B: 210, A: 255})
	far, _ := nt3d.BuildSphere(nt3d.Sphere{Radius: .7, Segments: 8, Rings: 6, Color: color.RGBA{R: 200, G: 200, B: 210, A: 255}})
	tower, _ := scene.Add(nt3d.Root, "tower")
	_ = scene.SetLOD(tower, []nt3d.LODLevel{
		{MaxDistance: 40, Geometry: near},
		{MaxDistance: 200, Geometry: far},
	})

	var scratch nt3d.UploadScratch
	upload, err := scene.UploadFrameWith(&scratch, nt3d.UploadOptions{
		Roots:   []nt3d.NodeID{tower},
		Cameras: []nt3d.Camera{nt3d.DefaultCamera()},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("geometries:", scene.GeometryCount(), "staged draws:", len(upload.Draws), "held CPU > 0:", scene.HeldCPUBytes() > 0)
	// Output: geometries: 1 staged draws: 1 held CPU > 0: true
}

// NewTextureWithOptions configures mipmaps and CPU retention at creation, and
// Texture.Update replaces pixels in place without recreating materials or GPU
// bind groups.
func ExampleTexture_Update() {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	tex, err := nt3d.NewTextureWithOptions(img, nt3d.TextureOptions{NoMipmaps: true})
	if err != nil {
		log.Fatal(err)
	}

	next := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	next.SetNRGBA(0, 0, color.NRGBA{G: 255, A: 255})
	if err := tex.Update(next); err != nil {
		log.Fatal(err)
	}
	fmt.Println("has CPU:", tex.HasCPU(), "top-left:", rgba(tex, 0, 0))
	// Output: has CPU: true top-left: {0 255 0 255}
}

// Frame.StatsInto reuses a StatsScratch to report drawn instances, batches, and
// triangles without per-frame allocations, while Frame.Omitted reports how many
// scene geometry nodes FrameInto skipped as hidden or frustum-culled.
func ExampleFrame_StatsInto() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("visible", ball(color.RGBA{R: 220, G: 90, B: 50, A: 255}))
	off, _ := scene.SetGeometry("culled", ball(color.RGBA{R: 90, G: 140, B: 220, A: 255}))
	_ = scene.SetTransform(off, nt3dmath.Translation(nt3dmath.Vec3{X: 500}))
	hid, _ := scene.SetGeometry("hidden", ball(color.RGBA{R: 80, G: 200, B: 100, A: 255}))
	_ = scene.SetVisible(hid, false)

	frame, err := scene.FrameInto(nil, nt3d.DefaultCamera(), 64, 64, nt3d.FrameOptions{SkipHidden: true, SkipCulled: true})
	if err != nil {
		log.Fatal(err)
	}
	var statsScratch nt3d.StatsScratch
	stats := frame.StatsInto(&statsScratch)
	hidden, culled := frame.Omitted()
	fmt.Println("scene:", scene.GeometryCount(), "drawn:", stats.DrawnInstances, "hidden:", hidden, "culled:", culled)
	// Output: scene: 3 drawn: 1 hidden: 1 culled: 1
}

// Material.DoubleSided draws, lights, shadows, and picks both sides of a
// single-sheet mesh without duplicating its triangles.
func ExampleMaterial_doubleSided() {
	sheet := nt3d.Geometry{
		Vertices: []nt3d.Vertex{
			{Position: nt3dmath.Vec3{X: -1, Z: -1}, Normal: nt3dmath.Vec3{Y: -1}, Color: color.RGBA{R: 60, G: 190, B: 110, A: 255}},
			{Position: nt3dmath.Vec3{X: 1, Z: -1}, Normal: nt3dmath.Vec3{Y: -1}, Color: color.RGBA{R: 60, G: 190, B: 110, A: 255}},
			{Position: nt3dmath.Vec3{X: 1, Z: 1}, Normal: nt3dmath.Vec3{Y: -1}, Color: color.RGBA{R: 60, G: 190, B: 110, A: 255}},
			{Position: nt3dmath.Vec3{X: -1, Z: 1}, Normal: nt3dmath.Vec3{Y: -1}, Color: color.RGBA{R: 60, G: 190, B: 110, A: 255}},
		},
		Indices:  []uint32{0, 1, 2, 0, 2, 3},
		Material: &nt3d.Material{Shading: nt3d.ShadePBR, DoubleSided: true, PBR: nt3d.PBRStyle{Roughness: 0.6}},
	}
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("canopy", sheet)

	backCam := nt3d.DefaultCamera()
	backCam.Projection = nt3d.Perspective
	backCam.Distance = 2.5
	backCam.Elevation = 0
	backCam.Azimuth = 90 // View from +Y into the sheet's back face.

	frame, err := scene.Frame(backCam, 32, 32)
	if err != nil {
		log.Fatal(err)
	}
	hit := scene.Pick(backCam, frame, 16.5, 17.5, 0)
	fmt.Println("triangles:", frame.Stats().Triangles, "picked back face:", hit != nil && hit.Name == "canopy")
	// Output: triangles: 2 picked back face: true
}

// GPUPoints draws unindexed or indexed points (such as nt3dclod.GPU's Items and
// Indirect buffers) straight from caller-owned GPU buffers on a GPUSession,
// clamping the indirect instance count to ItemsCapacity when that is set, and to Capacity when it is zero, on the GPU.
func ExampleGeometry_gpuPoints() {
	raw, err := nt3d.EncodeGPUPointRecords(nil, []nt3d.Point{
		{Position: nt3dmath.Vec3{X: 1, Y: 2, Z: 3}, Radius: 2, Color: color.RGBA{255, 180, 90, 255}},
	}, nt3d.PixelUnits)
	if err != nil {
		log.Fatal(err)
	}
	_ = raw // Upload once to hostPtRecords with device.Queue().WriteBuffer.

	var bounds nt3dmath.AABB
	bounds.Include(nt3dmath.Vec3{})
	bounds.Include(nt3dmath.Vec3{X: 100, Y: 100, Z: 20})
	gp := &nt3d.GPUPoints{
		Records:       hostPtRecords,
		Items:         hostPtItems, // Optional: omit to draw Records[0..count] directly.
		Indirect:      hostIndirect,
		Capacity:      100_000,
		ItemsCapacity: 100_000,
		Bounds:        bounds,
	}
	// When host buffers are non-nil, gp.Validate() checks sizes, usages, and bounds.
	_ = nt3d.Geometry{
		PointStyle: nt3d.PointStyle{Shape: nt3d.SoftPoint, Units: nt3d.PixelUnits},
		GPUPoints:  gp,
	}
}

// SetNodeUV scrolls or scales texture coordinates per node without touching or
// re-uploading its geometry, so shared ticker tapes or marquee signs can scroll
// independently each frame.
func ExampleScene_SetNodeUV() {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			img.SetNRGBA(x+8, y, color.NRGBA{B: 255, A: 255})
		}
	}
	tex, _ := nt3d.NewTextureWithOptions(img, nt3d.TextureOptions{NoMipmaps: true})

	signMesh, _ := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2, Y: 0.2, Z: 2},
		Color: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Material: &nt3d.Material{
			Shading: nt3d.ShadeUnlit,
			Texture: tex,
			Repeat:  true,
			UV:      nt3d.UVStyle{ScaleU: 0.25}, // Show well inside one color band at a time.
		},
	})
	shared, _ := nt3d.NewSharedGeometry(signMesh)
	scene := nt3d.NewScene()
	sign, _ := scene.SetShared("ticker", shared)

	cam := nt3d.DefaultCamera()
	cam.Azimuth = 90
	cam.Elevation = 0
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()

	frame0, _ := scene.StillFrame(cam, 16, 16)
	img0, _ := renderer.Render(frame0)
	_ = scene.SetNodeUV(sign, nt3d.UVStyle{OffsetU: 0.5, ScaleU: 0.25})
	frame1, _ := scene.StillFrame(cam, 16, 16)
	img1, _ := renderer.Render(frame1)

	fmt.Println("before:", rgba(img0, 8, 8), "after:", rgba(img1, 8, 8))
	// Output: before: {255 0 0 255} after: {0 0 255 255}
}

// SetKeepCPU retains a SharedGeometry's CPU triangle arrays after creation —
// for example on shared meshes decoded by nt3dmesh.Decode — so CPU picking,
// Geometry() clones, and software rendering keep working under
// GPUSession.SetReleaseCPU(true).
func ExampleSharedGeometry_SetKeepCPU() {
	shared, err := nt3d.NewSharedGeometry(ball(color.RGBA{R: 180, G: 200, B: 220, A: 255}))
	if err != nil {
		log.Fatal(err)
	}
	shared.SetKeepCPU(true)
	fmt.Println("keep CPU:", shared.KeepCPU(), "has CPU:", shared.HasCPU(), "clone keep CPU:", shared.Geometry().KeepCPU)
	// Output: keep CPU: true has CPU: true clone keep CPU: true
}

// SetNodeBaseColor tints or fades a node per instance without cloning its
// geometry or breaking SharedGeometry instancing. On an AlphaTransparent
// material, color.RGBA{R: 255, G: 255, B: 255, A: alpha} scales opacity down to
// A == 0, while the zero color.RGBA{} leaves the surface's colors unchanged.
func ExampleScene_SetNodeBaseColor() {
	cardMesh, _ := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2, Y: 0.2, Z: 2},
		Color: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Material: &nt3d.Material{
			Shading: nt3d.ShadeUnlit,
			Alpha:   nt3d.AlphaTransparent,
		},
	})
	shared, _ := nt3d.NewSharedGeometry(cardMesh)
	scene := nt3d.NewScene()
	scene.SetLook(nt3d.Look{Background: color.RGBA{R: 0, G: 0, B: 0, A: 255}})
	card, _ := scene.SetShared("card", shared)

	cam := nt3d.DefaultCamera()
	cam.Azimuth = 90
	cam.Elevation = 0
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()

	_ = scene.SetNodeBaseColor(card, color.RGBA{R: 255, G: 255, B: 255, A: 0})
	fadedOut, _ := scene.StillFrame(cam, 16, 16)
	img0, _ := renderer.Render(fadedOut)

	_ = scene.SetNodeBaseColor(card, color.RGBA{})
	full, _ := scene.StillFrame(cam, 16, 16)
	img1, _ := renderer.Render(full)

	fmt.Println("faded:", rgba(img0, 8, 8), "shown:", rgba(img1, 8, 8))
	// Output: faded: {0 0 0 255} shown: {255 255 255 255}
}

// SetNodeBoundsExcluded keeps debug wireframes, gizmos, or wide reference grids
// visible in rendered frames while omitting their subtrees from Scene.Bounds so
// Camera.Fit frames only the subject.
func ExampleScene_SetNodeBoundsExcluded() {
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("subject", ball(color.RGBA{R: 220, G: 100, B: 50, A: 255}))

	gridMesh, _ := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 400, Y: 400, Z: 0.02}})
	grid, _ := scene.SetGeometry("reference-grid", gridMesh)
	_ = scene.SetNodeBoundsExcluded(grid, true)

	bounds := scene.Bounds()
	frame, _ := scene.StillFrame(nt3d.DefaultCamera(), 32, 32)
	excluded, _ := scene.NodeBoundsExcluded(grid)
	fmt.Printf("bounds X: %.1f..%.1f, excluded: %v, draws: %d\n", bounds.Min.X, bounds.Max.X, excluded, len(frame.Draws))
	// Output: bounds X: -0.7..0.7, excluded: true, draws: 2
}

// NodeParent, NodeName, NodeTransform, NodeWorldTransform, and TopologyRevision
// inspect hierarchy and full float64 world poses without cloning child slices.
func ExampleScene_NodeWorldTransform() {
	scene := nt3d.NewScene()
	sector, _ := scene.Add(nt3d.Root, "sector")
	_ = scene.SetNodeOrigin(sector, [3]float64{25_000_000, -18_000_000, 0})
	hull, _ := scene.Add(sector, "hull")
	topo := scene.TopologyRevision()

	_ = scene.SetTransform(hull, nt3dmath.Translation(nt3dmath.Vec3{X: 12.5, Z: 1.25}))
	parent, _ := scene.NodeParent(hull)
	parentName, _ := scene.NodeName(parent)
	world, _ := scene.NodeWorldTransform(hull)
	fmt.Printf("parent: %s, world: (%.1f, %.1f, %.2f), topology unchanged: %v\n",
		parentName, world[12], world[13], world[14], scene.TopologyRevision() == topo)
	// Output: parent: sector, world: (25000012.5, -18000000.0, 1.25), topology unchanged: true
}

// WithTexture attaches a secondary color texture to a MaterialShader — sampled
// through nt3dSampleTexture in WGSL and MaterialColorInput.SampleTexture in
// software — without recompiling the shader source across materials that share
// the hook.
func ExampleMaterialShader_WithTexture() {
	base, err := nt3d.NewMaterialShader(`
fn nt3dMaterial(in: NT3DMaterialInput) -> vec4<f32> {
	let detail = nt3dSampleTexture(in.uv, in.uvDX, in.uvDY);
	return vec4<f32>(in.color.rgb * detail.rgb, in.color.a);
}
`, func(in nt3d.MaterialColorInput) [4]float32 {
		detail := in.SampleTexture(in.UV, in.UVDX, in.UVDY)
		return [4]float32{
			in.Color[0] * detail[0],
			in.Color[1] * detail[1],
			in.Color[2] * detail[2],
			in.Color[3],
		}
	})
	if err != nil {
		log.Fatal(err)
	}

	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{G: 255, A: 255})
		}
	}
	detailTex, err := nt3d.NewTexture(img)
	if err != nil {
		log.Fatal(err)
	}
	hook, err := base.WithTexture(detailTex, true)
	if err != nil {
		log.Fatal(err)
	}

	panel, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:     nt3dmath.Vec3{X: 2, Y: 0.2, Z: 2},
		Color:    color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Material: &nt3d.Material{Shading: nt3d.ShadeUnlit, Shader: hook},
	})
	if err != nil {
		log.Fatal(err)
	}
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("panel", panel)

	cam := nt3d.DefaultCamera()
	cam.Azimuth = 90
	cam.Elevation = 0
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()
	frame, _ := scene.StillFrame(cam, 16, 16)
	out, _ := renderer.Render(frame)

	tex, repeat := hook.Texture()
	fmt.Println("attached:", tex == detailTex, "repeat:", repeat, "center:", rgba(out, 8, 8))
	// Output: attached: true repeat: true center: {0 255 0 255}
}

// A dense scalar field is a Volume: samples kept as they are, signed 16-bit
// here, with the spacing that makes them a shape. A geometry shows it, ray
// marched as its VolumeStyle says, and changing the style is all it takes to
// see the same samples another way.
func ExampleNewVolume() {
	// A ball of 400 in a field of -1000, 16×16 samples in 8 slices twice as
	// far apart: sample (i, j, k) is at index i + 16·(j + 16·k).
	const nx, ny, nz = 16, 16, 8
	samples := make([]int16, nx*ny*nz)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				x, y, z := float32(i)-7.5, float32(j)-7.5, (float32(k)-3.5)*2
				samples[i+nx*(j+ny*k)] = -1000
				if x*x+y*y+z*z < 25 {
					samples[i+nx*(j+ny*k)] = 400
				}
			}
		}
	}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{
		Size:    [3]int{nx, ny, nz},
		Int16:   samples,
		Spacing: nt3dmath.Vec3{X: 1, Y: 1, Z: 2},
		Origin:  nt3dmath.Vec3{X: -7.5, Y: -7.5, Z: -7}, // Sample (0, 0, 0): the field is centered.
	})
	if err != nil {
		log.Fatal(err)
	}
	lo, hi := volume.Range()
	fmt.Println("samples:", volume.Size(), volume.Format(), "from", lo, "to", hi)
	fmt.Println("bounds:", volume.Bounds().Min, "to", volume.Bounds().Max)

	scene := nt3d.NewScene()
	scene.SetLook(nt3d.Look{Background: color.RGBA{A: 255}})
	id, _ := scene.SetGeometry("field", nt3d.Geometry{Volume: volume})
	camera := nt3d.DefaultCamera().Fit(scene.Bounds(), 1)
	renderer := nt3d.NewSoftwareRenderer()
	defer renderer.Close()

	// The zero style: a maximum intensity projection, white where the
	// largest sample is.
	frame, _ := scene.StillFrame(camera, 64, 64)
	projection, _ := renderer.Render(frame)
	fmt.Println("projection, center and corner:", rgba(projection, 32, 32), rgba(projection, 2, 2))

	// Composited through a transfer function instead: the lower half of the
	// range clear, the top opaque orange.
	orange := color.RGBA{R: 255, G: 120, A: 255}
	style := nt3d.VolumeStyle{
		Mode:     nt3d.VolumeComposite,
		Range:    [2]float32{-1000, 400},
		Transfer: []nt3d.VolumeStop{{Value: .5, Color: color.RGBA{R: 255, G: 120}}, {Value: 1, Color: orange}},
	}
	_ = scene.SetNodeGeometry(id, nt3d.Geometry{Volume: volume, VolumeStyle: style})
	frame, _ = scene.StillFrame(camera, 64, 64)
	composite, _ := renderer.Render(frame)
	c := rgba(composite, 32, 32)
	fmt.Println("composite, center is orange:", c.R > 250 && c.G > 115 && c.G < 125 && c.B < 5)
	fmt.Println("the same samples:", frame.Draws[0].Geometry.Volume == volume)
	// Output:
	// samples: [16 16 8] int16 from -1000 to 400
	// bounds: {-8 -8 -8} to {8 8 8}
	// projection, center and corner: {255 255 255 255} {0 0 0 255}
	// composite, center is orange: true
	// the same samples: true
}

// Sample reads a volume anywhere, as the renderers do, in grid coordinates;
// LocalToGrid takes a position in the geometry's own units there. A slice
// through a volume, on any plane, is its points read this way.
func ExampleVolume_Sample() {
	// Each slice holds 100 more than the one below, and the slices are 2.5
	// apart.
	samples := make([]uint16, 4*4*3)
	for i := range samples {
		samples[i] = uint16(100 * (i / 16))
	}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{4, 4, 3}, Uint16: samples, Spacing: nt3dmath.Vec3{X: 1, Y: 1, Z: 2.5}})
	if err != nil {
		log.Fatal(err)
	}
	toGrid := volume.LocalToGrid()
	for _, z := range []float32{0, 1.25, 5, 6, 6.5} {
		value, ok := volume.Sample(toGrid.Point(nt3dmath.Vec3{X: 1.5, Y: 2, Z: z}))
		fmt.Println("at height", z, "the field is", value, ok)
	}
	// Output:
	// at height 0 the field is 0 true
	// at height 1.25 the field is 50 true
	// at height 5 the field is 200 true
	// at height 6 the field is 200 true
	// at height 6.5 the field is 0 false
}

// A plane that cuts a group of nodes: the meshes under it are cut across
// where they are drawn, with nothing rebuilt, and a cap closes the cut
// through a closed one.
func ExampleScene_SetNodeClip() {
	scene := nt3d.NewScene()
	group, _ := scene.Add(nt3d.Root, "group")
	ball, err := nt3d.BuildSphere(nt3d.Sphere{Radius: 2, Color: color.RGBA{220, 120, 60, 255}})
	if err != nil {
		panic(err)
	}
	node, _ := scene.SetGeometry("ball", ball)
	_ = scene.Reparent(node, group)

	// Keep what is below z = 1.
	plane := nt3d.ClipPlane{Normal: nt3dmath.Vec3{Z: -1}, Offset: -1}
	if err := scene.SetNodeClip(group, []nt3d.ClipPlane{plane}); err != nil {
		panic(err)
	}
	// Close the cut: the renderers draw the cap, whatever the plane does.
	if err := scene.SetNodeClipCap(group, nt3d.ClipCap{Color: color.RGBA{255, 240, 220, 255}}); err != nil {
		panic(err)
	}
	// Or make the cap as a surface of its own, for a node the plane does
	// not cut: it lies on the plane.
	top, err := nt3d.SectionCap(ball, plane, color.RGBA{255, 240, 220, 255})
	if err != nil {
		panic(err)
	}
	_, _ = scene.SetGeometry("cap", top)
	rim := nt3d.SectionContour(ball, plane, color.RGBA{0, 0, 0, 255})
	fmt.Println(len(top.Indices) > 0, len(rim) > 0)
	// Output: true true
}

// Picking a volume: the first place along a pixel's ray that looks solid,
// and the sample there.
func ExampleFrame_PickVolume() {
	// A block of 1000 in the middle of a field of zeros.
	const n = 16
	samples := make([]int16, n*n*n)
	for k := 4; k < 12; k++ {
		for j := 4; j < 12; j++ {
			for i := 4; i < 12; i++ {
				samples[i+n*(j+n*k)] = 1000
			}
		}
	}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{n, n, n}, Int16: samples})
	if err != nil {
		panic(err)
	}
	scene := nt3d.NewScene()
	_, _ = scene.SetGeometry("block", nt3d.Geometry{Volume: volume, VolumeStyle: nt3d.VolumeStyle{Mode: nt3d.VolumeComposite}})
	// Straight down the z axis at the middle of the field.
	camera := nt3d.Camera{Xmag: 8, Ymag: 8, Far: 100}.LookAt(nt3dmath.Vec3{X: 7.5, Y: 7.5, Z: 40}, nt3dmath.Vec3{X: 7.5, Y: 7.5})
	frame, err := scene.Frame(camera, 64, 64)
	if err != nil {
		panic(err)
	}
	hit, ok := frame.PickVolume(32, 32, nt3d.VolumePick{Find: nt3d.VolumeFindOpacity})
	fmt.Println(ok, hit.Index, hit.Value)
	// Output: true [8 8 11] 1000
}

// Labels over a volume: a segmentation drawn on a section, and a brush
// stroke that changes a few of them.
func ExampleVolumeLabels() {
	size := [3]int{32, 32, 16}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: size, Uint8: make([]uint8, 32*32*16)})
	if err != nil {
		panic(err)
	}
	labels, err := nt3d.NewVolumeLabels(size, make([]uint8, 32*32*16))
	if err != nil {
		panic(err)
	}
	cut := nt3d.ClipPlane{Normal: nt3dmath.Vec3{Z: 1}, Offset: 8}
	scene := nt3d.NewScene()
	_, err = scene.SetGeometry("scan", nt3d.Geometry{
		Volume:       volume,
		VolumeLabels: labels,
		VolumeStyle: nt3d.VolumeStyle{
			Clip:     []nt3d.ClipPlane{cut},
			Sections: []nt3d.VolumeSection{{Plane: cut}},
			Labels:   []nt3d.VolumeLabel{{}, {Color: color.RGBA{255, 110, 40, 90}}},
		},
	})
	if err != nil {
		panic(err)
	}
	// A stroke: a box of 4×4×2 samples takes label 1. The next frame
	// uploads those 32 labels, and nothing of the volume.
	stroke := make([]uint8, 4*4*2)
	for i := range stroke {
		stroke[i] = 1
	}
	if err := labels.Update([3]int{10, 12, 7}, [3]int{4, 4, 2}, stroke); err != nil {
		panic(err)
	}
	fmt.Println(labels.At(11, 13, 8), labels.At(20, 20, 8))
	// Output: 1 0
}

// A ruler between two places in a volume, measured in the volume's own
// units, and where on the screen to write its length.
func ExampleRulerLines() {
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{64, 64, 32}, Uint8: make([]uint8, 64*64*32), Spacing: nt3dmath.Vec3{X: .5, Y: .5, Z: 2}})
	if err != nil {
		panic(err)
	}
	// From sample (10, 20, 4) to sample (50, 20, 16), as places.
	toLocal := volume.GridToLocal()
	a, b := toLocal.Point(nt3dmath.Vec3{X: 10, Y: 20, Z: 4}), toLocal.Point(nt3dmath.Vec3{X: 50, Y: 20, Z: 16})
	ruler, length := nt3d.RulerLines(a, b, nt3dmath.Vec3{Y: 1}, 5, 1, color.RGBA{255, 220, 0, 255})

	scene := nt3d.NewScene()
	node, _ := scene.SetGeometry("scan", nt3d.Geometry{Volume: volume, VolumeStyle: nt3d.VolumeStyle{Lines: nt3d.VolumeLines(ruler, 2, true)}})
	frame, err := scene.Frame(nt3d.DefaultCamera().Fit(volume.Bounds(), 1), 200, 200)
	if err != nil {
		panic(err)
	}
	_, _, _, visible := frame.ProjectLocal(node, a.Add(b).Scale(.5))
	fmt.Printf("%.1f units, labeled on screen: %v\n", length, visible)
	// Output: 31.2 units, labeled on screen: true
}

// A crosshair that stays in sight: its node's lines are drawn over
// whatever is in front of them.
func ExampleScene_SetNodeOnTop() {
	scene := nt3d.NewScene()
	wall, _ := nt3d.BuildCuboid(nt3d.Cuboid{Size: nt3dmath.Vec3{X: 4, Y: 4, Z: .2}})
	_, _ = scene.SetGeometry("wall", wall)
	cross := nt3d.CrosshairLines(nt3dmath.Vec3{Z: -2}, 1, color.RGBA{255, 230, 0, 255})
	marks, _ := scene.SetGeometry("marks", nt3d.Geometry{Lines: cross, LineWidth: 2})
	if err := scene.SetNodeOnTop(marks, true); err != nil {
		panic(err)
	}
	onTop, _ := scene.NodeOnTop(marks)
	fmt.Println(onTop)
	// Output: true
}

// ballSource supplies a field from a formula, a box at a time: a ball of
// 1000 in a field of zeros.
type ballSource struct{ size [3]int }

func (b ballSource) ReadVolume(ctx context.Context, start, size [3]int, dst nt3d.VolumeSamples) error {
	at := 0
	for k := range size[2] {
		for j := range size[1] {
			for i := range size[0] {
				x, y, z := start[0]+i-b.size[0]/2, start[1]+j-b.size[1]/2, start[2]+k-b.size[2]/2
				if x*x+y*y+z*z < 100*100 {
					dst.Uint16[at] = 1000
				}
				at++
			}
		}
	}
	return ctx.Err()
}

// A volume too large to hold, or too slow to read at once, names a source
// for its samples instead of holding them. Renderers draw it in bricks,
// reading only the ones a picture needs.
func ExampleVolumeSource() {
	size := [3]int{3000, 3000, 1500}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{
		Size:   size,
		Source: ballSource{size}, Format: nt3d.VolumeUint16,
		Range: [2]float32{0, 1000}, // Nothing has read the samples yet.
	})
	if err != nil {
		panic(err)
	}
	fmt.Printf("%.0f GB of samples, none held\n", float64(volume.ByteSize())/1e9)
	center, _ := volume.At(1500, 1500, 750)
	corner, _ := volume.At(0, 0, 0)
	fmt.Println(center, corner)
	// Output:
	// 27 GB of samples, none held
	// 1000 0
}

// A plane that faces the camera, walked through the volume by its offset:
// what is nearer than it is cut away, the field is drawn on it in gray, a
// thin slab beyond it adds its brightest samples, and an outline shows
// where it meets the field's box. Locking it makes it a plane fixed in the
// volume, which the camera can then orbit.
func ExampleVolumeSection() {
	plane := nt3d.VolumeClip{Facing: true, Offset: -10} // 10 units nearer than the volume's middle.
	style := nt3d.VolumeStyle{
		Mode: nt3d.VolumeComposite,
		Clip: []nt3d.VolumeClip{plane},
		Sections: []nt3d.VolumeSection{{
			Plane:     plane,
			Thickness: 5, Slab: nt3d.VolumeSlabMax,
			Outline: nt3d.VolumeOutline{Color: color.RGBA{0, 224, 255, 255}},
		}},
	}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{64, 64, 32}, Uint8: make([]uint8, 64*64*32), Spacing: nt3dmath.Vec3{X: 1, Y: 1, Z: 2}})
	if err != nil {
		panic(err)
	}
	scene := nt3d.NewScene()
	node, err := scene.SetGeometry("scan", nt3d.Geometry{Volume: volume, VolumeStyle: style})
	if err != nil {
		panic(err)
	}
	frame, err := scene.Frame(nt3d.Camera{Elevation: 0, Azimuth: 0}.Fit(volume.Bounds(), 1), 64, 64)
	if err != nil {
		panic(err)
	}
	toward, _ := frame.VolumeView(node)
	fixed := plane.Resolve(volume.Bounds(), toward)
	fmt.Println(fixed.Facing, len(volume.Section(fixed)), "corners")
	// Output: false 4 corners
}

// A cloud, smoke or fog is a volume that scatters light: the sun reaches each
// place through what of the volume lies between, so it shades itself and its
// rim is bright against the light. Moving the sun is an edit of the style.
func ExampleVolumeScattering() {
	const n = 48
	fog := make([]uint8, n*n*n)
	for i := range fog {
		p := nt3dmath.Vec3{X: float32(i%n) - n/2, Y: float32(i/n%n) - n/2, Z: float32(i/n/n) - n/2}
		fog[i] = uint8(max(0, 255*(1-p.Dot(p)/(20*20))))
	}
	volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{n, n, n}, Uint8: fog})
	if err != nil {
		panic(err)
	}
	scene := nt3d.NewScene()
	_, err = scene.SetGeometry("puff", nt3d.Geometry{Volume: volume, VolumeStyle: nt3d.VolumeStyle{
		Mode:          nt3d.VolumeComposite,
		OpacityLength: 4, // The densest of it hides nearly all behind 4 units.
		Scattering: nt3d.VolumeScattering{
			Direction: nt3dmath.Vec3{X: 1}, Color: color.RGBA{255, 235, 205, 255}, Intensity: 1,
			Sky: color.RGBA{140, 180, 255, 255}, SkyIntensity: .2,
			Forward: .7,
		},
	}})
	if err != nil {
		panic(err)
	}
	// From the south, with the sun in the east: on the right.
	frame, err := scene.Frame(nt3d.Camera{Elevation: 0, Azimuth: -90}.Fit(volume.Bounds(), 1), 64, 64)
	if err != nil {
		panic(err)
	}
	picture, err := nt3d.NewSoftwareRenderer().Render(frame)
	if err != nil {
		panic(err)
	}
	east, _, _, _ := picture.At(42, 32).RGBA()
	west, _, _, _ := picture.At(22, 32).RGBA()
	fmt.Println("the sunny side is the brighter:", east > west+west/4)
	// Output: the sunny side is the brighter: true
}

// A ball that grows from one moment to the next. The samples are depths inside
// it, so that halfway between the two there is a ball of the size between, and
// not a faint one around a solid one.
func ExampleVolumeStyle_blend() {
	const n = 40
	ball := func(radius float32) *nt3d.Volume {
		depth := make([]float32, n*n*n)
		for i := range depth {
			p := nt3dmath.Vec3{X: float32(i%n) - n/2, Y: float32(i/n%n) - n/2, Z: float32(i/n/n) - n/2}
			depth[i] = radius - float32(math.Sqrt(float64(p.Dot(p))))
		}
		volume, err := nt3d.NewVolume(nt3d.VolumeGrid{Size: [3]int{n, n, n}, Float32: depth})
		if err != nil {
			panic(err)
		}
		return volume
	}
	before, after := ball(8), ball(16)
	scene := nt3d.NewScene()
	_, err := scene.SetGeometry("ball", nt3d.Geometry{Volume: before, VolumeNext: after, VolumeStyle: nt3d.VolumeStyle{
		Mode: nt3d.VolumeComposite, Blend: .5,
		// Clear up to the surface, at 0, and solid from there.
		Range:   [2]float32{-1, 1},
		Opacity: []nt3d.VolumeOpacityStop{{Value: .5, Opacity: 0}, {Value: .55, Opacity: 1}},
	}})
	if err != nil {
		panic(err)
	}
	// From the south, at the ball's middle.
	frame, err := scene.Frame(nt3d.Camera{Elevation: 0, Azimuth: -90}.Fit(before.Bounds(), 1), 64, 64)
	if err != nil {
		panic(err)
	}
	hit, ok := frame.PickVolume(32, 32, nt3d.VolumePick{Find: nt3d.VolumeFindOpacity})
	if !ok {
		panic("no ball")
	}
	middle := nt3dmath.Vec3{X: n / 2, Y: n / 2, Z: n / 2}
	out := hit.Position.Sub(middle)
	fmt.Printf("its radius is %.0f\n", math.Sqrt(float64(out.Dot(out))))
	// Output: its radius is 12
}

// A section at z = 3.5 shows the interpolated field between two sample
// layers. Moving the plane changes only the style.
func ExampleVolumeStyle_section() {
	style := nt3d.VolumeStyle{
		Mode:           nt3d.VolumeComposite,
		Clip:           []nt3d.VolumeClip{{Normal: nt3dmath.Vec3{Z: 1}, Offset: 3.5}},
		SectionOpacity: .8,
	}
	style.Clip[0].Offset += 1
	fmt.Println(style.Clip[0].Offset)
	// Output: 4.5
}

// A city tile's walls and roofs can be merged into one mesh when its textures
// live in a layered Texture: each vertex names the layer it samples, each layer
// can scale the material's surface scalars, and the tile draws in one batch
// without mipmaps bleeding across neighboring tiles as an atlas would.
func ExampleNewTextureArray() {
	fill := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	albedo, err := nt3d.NewTextureArray([]image.Image{
		fill(color.NRGBA{R: 190, G: 85, B: 60, A: 255}), // Layer 0: brick wall
		fill(color.NRGBA{R: 70, G: 95, B: 130, A: 255}), // Layer 1: slate roof
	}, nt3d.TextureOptions{})
	if err != nil {
		log.Fatal(err)
	}
	layers, err := nt3d.NewLayerTable([]nt3d.LayerStyle{
		{Roughness: 0.9},
		{Roughness: 0.45},
	})
	if err != nil {
		log.Fatal(err)
	}

	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	n := nt3dmath.Vec3{Z: 1}
	tile := nt3d.Geometry{
		Vertices: []nt3d.Vertex{
			{Position: nt3dmath.Vec3{X: -1, Y: -0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 0, Y: -0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 0, Y: 0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: -1, Y: 0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 0, Y: -0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: -0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 1, Y: 0.5}, Normal: n, Color: white},
			{Position: nt3dmath.Vec3{X: 0, Y: 0.5}, Normal: n, Color: white},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
		UV: []nt3d.UV{
			{U: 0, V: 3}, {U: 3, V: 3}, {U: 3, V: 0}, {U: 0, V: 0},
			{U: 0, V: 3}, {U: 3, V: 3}, {U: 3, V: 0}, {U: 0, V: 0},
		},
		Layer: []uint16{0, 0, 0, 0, 1, 1, 1, 1},
		Material: &nt3d.Material{
			Shading: nt3d.ShadePBR,
			Texture: albedo,
			Repeat:  true,
			PBR:     nt3d.PBRStyle{Roughness: 1},
			Layers:  layers,
		},
	}

	scene := nt3d.NewScene()
	if _, err := scene.SetGeometry("tile", tile); err != nil {
		log.Fatal(err)
	}
	cam := nt3d.Camera{
		Projection: nt3d.Orthographic,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Z: 3}),
		Xmag:       1,
		Ymag:       0.5,
		Near:       0.1,
		Far:        10,
	}
	frame, err := scene.StillFrame(cam, 32, 16)
	if err != nil {
		log.Fatal(err)
	}
	sw := nt3d.NewSoftwareRenderer()
	defer sw.Close()
	img, err := sw.Render(frame)
	if err != nil {
		log.Fatal(err)
	}
	wall, roof := rgba(img, 8, 8), rgba(img, 24, 8)
	fmt.Println("layers:", albedo.Layers(), "batches:", frame.Stats().Batches, "wall redder:", wall.R > roof.R, "roof bluer:", roof.B > wall.B)
	// Output: layers: 2 batches: 1 wall redder: true roof bluer: true
}

// A building's lower tier and upper shaft can be merged into one mesh while
// keeping each surface's own outline width and color in NewLayerTable; with
// Outline.Crease > 0, the flat seam where the two layers meet draws a crease
// line using the higher layer's outline style.
func ExampleNewLayerTable() {
	lowInk := color.RGBA{R: 40, G: 44, B: 52, A: 255}
	highInk := color.RGBA{R: 92, G: 48, B: 28, A: 255}
	layers, err := nt3d.NewLayerTable([]nt3d.LayerStyle{
		{OutlineWidth: 1.5, OutlineColor: lowInk},
		{OutlineWidth: 2.5, OutlineColor: highInk},
	})
	if err != nil {
		log.Fatal(err)
	}

	stone := color.RGBA{R: 230, G: 228, B: 222, A: 255}
	n := nt3dmath.Vec3{Z: 1}
	facade := nt3d.Geometry{
		Vertices: []nt3d.Vertex{
			// Lower tier (Y in [-1, 0], layer 0)
			{Position: nt3dmath.Vec3{X: -0.8, Y: -0.8}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: 0.8, Y: -0.8}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: 0.8, Y: 0}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: -0.8, Y: 0}, Normal: n, Color: stone},
			// Coplanar upper shaft (Y in [0, 0.8], layer 1)
			{Position: nt3dmath.Vec3{X: -0.8, Y: 0}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: 0.8, Y: 0}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: 0.8, Y: 0.8}, Normal: n, Color: stone},
			{Position: nt3dmath.Vec3{X: -0.8, Y: 0.8}, Normal: n, Color: stone},
		},
		Indices:  []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
		Layer:    []uint16{0, 0, 0, 0, 1, 1, 1, 1},
		Material: &nt3d.Material{Shading: nt3d.ShadeUnlit, Layers: layers},
		Outline:  nt3d.OutlineStyle{Crease: 35},
	}

	scene := nt3d.NewScene()
	if _, err := scene.SetGeometry("facade", facade); err != nil {
		log.Fatal(err)
	}
	cam := nt3d.Camera{
		Projection: nt3d.Orthographic,
		Pose:       nt3dmath.Translation(nt3dmath.Vec3{Z: 3}),
		Xmag:       1,
		Ymag:       1,
		Near:       0.1,
		Far:        10,
	}
	frame, err := scene.StillFrame(cam, 64, 64)
	if err != nil {
		log.Fatal(err)
	}
	frame.Linear = false
	sw := nt3d.NewSoftwareRenderer()
	defer sw.Close()
	img, err := sw.Render(frame)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("batches:", frame.Stats().Batches, "seam pixel:", rgba(img, 32, 32) == highInk, "upper face:", rgba(img, 32, 16) == stone)
	// Output: batches: 1 seam pixel: true upper face: true
}

// FrameOptions.Occlude conservatively skips geometry and sub-mesh triangle
// clusters hidden behind nearer opaque occluders from the camera's viewpoint,
// reusing OcclusionScratch across frames and reporting savings in Frame.Stats.
func ExampleFrameOptions_occlude() {
	mat := &nt3d.Material{Shading: nt3d.ShadePBR, PBR: nt3d.PBRStyle{Roughness: 0.75}}
	frontWall, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:     nt3dmath.Vec3{X: 16, Y: 4, Z: 20},
		Color:    color.RGBA{R: 185, G: 175, B: 165, A: 255},
		Material: mat,
	})
	if err != nil {
		log.Fatal(err)
	}
	frontWall.Occluders = []nt3d.Occluder{{
		Footprint: [][2]float32{{-8, -2}, {8, -2}, {8, 2}, {-8, 2}},
		MinZ:      -10,
		MaxZ:      10,
	}}

	rearBlock, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:     nt3dmath.Vec3{X: 4, Y: 4, Z: 8},
		Color:    color.RGBA{R: 130, G: 150, B: 175, A: 255},
		Material: mat,
	})
	if err != nil {
		log.Fatal(err)
	}

	scene := nt3d.NewScene()
	frontID, _ := scene.SetGeometry("front-tower", frontWall)
	_ = scene.SetTransform(frontID, nt3dmath.Translation(nt3dmath.Vec3{Z: 10}))
	for i, pos := range []nt3dmath.Vec3{{X: -3, Y: 12, Z: 4}, {X: 3, Y: 14, Z: 4}} {
		id, _ := scene.SetGeometry(fmt.Sprintf("rear-%d", i), rearBlock)
		_ = scene.SetTransform(id, nt3dmath.Translation(pos))
	}

	cam := nt3d.Camera{
		Projection: nt3d.Perspective,
		Target:     nt3dmath.Vec3{Z: 8},
		Distance:   14,
		Azimuth:    -90,
		Elevation:  -12,
		FOV:        55,
	}
	var draws []nt3d.Draw
	var scratch nt3d.OcclusionScratch
	frame, err := scene.StillFrameInto(draws, cam, 128, 72, nt3d.FrameOptions{
		SkipHidden:       true,
		SkipCulled:       true,
		Occlude:          true,
		OcclusionScratch: &scratch,
	})
	if err != nil {
		log.Fatal(err)
	}
	stats := frame.Stats()
	fmt.Println("drawn:", stats.DrawnInstances, "occluded draws:", frame.Occluded(), "saved tris:", stats.OccludedTriangles)
	// Output: drawn: 1 occluded draws: 2 saved tris: 24
}
