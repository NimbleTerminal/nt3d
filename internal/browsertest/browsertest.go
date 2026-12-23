// Copyright (c) 2026 Neomantra Corp.

// Package nt3dbrowsertest builds a page of an example, loads it in a headless
// Chrome, and hands a test what the page reports: the browser half of the
// examples' tests.
//
// A test is skipped where there is no Chrome, or none that gives WebGPU, unless
// NT3D_BROWSER_TEST=required, which makes that a failure. NT3D_CHROME names the
// Chrome to use.
package nt3dbrowsertest

import (
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Page is a directory a test fills with a page's files, for Reports to load.
type Page struct {
	// NoGPU leaves out the flags that turn WebGPU on, for a page that is to
	// draw without it.
	NoGPU bool
	// Flags are more flags for Chrome.
	Flags []string

	t        *testing.T
	dir      string
	chrome   string
	software bool
}

// New is an empty page, for a test that a Chrome is there to run.
func New(t *testing.T) *Page {
	t.Helper()
	p := &Page{t: t, chrome: chrome(), software: runtime.GOOS == "linux" && onGitHub()}
	if p.chrome == "" {
		p.Unavailable("no Chrome found; set NT3D_CHROME to one")
	}
	p.dir = t.TempDir()
	return p
}

// Unavailable ends a test this machine's browser cannot run: skipped, or
// failed where browser tests are required.
func (p *Page) Unavailable(format string, args ...any) {
	p.t.Helper()
	if os.Getenv("NT3D_BROWSER_TEST") == "required" {
		p.t.Fatalf(format, args...)
	}
	p.t.Skipf(format, args...)
}

// Software reports whether the browser draws without a GPU, as on a CI runner:
// a device it loses, or a copy it refuses, is then the runner's failing.
func (p *Page) Software() bool { return p.software }

// Write puts a file on the page, at a path under its address.
func (p *Page) Write(path string, data []byte) {
	p.t.Helper()
	path = filepath.Join(p.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// Copy puts files on the page under their own names.
func (p *Page) Copy(files ...string) {
	p.t.Helper()
	for _, file := range files {
		p.copy(file, filepath.Base(file))
	}
}

func (p *Page) copy(from, to string) {
	p.t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		p.t.Fatal(err)
	}
	p.Write(to, data)
}

// Build compiles the package in the test's directory for the browser, as the
// page's app.wasm, and puts Go's wasm_exec.js beside it.
func (p *Page) Build() {
	p.t.Helper()
	p.BuildPackage(".", "")
}

// BuildPackage is Build for a package elsewhere and a directory of the page.
func (p *Page) BuildPackage(pkg, dir string) {
	p.t.Helper()
	p.Run([]string{"GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0"}, "go", "build", "-o", filepath.Join(p.dir, dir, "app.wasm"), pkg)
	p.copy(filepath.Join(p.Run(nil, "go", "env", "GOROOT"), "lib", "wasm", "wasm_exec.js"), filepath.Join(dir, "wasm_exec.js"))
}

// BuildTinyGo is Build with TinyGo and its Boehm collector. The test is skipped
// where TinyGo is not installed.
func (p *Page) BuildTinyGo() {
	p.t.Helper()
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		p.t.Skip("tinygo not installed")
	}
	requireTinyGoRelease(p.t, tinygo)
	p.Run(nil, tinygo, "build", "-target", "wasm", "-no-debug", "-gc=boehm", "-o", filepath.Join(p.dir, "app.wasm"), ".")
	p.copy(filepath.Join(p.Run(nil, tinygo, "env", "TINYGOROOT"), "targets", "wasm_exec.js"), "wasm_exec.js")
}

// Run runs a command, with more environment, and returns its standard output.
// The test fails if the command does.
func (p *Page) Run(env []string, name string, args ...string) string {
	p.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	var out, problems strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &problems
	if err := cmd.Run(); err != nil {
		p.t.Fatalf("%s %s: %v\n%s%s", name, strings.Join(args, " "), err, out.String(), problems.String())
	}
	return strings.TrimSpace(out.String())
}

// Path is where a file of the page is on disk, for a command that writes it.
func (p *Page) Path(path string) string { return filepath.Join(p.dir, filepath.FromSlash(path)) }

// Reports loads the page at an address, such as "/?bench", and yields what it
// posts to /report, read into an R, until the loop is left. A page that takes
// longer than limit fails the test, which says it was waiting for what.
func Reports[R any](p *Page, address, what string, limit time.Duration) iter.Seq[R] {
	return func(yield func(R) bool) {
		p.t.Helper()
		reports := make(chan R, 32)
		files := http.FileServer(http.Dir(p.dir))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/report" {
				files.ServeHTTP(w, r)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			var rep R
			if json.Unmarshal(body, &rep) == nil {
				select {
				case reports <- rep:
				default:
				}
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		defer p.start(server.URL + address)()

		deadline := time.After(limit)
		for {
			select {
			case rep := <-reports:
				if !yield(rep) {
					return
				}
			case <-deadline:
				if p.software {
					p.Unavailable("without a GPU, the page sent no report of %s in %v", what, limit)
				}
				p.t.Fatalf("the page sent no report of %s in %v", what, limit)
			}
		}
	}
}

// start opens the address in a Chrome with a profile of its own, and returns
// what ends it.
func (p *Page) start(url string) (stop func()) {
	p.t.Helper()
	profile, err := os.MkdirTemp("", "nt3d-chrome-*")
	if err != nil {
		p.t.Fatal(err)
	}
	args := append([]string{"--headless=new", "--no-first-run", "--user-data-dir=" + profile}, p.Flags...)
	if runtime.GOOS == "linux" {
		args = append(args, "--disable-dev-shm-usage")
		if onGitHub() {
			args = append(args, "--no-sandbox", "--disable-setuid-sandbox")
		}
	}
	if !p.NoGPU {
		args = append(args, gpuFlags()...)
	}
	cmd := exec.Command(p.chrome, append(args, url)...)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(profile)
		p.Unavailable("starting %s: %v", p.chrome, err)
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		for range 20 {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func gpuFlags() []string {
	flags := []string{"--enable-unsafe-webgpu", "--ignore-gpu-blocklist"}
	switch runtime.GOOS {
	case "darwin":
		flags = append(flags, "--use-angle=metal")
	case "linux":
		flags = append(flags, "--enable-features=Vulkan", "--disable-vulkan-surface", "--enable-unsafe-swiftshader")
		if onGitHub() {
			flags = append(flags, "--use-angle=vulkan", "--use-vulkan=swiftshader", "--use-webgpu-adapter=swiftshader")
		}
	}
	return flags
}

func onGitHub() bool { return os.Getenv("GITHUB_ACTIONS") == "true" }

// chrome finds a Chrome to drive: NT3D_CHROME, or where one is usually
// installed.
func chrome() string {
	candidates := []string{
		os.Getenv("NT3D_CHROME"),
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, path)
		}
	}
	for _, c := range candidates {
		if c != "" {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	}
	return ""
}

// GPU is what a page on the host reports of its device.
type GPU struct {
	Present bool
	Adapter struct {
		Architecture string
		Description  string
		Fallback     bool
	}
}

// CheckGPU ends the test as Unavailable if the browser offers no WebGPU, and
// notes whether what it offers is drawn in software.
func (p *Page) CheckGPU(gpu GPU, errors []string) {
	p.t.Helper()
	if gpu.Adapter.Fallback || strings.Contains(strings.ToLower(gpu.Adapter.Architecture+" "+gpu.Adapter.Description), "swiftshader") {
		p.software = true
	}
	if !gpu.Present {
		p.Unavailable("this Chrome offers no WebGPU: %v", errors)
	}
}

// CheckErrors fails the test if the page reported errors, or ends it as
// Unavailable if they say, after so many frames, that there is no device.
func (p *Page) CheckErrors(errors []string, frames int) {
	p.t.Helper()
	p.CheckDevice(errors, frames)
	if len(errors) > 0 {
		p.t.Fatalf("the page reported errors: %v", errors)
	}
}

// CheckDevice is the half of CheckErrors that ends the test as Unavailable.
func (p *Page) CheckDevice(errors []string, frames int) {
	p.t.Helper()
	if deviceUnavailable(errors, frames, p.software) {
		p.Unavailable("this Chrome gave no usable WebGPU device: %v", errors)
	}
}

func deviceUnavailable(errors []string, frames int, software bool) bool {
	says := func(needles ...string) bool {
		joined := strings.Join(errors, " ")
		for _, needle := range needles {
			if strings.Contains(joined, needle) {
				return true
			}
		}
		return false
	}
	if says("offers no WebGPU", "no GPU adapter", "refused a WebGPU adapter", "no GPU device", "the canvas gave no surface") {
		return true
	}
	return (frames == 0 || software) && says("A valid external Instance reference no longer exists", "Instance dropped", "GPU device was lost", "device lost")
}
