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

// The example, built for the browser and loaded in a headless Chrome, draws
// a synthetic cloud through the host: the page reports frames, a picture of
// more than one color, the splats it loaded and drew, and no error. It runs
// the splat shaders through a browser's compiler, and the page's readout
// from the app's side to the report.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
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

	// The page as task build-splats-web makes it.
	site := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(site, "app.wasm"), ".")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building for the browser: %v\n%s", err, out)
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"web/index.html":           "index.html",
		"web/splats.js":            "splats.js",
		"web/manifest.webmanifest": "manifest.webmanifest",
		"web/icon.png":             "icon.png",
		filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js"): "wasm_exec.js",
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
		App    struct{ Frames, Loaded, Drawn int }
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

	stopBrowser, err := startHeadlessChrome(t, browser, server.URL+"/?n=20000")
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
				if webgpuUnavailableError(rep.Errors, rep.App.Frames, softwareFallback) {
					unavailable("this Chrome gave no usable WebGPU device: %v", rep.Errors)
				}
				t.Fatalf("the page reported errors: %v", rep.Errors)
			}
			if rep.Pixels == nil {
				continue // The first frame's report: the picture is sampled later.
			}
			if rep.App.Frames < 30 || rep.Pixels.Colors < 2 {
				t.Fatalf("after %d frames the picture has %d colors: it is blank", rep.App.Frames, rep.Pixels.Colors)
			}
			if rep.App.Loaded != 20000 || rep.App.Drawn < 1 || rep.App.Drawn > 20000 {
				t.Fatalf("the page reports %d splats loaded and %d drawn, want 20000 loaded", rep.App.Loaded, rep.App.Drawn)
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

// The city mode, built for the browser and loaded with ?city&bench in a
// headless Chrome, draws the 4,081-node normal-mapped city scene with its
// background sky and reports first-frame, first-shown, per-frame Scene.Frame
// and GPUSession.Encode CPU times, and Go heap megabytes.
func TestBrowserDrawsCitySceneAndReportsCosts(t *testing.T) {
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
	build := exec.Command("go", "build", "-o", filepath.Join(site, "app.wasm"), ".")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building for the browser: %v\n%s", err, out)
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"web/index.html":           "index.html",
		"web/splats.js":            "splats.js",
		"web/manifest.webmanifest": "manifest.webmanifest",
		"web/icon.png":             "icon.png",
		filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js"): "wasm_exec.js",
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
		App    struct {
			Frames        int
			Batches       int
			CityMadeMs    float64
			FirstFrameMs  float64
			FirstShownMs  float64
			ReleasedCPUMB float64
			Bench         []result
			BenchDone     bool
		}
		Pixels *struct{ Colors int }
		GPU    struct {
			Present bool
			Adapter struct {
				Architecture string
				Description  string
				Fallback     bool
			}
		}
		Wasm   struct{ MemoryBytes int64 }
		Errors []string
	}
	reports := make(chan report, 32)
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

	stopBrowser, err := startHeadlessChrome(t, browser, server.URL+"/?city&bench")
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
				if webgpuUnavailableError(rep.Errors, rep.App.Frames, softwareFallback) {
					unavailable("this Chrome gave no usable WebGPU device: %v", rep.Errors)
				}
				t.Fatalf("the page reported errors: %v", rep.Errors)
			}
			if !rep.App.BenchDone {
				continue
			}
			if len(rep.App.Bench) == 0 {
				t.Fatalf("city bench reported done with empty results")
			}
			res := rep.App.Bench[0]
			if rep.Pixels != nil && rep.Pixels.Colors < 2 {
				t.Fatalf("city picture has %d colors: it is blank", rep.Pixels.Colors)
			}
			t.Logf("BROWSER CITY (4,081 nodes): cityMade=%.1f ms, firstFrame=%.1f ms, firstShown=%.2f ms, releasedCPU=%.1f MB | fps=%.1f, median=%.2f ms, p95=%.2f ms, worst=%.2f ms | Frame=%.2f ms, Encode=%.2f ms | heap=%.1f MB, wasmMem=%.1f MB",
				rep.App.CityMadeMs, rep.App.FirstFrameMs, rep.App.FirstShownMs, rep.App.ReleasedCPUMB,
				res.FPS, res.MedianMs, res.P95Ms, res.WorstMs,
				res.FrameMs, res.EncodeMs, res.HeapMB, float64(rep.Wasm.MemoryBytes)/(1<<20),
			)
			return
		case <-deadline:
			if softwareFallback {
				unavailable("software fallback WebGPU adapter did not finish the city bench in 90 seconds")
			}
			t.Fatal("the city bench sent no completion report in 90 seconds")
		}
	}
}
