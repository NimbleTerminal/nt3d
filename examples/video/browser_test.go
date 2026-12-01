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

	args := []string{"--headless=new", "--no-first-run", "--user-data-dir=" + t.TempDir(), "--enable-unsafe-webgpu", "--ignore-gpu-blocklist"}
	if runtime.GOOS == "darwin" {
		args = append(args, "--use-angle=metal")
	}
	cmd := exec.Command(browser, append(args, server.URL+address)...)
	if err := cmd.Start(); err != nil {
		unavailable("starting %s: %v", browser, err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	deadline := time.After(90 * time.Second)
	for {
		select {
		case rep := <-reports:
			joined := strings.Join(rep.Errors, " ")
			if strings.Contains(joined, "offers no WebGPU") {
				unavailable("this Chrome offers no WebGPU: %v", rep.Errors)
			}
			if strings.Contains(joined, "no GPU adapter") {
				unavailable("this Chrome gave no GPU adapter: %v", rep.Errors)
			}
			if len(rep.Errors) > 0 {
				t.Fatalf("the page reported errors: %v", rep.Errors)
			}
			if rep.App.Frames < 90 {
				continue
			}
			if rep.Video.Width != 320 || rep.Video.Height != 240 || len(rep.App.Texture) != 2 || rep.App.Texture[0] != 320 || rep.App.Texture[1] != 240 {
				t.Fatalf("a %dx%d video was copied into a texture of %v, want 320x240 for both", rep.Video.Width, rep.Video.Height, rep.App.Texture)
			}
			if rep.App.Refused > 5 {
				t.Fatalf("%d of %d copies were refused", rep.App.Refused, rep.App.Frames)
			}
			if rep.ColorsAtTheMiddle < 3 {
				t.Fatalf("after %d frames the middle of the picture has been %d colors: it does not follow the video", rep.App.Frames, rep.ColorsAtTheMiddle)
			}
			return
		case <-deadline:
			t.Fatal("the page sent no report of 90 frames in 90 seconds")
		}
	}
}
