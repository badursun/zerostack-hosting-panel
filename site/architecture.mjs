// The architecture page. Words come from site/locales, the answers of the program from site/answers.json
// (recorded by site/record.py) and the container settings from the Compose file of the installer.
import { nextTag } from './demand.mjs'
import { escape, inline } from './readme.mjs'
import { REPO, button, icon, link, panelOf, shell, tabs } from './shell.mjs'

const VISITS = ['first', 'again', 'hashed', 'old', 'alone']
const ATTEMPTS = ['climb', 'secret', 'write', 'stranger', 'zipslip', 'bomb', 'foreign', 'guess']
const SHOWN = ['location', 'allow', 'content-encoding', 'content-length', 'cache-control', 'etag', 'retry-after']
// What is written on the blocks that fly against the wall, and the colour of the part that stops them.
const BLOCKS = {
  climb: { tone: 'blue' }, secret: { tone: 'blue' }, write: { tone: 'blue' }, stranger: { tone: 'blue' },
  zipslip: { tone: 'orange', text: '../../evil.html' }, bomb: { tone: 'orange', text: 'big.zip', grow: true },
  foreign: { tone: 'orange', text: 'Origin: evil.example' }, guess: { tone: 'orange', text: '••••••••', count: 6 },
}

/** The answer of the program as it was recorded; only the headers that matter here. */
const answer = (a, more = '') => {
  const refused = a.status >= 400, telling = ['allow', 'retry-after'].filter((h) => h in a.headers)
  const shown = !refused ? SHOWN : telling.length || a.error ? telling : ['cache-control']
  const lines = shown.filter((h) => h in a.headers).map((h) => `<li><span>${h}:</span> ${escape(a.headers[h])}</li>`)
  if (a.error) lines.push(`<li class="json">${escape(JSON.stringify({ error: a.error }))}</li>`)
  return `<div class="answer"><p class="asked"><code>${escape(a.request)}</code><code>${escape(a.host)}</code></p>
    <p class="status s-${String(a.status)[0]}"><b>${a.status}</b> <span>${escape(a.reason)}</span></p><ul class="headers">${lines.join('')}</ul>${more}</div>`
}

export function architecture(site) {
  const { t, lang, version, files, base, languages, answers, lines } = site
  const a = t.architecture, home = `${base}${languages.find((l) => l.code === lang).dir}`
  const n = (x) => new Intl.NumberFormat(lang).format(x)
  const [page, css] = answers.sizes
  const words = escape(JSON.stringify(a.scene))
  const attempts = escape(JSON.stringify(ATTEMPTS.map((k) => ({ text: answers.answers[k].request, ...BLOCKS[k] }))))
  const fill = (s, values) => s.replace(/\{(\w+)\}/g, (all, k) => values[k] ?? all)

  const visit = (key, i) => {
    const v = a.request.visits[key], got = answers.answers[key], sent = got.status === 200 ? Number(got.headers['content-length']) : 0
    const plain = key === 'hashed' ? css.plain : page.plain
    const steps = v.steps.map((s, k) => ({ name: a.request.steps[k], text: s })).filter((s) => s.text)
    const weight = key === 'old' ? '' : `<div class="weight" style="--part:${(sent / plain).toFixed(3)}"><p>${escape(fill(a.request.sent, { sent: n(sent), plain: n(plain) }))}</p><i><u></u></i></div>`
    return panelOf('visit', i, v.name, `<ol class="steps">${steps.map((s, k) => `<li style="--i:${k}"${k === steps.length - 1 ? ' class="last"' : ''}><b>${escape(s.name)}</b><span>${inline(s.text)}</span></li>`).join('')}</ol>
      <div class="reply" style="--i:${steps.length}">${answer(got, weight)}<p>${escape(fill(v.result, { sent: n(sent), plain: n(plain) }))}</p></div>`, 'visit')
  }
  const attempt = (key, i) => {
    const v = a.security.attempts[key], got = answers.answers[key]
    const tries = got.before ? `<p class="tries" aria-label="${escape(a.security.tries)}">${[...got.before, got.status].map((s) => `<b${s === got.status ? ' class="stop"' : ''}>${s}</b>`).join('')}</p>` : ''
    return panelOf('attempt', i, v.name, `<div class="stopped"><p class="by">${escape(a.security.by)} <b class="b-${BLOCKS[key].tone}">${escape(v.by)}</b></p>${tries}<p>${escape(v.text)}</p></div>${answer(got)}`, 'attempt')
  }
  const bars = (row) => `<div class="bars" data-live><h3>${escape(fill(a.speed.size, { file: row.path === '/index.html' ? a.speed.home : row.path.split('/').pop() }))}</h3><dl>${[['plain', a.speed.plain], ['gzip', 'gzip'], ['br', 'Brotli']]
    .map(([k, name], i) => `<div style="--part:${(row[k] / row.plain).toFixed(4)};--i:${i}"><dt>${escape(name)}</dt><dd><i></i><b>${n(row[k])}</b></dd></div>`).join('')}</dl></div>`

  const main = `<main id="main">
<section class="stage inside" id="top" data-stage>
  <div class="stage-view"><canvas data-words="${words}" role="img" aria-label="${escape(a.hero.alt)}"></canvas><img class="stage-still" src="${base}assets/img/machine-${lang}.webp" alt="" width="1200" height="800" loading="lazy"></div>
  <div class="stage-text">
    <div class="hero wrap">
      <h1>${a.hero.title.map((l, i) => `<span style="--i:${i}">${escape(l)}</span>`).join(' ')}</h1>
      <p class="lead">${escape(a.hero.text)}</p>
      <p class="actions">${button('#request', a.hero.request)}${button('#security', a.hero.security, 'quiet')}</p>
    </div>
    ${a.parts.map((p, i) => `<div class="part wrap" data-part="${i + 1}"><div class="part-in p-${['origin', 'control', 'files', 'walls', 'agent'][i]}">${p.next ? nextTag(t) : ''}<h2>${escape(p.name)}</h2><p>${escape(p.text)}</p></div></div>`).join('')}
  </div>
</section>

<section class="request wrap" id="request">
  <div class="head" data-rise><h2>${escape(a.request.title)}</h2><p>${escape(a.request.text)}</p></div>
  <div class="visits">${tabs('visit', a.request.label, VISITS.map((k) => a.request.visits[k].name))}
  <div class="visit-panels" data-live>${VISITS.map(visit).join('')}</div></div>
</section>

<section class="speed" id="performance">
  <div class="wrap speed-in">
    <div class="head"><h2>${escape(a.speed.title)}</h2><p>${escape(a.speed.text)}</p></div>
    <div class="speed-bars">${bars(css)}${bars(page)}</div>
    <dl class="facts">${a.speed.facts.map((f) => `<div><dt>${escape(f.name)}</dt><dd>${inline(f.text)}</dd></div>`).join('')}</dl>
    <p class="no-figures"><b>${escape(a.speed.none.title)}</b> ${escape(a.speed.none.text)}</p>
  </div>
</section>

<section class="attack" id="security" data-wall>
  <div class="wrap head" data-rise><h2>${escape(a.security.title)}</h2><p>${escape(a.security.text)}</p></div>
  <div class="wrap attack-in">
    ${tabs('attempt', a.security.label, ATTEMPTS.map((k) => a.security.attempts[k].name))}
    <div class="field"><canvas data-attempts="${attempts}" aria-hidden="true"></canvas><button type="button" class="again" data-again>${icon.again}<span>${escape(a.security.again)}</span></button></div>
    <div class="attempt-panels">${ATTEMPTS.map(attempt).join('')}</div>
  </div>
</section>

<section class="rights wrap" id="containers">
  <div class="head" data-rise><h2>${escape(a.rights.title)}</h2><p>${escape(a.rights.text)}</p><p><a href="${link('/blob/main/deploy/compose/standalone/compose.yml')}">${escape(a.rights.link)}</a></p></div>
  <dl class="lines">${Object.entries(a.rights.lines).map(([k, text]) => `<div><dt><code>${escape(lines[k])}</code></dt><dd>${escape(text)}</dd></div>`).join('')}</dl>
</section>

<section class="secrets wrap">
  <h2 data-rise>${escape(a.secrets.title)}</h2>
  <dl>${a.secrets.items.map((x) => `<div><dt>${escape(x.name)}</dt><dd>${inline(x.text)}</dd></div>`).join('')}</dl>
</section>

<section class="update" id="updates">
  <div class="wrap update-in">
    <div class="head"><h2>${escape(a.update.title)}</h2><p>${escape(a.update.text)}</p>
      <div class="choice" role="group" aria-label="${escape(a.update.label)}" data-choice="chain"><button type="button" value="good" aria-pressed="true">${escape(a.update.good)}</button><button type="button" value="forged" aria-pressed="false">${escape(a.update.forged)}</button><button type="button" value="sick" aria-pressed="false">${escape(a.update.sick)}</button></div></div>
    <div class="chain" id="chain" data-live data-outcome="good">
      <ol>${a.update.steps.map((s, i) => `<li style="--i:${i}"><b>${escape(s.name)}</b><span>${escape(s.text)}</span></li>`).join('')}</ol>
      <div class="ends" aria-live="polite">${['good', 'forged', 'sick'].map((k) => `<p class="e-${k}">${escape(a.update.ends[k])}</p>`).join('')}</div>
    </div>
  </div>
</section>

<section class="status wrap limits">
  <div data-rise><h2>${escape(a.limits.title)}</h2><p>${escape(a.limits.text)}</p></div>
  <ul>${a.limits.items.map((x) => `<li>${inline(x)}</li>`).join('')}</ul>
  <p class="actions">${button(link('/blob/main/SECURITY.md'), a.limits.report)}</p>
</section>

<section class="end">
  <div class="wrap end-in inside-end"><h2>${escape(a.end.title)}</h2><div><p>${escape(fill(a.end.text, { recorded: answers.version }))}</p>
    <p class="actions">${button(`${home}#install`, a.end.install)}${button(REPO, a.end.code, 'quiet', icon.github)}</p></div></div>
</section>
</main>`
  return shell({ ...site, meta: a.meta, path: 'architecture/', script: files.architecture, early: [files.blocks, files.machine, files.three], styles: [files.architectureCss], main })
}
