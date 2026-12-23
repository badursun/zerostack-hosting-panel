import { expect, test, type Page } from '@playwright/test'
import { strToU8, zipSync } from 'fflate'
import { signIn, siteZip } from './helpers'

async function csrf(page: Page): Promise<string> {
  return page.evaluate(async () => ((await (await fetch('/api/session')).json()) as { csrf_token?: string }).csrf_token ?? '')
}

async function createSite(page: Page, name: string, domain: string, buffer: Buffer, filename = 'site.zip'): Promise<string> {
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: filename, mimeType: 'application/zip', buffer })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText('is published.')).toBeVisible({ timeout: 60_000 })
  await sheet.getByRole('button', { name: 'Done' }).click()
  const id = await page.evaluate(async (siteName) => {
    const data = (await (await fetch('/api/sites')).json()) as { sites: { id: string; name: string }[] }
    return data.sites.find((s) => s.name === siteName)?.id ?? ''
  }, name)
  expect(id).not.toBe('')
  return id
}

test('closing the new-site sheet during publishing asks, cancels the creation and a retry makes one site', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  test.setTimeout(180_000)
  const stamp = Date.now()
  const domain = `cancel-create-${stamp}.example.com`
  const name = `Cancel create ${stamp}`
  const files: Record<string, Uint8Array> = { 'index.html': strToU8('<!doctype html><title>Cancel</title>') }
  for (let i = 0; i < 50; i++) files[`pages/p${String(i).padStart(4, '0')}.html`] = strToU8(`<!doctype html><title>Page ${i}</title><p>page ${i}</p>`)
  const big = Buffer.from(zipSync(files))

  await signIn(page)
  // The test server (ZEROSTACK_TEST_HOLDS) keeps this publish waiting after its first stored file
  // until the browser cancels, so the cancel always arrives during publishing, before the commit.
  // Only this first request is held; the retry below publishes normally.
  let held = false
  await page.route('**/api/sites', async (route) => {
    if (held || route.request().method() !== 'POST') return route.continue()
    held = true
    await route.continue({ headers: { ...route.request().headers(), 'x-zerostack-test-hold': 'publish' } })
  })
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'big.zip', mimeType: 'application/zip', buffer: big })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText('Checking and publishing…')).toBeVisible({ timeout: 20_000 })

  await sheet.getByRole('button', { name: 'Close' }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toContainText('Upload in progress')
  await expect(confirm).toContainText('The upload is still running. If you stop before publishing starts, the site will not be created. If publishing has already started, the site may still be created; the panel will tell you the result.')
  await expect(confirm.getByRole('button', { name: 'Keep uploading' })).toBeVisible()
  await confirm.getByRole('button', { name: 'Cancel upload' }).click()
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeHidden({ timeout: 20_000 })

  // The cancelled request must not leave a site behind.
  const listed = await page.evaluate(async (d) => {
    const data = (await (await fetch('/api/sites')).json()) as { sites: { domains: { name: string }[] }[] }
    return data.sites.filter((s) => s.domains.some((x) => x.name === d)).length
  }, domain)
  expect(listed).toBe(0)

  // Retrying in the same sheet makes exactly one site.
  await createSite(page, name, domain, siteZip(name))
  const count = await page.evaluate(async (d) => {
    const data = (await (await fetch('/api/sites')).json()) as { sites: { domains: { name: string }[] }[] }
    return data.sites.filter((s) => s.domains.some((x) => x.name === d)).length
  }, domain)
  expect(count).toBe(1)
})

test('a file over the upload limit is refused before the request, with its size and the limit', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  test.setTimeout(60_000)
  await signIn(page)
  // Present a small installation limit so the browser-side check can be exercised without a large file.
  await page.route('**/api/system', async (route) => {
    const res = await route.fetch()
    const json = (await res.json()) as Record<string, unknown>
    json.max_upload = 1024
    await route.fulfill({ response: res, json })
  })
  await page.goto('/sites')
  let uploads = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().endsWith('/api/sites')) uploads += 1
  })
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill('Too big')
  await sheet.getByLabel('Domain').fill(`too-big-${Date.now()}.example.com`)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'big.zip', mimeType: 'application/zip', buffer: Buffer.alloc(2048, 1) })
  await expect(sheet.getByText(/The file is .*2.*kB.*limit is .*1.*kB/)).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Create site' })).toBeDisabled()
  expect(uploads).toBe(0)
  await page.unroute('**/api/system')
})

test('a failed test e-mail shows a human reason and keeps raw technical text under details', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  test.setTimeout(60_000)
  await signIn(page)
  await page.goto('/settings/mail')
  const token = await csrf(page)

  const configured = await page.evaluate(async (t) => {
    const current = (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string }
    const res = await fetch('/api/mail/settings', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t },
      credentials: 'same-origin',
      body: JSON.stringify({
        version: current.version ?? '',
        primary: 'smtp',
        fallback_enabled: false,
        digest_enabled: true,
        health_daily_enabled: false,
        recipients: ['ops@example.com'],
        retention_days: 180,
        language: 'auto',
        form_mails_per_hour: 60,
        form_mails_per_day: 500,
        smtp: { host: '127.0.0.1', port: 2525, username: '', tls: 'none', from: 'no-reply@example.com', password: '' },
        resend: { from: '', api_key: '' },
      }),
    })
    return res.status
  }, token)
  expect(configured).toBe(200)

  const raw = 'greeting: read tcp: i/o timeout'
  await page.route('**/api/mail/test', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ outcome: 'transient', provider: 'smtp', reason: 'timeout', error: raw }),
    }),
  )
  try {
    await page.reload()
    const row = page.getByRole('listitem').filter({ hasText: 'SMTP' })
    await row.getByRole('button', { name: 'Test', exact: true }).click()
    const sheet = page.getByRole('dialog', { name: 'Test SMTP' })
    await sheet.getByRole('button', { name: 'Send test e-mail' }).click()
    await expect(sheet.getByText('The mail server did not answer in time.')).toBeVisible()
    await expect(sheet.getByText(/Try again\. If it keeps timing out, check the server address and port\./)).toBeVisible()
    // Raw technical text is folded away until asked for.
    await expect(sheet.getByText(raw)).not.toBeVisible()
    await sheet.getByText('Technical details').click()
    await expect(sheet.getByText(raw)).toBeVisible()
  } finally {
    await page.unroute('**/api/mail/test')
    await page
      .evaluate(async (t) => {
        const current = (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string; primary?: string }
        if (current.primary === 'smtp') {
          await fetch('/api/mail/services/smtp', {
            method: 'DELETE',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t },
            credentials: 'same-origin',
            body: JSON.stringify({ version: current.version ?? '' }),
          })
        }
      }, token)
      .catch(() => undefined)
    const leftover = await page.evaluate(async () => (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string; primary?: string })
    if (leftover.primary) {
      await page
        .evaluate(async ({ t, version }) => {
          await fetch('/api/mail/settings', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t },
            credentials: 'same-origin',
            body: JSON.stringify({
              version,
              primary: '',
              fallback_enabled: false,
              digest_enabled: true,
              health_daily_enabled: false,
              recipients: [],
              retention_days: 180,
              language: 'auto',
              form_mails_per_hour: 60,
              form_mails_per_day: 500,
              smtp: { host: '', port: 587, username: '', tls: 'starttls', from: '', password: '' },
              resend: { from: '', api_key: '' },
            }),
          })
        }, { t: token, version: leftover.version ?? '' })
        .catch(() => undefined)
    }
  }
})
