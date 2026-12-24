// The room that is dark until somebody asks: one example request from the words to the published release.
import { all, calm, one } from './common.js'

const room = one('[data-room]')
const line = one('[role=status]', room), says = JSON.parse(line.dataset.says)
const asks = all('[data-ask]', room), jobs = all('[data-job]', room), way = all('.way li', room)
const [publish, discard, back] = ['publish', 'discard', 'back'].map((k) => one(`[data-${k}]`, room))
const view = one('.view', room), numbers = all('[data-number]', room)
let timers = []

/** state: idle, working, ready, done. step: how many of the five steps are behind us. */
function show(state, step, text = state) {
  room.dataset.state = state
  for (let i = 1; i <= 5; i++) room.classList.toggle(`s${i}`, step >= i)
  way.forEach((li, i) => li.classList.toggle('is-now', state !== 'idle' && step === i + 1))
  room.classList.toggle('awake', state === 'working' || state === 'ready')
  numbers.forEach((n) => { n.textContent = state === 'done' ? '#15' : '#14' })
  if (line.textContent !== says[text]) line.textContent = says[text]
  for (const [b, on] of [[publish, state === 'ready'], [discard, state === 'ready'], [back, state === 'done']]) b.hidden = !on
}
const stop = () => { timers.forEach(clearTimeout); timers = [] }
const later = (ms, f) => timers.push(setTimeout(f, calm() ? 0 : ms))

function ask(index) {
  stop()
  // A new request starts from the page as it is now, without the old draft being taken back in between.
  room.classList.add('at-once')
  const lit = room.classList.contains('awake')
  room.classList.remove('after')
  show('idle', 0)
  if (lit) room.classList.add('awake') // the light is on already
  asks.forEach((b, i) => b.setAttribute('aria-pressed', i === index))
  jobs.forEach((j, i) => j.classList.toggle('is-on', i === index))
  all('[data-texts]', room).forEach((s) => { s.textContent = JSON.parse(s.dataset.texts)[index] })
  room.getBoundingClientRect()
  room.classList.remove('at-once')
  show('working', 1)
  later(900, () => show('working', 2))
  later(2000, () => show('working', 3))
  later(3500, () => show('working', 4))
  later(4600, () => show('ready', 4))
  // On a small screen the answer stands under the requests; the buttons at its end have to be seen.
  if (view.getBoundingClientRect().bottom > innerHeight) view.scrollIntoView({ block: 'nearest', behavior: calm() ? 'auto' : 'smooth' })
}
function end(state, step, text, next) {
  stop()
  room.classList.add('after')
  show(state, step, text)
  asks.forEach((b) => b.setAttribute('aria-pressed', false))
  next?.focus({ preventScroll: true })
}

asks.forEach((b, i) => b.addEventListener('click', () => ask(i)))
publish.addEventListener('click', () => end('done', 5, 'done', back))
discard.addEventListener('click', () => end('idle', 0, 'thrown', asks[0]))
back.addEventListener('click', () => end('idle', 0, 'back', asks[0]))

room.classList.add('at-once')
show('idle', 0)
requestAnimationFrame(() => requestAnimationFrame(() => room.classList.remove('at-once')))
