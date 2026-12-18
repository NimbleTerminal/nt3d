const status = document.getElementById('status');
function fail(error) {
  status.hidden = false;
  status.textContent = `Unable to start the demo: ${error.message || error}. Reload to retry.`;
  console.error(error);
}
async function main() {
  const base = new URL('./', location.href);
  const { BoobaTerminal, installActionBar } = await import(new URL('booba/booba.js', base).href);
  // The demo publishes its keys as Terminal Actions (OSC 7501); the bar
  // shows them as touch controls that send the keys back.
  const terminal = new BoobaTerminal('terminal-container', { allowOSC7501Actions: true });
  // The terminal is made ready while the demo downloads, and before the demo
  // starts: its first questions are about the terminal's cells and graphics.
  const download = async () => {
    const response = await fetch(new URL('app.wasm', base));
    if (!response.ok) throw new Error(`WASM download returned ${response.status}`);
    return WebAssembly.compile(await response.arrayBuffer());
  };
  const [, module] = await Promise.all([terminal.init(), download()]);
  const go = new Go();
  go.run(await WebAssembly.instantiate(module, go.importObject)).catch(fail);
  // On a phone or tablet, whatever takes text opens the on-screen keyboard over
  // the demo when it has the focus. The terminal takes it whenever a finger
  // leaves the canvas; here only the Keyboard button gives it.
  const touchOnly = matchMedia('(hover: none) and (pointer: coarse)').matches;
  const container = document.getElementById('terminal-container');
  container.addEventListener('touchend', event => {
    if (!(event.target instanceof HTMLCanvasElement)) return;
    event.preventDefault(); // Nor by the mouse events that would follow.
    event.stopPropagation();
  }, { capture: true, passive: false });
  const leave = () => { if (container.contains(document.activeElement)) document.activeElement.blur(); };
  // A keyboard that was put away may have left the focus behind, and opens
  // again only when it is given anew.
  const openKeyboard = () => { leave(); terminal.focus(); };
  const bar = document.getElementById('actions');
  if (bar) {
    // The demos read ordinary VT keyboard input.
    terminal.setActionKeyEncoder({
      canEncode: gesture => terminal.encodeKey(gesture) !== null,
      encode: gesture => terminal.encodeKey(gesture),
    });
    // The fit addon skips a fit while it is still settling a resize, as at
    // startup when the bar first appears, so fit again once that has passed.
    const fit = () => terminal.fitAddon?.fit();
    installActionBar(terminal.actions, { parent: bar, openKeyboard, onLayout: () => { fit(); setTimeout(fit, 150); } });
  }
  terminal.connectWasm();
  // The terminal took the focus as it opened, and does so again in a moment.
  if (touchOnly) setTimeout(leave, 0);
  else terminal.focus();
  status.hidden = true;
}
main().catch(fail);
