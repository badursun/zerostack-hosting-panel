// Builds the project page: one HTML file per language, without any dependency.
//   node site/build.mjs            -> site/dist
//   SITE_URL=https://example.com/zerostack/ node site/build.mjs
import { createHash } from 'node:crypto'
import { cpSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { comparison, latestVersion, tried } from './readme.mjs'
import { architecture } from './architecture.mjs'
import { composeLines } from './facts.mjs'
import { page } from './template.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const root = join(here, '..')
const out = join(here, 'dist')
const read = (...p) => readFileSync(join(root, ...p), 'utf8')
const url = (process.env.SITE_URL || 'http://localhost:8790/').replace(/\/*$/, '/')

rmSync(out, { recursive: true, force: true })
mkdirSync(join(out, 'assets'), { recursive: true })

// Style and scripts get their content in the name, so a new version is never mixed with a cached one.
const hashed = (name, text) => {
  const file = name.replace(/(\.\w+)$/, `.${createHash('sha256').update(text).digest('hex').slice(0, 10)}$1`)
  writeFileSync(join(out, 'assets', file), text)
  return file
}
const made = {}
// In this order: a script comes after the ones it imports, so their new names can be written into it.
for (const [name, path] of [['three', 'vendor/three.js'], ...['blocks', 'machine', 'wall', 'stack', 'common', 'demand', 'site', 'architecture'].map((n) => [n, `assets/${n}.js`])]) {
  made[name] = hashed(`${name}.js`, read('site', path).replace(/(['"`])\.\/(\w+)\.js\1/g, (all, quote, other) => {
    if (!made[other]) throw new Error(`${path}: ${other}.js is not built yet`)
    return `${quote}./${made[other]}${quote}`
  }))
}
const css = (name) => hashed(`${name}.css`, read(`site/assets/${name}.css`))
const files = { ...made, css: css('site'), architectureCss: css('architecture'), demandCss: css('demand') }
cpSync(join(here, 'assets/fonts'), join(out, 'assets/fonts'), { recursive: true })
cpSync(join(here, 'assets/img'), join(out, 'assets/img'), { recursive: true })
cpSync(join(root, 'assets/screenshots'), join(out, 'assets/screenshots'), { recursive: true, filter: (f) => !/(login|agent)-/.test(f) })
cpSync(join(root, 'assets/brand/social-preview.png'), join(out, 'assets/social-preview.png'))
cpSync(join(here, 'vendor/three.LICENSE'), join(out, 'assets/three.LICENSE.txt'))
cpSync(join(root, 'web/public/favicon.svg'), join(out, 'favicon.svg'))

const version = latestVersion(read('CHANGELOG.md'))
const locales = { en: { dir: '', readme: 'README.md' }, tr: { dir: 'tr/', readme: 'README.tr.md' } }
const languages = Object.entries(locales).map(([code, l]) => ({ code, dir: l.dir }))
const answers = JSON.parse(read('site/answers.json'))
const [lines, ...others] = ['standalone', 'caddy', 'traefik'].map((d) => composeLines(read(`deploy/compose/${d}/compose.yml`)))
if (others.some((o) => JSON.stringify(o) !== JSON.stringify(lines))) throw new Error('the three Compose files no longer give the same rights')
for (const [lang, { dir, readme }] of Object.entries(locales)) {
  const t = JSON.parse(read(`site/locales/${lang}.json`))
  const site = { t, lang, version, url, files, languages }
  const pages = {
    '': page({ ...site, base: dir ? '../' : './', comparison: comparison(read(readme), readme), tried: tried(read(readme), lang, readme) }),
    'architecture/': architecture({ ...site, base: dir ? '../../' : '../', answers, lines }),
  }
  for (const [path, html] of Object.entries(pages)) {
    const missing = html.match(/undefined|\[object Object\]|\{\w+\}(?=[^}]*<\/(?:p|h\d|li|dd|span)>)/)
    if (missing) throw new Error(`${lang}/${path}: "${missing[0]}" in the page`)
    mkdirSync(join(out, dir, path), { recursive: true })
    writeFileSync(join(out, dir, path, 'index.html'), html)
  }
}
writeFileSync(join(out, 'robots.txt'), 'User-agent: *\nAllow: /\n')
console.log(`site/dist: ${version}, ${Object.keys(locales).join(' + ')}, ${readdirSync(join(out, 'assets')).length} assets, ${url}`)
