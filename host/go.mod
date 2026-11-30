module nimbleterminal.dev/nt3d/host

go 1.26.8

require (
	github.com/gogpu/gogpu v0.56.0
	github.com/gogpu/gpucontext v0.32.1
	github.com/gogpu/gputypes v0.9.2
	github.com/gogpu/wgpu v0.35.6
)

require (
	github.com/go-webgpu/goffi v0.6.8 // indirect
	github.com/go-webgpu/webgpu v0.5.5 // indirect
	github.com/gogpu/naga v0.22.7 // indirect
	golang.org/x/sys v0.47.0 // indirect
)

replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261130033321-a5928139318c
