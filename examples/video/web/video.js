// Copyright (c) 2026 Neomantra Corp.

// The page of the video example. It starts a video element (the camera
// with ?camera, and &front for the one facing the user; a file with
// ?video=URL; otherwise a stream it animates itself), hands it to the app
// (a camera's frames by way of a 2D canvas, unless ?direct),
// shows what happens over the canvas, and posts it to the server's /report:
// after 90 and 600 frames, whenever something fails, when the button is
// pressed, and on the way out.
'use strict';

(() => {
  const video = document.getElementById('video');
  const readout = document.getElementById('readout');
  const query = new URLSearchParams(location.search);
  const kind = query.has('camera') ? 'camera' : query.get('video') ? 'file' : 'animated stream';
  // A camera's frames go through a 2D canvas on their way to the texture
  // (see throughCanvas); ?direct copies the video element itself, and
  // ?canvas sends any source through the canvas.
  const viaCanvas = query.has('canvas') || (kind === 'camera' && !query.has('direct'));

  // What the page reports. The app reads `video`, writes into `app`
  // (picture_js.go), and calls fail.
  const state = {
    video, // What the app copies from: the video element, or the canvas its frames are drawn into.
    app: { frames: 0, refused: 0 },
    errors: [],
    fail(text) { fail('app: ' + text); },
  };
  globalThis.nt3dVideo = state;

  let sendSoon = 0;
  function fail(text) {
    text = String(text);
    if (state.errors.length < 30 && !state.errors.includes(text)) state.errors.push(text);
    clearTimeout(sendSoon);
    sendSoon = setTimeout(() => send('error'), 500);
    show();
  }
  addEventListener('error', (e) => fail('error: ' + (e.message || e.error)));
  addEventListener('unhandledrejection', (e) => fail('rejection: ' + (e.reason && e.reason.message || e.reason)));
  const consoleError = console.error.bind(console);
  console.error = (...args) => { consoleError(...args); fail('console: ' + args.map(String).join(' ')); };

  // The middle of the output canvas, sampled after a submit: a picture that
  // follows the video changes there.
  const seen = new Set();
  let samples = 0, middle = null;
  function sample() {
    const out = document.getElementById('out');
    const c = document.createElement('canvas');
    c.width = c.height = 1;
    const ctx = c.getContext('2d', { willReadFrequently: true });
    ctx.drawImage(out, out.width / 2, out.height / 2, 1, 1, 0, 0, 1, 1);
    const d = ctx.getImageData(0, 0, 1, 1).data;
    seen.add((d[0] >> 4) + ',' + (d[1] >> 4) + ',' + (d[2] >> 4)); // Coarsely: a camera's noise is not a change.
    samples++;
    middle = [d[0], d[1], d[2]];
  }
  if (globalThis.GPUAdapter) {
    const requestDevice = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = async function (...args) {
      const device = await requestDevice.apply(this, args);
      device.addEventListener('uncapturederror', (e) => fail('gpu: ' + e.error.message));
      device.lost.then((info) => fail('device lost (' + info.reason + '): ' + info.message));
      return device;
    };
    const submit = GPUQueue.prototype.submit;
    GPUQueue.prototype.submit = function (...args) {
      const result = submit.apply(this, args);
      const n = state.app.frames;
      if (n % 10 === 0) sample();
      if (n % 30 === 0) show();
      if ((n === 90 || n === 600) && state.sentAt !== n) { state.sentAt = n; send(n + ' frames'); } // What a test waits for.
      return result;
    };
  }

  function report(reason) {
    return {
      reason,
      url: location.pathname + location.search,
      seconds: +(performance.now() / 1000).toFixed(1),
      source: kind,
      via: viaCanvas ? 'a 2D canvas' : 'the video element',
      video: { width: video.videoWidth, height: video.videoHeight, readyState: video.readyState, time: +video.currentTime.toFixed(2) },
      screen: { width: screen.width, height: screen.height, devicePixelRatio, orientation: screen.orientation && screen.orientation.type },
      app: state.app,
      samples,
      colorsAtTheMiddle: seen.size,
      middle,
      wasm: state.wasm,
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

  function show() {
    const a = state.app;
    const lines = [];
    if (!a.frames) lines.push(state.status || 'Loading…');
    else {
      lines.push(`${kind} → video ${video.videoWidth}×${video.videoHeight}${viaCanvas ? ' → 2D canvas' : ''} → texture ${a.texture ? a.texture.join('×') : '?'} → nt3d`);
      lines.push(`frame ${a.frames} · copies refused ${a.refused}` + (a.lastRefusal ? ` (last: ${a.lastRefusal})` : ''));
      lines.push(`the middle of the picture has been ${seen.size} colors in ${samples} samples`);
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

  // throughCanvas draws each of the video's frames into a 2D canvas the
  // video's size, and gives the app that canvas to copy from instead.
  //
  // A phone's camera delivers frames in its sensor's orientation with a
  // rotation to apply, and reports the size after that rotation. A video
  // element and a 2D canvas apply the rotation when they draw; Safari's
  // copyExternalImageToTexture, given the video element, was seen on an
  // iPhone held upright to copy the frame without it. The canvas costs one
  // more draw of the frame a display frame, on the GPU.
  function throughCanvas() {
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d');
    const draw = () => {
      requestAnimationFrame(draw);
      if (!video.videoWidth || video.readyState < 2) return;
      if (canvas.width !== video.videoWidth || canvas.height !== video.videoHeight) {
        canvas.width = video.videoWidth;
        canvas.height = video.videoHeight;
      }
      ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
    };
    draw();
    state.video = canvas;
  }

  // Without a camera or a file the video plays a canvas the page animates:
  // a real video element with a stream behind it, the same on every machine.
  function animate() {
    const ctx = document.getElementById('paint').getContext('2d');
    const tick = () => {
      const t = performance.now() / 1000;
      ctx.fillStyle = `hsl(${(t * 120) % 360} 100% 50%)`;
      ctx.fillRect(0, 0, 320, 240);
      ctx.fillStyle = '#fff';
      ctx.fillRect(140 + 100 * Math.sin(t * 2), 30, 40, 40);
      ctx.fillStyle = '#000';
      ctx.font = '20px sans-serif';
      ctx.fillText('top left', 8, 24); // Reads the right way round when the picture is upright.
      requestAnimationFrame(tick);
    };
    tick();
  }

  async function run() {
    if (!navigator.gpu) throw new Error('this browser offers no WebGPU (navigator.gpu is missing); a phone offers it only over HTTPS');
    state.status = 'Starting the video…';
    show();
    if (kind === 'camera') {
      video.srcObject = await navigator.mediaDevices.getUserMedia({ video: { facingMode: query.has('front') ? 'user' : 'environment' }, audio: false });
    } else if (kind === 'file') {
      video.crossOrigin = 'anonymous'; // A frame from another origin can be copied only if that origin allows it.
      video.src = query.get('video');
    } else {
      animate();
      video.srcObject = document.getElementById('paint').captureStream(30);
    }
    await video.play();
    if (viaCanvas) throughCanvas();
    state.status = 'Fetching app.wasm…';
    show();
    let t = performance.now();
    const res = await fetch('app.wasm');
    if (!res.ok) throw new Error('app.wasm: HTTP ' + res.status);
    const bytes = await res.arrayBuffer();
    state.wasm = { bytes: bytes.byteLength, fetchMs: Math.round(performance.now() - t) };
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    state.status = 'Starting…';
    show();
    setTimeout(() => { if (!state.app.frames) fail('no frame drawn 20 s after the app started'); }, 20000);
    await go.run(instance);
    fail('the app exited');
  }
  const failed = (e) => fail('load: ' + (e && e.message || e));

  addEventListener('pagehide', () => navigator.sendBeacon('report', new Blob([JSON.stringify(report('leaving'))], { type: 'application/json' })));
  document.getElementById('send').addEventListener('click', () => send('button'));
  if (kind === 'camera') {
    // A browser may want a tap before it will ask for the camera.
    const start = document.getElementById('start');
    start.hidden = false;
    state.status = 'Tap the button to start the camera.';
    start.addEventListener('click', () => { start.hidden = true; run().catch(failed); });
  } else {
    run().catch(failed);
  }
  show();
})();
