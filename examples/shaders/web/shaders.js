// Copyright (c) 2026 Neomantra Corp.

// The page of the shaders example. The app draws every gallery demo in
// turn and says where it is (page_js.go); the page hears what the browser's
// WGSL compiler and the device say of each shader and pipeline, sets it
// against the demo being drawn, lists it, and posts the list to the
// server's /report when the walk ends, when something fails, and when the
// button is pressed.
'use strict';

(() => {
  const readout = document.getElementById('readout');
  const state = {
    app: {},
    demos: [],   // One account for each demo, in the order drawn.
    errors: [],  // What belongs to no demo.
    gpu: { present: !!navigator.gpu },
    wasm: {},
    done: false,
    begin(name, index, count) {
      current = { name, variants: [], modules: 0, pipelines: 0, messages: [], problems: [] };
      state.demos.push(current);
      state.count = count;
      show();
    },
    variant(name) { if (current) current.variants.push(name); },
    problem(demo, text) { account(demo).problems.push('app: ' + text); show(); },
    end(name, ms) { account(name).ms = Math.round(ms); show(); },
    finished(demos, failed) { state.done = true; show(); setTimeout(() => send('done'), 1500); },
    fail(text) { fail('app: ' + text); },
  };
  globalThis.nt3dShaders = state;
  let current = null;

  // The host ends an app whose device reports an error, so a demo with a
  // refused shader ends the walk. The page keeps what it found, loads
  // itself again, and the app goes on from the next demo (?from=N).
  const query = new URLSearchParams(location.search);
  const from = parseInt(query.get('from'), 10) || 0;
  if (from > 0) {
    try { state.demos = JSON.parse(sessionStorage.getItem('nt3dShaders') || '[]'); } catch { state.demos = []; }
  } else {
    sessionStorage.removeItem('nt3dShaders');
  }
  const resumed = state.demos.length;
  async function goOn() {
    if (state.done || state.demos.length === resumed) return; // Finished, or nothing was drawn: loading again would not help.
    await send('a demo stopped the app; going on from the next');
    sessionStorage.setItem('nt3dShaders', JSON.stringify(state.demos));
    query.set('from', String(from + state.demos.length - resumed));
    location.replace(location.pathname + '?' + query);
  }
  const account = (name) => state.demos.findLast((d) => d.name === name) || current || { problems: state.errors, messages: [] };

  // A failure is the current demo's, or the page's when no demo is drawn.
  let sendSoon = 0;
  function fail(text) {
    text = String(text);
    const list = current && !state.done ? current.problems : state.errors;
    if (list.length < 50 && !list.includes(text)) list.push(text);
    clearTimeout(sendSoon);
    sendSoon = setTimeout(() => send('error'), 1500);
    show();
  }
  addEventListener('error', (e) => fail('error: ' + (e.message || e.error)));
  addEventListener('unhandledrejection', (e) => fail('rejection: ' + (e.reason && e.reason.message || e.reason)));
  const consoleError = console.error.bind(console);
  console.error = (...args) => { consoleError(...args); fail('console: ' + args.map(String).join(' ')); };

  if (globalThis.GPUAdapter) {
    const requestDevice = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = async function (...args) {
      const device = await requestDevice.apply(this, args);
      device.addEventListener('uncapturederror', (e) => fail('gpu: ' + e.error.message));
      device.lost.then((info) => fail('device lost (' + info.reason + '): ' + info.message));
      return device;
    };
    // Every shader module: what the compiler says of it, against the demo
    // that asked.
    const createShaderModule = GPUDevice.prototype.createShaderModule;
    GPUDevice.prototype.createShaderModule = function (desc) {
      const module = createShaderModule.call(this, desc);
      const demo = current;
      if (demo) demo.modules++;
      module.getCompilationInfo().then((info) => {
        for (const m of info.messages) {
          const line = (desc.code.split('\n')[m.lineNum - 1] || '').trim().slice(0, 160);
          const entry = { type: m.type, shader: desc.label || '', at: `${m.lineNum}:${m.linePos}`, message: m.message, line };
          if (demo && demo.messages.length < 40) demo.messages.push(entry);
          if (m.type === 'error') (demo ? demo.problems : state.errors).push(`shader "${entry.shader}" at ${entry.at}: ${m.message}`);
        }
        show();
      });
      return module;
    };
    // Every pipeline, asked for a second time asynchronously: the promise
    // is refused with the reason when the browser will not make it, which
    // the first request reports only as a validation error with no name.
    for (const kind of ['Render', 'Compute']) {
      const create = GPUDevice.prototype['create' + kind + 'Pipeline'];
      const createAsync = GPUDevice.prototype['create' + kind + 'PipelineAsync'];
      GPUDevice.prototype['create' + kind + 'Pipeline'] = function (desc) {
        const demo = current;
        if (demo) demo.pipelines++;
        if (createAsync) {
          createAsync.call(this, desc).catch((e) => {
            const entry = [desc.vertex, desc.fragment, desc.compute].filter(Boolean).map((p) => p.entryPoint).join('+');
            const text = `pipeline "${desc.label || ''}" (${entry}): ${e && e.message || e}`;
            const list = demo ? demo.problems : state.errors;
            if (!list.includes(text)) list.push(text);
            show();
          });
        }
        return create.call(this, desc);
      };
    }
  }

  // What the Go program prints goes to a console nobody can open on a phone,
  // and a panic is printed there and nowhere else: keep its last lines.
  const output = [];
  if (globalThis.fs && globalThis.fs.writeSync) {
    const writeSync = globalThis.fs.writeSync;
    const decoder = new TextDecoder();
    let pending = '';
    globalThis.fs.writeSync = function (fd, buf) {
      pending += decoder.decode(buf);
      const lines = pending.split('\n');
      pending = lines.pop();
      for (const l of lines) if (l.trim()) output.push(l.slice(0, 300));
      if (output.length > 60) output.splice(0, output.length - 60);
      return writeSync.apply(this, arguments);
    };
  }

  async function probe() {
    if (!state.gpu.present) {
      fail('this browser offers no WebGPU (navigator.gpu is missing); a phone offers it only over HTTPS');
      return;
    }
    const adapter = await navigator.gpu.requestAdapter();
    if (!adapter) {
      fail('the browser refused a WebGPU adapter');
      return;
    }
    const info = adapter.info || {};
    state.gpu.adapter = { vendor: info.vendor, architecture: info.architecture, device: info.device, description: info.description };
    state.gpu.features = [...adapter.features].sort();
  }

  function report(reason) {
    return {
      reason,
      url: location.href,
      seconds: +(performance.now() / 1000).toFixed(1),
      screen: { width: screen.width, height: screen.height, devicePixelRatio },
      gpu: state.gpu,
      wasm: { ...state.wasm, memoryBytes: state.memory ? state.memory.buffer.byteLength : undefined },
      done: state.done,
      demosAsked: state.count,
      failing: state.demos.filter((d) => d.problems.length).map((d) => d.name),
      demos: state.demos,
      app: state.app,
      output,
      errors: state.errors,
    };
  }

  let sent = 'nothing sent yet';
  async function send(reason) {
    try {
      const res = await fetch('report', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(report(reason)) });
      sent = res.ok ? `sent "${reason}" at ${new Date().toLocaleTimeString()}` : `server refused the results: ${res.status}`;
    } catch (e) {
      sent = 'results not sent: ' + e.message;
    }
    show();
  }

  function line(text, cls) {
    const span = document.createElement('span');
    if (cls) span.className = cls;
    span.textContent = text + '\n';
    readout.append(span);
  }
  function show() {
    readout.textContent = '';
    const failing = state.demos.filter((d) => d.problems.length);
    if (state.done) line(`${state.demos.length} demos drawn: ` + (failing.length ? `${failing.length} with problems` : 'every shader and pipeline accepted'), failing.length ? 'bad' : 'good');
    else if (current) line(`Drawing ${state.demos.length} of ${state.count}: ${current.name}…`);
    else if (state.demos.length) line(`Going on after ${state.demos[state.demos.length - 1].name}…`);
    else line(state.status || 'Loading…');
    for (const d of state.demos) {
      const warnings = d.messages.filter((m) => m.type !== 'error').length;
      line(`${d.problems.length ? '✗' : (d.ms === undefined ? '…' : '✓')} ${d.name}: ${d.modules} shaders, ${d.pipelines} pipelines` + (warnings ? `, ${warnings} warnings` : '') + (d.ms !== undefined ? `, ${(d.ms / 1000).toFixed(1)} s` : ''), d.problems.length ? 'bad' : '');
      for (const p of d.problems) line('    ' + p, 'bad');
    }
    for (const e of state.errors) line(e, 'bad');
    line(sent);
  }

  addEventListener('pagehide', () => navigator.sendBeacon('report', new Blob([JSON.stringify(report('leaving'))], { type: 'application/json' })));
  document.getElementById('send').addEventListener('click', () => send('button'));

  async function load() {
    await probe();
    state.status = 'Fetching app.wasm…';
    show();
    let t = performance.now();
    const res = await fetch('app.wasm');
    if (!res.ok) throw new Error('app.wasm: HTTP ' + res.status);
    const bytes = await res.arrayBuffer();
    state.wasm.bytes = bytes.byteLength;
    state.wasm.fetchMs = Math.round(performance.now() - t);
    state.status = 'Compiling…';
    show();
    t = performance.now();
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    state.wasm.compileMs = Math.round(performance.now() - t);
    state.memory = instance.exports.mem || instance.exports.memory;
    state.status = 'Starting…';
    show();
    await go.run(instance);
    if (!state.done) fail('the app exited' + (output.length ? '; it last printed:\n' + output.slice(-25).join('\n') : ', printing nothing'));
    clearTimeout(sendSoon);
    await goOn();
  }
  load().catch((e) => fail('load: ' + (e && e.message || e)));
  show();
})();
