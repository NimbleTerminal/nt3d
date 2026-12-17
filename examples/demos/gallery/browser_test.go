// Copyright (c) 2026 Neomantra Corp.

package gallery_test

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

// phone makes the page think it is on one, before the page's own scripts.
const phone = `<script>
const query = window.matchMedia.bind(window);
window.matchMedia = q => /coarse/.test(q) ? { matches: true, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} } : query(q);
</script>`

// fingers touches the page as a person would, and reports after each whether
// something that takes text has the focus, which is what opens a phone's
// keyboard.
const fingers = `<script type="module">
const sleep = ms => new Promise(r => setTimeout(r, ms));
const typing = () => { const a = document.activeElement; return a.isContentEditable || a.tagName === 'TEXTAREA' || a.tagName === 'INPUT'; };
const steps = {}, errors = [];
addEventListener('error', e => errors.push(e.message));
const button = name => [...document.querySelectorAll('#actions button')].find(b => b.textContent === name);
try {
  for (let i = 0; i < 600 && !(document.getElementById('status').hidden && button('Keyboard')); i++) await sleep(100);
  if (!button('Keyboard')) throw new Error('the demo did not start: ' + document.getElementById('status').textContent);
  await sleep(500);
  const canvas = () => document.querySelector('#terminal-container canvas');
  const touch = async dx => {
    const target = canvas(), r = target.getBoundingClientRect();
    const at = x => new Touch({ identifier: 1, target, clientX: r.x + r.width / 2 + x, clientY: r.y + r.height / 2 });
    const send = (type, x) => target.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === 'touchend' ? [] : [at(x)], targetTouches: type === 'touchend' ? [] : [at(x)], changedTouches: [at(x)] }));
    send('touchstart', 0);
    for (let k = 1; k <= 5 && dx; k++) { send('touchmove', dx * k / 5); await sleep(30); }
    const handled = !send('touchend', dx);
    await sleep(200);
    return handled;
  };
  steps.loaded = typing();
  await touch(0); steps.tapped = typing();
  steps.handled = await touch(60); steps.dragged = typing();
  button('fit').click(); await sleep(200); steps.pressed = typing();
  button('Keyboard').click(); await sleep(200); steps.asked = typing();
  await touch(-60); steps.draggedTyping = typing();
} catch (e) { errors.push(String(e.stack || e)); }
await fetch('/report', { method: 'POST', body: JSON.stringify({ steps, errors }) });
</script>`

// On a phone the gallery's pages open the keyboard when the Keyboard button
// is pressed and at no other time: not when the demo starts, nor when a
// finger taps or drags the picture, nor at another button. Once open, it
// stays so while the picture is turned.
//
// It needs a Chrome. Without one it is skipped, unless
// NT3D_BROWSER_TEST=required, which makes that a failure.
func TestBrowserOpensTheKeyboardOnlyWhenAsked(t *testing.T) {
	unavailable := func(format string, args ...any) {
		t.Helper()
		if os.Getenv("NT3D_BROWSER_TEST") == "required" {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}
	browser := chrome()
	if browser == "" {
		unavailable("no Chrome found; set NT3D_CHROME to one")
	}

	// One demo, as task build-web makes it: they share demo.js.
	site := t.TempDir()
	demo := filepath.Join(site, "aabb")
	run := func(env []string, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.Mkdir(demo, 0o700); err != nil {
		t.Fatal(err)
	}
	run([]string{"GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0"}, "go", "build", "-o", filepath.Join(demo, "app.wasm"), "../cmd/aabb")
	run(nil, "go", "tool", "booba-assets", demo)
	for from, to := range map[string]string{
		"../../../web/demo.js":         "demo.js",
		"../../../web/demo.css":        "demo.css",
		"../../../web/aabb/index.html": "aabb/index.html",
		filepath.Join(run(nil, "go", "env", "GOROOT"), "lib", "wasm", "wasm_exec.js"): "aabb/wasm_exec.js",
	} {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(to, ".html") {
			page := strings.Replace(string(data), "<head>", "<head>"+phone, 1)
			data = []byte(strings.Replace(page, "</body>", fingers+"</body>", 1))
		}
		if err := os.WriteFile(filepath.Join(site, to), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	type report struct {
		Steps  map[string]bool
		Errors []string
	}
	reports := make(chan report, 1)
	files := http.FileServer(http.Dir(site))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/report" {
			files.ServeHTTP(w, r)
			return
		}
		var rep report
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if json.Unmarshal(body, &rep) == nil {
			select {
			case reports <- rep:
			default:
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	profile, err := os.MkdirTemp("", "nt3d-chrome-*")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--headless=new", "--no-first-run", "--user-data-dir=" + profile, "--touch-events=enabled", "--window-size=390,844"}
	if runtime.GOOS == "linux" {
		args = append(args, "--disable-dev-shm-usage")
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			args = append(args, "--no-sandbox", "--disable-setuid-sandbox")
		}
	}
	cmd := exec.Command(browser, append(args, server.URL+"/aabb/")...)
	if err := cmd.Start(); err != nil {
		unavailable("starting %s: %v", browser, err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		for range 20 {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()

	select {
	case rep := <-reports:
		if len(rep.Errors) > 0 {
			t.Fatalf("the page reported errors: %v", rep.Errors)
		}
		for step, want := range map[string]bool{"loaded": false, "tapped": false, "dragged": false, "pressed": false, "asked": true, "draggedTyping": true} {
			if got, ok := rep.Steps[step]; !ok || got != want {
				t.Errorf("%s: the keyboard is open: %v, want %v", step, got, want)
			}
		}
		if !rep.Steps["handled"] {
			t.Error("a drag did not reach the demo")
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("the page did not finish in two minutes")
	}
}
