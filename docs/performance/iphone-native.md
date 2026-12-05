# Native iOS on an iPhone 17 Pro Max: minutes of flight, Low Power Mode, harmonics

Measured on 2026-12-05 with `examples/splats` built for `GOOS=ios GOARCH=arm64`
(Go 1.26.8, `Release-iphoneos` through `host/ios/build.sh`) at `dbc4ffe`, and
run with:

```sh
python3 host/ios/device.py --device iPhone --app bin/ios/splats/device/NT3DSplats.app \
  --console --env NT3D_IOS_KEEP_AWAKE=1 -- -n 500000 -duration 5m -exit [-sh 3 -palette]
```

- Device: an iPhone 17 Pro Max (`iPhone18,2`). The iOS version and whether it
  was on its charger were not recorded.
- Target: the whole screen, `1320×2868` px at native scale 3 (safe-area insets
  `62 0 34 0` pt), `BGRA8Unorm`, through `gogpu/wgpu`'s Metal backend. That is
  29% more pixels than the `1320×2226` canvas of a Safari tab.
- The cloud: the example's synthetic one, 500 thousand half-transparent splats
  with no splat budget, flown around for five minutes untouched.
- Each half minute is one `flightBucket` the app reports; waits of 100 ms or
  more are counted after the first two seconds. The three five-minute runs'
  buckets are in [`iphone-native/flight.jsonl`](iphone-native/flight.jsonl).
- Runs in order: the plain cloud, the cloud with harmonics seven minutes after
  it ended, and Low Power Mode last. One run each, so read the frame rates as
  within a tenth.

## Summary

| Run | Frames a second, first → last half minute | Mean | Median frame | Waits ≥ 100 ms | App CPU a frame (encode) | Footprint |
| --- | --- | --- | --- | --- | --- | --- |
| Plain cloud | 27.1 → 24.5 | 25.4 | 37 → 41 ms | 0 | 3.7–4.0 ms | 495 → 506 MB |
| Degree-3 harmonics, paletted | 30.9 → 24.1 | 25.9 | 33 → 41 ms | 0 | 7.4–7.9 ms | 541 → 552 MB |
| Low Power Mode, plain cloud | 13.9 → 14.2 | 14.2 | 67–73 ms | 40 | 3.9–4.3 ms | 494 → 500 MB |

## Five minutes of flight

| Half minute | 0–30 | 30–60 | 60–90 | 90–120 | 120–150 | 150–180 | 180–210 | 210–240 | 240–270 | 270–300 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Plain | 27.1 | 25.6 | 26.1 | 25.6 | 25.5 | 25.3 | 25.1 | 24.9 | 24.6 | 24.5 |
| Harmonics | 30.9 | 27.8 | 26.1 | 25.5 | 25.4 | 25.2 | 24.9 | 24.8 | 24.6 | 24.1 |
| Low Power Mode | 13.9 | 14.4 | 14.2 | 14.3 | 14.3 | 14.4 | 14.2 | 14.3 | 13.9 | 14.2 |

- **The frame rate falls about a tenth over five minutes, and is still
  falling slowly at the end.** It is GPU-bound throughout: the app's own work
  is 4 ms of a 37–41 ms frame (`Scene.Frame` 0.02 ms, the rest
  `GPUSession.Encode`), and the host spends 29–34 ms of each frame waiting for
  a drawable. An earlier three-minute run that started cold went 31.3, 29.8,
  28.5, 27.9, 27.4, 27.4, so the first minute or two depend on how warm the
  phone is.
- **No wait of 100 ms or more** in either normal run after the first two
  seconds. The worst frame was 84 ms, in the plain run's second half minute.
- Safari's three minutes on this phone (2026-12-01,
  [phone-splats.md](phone-splats.md)) fell from 41.5 to 35.7 at 500 thousand
  splats. Counting pixels a second, native's 24.5 at `1320×2868` is about 12%
  below Safari's 35.7 at `1320×2226`. The runs were days apart and the phone's
  temperature was not known either time, so this is a direction to look in,
  not a measured gap. The M5 iPad showed the same direction at 1 and 2 million
  splats ([ipad-native.md](ipad-native.md)).

## Low Power Mode

- **It holds 14.2 frames a second for all five minutes, 44% below the plain
  run's mean of 25.4.** The median frame is 67 ms. The app's work is unchanged
  (4.2 ms), and the host waits 56–60 ms a frame for a drawable, so the GPU
  runs slower and the CPU does not.
- It does not decline the way the normal runs do, which fits a fixed lower
  clock rather than the phone warming up.
- **This is the only run with waits of 100 ms or more:** 40 in five minutes,
  25 of them in the first half minute and 9 in the ninth, with the worst at
  133 ms. A frame's 95th percentile is 84–100 ms.
- Frame times alone cannot tell this from a slow app, as the host guide says.
  Here the app's flat 4 ms of work against a doubled drawable wait is what
  shows it was the device.

## A cloud with spherical harmonics

`-sh 3 -palette`: each splat has degree-3 harmonics (16 coefficients a color
channel), shared through a palette that `SHPaletteBuild` makes at load, as a
captured cloud's are in a SOG file.

- **Building the palette took 8.0 s** (`cloudMadeMs` 8048) on the phone,
  against 0.17–0.33 s for the same cloud without harmonics. That is what
  `nt3d-palette` exists to do ahead of time.
- **On the GPU, harmonics cost nothing visible at this size.** The rate ended
  at 24.1, against the plain run's 24.5; its higher start (30.9) is the phone
  having cooled for seven minutes first.
- **On the CPU, encoding takes twice as long:** 7.4–7.9 ms a frame against
  3.7–4.0 ms. That still leaves the frame GPU-bound.
- Memory: 541 MB footprint against 495 MB, so 46 MB more for the palette and
  its labels, with about 2.8 GB still available.

## Memory over five minutes

| Run | Frames | Footprint growth | Per frame |
| --- | --- | --- | --- |
| Plain | 7,634 | 11.2 MB | 1.68 KB |
| Harmonics | 7,781 | 11.2 MB | 1.67 KB |
| Low Power Mode | 4,261 | 6.1 MB | 1.63 KB |

- **The process footprint grows about 1.65 KB for every frame drawn, in all
  three runs.** It tracks frames rather than time: Low Power Mode drew about
  half the frames and grew about half as much.
- The Go heap does not grow (it moves between 40 and 107 MB in every run), so
  the growth is outside Go. That points at the Metal path, which this record
  did not separate further.
- At this frame rate that is 2 MB a minute. At 120 frames a second it would be
  about 12 MB a minute, which matters for an app left running. It is in
  `ROADMAP.md`.

## Starting

| | |
| --- | --- |
| Making the plain cloud | 0.17–0.33 s |
| First frame, first launch after installing (pipelines compiled) | 1.63 s |
| First frame, later launches | 0.24–0.43 s |
| Memory available to the app at start | 3,256 MB (2,985 MB after the 8 s palette build) |
