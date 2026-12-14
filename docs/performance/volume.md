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

## Not measured here

Phones and integrated GPUs, where eight texture reads a sample for 16-bit
and float volumes will cost more than they do here; float volumes' frame
times, which the parity tests draw but this test does not time; browsers, where the shader was
compiled and drawn by headless Chrome but not timed; and WebAssembly, which
`task bench` times for the software benchmarks.
