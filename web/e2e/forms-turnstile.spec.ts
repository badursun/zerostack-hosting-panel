import { expect, test } from '@playwright/test'
import { strToU8, zipSync } from 'fflate'
import { expectNoOverflow, signIn, watchConsole } from './helpers'

test('turnstile: set up a shared widget with Cloudflare, then enter manual keys and test them', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(60_000)
  page.setDefaultTimeout(10_000)
  const problems = watchConsole(page)
  const domain = `turnstile-${info.project.name}-${Date.now()}.example.com`
  const applicable: unknown[] = []
  const tested: unknown[] = []
  let previewAttempts = 0
  let releasePreview: (() => void) | null = null
  let releaseApply: (() => void) | null = null
  const previewGate = new Promise<void>((resolve) => (releasePreview = resolve))
  const applyGate = new Promise<void>((resolve) => (releaseApply = resolve))
  const status = {
    domains: [domain],
    enabled: false,
    site_key: '',
    secret_set: false,
    problem: '',
    cloudflare: { configured: true, ready: true, account_id: 'cf_1', account_label: 'Demo Cloudflare', missing_permissions: [] },
  }
  const plan = {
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
  }
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile$/, async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(status) })
      return
    }
    await route.continue()
  })
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile\/preview$/, async (route) => {
    previewAttempts += 1
    if (previewAttempts === 1) {
      await previewGate
      await route.fulfill({
        status: 422,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'forms.turnstile_no_space', params: { max: 20 } } }),
      })
      return
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(plan) })
  })
  await page.route(/\/api\/sites\/[^/]+\/forms\/turnstile\/apply$/, async (route) => {
    applicable.push(route.request().postDataJSON())
    await applyGate
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        ...status,
        enabled: true,
        site_key: '0xNEW1',
        secret_set: true,
        assignment: { account_id: 'cf_1', account_label: 'Demo Cloudflare', widget_name: 'ZeroStack 1', sitekey: '0xNEW1', managed: true },
      }),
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
    // Forms are off on a new site: say so and lead to turning them on.
    await expect(sheet.getByText('Forms are off for this site. Turnstile cannot check visitors until forms are on.')).toBeVisible()
    await sheet.getByRole('button', { name: 'Turn on forms' }).click()
    const receive = page.getByRole('dialog', { name: 'Receive messages' })
    await expect(receive).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(receive).toBeHidden()
    await expect(sheet).toBeHidden()
    await forms.getByRole('button', { name: /Turnstile protection/ }).click()
    await expect(sheet).toBeVisible()
    await expect(sheet.getByText('Connected account: Demo Cloudflare')).toBeVisible()

    // A slow preview shows progress, ignores a second click and keeps its plan area; an error stays for retry.
    await sheet.getByRole('button', { name: 'Preview setup' }).click()
    const checking = sheet.getByRole('button', { name: 'Checking Cloudflare…' })
    await expect(checking).toBeVisible()
    await expect(checking).toBeDisabled()
    await expect(checking).toHaveAttribute('aria-busy', 'true')
    const planRegion = sheet.getByRole('region', { name: 'What will change' })
    await expect(planRegion).toHaveAttribute('aria-busy', 'true')
    await checking.dispatchEvent('click')
    expect(previewAttempts).toBe(1)
    releasePreview!()
    await expect(sheet.getByRole('alert')).toContainText('All 20 Turnstile widgets of the connected Cloudflare account are in use. Free a widget or use a manual key.')
    await expect(sheet.getByRole('button', { name: 'Preview setup' })).toBeEnabled()
    await expect(planRegion).toHaveCount(0)
    await sheet.getByRole('button', { name: 'Preview setup' }).click()
    const planTable = planRegion.getByRole('table', { name: 'What will change' })
    await expect(planTable).toBeVisible()
    await expect(planRegion).toContainText('Demo Cloudflare')
    await expect(planTable).toContainText('ZeroStack 1')
    await expect(planTable).toContainText(domain)
    await page.screenshot({ path: info.outputPath('turnstile-plan.png'), animations: 'disabled' })
    await expectNoOverflow(sheet, 'Turnstile plan')

    // Applying waits in the confirm button, ignores a second click, and leaves the sheet open with the result.
    await sheet.getByRole('button', { name: 'Use this widget' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm.getByText('Use Turnstile widget ZeroStack 1?')).toBeVisible()
    await confirm.getByRole('button', { name: 'Use this widget' }).click()
    const applying = confirm.getByRole('button', { name: 'Creating widget…' })
    await expect(applying).toBeVisible()
    await expect(applying).toBeDisabled()
    await expect(applying).toHaveAttribute('aria-busy', 'true')
    await applying.dispatchEvent('click')
    releaseApply!()
    await expect(sheet.getByText('Turnstile is on.')).toBeVisible()
    await expect(sheet).toBeVisible()
    await expect(page.getByRole('alertdialog')).toBeHidden()
    await expect(sheet.getByText('ZeroStack 1')).toBeVisible()
    await expect(sheet.locator('code').filter({ hasText: domain })).toBeVisible()
    await expect(sheet.getByText('Forms are off for this site. Turnstile cannot check visitors until forms are on.')).toBeVisible()
    await expect(page.getByText('Turnstile is on.')).toHaveCount(1)
    expect(applicable).toEqual([{ confirm: 'c1' }])
    await page.screenshot({ path: info.outputPath('turnstile-cloudflare.png'), animations: 'disabled' })
    status.enabled = true
    status.site_key = '0xNEW1'
    status.secret_set = true
    await sheet.getByRole('button', { name: 'Done' }).click()
    await expect(sheet).toBeHidden()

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
    await page.screenshot({ path: info.outputPath('turnstile-manual.png'), animations: 'disabled' })

    // The stored secret shows on the empty input itself; FormsSheet also says forms are off.
    status.enabled = true
    status.site_key = '0xMANUAL'
    status.secret_set = true
    await expect(forms.getByText('Forms are off for this site. Turnstile cannot check visitors until forms are on.')).toBeVisible()
    await forms.getByRole('button', { name: /Turnstile protection/ }).click()
    const secretInput = sheet.getByLabel('Secret key')
    await expect(secretInput).toHaveValue('')
    await expect(secretInput).toHaveAttribute('placeholder', '•••••••••••• · saved')
    await expect(sheet.getByText('Type a new value to replace it.')).toBeVisible()
    // The placeholder fits the input on every size; nothing of it is cut off.
    const fits = await secretInput.evaluate((el: HTMLInputElement) => {
      const css = getComputedStyle(el)
      const ctx = document.createElement('canvas').getContext('2d')!
      ctx.font = css.font
      const room = el.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight)
      return { text: ctx.measureText(el.placeholder).width, room }
    })
    expect(fits.text, `placeholder ${JSON.stringify(fits)}`).toBeLessThanOrEqual(fits.room)
    await expect(sheet.getByText('A secret key is saved. Leave empty to keep it.')).toHaveCount(0)
    await secretInput.scrollIntoViewIfNeeded()
    await page.screenshot({ path: info.outputPath('turnstile-saved-key.png'), animations: 'disabled' })
    await page.keyboard.press('Escape')
    await expect(sheet).toBeHidden()
    await forms.getByRole('button', { name: 'Turn on forms' }).click()
    await expect(page.getByRole('dialog', { name: 'Receive messages' })).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(problems).toEqual([])
  } finally {
    // Nothing shared with other tests: this test's Cloudflare account was a page route only.
  }
})
