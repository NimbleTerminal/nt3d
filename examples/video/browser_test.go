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
// a video element's frames: the page plays a stream it animates, the app
// copies each frame into a texture on the GPU (wgpu's
// Queue.CopyExternalImageToTexture) and nt3d samples it. The picture's middle
// changes color as the video does, no copy is refused once the video plays,
// and nothing fails. This is the one test that runs that copy for real.
//
// It needs a Chrome that offers WebGPU. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserDrawsAVideosFrames(t *testing.T) {
	// Straight from the video element, and by way of a 2D canvas, as a
	// camera's frames go.
	for _, address := range []string{"/", "/?canvas"} {
		t.Run(address, func(t *testing.T) { drawsAVideosFrames(t, address) })
	}
}

func drawsAVideosFrames(t *testing.T, address string) {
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

	// The page as task build-video-web makes it.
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
		"web/video.js":   "video.js",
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
		Video  struct{ Width, Height int }
		App    struct {
			Frames, Refused int
			Texture         []int
		}
		ColorsAtTheMiddle int
		Errors            []string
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

	stopBrowser, err := startHeadlessChrome(t, browser, server.URL+address)
	if err != nil {
		unavailable("starting %s: %v", browser, err)
	}
	defer stopBrowser()

	softwareFallback := runtime.GOOS == "linux" && os.Getenv("GITHUB_ACTIONS") == "true"
	deadline := time.After(90 * time.Second)
	for {
		select {
		case rep := <-reports:
			if len(rep.Errors) > 0 {
				if webgpuUnavailableError(rep.Errors, rep.App.Frames, softwareFallback) {
					unavailable("this Chrome gave no usable WebGPU device: %v", rep.Errors)
				}
				t.Fatalf("the page reported errors: %v", rep.Errors)
			}
			if rep.App.Frames < 90 {
				continue
			}
			if rep.Video.Width != 320 || rep.Video.Height != 240 || len(rep.App.Texture) != 2 || rep.App.Texture[0] != 320 || rep.App.Texture[1] != 240 {
				t.Fatalf("a %dx%d video was copied into a texture of %v, want 320x240 for both", rep.Video.Width, rep.Video.Height, rep.App.Texture)
			}
			if rep.App.Refused > 5 {
				if softwareFallback && rep.App.Refused == rep.App.Frames {
					unavailable("software fallback WebGPU adapter refused CopyExternalImageToTexture")
				}
				t.Fatalf("%d of %d copies were refused", rep.App.Refused, rep.App.Frames)
			}
			if rep.ColorsAtTheMiddle < 3 {
				t.Fatalf("after %d frames the middle of the picture has been %d colors: it does not follow the video", rep.App.Frames, rep.ColorsAtTheMiddle)
			}
			return
		case <-deadline:
			if softwareFallback {
				unavailable("software fallback WebGPU adapter did not report 90 frames in 90 seconds")
			}
			t.Fatal("the page sent no report of 90 frames in 90 seconds")
		}
	}
}
