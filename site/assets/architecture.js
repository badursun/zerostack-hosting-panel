// The architecture page: the machine at the top, the wall in the security section and the two switches.
import { all, calm, one, onMotion, root, story } from './common.js'

const FONT = 'Geologica, sans-serif', MONO = '"JetBrains Mono", monospace'

/* ---- the machine ---- */
const canvas = one('[data-stage] canvas')
Promise.all([import('./machine.js'), document.fonts.load('600 40px Geologica').catch(() => {})]).then(async ([{ createMachine }]) => {
  const machine = await createMachine(canvas, JSON.parse(canvas.dataset.words), FONT)
  canvas.addEventListener('webglcontextlost', () => root.classList.add('no-3d'))
  onMotion.push((off) => machine.still(off))
  if (calm()) machine.still(true)
  canvas.classList.add('is-ready')
  story((at) => machine.scroll(at))
}).catch((err) => { console.warn('ZeroStack: no 3D picture', err); root.classList.add('no-3d') })

/* ---- the wall: the answer appears when the attempt arrives ---- */
const area = one('[data-wall]'), list = one('[data-tabs="attempt"]'), field = one('canvas', area)
const attempts = JSON.parse(field.dataset.attempts), panels = all('[role=tabpanel]', area)
let wall = null, asked = false, current = 0, turn = 0
const arrived = (index, last, tag) => {
  if (tag !== turn) return // an older one that was still in the air
  const panel = panels[current]
  panel.style.setProperty('--hits', index + 1)
  all('.tries b', panel).forEach((b, i) => b.classList.toggle('is-in', i <= index))
  if (last) panel.classList.add('is-hit')
}
function attack(index) {
  current = index
  const tag = ++turn, last = (attempts[index].count || 1) - 1
  panels.forEach((p) => { p.classList.remove('is-hit'); all('.tries b', p).forEach((b) => b.classList.remove('is-in')) })
  if (wall) {
    wall.throw({ ...attempts[index], tag })
    // A slow machine must not hide the answer for long.
    setTimeout(() => arrived(last, true, tag), 2400 + last * 300)
  } else if (asked === 'failed') arrived(last, true, tag)
}
list.addEventListener('chosen', (e) => attack(e.detail))
one('[data-again]').addEventListener('click', () => attack(current))
async function build() {
  if (asked) return
  asked = true
  try {
    const [{ createWall }] = await Promise.all([import('./wall.js'), document.fonts.load('500 40px "JetBrains Mono"').catch(() => {})])
    const made = await createWall(field, { font: MONO, onHit: arrived })
    made.still(calm())
    onMotion.push((off) => { made.still(off); if (off) attack(current) })
    field.classList.add('is-ready')
    wall = made
  } catch (err) {
    console.warn('ZeroStack: no 3D wall', err)
    asked = 'failed'
    area.classList.add('no-wall')
  }
  if (seen) attack(current)
}
let seen = false
new IntersectionObserver(([e], self) => { if (e.isIntersecting) { self.disconnect(); build() } }, { rootMargin: '900px 0px' }).observe(area)
new IntersectionObserver(([e], self) => { if (e.isIntersecting) { self.disconnect(); seen = true; if (asked) attack(current) } }, { threshold: 0.35 }).observe(field)

/* ---- a good and a bad update ---- */
all('[data-choice]').forEach((group) => {
  const target = document.getElementById(group.dataset.choice), buttons = all('button', group)
  buttons.forEach((b) => b.addEventListener('click', () => {
    buttons.forEach((x) => x.setAttribute('aria-pressed', x === b))
    target.dataset.outcome = b.value
    // The steps run again from the start.
    target.classList.remove('is-live')
    void target.offsetWidth
    target.classList.add('is-live')
  }))
})
