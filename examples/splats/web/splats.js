// Copyright (c) 2026 Neomantra Corp.

// The page of the splats example. It loads app.wasm, shows what the app
// measures over the canvas (a phone has no console to open), holds the
// panel a long press opens, and posts the full results to the server's
// /report: once the first frame is drawn, once the picture has been
// sampled, after ten and sixty seconds, after each step of a bench, whenever
// something fails, when the button is pressed, and on the way out.
'use strict';

(() => {
  const canvas = document.querySelector('canvas');
  const readout = document.getElementById('readout');
  const panel = document.getElementById('panel');
  const query = new URLSearchParams(location.search);
  const cold = query.has('cold') ? (Math.random() + 0.001).toFixed(9) : '';

  // What the page reports. The app writes into `app` and calls the
  // functions (page_js.go); the panel calls `control`, which the app sets.
  const state = {
    app: { frames: 0 },
    errors: [],
    shaderMessages: [],
    shaderModules: 0,
    gpu: { present: !!navigator.gpu },
    wasm: {},
    gaps: [], // Each wait of 100 ms or more between frames the browser offered.
    hidden: 0,
    resizes: 0,
    fail(text) { fail('app: ' + text); },
    status(text) { busy(text); },
    announce(reason) { beacon(reason); },
    panel(scale, budget, loaded) { openPanel(scale, budget, loaded); },
    control: null,
  };
  globalThis.nt3dSplats = state;

  // What the app is busy with, shown until it has drawn again.
  function busy(text) {
    state.statusText = text;
    state.statusAt = state.app.frames;
    show();
  }

  let sendSoon = 0;
  function fail(text) {
    text = String(text);
    if (state.errors.length < 50 && !state.errors.includes(text)) state.errors.push(text);
    clearTimeout(sendSoon);
    sendSoon = setTimeout(() => send('error'), 500); // Errors come in bursts: send them together.
    show();
  }

  // Failures, wherever they surface.
  addEventListener('error', (e) => fail('error: ' + (e.message || e.error)));
  addEventListener('unhandledrejection', (e) => fail('rejection: ' + (e.reason && e.reason.message || e.reason)));
  const consoleError = console.error.bind(console);
  console.error = (...args) => { consoleError(...args); fail('console: ' + args.map(String).join(' ')); };

  // WebGPU reports validation failures and rejected shaders only to the
  // device, so listen there: on every device the app is given.
  if (globalThis.GPUAdapter) {
    const requestDevice = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = async function (...args) {
      const device = await requestDevice.apply(this, args);
      device.addEventListener('uncapturederror', (e) => fail('gpu: ' + e.error.message));
      device.lost.then((info) => fail('device lost (' + info.reason + '): ' + info.message));
      return device;
    };
    const createShaderModule = GPUDevice.prototype.createShaderModule;
    GPUDevice.prototype.createShaderModule = function (desc) {
      if (cold) {
        // ?cold in the address makes every shader new to the browser, so a
        // load pays for compiling it as a first visit does: each entry point
        // gets a local no earlier load had.
        let n = state.cold ? state.cold.entryPoints : 0;
        const code = desc.code.replace(/@(vertex|fragment|compute)\b[^{]*\{/g, (m) => `${m} var cold${n++}: f32 = ${cold};`);
        desc = { ...desc, code };
        state.cold = { entryPoints: n };
      }
      const module = createShaderModule.call(this, desc);
      state.shaderModules++;
      module.getCompilationInfo().then((info) => {
        for (const m of info.messages) {
          const text = `${m.type} in shader "${desc.label || ''}" at ${m.lineNum}:${m.linePos}: ${m.message}`;
          if (state.shaderMessages.length < 50) state.shaderMessages.push(text);
          if (m.type === 'error') fail(text);
        }
      });
      return module;
    };
    for (const kind of ['Render', 'Compute']) {
      const create = GPUDevice.prototype['create' + kind + 'Pipeline'];
      GPUDevice.prototype['create' + kind + 'Pipeline'] = function (desc) {
        state.pipelines = (state.pipelines || 0) + 1;
        return create.call(this, desc);
      };
    }
    // The canvas can be read only in the task that drew it, so sample it
    // right after the app submits a frame.
    const submit = GPUQueue.prototype.submit;
    GPUQueue.prototype.submit = function (...args) {
      const result = submit.apply(this, args);
      if (!state.pixels && state.app.frames >= 30) {
        state.pixels = { frame: state.app.frames, ...pixels() };
        send('picture'); // What a test waits for: the page has drawn, and this is what it drew.
      }
      return result;
    };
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

  // The adapter as the page sees it, whatever the app goes on to do.
  async function probe() {
    if (!state.gpu.present) {
      fail('this browser offers no WebGPU (navigator.gpu is missing); a phone offers it only over HTTPS');
      return;
    }
    state.gpu.preferredFormat = navigator.gpu.getPreferredCanvasFormat();
    const adapter = await navigator.gpu.requestAdapter();
    if (!adapter) {
      fail('the browser refused a WebGPU adapter');
      return;
    }
    const limits = {};
    for (const k in adapter.limits) limits[k] = adapter.limits[k];
    const info = adapter.info || {};
    state.gpu.adapter = { vendor: info.vendor, architecture: info.architecture, device: info.device, description: info.description, fallback: !!info.isFallbackAdapter };
    state.gpu.limits = limits;
    state.gpu.features = [...adapter.features].sort();
  }

  // Frames as the browser offers them, beside the app's own count.
  let last = 0, firstFrame = 0, secondStart = 0, secondPage = 0, secondApp = 0;
  const rates = { page: 0, app: 0 };
  function frame(now) {
    requestAnimationFrame(frame);
    if (last && now - last >= 100 && state.gaps.length < 60) state.gaps.push({ at: Math.round(last), ms: Math.round(now - last), frames: state.app.frames });
    last = now;
    secondPage++;
    if (!firstFrame && state.app.frames > 0) {
      firstFrame = now;
      state.firstFrameMs = Math.round(now); // Since the page began to load.
      send('first frame');
      setTimeout(() => send('10 s'), 10000);
      setTimeout(() => send('60 s'), 60000);
      setInterval(() => send('five minutes more'), 300000);
    }
    if (!secondStart) secondStart = now;
    if (now - secondStart >= 1000) {
      rates.page = Math.round(secondPage * 1000 / (now - secondStart));
      rates.app = Math.round((state.app.frames - secondApp) * 1000 / (now - secondStart));
      // A frame rate each second, for a flight of minutes: does it drift?
      (state.rates || (state.rates = [])).push(rates.app);
      if (state.rates.length > 900) state.rates.shift();
      secondStart = now; secondPage = 0; secondApp = state.app.frames;
      show();
    }
  }

  // What the canvas holds, sampled small: a blank canvas is one color.
  function pixels() {
    try {
      const c = document.createElement('canvas');
      c.width = c.height = 16;
      const ctx = c.getContext('2d', { willReadFrequently: true });
      ctx.drawImage(canvas, 0, 0, 16, 16);
      const data = ctx.getImageData(0, 0, 16, 16).data;
      const colors = new Set();
      for (let i = 0; i < data.length; i += 4) colors.add((data[i] << 16) | (data[i + 1] << 8) | data[i + 2]);
      return { colors: colors.size };
    } catch (e) {
      return { error: String(e) };
    }
  }

  function parse(text) { try { return JSON.parse(text); } catch { return text; } }
  const memoryBytes = () => (state.memory ? state.memory.buffer.byteLength : undefined);

  function report(reason) {
    const vv = globalThis.visualViewport;
    const app = { ...state.app };
    if (app.deviceLimits) app.deviceLimits = parse(app.deviceLimits);
    if (app.bench) app.bench = parse(app.bench);
    return {
      reason,
      url: location.href,
      seconds: +(performance.now() / 1000).toFixed(1),
      screen: { width: screen.width, height: screen.height, devicePixelRatio, orientation: screen.orientation && screen.orientation.type },
      viewport: { innerWidth, innerHeight, visual: vv && { width: vv.width, height: vv.height, scale: vv.scale } },
      standalone: !!navigator.standalone || matchMedia('(display-mode: standalone)').matches,
      canvas: { width: canvas.width, height: canvas.height, clientWidth: canvas.clientWidth, clientHeight: canvas.clientHeight },
      gpu: state.gpu,
      wasm: { ...state.wasm, memoryBytes: memoryBytes() },
      firstFrameMs: state.firstFrameMs,
      framesPerSecond: rates,
      rates: state.rates,
      pixels: state.pixels,
      app,
      output,
      cold: state.cold,
      pipelines: state.pipelines,
      shaderModules: state.shaderModules,
      shaderMessages: state.shaderMessages,
      gaps: state.gaps,
      hidden: state.hidden,
      resizes: state.resizes,
      exited: state.exited,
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
  // The one request that still leaves when the page is busy, leaving, or
  // about to be killed.
  function beacon(reason) {
    navigator.sendBeacon('report', new Blob([JSON.stringify(report(reason))], { type: 'application/json' }));
    sent = `sent "${reason}"`;
  }

  const count = (n) => Number(n).toLocaleString('en-US');
  function show() {
    const a = state.app;
    const lines = [];
    if (state.statusText && a.frames > state.statusAt + 1) state.statusText = '';
    if (state.statusText) lines.push(state.statusText);
    if (!a.frames) {
      if (!state.statusText) lines.push(state.exited ? 'The app exited before drawing.' : 'Loading…');
    } else {
      lines.push(`${rates.app} frames/s drawn, ${rates.page} offered`);
      if (a.window) lines.push(`frame ms: median ${a.medianMs.toFixed(1)}, p95 ${a.p95Ms.toFixed(1)}, worst ${a.worstMs.toFixed(1)} · ${a.missedSlots ?? 0} missed slots (${a.window} frames)` + ((a.acquireMs || a.submitMs) ? ` · host ${(a.acquireMs || 0).toFixed(2)}/${(a.submitMs || 0).toFixed(2)} ms` : ''));
      lines.push(`canvas ${canvas.width}×${canvas.height} px · render scale ${a.renderScale ?? 1}` + (a.pixelsPerCSS ? ` · ${a.pixelsPerCSS.toFixed(2)} px per css px` : ''));
      if (a.loaded) lines.push(`splats: ${count(a.loaded)} loaded, ${count(a.drawn)} drawn · budget ${a.budget ? count(a.budget) : 'all'} · ${a.cloud}`);
      const mb = memoryBytes();
      lines.push(`WASM memory ${mb ? (mb / 1048576).toFixed(0) : '?'} MB` + (a.heapMB ? ` · Go heap ${a.heapMB.toFixed(0)} MB · ${a.costMs.toFixed(2)} ms a frame in the app` : ''));
      lines.push(`first frame ${(state.firstFrameMs / 1000).toFixed(2)} s after the page began to load`);
      if (a.pick) lines.push(a.pick);
      if (a.bench) {
        const steps = parse(a.bench);
        const s = steps[steps.length - 1];
        lines.push(`${a.benchDone ? 'bench done' : 'bench'}: ${steps.length} steps; last ${count(s.splats)} at ${s.scale}: ${s.fps.toFixed(1)} frames/s`);
      }
      if (a.stopped) lines.push(a.stopped);
    }
    lines.push(sent);
    readout.textContent = lines.join('\n');
    for (const e of state.errors) {
      const span = document.createElement('span');
      span.className = 'bad';
      span.textContent = '\n' + e;
      readout.append(span);
    }
  }

  // The panel: each button asks the app for one setting.
  function mark(key, value) {
    for (const b of panel.querySelectorAll(`[data-key="${key}"] button`)) b.classList.toggle('on', Number(b.dataset.value) === value);
  }
  function openPanel(scale, budget, loaded) {
    mark('scale', scale);
    mark('budget', budget);
    mark('cloud', state.app.cloud === 'synthetic' ? loaded : -1);
    panel.hidden = false;
  }
  panel.addEventListener('click', (e) => {
    const button = e.target.closest('button');
    if (!button) return;
    if (button.id === 'close') {
      panel.hidden = true;
      return;
    }
    const key = button.parentElement.dataset.key, value = Number(button.dataset.value);
    if (!state.control) return;
    if (key === 'cloud') {
      busy(`Making a cloud of ${count(value)} splats…`);
      beacon(`making a cloud of ${value} splats`); // If the device cannot hold it, this is the last word.
    }
    mark(key, value);
    state.control(key, value);
    show();
  });

  // A reload, a swipe back or a closed tab takes the page with it: say so
  // on the way out.
  addEventListener('pagehide', () => beacon('leaving'));
  document.addEventListener('visibilitychange', () => { if (document.hidden) state.hidden++; });
  addEventListener('resize', () => { state.resizes++; show(); });
  document.getElementById('send').addEventListener('click', () => send('button'));

  async function load() {
    await probe();
    busy('Fetching app.wasm…');
    let t = performance.now();
    const res = await fetch('app.wasm');
    if (!res.ok) throw new Error('app.wasm: HTTP ' + res.status);
    const bytes = await res.arrayBuffer();
    state.wasm.bytes = bytes.byteLength;
    state.wasm.fetchMs = Math.round(performance.now() - t);
    busy('Compiling…');
    t = performance.now();
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    state.wasm.compileMs = Math.round(performance.now() - t);
    state.wasm.startedMs = Math.round(performance.now());
    state.memory = instance.exports.mem || instance.exports.memory;
    busy('Starting…');
    requestAnimationFrame(frame);
    setTimeout(() => { if (!state.app.frames) fail('no frame drawn 60 s after the app started'); }, 60000);
    await go.run(instance);
    state.exited = true;
    fail('the app exited' + (output.length ? '; it last printed:\n' + output.slice(-25).join('\n') : ', printing nothing'));
  }
  load().catch((e) => fail('load: ' + (e && e.message || e)));
  show();
})();
