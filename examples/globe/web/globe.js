// Copyright (c) 2026 Neomantra Corp.

// The page of the globe example. It loads app.wasm, shows what the app
// measures over the canvas (a phone has no console to open), holds the
// panel a long press opens, and posts full JSON telemetry to the server's
// /report: once the first frame is drawn, once the picture has been
// sampled, after ten and sixty seconds, every five minutes thereafter,
// whenever something fails, when the button is pressed, and on the way out.
'use strict';

(() => {
  const canvas = document.querySelector('canvas');
  const readout = document.getElementById('readout');
  const panel = document.getElementById('panel');
  const query = new URLSearchParams(location.search);
  const cold = query.has('cold') ? (Math.random() + 0.001).toFixed(9) : '';

  // What the page reports. The app writes into `app` and calls the methods
  // below (page_js.go); the panel calls `control`, which the app registers.
  const state = {
    app: { frames: 0 },
    errors: [],
    shaderMessages: [],
    shaderModules: 0,
    pipelines: 0,
    gpu: { present: !!navigator.gpu },
    wasm: {},
    gaps: [],
    hidden: 0,
    resizes: 0,
    fail(text) { fail('app: ' + text); },
    status(text) { busy(text); },
    announce(reason) { beacon(reason); },
    panel(scale, speed, unlit, paused) { openPanel(scale, speed, unlit, paused); },
    control: null,
  };
  globalThis.nt3dGlobe = state;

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
    sendSoon = setTimeout(() => send('error'), 500);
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
    const createShaderModule = GPUDevice.prototype.createShaderModule;
    GPUDevice.prototype.createShaderModule = function (desc) {
      if (cold) {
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
    const submit = GPUQueue.prototype.submit;
    GPUQueue.prototype.submit = function (...args) {
      const result = submit.apply(this, args);
      if (!state.pixels && state.app.frames >= 30) {
        state.pixels = { frame: state.app.frames, ...pixels() };
        send('picture');
      }
      return result;
    };
  }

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

  let last = 0, firstFrame = 0, secondStart = 0, secondPage = 0, secondApp = 0;
  const rates = { page: 0, app: 0 };
  function frame(now) {
    requestAnimationFrame(frame);
    if (last && now - last >= 100 && state.gaps.length < 60) state.gaps.push({ at: Math.round(last), ms: Math.round(now - last), frames: state.app.frames });
    last = now;
    secondPage++;
    if (!firstFrame && state.app.frames > 0) {
      firstFrame = now;
      state.firstFrameMs = Math.round(now);
      send('first frame');
      setTimeout(() => send('10 s'), 10000);
      setTimeout(() => send('60 s'), 60000);
      setInterval(() => send('five minutes more'), 300000);
    }
    if (!secondStart) secondStart = now;
    if (now - secondStart >= 1000) {
      rates.page = Math.round(secondPage * 1000 / (now - secondStart));
      rates.app = Math.round((state.app.frames - secondApp) * 1000 / (now - secondStart));
      (state.rates || (state.rates = [])).push(rates.app);
      if (state.rates.length > 900) state.rates.shift();
      secondStart = now; secondPage = 0; secondApp = state.app.frames;
      show();
    }
  }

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
    if (app.flightBucket) app.flightBucket = parse(app.flightBucket);
    if (app.flightSummary) app.flightSummary = parse(app.flightSummary);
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
      frames: state.app.frames,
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
  function beacon(reason) {
    navigator.sendBeacon('report', new Blob([JSON.stringify(report(reason))], { type: 'application/json' }));
    sent = `sent "${reason}"`;
  }

  const count = (n) => Number(n || 0).toLocaleString('en-US');
  function formatAlt(m) {
    if (typeof m !== 'number') return '?';
    return m >= 10000 ? `${(m / 1000).toFixed(0)} km` : `${m.toFixed(0)} m`;
  }

  function show() {
    const a = state.app;
    const lines = [];
    if (state.statusText && a.frames > state.statusAt + 1) state.statusText = '';
    if (state.statusText) lines.push(state.statusText);
    if (!a.frames) {
      if (!state.statusText) lines.push(state.exited ? 'The app exited before drawing.' : 'Loading…');
    } else {
      lines.push(`${rates.app} frames/s drawn, ${rates.page} offered`);
      if (a.window) {
        lines.push(`frame ms: median ${a.medianMs.toFixed(1)}, p95 ${a.p95Ms.toFixed(1)}, worst ${a.worstMs.toFixed(1)} · ${a.missedSlots ?? 0} missed slots (${a.window} frames)` + ((a.acquireMs || a.submitMs) ? ` · host ${(a.acquireMs || 0).toFixed(2)}/${(a.submitMs || 0).toFixed(2)} ms` : ''));
      }
      lines.push(`canvas ${canvas.width}×${canvas.height} px · render scale ${a.renderScale ?? 1}` + (a.pixelsPerCSS ? ` · ${a.pixelsPerCSS.toFixed(2)} px per css px` : ''));
      if (typeof a.altitudeM === 'number') {
        const shade = a.unlit ? 'unlit' : 'day/night + lights';
        const op = typeof a.globeOpacity === 'number' ? `${Math.round(a.globeOpacity * 100)}%` : '100%';
        lines.push(`altitude ${formatAlt(a.altitudeM)} · speed ${(a.speed || 1).toFixed(2)}×${a.paused ? ' (paused)' : ''} · focus ${a.focus || ''} · globe ${op} (${shade})`);
      }
      if (typeof a.tilesResident === 'number') {
        const pend = a.pendingTiles ? ` (${a.pendingTiles} pending)` : '';
        lines.push(`tiles: ${count(a.tilesResident)} held${pend} · ${(a.tileMB || 0).toFixed(2)} MB GPU (peak ${(a.peakTileMB || 0).toFixed(2)} MB, overview ${(a.overviewMB || 0).toFixed(2)} MB)`);
        lines.push(`mesh: ${count(a.patches)} patches, ${count(a.triangles)} tris · pipelines ${state.pipelines || a.globePipelines || 0} (globe ${a.globePipelines || 3})`);
      }
      const mb = memoryBytes();
      lines.push(`WASM memory ${mb ? (mb / 1048576).toFixed(0) : '?'} MB` + (a.heapMB ? ` · Go heap ${a.heapMB.toFixed(1)} MB · ${(a.costMs || 0).toFixed(2)} ms a frame (upd ${(a.updateMs || 0).toFixed(2)}, frm ${(a.frameMs || 0).toFixed(2)}, enc ${(a.encodeMs || 0).toFixed(2)})` : ''));
      if (state.firstFrameMs) lines.push(`first frame ${(state.firstFrameMs / 1000).toFixed(2)} s after the page began to load` + (a.warmMs ? ` (warm ${a.warmMs.toFixed(0)} ms)` : ''));
      if (a.sources) lines.push(`tileset: ${a.sources}`);
      if (a.attribution) lines.push(`overview: ${a.attribution}`);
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

  function mark(key, value) {
    for (const b of panel.querySelectorAll(`[data-key="${key}"] button[data-value]`)) {
      b.classList.toggle('on', Math.abs(Number(b.dataset.value) - value) < 0.01);
    }
  }
  function openPanel(scale, speed, unlit, paused) {
    mark('scale', scale);
    mark('speed', speed);
    mark('shading', unlit ? 0 : 1);
    mark('pause', paused ? 1 : 0);
    panel.hidden = false;
  }
  panel.addEventListener('click', (e) => {
    const button = e.target.closest('button');
    if (!button) return;
    if (button.id === 'close') {
      panel.hidden = true;
      return;
    }
    if (button.id === 'resetLook') {
      if (state.control) state.control('reset', 1);
      return;
    }
    const key = button.parentElement.dataset.key, value = Number(button.dataset.value);
    if (!state.control) return;
    mark(key, value);
    state.control(key, value);
    show();
  });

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
