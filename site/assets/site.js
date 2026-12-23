import { createStack } from './stack.js'

const root = document.documentElement
const all = (s, el = document) => [...el.querySelectorAll(s)]
const one = (s, el = document) => el.querySelector(s)
const reduce = matchMedia('(prefers-reduced-motion: reduce)')

/* ---- motion on or off: the system's wish first, then the button in the footer ---- */
const calm = () => reduce.matches || root.dataset.motion === 'off'
const onMotion = []
const motionButton = one('[data-motion-button]')
function showMotion() {
  const off = calm()
  root.classList.toggle('calm', off)
  one('span', motionButton).textContent = off ? motionButton.dataset.play : motionButton.dataset.pause
  motionButton.classList.toggle('is-off', off)
  motionButton.hidden = reduce.matches
  onMotion.forEach((f) => f(off))
}
motionButton.addEventListener('click', () => {
  if (root.dataset.motion === 'off') delete root.dataset.motion
  else root.dataset.motion = 'off'
  try { localStorage.setItem('zs-motion', root.dataset.motion || 'on') } catch { /* private window */ }
  showMotion()
})
reduce.addEventListener('change', showMotion)

/* ---- the blocks ---- */
const stage = one('[data-stage]'), canvas = one('canvas', stage)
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
  follow()
})

/* ---- one scroll listener, one frame ---- */
const parts = all('[data-part]'), nav = one('[data-nav]')
let waiting = false
function follow() {
  waiting = false
  const height = innerHeight, box = stage.getBoundingClientRect()
  nav.classList.toggle('is-solid', scrollY > 60)
  if (box.bottom < 0) return
  let at = 0
  for (const p of parts) {
    const b = p.getBoundingClientRect()
    const seen = Math.min(1, Math.max(0, (height * 0.92 - b.top) / (height * 0.72)))
    at += seen
    p.style.setProperty('--seen', seen.toFixed(3))
  }
  // On a phone the text passes under the picture, so it leaves before it reaches the blocks.
  const top = innerWidth < height ? height * 0.47 : -height
  parts.forEach((p, i) => p.classList.toggle('is-now', Math.round(at) === i + 1 && (i === parts.length - 1 || p.firstElementChild.getBoundingClientRect().top > top)))
  stage.style.setProperty('--hero', Math.min(1, at * 1.6).toFixed(3))
  stack?.scroll(at)
}
const ask = () => { if (!waiting) { waiting = true; requestAnimationFrame(follow) } }
addEventListener('scroll', ask, { passive: true })
addEventListener('resize', ask, { passive: true })

/* ---- things that rise into view once, and demos that only run while seen ---- */
const rise = new IntersectionObserver((entries) => entries.forEach((e) => {
  if (e.isIntersecting) { e.target.classList.add('is-in'); rise.unobserve(e.target) }
}), { rootMargin: '0px 0px -12% 0px' })
all('[data-rise], .card').forEach((el) => rise.observe(el))
const live = new IntersectionObserver((entries) => entries.forEach((e) => {
  e.target.classList.toggle('is-live', e.isIntersecting)
  e.target.dispatchEvent(new Event(e.isIntersecting ? 'demo-start' : 'demo-stop'))
}), { threshold: 0.3 })
all('[data-live]').forEach((el) => live.observe(el))
// The terminal is written once; it does not start again after every scroll.
one('.install-term').addEventListener('demo-start', (e) => e.target.classList.add('was-live'))

/* ---- tabs: arrow keys, Home, End; the pictures of the panel also change by themselves ---- */
function select(list, index, focus) {
  all('[role=tab]', list).forEach((tab, i) => {
    const on = i === index, panel = document.getElementById(tab.getAttribute('aria-controls'))
    tab.setAttribute('aria-selected', on)
    tab.tabIndex = on ? 0 : -1
    panel.classList.toggle('is-on', on)
    panel.inert = !on
    if (on && focus) tab.focus({ preventScroll: true })
    if (on && list.scrollWidth > list.clientWidth) list.scrollTo({ left: tab.offsetLeft - 24, behavior: calm() ? 'auto' : 'smooth' })
  })
}
all('[data-tabs]').forEach((list) => {
  const items = all('[role=tab]', list)
  const now = () => items.findIndex((t) => t.getAttribute('aria-selected') === 'true')
  const byHand = () => list.classList.remove('dwell')
  items.forEach((tab, i) => tab.addEventListener('click', () => { byHand(); select(list, i) }))
  list.addEventListener('keydown', (e) => {
    const to = { ArrowRight: now() + 1, ArrowDown: now() + 1, ArrowLeft: now() - 1, ArrowUp: now() - 1, Home: 0, End: items.length - 1 }[e.key]
    if (to === undefined) return
    e.preventDefault()
    byHand()
    select(list, (to + items.length) % items.length, true)
  })
  select(list, 0)
  if (!list.classList.contains('dwell')) return
  const area = list.parentElement
  live.observe(area)
  area.addEventListener('animationend', (e) => { if (e.animationName === 'dwell' && list.classList.contains('dwell')) select(list, (now() + 1) % items.length) })
})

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

/* ---- copy a command ---- */
all('[data-copy]').forEach((b) => {
  const text = one('span', b), before = text.textContent
  let timer = 0
  b.addEventListener('click', async () => {
    try { await navigator.clipboard.writeText(b.dataset.copy) } catch {
      getSelection().selectAllChildren(b.previousElementSibling)
      return
    }
    text.textContent = b.dataset.done
    b.classList.add('is-done')
    clearTimeout(timer)
    timer = setTimeout(() => { text.textContent = before; b.classList.remove('is-done') }, 2000)
  })
})

all('.menu a').forEach((a) => a.addEventListener('click', () => a.closest('[popover]').hidePopover()))
showMotion()
follow()
