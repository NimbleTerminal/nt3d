// Copyright (c) 2026 Neomantra Corp.

// Call from a user gesture. step advances the simulation once per tracked
// frame; eye draws the supplied view to a WebGPU canvas synchronously.
// The canvas crosses into the XR compositor through WebGL with no JS readback.
export async function enterVR({step, eye, depthNear, depthFar, ended}) {
  const session = await navigator.xr.requestSession('immersive-vr');
  let gl, program, texture, failure;
  session.addEventListener('end', () => {
    if (gl) {
      gl.deleteTexture(texture);
      gl.deleteProgram(program);
      gl.getExtension('WEBGL_lose_context')?.loseContext();
    }
    ended(failure);
  }, {once: true});
  try {
    const canvas = document.createElement('canvas');
    // visionOS copies depth/stencil when presenting the XR framebuffer,
    // even when the compositor ignores depth values for reprojection.
    const attachments = {alpha: false, antialias: false, depth: true, stencil: true};
    gl = canvas.getContext('webgl2', {...attachments, xrCompatible: true});
    if (!gl) throw new Error('WebGL 2 is unavailable.');
    await gl.makeXRCompatible();
    const layer = new XRWebGLLayer(session, gl, {
      ...attachments, ignoreDepthValues: true, framebufferScaleFactor: 0.65,
    });
    session.updateRenderState({baseLayer: layer, depthNear, depthFar});
    const space = await session.requestReferenceSpace('local');
    program = makeBlitProgram(gl);
    texture = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, true);
    const held = new Set();
    session.addEventListener('selectstart', event => held.add(event.inputSource));
    session.addEventListener('selectend', event => held.delete(event.inputSource));
    session.addEventListener('inputsourceschange', event => {
      for (const source of event.removed) held.delete(source);
    });
    let previous;
    session.addEventListener('visibilitychange', () => { previous = undefined; held.clear(); });
    const render = (time, frame) => {
      try {
        if (gl.isContextLost()) throw new Error('The WebXR graphics context was lost.');
        const pose = frame.getViewerPose(space);
        if (pose && session.visibilityState === 'visible') {
          step(previous === undefined ? 0 : Math.min((time - previous) / 1000, 0.1), held.size > 0);
          previous = time;
          gl.bindFramebuffer(gl.FRAMEBUFFER, layer.framebuffer);
          for (const view of pose.views) {
            const vp = layer.getViewport(view);
            if (!vp || vp.width <= 0 || vp.height <= 0) continue;
            const image = eye(view.eye, view.transform.matrix, view.projectionMatrix, vp.width, vp.height);
            gl.viewport(vp.x, vp.y, vp.width, vp.height);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, image);
            gl.drawArrays(gl.TRIANGLES, 0, 3);
          }
        } else {
          previous = undefined;
        }
        session.requestAnimationFrame(render);
      } catch (error) {
        failure = error;
        session.end().catch(() => {});
      }
    };
    session.requestAnimationFrame(render);
    return session;
  } catch (error) {
    failure = error;
    await session.end();
    throw error;
  }
}

function makeBlitProgram(gl) {
  const program = gl.createProgram();
  try {
    for (const [type, source] of [
      [gl.VERTEX_SHADER, `#version 300 es
        out vec2 uv;
        void main() {
          uv = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
          gl_Position = vec4(uv * 2.0 - 1.0, 0, 1);
        }`],
      [gl.FRAGMENT_SHADER, `#version 300 es
        precision mediump float;
        in vec2 uv;
        uniform sampler2D image;
        out vec4 color;
        void main() { color = texture(image, uv); }`],
    ]) {
      const shader = gl.createShader(type);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      gl.attachShader(program, shader);
      gl.deleteShader(shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program));
    gl.useProgram(program);
    return program;
  } catch (error) {
    gl.deleteProgram(program);
    throw error;
  }
}
