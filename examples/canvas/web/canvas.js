// Copyright (c) 2026 Neomantra Corp.

// The page of the canvas example. It loads app.wasm, watches what happens
// without help from a console (a phone has none to open), shows it over the
// canvas, and posts it to the server's /report: once the first frame is
// drawn, once the picture has been sampled, again after ten and sixty
// seconds, whenever something fails, and when the button is pressed.
'use strict';

(() => {
  const canvas = document.querySelector('canvas');
  const readout = document.getElementById('readout');
  const started = performance.now();
  const cold = new URLSearchParams(location.search).has('cold') ? (Math.random() + 0.001).toFixed(9) : '';

  // What the page reports. The app writes into `app` (note_js.go) and calls fail.
  const state = {
    app: { frames: 0 },
    errors: [],
    shaderMessages: [],
    shaderModules: 0,
    shaders: [],
    pipelines: [], // On a cold load: when each pipeline was asked for and ready.
    gpu: { present: !!navigator.gpu },
    wasm: {},
    gpuCalls: {}, // Per WebGPU call: how many, their total and worst time on the main thread.
    slow: [],     // Each call that held the main thread 20 ms or more.
    gaps: [],     // Each wait of 100 ms or more between frames the browser offered.
    pointers: {},
    // What the browser did of its own accord with touches meant for the canvas.
    browser: { gestures: 0, zoomMin: 1, zoomMax: 1, scrolls: 0, scrollMax: 0, contextMenus: 0, selections: 0, shown: 0, restored: 0 },
    hidden: 0,
    resizes: 0,
    fail(text) { fail('app: ' + text); },
  };
  globalThis.nt3dCanvas = state;

  let sendSoon = 0;
  function fail(text) {
    text = String(text);
    if (state.errors.length < 50 && !state.errors.includes(text)) state.errors.push(text);
    clearTimeout(sendSoon);
    sendSoon = setTimeout(() => send('error'), 500); // Errors come in bursts: send them together.
  }

  // Failures, wherever they surface.
  addEventListener('error', (e) => fail('error: ' + (e.message || e.error)));
  addEventListener('unhandledrejection', (e) => fail('rejection: ' + (e.reason && e.reason.message || e.reason)));
  const consoleError = console.error.bind(console);
  console.error = (...args) => { consoleError(...args); fail('console: ' + args.map(String).join(' ')); };

  // WebGPU reports validation failures and rejected shaders only to the
  // device, so listen there: on every device the app is given.
  // Time each call that can make the browser compile something, where it
  // blocks: a frozen first frame is one of these, and this says which.
  function timed(proto, name) {
    const call = proto[name];
    if (!call) return;
    proto[name] = function (...args) {
      const t = performance.now();
      try {
        return call.apply(this, args);
      } finally {
        const ms = performance.now() - t;
        const c = state.gpuCalls[name] || (state.gpuCalls[name] = { count: 0, ms: 0, worst: 0 });
        c.count++; c.ms = +(c.ms + ms).toFixed(1); c.worst = Math.max(c.worst, +ms.toFixed(1));
        if (ms >= 20 && state.slow.length < 80) {
          const d = args[0] || {};
          state.slow.push({ call: name, label: d.label || '', entry: [d.vertex, d.fragment, d.compute].filter(Boolean).map((p) => p.entryPoint).join('+'), ms: Math.round(ms), at: Math.round(t) });
        }
      }
    };
  }
  if (globalThis.GPUAdapter) {
    for (const name of ['createShaderModule', 'createRenderPipeline', 'createComputePipeline', 'createRenderPipelineAsync', 'createComputePipelineAsync', 'createBindGroupLayout', 'createPipelineLayout', 'createBindGroup', 'createBuffer', 'createTexture']) timed(GPUDevice.prototype, name);
    for (const name of ['submit', 'writeBuffer', 'writeTexture']) timed(GPUQueue.prototype, name);
    for (const name of ['configure', 'getCurrentTexture']) timed(GPUCanvasContext.prototype, name);
    timed(GPUCommandEncoder.prototype, 'finish');
    const requestDevice = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = async function (...args) {
      const device = await requestDevice.apply(this, args);
      device.addEventListener('uncapturederror', (e) => fail('gpu: ' + e.error.message));
      device.lost.then((info) => fail('device lost (' + info.reason + '): ' + info.message));
      Object.defineProperty(state, 'device', { value: device, configurable: true }); // For a test to destroy; not reported.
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
      const asked = performance.now();
      module.getCompilationInfo().then((info) => {
        state.shaders.push({ label: desc.label || '', bytes: desc.code.length, asked: Math.round(asked), infoAt: Math.round(performance.now()) });
        for (const m of info.messages) {
          const text = `${m.type} in shader "${desc.label || ''}" at ${m.lineNum}:${m.linePos}: ${m.message}`;
          if (state.shaderMessages.length < 50) state.shaderMessages.push(text);
          if (m.type === 'error') fail(text);
        }
      });
      return module;
    };
    // With ?cold&trace, ask for each pipeline a second time, asynchronously,
    // and note when the browser has it ready. Chrome readies them one by one,
    // which shows what each costs. Safari readies them all at once when its
    // wait ends, and the second request makes that wait longer, so there the
    // trace shows only that the cost grows with the pipelines asked for.
    if (cold && new URLSearchParams(location.search).has('trace')) {
      for (const kind of ['Render', 'Compute']) {
        const create = GPUDevice.prototype['create' + kind + 'Pipeline'];
        const createAsync = GPUDevice.prototype['create' + kind + 'PipelineAsync'];
        GPUDevice.prototype['create' + kind + 'Pipeline'] = function (desc) {
          const asked = Math.round(performance.now());
          const entry = [desc.vertex, desc.fragment, desc.compute].filter(Boolean).map((p) => p.entryPoint).join('+');
          const pipeline = create.call(this, desc);
          createAsync.call(this, desc).then(
            () => state.pipelines.push({ label: desc.label || '', entry, asked, readyAt: Math.round(performance.now()) }),
            (e) => state.pipelines.push({ label: desc.label || '', entry, asked, failed: String(e && e.message || e) }));
          return pipeline;
        };
      }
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

  // Frame times as the browser delivers them, and as the app draws them.
  const intervals = new Float32Array(600);
  let count = 0, last = 0, firstFrame = 0, secondStart = started, secondPage = 0, secondApp = 0;
  const rates = { page: 0, app: 0 };
  function frame(now) {
    requestAnimationFrame(frame);
    if (last) intervals[count++ % intervals.length] = now - last;
    if (last && now - last >= 100 && state.gaps.length < 40) state.gaps.push({ at: Math.round(last), ms: Math.round(now - last), frames: state.app.frames });
    last = now;
    secondPage++;
    if (!firstFrame && state.app.frames > 0) {
      firstFrame = now;
      state.firstFrameMs = Math.round(now);
      send('first frame');
      setTimeout(() => send('10 s'), 10000);
      setTimeout(() => send('60 s'), 60000);
    }
    if (now - secondStart >= 1000) {
      rates.page = Math.round(secondPage * 1000 / (now - secondStart));
      rates.app = Math.round((state.app.frames - secondApp) * 1000 / (now - secondStart));
      secondStart = now; secondPage = 0; secondApp = state.app.frames;
      show();
    }
  }

  function frameTimes() {
    const n = Math.min(count, intervals.length);
    if (!n) return null;
    const sorted = Array.from(intervals.subarray(0, n)).sort((a, b) => a - b);
    const at = (q) => +sorted[Math.min(n - 1, Math.floor(q * n))].toFixed(2);
    return { samples: n, median: at(0.5), p95: at(0.95), worst: at(1) };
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
      const mid = (8 * 16 + 8) * 4;
      return { colors: colors.size, center: [data[mid], data[mid + 1], data[mid + 2], data[mid + 3]] };
    } catch (e) {
      return { error: String(e) };
    }
  }

  function parse(text) { try { return JSON.parse(text); } catch { return text; } }

  function report(reason) {
    const vv = globalThis.visualViewport;
    const s = getComputedStyle(document.documentElement);
    return {
      reason,
      url: location.href,
      seconds: +((performance.now() - started) / 1000).toFixed(1),
      screen: { width: screen.width, height: screen.height, devicePixelRatio, orientation: screen.orientation && screen.orientation.type },
      viewport: { innerWidth, innerHeight, visual: vv && { width: vv.width, height: vv.height, scale: vv.scale } },
      standalone: !!navigator.standalone || matchMedia('(display-mode: standalone)').matches,
      canvas: { width: canvas.width, height: canvas.height, clientWidth: canvas.clientWidth, clientHeight: canvas.clientHeight },
      gpu: state.gpu,
      wasm: { ...state.wasm, memoryBytes: state.memory ? state.memory.buffer.byteLength : undefined },
      firstFrameMs: state.firstFrameMs,
      frames: state.app.frames,
      framesPerSecond: rates,
      frameMs: frameTimes(),
      pixels: state.pixels,
      timeOrigin: performance.timeOrigin,
      app: { gc: state.app.gc, frameCost: state.app.frameCost, surface: state.app.surface, frameTimes: state.app.frameTimes, gestures: state.app.gestures, lifecycle: state.app.lifecycle, stopped: state.app.stopped, deviceLimits: state.app.deviceLimits && parse(state.app.deviceLimits) },
      cold: state.cold,
      appMs: { session: state.app.sessionMs, firstFrame: state.app.firstFrameMs, firstEncode: state.app.firstEncodeMs, startedAt: state.app.startedAt },
      gpuCalls: state.gpuCalls,
      slow: state.slow,
      gaps: state.gaps,
      shaders: state.shaders,
      pipelines: state.pipelines,
      shaderModules: state.shaderModules,
      shaderMessages: state.shaderMessages,
      pointers: state.pointers,
      browser: state.browser,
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
      sent = res.ok ? `sent "${reason}" at ${new Date().toLocaleTimeString()}` : `server refused the report: ${res.status}`;
    } catch (e) {
      sent = 'report not sent: ' + e.message;
    }
    show();
  }

  function show() {
    const lines = [];
    if (!state.app.frames) lines.push(state.exited ? 'The app exited before drawing.' : (state.status || 'Loading…'));
    else lines.push(`${rates.app} frames/s drawn, ${rates.page} offered · frame ${state.app.frames}`);
    lines.push(`canvas ${canvas.width}×${canvas.height} px, ${canvas.clientWidth}×${canvas.clientHeight} css, ratio ${devicePixelRatio}`);
    if (state.firstFrameMs) lines.push(`first frame at ${state.firstFrameMs} ms`);
    if (state.app.surface) lines.push('surface ' + state.app.surface);
    for (const key of ['frameTimes', 'frameCost', 'gc', 'gestures', 'lifecycle', 'stopped']) if (state.app[key]) lines.push(state.app[key]);
    if (state.pixels) lines.push(state.pixels.colors > 1 ? `picture has ${state.pixels.colors} colors in 256 samples` : 'picture is blank');
    const n = (type) => state.pointers['touch ' + type] || 0;
    lines.push(`touches ${n('pointerdown')} down, ${n('pointerup')} up, ${n('pointercancel')} canceled`);
    lines.push(`browser: zoom ${b.zoomMin}–${b.zoomMax}, ${b.gestures} pinches, ${b.scrolls} scrolls, ${b.contextMenus} menus, ${b.selections} selections`);
    lines.push(sent);
    readout.textContent = lines.join('\n');
    for (const e of state.errors) {
      const span = document.createElement('span');
      span.className = 'bad';
      span.textContent = '\n' + e;
      readout.append(span);
    }
  }

  // What reaches the canvas and what the browser does around it.
  for (const type of ['pointerdown', 'pointermove', 'pointerup', 'pointercancel']) {
    canvas.addEventListener(type, (e) => {
      const key = e.pointerType + ' ' + type;
      state.pointers[key] = (state.pointers[key] || 0) + 1;
      if (type !== 'pointermove') show();
    }, { passive: true });
  }
  // Safari answers a held finger with its magnifier, and takes touches for
  // itself, unless the touch is refused where it starts; the pointer events
  // the app reads still arrive. ?bare in the address leaves Safari alone,
  // to compare.
  if (!new URLSearchParams(location.search).has('bare')) {
    canvas.addEventListener('touchstart', (e) => e.preventDefault(), { passive: false });
  }
  const b = state.browser;
  addEventListener('gesturestart', () => { b.gestures++; show(); }); // Safari's own pinch.
  if (globalThis.visualViewport) {
    visualViewport.addEventListener('resize', () => { b.zoomMin = Math.min(b.zoomMin, +visualViewport.scale.toFixed(2)); b.zoomMax = Math.max(b.zoomMax, +visualViewport.scale.toFixed(2)); show(); });
    visualViewport.addEventListener('scroll', () => { b.scrolls++; b.scrollMax = Math.max(b.scrollMax, Math.round(Math.abs(visualViewport.offsetTop))); });
  }
  addEventListener('scroll', () => { b.scrolls++; b.scrollMax = Math.max(b.scrollMax, Math.round(Math.abs(scrollY))); });
  addEventListener('contextmenu', () => { b.contextMenus++; show(); });
  document.addEventListener('selectionchange', () => { if (String(getSelection())) { b.selections++; show(); } });
  addEventListener('pageshow', (e) => { b.shown++; if (e.persisted) b.restored++; });
  // A reload, a swipe back or a closed tab takes the page with it: say so
  // on the way out, in the one request a leaving page may still send.
  addEventListener('pagehide', () => { navigator.sendBeacon('report', new Blob([JSON.stringify(report('leaving'))], { type: 'application/json' })); });
  document.addEventListener('visibilitychange', () => { if (document.hidden) state.hidden++; });
  addEventListener('resize', () => { state.resizes++; show(); });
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
    requestAnimationFrame(frame);
    setTimeout(() => { if (!state.app.frames) fail('no frame drawn 20 s after the app started'); }, 20000);
    await go.run(instance);
    state.exited = true;
    fail('the app exited');
  }
  load().catch((e) => fail('load: ' + (e && e.message || e)));
  show();
})();
