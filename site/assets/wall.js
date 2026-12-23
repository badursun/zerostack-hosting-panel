// The wall in the security section: every attempt is a block that flies against it and falls down.
import { Color, Group, InstancedMesh, Mesh, Object3D, PlaneGeometry } from './three.js'
import { COLOUR, Spring, blockGeometry, clamp, label, loop, matte, smooth, spotTexture, stageFor } from './blocks.js'

const COLS = 9, ROWS = 6, W = 1.02, H = 0.56, THICK = 0.36
const FLIGHT = 11 // units per second

export async function createWall(canvas, { font, onHit }) {
  const { renderer, scene, camera, key } = stageFor(canvas, { fov: 27, sun: [-5, 8, 7], area: 6.5 })
  key.target.position.set(0.5, 0, 0)

  const floor = new Mesh(new PlaneGeometry(19, 13).rotateX(-Math.PI / 2), matte('#2a1a12', { roughness: 1, transparent: true, dithering: true, map: spotTexture(1.1) }))
  floor.position.set(-0.4, 0, 0.6)
  floor.renderOrder = -1
  floor.receiveShadow = true
  scene.add(floor)

  // Inside this group x runs along the wall and z points at the attacker.
  const place = new Group()
  place.rotation.y = -Math.PI * 0.3
  place.position.set(1.5, 0, -0.7)
  scene.add(place)

  const wall = new InstancedMesh(blockGeometry(W - 0.03, H - 0.03, THICK, { cut: 0.17, bevel: 0.025, stand: true }), matte('#fff', { roughness: 0.55 }), COLS * ROWS)
  wall.castShadow = wall.receiveShadow = true
  wall.frustumCulled = false
  place.add(wall)
  const bricks = Array.from({ length: COLS * ROWS }, (_, i) => {
    const c = i % COLS, r = Math.floor(i / COLS)
    return {
      x: (c - (COLS - 1) / 2) * W, y: H / 2 + r * H, c, r, tone: ((i * 7919) % 11) / 11,
      push: new Spring(0, 150, 9), side: new Spring(0, 70, 12), heat: 0, wait: -1, blow: 0, flip: -1,
    }
  })
  const tones = { blue: new Color(COLOUR.blue), orange: new Color(COLOUR.orange) }, hot = new Color()
  let from = tones.blue, to = tones.blue

  const chips = []
  const shade = new Color(), dummy = new Object3D()
  let still = false, queue = [], alive = false

  function chip({ text, grow }) {
    const word = label(text, { height: 0.36, font, weight: 600, colour: '#1a0f09', max: 2048 })
    const length = word.userData.width + 0.5, group = new Group()
    const body = new Mesh(blockGeometry(length, 0.66, 0.34, { cut: 0.17, bevel: 0.025, stand: true }), matte('#fff6ee'))
    body.castShadow = body.receiveShadow = true
    word.position.set(-0.04, 0, 0.172)
    group.add(body, word)
    group.rotation.y = Math.PI / 2
    group.position.set(-0.4, 1.55, 8.4 + length / 2)
    place.add(group)
    return { group, length, grow, state: 'fly', age: 0, v: [0, 0, -FLIGHT], spin: [0, 0] }
  }
  const remove = (c) => {
    c.group.removeFromParent()
    c.group.traverse((o) => { o.geometry?.dispose(); o.material?.map?.dispose(); o.material?.dispose() })
  }

  function hit(c, last) {
    const x = c.group.position.x, y = c.group.position.y, force = last ? 1 : 0.4
    for (const b of bricks) {
      const far = Math.hypot(b.x - x, b.y - y)
      b.wait = far / 13
      b.blow = 9.5 * force * Math.exp(-far * 0.62)
    }
    c.state = 'fall'
    c.age = 0
    const throwBack = c.grow ? 1.5 : 2.6 + Math.random()
    c.v = [(Math.random() - 0.5) * 1.6, 2 + Math.random(), throwBack]
    c.group.rotation.x = 0
    c.spin = [(Math.random() - 0.5) * 0.9, 0.8 + Math.random() * 1.2] // sideways, over its end
  }

  function step(dt) {
    let moving = false
    for (const q of queue) q.wait -= dt
    while (queue.length && queue[0].wait <= 0) { const q = queue.shift(); chips.push(Object.assign(chip(q), { index: q.index, last: !queue.length, tag: q.tag })) }
    moving = queue.length > 0

    for (const c of [...chips]) {
      if (c.state === 'lie') continue // the last one stays until the next attempt
      const p = c.group.position
      moving = true
      c.age += dt
      if (c.state === 'fly') {
        p.z += c.v[2] * dt
        const end = THICK / 2 + c.length / 2 * c.group.scale.x
        if (c.grow) { const s = 0.62 + smooth(8, 0.6, p.z) * 0.75; c.group.scale.setScalar(s); c.group.rotation.x = Math.sin(c.age * 46) * 0.03 * s }
        if (p.z <= end) { p.z = end; hit(c, c.last); onHit(c.index, c.last, c.tag) }
      } else {
        c.v[1] -= 13 * dt
        p.x += c.v[0] * dt; p.y += c.v[1] * dt; p.z += c.v[2] * dt
        c.group.rotation.y += c.spin[0] * dt; c.group.rotation.z += c.spin[1] * dt
        // It lands on its lowest corner and then falls flat.
        const lean = c.group.rotation.z, size = c.group.scale.x
        const low = (Math.abs(Math.sin(lean)) * c.length / 2 + Math.abs(Math.cos(lean)) * 0.33) * size
        if (p.y < low) {
          p.y = low
          if (c.v[1] < 0) { c.v[1] *= -0.32; c.v[0] *= 0.6; c.v[2] *= 0.6; c.spin[1] *= 0.5 }
          c.spin[1] -= Math.sin(2 * lean) * 26 * dt
          const drag = Math.exp(-dt * 5)
          c.spin = c.spin.map((s) => s * drag)
          c.v[0] *= drag
          c.v[2] *= drag
          if (c.last && c.age > 1 && Math.abs(c.spin[1]) < 0.12 && Math.abs(Math.sin(2 * lean)) < 0.02) c.state = 'lie'
        }
        if (c.last) continue
        const gone = smooth(1.0, 1.45, c.age)
        c.group.scale.setScalar(Math.max(0.001, (c.grow ? 1.37 : 1) * (1 - gone)))
        if (gone >= 1) { remove(c); chips.splice(chips.indexOf(c), 1) }
      }
    }

    hot.copy(to).lerp(shade.set('#fff'), 0.14).multiplyScalar(2)
    bricks.forEach((b, i) => {
      if (b.wait >= 0) { b.wait -= dt; if (b.wait < 0) { b.push.speed -= b.blow; b.heat = Math.min(1, b.blow / 6); b.wait = -1 } else moving = true }
      if (b.flip >= 0) { b.flip -= dt; if (b.flip < 0) { b.side.target = 1; b.flip = -1 } else moving = true }
      for (let k = 0; k < 2; k++) moving = b.push.step(dt / 2) || moving
      moving = b.side.step(dt) || moving
      if (b.heat > 0.002) { b.heat *= Math.exp(-dt * 5); moving = true } else b.heat = 0
      dummy.position.set(b.x, b.y, b.push.value)
      dummy.rotation.set(b.push.value * 0.25, b.side.value * Math.PI, 0)
      dummy.updateMatrix()
      wall.setMatrixAt(i, dummy.matrix)
      shade.copy(from).lerp(to, smooth(0.3, 0.7, b.side.value)).multiplyScalar(0.8 + b.tone * 0.3).lerp(hot, b.heat * 0.8)
      wall.setColorAt(i, shade)
    })
    wall.instanceMatrix.needsUpdate = wall.instanceColor.needsUpdate = true
    return moving
  }

  function paint(tone, at = 0) {
    if (to === tones[tone]) return
    from = to
    to = tones[tone]
    for (const b of bricks) { b.side.jump(0); b.flip = still ? -1 : at + (b.c + b.r) * 0.028; if (still) from = to }
  }

  function resize(w, h) {
    const wide = w / h
    // Enough distance to see the wall and the way to it.
    const distance = Math.max(12.5, 21 / Math.max(0.9, wide))
    camera.position.set(-0.35 * distance / 3.2, 0.3 * distance, 0.93 * distance)
    camera.lookAt(-0.1, 1.05, 0)
  }
  camera.aspect = canvas.clientWidth / canvas.clientHeight || 1
  resize(canvas.clientWidth || 1, canvas.clientHeight || 1)
  camera.updateProjectionMatrix()
  await renderer.compileAsync(scene, camera)
  const picture = loop({ canvas, renderer, scene, camera, step, resize })
  alive = true

  const empty = () => { queue = []; chips.splice(0).forEach(remove) }
  return {
    /** Throws `count` blocks one after the other. `tag` comes back with every hit. */
    throw({ text, tone, count = 1, grow, tag }) {
      if (!alive) return
      empty()
      paint(tone)
      if (still) {
        const c = chip({ text })
        c.group.position.set(-0.4, 0.34, THICK / 2 + c.length / 2 + 0.3)
        chips.push(c)
        bricks.forEach((b) => { b.push.jump(0); b.heat = 0 })
        c.state = 'fly'; c.v = [0, 0, 0]
        step(0)
        chips.splice(0)
        place.add(c.group)
        this.rest?.()
        this.rest = () => { remove(c); this.rest = null }
        picture.wake()
        return onHit(count - 1, true, tag)
      }
      this.rest?.()
      queue = Array.from({ length: count }, (_, i) => ({ text, grow, tag, index: i, wait: 0.12 + i * 0.26 }))
      picture.wake()
    },
    still(off) { still = off; if (off) empty(); picture.wake() },
  }
}
