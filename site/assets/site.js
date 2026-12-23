// The first page: the blocks, the terminal and the switch.
import { all, calm, one, onMotion, root, story } from './common.js'
import './demand.js'
import { createStack } from './stack.js'

/* ---- the blocks ---- */
const canvas = one('[data-stage] canvas')
let stack = null
document.fonts.load('600 40px Geologica').catch(() => {}).then(async () => {
  try {
    stack = await createStack(canvas, JSON.parse(canvas.dataset.slabs), 'Geologica, sans-serif')
  } catch (err) { console.warn('ZeroStack: no 3D picture', err) }
  if (!stack) return root.classList.add('no-3d')
  canvas.addEventListener('webglcontextlost', () => root.classList.add('no-3d'))
  one('[data-again]').addEventListener('click', () => stack.again())
  onMotion.push((off) => stack.still(off))
  stack.still(calm())
  canvas.classList.add('is-ready')
  story((at) => stack.scroll(at))
})

// The terminal is written once; it does not start again after every scroll.
one('.install-term').addEventListener('demo-start', (e) => e.target.classList.add('was-live'))

/* ---- the switch: the panel stops, the requests go on ---- */
const alive = one('[data-alive]')
if (alive) {
  const toggle = one('[role=switch]', alive), state = one('.switch-state', alive), rows = one('ul', alive)
  toggle.addEventListener('click', () => {
    const on = toggle.getAttribute('aria-checked') !== 'true'
    toggle.setAttribute('aria-checked', on)
    state.textContent = on ? state.dataset.on : state.dataset.off
  })
  let timer = 0
  const next = () => {
    if (calm() || document.hidden) return
    const row = rows.lastElementChild
    row.remove()
    rows.prepend(row)
    all('li', rows).forEach((li, i) => li.animate([{ transform: 'translateY(-100%)', opacity: i ? 1 : 0 }, { transform: 'none', opacity: 1 }], { duration: 480, easing: 'cubic-bezier(.16,1,.3,1)' }))
  }
  const card = alive.closest('[data-live]')
  card.addEventListener('demo-start', () => { clearInterval(timer); timer = setInterval(next, 1100) })
  card.addEventListener('demo-stop', () => clearInterval(timer))
}
