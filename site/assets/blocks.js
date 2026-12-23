// What both pictures of the architecture page share: the block with one cut corner, written labels,
// springs, a light set-up and a loop that only draws while something is seen and moves.
import {
  CanvasTexture, Color, DirectionalLight, ExtrudeGeometry, HemisphereLight, Mesh, MeshBasicMaterial, MeshStandardMaterial,
  NeutralToneMapping, PCFShadowMap, PerspectiveCamera, PlaneGeometry, Scene, Shape, WebGLRenderer,
} from './three.js'

export const COLOUR = { orange: '#e4531f', blue: '#1455c4', yellow: '#f9bd08', white: '#e9e1da', stone: '#4a413b', night: '#241c18' }
export const clamp = (v, a = 0, b = 1) => Math.min(b, Math.max(a, v))
export const mix = (a, b, t) => a + (b - a) * t
export const smooth = (a, b, v) => { const t = clamp((v - a) / (b - a)); return t * t * (3 - 2 * t) }

/** A value that swings to its target. `step` returns true while it moves. */
export class Spring {
  constructor(value, stiffness = 120, damping = 16) { Object.assign(this, { value, target: value, speed: 0, stiffness, damping }) }
  step(dt) {
    this.speed += ((this.target - this.value) * this.stiffness - this.speed * this.damping) * dt
    this.value += this.speed * dt
    if (Math.abs(this.speed) + Math.abs(this.target - this.value) > 1e-4) return true
    this.value = this.target
    this.speed = 0
    return false
  }
  jump(value = this.target) { this.value = this.target = value; this.speed = 0 }
}

/** Seen from above (or, with `stand`, from the front) a rectangle whose lower right corner is cut off. */
export function blockGeometry(width, height, thick, { cut = Math.min(width, height) * 0.24, bevel = 0.03, stand = false } = {}) {
  const x = width / 2, y = height / 2
  const shape = new Shape()
  shape.moveTo(-x, -y)
  shape.lineTo(x - cut, -y)
  shape.lineTo(x, -y + cut)
  shape.lineTo(x, y)
  shape.lineTo(-x, y)
  const g = new ExtrudeGeometry(shape, { depth: thick - bevel * 2, bevelThickness: bevel, bevelSize: bevel, bevelOffset: -bevel, bevelSegments: 3, curveSegments: 1 })
  g.translate(0, 0, bevel)
  if (stand) g.translate(0, 0, -thick / 2)
  else g.rotateX(-Math.PI / 2)
  return g
}

/** Text on a transparent plane. The plane is `height` high and as wide as the text needs. */
export function label(lines, { height = 0.3, colour = '#fff', font = 'Geologica, sans-serif', weight = 600, lit = true, max = 4096 } = {}) {
  const rows = [].concat(lines), px = 96, pad = 10
  const canvas = document.createElement('canvas'), c = canvas.getContext('2d')
  const style = () => { c.font = `${weight} ${px}px ${font}`; c.letterSpacing = /Mono/.test(font) ? '0px' : '-3px'; c.fillStyle = colour; c.textBaseline = 'middle' }
  style()
  canvas.width = Math.min(max, Math.ceil(Math.max(...rows.map((r) => c.measureText(r).width)) + pad * 2))
  canvas.height = px * 1.25 * rows.length
  style()
  rows.forEach((r, i) => c.fillText(r, pad, px * 1.25 * (i + 0.53)))
  const map = new CanvasTexture(canvas)
  map.colorSpace = 'srgb'
  map.anisotropy = 8
  const material = new (lit ? MeshStandardMaterial : MeshBasicMaterial)({ map, transparent: true, depthWrite: false, polygonOffset: true, polygonOffsetFactor: -2, polygonOffsetUnits: -2, ...(lit ? { roughness: 0.8 } : { toneMapped: false }) })
  const h = height * rows.length, mesh = new Mesh(new PlaneGeometry(h * canvas.width / canvas.height, h), material)
  mesh.receiveShadow = lit
  mesh.userData.width = h * canvas.width / canvas.height
  return mesh
}

/** A soft round spot, white in the middle. */
export function spotTexture(power = 2) {
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 128
  const c = canvas.getContext('2d'), g = c.createRadialGradient(64, 64, 0, 64, 64, 64)
  for (let i = 0; i <= 10; i++) g.addColorStop(i / 10, `rgba(255,255,255,${(1 - i / 10) ** power})`)
  c.fillStyle = g
  c.fillRect(0, 0, 128, 128)
  return new CanvasTexture(canvas)
}

/** Dark on the left, white on the right. */
export function fadeTexture() {
  const canvas = document.createElement('canvas')
  canvas.width = 128
  canvas.height = 4
  const c = canvas.getContext('2d'), g = c.createLinearGradient(0, 0, 128, 0)
  g.addColorStop(0, '#000')
  g.addColorStop(1, '#fff')
  c.fillStyle = g
  c.fillRect(0, 0, 128, 4)
  return new CanvasTexture(canvas)
}

export const matte = (colour, more = {}) => new MeshStandardMaterial({ color: new Color(colour), roughness: 0.62, metalness: 0, ...more })

/** Renderer, camera and light. Throws without WebGL2. */
export function stageFor(canvas, { fov = 26, sun = [-4, 9, 5], area = 8, shadow = 2048 } = {}) {
  const gl = canvas.getContext('webgl2', { alpha: true, antialias: true, powerPreference: 'high-performance' })
  if (!gl) throw new Error('no WebGL2')
  const renderer = new WebGLRenderer({ canvas, context: gl, alpha: true, antialias: true })
  renderer.toneMapping = NeutralToneMapping
  renderer.toneMappingExposure = 1.05
  renderer.shadowMap.enabled = true
  renderer.shadowMap.type = PCFShadowMap
  renderer.setClearColor(0, 0)
  const scene = new Scene(), camera = new PerspectiveCamera(fov, 1, 0.5, 80)
  scene.add(new HemisphereLight('#ffeede', '#3a2016', 1.15))
  const key = new DirectionalLight('#fff3e6', 3.1)
  key.position.set(...sun)
  key.castShadow = true
  key.shadow.mapSize.set(shadow, shadow)
  Object.assign(key.shadow.camera, { left: -area, right: area, top: area, bottom: -area, near: 0.5, far: 30 })
  key.shadow.radius = 5
  key.shadow.normalBias = 0.02
  key.shadow.intensity = 0.85
  scene.add(key, key.target)
  const rim = new DirectionalLight('#ff9a62', 0.9)
  rim.position.set(6, 3, -7)
  scene.add(rim)
  return { renderer, scene, camera, key }
}

/**
 * Draws while `step(dt, time)` returns true and the canvas is on the screen. `wake()` starts it again.
 * The size follows the canvas; `resize(width, height)` runs before the first picture and after each change.
 */
export function loop({ canvas, renderer, scene, camera, step, resize }) {
  let frame = 0, last = 0, seen = true, time = 0, dirty = true, lost = false
  const size = () => {
    const w = canvas.clientWidth, h = canvas.clientHeight
    if (!w || !h) return
    renderer.setPixelRatio(Math.min(devicePixelRatio || 1, w * h > 1.2e6 ? 1.5 : 2))
    renderer.setSize(w, h, false)
    camera.aspect = w / h
    resize(w, h)
    camera.updateProjectionMatrix()
    dirty = true
    wake()
  }
  const draw = (now) => {
    frame = 0
    if (!seen || document.hidden || lost) return
    // When pictures come late, the time in between is cut into small steps, so springs stay quiet.
    const dt = Math.min(0.1, last ? (now - last) / 1000 : 0.016), steps = Math.ceil(dt / 0.02)
    last = now
    let moving = false
    for (let i = 0; i < steps; i++) { time += dt / steps; moving = step(dt / steps, time) }
    if (moving || dirty) renderer.render(scene, camera)
    dirty = false
    if (moving) frame = requestAnimationFrame(draw)
    else last = 0
  }
  const wake = () => { dirty = true; if (!frame) { last = 0; frame = requestAnimationFrame(draw) } }
  new ResizeObserver(size).observe(canvas)
  new IntersectionObserver(([e]) => { seen = e.isIntersecting; if (seen) wake() }, { rootMargin: '80px' }).observe(canvas)
  document.addEventListener('visibilitychange', () => { if (!document.hidden) wake() })
  canvas.addEventListener('webglcontextlost', () => { lost = true })
  size()
  return { wake, once: () => { step(0, time); renderer.render(scene, camera) } }
}
