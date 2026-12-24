// Screenshot matrix of the panel for UI review; started by `make ui-shots LABEL=<label>`.
//
// Every screen and every site sheet and sub-sheet, in light and dark, on a desktop (1440) and a
// phone (390), into $UI_SHOTS_DIR/<label>/ (default .project/ui-shots, git-ignored). Each shot
// is taken whole: the page or the top sheet is stretched until nothing scrolls. index.html in
// $UI_SHOTS_DIR puts two labels side by side ("before" and "after" a UI change).
//
// A shot whose steps fail is still taken, as it stands, and marked failed in the manifest and
// the index, so a run never stops halfway. Nothing here changes the panel: sheets are opened,
// never confirmed. The sample data is the README's (screenshot-sample.mjs). The pictures stay on
// this computer, so unlike the README's they are not checked for local names and addresses.
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { account, base, chromium, expect, fillPanel, main, password, samples, toWebp, useSampleData } from './screenshot-sample.mjs'

const label = process.env.UI_SHOTS_LABEL || 'before'
if (!/^[\w.-]+$/.test(label)) throw new Error(`label "${label}": use letters, digits, ".", "-" or "_"`)
const root = resolve(process.env.UI_SHOTS_DIR || '.project/ui-shots')
const langs = (process.env.UI_SHOTS_LANGS || 'en').split(',').filter(Boolean)
const only = process.env.UI_SHOTS_ONLY ? new RegExp(process.env.UI_SHOTS_ONLY) : null
const devices = {
  desktop: { viewport: { width: 1440, height: 900 } },
  phone: { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
}
const themes = ['light', 'dark']
// The tallest picture: a sheet or page longer than this is cut (and the shot says so).
const maxHeight = 8000

const site = () => `/sites?site=${main.id}`
const panel = (name, extra = '') => `${site()}&panel=${name}${extra}`

/**
 * The matrix. `url` is opened first, then `steps` run with the helpers below. Labels come from
 * the locale files by key, so the same list works before and after a restyle.
 */
const shots = [
  // Before signing in.
  { name: 'auth-login', title: 'Sign in', anonymous: true, url: '/' },
  { name: 'auth-setup', title: 'First setup (administrator)', anonymous: true, url: '/', session: { authenticated: false, setup_required: true } },
  { name: 'auth-onboarding', title: 'First steps after setup', url: '/', session: { onboarding: true } },

  // Pages.
  { name: 'page-overview', title: 'Overview', url: '/', steps: (h) => h.heading('nav.dashboard') },
  { name: 'page-sites', title: 'Sites', url: '/sites', steps: (h) => h.heading('sites.title') },
  { name: 'page-sites-filtered', title: 'Sites, filtered by health', url: '/sites?show=fine', steps: (h) => h.heading('sites.title') },
  { name: 'page-audit', title: 'Audit log', url: '/audit', steps: (h) => h.heading('nav.audit') },
  { name: 'page-mail-log', title: 'E-mail log', url: '/mail-log', steps: (h) => h.heading('nav.mailLog') },
  ...['appearance', 'general', 'security', 'git', 'mail', 'backups', 'cloudflare', 'update', 'server'].map((s) => ({
    name: `settings-${s}`,
    title: `Settings: ${s}`,
    url: `/settings/${s}`,
  })),

  // Sheets opened from the settings.
  { name: 'settings-git-add', title: 'Settings: connect a Git account', url: '/settings/git', steps: (h) => h.press('account.git.add') },
  { name: 'settings-mail-add', title: 'Settings: add a mail service', url: '/settings/mail', steps: (h) => h.press('mail.service.add', { then: 'menuitem' }) },
  { name: 'settings-backups-storage', title: 'Settings: connect backup storage', url: '/settings/backups', steps: (h) => h.press('storage.add') },
  { name: 'settings-cloudflare-add', title: 'Settings: add a Cloudflare account', url: '/settings/cloudflare', steps: (h) => h.press('cloudflare.addAccount') },

  // The new-site sheet.
  { name: 'site-new', title: 'New site', url: '/sites?new=1', steps: (h) => h.sheet() },

  // The site sheet and everything opened from it.
  { name: 'site', title: 'Site sheet', url: site, steps: (h) => h.sheet() },
  { name: 'site-rename', title: 'Site: rename', url: site, steps: (h) => h.press('site.more', { item: 'site.rename' }) },
  { name: 'site-domains', title: 'Domains and SSL', url: () => panel('domains'), steps: (h) => h.sheet() },
  { name: 'site-domains-add', title: 'Domains: add an address', url: () => panel('domains'), steps: (h) => h.press('domains.add') },
  { name: 'site-domains-change', title: 'Domains: change domain', url: () => panel('domains'), steps: (h) => h.press('domains.change') },
  { name: 'site-domains-cloudflare', title: 'Domains: Cloudflare', url: () => panel('domains'), steps: (h) => h.press('settings.nav.cloudflare') },
  {
    name: 'site-domains-cloudflare-attack',
    title: 'Cloudflare: under attack mode',
    url: () => panel('domains'),
    steps: async (h) => (await h.press('settings.nav.cloudflare'), h.press('cloudflare.attack.title')),
  },
  {
    name: 'site-domains-cloudflare-bot',
    title: 'Cloudflare: bot protection',
    url: () => panel('domains'),
    steps: async (h) => (await h.press('settings.nav.cloudflare'), h.press('cloudflare.bot.title')),
  },
  { name: 'site-subscription', title: 'Subscription', url: () => panel('subscription'), steps: (h) => h.sheet() },
  { name: 'site-subscription-suspend', title: 'Subscription: suspend', url: () => panel('subscription'), steps: (h) => h.press('site.suspend') },
  { name: 'site-subscription-delete', title: 'Subscription: delete site', url: () => panel('subscription'), steps: (h) => h.press('site.delete', { last: true }) },
  { name: 'site-forms', title: 'Forms and e-mail', url: () => panel('forms'), steps: (h) => h.sheet() },
  ...[
    ['receive', 'forms.receive.title', 'Receive messages'],
    ['connect', 'forms.connect.title', 'Connect forms'],
    ['manual', 'forms.manual.title', 'Add manually'],
    ['messages', 'forms.messages.title', 'Messages'],
    ['turnstile', 'forms.turnstile.rowTitle', 'Turnstile protection'],
    ['settings', 'forms.settings.title', 'Settings'],
    ['test', 'forms.test.title', 'Send a test message'],
  ].map(([part, key, title]) => ({ name: `site-forms-${part}`, title: `Forms: ${title}`, url: () => panel('forms'), steps: (h) => h.press(key) })),
  { name: 'site-holding', title: 'Holding page', url: () => panel('holding'), steps: (h) => h.sheet() },
  { name: 'site-files', title: 'Files', url: () => panel('files'), steps: (h) => h.sheet() },
  { name: 'site-editor', title: 'Editor (index.html)', url: () => panel('files', '&file=%2Findex.html'), steps: (h) => h.editor() },
  { name: 'site-replace', title: 'Replace content', url: () => panel('replace'), steps: (h) => h.sheet() },
  { name: 'site-git', title: 'Deploy from Git', url: () => panel('git'), steps: (h) => h.sheet() },
  { name: 'site-releases', title: 'Releases', url: () => panel('releases'), steps: (h) => h.sheet() },
  { name: 'site-redirects', title: 'Redirects', url: () => panel('redirects'), steps: (h) => h.sheet() },
  { name: 'site-performance', title: 'Performance & optimization', url: () => panel('performance'), steps: (h) => h.sheet() },
  ...[
    ['analysis', 'performance.analysis.title', 'Analyze'],
    ['images', 'images.title', 'Images to WebP'],
    ['minify', 'minify.title', 'Minify code'],
    ['optimize', 'performance.optimize.title', 'Optimize'],
    ['loadtest', 'performance.loadtest.title', 'Load test'],
  ].map(([part, key, title]) => ({
    name: `site-performance-${part}`,
    title: `Performance: ${title}`,
    url: () => panel('performance'),
    steps: (h) => h.press(key),
  })),
]

/** Cloudflare protection (attack mode, bot protection), off: sample data only these sheets read. */
async function useProtectionSample(page) {
  const zone = { zone_id: 'sample', zone_name: 'example.com', ...account }
  const off = { available: true, reason: '', missing_permission: '', enabled: false, enabled_at: 0 }
  await page.route(
    (url) => url.pathname === `/api/sites/${main.id}/cloudflare/protection`,
    (route) =>
      route.fulfill({
        json: {
          configured: true,
          optional_missing_permissions: [],
          attack: {
            ...off,
            partial: false,
            effective: false,
            zones: [{ ...zone, domains: [{ domain: main.domain, proxied: true }], enabled: false, effective: false, enabled_at: 0, old_security_level: '', zone_security_level: 'medium' }],
            unmatched_domains: [],
          },
          bot: {
            ...off,
            ...zone,
            plan: 'free',
            enabled_externally: false,
            managed_by_us: false,
            zone_sites: samples.map((s) => ({ id: s.id, name: s.name, domains: [s.domain] })),
            panel_affected: true,
            panel_host: 'panel.example.com',
          },
        },
      }),
  )
}

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/** What a shot's steps may do. Every wait is bounded, so a missing control fails the shot only. */
function helpers(page, t) {
  // Only the top sheet is modal; the count of every sheet tells that a new one opened.
  const dialogs = page.locator('[role="dialog"], [role="alertdialog"]')
  const top = page.locator('[role="dialog"][aria-modal="true"], [role="alertdialog"]').last()
  const settle = async () => {
    await page.waitForLoadState('networkidle').catch(() => {})
    await page.evaluate(() => document.fonts.ready)
    await page.waitForTimeout(400)
  }
  const h = {
    heading: (key) => expect(page.getByRole('heading', { name: t(key), exact: true }).first()).toBeVisible(),
    /** Waits for a sheet to be open and loaded. */
    sheet: async () => {
      await expect(top).toBeVisible()
      await expect(top.locator('[aria-busy="true"]')).toHaveCount(0, { timeout: 15_000 }).catch(() => {})
      await settle()
    },
    /** Clicks the button (or row) whose name starts with the text of `key`, in the top sheet if one is open. */
    // `then` clicks the first item of a menu that opens; `item` the menu item named by that key.
    press: async (key, { then, item, last } = {}) => {
      await settle()
      const before = await dialogs.count()
      const scope = before > 0 ? top : page
      const buttons = scope.getByRole('button', { name: new RegExp(`^\\s*${escape(t(key))}`) })
      const target = last ? buttons.last() : buttons.first()
      await target.scrollIntoViewIfNeeded()
      await target.click()
      if (then) await page.getByRole(then).first().click()
      if (item) await page.getByRole('menuitem', { name: t(item), exact: true }).click()
      await expect.poll(() => dialogs.count(), { timeout: 5_000 }).toBeGreaterThan(before)
      await h.sheet()
    },
    editor: async () => {
      await h.sheet()
      await expect(page.locator('.monaco-editor').first()).toBeVisible({ timeout: 20_000 })
      await settle()
    },
  }
  return h
}

/** Stretches the viewport until the top sheet (or the page) has nothing left to scroll. */
async function wholeHeight(page, viewport) {
  const extra = await page.evaluate(() => {
    const sheets = document.querySelectorAll('[role="dialog"][aria-modal="true"], [role="alertdialog"]')
    const scope = sheets.length ? sheets[sheets.length - 1] : document.body
    let most = sheets.length ? 0 : document.documentElement.scrollHeight - window.innerHeight
    for (const el of scope.querySelectorAll('*')) {
      if (!el.clientHeight || !/(auto|scroll)/.test(getComputedStyle(el).overflowY)) continue
      most = Math.max(most, el.scrollHeight - el.clientHeight)
    }
    return Math.max(0, most)
  })
  return Math.min(viewport.height + extra, maxHeight)
}

function commit() {
  try {
    const head = execFileSync('git', ['rev-parse', '--short', 'HEAD'], { encoding: 'utf8' }).trim()
    // Only changes to the panel itself count; this script's own folder does not.
    const dirty = execFileSync('git', ['status', '--porcelain', '--', 'web/src', 'internal'], { encoding: 'utf8' }).trim()
    return dirty ? `${head}+uncommitted` : head
  } catch {
    return 'unknown'
  }
}

const outDir = join(root, label)
rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })
const manifest = { label, commit: commit(), taken_at: new Date().toISOString(), shots: [] }
const selected = shots.filter((s) => !only || only.test(s.name))

const browser = await chromium.launch()
try {
  const converter = await browser.newPage()
  let signedIn = null
  for (const lang of langs) {
    const texts = JSON.parse(readFileSync(new URL(`../web/src/locales/${lang}.json`, import.meta.url), 'utf8'))
    const t = (key) => {
      if (!texts[key]) throw new Error(`${lang}.json has no ${key}`)
      return texts[key].replace(/\{\w+\}/g, '')
    }
    for (const [device, deviceOptions] of Object.entries(devices)) {
      for (const theme of themes) {
        const options = { baseURL: base, timezoneId: 'UTC', locale: lang, colorScheme: theme, reducedMotion: 'reduce', ...deviceOptions }
        if (!signedIn) {
          // Signs in once and fills the panel; every later context reuses the cookie.
          const context = await browser.newContext(options)
          const page = await context.newPage()
          await page.goto('/')
          await page.getByLabel(t('login.username')).fill('admin')
          await page.getByLabel(t('login.password')).fill(password)
          await page.getByRole('button', { name: t('login.submit') }).click()
          await expect(page.getByRole('heading', { name: t('nav.dashboard'), exact: true }).first()).toBeVisible()
          await fillPanel(context.request)
          signedIn = await context.storageState()
          await context.close()
        }
        const contexts = {
          anonymous: await browser.newContext(options),
          signedIn: await browser.newContext({ ...options, storageState: signedIn }),
        }
        for (const context of Object.values(contexts)) {
          await context.addInitScript((l) => {
            try {
              localStorage.setItem('zerostack.language', l)
            } catch {
              // The sandboxed site preview has no storage.
            }
          }, lang)
        }
        for (const shot of selected) {
          const file = `${shot.name}.${device}.${theme}.${lang}.webp`
          const entry = { name: shot.name, title: shot.title, device, theme, lang, file, ok: true }
          const page = await contexts[shot.anonymous ? 'anonymous' : 'signedIn'].newPage()
          page.setDefaultTimeout(10_000)
          try {
            if (!shot.anonymous) await useSampleData(page)
            if (!shot.anonymous) await useProtectionSample(page)
            if (shot.session) {
              await page.route(
                (url) => url.pathname === '/api/session',
                async (route) => {
                  const real = shot.anonymous ? {} : await (await route.fetch()).json()
                  return route.fulfill({ json: { ...real, ...shot.session } })
                },
              )
            }
            await page.goto(typeof shot.url === 'function' ? shot.url() : shot.url)
            await page.waitForLoadState('networkidle').catch(() => {})
            if (shot.steps) await shot.steps(helpers(page, t))
            else await page.waitForTimeout(600)
          } catch (error) {
            entry.ok = false
            entry.error = String(error.message || error).split('\n')[0].slice(0, 300)
          }
          try {
            await page.mouse.move(0, 0)
            await page.evaluate(() => document.fonts.ready)
            await page.waitForTimeout(300)
            const viewport = deviceOptions.viewport
            const height = await wholeHeight(page, viewport)
            entry.cut = height >= maxHeight
            if (height > viewport.height) {
              await page.setViewportSize({ width: viewport.width, height })
              await page.waitForTimeout(400)
            }
            const webp = await toWebp(converter, await page.screenshot({ animations: 'disabled' }), 0.9)
            writeFileSync(join(outDir, file), webp)
            entry.width = viewport.width
            entry.height = height
          } catch (error) {
            entry.ok = false
            entry.file = null
            entry.error = `${entry.error ? entry.error + '; ' : ''}no picture: ${String(error.message || error).split('\n')[0]}`
          }
          await page.close()
          manifest.shots.push(entry)
          console.log(`${entry.ok ? 'ok  ' : 'FAIL'} ${file}${entry.error ? ` - ${entry.error}` : ''}`)
        }
        await contexts.anonymous.close()
        await contexts.signedIn.close()
      }
    }
  }
} finally {
  await browser.close()
}

writeFileSync(join(outDir, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
writeIndex()
const failed = manifest.shots.filter((s) => !s.ok)
console.log(`\n${manifest.shots.length - failed.length}/${manifest.shots.length} shots in ${outDir}`)
console.log(`compare: ${join(root, 'index.html')}`)
if (failed.length) console.log(`${failed.length} failed; see the manifest and the index (marked "failed")`)

/** Rewrites index.html with every label found in the folder; the page compares any two. */
function writeIndex() {
  const labels = readdirSync(root, { withFileTypes: true })
    .filter((d) => d.isDirectory() && existsSync(join(root, d.name, 'manifest.json')))
    .map((d) => JSON.parse(readFileSync(join(root, d.name, 'manifest.json'), 'utf8')))
    .sort((a, b) => a.taken_at.localeCompare(b.taken_at))
  const data = JSON.stringify(labels).replace(/</g, '\\u003c')
  writeFileSync(join(root, 'index.html'), indexPage(data))
}

function indexPage(data) {
  return `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>ZeroStack UI shots</title>
<style>
  :root { color-scheme: light dark; font: 14px/1.4 system-ui, sans-serif; }
  body { margin: 0; }
  header { position: sticky; top: 0; z-index: 1; display: flex; flex-wrap: wrap; gap: 12px; align-items: center; padding: 10px 16px; background: Canvas; border-bottom: 1px solid #8884; }
  header label { display: flex; gap: 6px; align-items: center; }
  main { padding: 16px; display: grid; gap: 28px; }
  section h2 { font-size: 15px; margin: 0 0 8px; }
  section h2 small { font-weight: normal; opacity: .65; margin-left: 8px; }
  .pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; align-items: start; }
  .pair.one { grid-template-columns: 1fr; }
  figure { margin: 0; min-width: 0; }
  figcaption { font-size: 12px; opacity: .75; margin-bottom: 4px; }
  figure img { display: block; max-width: 100%; border: 1px solid #8886; }
  .phone figure img { max-width: 390px; }
  .missing { padding: 24px; border: 1px dashed #8888; opacity: .7; }
  .failed { color: #c33; }
  .meta { opacity: .65; }
</style>
<header>
  <strong>UI shots</strong>
  <label>A <select id="a"></select></label>
  <label>B <select id="b"></select></label>
  <label>Device <select id="device"><option>desktop</option><option>phone</option></select></label>
  <label>Theme <select id="theme"><option>light</option><option>dark</option></select></label>
  <label>Language <select id="lang"></select></label>
  <label>Filter <input id="filter" placeholder="name contains"></label>
  <span id="meta" class="meta"></span>
</header>
<main id="list"></main>
<script>
const labels = ${data}
const $ = (id) => document.getElementById(id)
const params = new URLSearchParams(location.hash.slice(1))
const names = labels.map((l) => l.label)
for (const id of ['a', 'b']) {
  $(id).append(new Option('(none)', ''))
  for (const n of names) $(id).append(new Option(n, n))
}
const langs = [...new Set(labels.flatMap((l) => l.shots.map((s) => s.lang)))]
for (const l of langs) $('lang').append(new Option(l, l))
$('a').value = params.get('a') ?? (names.includes('before') ? 'before' : names[0] ?? '')
$('b').value = params.get('b') ?? (names.filter((n) => n !== $('a').value).pop() ?? '')
for (const id of ['device', 'theme', 'lang', 'filter']) if (params.get(id)) $(id).value = params.get(id)

function figure(label, shot) {
  const f = document.createElement('figure')
  const cap = document.createElement('figcaption')
  if (!shot) {
    cap.textContent = label + ': no such shot'
    const div = document.createElement('div')
    div.className = 'missing'
    div.textContent = 'missing'
    f.append(cap, div)
    return f
  }
  cap.textContent = label + (shot.ok ? '' : ' - failed: ' + shot.error) + (shot.cut ? ' (cut)' : '')
  if (!shot.ok) cap.className = 'failed'
  f.append(cap)
  if (shot.file) {
    const a = document.createElement('a')
    a.href = encodeURIComponent(label) + '/' + encodeURIComponent(shot.file)
    a.target = '_blank'
    const img = document.createElement('img')
    img.loading = 'lazy'
    img.src = a.href
    img.alt = shot.title
    a.append(img)
    f.append(a)
  }
  return f
}

function render() {
  const pick = { a: $('a').value, b: $('b').value, device: $('device').value, theme: $('theme').value, lang: $('lang').value, filter: $('filter').value }
  location.hash = new URLSearchParams(pick).toString()
  const chosen = [pick.a, pick.b].filter(Boolean).map((n) => labels.find((l) => l.label === n))
  $('meta').textContent = chosen.map((l) => l.label + ' @ ' + l.commit + ', ' + l.taken_at.slice(0, 16).replace('T', ' ')).join('  |  ')
  const find = (l, name) => l.shots.find((s) => s.name === name && s.device === pick.device && s.theme === pick.theme && s.lang === pick.lang)
  const order = []
  for (const l of chosen) for (const s of l.shots) if (!order.includes(s.name)) order.push(s.name)
  const list = $('list')
  list.replaceChildren()
  list.className = pick.device
  for (const name of order) {
    if (pick.filter && !name.includes(pick.filter)) continue
    const shots = chosen.map((l) => find(l, name))
    const title = shots.find(Boolean)?.title ?? name
    const section = document.createElement('section')
    const h = document.createElement('h2')
    h.textContent = title
    const small = document.createElement('small')
    small.textContent = name
    h.append(small)
    const pair = document.createElement('div')
    pair.className = 'pair' + (chosen.length < 2 ? ' one' : '')
    chosen.forEach((l, i) => pair.append(figure(l.label, shots[i])))
    section.append(h, pair)
    list.append(section)
  }
}
for (const id of ['a', 'b', 'device', 'theme', 'lang']) $(id).addEventListener('change', render)
$('filter').addEventListener('input', render)
render()
</script>
</html>
`
}
