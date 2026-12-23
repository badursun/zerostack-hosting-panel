// Takes the README screenshots; started by readme-screenshots.sh, which runs the panel.
//
// The main site is examples/test-site: its files, its analysis and its saving are real. What a
// local panel cannot have (visitors, server load, a Cloudflare account, a mail server,
// certificates) is sample data laid over the panel's own answers. Only example.com names appear.
import { readFileSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { homedir, hostname, userInfo } from 'node:os'

const require = createRequire(new URL('../web/package.json', import.meta.url))
const { chromium, expect } = require('@playwright/test')
const { strToU8, zipSync } = require('fflate')

const base = `http://localhost:${process.env.E2E_CONTROL_PORT}`
const password = process.env.E2E_PASSWORD
const outDir = new URL('../assets/screenshots/', import.meta.url)
const HOUR = 3_600_000
const DAY = 24 * HOUR
const now = Date.now()

const samples = [
  { name: 'Örnek Atölye', domain: 'test-site.example.com', share: 0.46, days: 365, zip: readFileSync(process.env.TEST_SITE_ZIP) },
  { name: 'Cedar Gallery', domain: 'gallery.example.com', share: 0.3, days: 20 },
  { name: 'Harbor Bakery', domain: 'harbor.example.com', share: 0.15, days: 240 },
  { name: 'Meadow Portfolio', domain: 'meadow.example.com', share: 0.09, days: 120 },
]
const main = samples[0]
const account = { account_id: 'sample', account_label: 'Example Cloudflare' }

const date = (offset) => new Date(now + offset * DAY).toISOString().slice(0, 10)
const sum = (list) => list.reduce((a, b) => a + b, 0)
const smallZip = (name) => Buffer.from(zipSync({ 'index.html': strToU8(`<!doctype html><meta charset="utf-8"><title>${name}</title><h1>${name}</h1>`) }))

/** Puts the four sites into the panel through its API, and analyzes and optimizes the main one. */
async function fillPanel(request) {
  const { csrf_token } = await (await request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': csrf_token, Origin: base }
  const call = async (method, path, options) => {
    const res = await request.fetch(path, { method, headers, ...options })
    if (!res.ok()) throw new Error(`${method} ${path}: ${res.status()} ${await res.text()}`)
    return res.json()
  }
  for (const s of samples) {
    const file = { name: 'site.zip', mimeType: 'application/zip', buffer: s.zip ?? smallZip(s.name) }
    const answer = await call('POST', '/api/sites', { multipart: { name: s.name, domain: s.domain, opens_on: date(-10), expires_on: date(s.days), file } })
    s.id = answer.site.id
  }
  const site = `/api/sites/${main.id}`
  const { version } = await call('GET', `${site}/forms`)
  await call('PUT', `${site}/forms`, { data: { version, enabled: true, recipients: ['owner@example.com'] } })
  for (const [job, result] of [['optimize', 'optimization'], ['analyze', 'analysis']]) {
    await call('POST', `${site}/${job}`)
    await expect.poll(async () => (await call('GET', `${site}/performance`))[result] !== null, { timeout: 60_000 }).toBe(true)
  }
}

// The traffic charts always end at 17:00 today, so they look the same whenever this runs.
const today = Math.floor(now / DAY) * DAY
const thisHour = today + 17 * HOUR

/** Requests in one hour: few at night, most in the afternoon, a little more every day. */
function hourly(at) {
  const hour = new Date(at).getUTCHours()
  const age = (today - Math.floor(at / DAY) * DAY) / DAY
  return Math.round((10 + 78 * Math.exp(-((hour - 14) ** 2) / 26)) * (1.08 - 0.012 * age + 0.05 * Math.sin(age * 2)))
}

function traffic() {
  const hours = (day) => Array.from({ length: 24 }, (_, h) => (day + h * HOUR > thisHour ? -1 : hourly(day + h * HOUR)))
  const daily = (count) =>
    Array.from({ length: count }, (_, i) => today - (count - 1 - i) * DAY).map((at) => ({ at, requests: sum(hours(at).filter((n) => n > 0)) }))
  const view = (points, withDays) => {
    const requests = sum(points.map((p) => p.requests))
    return {
      requests,
      bytes: requests * 20_000,
      errors: Math.round(requests / 500),
      failures: 0,
      points: points.map((p) => ({ ...p, bytes: p.requests * 20_000 })),
      busiest: samples.map(({ id, name, share }) => ({
        id,
        name,
        requests: Math.round(requests * share),
        bytes: Math.round(requests * share) * 20_000,
        ...(withDays && { days: points.map((p) => Math.round(p.requests * share)) }),
      })),
    }
  }
  const day = Array.from({ length: 24 }, (_, i) => thisHour - (23 - i) * HOUR).map((at) => ({ at, requests: hourly(at) }))
  return {
    traffic: { day: view(day), week: view(daily(7), true), month: view(daily(30)) },
    heat: daily(7).map(({ at }) => hours(at)),
  }
}

const load = () =>
  Array.from({ length: 288 }, (_, i) => ({
    at: now - (287 - i) * 5 * 60_000,
    cpu: Number((19 + 6 * Math.sin(i / 18) + 2 * Math.sin(i / 4)).toFixed(1)),
    mem_used: Math.round(1.4e9 + 25e6 * Math.sin(i / 22)),
    mem_total: 4 * 2 ** 30,
    disk_used: 18 * 2 ** 30,
    disk_total: 80 * 2 ** 30,
  }))

const withCertificates = (site) => ({
  ...site,
  domains: site.domains.map((d) => ({
    ...d,
    dns_state: 'ok',
    dns_detail: '',
    proxy_state: 'ok',
    tls_state: 'ready',
    tls_expires_at: now + 80 * DAY,
    tls_issuer: "Let's Encrypt",
    checked_at: now,
    last_error: '',
  })),
})

/** Lays the sample data over the panel's answers. Every other request reaches the real panel. */
async function useSampleData(page) {
  const overlay = (path, change) =>
    page.route(
      (url) => url.pathname === path,
      async (route) => {
        if (route.request().method() !== 'GET') return route.continue()
        const answer = await route.fetch()
        return route.fulfill({ response: answer, json: change(await answer.json()) })
      },
    )
  const fixed = (path, json) => page.route((url) => url.pathname === path, (route) => route.fulfill({ json }))
  const site = `/api/sites/${main.id}`

  await overlay('/api/dashboard', (real) => ({
    ...real,
    ...traffic(),
    server: { ...real.server, jobs: 0, points: load() },
    events: [],
    connections: ['cloudflare', 'backups', 'mail'].map((kind) => ({ kind, state: 'ok' })),
  }))
  await overlay('/api/health/sites', (real) => ({
    ...real,
    checking: false,
    summary: { total: samples.length, fine: samples.length, attention: 0, neutral: 0, red: 0, yellow: 0 },
    sites: real.sites.map((s) => ({ ...s, status: 'ok', reason: '' })),
  }))
  await overlay('/api/sites', (real) => ({ ...real, sites: real.sites.map(withCertificates) }))
  await overlay(site, (real) => ({ ...real, site: withCertificates(real.site) }))
  await overlay(`${site}/forms`, (real) => ({ ...real, state: 'ready', counts: { ...real.counts, sent_30d: 12 } }))
  await overlay(`${site}/forms/turnstile`, (real) => ({
    ...real,
    cloudflare: { configured: true, ready: true, missing_permissions: [], ...account },
  }))
  await fixed(`${site}/forms/turnstile/preview`, {
    confirm: 'sample',
    ...account,
    action: 'create_widget',
    widget_name: 'ZeroStack 1',
    widget_sitekey: '',
    new_widget: true,
    old_domains: [],
    new_domains: [main.domain],
    added_domains: [main.domain],
    removed_domains: [],
  })
  await fixed('/api/cloudflare/accounts', { accounts: [{ id: 'sample', label: account.account_label, token_hint: '••••', created_at: now }] })
  await fixed(`${site}/cloudflare`, {
    configured: true,
    auto_purge: false,
    domains: [{ domain: main.domain, zone_found: true, zone_id: 'sample', zone_name: 'example.com', ...account, proxied: true, ssl_mode: 'strict', warnings: [] }],
    missing_permissions: [],
    account_problems: [],
    last_purge: { at: now - 2 * HOUR, status: 'accepted' },
    certificate_available: false,
  })
}

/** Refuses a picture that names this computer, its user, or any address outside example.com. */
async function checkPrivacy(page, name) {
  const text = await page.locator('body').innerText()
  const own = [hostname(), userInfo().username, homedir(), 'localhost'].filter((s) => s !== 'admin' && text.toLowerCase().includes(s.toLowerCase()))
  const mails = (text.match(/[\w.+-]+@[\w.-]+/g) ?? []).filter((m) => !m.endsWith('@example.com'))
  const ips = (text.match(/\b\d{1,3}(\.\d{1,3}){3}\b/g) ?? []).filter((ip) => !ip.startsWith('192.0.2.'))
  if (own.length + mails.length + ips.length > 0) throw new Error(`${name} shows private data: ${[...own, ...mails, ...ips].join(', ')}`)
}

/** Chromium's own encoder: no image tool is needed. */
async function toWebp(converter, png) {
  const url = await converter.evaluate(async (source) => {
    const image = new Image()
    image.src = source
    await image.decode()
    const canvas = document.createElement('canvas')
    canvas.width = image.width
    canvas.height = image.height
    canvas.getContext('2d').drawImage(image, 0, 0)
    return canvas.toDataURL('image/webp', 0.82)
  }, `data:image/png;base64,${png.toString('base64')}`)
  if (!url.startsWith('data:image/webp;')) throw new Error('this Chromium cannot write WebP')
  return Buffer.from(url.slice(url.indexOf(',') + 1), 'base64')
}

const browser = await chromium.launch()
try {
  const converter = await browser.newPage()
  for (const lang of ['en', 'tr']) {
    const texts = JSON.parse(readFileSync(new URL(`../web/src/locales/${lang}.json`, import.meta.url), 'utf8'))
    const t = (key, values = {}) => {
      if (!texts[key]) throw new Error(`${lang}.json has no ${key}`)
      return texts[key].replace(/\{(\w+)\}/g, (_, name) => values[name])
    }
    const context = await browser.newContext({ baseURL: base, timezoneId: 'UTC', colorScheme: 'light', reducedMotion: 'reduce' })
    await context.addInitScript((l) => {
      try {
        localStorage.setItem('zerostack.language', l)
      } catch {
        // The sandboxed site preview has no storage.
      }
    }, lang)
    const page = await context.newPage()
    page.setDefaultTimeout(15_000)
    const heading = (key) => expect(page.getByRole('heading', { name: t(key), exact: true }).first()).toBeVisible()
    const dialog = (name) => page.getByRole('dialog', { name, exact: true })
    const shoot = async (name) => {
      await page.mouse.move(0, 0)
      await page.waitForLoadState('networkidle')
      await page.evaluate(() => document.fonts.ready)
      await page.waitForTimeout(700)
      await checkPrivacy(page, `${name}-${lang}`)
      const webp = await toWebp(converter, await page.screenshot({ animations: 'disabled' }))
      writeFileSync(new URL(`${name}-${lang}.webp`, outDir), webp)
      console.log(`${name}-${lang}.webp ${Math.round(webp.length / 1024)} KB`)
    }

    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto('/')
    await expect(page.getByLabel(t('login.username'))).toBeVisible()
    await shoot('login')

    await page.getByLabel(t('login.username')).fill('admin')
    await page.getByLabel(t('login.password')).fill(password)
    await page.getByRole('button', { name: t('login.submit') }).click()
    await heading('nav.dashboard')
    if (!main.id) await fillPanel(context.request)
    await useSampleData(page)

    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/')
    await heading('nav.dashboard')
    await expect(page.locator('[data-bar]').first()).toBeVisible()
    await shoot('overview')

    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto('/sites')
    await heading('sites.title')
    await page.getByRole('button', { name: main.name, exact: true }).click()
    await expect(dialog(main.name)).toBeVisible()
    await shoot('site-summary')

    await dialog(main.name).getByRole('button', { name: t('site.files.desc') }).click()
    await expect(dialog(t('site.files')).getByText('index.html')).toBeVisible()
    await shoot('file-manager')

    await page.goto(`/sites?site=${main.id}&panel=forms`)
    await page.getByRole('button', { name: t('forms.turnstile.rowTitle') }).click()
    const turnstile = dialog(t('forms.turnstile.title'))
    await expect(turnstile.getByText(t('forms.turnstile.cloudflare.account', { account: account.account_label }))).toBeVisible()
    await turnstile.getByRole('button', { name: t('forms.turnstile.cloudflare.preview') }).click()
    await expect(turnstile.getByRole('region', { name: t('forms.turnstile.plan.title') })).toContainText('ZeroStack 1')
    await shoot('forms-turnstile')
    await context.close()
  }
} finally {
  await browser.close()
}
