// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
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

// Built for Go WebAssembly and loaded in a headless Chrome with WebGPU,
// examples/globe compiles the globe and ground shaders cleanly through Tint,
// streams tiles from a PMTiles v3 archive, and draws a non-blank orbit frame
// within the pipeline budget.
func TestBrowserDrawsAFrameThatIsNotBlank(t *testing.T) {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	wasmExec := filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js")
	testBrowserGlobeBuild(t, wasmExec, func(wasmOut string) {
		build := exec.Command("go", "build", "-o", wasmOut, ".")
		build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building for the browser: %v\n%s", err, out)
		}
	})
}

// Built with TinyGo (-gc=boehm -no-debug) when tinygo is installed,
// examples/globe loads in a headless Chrome and draws a non-blank frame
// without error.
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
	testBrowserGlobeBuild(t, wasmExec, func(wasmOut string) {
		build := exec.Command(tinygoBin, "build", "-target", "wasm", "-no-debug", "-gc=boehm", "-o", wasmOut, ".")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building with tinygo: %v\n%s", err, out)
		}
	})
}

func testBrowserGlobeBuild(t *testing.T, wasmExecPath string, compile func(wasmOut string)) {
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
		"web/index.html":           "index.html",
		"web/globe.js":             "globe.js",
		"web/manifest.webmanifest": "manifest.webmanifest",
		"web/icon.png":             "icon.png",
		wasmExecPath:               "wasm_exec.js",
	} {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(site, to), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Write synthetic surface and lights PMTiles v3 archives into the served
	// site directory to exercise PMTiles streaming in the browser too.
	surfTile := tinySolidPNG(t, color.RGBA{R: 56, G: 132, B: 196, A: 255})
	lightTile := tinySolidPNG(t, color.RGBA{R: 255, G: 210, B: 120, A: 255})
	surfPM := buildTestPMTilesV3(t, true, false, map[[3]int][]byte{
		{2, 1, 1}: surfTile,
	})
	lightPM := buildTestPMTilesV3(t, false, false, map[[3]int][]byte{
		{2, 1, 1}: lightTile,
	})
	if err := os.WriteFile(filepath.Join(site, "surface.pmtiles"), surfPM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "lights.pmtiles"), lightPM, 0o600); err != nil {
		t.Fatal(err)
	}

	type report struct {
		Reason    string
		Frames    int
		Pipelines int
		Pixels    *struct{ Colors int }
		GPU       struct {
			Present bool
			Adapter struct {
				Architecture string
				Description  string
				Fallback     bool
			}
		}
		ShaderMessages []string
		Errors         []string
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

	url := server.URL + "/?cold&surface=surface.pmtiles&lights=lights.pmtiles"
	stopBrowser, err := startHeadlessChrome(t, browser, url)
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
				t.Fatalf("the page reported errors: %v (shaders: %v)", rep.Errors, rep.ShaderMessages)
			}
			if rep.Pixels == nil {
				continue
			}
			if rep.Frames < 30 || rep.Pixels.Colors < 4 {
				t.Fatalf("after %d frames the picture has %d colors: expected colorful globe picture", rep.Frames, rep.Pixels.Colors)
			}
			if rep.Pipelines <= 0 || rep.Pipelines > 8 {
				t.Fatalf("browser compiled %d GPU pipelines; expected small warmed budget (<= 8)", rep.Pipelines)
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

func tinySolidPNG(t *testing.T, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
