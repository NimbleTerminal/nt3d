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

	"nimbleterminal.dev/nt3d/examples/demos/gallery"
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
// every gallery demo in every variant, and the browser's WGSL compiler and
// its device accept every shader and pipeline they are asked for. Chrome's
// compiler rejects some WGSL the native one accepts, so this is where a
// shader change first meets a browser.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserCompilesEveryDemosShaders(t *testing.T) {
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

	// The page as task build-shaders-web makes it.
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
		"web/index.html": "index.html",
		"web/shaders.js": "shaders.js",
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
		Done   bool
		GPU    struct {
			Present bool
			Adapter struct {
				Architecture string
				Description  string
				Fallback     bool
			}
		}
		Demos []struct {
			Name      string
			Modules   int
			Pipelines int
			Problems  []string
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
	deadline := time.After(4 * time.Minute)
	for {
		select {
		case rep := <-reports:
			if rep.GPU.Adapter.Fallback || strings.Contains(strings.ToLower(rep.GPU.Adapter.Architecture+" "+rep.GPU.Adapter.Description), "swiftshader") {
				softwareFallback = true
			}
			if !rep.GPU.Present {
				unavailable("this Chrome offers no WebGPU: %v", rep.Errors)
			}
			allErrors := append([]string(nil), rep.Errors...)
			for _, d := range rep.Demos {
				allErrors = append(allErrors, d.Problems...)
			}
			completedDemos := len(rep.Demos)
			if completedDemos == 1 && !rep.Done {
				completedDemos = 0
			}
			if len(allErrors) > 0 && webgpuUnavailableError(allErrors, completedDemos, softwareFallback) {
				unavailable("this Chrome gave no usable WebGPU device: %v", allErrors)
			}
			for _, d := range rep.Demos {
				if len(d.Problems) > 0 {
					t.Errorf("%s: %s", d.Name, strings.Join(d.Problems, "\n\t"))
				}
			}
			if len(rep.Errors) > 0 {
				t.Errorf("the page reported errors: %v", rep.Errors)
			}
			if t.Failed() {
				return
			}
			if !rep.Done {
				continue
			}
			if want := len(gallery.Names()); len(rep.Demos) != want {
				t.Fatalf("%d demos drawn, want %d", len(rep.Demos), want)
			}
			for _, d := range rep.Demos {
				if d.Modules == 0 || d.Pipelines == 0 {
					t.Errorf("%s asked for %d shaders and %d pipelines: it drew nothing", d.Name, d.Modules, d.Pipelines)
				}
			}
			return
		case <-deadline:
			if softwareFallback {
				unavailable("software fallback WebGPU adapter did not finish the shader walk in four minutes")
			}
			t.Fatal("the page did not finish its walk in four minutes")
		}
	}
}
