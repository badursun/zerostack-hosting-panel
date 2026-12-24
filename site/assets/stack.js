// The stack of blocks in the first section, drawn with plain WebGL2 and no library.
// It starts as a full hosting stack, loses what a static site does not need and then follows the
// scroll position through the three parts that are left. A fourth block, the guest, comes down at the end
// and stays above the others without touching them. Nothing is drawn while nothing moves.

const H = 0.42 // height of a block
const GAP = 0.012
const BEVEL = 0.035
// Top view of a block: a rectangle with one corner cut off, like the blocks of the logo.
const SHAPE = [[-1.25, 0.86], [0.62, 0.86], [1.25, 0.24], [1.25, -0.86], [-1.25, -0.86]]

const ORANGE = [0.8, 0.108, 0.026]
const BLUE = [0.013, 0.122, 0.5]
const YELLOW = [0.92, 0.47, 0.012]
const GREY = [0.165, 0.155, 0.15]
const PAPER = [0.8, 0.74, 0.68]
const LIGHT_INK = [1, 1, 1]
const DARK_INK = [0.02, 0.016, 0.012]

/* ---- small matrix helpers (column major) ---- */
const mul = (a, b) => {
  const o = new Float32Array(16)
  for (let c = 0; c < 4; c++) for (let r = 0; r < 4; r++) {
    let s = 0
    for (let k = 0; k < 4; k++) s += a[k * 4 + r] * b[c * 4 + k]
    o[c * 4 + r] = s
  }
  return o
}
const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]]
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]
const unit = (a) => { const l = Math.hypot(...a) || 1; return [a[0] / l, a[1] / l, a[2] / l] }
const lookAt = (eye, at) => {
  const z = unit(sub(eye, at)), x = unit(cross([0, 1, 0], z)), y = cross(z, x)
  return new Float32Array([x[0], y[0], z[0], 0, x[1], y[1], z[1], 0, x[2], y[2], z[2], 0, -dot(x, eye), -dot(y, eye), -dot(z, eye), 1])
}
// shiftX and shiftY move the picture on the screen without turning the camera.
const perspective = (fov, aspect, near, far, shiftX, shiftY) => {
  const f = 1 / Math.tan(fov / 2)
  return new Float32Array([f / aspect, 0, 0, 0, 0, f, 0, 0, -shiftX, -shiftY, (far + near) / (near - far), -1, 0, 0, (2 * far * near) / (near - far), 0])
}
const ortho = (s, near, far) => new Float32Array([1 / s, 0, 0, 0, 0, 1 / s, 0, 0, 0, 0, -2 / (far - near), 0, 0, 0, -(far + near) / (far - near), 1])
const place = (x, y, z, yaw, tilt, mirror) => {
  const cy = Math.cos(yaw), sy = Math.sin(yaw), ct = Math.cos(tilt), st = Math.sin(tilt)
  const m = new Float32Array([ct * cy, st, -ct * sy, 0, -st * cy, ct, st * sy, 0, sy, 0, cy, 0, x, y, z, 1])
  if (mirror) for (const i of [1, 5, 9, 13]) m[i] = -m[i]
  return m
}
const clamp = (v, a = 0, b = 1) => Math.min(b, Math.max(a, v))
const smooth = (v) => { const t = clamp(v); return t * t * (3 - 2 * t) }

/* ---- geometry: position, normal, label coordinates ---- */
function blockGeometry() {
  const inset = SHAPE.map((p, i) => {
    // Move both edges that meet in this corner inwards by the bevel.
    const prev = SHAPE[(i + SHAPE.length - 1) % SHAPE.length], next = SHAPE[(i + 1) % SHAPE.length]
    const inward = (a, b) => { const dx = b[0] - a[0], dz = b[1] - a[1], l = Math.hypot(dx, dz); return [dz / l, -dx / l] }
    const n1 = inward(prev, p), n2 = inward(p, next)
    const k = BEVEL / (1 + n1[0] * n2[0] + n1[1] * n2[1])
    return [p[0] + (n1[0] + n2[0]) * k, p[1] + (n1[1] + n2[1]) * k]
  })
  const out = []
  const tri = (a, b, c, uv) => {
    const n = unit(cross(sub(b, a), sub(c, a)))
    ;[a, b, c].forEach((p, i) => out.push(...p, ...n, ...(uv ? uv[i] : [-1, -1])))
  }
  const quad = (a, b, c, d, label) => {
    tri(a, b, c, label && [[0, 0], [1, 0], [1, 1]])
    tri(a, c, d, label && [[0, 0], [1, 1], [0, 1]])
  }
  const at = (p, y) => [p[0], y, p[1]]
  for (let i = 0; i < SHAPE.length; i++) {
    const j = (i + 1) % SHAPE.length
    const a = SHAPE[i], b = SHAPE[j], ia = inset[i], ib = inset[j]
    quad(at(a, BEVEL), at(b, BEVEL), at(b, H - BEVEL), at(a, H - BEVEL), i === 0)
    quad(at(a, H - BEVEL), at(b, H - BEVEL), at(ib, H), at(ia, H))
    quad(at(ia, 0), at(ib, 0), at(b, BEVEL), at(a, BEVEL))
    if (i > 0 && i < SHAPE.length - 1) {
      tri(at(inset[0], H), at(ia, H), at(ib, H))
      tri(at(inset[0], 0), at(ib, 0), at(ia, 0))
    }
  }
  return new Float32Array(out)
}

const VERTEX = `#version 300 es
layout(location=0) in vec3 aPos; layout(location=1) in vec3 aNormal; layout(location=2) in vec2 aUv;
uniform mat4 uModel, uView, uLight;
out vec3 vPos, vNormal; out vec2 vUv; out vec4 vLight;
void main() {
  vec4 p = uModel * vec4(aPos, 1.);
  vPos = p.xyz; vNormal = mat3(uModel) * aNormal; vUv = aUv;
  vLight = uLight * vec4(p.x, abs(p.y), p.z, 1.);
  gl_Position = uView * p;
}`

const FRAGMENT = `#version 300 es
precision highp float; precision highp sampler2DShadow;
in vec3 vPos, vNormal; in vec2 vUv; in vec4 vLight;
uniform vec3 uColor, uInk, uEye, uSun; uniform float uAlpha, uDim, uRow, uRows, uMirror; uniform int uKind;
uniform sampler2D uLabels; uniform sampler2DShadow uShadow;
out vec4 frag;
const vec2 TAPS[12] = vec2[](vec2(-.326,-.406),vec2(-.840,-.074),vec2(-.696,.457),vec2(-.203,.621),vec2(.962,-.195),vec2(.473,-.480),vec2(.519,.767),vec2(.185,-.893),vec2(.507,.064),vec2(.896,.412),vec2(-.322,-.933),vec2(-.792,-.598));
float hash(vec2 p) { return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453); }
float sunlight(float ndl, float softness) {
  vec3 p = vLight.xyz * .5 + .5;
  if (p.x < .0 || p.x > 1. || p.y < 0. || p.y > 1. || p.z > 1.) return 1.;
  float a = hash(gl_FragCoord.xy) * 6.283, s = 0.; mat2 turn = mat2(cos(a), sin(a), -sin(a), cos(a));
  for (int i = 0; i < 12; i++) s += texture(uShadow, vec3(p.xy + turn * TAPS[i] * softness, p.z - .0016 - .003 * (1. - ndl)));
  return s / 12.;
}
// Bright faces get less light instead of less colour.
vec3 show(vec3 c) {
  float m = max(c.r, max(c.g, c.b));
  if (m > .7) c *= (.7 + (1. - exp(-(m - .7) / .4)) * .3) / m;
  return pow(c, vec3(1. / 2.2));
}
void main() {
  vec3 N = normalize(vNormal), V = normalize(uEye - vPos);
  if (uKind == 1) { // floor: a pool of light that fades into the page
    float r = length(vPos.xz * vec2(.8, 1.)), pool = exp(-r * r * .11) * smoothstep(7., 3., r);
    float lit = sunlight(1., .012);
    vec3 c = show(vec3(.105, .058, .034) * (.12 + .88 * lit) * pool);
    float a = clamp(pool * .62, 0., 1.);
    frag = vec4(c * a, a) * uAlpha; return;
  }
  if (uMirror > .5) N.y = -N.y;
  float ndl = max(dot(N, uSun), 0.), lit = ndl > 0. ? sunlight(ndl, .0055) : 0.;
  vec3 base = uColor;
  if (vUv.x >= 0.) base = mix(base, uInk, texture(uLabels, vec2(vUv.x, (uRow + 1. - vUv.y) / uRows)).a * .94);
  vec3 sky = mix(vec3(.09, .075, .07), vec3(.3, .29, .3), N.y * .5 + .5);
  float side = max(dot(N, normalize(vec3(.95, .1, .35))), 0.);
  vec3 c = base * (sky + vec3(1.12, 1.05, .98) * ndl * lit + vec3(.42, .3, .22) * side);
  vec3 half_ = normalize(uSun + V);
  c += pow(max(dot(N, half_), 0.), 48.) * .16 * lit;
  c += pow(1. - max(dot(N, V), 0.), 4.) * vec3(.42, .2, .1) * .3;
  c *= uDim;
  float a = uAlpha;
  if (uMirror > .5) a *= .34 * exp(-abs(vPos.y) * 1.9);
  c = show(c) + (hash(gl_FragCoord.xy + 7.) - .5) * .012;
  frag = vec4(c * a, a);
}`

const DEPTH_FRAGMENT = `#version 300 es
precision mediump float; void main() {}`

// Asking for any result makes the page wait for the compiler, on a first visit for half a second.
// So both programs are handed over first, and nothing is asked before the browser says they are ready.
async function programs(gl, sources) {
  const parallel = gl.getExtension('KHR_parallel_shader_compile')
  const made = sources.map(([vs, fs]) => {
    const p = gl.createProgram()
    for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
      const s = gl.createShader(type)
      gl.shaderSource(s, src)
      gl.compileShader(s)
      gl.attachShader(p, s)
    }
    gl.linkProgram(p)
    return p
  })
  if (parallel) while (!gl.isContextLost() && !made.every((p) => gl.getProgramParameter(p, parallel.COMPLETION_STATUS_KHR))) await new Promise((done) => setTimeout(done, 16))
  return made.map((p) => ready(gl, p))
}

function ready(gl, p) {
  if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) || gl.getAttachedShaders(p).map((s) => gl.getShaderInfoLog(s)).join('') || 'program')
  const u = {}
  for (let i = 0; i < gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS); i++) {
    const { name } = gl.getActiveUniform(p, i)
    u[name] = gl.getUniformLocation(p, name)
  }
  return { p, u }
}

/** The texts for the front of the blocks, one per row. */
function labelTexture(gl, texts, font) {
  const w = 1024, row = 192
  const c = document.createElement('canvas')
  c.width = w
  c.height = row * texts.length
  const x = c.getContext('2d')
  x.textBaseline = 'middle'
  x.fillStyle = '#fff'
  texts.forEach((text, i) => {
    let size = 104
    do { x.font = `600 ${size}px ${font}`; size -= 4 } while (x.measureText(text).width > w - 120 && size > 40)
    x.fillText(text, 56, row * (i + 0.5) + 6)
  })
  const t = gl.createTexture()
  gl.bindTexture(gl.TEXTURE_2D, t)
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, c)
  gl.generateMipmap(gl.TEXTURE_2D)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  const sharp = gl.getExtension('EXT_texture_filter_anisotropic')
  if (sharp) gl.texParameterf(gl.TEXTURE_2D, sharp.TEXTURE_MAX_ANISOTROPY_EXT, 8)
  return t
}

/**
 * labels: { control, origin, data, guest, extra: [5 texts] }. font: a loaded font family.
 * Resolves to scroll(0..4), still(boolean), again() or null when WebGL2 is missing.
 */
export async function createStack(canvas, labels, font) {
  const gl = canvas.getContext('webgl2', { alpha: true, antialias: true, premultipliedAlpha: true, powerPreference: 'low-power' })
  if (!gl) return null
  const [main, depth] = await programs(gl, [[VERTEX, FRAGMENT], [VERTEX, DEPTH_FRAGMENT]])

  // From the bottom to the top. "keep" is the place among the three that stay.
  const e = labels.extra
  const make = (label, color, ink, yaw, keep = -1) => ({ label, color, ink, rest: yaw, keep })
  const blocks = [
    make(labels.data, YELLOW, DARK_INK, 0.2, 0),
    make(e[1], GREY, LIGHT_INK, -0.09),
    make(e[2], GREY, LIGHT_INK, 0.13),
    make(labels.origin, BLUE, LIGHT_INK, 0.03, 1),
    make(e[3], GREY, LIGHT_INK, -0.16),
    make(e[0], GREY, LIGHT_INK, 0.08),
    make(e[4], GREY, LIGHT_INK, -0.05),
    make(labels.control, ORANGE, DARK_INK, -0.2, 2),
  ]
  const guest = Object.assign(make(labels.guest, PAPER, DARK_INK, 0.26), { x: 0, y: 0, z: 0, yaw: 0, tilt: 0, alpha: 0, dim: 1 })
  const everything = [...blocks, guest]
  const texture = labelTexture(gl, everything.map((b) => b.label), font)

  const mesh = blockGeometry(), count = mesh.length / 8
  const floor = new Float32Array([[-9, -9], [-9, 9], [9, 9], [-9, -9], [9, 9], [9, -9]].flatMap(([x, z]) => [x, 0, z, 0, 1, 0, -1, -1]))
  const array = (data) => {
    const vao = gl.createVertexArray()
    gl.bindVertexArray(vao)
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer())
    gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW)
    ;[[3, 0], [3, 12], [2, 24]].forEach(([n, at], i) => { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, n, gl.FLOAT, false, 32, at) })
    return vao
  }
  const blockArray = array(mesh), floorArray = array(floor)

  const SHADOW = 1536
  const shadow = gl.createTexture()
  gl.bindTexture(gl.TEXTURE_2D, shadow)
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.DEPTH_COMPONENT24, SHADOW, SHADOW, 0, gl.DEPTH_COMPONENT, gl.UNSIGNED_INT, null)
  for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE], [gl.TEXTURE_COMPARE_MODE, gl.COMPARE_REF_TO_TEXTURE], [gl.TEXTURE_COMPARE_FUNC, gl.LEQUAL]]) gl.texParameteri(gl.TEXTURE_2D, k, v)
  const target = gl.createFramebuffer()
  gl.bindFramebuffer(gl.FRAMEBUFFER, target)
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.TEXTURE_2D, shadow, 0)
  gl.drawBuffers([gl.NONE])
  gl.readBuffer(gl.NONE)

  const sun = unit([-0.62, 1.05, 0.72])
  const light = mul(ortho(4.4, 1, 20), lookAt(sun.map((v) => v * 10), [0, 0.6, 0]))

  /* ---- movement ---- */
  const LEAVE_FROM = 1.15, LEAVE_EVERY = 0.24
  const leaving = blocks.filter((b) => b.keep < 0).reverse()
  let clock = 0, wanted = 0, step = 0, still = false, frame = 0, last = 0, visible = true
  const pointer = { x: 0, y: 0, tx: 0, ty: 0 }

  function reset() {
    clock = 0
    blocks.forEach((b, i) => Object.assign(b, { gone: false, x: 0, z: 0, y: i * (H + GAP) + 2.2 + i * 0.5, vy: 0, yaw: b.rest * 0.35, tilt: 0, alpha: 0, dim: 1, age: 0 }))
    leaving.forEach((b, i) => { b.leaveAt = LEAVE_FROM + i * LEAVE_EVERY; b.side = i % 2 ? 1 : -1 })
  }

  const focusOf = (b) => (b.keep < 0 ? 0 : clamp(1 - Math.abs(step - (3 - b.keep))))
  const here = () => smooth((step - 3.12) / 0.8) // the guest: 0 is away, 1 is above the stack
  const spread = () => smooth(step) * 0.5 * (1 - here())
  function visit(top) {
    const h = here(), away = 1 - h
    Object.assign(guest, { alpha: clamp(h * 2.4), x: 0.1 - away * 2.6, y: top + 0.46 + away * 1.5, z: 0.12 + away * 0.9, yaw: guest.rest - away * 1.1, tilt: 0.07 + away * 0.26 })
  }

  function advance(dt) {
    let busy = false
    clock += dt
    step += (wanted - step) * (1 - Math.exp(-dt * 7))
    if (Math.abs(wanted - step) > 0.0008) busy = true
    else step = wanted
    for (const a of ['x', 'y']) {
      pointer[a] += (pointer['t' + a] - pointer[a]) * (1 - Math.exp(-dt * 5))
      if (Math.abs(pointer['t' + a] - pointer[a]) > 0.0015) busy = true
    }
    const focused = smooth(step)
    let floorAt = 0
    blocks.forEach((b, i) => {
      if (b.keep < 0 && clock >= b.leaveAt) b.gone = true
      if (b.gone) {
        b.age += dt
        const t = b.age / 0.62
        if (t < 1) busy = true
        const push = t * t * 5.2
        b.x = push * 0.86
        b.z = push * 0.5 * b.side
        b.yaw = b.rest * 0.35 - t * t * 0.7 * b.side
        b.tilt = -t * t * 0.16
        b.alpha = clamp(1.35 - t * 1.35)
        return
      }
      const aim = floorAt
      floorAt += H + GAP + (b.keep >= 0 ? spread() : 0)
      const wait = i * 0.055
      if (clock < wait) { busy = true; return }
      b.alpha = clamp(b.alpha + dt * 7)
      const pull = (aim - b.y) * 210 - b.vy * 21
      b.vy += pull * dt
      b.y += b.vy * dt
      if (b.y < aim - 0.012 && b.vy < 0) b.vy *= -0.18 // the block below holds
      b.y = Math.max(b.y, aim - 0.012)
      if (Math.abs(b.vy) > 0.002 || Math.abs(aim - b.y) > 0.0008) busy = true
      const settled = smooth((clock - LEAVE_FROM - leaving.length * LEAVE_EVERY * 0.6) / 0.9)
      const f = focusOf(b)
      b.yaw = b.rest * (0.35 + 0.65 * settled) * (1 - 0.6 * f)
      b.x = f * 0.16
      b.z = f * 0.42
      b.dim = 1 - focused * (0.68 - 0.34 * here()) * (1 - f)
    })
    visit(floorAt)
    return busy || clock < LEAVE_FROM + leaving.length * LEAVE_EVERY + 1.2
  }

  function finish() { // the last picture, without the way there
    clock = 99
    step = Math.round(wanted)
    let at = 0
    blocks.forEach((b) => {
      if (b.keep < 0) { b.gone = true; b.alpha = 0; return }
      const f = focusOf(b)
      Object.assign(b, { gone: false, alpha: 1, x: 0, z: 0, y: at, vy: 0, tilt: 0, yaw: b.rest, dim: 1 - smooth(step) * (0.68 - 0.34 * here()) * (1 - f) })
      at += H + GAP
    })
    visit(at)
  }

  /* ---- drawing ---- */
  const tallness = () => blocks.reduce((m, b) => (b.gone ? m : Math.max(m, b.y + H)), here() * (guest.y + H))
  let camera = null

  function draw(dt) {
    const w = canvas.width, h = canvas.height, aspect = w / h, wide = aspect > 1.05
    const FOV = 0.46
    const f = still ? 0 : smooth(step)
    const tall = Math.min(tallness(), 4.2)
    const see = Math.max(wide ? 4.4 : 2.6, tall * (wide ? 1.44 + f * 0.3 : 1.9))
    const across = (wide ? 6.9 : 3.9) / aspect
    const wantedView = { d: Math.max(see, across) / (2 * Math.tan(FOV / 2)), y: tall * 0.5 }
    if (!camera || still) camera = wantedView
    else for (const k of ['d', 'y']) camera[k] += (wantedView[k] - camera[k]) * (1 - Math.exp(-dt * 4.5))

    const yaw = 0.42 + pointer.x * 0.09 - f * 0.1 - (still ? 0 : (step - f) * 0.17)
    const pitch = 0.33 - pointer.y * 0.05 + f * 0.03
    const eye = [Math.sin(yaw) * Math.cos(pitch) * camera.d, camera.y + Math.sin(pitch) * camera.d, Math.cos(yaw) * Math.cos(pitch) * camera.d]
    const shiftX = wide ? 0.52 : 0
    const shiftY = wide ? -0.06 + f * 0.13 : -0.44 + f * 0.86
    const view = mul(perspective(FOV, aspect, 0.5, 60, shiftX, shiftY), lookAt(eye, [0, camera.y, 0]))
    // Blocks that fade out are drawn last, over the solid ones.
    const seen = everything.filter((b) => b.alpha > 0.004).sort((a, b) => (a.alpha < 1) - (b.alpha < 1))
    const model = (b, mirror) => place(b.x, b.y, b.z, b.yaw, b.tilt, mirror)

    // 1. what the light sees
    gl.bindFramebuffer(gl.FRAMEBUFFER, target)
    gl.viewport(0, 0, SHADOW, SHADOW)
    gl.enable(gl.DEPTH_TEST); gl.depthMask(true); gl.disable(gl.BLEND)
    gl.enable(gl.CULL_FACE); gl.frontFace(gl.CCW); gl.cullFace(gl.BACK)
    gl.clear(gl.DEPTH_BUFFER_BIT)
    gl.useProgram(depth.p)
    gl.bindVertexArray(blockArray)
    gl.uniformMatrix4fv(depth.u.uView, false, light)
    for (const b of seen) if (b.alpha > 0.5) { gl.uniformMatrix4fv(depth.u.uModel, false, model(b)); gl.drawArrays(gl.TRIANGLES, 0, count) }

    // 2. the picture: reflection, floor, blocks
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.viewport(0, 0, w, h)
    gl.clearColor(0, 0, 0, 0)
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
    gl.useProgram(main.p)
    gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    const u = main.u
    gl.activeTexture(gl.TEXTURE0); gl.bindTexture(gl.TEXTURE_2D, texture); gl.uniform1i(u.uLabels, 0)
    gl.activeTexture(gl.TEXTURE1); gl.bindTexture(gl.TEXTURE_2D, shadow); gl.uniform1i(u.uShadow, 1)
    gl.uniformMatrix4fv(u.uView, false, view); gl.uniformMatrix4fv(u.uLight, false, light)
    gl.uniform3fv(u.uEye, eye); gl.uniform3fv(u.uSun, sun); gl.uniform1f(u.uRows, everything.length)
    const paint = (mirror) => {
      gl.frontFace(mirror ? gl.CW : gl.CCW)
      gl.uniform1f(u.uMirror, mirror ? 1 : 0); gl.uniform1i(u.uKind, 0)
      for (const b of seen) {
        gl.uniformMatrix4fv(u.uModel, false, model(b, mirror))
        gl.uniform3fv(u.uColor, b.color); gl.uniform3fv(u.uInk, b.ink)
        gl.uniform1f(u.uAlpha, b.alpha); gl.uniform1f(u.uDim, b.dim); gl.uniform1f(u.uRow, everything.indexOf(b))
        gl.drawArrays(gl.TRIANGLES, 0, count)
      }
    }
    paint(true)
    gl.disable(gl.DEPTH_TEST); gl.frontFace(gl.CCW)
    gl.bindVertexArray(floorArray)
    gl.uniform1i(u.uKind, 1); gl.uniform1f(u.uMirror, 0); gl.uniform1f(u.uAlpha, 1)
    gl.uniformMatrix4fv(u.uModel, false, place(0, 0, 0, 0, 0))
    gl.drawArrays(gl.TRIANGLES, 0, 6)
    gl.enable(gl.DEPTH_TEST)
    gl.bindVertexArray(blockArray)
    paint(false)
    gl.bindVertexArray(null)
    return !still && (Math.abs(wantedView.d - camera.d) > 0.004 || Math.abs(wantedView.y - camera.y) > 0.002)
  }

  /* ---- the loop runs only while something moves ---- */
  function tick(now) {
    frame = 0
    const dt = Math.min((now - (last || now - 16)) / 1000, 0.05)
    last = now
    let busy = false
    if (still) finish()
    else for (let i = 0; i < 4; i++) busy = advance(dt / 4) || busy
    busy = draw(dt) || busy
    if (busy && visible) wake()
    else last = 0
  }
  function wake() { if (!frame && visible) frame = requestAnimationFrame(tick) }

  function resize() {
    const box = canvas.getBoundingClientRect()
    const ratio = Math.min(devicePixelRatio || 1, 2, Math.sqrt(4.2e6 / Math.max(1, box.width * box.height)))
    const w = Math.max(1, Math.round(box.width * ratio)), h = Math.max(1, Math.round(box.height * ratio))
    if (w !== canvas.width || h !== canvas.height) {
      canvas.width = w
      canvas.height = h
      if (!frame) { draw(0.016); wake() }
    }
  }

  new ResizeObserver(resize).observe(canvas)
  new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; if (visible) wake() }).observe(canvas)
  if (matchMedia('(hover: hover)').matches) {
    addEventListener('pointermove', (ev) => {
      if (still || !visible) return
      pointer.tx = (ev.clientX / innerWidth) * 2 - 1
      pointer.ty = (ev.clientY / innerHeight) * 2 - 1
      wake()
    }, { passive: true })
  }

  reset()
  resize()
  wake()
  return {
    scroll(value) { if (value !== wanted) { wanted = value; wake() } },
    still(value) { if (value && !still) { still = true; pointer.x = pointer.y = pointer.tx = pointer.ty = 0 } else if (!value && still) { still = false; clock = 99 } wake() },
    again() { if (still) return; reset(); camera = null; wake() },
  }
}
