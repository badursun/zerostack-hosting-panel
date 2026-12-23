// What every page of the site has: the head, the bar at the top, the menu and the footer.
import { escape } from './readme.mjs'

export const REPO = 'https://github.com/badursun/zerostack-hosting-panel'
export const MARK = ['M24 33L37 20H91L104 33H40V42H62L48 56H24Z', 'M27 90L79 38H101L49 90Z', 'M104 95L91 108H37L24 95H88V86H66L80 72H104Z']
export const logo = `<svg class="mark" viewBox="0 0 128 128" aria-hidden="true"><rect x="8" y="8" width="112" height="112" rx="21" fill="#E65D2F"/><g fill="#fff">${MARK.map((d) => `<path d="${d}"/>`).join('')}</g></svg>`
export const icon = {
  github: '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M12 .5a11.5 11.5 0 0 0-3.64 22.41c.58 .1 .79-.25 .79-.55v-2.1c-3.2 .7-3.88-1.37-3.88-1.37-.53-1.33-1.28-1.69-1.28-1.69-1.05-.71 .08-.7 .08-.7 1.16 .08 1.77 1.19 1.77 1.19 1.03 1.77 2.7 1.26 3.36 .96 .1-.75 .4-1.26 .73-1.55-2.56-.29-5.25-1.28-5.25-5.7 0-1.26 .45-2.29 1.19-3.1-.12-.29-.52-1.46 .11-3.05 0 0 .97-.31 3.17 1.18a11 11 0 0 1 5.77 0c2.2-1.49 3.17-1.18 3.17-1.18 .63 1.59 .23 2.76 .11 3.05 .74 .81 1.19 1.84 1.19 3.1 0 4.43-2.7 5.4-5.27 5.69 .42 .36 .79 1.06 .79 2.14v3.17c0 .31 .2 .66 .8 .55A11.5 11.5 0 0 0 12 .5Z"/></svg>',
  again: '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="2" d="M4 5v5h5M4.6 10A8 8 0 1 1 4 13.5"/></svg>',
  arrow: '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="2" d="M4 12h15M13 6l6 6-6 6"/></svg>',
  mail: '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="2" d="M3 5.5h18v13H3zM3.5 6l8.500 7L20.500 6"/></svg>',
}
export const button = (href, text, kind = '', extra = '') => `<a class="btn ${kind}" href="${href}"><span>${extra}${escape(text)}</span></a>`
export const windowOf = (title, body, cls = '') => `<div class="win ${cls}"><div class="win-bar"><i></i><i></i><i></i><b>${escape(title)}</b></div><div class="win-body">${body}</div></div>`

/** A list of tabs with its panels. The buttons work without the pictures' text being repeated. */
export const tabs = (id, label, names, cls = '') =>
  `<div class="tabs ${cls}" role="tablist" aria-label="${escape(label)}" data-tabs="${id}">${names
    .map((n, i) => `<button type="button" role="tab" id="${id}-tab-${i}" aria-controls="${id}-${i}" aria-selected="${i === 0}"${i ? ' tabindex="-1"' : ''}><span>${escape(n)}</span></button>`)
    .join('')}</div>`
export const panelOf = (id, i, name, body, cls = '') => `<div role="tabpanel" id="${id}-${i}" aria-labelledby="${id}-tab-${i}" class="${cls}${i ? '' : ' is-on'}"><p class="panel-name">${escape(name)}</p>${body}</div>`

export const link = (path) => `${REPO}${path}`

/**
 * path: '' for the first page, otherwise 'architecture/'. main: everything between the menu and the footer.
 * script: the script of the page; early: scripts that it asks for later, so the browser can fetch them now.
 */
export function shell({ t, meta, lang, version, url, files, base, languages, path = '', script, early = [], styles = [], main }) {
  const self = languages.find((l) => l.code === lang), other = languages.find((l) => l.code !== lang)
  const home = path ? `${base}${self.dir}` : ''
  const nav = [['features', t.nav.features], ['panel', t.nav.panel], ['on-demand', t.nav.demand], ['install', t.nav.install], ['compare', t.nav.compare], ['faq', t.nav.faq]].map(([id, name]) => `<a href="${home}#${id}">${escape(name)}</a>`)
  nav.splice(3, 0, `<a href="${path ? '#top' : `${base}${self.dir}architecture/`}"${path ? ' aria-current="page"' : ''}>${escape(t.nav.architecture)}</a>`)
  const navLinks = nav.join('')
  const otherLink = `<a href="${base}${other.dir}${path}" hreflang="${other.code}" lang="${other.code}">${escape(t.nav.other)}</a>`
  const about = {
    '@context': 'https://schema.org', '@type': 'SoftwareApplication', name: 'ZeroStack', description: meta.description,
    applicationCategory: 'DeveloperApplication', operatingSystem: 'Linux', softwareVersion: version.slice(1), license: 'https://www.gnu.org/licenses/agpl-3.0.html',
    url: url + self.dir, codeRepository: REPO, offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
  }
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escape(meta.title)}</title>
<meta name="description" content="${escape(meta.description)}">
<link rel="canonical" href="${url}${self.dir}${path}">
${languages.map((l) => `<link rel="alternate" hreflang="${l.code}" href="${url}${l.dir}${path}">`).join('\n')}
<link rel="alternate" hreflang="x-default" href="${url}${path}">
<meta property="og:type" content="website"><meta property="og:site_name" content="ZeroStack">
<meta property="og:title" content="${escape(meta.title)}"><meta property="og:description" content="${escape(meta.description)}">
<meta property="og:url" content="${url}${self.dir}${path}"><meta property="og:image" content="${url}assets/social-preview.png">
<meta name="twitter:card" content="summary_large_image">
<meta name="theme-color" content="#110e0c"><meta name="color-scheme" content="dark">
<link rel="icon" href="${base}favicon.svg" type="image/svg+xml">
<link rel="preload" href="${base}assets/fonts/geologica-latin-shrp-normal.woff2" as="font" type="font/woff2" crossorigin>
${[files.css, ...styles].map((f) => `<link rel="stylesheet" href="${base}assets/${f}">`).join('\n')}
<script data-cfasync="false">document.documentElement.classList.add('js');try{if(localStorage.getItem('zs-motion')==='off')document.documentElement.dataset.motion='off'}catch{}</script>
${[files.common, ...early].map((f) => `<link rel="modulepreload" href="${base}assets/${f}">`).join('\n')}
<script type="module" data-cfasync="false" src="${base}assets/${script}"></script>
<script type="application/ld+json">${JSON.stringify(about).replace(/</g, '\\u003c')}</script>
</head>
<body>
<a class="skip" href="#main">${escape(t.skip)}</a>
<p class="bar">${escape(t.bar.text.replace('{version}', version))} <a href="${link(`/releases/tag/${version}`)}">${escape(t.bar.link)}</a></p>
<header class="nav" data-nav>
  <div class="nav-in">
    <a class="brand" href="${home || '#top'}" aria-label="ZeroStack">${logo}<span>ZeroStack</span></a>
    <nav aria-label="${escape(t.nav.label)}">${navLinks}</nav>
    <div class="nav-end">${otherLink}<a class="nav-code" href="${REPO}">${icon.github}<span>${escape(t.nav.github)}</span></a>
      <button type="button" class="nav-menu" popovertarget="menu" aria-label="${escape(t.nav.menu)}"><i></i><i></i></button></div>
  </div>
</header>
<div id="menu" popover class="menu"><button type="button" class="menu-close" popovertarget="menu" popovertargetaction="hide" aria-label="${escape(t.nav.close)}"><i></i><i></i></button><nav aria-label="${escape(t.nav.menu)}">${navLinks}${otherLink}<a href="${REPO}">${escape(t.nav.github)}</a></nav></div>

${main}

<footer class="foot wrap">
  <div class="foot-brand"><a class="brand" href="${home || '#top'}" aria-label="ZeroStack">${logo}<span>ZeroStack</span></a><p>${escape(t.footer.privacy)}</p>
    <button type="button" class="motion" data-motion-button data-pause="${escape(t.motion.pause)}" data-play="${escape(t.motion.play)}"><i></i><span>${escape(t.motion.pause)}</span></button></div>
  ${t.footer.groups.map((g) => `<div><h2>${escape(g.title)}</h2><ul>${g.links.map(([name, path]) => `<li><a href="${link(path)}">${escape(name)}</a></li>`).join('')}</ul></div>`).join('')}
</footer>
</body>
</html>
`
}
