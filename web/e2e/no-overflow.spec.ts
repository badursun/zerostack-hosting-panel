import { expect, test, type Locator } from '@playwright/test'
import { request as httpRequest } from 'node:http'
import { expectNoOverflow, signIn, siteZip, watchConsole } from './helpers'

const formsPort = Number(process.env.E2E_FORMS_PORT ?? 18582)

/** A visitor's form post without JavaScript: no token, so it waits in quarantine. */
function postQuarantine(host: string, address: string, fields: Record<string, string>) {
  return new Promise<number>((resolve, reject) => {
    const body = new URLSearchParams(fields).toString()
    const req = httpRequest(
      {
        host: '127.0.0.1',
        port: formsPort,
        path: '/_zerostack/form',
        method: 'POST',
        headers: {
          Host: host,
          'X-Forwarded-For': address,
          Origin: `https://${host}`,
          'Content-Type': 'application/x-www-form-urlencoded',
          'Content-Length': Buffer.byteLength(body),
          Accept: 'application/json',
        },
      },
      (res) => {
        res.resume()
        res.on('end', () => resolve(res.statusCode ?? 0))
      },
    )
    req.on('error', reject)
    req.end(body)
  })
}

function ymd(offsetDays: number): string {
  const d = new Date()
  d.setDate(d.getDate() + offsetDays)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

function longName(prefix: string, fill: string): string {
  return prefix.padEnd(60, fill).slice(0, 60)
}

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

test('every page and sheet holds a 60-character name and long domain in Turkish', async ({ page }, info) => {
  test.skip(!['desktop', 'tablet', 'phone-360'].includes(info.project.name), 'desktop, tablet and phone-360 are enough')
  test.setTimeout(180_000)
  page.setDefaultTimeout(10_000)
  const problems = watchConsole(page)
  const activeAddress = info.project.name === 'desktop' ? '203.0.113.41' : '203.0.113.42'

  // Both passes run the whole tour: normal letter spacing, then a wider one to catch overflow
  // that only shows with Linux fonts.
  await page.addInitScript(() => {
    window.addEventListener('DOMContentLoaded', () => {
      try {
        if (localStorage.getItem('zerostack.test.wide-letters') !== '1') return
      } catch {
        return
      }
      const style = document.createElement('style')
      style.textContent = '*, *::before, *::after { letter-spacing: 0.06em !important; }'
      document.head.appendChild(style)
    })
  })
  await signIn(page)
  // The whole tour runs in Turkish.
  await page.evaluate(() => localStorage.setItem('zerostack.language', 'tr'))
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Siteler' })).toBeVisible()

  const origin = new URL(page.url()).origin
  const apiHeaders = async () => {
    const session = (await (await page.request.get('/api/session')).json()) as { csrf_token: string }
    return { 'X-CSRF-Token': session.csrf_token, Origin: origin }
  }
  const nameA = longName('Çok uzun isimli müşteri sitesi 2026 deneme ', 'A')
  const nameB = longName('Bakımda uzun isimli müşteri sitesi kaydı ', 'B')
  const longContactName = 'Çok uzun isimli müşteri iletişim sorumlusu ve galeri yöneticisi'
  const suffix = info.project.name.replace(/[^a-z0-9]/g, '-')
  const domainA = `uzun-alan-adi-${suffix}-${'a'.repeat(30)}.example.com`
  const domainB = `uzun-alan-adi-${suffix}-${'b'.repeat(30)}.example.com`
  expect(nameA).toHaveLength(60)
  expect(nameB).toHaveLength(60)

  async function createSite(name: string, domain: string, opens: string, expires: string) {
    const res = await page.request.post('/api/sites', {
      headers: await apiHeaders(),
      multipart: {
        name,
        domain,
        opens_on: opens,
        expires_on: expires,
        file: { name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) },
      },
    })
    expect(res.status(), await res.text()).toBe(201)
    return ((await res.json()) as { site: { id: string } }).site.id
  }

  const siteA = await createSite(nameA, domainA, '2020-01-01', '2020-12-31')
  const siteB = await createSite(nameB, domainB, ymd(-30), ymd(365))

  // Site A: an expired site with forms on, a message waiting in quarantine and an own holding page.
  const formsCurrent = (await (await page.request.get(`/api/sites/${siteA}/forms`)).json()) as { version?: string }
  let res = await page.request.put(`/api/sites/${siteA}/forms`, {
    headers: await apiHeaders(),
    data: { version: formsCurrent.version ?? '', enabled: true, recipients: ['owner@example.com'] },
  })
  expect(res.status(), await res.text()).toBe(200)
  const holdingCurrent = (await (await page.request.get(`/api/sites/${siteA}/holding`)).json()) as { holding?: { version?: string } }
  res = await page.request.put(`/api/sites/${siteA}/holding`, {
    headers: await apiHeaders(),
    data: {
      version: holdingCurrent.holding?.version ?? '',
      use_default: false,
      page: {
        template: 'contact',
        title: 'Bakım çalışması nedeniyle sitemiz kısa süreliğine hizmet veremeyecek',
        text: 'Güncelleme yapıyoruz. Lütfen daha sonra tekrar deneyin ve bizi aramaktan çekinmeyin. Bu metin uzun bir satırda da sorun çıkarmamalı.',
      },
    },
  })
  expect(res.status(), await res.text()).toBe(200)
  const settingsCurrent = (await (await page.request.get('/api/settings')).json()) as { version?: string }
  res = await page.request.put('/api/settings', {
    headers: await apiHeaders(),
    data: {
      version: settingsCurrent.version ?? '',
      contact_details: {
        name: longContactName,
        phone: '+90 212 000 00 00',
        email: 'iletisim@example.com',
        website: 'https://example.com/galeri',
      },
    },
  })
  expect(res.status(), await res.text()).toBe(200)
  expect(
    await postQuarantine(domainA, activeAddress, {
      email: 'uzun-bir-ziyaretci-adresi@example.com',
      message: `Bu mesaj çok uzun bir kelime içeriyor: ${'A'.repeat(160)}`,
      _zs_page: `/cok-uzun-sayfa-yolu-${'x'.repeat(80)}`,
    }),
  ).toBe(200)
  await expect
    .poll(async () => {
      const r = await page.request.get(`/api/sites/${siteA}/forms`)
      const body = (await r.json()) as { counts?: { quarantine?: number } }
      return body.counts?.quarantine ?? 0
    })
    .toBeGreaterThanOrEqual(1)

  // Site B is in maintenance until tomorrow.
  res = await page.request.post(`/api/sites/${siteB}/state`, {
    headers: await apiHeaders(),
    data: { state: 'maintenance', maintenance_until: new Date(Date.now() + 24 * 3600_000).toISOString() },
  })
  expect(res.status(), await res.text()).toBe(200)

  // Check now makes the broken domain of site A a red health sign on the overview.
  res = await page.request.post('/api/health/check', { headers: await apiHeaders(), data: {} })
  expect(res.status(), await res.text()).toBe(202)
  await expect
    .poll(
      async () => {
        const r = await page.request.get('/api/health/sites')
        const body = (await r.json()) as { sites: { site_id: string; status: string }[] }
        return body.sites.find((s) => s.site_id === siteA)?.status ?? ''
      },
      { timeout: 40_000 },
    )
    .toBe('red')

  const settle = async () => {
    await expect(page.locator('[data-sheet-content][aria-busy="true"]')).toHaveCount(0, { timeout: 15_000 })
    await page.waitForTimeout(120)
  }
  let wide = false
  const audit = async (label: string) => {
    await expectNoOverflow(page, `${wide ? 'wide ' : ''}${label}`)
  }
  const closeSub = async (sub: Locator, name: string) => {
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog', { name, exact: true })).toBeHidden()
    await expect(sub).toBeHidden()
  }

  for (const widePass of [false, true]) {
    wide = widePass
    await page.evaluate((on) => {
      if (on) localStorage.setItem('zerostack.test.wide-letters', '1')
      else localStorage.removeItem('zerostack.test.wide-letters')
    }, widePass)

    // Pages.
    await page.goto('/')
    if (wide) expect(await page.evaluate(() => getComputedStyle(document.body).letterSpacing)).not.toBe('normal')
    await expect(page.getByRole('heading', { name: 'Genel bakış' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Site sağlığı' })).toBeVisible()
    await audit('overview')

    // The side menu stays in its box on desktop and opens from the header on a phone.
    if (['desktop', 'tablet'].includes(info.project.name)) {
      const menu = page.locator('[data-slot="sidebar-inner"]').first()
      await expect(menu).toBeVisible()
      await expectNoOverflow(menu, 'side menu')
    } else {
      await page.getByRole('button', { name: 'Yan menüyü aç/kapat' }).click()
      const menu = page.locator('[data-slot="sidebar"][data-mobile="true"]')
      await expect(menu).toBeVisible()
      await expect(menu.getByRole('link', { name: 'Siteler' })).toBeVisible()
      await page.waitForTimeout(300)
      await expectNoOverflow(menu, 'mobile side menu')
      await page.keyboard.press('Escape')
      await expect(menu).toBeHidden()
    }

    await page.goto('/sites')
    await expect(page.getByRole('heading', { name: 'Siteler' })).toBeVisible()
    await expect(page.getByText(nameA).filter({ visible: true }).first()).toBeVisible()
    await audit('sites')
    await page.goto('/sites?show=attention')
    await expect(page.getByText(nameA).filter({ visible: true }).first()).toBeVisible()
    await audit('sites attention filter')
    await page.goto('/sites?show=neutral')
    await expect(page.getByText(nameB).filter({ visible: true }).first()).toBeVisible()
    await audit('sites neutral filter')

    // New site sheet in its validation error state.
    await page.goto('/sites?new=1')
    const newSite = page.getByRole('dialog', { name: 'Yeni site', exact: true })
    await expect(newSite).toBeVisible()
    await newSite.locator('#site-name').fill(nameA)
    await newSite.locator('#site-domain').fill('boşluk lu alan adı')
    await newSite.locator('#site-domain').blur()
    await expect(newSite.locator('#site-domain-error')).toBeVisible()
    await audit('new site error')
    await page.keyboard.press('Escape')
    await expect(newSite).toBeHidden()

    // The site overview sheet itself, before any panel is stacked on it.
    for (const [siteId, name, label] of [
      [siteA, nameA, 'site overview expired'],
      [siteB, nameB, 'site overview maintenance'],
    ] as const) {
      await page.goto(`/sites?site=${siteId}`)
      const overview = page.getByRole('dialog', { name, exact: true })
      await expect(overview).toBeVisible()
      await settle()
      await audit(label)
    }

    // Every site panel with the long name/domain; site A is expired with a message, site B is in maintenance.
    const panels: [string, string, string][] = [
      ['domains', 'Alan adları ve SSL', ''],
      ['subscription', 'Abonelik', ''],
      ['holding', 'Bekletme sayfası', ''],
      ['files', 'Dosyalar', ''],
      ['replace', 'İçeriği değiştir', ''],
      ['redirects', 'Yönlendirmeler', ''],
      ['releases', 'Sürümler', ''],
      ['git', "Git'ten yayınla", ''],
    ]
    for (const siteId of [siteA, siteB]) {
      for (const [panel, title] of panels) {
        if (siteId === siteB && !['subscription', 'holding'].includes(panel)) continue
        await page.goto(`/sites?site=${siteId}&panel=${panel}`)
        const sheet = page.getByRole('dialog', { name: title, exact: true })
        await expect(sheet).toBeVisible({ timeout: 10_000 })
        await settle()
        await audit(`${panel} ${siteId === siteA ? 'expired' : 'maintenance'}`)
        if (panel === 'domains') {
          await sheet.getByRole('button', { name: 'Adres ekle' }).click()
          const add = page.getByRole('dialog', { name: 'Adres ekle', exact: true })
          await expect(add).toBeVisible()
          await audit('domains add sheet')
          await closeSub(add, 'Adres ekle')
          await sheet.getByRole('button', { name: 'Alan adını değiştir' }).click()
          const change = page.getByRole('dialog', { name: 'Alan adını değiştir', exact: true })
          await expect(change).toBeVisible()
          await audit('domains change sheet')
          await closeSub(change, 'Alan adını değiştir')
        }
        if (panel === 'holding' && siteId === siteA) {
          await sheet.getByRole('button', { name: 'Bakımı başlat' }).click()
          const confirm = page.getByRole('alertdialog', { name: 'Bakımı başlat' })
          await expect(confirm).toBeVisible()
          await audit('holding start confirm')
          await confirm.getByRole('button', { name: 'Vazgeç' }).click()
          await expect(confirm).toBeHidden()
        }
      }
    }

    // Editor sheet: the code editor itself is the one skipped scroll area.
    await page.goto(`/sites?site=${siteA}&panel=files&file=/index.html`)
    const editor = page.getByRole('dialog', { name: '/index.html', exact: true })
    await expect(editor).toBeVisible({ timeout: 15_000 })
    await expect(page.locator('.monaco-editor').first()).toBeVisible({ timeout: 20_000 })
    await audit('editor')
    await page.keyboard.press('Escape')
    await expect(editor).toBeHidden()

    // Forms and all its sub-sheets: a filled message list/detail, settings, receive, connect and Turnstile.
    await page.route(`**/api/sites/${siteA}/forms/turnstile`, async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          domains: [domainA],
          enabled: false,
          site_key: '',
          secret_set: true,
          problem: '',
          cloudflare: { configured: true, ready: true, account_id: 'cf_1', account_label: 'Example Cloudflare', missing_permissions: [] },
        }),
      })
    })
    await page.route(`**/api/sites/${siteA}/forms/turnstile/preview`, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          confirm: 'c1',
          account_id: 'cf_1',
          account_label: 'Example Cloudflare',
          action: 'create_widget',
          widget_name: 'ZeroStack 1',
          widget_sitekey: '',
          new_widget: true,
          old_domains: [],
          new_domains: [domainA],
          added_domains: [domainA],
          removed_domains: [],
        }),
      })
    })
    await page.goto(`/sites?site=${siteA}&panel=forms`)
    const forms = page.getByRole('dialog', { name: 'Formlar ve e-posta', exact: true })
    await expect(forms).toBeVisible()
    await settle()
    await audit('forms')
    await forms.getByRole('button', { name: /^Elle ekle/ }).click()
    const manualForm = page.getByRole('dialog', { name: 'Elle ekle', exact: true })
    await expect(manualForm).toBeVisible()
    await audit('forms add manually')
    await closeSub(manualForm, 'Elle ekle')
    for (const [row, title, label] of [
      ['Mesajları al', 'Mesajları al', 'forms receive'],
      ['Formları bağla', 'Formları bağla', 'forms connect'],
      ['Turnstile koruması', 'Turnstile koruması', 'forms turnstile'],
      ['Ayarlar', 'Ayarlar', 'forms settings'],
    ] as const) {
      await forms.getByRole('button', { name: new RegExp('^' + escapeRe(row)) }).click()
      const sub = page.getByRole('dialog', { name: title, exact: true })
      await expect(sub).toBeVisible()
      await settle()
      await audit(label)
      if (row === 'Turnstile koruması') {
        await expect(sub.getByLabel('Gizli anahtar')).toHaveAttribute('placeholder', /kayıtlı/)
        await sub.getByRole('button', { name: 'Kurulumu önizle' }).click()
        const plan = page.getByRole('region', { name: 'Ne değişecek' })
        await expect(plan).toContainText('ZeroStack 1')
        await audit('forms turnstile plan')
      }
      await closeSub(sub, title)
    }
    await forms.getByRole('button', { name: /^Mesajlar( |$)/ }).click()
    const messages = page.getByRole('dialog', { name: 'Mesajlar', exact: true })
    await expect(messages).toBeVisible()
    const firstMessage = messages.getByRole('list', { name: 'Mesajlar' }).getByRole('button').first()
    await expect(firstMessage).toBeVisible()
    await settle()
    await audit('forms messages')
    await firstMessage.click()
    const message = page.getByRole('dialog', { name: 'Mesaj', exact: true })
    await expect(message).toBeVisible()
    await settle()
    await audit('form message detail')
    await page.keyboard.press('Escape')
    await expect(message).toBeHidden()
    await page.keyboard.press('Escape')
    await expect(messages).toBeHidden()
    await page.unroute(`**/api/sites/${siteA}/forms/turnstile`)
    await page.unroute(`**/api/sites/${siteA}/forms/turnstile/preview`)

    // Performance and all its sub-sheets.
    await page.goto(`/sites?site=${siteA}&panel=performance`)
    const perf = page.getByRole('dialog', { name: 'Performans ve iyileştirme', exact: true })
    await expect(perf).toBeVisible()
    await settle()
    await audit('performance')
    for (const [title, label] of [
      ['Analiz ve öneriler', 'performance analysis'],
      ['Görselleri WebP yap', 'performance images'],
      ['Kodu küçült', 'performance minify'],
      ['İyileştir', 'performance optimize'],
      ['Yük testi', 'performance loadtest'],
    ] as const) {
      await perf.getByRole('button', { name: new RegExp('^' + escapeRe(title)) }).click()
      const sub = page.getByRole('dialog', { name: title, exact: true })
      await expect(sub).toBeVisible()
      await settle()
      await audit(label)
      await closeSub(sub, title)
    }

    // Settings pages, each in the panel language (Turkish), and their sheets.
    for (const [section, label] of [
      ['appearance', 'settings appearance'],
      ['general', 'settings general'],
      ['security', 'settings security'],
      ['server', 'settings server'],
    ] as const) {
      await page.goto(`/settings/${section}`)
      await expect(page.locator('[data-slot="settings-card"]').first()).toBeVisible()
      await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0)
      if (section === 'general') await expect(page.locator('#contact-name')).toHaveValue(longContactName)
      if (section === 'security') await expect(page.locator('#audit-retention-days')).toBeEnabled()
      if (section === 'server') await expect(page.getByText('Sürüm', { exact: true })).toBeVisible()
      await audit(label)
    }
    await page.route('**/api/update', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          mode: 'in-app',
          version: 'v0.1.0',
          image_version: 'v0.1.0-rc.1',
          platform: 'linux/amd64',
          supported: true,
          reason: '',
          can_apply: true,
          prereleases: false,
          checked_at: Date.now() - 5 * 60_000,
          check_error: '',
          available: true,
          available_reason: '',
          release: {
            version: 'v0.2.0',
            changelog: '## Değişiklikler\n\n- Uzun bir değişiklik notu: ' + 'düzeltme '.repeat(20),
            published_at: '2026-12-10T10:00:00Z',
            asset_size: 12_582_912,
            min_updatable_from: 'v0.1.0',
            schema_version: 21,
          },
          trial: false,
          blocked: [],
          rollback: { available: false, version: '', snapshot: '' },
          job: { id: 0, state: '', version: '', error: '' },
        }),
      })
    })
    await page.goto('/settings/update')
    await expect(page.getByText('Yeni sürüm v0.2.0')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Nasıl düzeltilir' })).toBeVisible()
    await audit('settings update')
    await page.getByRole('button', { name: /v0\.2\.0 sürümüne güncelle/ }).click()
    const updateSheet = page.getByRole('dialog', { name: 'v0.2.0 sürümüne güncelle', exact: true })
    await expect(updateSheet).toBeVisible()
    await audit('update sheet')
    await closeSub(updateSheet, 'v0.2.0 sürümüne güncelle')
    await page.unroute('**/api/update')
    await page.goto('/settings/general')
    await expect(page.locator('iframe[title="Bekletme sayfası önizlemesi"]')).toBeVisible()
    await audit('holding preview')

    await page.goto('/settings/git')
    await expect(page.getByRole('button', { name: 'Hesap bağla' })).toBeVisible()
    await audit('settings git')
    await page.getByRole('button', { name: 'Hesap bağla' }).click()
    const gitSheet = page.getByRole('dialog', { name: 'Hesap bağla', exact: true })
    await expect(gitSheet).toBeVisible()
    await audit('git account sheet')
    await closeSub(gitSheet, 'Hesap bağla')

    await page.goto('/settings/mail')
    await expect(page.getByRole('button', { name: 'Servis ekle' })).toBeVisible()
    await settle()
    await audit('settings mail')
    for (const provider of ['SMTP', 'Resend']) {
      await page.getByRole('button', { name: 'Servis ekle' }).click()
      await page.getByRole('menuitem', { name: provider, exact: true }).click()
      const mailSheet = page.getByRole('dialog', { name: provider, exact: true })
      await expect(mailSheet).toBeVisible()
      await audit(`mail ${provider} sheet`)
      await closeSub(mailSheet, provider)
    }
    await page.route('**/api/mail/settings', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          primary: 'smtp',
          fallback_enabled: false,
          digest_enabled: false,
          health_daily_enabled: false,
          recipients: ['owner@example.com'],
          retention_days: 30,
          language: 'auto',
          smtp: {
            configured: true,
            host: 'smtp.example.com',
            port: 587,
            username: 'owner@example.com',
            tls: 'starttls',
            from: 'Example <noreply@example.com>',
            password_set: true,
            password_hint: '••••abcd',
          },
          resend: { configured: true, from: 'Example <noreply@example.com>', api_key_set: true, api_key_hint: '••••wxyz' },
        }),
      })
    })
    await page.goto('/settings/mail')
    for (const provider of ['SMTP', 'Resend']) {
      const row = page.locator(`li[aria-label="${provider}"]`)
      await expect(row).toBeVisible()
      await row.getByRole('button', { name: 'Düzenle' }).click()
      const mailSheet = page.getByRole('dialog', { name: provider, exact: true })
      await expect(mailSheet).toBeVisible()
      await expect(mailSheet.getByLabel(provider === 'SMTP' ? 'Parola' : 'API anahtarı')).toHaveAttribute('placeholder', /kayıtlı/)
      await audit(`mail ${provider} stored`)
      await closeSub(mailSheet, provider)
    }
    await page.unroute('**/api/mail/settings')

    await page.goto('/settings/backups')
    await expect(page.getByRole('button', { name: 'Yedek deposu bağla' })).toBeVisible()
    await audit('settings backups')
    await page.getByRole('button', { name: 'Yedek deposu bağla' }).click()
    const storageSheet = page.getByRole('dialog', { name: 'Yedek deposu bağla', exact: true })
    await expect(storageSheet).toBeVisible()
    await audit('storage sheet')
    await closeSub(storageSheet, 'Yedek deposu bağla')
    await page.route('**/api/backups', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          configured: true,
          source: 'panel',
          storage: {
            endpoint: 'https://example.r2.cloudflarestorage.com',
            region: 'auto',
            bucket: 'example-backups',
            prefix: 'zerostack',
            access_key: 'EXAMPLEKEY',
          },
          time: '03:00',
          keep: 7,
          runs: [],
          snapshots: [],
        }),
      })
    })
    await page.goto('/settings/backups')
    await expect(page.getByRole('button', { name: 'Değiştir' })).toBeVisible()
    await audit('settings backups stored')
    await page.getByRole('button', { name: 'Değiştir' }).click()
    const storedStorage = page.getByRole('dialog', { name: 'Değiştir', exact: true })
    await expect(storedStorage).toBeVisible()
    await expect(storedStorage.getByLabel('Secret Access Key')).toHaveAttribute('placeholder', /kayıtlı/)
    await audit('storage sheet stored')
    await closeSub(storedStorage, 'Değiştir')
    await page.unroute('**/api/backups')

    await page.goto('/settings/cloudflare')
    await expect(page.getByRole('button', { name: 'Hesap ekle' })).toBeVisible()
    await audit('settings cloudflare')
    await page.getByRole('button', { name: 'Hesap ekle' }).click()
    const cloudflareSheet = page.getByRole('dialog', { name: 'Cloudflare hesabı ekle', exact: true })
    await expect(cloudflareSheet).toBeVisible()
    await audit('cloudflare account sheet')
    await closeSub(cloudflareSheet, 'Cloudflare hesabı ekle')

    // Audit and e-mail log pages, with the first entry's sheet.
    await page.goto('/audit')
    await expect(page.getByRole('heading', { name: 'Denetim kaydı', exact: true })).toBeVisible()
    await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0)
    await audit('audit page')
    await page.getByRole('button', { name: 'Ayrıntılar' }).first().click()
    await expect(page.getByRole('dialog')).toBeVisible()
    await audit('audit entry sheet')
    await page.goto('/mail-log')
    await expect(page.getByRole('heading', { name: 'E-posta günlüğü', exact: true })).toBeVisible()
    await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0)
    await audit('mail log page')
  }

  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  expect(problems).toEqual([])
})
