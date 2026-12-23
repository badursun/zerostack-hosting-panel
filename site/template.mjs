// The first page. All words come from site/locales, the README files and the changelog.
import { demand, motto, nextTag } from './demand.mjs'
import { escape, inline } from './readme.mjs'
import { MARK, REPO, button, icon, link, panelOf, shell, tabs, windowOf } from './shell.mjs'

const SCRIPT = 'https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh'
const COMMAND = `curl -fsSL ${SCRIPT} | sudo bash`
const LOOK = `curl -fsSL ${SCRIPT} | sudo bash -s -- --check`

/* ---- the small demos in the cards: pictures for the eye, the text beside them says the same ---- */
const demo = {
  publish: (f) => windowOf(f.window, `
    <div class="src">${f.tabs.map((x, i) => `<span style="--i:${i}">${escape(x)}</span>`).join('')}</div>
    <div class="drop"><em style="--i:0">harbor-bakery.zip</em><em style="--i:1">https://example.com/site.zip</em><em style="--i:2">git push origin main</em></div>
    <div class="load"><p class="busy">${escape(f.busy)}</p><p class="done"><b>${escape(f.live)}</b> ${escape(f.done)}</p><u></u></div>`, 'v-publish'),
  releases: (f) => windowOf(f.window, `
    <ol>${f.rows.map((r, i) => `<li style="--i:${i}"><code>#${14 - i}</code><span>${escape(r)}</span>${i < 2 ? `<b class="live">${escape(f.live)}</b>` : ''}${i ? `<s>${escape(f.button)}</s>` : ''}</li>`).join('')}</ol>
    <p class="toast">${escape(f.toast)}</p>`, 'v-releases'),
  alive: (f) => `<div class="v-alive" data-alive>
    <button type="button" role="switch" aria-checked="true" class="switch"><span class="switch-name">${escape(f.switch)}</span><span class="switch-state" data-on="${escape(f.on)}" data-off="${escape(f.off)}">${escape(f.on)}</span><i></i></button>
    <div class="log" aria-hidden="true"><p>${escape(f.log)}</p><ul>${['harbor-bakery', 'cedar-gallery', 'ornek-atolye', 'meadow-portfolio', 'harbor-bakery'].map((s, i) => `<li><b>200</b> ${s}.example.com<span>${['/', '/works.html', '/iletisim.html', '/assets/site.css', '/menu.html'][i]}</span></li>`).join('')}</ul></div>
  </div>`,
  proxy: (f) => `<svg class="v-proxy" viewBox="0 0 640 250" aria-hidden="true">
    <g class="wires" fill="none"><path pathLength="100" d="M182 45H250L280 105"/><path pathLength="100" d="M182 125H280"/><path pathLength="100" d="M182 205H250L280 145"/><path pathLength="100" d="M430 105L456 65H480"/><path pathLength="100" d="M430 145L456 185H480"/></g>
    <g class="runs" fill="none"><path pathLength="100" style="--i:0" d="M182 45H250L280 105"/><path pathLength="100" style="--i:1" d="M182 125H280"/><path class="other" pathLength="100" style="--i:2" d="M182 205H250L280 145"/><path class="to" pathLength="100" style="--i:0" d="M430 105L456 65H480"/><path class="to" pathLength="100" style="--i:1" d="M430 105L456 65H480"/><path class="to other" pathLength="100" style="--i:2" d="M430 145L456 185H480"/></g>
    <g class="ends"><rect x="2" y="25" width="180" height="40"/><rect x="2" y="105" width="180" height="40"/><rect x="2" y="185" width="180" height="40"/></g>
    <g class="ends-text"><text x="18" y="50">harbor-bakery.example</text><text x="18" y="130">cedar-gallery.example</text><text x="18" y="210">shop.example</text></g>
    <path class="hub" d="M280 85H430V152L417 165H280Z"/><text class="hub-text" x="355" y="130" text-anchor="middle">${escape(f.proxy)}</text>
    <path class="ours" d="M480 35H638V82L625 95H480Z"/><text class="ours-text" x="559" y="70" text-anchor="middle">${escape(f.origin)}</text>
    <path class="theirs" d="M480 155H638V202L625 215H480Z"/><text class="theirs-text" x="559" y="190" text-anchor="middle">${escape(f.other)}</text>
  </svg>
  <svg class="v-proxy tall" viewBox="0 0 320 270" aria-hidden="true">
    <g class="wires" fill="none"><path pathLength="100" d="M80 38V66H130V102"/><path pathLength="100" d="M256 38V66H190V102"/><path pathLength="100" d="M130 154V190H74V222"/><path pathLength="100" d="M190 154V190H246V222"/></g>
    <g class="runs" fill="none"><path pathLength="100" style="--i:0" d="M80 38V66H130V102"/><path class="other" pathLength="100" style="--i:1.5" d="M256 38V66H190V102"/><path class="to" pathLength="100" style="--i:0" d="M130 154V190H74V222"/><path class="to other" pathLength="100" style="--i:1.5" d="M190 154V190H246V222"/></g>
    <g class="ends"><rect x="0" y="0" width="178" height="38"/><rect x="194" y="0" width="126" height="38"/></g>
    <g class="ends-text"><text x="12" y="23">harbor-bakery.example</text><text x="206" y="23">shop.example</text></g>
    <path class="hub" d="M60 102H260V141L247 154H60Z"/><text class="hub-text" x="160" y="133" text-anchor="middle">${escape(f.proxy)}</text>
    <path class="ours" d="M0 222H150V257L137 270H0Z"/><text class="ours-text" x="75" y="251" text-anchor="middle">${escape(f.origin)}</text>
    <path class="theirs" d="M166 222H320V257L307 270H166Z"/><text class="theirs-text" x="243" y="251" text-anchor="middle">${escape(f.other)}</text>
  </svg>`,
  forms: (f) => `<div class="v-forms"><div class="form"><label>${escape(f.name)}</label><p><span style="--n:${f.typedName.length};--at:.4s;--for:.6s">${escape(f.typedName)}</span></p><label>${escape(f.message)}</label><p class="tall"><span style="--n:${f.typedMessage.length};--at:1.2s;--for:1.6s">${escape(f.typedMessage)}</span></p><b>${escape(f.send)}</b></div>
    <div class="letter">${icon.mail}<p><b>${escape(f.mail)}</b><span>${escape(f.mailFrom)}</span></p></div></div>`,
  legacy: (f) => `<dl class="v-legacy">${[[f.redirect, '/about.php', '/about.html'], [f.case, '/IMG/Logo.GIF', '/img/logo.gif'], [f.encoding, 'Ýletiþim', 'İletişim']]
    .map(([k, a, b], i) => `<div style="--i:${i}"><dt>${escape(k)}</dt><dd><span><s>${a}</s><b>${b}</b></span></dd></div>`).join('')}</dl>`,
  renewals: (f) => windowOf(f.window, `<p class="count">${escape(f.left)} <span></span></p>
    <div class="track"><i style="--at:30"><b>30</b></i><i style="--at:7"><b>7</b></i><i style="--at:1"><b>1</b></i><u></u></div><b class="press">${escape(f.button)}</b>`, 'v-renewals'),
  backups: (f) => windowOf(f.window, `<div class="days">${f.sites.map((s, r) => `<span>${escape(s)}</span>${Array.from({ length: 10 }, (_, c) => `<i${c === 0 || [[3, 7], [2, 5, 9], [6], [4, 8]][r].includes(c) ? ' class="new"' : ''} style="--c:${c}"></i>`).join('')}`).join('')}</div><p><i class="new"></i> ${escape(f.legend)}</p>`, 'v-backups'),
}

const card = (id, tone, f, kind = demo[id]) => `<article class="card ${tone} c-${id}" data-live><div class="card-text"><h3>${escape(f.title)}</h3><p>${escape(f.text)}</p></div><div class="card-demo"${id === 'alive' ? '' : ' aria-hidden="true"'}>${kind(f)}</div></article>`

/* ---- the installer's own words (deploy/install.sh), shortened ---- */
const terminal = (kind) => {
  const name = kind === 'traefik' ? 'Traefik' : 'Caddy'
  const beside = kind !== 'alone'
  const lines = [
    ['cmd', COMMAND],
    ['step', 'What ZeroStack needs', '1/4'],
    ['ok', 'Linux, x86_64'],
    ['ok', 'Docker Compose'],
    ...(beside
      ? [['ok', `Existing web server: Docker container "${kind}" holds port 443`]]
      : [['ok', 'Ports 80 and 443 are free: ZeroStack brings its own Caddy']]),
    ['step', 'Plan', '4/4'],
    ['head', 'Will not touch:'],
    ['dot', beside ? `The existing ${name} container "${kind}" and its configuration; it is not stopped or restarted` : 'Anything outside the new directory, its containers, volumes and network'],
    ['ask', 'Install? [y/N]', 'y'],
    ...(beside ? [['ok', `Panel address added to ${name}`]] : []),
    ['ok', 'Panel and site server started'],
    ['end', 'ZeroStack is running'],
    ['box', 'Panel', 'https://panel.example.com'],
  ]
  const sign = { ok: '✓', dot: '•', ask: '?', step: '◆', end: '◆', cmd: '$' }
  return `<ol class="term">${lines.map(([type, a, b], i) => `<li class="t-${type}" style="--i:${i}">${sign[type] ? `<i>${sign[type]}</i>` : ''}<span>${escape(a)}</span>${b ? ` <b>${escape(b)}</b>` : ''}</li>`).join('')}</ol>`
}
const command = (t, text, cls = '') => `<div class="command ${cls}"><code>${escape(text)}</code><button type="button" data-copy="${escape(text)}" data-done="${escape(t.install.copied)}"><span aria-live="polite">${escape(t.install.copy)}</span></button></div>`

export function page(site) {
  const { t, lang, version, files, base, languages, comparison, tried } = site
  const self = languages.find((l) => l.code === lang)
  const words = t.say.split(' ')
  const slabs = escape(JSON.stringify(t.slabs))
  const f = t.features
  const guides = ['standalone', 'caddy', 'traefik'].map((d) => `/blob/main/deploy/compose/${d}/README.md`).concat('/blob/main/deploy/systemd/README.md')
  return shell({ ...site, meta: t.meta, script: files.site, early: [files.demand, files.stack], styles: [files.demandCss], main: `<main id="main">
<section class="stage" id="top" data-stage>
  <div class="stage-view"><canvas data-slabs="${slabs}" role="img" aria-label="${escape(t.hero.alt)}"></canvas><img class="stage-still" src="${base}assets/img/stack.webp" alt="" width="1200" height="1000" loading="lazy"></div>
  <div class="stage-text">
    <div class="hero wrap">
      <h1>${t.hero.title.map((l, i) => `<span style="--i:${i}">${escape(l)}</span>`).join(' ')}</h1>
      <p class="lead">${escape(t.hero.text)}</p>
      <p class="actions">${button('#install', t.hero.install)}${button(REPO, t.hero.code, 'quiet', icon.github)}</p>
      <p class="note">${escape(t.hero.note)}</p>
      <button type="button" class="again" data-again>${icon.again}<span>${escape(t.hero.again)}</span></button>
    </div>
    ${t.parts.items.map((p, i) => `<div class="part wrap" data-part="${i + 1}"><div class="part-in p-${['control', 'origin', 'data', 'guest'][i]}">${i ? '' : `<h2>${escape(t.parts.title)}</h2>`}<h3>${escape(p.name)}${p.next ? ` ${nextTag(t)}` : ''}</h3><p>${escape(p.text)}</p>${p.link ? `<p><a href="#on-demand">${escape(p.link)}</a></p>` : ''}</div></div>`).join('\n    ')}
  </div>
</section>

<section class="say wrap"><p>${words.map((w, i) => `<span style="--i:${(i / words.length).toFixed(3)}">${escape(w)}</span>`).join(' ')}</p></section>

<section class="features wrap" id="features">
  <h2 data-rise>${escape(f.title)}</h2>
  <div class="cards">
    ${card('publish', 'orange', f.publish)}
    ${card('releases', 'orange', f.releases)}
    ${card('alive', 'blue', f.alive)}
    ${card('proxy', 'blue', f.proxy)}
    ${card('forms', 'orange', f.forms)}
    ${card('legacy', 'blue', f.legacy)}
    ${card('renewals', 'yellow', f.renewals)}
    ${card('backups', 'yellow', f.backups)}
    <article class="card plain c-more"><div class="card-text"><h3>${escape(f.more.title)}</h3><ul>${f.more.items.map((x) => `<li>${escape(x)}</li>`).join('')}</ul></div></article>
    <article class="card plain c-inside"><div class="card-text"><h3>${escape(f.inside.title)}</h3><p>${escape(f.inside.text)}</p><p class="actions">${button(`${base}${self.dir}architecture/`, f.inside.link)}</p></div><img src="${base}assets/img/machine-${lang}.webp" alt="" width="1200" height="800" loading="lazy" decoding="async"></article>
  </div>
</section>

<section class="look" id="panel">
  <div class="wrap look-head"><div data-rise><h2>${escape(t.panel.title)}</h2><p>${escape(t.panel.text)}</p></div></div>
  <div class="wrap">${tabs('screen', t.panel.label, t.panel.tabs.map((x) => x.name), 'dwell')}
  <div class="screens">${t.panel.tabs.map((x, i) => panelOf('screen', i, x.name, `<img src="${base}assets/screenshots/${x.image}-${lang}.webp" alt="${escape(x.alt)}" width="1440" height="900" loading="lazy" decoding="async"><p>${escape(x.text)}</p>`, 'screen')).join('')}</div></div>
</section>

${demand(site)}

<section class="install wrap" id="install">
  <div class="install-text" data-rise>
    <h2>${escape(t.install.title)}</h2>
    <p>${escape(t.install.text)}</p>
    ${command(t, COMMAND)}
    <p class="small">${escape(t.install.check)}</p>
    ${command(t, LOOK, 'small')}
    <p class="small">${escape(t.install.byhand)} ${t.install.guides.map((g, i) => `<a href="${link(guides[i])}">${escape(g)}</a>`).join(', ')}</p>
  </div>
  <div class="install-term" data-live>
    ${tabs('server', t.install.label, t.install.tabs)}
    <div class="terms" lang="en">${['alone', 'traefik', 'caddy'].map((k, i) => panelOf('server', i, t.install.tabs[i], terminal(k), 'term-panel')).join('')}</div>
    <p class="small">${escape(t.install.short)}</p>
  </div>
</section>

<section class="compare wrap" id="compare">
  <div data-rise><h2>${escape(t.compare.title)}</h2><p>${escape(t.compare.text)}</p></div>
  ${tabs('product', t.compare.label, comparison.map((r) => r.name))}
  <div class="products">${comparison.map((r, i) => panelOf('product', i, r.name, `<dl>${r.cells.map((c, k) => `<div class="k-${k}"><dt>${escape(t.compare.heads[k])}</dt><dd>${inline(c)}</dd></div>`).join('')}</dl>`, 'product')).join('')}</div>
</section>

<section class="status wrap" id="status">
  <div data-rise><h2>${escape(t.status.title)}</h2><p>${escape(t.status.text)}</p></div>
  <div class="status-lists"><div><h3>${escape(t.status.tried)}</h3><ul class="yes">${tried.tried.map((x) => `<li>${inline(x)}</li>`).join('')}</ul></div>
  <div><h3>${escape(t.status.untried)}</h3><ul class="no">${tried.untried.map((x) => `<li>${inline(x)}</li>`).join('')}</ul></div></div>
</section>

<section class="faq wrap" id="faq">
  <h2 data-rise>${escape(t.faq.title)}</h2>
  <div>${t.faq.items.map((x) => `<details name="faq"><summary>${escape(x.q)}</summary><p>${inline(x.a.replace('{version}', version))}</p></details>`).join('')}</div>
</section>

<section class="end">
  <div class="wrap end-in">
    <svg class="end-mark" viewBox="0 0 128 128" aria-hidden="true">${MARK.map((d, i) => `<path class="m-${i}" d="${d}"/>`).join('')}</svg>
    <div><h2>${motto(t.end.title)} ${nextTag(t)}</h2><p>${escape(t.end.text)}</p>
    <p class="actions">${button('#install', t.end.install)}${button(link(`/releases/download/${version}/test-site.zip`), t.end.example, 'quiet')}</p></div>
  </div>
</section>
</main>` })
}
