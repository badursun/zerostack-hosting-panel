// The picture at the top of the architecture page: the machine seen from above. Requests run from the
// street through the proxy to origin and back; control works behind them and shares only the files.
import { AdditiveBlending, BoxGeometry, Color, Group, InstancedMesh, Mesh, MeshBasicMaterial, Object3D, PlaneGeometry, Vector3 } from './three.js'
import { COLOUR, Spring, blockGeometry, clamp, label, loop, matte, mix, smooth, fadeTexture, spotTexture, stageFor } from './blocks.js'

const STREET = 1.3 // z of the line on which visitors come and go
const LANE = 0.1 // answers run beside requests

/** Points on the floor joined to one way, with a position for every distance. */
function way(points) {
  const parts = points.slice(1).map((b, i) => {
    const a = points[i], length = Math.hypot(b[0] - a[0], b[1] - a[1])
    return { a, b, length, angle: Math.atan2(a[1] - b[1], b[0] - a[0]) }
  })
  const length = parts.reduce((s, p) => s + p.length, 0)
  return {
    parts, length,
    at(d) {
      let left = clamp(d, 0, length)
      for (const p of parts) {
        if (left <= p.length || p === parts.at(-1)) { const t = left / p.length; return [mix(p.a[0], p.b[0], t), mix(p.a[1], p.b[1], t), p.angle] }
        left -= p.length
      }
    },
  }
}

const WAYS = {
  visit: way([[-11, STREET - LANE], [3.25, STREET - LANE]]),
  answer: way([[3.25, STREET + LANE], [-11, STREET + LANE]]),
  sign: way([[-11, STREET - LANE], [-3.9, STREET - LANE], [-3.9, -1.5], [-3.5, -1.9], [0, -1.9]]),
  save: way([[0.6, -2.25], [3.6, -2.25]]),
  write: way([[0.6, -1.5], [3.6, -1.5], [4.3, -0.8], [4.3, 0.5]]),
  call: way([[-0.35, -2.6], [-0.35, -3.9]]),
  draft: way([[0.6, -4.35], [4.9, -4.35], [5.5, -3.75], [5.5, 0.3]]),
}

// Where the camera stands and looks, one row for each part of the text; the last number moves the picture aside.
const VIEWS = [
  { eye: [-4.3, 7.6, 11.2], at: [0.72, 0, -0.35], fit: 12.2 },
  { eye: [-2.9, 4.3, 8.8], at: [1.25, 0.1, -0.15], fit: 9.9 },
  { eye: [-6.2, 6.0, 9.0], at: [1.05, 0, -0.2], fit: 10.4 },
  { eye: [-2.4, 7.8, 8.8], at: [1.8, 0, -0.35], fit: 9.6 },
  { eye: [-4.2, 8.8, 10.6], at: [1.45, 0, -0.35], fit: 11 },
  { eye: [-3.2, 8.2, 9.4], at: [1.75, 0, -1.45], fit: 10.8 },
]

export async function createMachine(canvas, words, font) {
  const { renderer, scene, camera } = stageFor(canvas, { area: 7.5 })
  const flat = (mesh, x, y, z) => { mesh.rotation.x = -Math.PI / 2; mesh.position.set(x, y, z); return mesh }

  /* ---- floor and the coloured light the blocks throw on it ---- */
  const spot = spotTexture(1.6)
  const floor = flat(new Mesh(new PlaneGeometry(34, 26), matte('#2a1a12', { roughness: 1, transparent: true, alphaMap: null, map: spotTexture(0.9) })), 0.6, 0, -0.2)
  floor.receiveShadow = true
  floor.renderOrder = -3 // under everything else that lets light through
  floor.material.dithering = true
  scene.add(floor)
  const glow = (colour, x, z, w, d) => {
    const m = flat(new Mesh(new PlaneGeometry(w, d), new MeshBasicMaterial({ color: colour, map: spot, blending: AdditiveBlending, transparent: true, depthWrite: false, toneMapped: false })), x, 0.006, z)
    m.renderOrder = -2
    scene.add(m)
    return m
  }

  /* ---- the blocks ---- */
  const block = ({ name, colour, ink, x, z, w, d, h, text = 0.4, small, side = 0.18, light }) => {
    const group = new Group(), body = new Mesh(blockGeometry(w, d, h), matte(colour))
    body.castShadow = body.receiveShadow = true
    group.add(body)
    const title = flat(label(name, { height: text, colour: ink, font }), 0, h + 0.002, 0)
    title.position.x = -w / 2 + side + title.userData.width / 2
    title.position.z = small ? -0.13 : 0
    group.add(title)
    const labels = [title]
    if (small) {
      const line = flat(label(small, { height: 0.21, colour: ink, font, weight: 450 }), 0, h + 0.002, 0.25)
      line.position.x = -w / 2 + side + 0.02 + line.userData.width / 2
      group.add(line)
      labels.push(line)
    }
    group.position.set(x, 0, z)
    scene.add(group)
    const shine = light && glow(light, x, z, w * 3.1, d * 3.6)
    return { group, body, labels, shine, base: new Color(colour), drop: new Spring(5, 95, 13), press: new Spring(0, 260, 15), on: new Spring(1, 60, 15) }
  }
  const proxy = block({ name: words.proxy, small: words.proxySmall, colour: COLOUR.white, ink: '#1c1410', x: -3.9, z: STREET, w: 1.75, d: 1.35, h: 0.4, text: 0.36 })
  const origin = block({ name: words.origin, small: words.originSmall, colour: COLOUR.blue, ink: '#fff', x: 0, z: STREET, w: 2.5, d: 1.6, h: 0.56, text: 0.5, light: '#0d3c96' })
  const control = block({ name: words.control, small: words.controlSmall, colour: COLOUR.orange, ink: '#1a0b04', x: 0, z: -1.9, w: 2.5, d: 1.6, h: 0.56, text: 0.5, light: '#7d2405' })
  const data = block({ name: words.data, colour: COLOUR.yellow, ink: '#1a0b04', x: 3.7, z: -2.45, w: 1.7, d: 1.0, h: 0.4, text: 0.36, light: '#5e3c02' })
  const blocks = [origin, control, data, proxy]
  // The agent is planned. It comes down when its part of the text is read and leaves again afterwards.
  const agent = block({ name: words.agent, small: words.agentSmall, colour: COLOUR.white, ink: '#1c1410', x: -0.1, z: -4.35, w: 2.0, d: 1.15, h: 0.42, text: 0.42, light: '#4a3a2e' })
  agent.drop.stiffness = 60

  /* ---- the published files on their tray, and the manifest that says which of them are live ---- */
  const tray = new Group()
  tray.position.set(4.1, 0, STREET)
  const plate = new Mesh(blockGeometry(3.0, 2.3, 0.16, { cut: 0.4 }), matte('#3b302a'))
  plate.castShadow = plate.receiveShadow = true
  tray.add(plate)
  scene.add(tray)
  const COLS = 4, ROWS = 4, COUNT = COLS * ROWS
  const spots = Array.from({ length: COUNT }, (_, i) => [-0.42 + (i % COLS) * 0.5, -0.76 + Math.floor(i / COLS) * 0.5])
  const tiles = new InstancedMesh(blockGeometry(0.4, 0.4, 0.13, { cut: 0.11, bevel: 0.018 }), matte('#fff'), COUNT)
  tiles.castShadow = tiles.receiveShadow = true
  tiles.frustumCulled = false
  tray.add(tiles)
  const paper = new Color(COLOUR.white), fresh = new Color(COLOUR.orange)
  const CHANGED = [5, 10, 3]
  const fall = CHANGED.map(() => new Spring(0, 130, 14)), warm = CHANGED.map(() => new Spring(0, 40, 12))

  const card = new Group()
  card.position.set(-1.02, 0.56, 0.02)
  const face = new Mesh(blockGeometry(0.62, 0.8, 0.09, { cut: 0.16, bevel: 0.018, stand: true }), matte(COLOUR.blue))
  face.castShadow = true
  card.add(face)
  let number = 14
  const digits = [0, 1].map(() => new Group())
  const write = (side, n) => {
    const g = digits[side], sign = side ? -1 : 1
    g.clear()
    const l = label(`#${n}`, { height: 0.26, font })
    l.position.z = 0.047 * sign
    if (side) l.rotation.x = Math.PI // the back is read after the card has turned over
    g.add(l)
  }
  write(0, 14)
  write(1, 15)
  card.add(...digits)
  const lean = new Group()
  lean.rotation.x = -0.35
  lean.add(card)
  tray.add(lean)
  const turn = new Spring(0, 90, 12)

  /* ---- ways on the floor ---- */
  const wire = (path, colour, width = 0.055) => {
    const material = new MeshBasicMaterial({ color: colour, toneMapped: false }), meshes = []
    for (const p of path.parts) {
      const m = new Mesh(new BoxGeometry(p.length + width, 0.012, width), material)
      m.position.set((p.a[0] + p.b[0]) / 2, 0.008, (p.a[1] + p.b[1]) / 2)
      m.rotation.y = p.angle
      scene.add(m)
      meshes.push(m)
    }
    return { material, meshes, full: new Color(colour), off: new Color('#2b1f18') }
  }
  const street = wire(way([[-6, STREET], [3.2, STREET]]), '#33507e', 0.34)
  const begin = flat(new Mesh(new PlaneGeometry(5.3, 0.34), new MeshBasicMaterial({ transparent: true, alphaMap: fadeTexture(), depthWrite: false, toneMapped: false })), -8.6, 0.0155, STREET)
  scene.add(begin)
  const ways = [wire(way(WAYS.sign.parts.slice(1).map((p) => p.a).concat([[0, -1.9]])), '#7a3316'), wire(WAYS.save, '#7a5208'), wire(WAYS.write, '#7a3316')]
  const note = (text, x, z, colour) => { const l = flat(label(text, { height: 0.27, colour, font, weight: 500, lit: false }), 0, 0.012, z); l.position.x = x + l.userData.width / 2; l.material.opacity = 0; scene.add(l); return l }
  const visits = [wire(WAYS.call, '#8d8078'), wire(WAYS.draft, '#8d8078')]
  const drafts = note(words.draft, 5.72, -1.5, '#d9cfc6')
  const reads = note(words.reads, 1.42, STREET + 0.46, '#9dc1ff'), writes = note(words.writes, 4.52, -0.42, '#ffab85')

  /* ---- walls of the two containers ---- */
  const walls = [[0.1, STREET, 3.3, 2.35, '#5c97ff', words.wallOrigin], [1.65, -2.05, 6.5, 2.35, '#ff8a5c', words.wallControl]].map(([x, z, w, d, colour, text]) => {
    const g = new Group(), H = 1.25
    const glass = new MeshBasicMaterial({ color: colour, transparent: true, opacity: 0, depthWrite: false, toneMapped: false, side: 2 })
    const edge = new MeshBasicMaterial({ color: colour, transparent: true, opacity: 0, toneMapped: false })
    for (const [px, pz, len, turned] of [[0, d / 2, w, 0], [0, -d / 2, w, 0], [w / 2, 0, d, 1], [-w / 2, 0, d, 1]]) {
      const pane = new Mesh(new PlaneGeometry(len, H), glass)
      pane.position.set(px, H / 2, pz)
      pane.rotation.y = turned * Math.PI / 2
      g.add(pane)
      for (const y of [0.012, H]) { const bar = new Mesh(new BoxGeometry(turned ? 0.025 : len, 0.025, turned ? len : 0.025), edge); bar.position.set(px, y, pz); g.add(bar) }
    }
    for (const sx of [-1, 1]) for (const sz of [-1, 1]) { const post = new Mesh(new BoxGeometry(0.025, H, 0.025), edge); post.position.set(sx * w / 2, H / 2, sz * d / 2); g.add(post) }
    g.position.set(x, 0, z)
    g.visible = false
    scene.add(g)
    const l = note(text, x - w / 2, z + d / 2 + 0.26, colour)
    return { g, glass, edge, l, up: new Spring(0, 70, 13) }
  })

  /* ---- light that runs along the ways ---- */
  const MAX = 90, dummy = new Object3D()
  const sparks = new InstancedMesh(new BoxGeometry(0.34, 0.05, 0.07), new MeshBasicMaterial({ toneMapped: false }), MAX)
  const halos = new InstancedMesh(new PlaneGeometry(1.5, 0.8).rotateX(-Math.PI / 2), new MeshBasicMaterial({ map: spot, blending: AdditiveBlending, transparent: true, depthWrite: false, toneMapped: false }), MAX)
  for (const m of [sparks, halos]) { m.frustumCulled = false; m.setColorAt(0, new Color()); scene.add(m) }
  const TINT = { visit: '#ffffff', answer: '#8db8ff', sign: '#ff9a70', save: '#ffc53a', write: '#ff7a45', call: '#ff9a70', draft: '#fff1e4' }
  const tint = Object.fromEntries(Object.entries(TINT).map(([k, v]) => [k, new Color(v)])), shade = new Color()
  let runs = []
  const send = (kind, { d = 0, speed = 5.2, then } = {}) => { if (runs.length < MAX) runs.push({ kind, d, speed, then }) }

  // A block gives way a little when something enters it.
  const DOORS = { visit: [[-4.7, proxy], [-1.2, origin]], answer: [[1.2, origin], [-3.1, proxy]], sign: [[-4.7, proxy]] }

  /* ---- state ---- */
  const at = new Spring(0, 42, 13), start = { time: 0, begun: false }
  const parts = Array.from({ length: VIEWS.length }, () => 0)
  const mouse = { x: new Spring(0, 30, 11), y: new Spring(0, 30, 11) }
  const eye = new Vector3(), look = new Vector3(), a = new Vector3()
  let still = false, nextVisit = 1.5, nextSign = 2.6, nextCall = 0, story = { kind: 0, time: 0 }, shape = { w: 1, h: 1 }

  const weigh = (v) => parts.forEach((_, i) => { parts[i] = clamp(1 - Math.abs(v - i)) })

  function publish(dt) {
    // Six seconds: three files are written, the card turns over, the files are the new normal.
    const before = story.time
    story.time += dt
    const passes = (t) => before < t && story.time >= t
    CHANGED.forEach((_, i) => { if (passes(0.3 + i * 0.42)) send('write', { d: 0.4, speed: 5.4, then: () => { fall[i].value = 2.2; fall[i].speed = 0; warm[i].value = warm[i].target = 1 } }) })
    if (passes(0.1)) send('save', { d: 0.4, speed: 4.2 })
    if (passes(3.1)) { turn.target += Math.PI; number += 1 }
    if (passes(3.5)) warm.forEach((w) => { w.target = 0 })
    if (passes(4.2)) write(number % 2, number + 1) // the side that is now hidden gets the next number
    if (story.time > 6.2) story.time = 0
  }

  function paint(target, colour, on) { target.copy(colour); const grey = 0.055 + 0.05 * on; target.lerp(shade.setRGB(grey * 1.12, grey, grey * 0.94), 1 - on) }

  function step(dt, time) {
    let moving = false
    for (let i = 0; i < 2; i++) moving = at.step(dt / 2) || moving
    const v = at.value
    weigh(v)
    const stopped = parts[2], publishing = parts[3], fenced = smooth(3.35, 3.9, v) * (1 - smooth(4.2, 4.6, v)), called = parts[5] > 0.5

    /* blocks */
    blocks.forEach((b, i) => {
      if (!start.begun || start.time > i * 0.13) { b.drop.target = 0; moving = b.drop.step(dt) || moving }
      b.press.target = 0
      moving = b.press.step(dt) || moving
      const off = b === control || b === data ? stopped : 0
      b.on.target = 1 - smooth(0.35, 0.75, off)
      moving = b.on.step(dt) || moving
      const on = clamp(b.on.value)
      const calmer = 1 - 0.55 * smooth(0.5, 1, parts[1]) * (b === control || b === data ? 1 : 0)
      paint(b.body.material.color, b.base, Math.min(on, calmer))
      b.labels.forEach((l) => { l.material.opacity = (0.25 + 0.75 * Math.min(on, calmer)) * clamp(1.6 - b.drop.value) })
      if (b.shine) { b.shine.material.opacity = Math.min(on, calmer) * clamp(1 - b.drop.value * 0.6); b.shine.visible = b.shine.material.opacity > 0.01 }
      b.group.position.y = b.drop.value - b.press.value * 0.09 - (1 - on) * (b === control ? 0.3 : 0.2)
      b.group.visible = b.drop.value < 4.9
    })
    start.time += dt
    if (!still) agent.drop.target = called ? 0 : 5
    moving = agent.drop.step(dt) || moving
    agent.press.target = 0
    moving = agent.press.step(dt) || moving
    const there = clamp(1 - agent.drop.value / 2)
    agent.group.visible = agent.drop.value < 4.9
    agent.group.position.y = Math.max(0, agent.drop.value) - agent.press.value * 0.09
    agent.labels.forEach((l) => { l.material.opacity = clamp(1.6 - agent.drop.value) })
    agent.shine.material.opacity = there
    agent.shine.visible = there > 0.01
    visits.forEach((w) => { w.material.color.copy(w.off).lerp(w.full, there); w.meshes.forEach((m) => { m.visible = there > 0.01 }) })
    drafts.material.opacity = there

    /* files */
    turn.step(dt)
    card.rotation.x = -turn.value
    spots.forEach(([x, z], i) => {
      const c = CHANGED.indexOf(i)
      let y = 0.16
      if (c >= 0) { fall[c].target = called ? 0.55 : 0; if (!publishing) warm[c].target = called ? 1 : 0; moving = fall[c].step(dt) || moving; moving = warm[c].step(dt) || moving; y += Math.max(0, fall[c].value) }
      dummy.position.set(x + 0.32, y, z)
      dummy.rotation.set(0, 0, 0)
      dummy.scale.setScalar(1)
      dummy.updateMatrix()
      tiles.setMatrixAt(i, dummy.matrix)
      tiles.setColorAt(i, c >= 0 ? shade.copy(paper).lerp(fresh, clamp(warm[c].value)) : paper)
    })
    tiles.instanceMatrix.needsUpdate = tiles.instanceColor.needsUpdate = true

    /* ways, words on the floor, walls */
    const controlOn = clamp(control.on.value)
    ways.forEach((w) => w.material.color.copy(w.off).lerp(w.full, controlOn * (1 - 0.5 * parts[1])))
    begin.material.color.copy(street.material.color.copy(street.off).lerp(street.full, 0.34))
    reads.material.opacity = Math.max(parts[1], smooth(3.4, 4, v))
    writes.material.opacity = Math.max(parts[3], smooth(3.4, 4, v))
    for (const w of walls) {
      w.up.target = fenced > 0.5 ? 1 : 0
      moving = w.up.step(dt) || moving
      const up = Math.max(0, w.up.value)
      w.g.visible = up > 0.01
      w.g.scale.y = Math.max(0.01, up)
      w.glass.opacity = 0.07 * clamp(up)
      w.edge.opacity = 0.85 * clamp(up)
      w.l.material.opacity = clamp(up)
    }

    /* requests */
    if (!still) {
      if (time > nextVisit) { send('visit', { speed: 6 }); nextVisit = time + mix(0.62, 0.36, parts[1]) * (0.7 + Math.random() * 0.6) }
      if (time > nextSign && controlOn > 0.9 && parts[1] < 0.4) { send('sign', { speed: 5.2, then: () => { control.press.speed += 5; send('save', { d: 0.4 }) } }); nextSign = time + 3.4 }
      if (called && agent.drop.value < 0.1 && time > nextCall) {
        send('call', { speed: 3, then: () => { agent.press.speed += 5; send('draft', { speed: 5, then: () => { fall.forEach((f) => { f.speed += 1.6 }) } }) } })
        nextCall = time + 3.6
      }
      if (publishing > 0.6) publish(dt)
      else if (story.time) { if (story.time > 0.3 && story.time < 3.1) { turn.target += Math.PI; number += 1; const n = number; setTimeout(() => write(n % 2, n + 1), 900) } warm.forEach((w) => { w.target = 0 }); story.time = 0 }
    }
    const lights = []
    runs = runs.filter((r) => {
      const path = WAYS[r.kind], from = path.at(r.d)[0]
      r.d += r.speed * dt
      const [x, z, angle] = path.at(r.d)
      for (const [door, b] of DOORS[r.kind] || []) if ((from - door) * (x - door) <= 0 && from !== x) b.press.speed += b === origin ? 2.6 : 1.8
      const own = r.kind !== 'visit' && r.kind !== 'answer'
      if (own && r.kind !== 'write' && controlOn < 0.5) return false
      if (r.d >= path.length) {
        if (r.kind === 'visit') setTimeout(() => send('answer', { speed: 6.6 }), 60)
        r.then?.()
        return false
      }
      const edge = own && r.kind !== 'sign' ? 1 : smooth(-10.6, -7.6, x)
      lights.push([x, z, angle, tint[r.kind], edge * (own ? 1 : 0.92)])
      return true
    })
    lights.forEach(([x, z, angle, colour, strength], i) => {
      dummy.position.set(x, 0.05, z)
      dummy.rotation.set(0, angle, 0)
      dummy.scale.setScalar(Math.max(0.001, strength))
      dummy.updateMatrix()
      sparks.setMatrixAt(i, dummy.matrix)
      sparks.setColorAt(i, colour)
      dummy.position.y = 0.022
      dummy.updateMatrix()
      halos.setMatrixAt(i, dummy.matrix)
      halos.setColorAt(i, shade.copy(colour).multiplyScalar(0.42 * strength))
    })
    sparks.count = halos.count = lights.length
    for (const m of [sparks, halos]) { m.instanceMatrix.needsUpdate = true; m.instanceColor.needsUpdate = true }

    /* camera */
    moving = mouse.x.step(dt) || moving
    moving = mouse.y.step(dt) || moving
    aim(v)
    return moving || !still
  }

  function aim(v) {
    const i = Math.min(VIEWS.length - 2, Math.floor(clamp(v, 0, VIEWS.length - 1))), t = smooth(0, 1, v - i)
    const from = VIEWS[i], to = VIEWS[i + 1]
    eye.set(...from.eye).lerp(a.set(...to.eye), t)
    look.set(...from.at).lerp(a.set(...to.at), t)
    const upright = shape.w < shape.h
    // The width of the picture decides how far away the camera stands.
    const room = upright ? 1 : 0.6, fit = mix(from.fit, to.fit, t) * (upright ? 0.96 : 1)
    const angle = 2 * Math.atan(Math.tan(camera.fov * Math.PI / 360) * camera.aspect)
    const distance = Math.max(fit / room / 2 / Math.tan(angle / 2), upright ? 0 : fit * 1.15)
    a.copy(eye).sub(look).normalize()
    const swing = mouse.x.value * 0.07, x = a.x * Math.cos(swing) - a.z * Math.sin(swing)
    a.set(x, a.y - mouse.y.value * 0.04, a.x * Math.sin(swing) + a.z * Math.cos(swing)).normalize()
    camera.position.copy(look).addScaledVector(a, distance)
    camera.lookAt(look)
    // The picture keeps to the side the text leaves free; the camera itself does not turn. On a phone it
    // stands under the headline first and moves above the text of the parts.
    const { w, h } = shape
    if (upright) camera.setViewOffset(w, h, 0, h * mix(-0.25, 0.17, smooth(0.15, 1, v)), w, h)
    else camera.setViewOffset(w, h, -w * 0.19, -h * 0.02, w, h)
  }

  function resize(w, h) { shape = { w, h }; aim(at.value) }

  addEventListener('pointermove', (e) => { if (e.pointerType === 'mouse' && !still) { mouse.x.target = e.clientX / innerWidth * 2 - 1; mouse.y.target = e.clientY / innerHeight * 2 - 1 } }, { passive: true })
  camera.aspect = canvas.clientWidth / canvas.clientHeight || 1
  resize(canvas.clientWidth || 1, canvas.clientHeight || 1)
  camera.updateProjectionMatrix()
  aim(0)
  await renderer.compileAsync(scene, camera)
  start.begun = true

  const picture = loop({ canvas, renderer, scene, camera, step, resize })
  /** Without motion the picture still follows the text, but nothing runs or swings. */
  const settle = () => {
    blocks.forEach((b) => { b.drop.jump(0); b.press.jump(0) })
    runs = [-9, -6.4, -2.4, 1.9].map((x, i) => ({ kind: i % 2 ? 'answer' : 'visit', d: i % 2 ? 3.25 - x : x + 11, speed: 0 }))
    at.jump()
    const stopped = clamp(1 - Math.abs(at.value - 2)) > 0.55
    ;[control, data].forEach((b) => b.on.jump(stopped ? 0 : 1))
    walls.forEach((w) => w.up.jump(at.value > 3.6 && at.value < 4.4 ? 1 : 0))
    agent.drop.jump(at.value > 4.5 ? 0 : 5)
    agent.press.jump(0)
    fall.forEach((f) => f.jump(at.value > 4.5 ? 0.55 : 0))
    warm.forEach((w) => w.jump(at.value > 4.5 ? 1 : 0))
    for (const s of [mouse.x, mouse.y]) s.jump(0)
    picture.wake()
  }
  return {
    scroll(v) { at.target = clamp(v, 0, VIEWS.length - 1); if (still) { at.target = Math.round(at.target); settle() } else picture.wake() },
    still(off) { still = off; if (off) settle(); else { runs = []; picture.wake() } },
  }
}
