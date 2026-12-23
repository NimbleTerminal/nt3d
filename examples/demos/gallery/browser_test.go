// Copyright (c) 2026 Neomantra Corp.

package gallery_test

import (
	"os"
	"strings"
	"testing"
	"time"

	nt3dbrowsertest "nimbleterminal.dev/nt3d/internal/browsertest"
)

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
	page := nt3dbrowsertest.New(t)
	page.NoGPU = true
	page.Flags = []string{"--touch-events=enabled", "--window-size=390,844"}

	// One demo, as task build-web makes it: they share demo.js.
	page.BuildPackage("../cmd/aabb", "aabb")
	page.Run(nil, "go", "tool", "booba-assets", page.Path("aabb"))
	page.Copy("../../../web/demo.js", "../../../web/demo.css")
	html, err := os.ReadFile("../../../web/aabb/index.html")
	if err != nil {
		t.Fatal(err)
	}
	touched := strings.Replace(string(html), "<head>", "<head>"+phone, 1)
	touched = strings.Replace(touched, "</body>", fingers+"</body>", 1)
	page.Write("aabb/index.html", []byte(touched))

	type report struct {
		Steps  map[string]bool
		Errors []string
	}
	for rep := range nt3dbrowsertest.Reports[report](page, "/aabb/", "every step", 2*time.Minute) {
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
		return
	}
}
