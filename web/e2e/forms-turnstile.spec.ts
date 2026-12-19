import { expect, test } from '@playwright/test'
import { strToU8, zipSync } from 'fflate'
import { signIn, watchConsole } from './helpers'

test('turnstile: set up a shared widget with Cloudflare, then enter manual keys and test them', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(60_000)
  page.setDefaultTimeout(10_000)
  const problems = watchConsole(page)
  const domain = `turnstile-${info.project.name}-${Date.now()}.example.com`
  const applicable: unknown[] = []
  const tested: unknown[] = []
  const status = {
    domains: [domain],
    enabled: false,
    site_key: '',
    secret_set: false,
    problem: '',
    cloudflare: { configured: true, ready: true, account_id: 'cf_1', account_label: 'Demo Cloudflare', missing_permissions: [] },
  }
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile$/, async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(status) })
      return
    }
    await route.continue()
  })
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile\/preview$/, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        confirm: 'c1',
        account_id: 'cf_1',
        account_label: 'Demo Cloudflare',
        action: 'create_widget',
        widget_name: 'ZeroStack 1',
        widget_sitekey: '',
        new_widget: true,
        old_domains: [],
        new_domains: [domain],
        added_domains: [domain],
        removed_domains: [],
      }),
    })
  })
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile\/apply$/, async (route) => {
    applicable.push(route.request().postDataJSON())
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ ...status, enabled: true, site_key: '0xNEW1', secret_set: true }),
    })
  })
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile\/test$/, async (route) => {
    tested.push(route.request().postDataJSON())
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) })
  })
  try {
    await signIn(page)
    await page.getByRole('button', { name: 'New site' }).first().click()
    const create = page.getByRole('dialog', { name: 'New site' })
    await create.getByLabel('Site name').fill('Turnstile')
    await create.getByLabel('Domain').fill(domain)
    await create.locator('input[type="file"]').first().setInputFiles({
      name: 'site.zip',
      mimeType: 'application/zip',
      buffer: Buffer.from(zipSync({ 'index.html': strToU8('<!doctype html><html lang="en"><body><form data-zerostack-form><input name="message"><button>Send</button></form></body></html>') })),
    })
    await create.getByRole('button', { name: 'Create site' }).click()
    await create.getByRole('button', { name: 'Open site' }).click({ timeout: 20_000 })
    const overview = page.getByRole('dialog', { name: 'Turnstile', exact: true })
    await overview.getByRole('button', { name: /Forms and e-mail/ }).click()
    const forms = page.getByRole('dialog', { name: 'Forms and e-mail' })

    // One click through the connected account: preview, ask, apply.
    await forms.getByRole('button', { name: /Turnstile protection/ }).click()
    const sheet = page.getByRole('dialog', { name: 'Turnstile protection' })
    await expect(sheet.getByText('Connected account: Demo Cloudflare')).toBeVisible()
    await sheet.getByRole('button', { name: 'Preview setup' }).click()
    const plan = sheet.getByRole('region', { name: 'What will change' })
    await expect(plan).toContainText('ZeroStack 1')
    await expect(plan).toContainText(`Added: ${domain}`)
    await page.screenshot({ path: info.outputPath('turnstile-plan.png'), animations: 'disabled' })
    // No box sticks out of the one around it.
    const wide = await sheet.locator('section section, section dl, section p, section button').evaluateAll((all) =>
      all.filter((e) => e.getBoundingClientRect().right > e.parentElement!.closest('section')!.getBoundingClientRect().right).map((e) => e.textContent),
    )
    expect(wide).toEqual([])
    await sheet.getByRole('button', { name: 'Use this widget' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm.getByText('Use Turnstile widget ZeroStack 1?')).toBeVisible()
    await confirm.getByRole('button', { name: 'Use this widget' }).click()
    await expect(page.getByText('Turnstile is on.')).toBeVisible()
    await expect(sheet).toBeHidden()
    expect(applicable).toEqual([{ confirm: 'c1' }])
    await page.screenshot({ path: info.outputPath('turnstile-cloudflare.png') })

    // Manual keys: test the secret with Cloudflare, save, and the row shows it is on.
    await forms.getByRole('button', { name: /Turnstile protection/ }).click()
    await expect(sheet.getByText('Set it up by hand')).toBeVisible()
    await sheet.getByLabel('Site key').fill('0xMANUAL')
    await sheet.getByLabel('Secret key').fill('manual-secret')
    await sheet.getByRole('button', { name: 'Test key' }).click()
    await expect(page.getByText('The secret key works.')).toBeVisible()
    expect(tested).toEqual([{ site_key: '0xMANUAL', secret: 'manual-secret' }])
    await sheet.getByRole('button', { name: 'Save keys' }).click()
    await expect(page.getByText('Turnstile settings saved.')).toBeVisible()
    await expect(sheet).toBeHidden()
    await expect(forms.getByRole('button', { name: /Turnstile protection/ })).toContainText('On')
    await page.screenshot({ path: info.outputPath('turnstile-manual.png') })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(problems).toEqual([])
  } finally {
    // Nothing shared with other tests: this test's Cloudflare account was a page route only.
  }
})
