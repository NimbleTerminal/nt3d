module nimbleterminal.dev/nt3d/examples/gpuboxes

go 1.26.8

require (
	github.com/gogpu/gogpu v0.56.0
	github.com/gogpu/gpucontext v0.32.1
	github.com/gogpu/gputypes v0.9.2
	github.com/gogpu/wgpu v0.35.6
	nimbleterminal.dev/nt3d v0.12.0
)

require (
	github.com/charmbracelet/x/ansi v0.11.9 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/go-webgpu/goffi v0.6.8 // indirect
	github.com/go-webgpu/webgpu v0.5.5 // indirect
	github.com/gogpu/naga v0.22.7 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	nimbleterminal.dev/ntcanvas v0.2.0 // indirect
	nimbleterminal.dev/ntgpuimage v0.6.1-0.20261130050527-2f4a47e05df9 // indirect
)

replace nimbleterminal.dev/nt3d => ../..

replace github.com/gogpu/naga => github.com/neomantra/naga v0.0.0-20261129190434-4d541ee4fc51

replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261130033724-7106b541f68b
