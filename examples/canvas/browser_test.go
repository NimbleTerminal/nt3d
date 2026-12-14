// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"encoding/json"
	"io"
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

func startHeadlessChrome(t *testing.T, browser, url string) (func(), error) {
	t.Helper()
	userDataDir, err := os.MkdirTemp("", "nt3d-chrome-*")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--headless=new",
		"--no-first-run",
		"--user-data-dir=" + userDataDir,
		"--enable-unsafe-webgpu",
		"--ignore-gpu-blocklist",
	}
	switch runtime.GOOS {
	case "darwin":
		args = append(args, "--use-angle=metal")
	case "linux":
		args = append(args,
			"--disable-dev-shm-usage",
			"--enable-features=Vulkan",
			"--disable-vulkan-surface",
			"--enable-unsafe-swiftshader",
		)
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			args = append(args,
				"--no-sandbox",
				"--disable-setuid-sandbox",
				"--use-angle=vulkan",
				"--use-vulkan=swiftshader",
				"--use-webgpu-adapter=swiftshader",
			)
		}
	}
	cmd := exec.Command(browser, append(args, url)...)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(userDataDir)
		return nil, err
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		for range 20 {
			if os.RemoveAll(userDataDir) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}, nil
}

func webgpuUnavailableError(errors []string, frames int, softwareFallback bool) bool {
	joined := strings.Join(errors, " ")
	for _, needle := range []string{
		"offers no WebGPU",
		"no GPU adapter",
		"refused a WebGPU adapter",
		"no GPU device",
		"the canvas gave no surface",
	} {
		if strings.Contains(joined, needle) {
			return true
		}
	}
	if frames == 0 || softwareFallback {
		for _, needle := range []string{
			"A valid external Instance reference no longer exists",
			"Instance dropped",
			"GPU device was lost",
			"device lost",
		} {
			if strings.Contains(joined, needle) {
				return true
			}
		}
	}
	return false
}

// Pre-first-frame WebGPU startup losses and software-fallback device drops are
// treated as an unavailable browser GPU so GPU-less CI runners skip cleanly,
// while unexpected device loss or shader errors on a hardware GPU after frame 1
// still fail the test.
func TestWebGPUUnavailableError(t *testing.T) {
	ciStartupLoss := []string{
		"device lost (unknown): A valid external Instance reference no longer exists.",
		"console: nt3dhost: the GPU device was lost: A valid external Instance reference no longer exists.",
		"the app exited",
		"rejection: Instance dropped error in getCompilationInfo",
	}
	if !webgpuUnavailableError(ciStartupLoss, 0, false) {
		t.Fatal("expected pre-first-frame Dawn instance loss to be treated as WebGPU unavailable")
	}
	if !webgpuUnavailableError([]string{"the browser refused a WebGPU adapter"}, 0, false) {
		t.Fatal("expected refused WebGPU adapter to be treated as WebGPU unavailable")
	}
	if webgpuUnavailableError([]string{"device lost (unknown): GPU hang"}, 12, false) {
		t.Fatal("hardware GPU device loss after drawing frames must not be skipped")
	}
	if !webgpuUnavailableError([]string{"device lost (unknown): SwiftShader OOM"}, 12, true) {
		t.Fatal("software fallback device loss should be treated as WebGPU unavailable")
	}
	if webgpuUnavailableError([]string{`error in shader "scene" at 12:4: type mismatch`}, 0, true) {
		t.Fatal("WGSL shader compilation errors must never be skipped")
	}
}

// The example, built for the browser and loaded in a headless Chrome,
// draws through the host: the page reports frames, a picture of more than
// one color, and no error. This is the one test that runs the browser half
// of the host, the canvas, the surface and the frame loop, for real.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	wasmExec := filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js")
	testBrowserCanvasBuild(t, wasmExec, func(wasmOut string) {
		build := exec.Command("go", "build", "-o", wasmOut, ".")
		build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building for the browser: %v\n%s", err, out)
		}
	})
}

// Built with TinyGo (-gc=boehm -no-debug) when tinygo is installed, the same
// example loads in a headless Chrome and draws a non-blank frame without error.
func TestBrowserTinyGoDrawsAFrameThatIsNotBlank(t *testing.T) {
	tinygoBin, err := exec.LookPath("tinygo")
	if err != nil {
		t.Skip("tinygo not installed")
	}
	requireTinyGoRelease(t, tinygoBin)
	tinyRoot, err := exec.Command(tinygoBin, "env", "TINYGOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	wasmExec := filepath.Join(strings.TrimSpace(string(tinyRoot)), "targets", "wasm_exec.js")
	testBrowserCanvasBuild(t, wasmExec, func(wasmOut string) {
		build := exec.Command(tinygoBin, "build", "-target", "wasm", "-no-debug", "-gc=boehm", "-o", wasmOut, ".")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building with tinygo: %v\n%s", err, out)
		}
	})
}

func testBrowserCanvasBuild(t *testing.T, wasmExecPath string, compile func(wasmOut string)) {
	t.Helper()
	required := os.Getenv("NT3D_BROWSER_TEST") == "required"
	unavailable := func(format string, args ...any) {
		t.Helper()
		if required {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}
	browser := chrome()
	if browser == "" {
		unavailable("no Chrome found; set NT3D_CHROME to one")
	}

	site := t.TempDir()
	compile(filepath.Join(site, "app.wasm"))
	for from, to := range map[string]string{
		"web/index.html": "index.html",
		"web/canvas.js":  "canvas.js",
		wasmExecPath:     "wasm_exec.js",
	} {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(site, to), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	type report struct {
		Reason string
		Frames int
		Pixels *struct{ Colors int }
		GPU    struct {
			Present bool
			Adapter struct {
				Architecture string
				Description  string
				Fallback     bool
			}
		}
		Errors []string
	}
	reports := make(chan report, 16)
	files := http.FileServer(http.Dir(site))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/report" {
			files.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var rep report
		if json.Unmarshal(body, &rep) == nil {
			select {
			case reports <- rep:
			default:
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	stopBrowser, err := startHeadlessChrome(t, browser, server.URL+"/")
	if err != nil {
		unavailable("starting %s: %v", browser, err)
	}
	defer stopBrowser()

	softwareFallback := runtime.GOOS == "linux" && os.Getenv("GITHUB_ACTIONS") == "true"
	deadline := time.After(90 * time.Second)
	for {
		select {
		case rep := <-reports:
			if rep.GPU.Adapter.Fallback || strings.Contains(strings.ToLower(rep.GPU.Adapter.Architecture+" "+rep.GPU.Adapter.Description), "swiftshader") {
				softwareFallback = true
			}
			if !rep.GPU.Present {
				unavailable("this Chrome offers no WebGPU: %v", rep.Errors)
			}
			if len(rep.Errors) > 0 {
				if webgpuUnavailableError(rep.Errors, rep.Frames, softwareFallback) {
					unavailable("this Chrome gave no usable WebGPU device: %v", rep.Errors)
				}
				t.Fatalf("the page reported errors: %v", rep.Errors)
			}
			if rep.Pixels == nil {
				continue // The first frame's report: the picture is sampled later.
			}
			if rep.Frames < 30 || rep.Pixels.Colors < 2 {
				t.Fatalf("after %d frames the picture has %d colors: it is blank", rep.Frames, rep.Pixels.Colors)
			}
			return
		case <-deadline:
			if softwareFallback {
				unavailable("software fallback WebGPU adapter did not report a picture in 90 seconds")
			}
			t.Fatal("the page sent no report of a picture in 90 seconds")
		}
	}
}
