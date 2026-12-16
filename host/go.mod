module nimbleterminal.dev/nt3d/host

go 1.26.8

require (
	github.com/go-webgpu/goffi v0.6.9-0.20261213231421-384c00c72a45
	github.com/gogpu/gogpu v0.56.0
	github.com/gogpu/gpucontext v0.32.1
	github.com/gogpu/gputypes v0.9.2
	github.com/gogpu/wgpu v0.35.7
)

require (
	github.com/go-webgpu/webgpu v0.5.5 // indirect
	github.com/gogpu/naga v0.22.8 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/gogpu/wgpu => github.com/neomantra/wgpu v0.0.0-20261213223344-84bcc0aa131c
