module nimbleterminal.dev/nt3d/examples/splats

go 1.26.8

require (
	nimbleterminal.dev/nt3d v0.14.0
	nimbleterminal.dev/nt3d/host v0.0.0
)

require (
	github.com/charmbracelet/x/ansi v0.12.1 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/go-webgpu/goffi v0.6.9-0.20261213231421-384c00c72a45 // indirect
	github.com/go-webgpu/webgpu v0.5.5 // indirect
	github.com/gogpu/gogpu v0.56.0 // indirect
	github.com/gogpu/gpucontext v0.32.1 // indirect
	github.com/gogpu/gputypes v0.9.2 // indirect
	github.com/gogpu/naga v0.22.8 // indirect
	github.com/gogpu/wgpu v0.35.7 // indirect
	github.com/klauspost/compress v1.21.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.33 // indirect
	github.com/rivo/uniseg v0.4.8-0.20261110175422-3a370411ca06 // indirect
	golang.org/x/image v0.49.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	nimbleterminal.dev/ntcanvas v0.3.1 // indirect
	nimbleterminal.dev/ntgpuimage v0.7.0 // indirect
)

replace nimbleterminal.dev/nt3d => ../..

replace nimbleterminal.dev/nt3d/host => ../../host

replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261213223344-84bcc0aa131c
