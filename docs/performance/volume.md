# Volume rendering: upload and frame cost

Measured on 2026-12-14, Apple M5 Max (Metal), darwin/arm64, Go 1.27.5, with the
change that added `Volume`. The fields are the tests' synthetic phantom: a
soft shell with a bright and a dimmer inclusion, most of the box empty.

What these runs say:

- **A volume is paid for once.** Its samples go to the GPU in one upload, at
  the rate the device takes texture data, and no frame after that uploads a
  texture, whatever the camera, the node's transform or the style do. The
  test asserts it.
- **A GPU frame costs milliseconds, and grows slowly with the grid**, since a
  ray's samples follow the volume's depth in steps, not its sample count: 85
  times the samples cost about three times the frame.
- **Software is usable at the size an application shows**: 7 to 25 ms for a
  320×320 picture on eight goroutines, the size the first consumer draws.
- **Nothing is copied.** `NewVolume` makes one small allocation and reads the
  samples once for their range; a style edit and the next frame take 3 µs.

## GPU: upload apart from steady frames

`TestGPUVolumeUploadAndFrameCost` (`go test -tags webgpu -run
TestGPUVolumeUploadAndFrameCost -v .`). The pipelines are made first with a
volume of 64 samples, so the upload is timed alone: `GPUSession.Upload` and
the first frame, which waits for the texture. Then 24 frames at 640×480, each
with the camera turned and the style's range changed, drawn and read back
(`RenderToImage`); the software column is one frame at the same size.

| Grid | Samples | Mode | On the GPU | Upload | Frame, mean | Frame, best | Software frame |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| 128×128×48, spacing 1×1×2.5 | int16 | MIP | 1.5 MB | 8.9 ms | 2.4 ms | 1.7 ms | 15 ms |
| 128×128×48, spacing 1×1×2.5 | int16 | composite | 1.5 MB | 3.3 ms | 1.6 ms | 1.4 ms | 29 ms |
| 256×256×128, spacing 1×1×2 | uint16 | MIP | 16 MB | 10 ms | 3.3 ms | 2.5 ms | 30 ms |
| 256×256×128, spacing 1×1×2 | uint16 | composite | 16 MB | 7.6 ms | 2.6 ms | 2.0 ms | 52 ms |
| 512×512×256, spacing 1×1×2 | int16 | MIP | 128 MB | 49 ms | 6.4 ms | 4.8 ms | 96 ms |
| 512×512×256, spacing 1×1×2 | int16 | composite | 128 MB | 51 ms | 4.8 ms | 3.6 ms | 87 ms |

The bytes on the GPU are the samples', exactly: one byte or two a sample, in
one 3D texture with no mip levels. Large uploads run at about 2.5 GB/s; the
small one is dominated by the first frame's fixed costs. The first MIP row's
upload includes one-time work the later rows do not repeat.

A steady frame allocates about 2,100 times, of which about 1,550 are a frame
without a volume through the same readback path. The rest belong to the two
extra passes a frame with a volume records for its depth snapshot (as soft
particles and transmission do). Preparing the volume's draw itself, its
uniform included, allocates nothing.

Compositing is faster than projecting on the GPU where rays end early in
opaque samples; a projection samples every ray's whole stretch.

### NVIDIA GB10, Vulkan

The same test on 2026-12-14 on an NVIDIA GB10 (Vulkan, linux/arm64, Go
1.27.4). The volume tests pass there as on Metal, with the Khronos
validation layer loaded and silent, and the volume demo matches the
reference picture recorded on Metal.

| Grid | Samples | Mode | On the GPU | Upload | Frame, mean | Frame, best | Software frame |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| 128×128×48, spacing 1×1×2.5 | int16 | MIP | 1.5 MB | 4.4 ms | 1.1 ms | 0.6 ms | 33 ms |
| 128×128×48, spacing 1×1×2.5 | int16 | composite | 1.5 MB | 3.9 ms | 1.2 ms | 0.9 ms | 60 ms |
| 256×256×128, spacing 1×1×2 | uint16 | MIP | 16 MB | 11 ms | 1.6 ms | 1.0 ms | 63 ms |
| 256×256×128, spacing 1×1×2 | uint16 | composite | 16 MB | 8.9 ms | 2.2 ms | 1.6 ms | 52 ms |
| 512×512×256, spacing 1×1×2 | int16 | MIP | 128 MB | 58 ms | 3.3 ms | 2.5 ms | 69 ms |
| 512×512×256, spacing 1×1×2 | int16 | composite | 128 MB | 75 ms | 2.6 ms | 2.0 ms | 81 ms |

A steady frame allocates about 670 times there.

## Software

`go test -run '^$' -bench Volume .`: a frame and its picture at 320×320 from
a turning perspective camera, and the costs that are not drawing.

| Benchmark | Grid | Time | Allocated |
| --- | --- | ---: | ---: |
| `BenchmarkSoftwareVolumeMIP` | 128×128×48 | 7.5 ms | 2.5 MB, 29 allocs |
| `BenchmarkSoftwareVolumeMIP` | 256×256×128 | 15 ms | 2.5 MB, 27 allocs |
| `BenchmarkSoftwareVolumeComposite` | 128×128×48 | 14 ms | 2.5 MB, 27 allocs |
| `BenchmarkSoftwareVolumeComposite` | 256×256×128 | 25 ms | 2.5 MB, 27 allocs |
| `BenchmarkVolumeStyleEdit` | 128×128×48 | 2.7 µs | 4.4 KB, 15 allocs |
| `BenchmarkNewVolume` | 128×128×48 | 0.56 ms | 288 B, 1 alloc |
| `BenchmarkNewVolume` | 256×256×128 | 6.0 ms | 288 B, 1 alloc |

The 2.5 MB a frame is the picture, its depth and its working colors, which
every software frame allocates; none of it grows with the volume. Rows are
cast on up to eight goroutines. `NewVolume`'s time is its one pass over the
samples for their range.

## Bricks, lighting and size

Measured on 2026-12-15 on the same Apple M5 Max (Metal), with the changes
that added bricks, sections, lighting and labels.
`TestGPUVolumeCostBySize` (`go test -tags webgpu -run TestGPUVolumeCostBySize
-v .`) draws each grid whole and in bricks (the same samples from a
`VolumeSource`), as a maximum projection, composited, and composited with
gradient lighting: the first frame, which reads and uploads everything the
view wants, then 16 frames at 640×480 with the camera turning, drawn and
read back.

| Grid | Samples | Held | MIP | Composite | Lit | Textures | Bricks held |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| 128³ | int16 | whole | 2.1 ms | 1.6 ms | 8.6 ms | 4.0 MB | |
| 128³ | int16 | bricks | 1.8 ms | 1.9 ms | 9.8 ms | 4.4 MB | 64 of 64 |
| 256³ | int16 | whole | 2.8 ms | 3.0 ms | 16 ms | 32 MB | |
| 256³ | int16 | bricks | 3.3 ms | 3.2 ms | 19 ms | 35 MB | 512 of 512 |
| 512×512×128 | int16 | whole | 2.6 ms | 2.5 ms | 6.2 ms | 64 MB | |
| 512×512×128 | int16 | bricks | 3.2 ms | 1.9 ms | 7.2 ms | 75 MB | 1024, or 136 composited |
| 512×512×128 at 1×1×4 | int16 | whole | 5.4 ms | 4.5 ms | 28 ms | 64 MB | |
| 512×512×128 at 1×1×4 | int16 | bricks | 6.7 ms | 5.5 ms | 33 ms | 75 MB | 1024 of 1024 |
| 512³ | uint8 | whole | 6.1 ms | 5.3 ms | 15 ms | 128 MB | |
| 512³ | uint8 | bricks | 10 ms | 6.8 ms | 35 ms | 140 MB | 4096, or 3320 composited |

Frame times are means; the best frames are a fifth to a third less.

- **Bricks cost a tenth to a fifth more a frame** than one texture, for the
  page table read each sample makes, and a tenth more memory, for the
  samples bricks share with their neighbors. An 8-bit volume loses more,
  since in bricks its samples are mixed in the shader, eight reads each,
  where one texture is filtered by the sampler in one.
- **Bricks the style leaves transparent are not loaded.** The even
  512×512×128 phantom, most of whose box is empty, is composited from 136
  of its 1,024 bricks, and so drawn faster in bricks than whole.
- **Lighting costs three to six times an unlit frame**, for the six more
  reads of each sample that is not transparent. It stays interactive here
  at every size; where it does not, light the volume when it settles.
- **An uneven grid costs its depth.** At 1×1×4 the same samples make a
  volume four times as deep in local units, crossed in steps of half the
  finest spacing: about twice the samples a ray, and twice the frame.
- **The first frame** of a volume in bricks reads and uploads what the view
  wants: 8 to 100 ms for these, 300 ms for the 4,096 bricks of 512³.

A volume larger than its budget: 1024×1024×512 bytes from a formula, 512 MB
of samples, under `VolumeBudget{Bytes: 256 << 20}`. The first frame took
1.4 s, most of it the source's formula: every brick in view is read once to
learn what it holds, 16,384 of them, of which the style shows 2,254. Those
fit the budget, and the frames after took 7.9 ms each with the camera
turning, with nothing more read, uploaded or evicted.

Under 64 MB, where what the view shows does not fit, the first frame took
0.45 s (the ranges being known by then) and held 1,632 bricks in full and
drew the other 622 from the coarse copy, a sample for every four each way:
the whole view, blurred at the back. Frames after took 9.8 ms, each
replacing about 40 bricks that had crossed the boundary as the camera
turned.

### NVIDIA GB10, Vulkan

The same test on 2026-12-15 on the NVIDIA GB10 (Vulkan, linux/arm64, Go
1.27.4). The volume and clip plane tests pass there as on Metal, bricks,
sections, lighting, labels and picks included, with the Khronos validation
layer loaded and silent.

| Grid | Samples | Held | MIP | Composite | Lit | Bricks held |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| 128³ | int16 | whole | 1.4 ms | 1.7 ms | 3.1 ms | |
| 128³ | int16 | bricks | 2.2 ms | 2.5 ms | 6.3 ms | 64 of 64 |
| 256³ | int16 | whole | 2.1 ms | 3.2 ms | 6.9 ms | |
| 256³ | int16 | bricks | 3.6 ms | 4.3 ms | 11 ms | 512 of 512 |
| 512×512×128 at 1×1×4 | int16 | whole | 4.0 ms | 4.1 ms | 9.7 ms | |
| 512×512×128 at 1×1×4 | int16 | bricks | 6.1 ms | 6.6 ms | 19 ms | 1024 of 1024 |
| 512³ | uint8 | whole | 4.8 ms | 5.5 ms | 8.5 ms | |
| 512³ | uint8 | bricks | 19 ms | 19 ms | 30 ms | 3320 of 4096 |

Bricks cost more there than on Metal, half again to twice a whole texture's
frame and more for the 8-bit grid, whose best frames (5 ms) are a quarter of
its mean: the readback of each frame, which this test times with it, varies
more on that machine. The 1024×1024×512 volume under a 256 MB budget took
1.9 s for its first frame and 21 ms a frame after, 4.8 ms at best.

Software, `go test -run '^$' -bench SoftwareVolume .`, 320×320: lighting
takes a composited frame of the 128×128×48 grid from 15 ms to 71 ms, and of
256×256×128 from 28 ms to 85 ms. With sections, bricks and labels to look
for, an unlit ray costs a little more than the table above has it: a
maximum projection 9 and 18 ms for the two grids where it was 7.5 and 15,
a composited frame 15 and 28 ms where it was 14 and 25, and a style edit
3.0 µs.

## Scattered light

`task sky`'s cumulus, 296×200×148 bytes of which about 4% is cloud, on 2026-12-16 on an Apple M5 Max (Metal, Go 1.27.5): the mean of 30 frames of `NewGPURenderer`, readback included, the camera turning half a degree a frame, before rays leapt through clear air and after.

| Frame | Every step taken | Leaping |
| --- | ---: | ---: |
| 800×500 | 2.6 ms | 1.6 ms |
| 1600×1000 | 7.1 ms | 2.8 ms |
| 2560×1600 | 15.7 ms | 4.9 ms |
| 2560×1600, the cloud filling it | 19.5 ms | 7.8 ms |

The two pictures are the same to the last bit in software (`TestVolumeRaysLeapOnlyClearAir`). Making the grid of light anew costs a little over 1 ms when the sun moves, of which most is the sweep through it on one goroutine; with a few goroutines to each of its 96 slices it took 6, most of it waking them. A new density costs about 20 ms, once.

### In a page

`task sky` built for the browser, in headless Chrome on the same machine at 1348×900 and two pixels to a point, at midday with the sun moving: frames a second as the demo's own status line counts them.

| | Before | After |
| --- | ---: | ---: |
| Left alone | 24 | 27 |
| Orbiting | 27 | 36 |

Go has one thread there. Working the sun's light out anew took 28 ms of WebAssembly and takes 11: a sweep without bounds to check, and the sun's depths in a texture of their own, a quarter of what was uploaded. The demo's own sky took 36 ms and takes 9, worked out for 41 bearings from the sun and mixed for the rest. What is left of a frame is mostly the picture's way through the terminal. A demo's clock also no longer waits for its next tick when it finds a frame unfinished, which had turned a frame of a little over a thirtieth of a second into two.

### A cloud that changes

The same demo once its cloud churns (`Geometry.VolumeNext`), on the same machine. A moment of it, nine million samples, takes 17 ms to work out natively and its light 18, on a goroutine; one thread of WebAssembly takes about 460 ms and 300, in pieces of a few milliseconds with rests between. A 1600×1000 frame, orbiting, takes 11.2 ms with the cloud changing and 11.3 with it held, sky, sun and readback included. In headless Chrome, no task held the page for 50 ms either way; left alone the page made as many GPU submissions a second as before, and orbiting 45 to the 53 before.

## Not measured here

Phones and integrated GPUs, where eight texture reads a sample for 16-bit
and float volumes, and the six more of a lit one, will cost more than they do
here; float volumes' frame
times, which the parity tests draw but this test does not time; browsers, where the shader was
compiled and drawn by headless Chrome but not timed; and WebAssembly, which
`task bench` times for the software benchmarks.
