// Builds the project page: one HTML file per language, without any dependency.
//   node site/build.mjs            -> site/dist
//   SITE_URL=https://example.com/zerostack/ node site/build.mjs
import { createHash } from 'node:crypto'
import { cpSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { comparison, latestVersion, tried } from './readme.mjs'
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
const stack = hashed('stack.js', read('site/assets/stack.js'))
const files = {
  css: hashed('site.css', read('site/assets/site.css')),
  stack,
  js: hashed('site.js', read('site/assets/site.js').replace("'./stack.js'", `'./${stack}'`)),
}
cpSync(join(here, 'assets/fonts'), join(out, 'assets/fonts'), { recursive: true })
cpSync(join(here, 'assets/img'), join(out, 'assets/img'), { recursive: true })
cpSync(join(root, 'assets/screenshots'), join(out, 'assets/screenshots'), { recursive: true, filter: (f) => !/login-/.test(f) })
cpSync(join(root, 'assets/brand/social-preview.png'), join(out, 'assets/social-preview.png'))
cpSync(join(root, 'web/public/favicon.svg'), join(out, 'favicon.svg'))

const version = latestVersion(read('CHANGELOG.md'))
const locales = { en: { dir: '', readme: 'README.md' }, tr: { dir: 'tr/', readme: 'README.tr.md' } }
for (const [lang, { dir, readme }] of Object.entries(locales)) {
  const t = JSON.parse(read(`site/locales/${lang}.json`))
  const html = page({
    t, lang, version, url, files,
    base: dir ? '../' : './',
    languages: Object.entries(locales).map(([code, l]) => ({ code, dir: l.dir })),
    comparison: comparison(read(readme), readme),
    tried: tried(read(readme), lang, readme),
  })
  const missing = html.match(/undefined|\[object Object\]|\{version\}/)
  if (missing) throw new Error(`${lang}: "${missing[0]}" in the page`)
  mkdirSync(join(out, dir), { recursive: true })
  writeFileSync(join(out, dir, 'index.html'), html)
}
writeFileSync(join(out, 'robots.txt'), 'User-agent: *\nAllow: /\n')
console.log(`site/dist: ${version}, ${Object.keys(locales).join(' + ')}, ${readdirSync(join(out, 'assets')).length} assets, ${url}`)
