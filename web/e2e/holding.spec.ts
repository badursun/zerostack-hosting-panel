import { request as httpRequest } from 'node:http'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { expectOrigin, originGet, signIn, siteZip, watchConsole } from './helpers'

const originPort = Number(process.env.E2E_ORIGIN_PORT ?? 18581)

function originPost(host: string, path: string): Promise<{ status: number }> {
  return new Promise((resolve, reject) => {
    const req = httpRequest({ host: '127.0.0.1', port: originPort, path, method: 'POST', headers: { Host: host, 'Content-Type': 'application/x-www-form-urlencoded' } }, (res) => {
      res.resume()
      res.on('end', () => resolve({ status: res.statusCode ?? 0 }))
    })
    req.on('error', reject)
    req.end('name=x')
  })
}

test('holding pages: default, own page with logo, maintenance and suspended page', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(180_000)
  const problems = watchConsole(page)
  const domain = `holding-${info.project.name}-${Date.now()}.example.com`
  const name = `Holding ${info.project.name}`
  await signIn(page)

  // Settings → General: the single customer contact setting and the default holding page.
  await page.goto('/settings/general')
  await expect(page.getByRole('heading', { name: 'Default holding page' })).toBeVisible()
  await page.getByLabel('Name', { exact: true }).fill('Cedar Gallery')
  await page.getByLabel('Phone', { exact: true }).fill('+1 555 0100')
  await page.getByLabel('E-mail', { exact: true }).fill('hello@example.com')
  await page.getByLabel('Website', { exact: true }).fill('example.com')
  await page.getByRole('button', { name: 'Save contact details' }).click()
  await expect(page.getByText('Contact details saved.').last()).toBeVisible()

  await page.getByLabel('With contact details').check()
  await page.getByLabel('Title', { exact: true }).fill('Site closed for now')
  await page.getByLabel('Text', { exact: true }).fill('Please come back soon.')
  const settingsPreview = page.frameLocator('iframe[title="Holding page preview"]')
  await expect(settingsPreview.getByText('Site closed for now')).toBeVisible()
  await expect(settingsPreview.getByText('Cedar Gallery')).toBeVisible()
  await expect(settingsPreview.getByText('hello@example.com')).toBeVisible()
  await page.screenshot({ path: info.outputPath('01-settings-holding.png'), animations: 'disabled', fullPage: true })
  await page.getByRole('button', { name: 'Save default page' }).click()
  await expect(page.getByText('Default holding page saved.').last()).toBeVisible()

  // A site's own page: preview before switching on, logo upload, save.
  await page.goto('/')
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText(`${name} is published.`)).toBeVisible({ timeout: 20_000 })
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const siteSheet = page.getByRole('dialog', { name })
  await siteSheet.getByRole('button', { name: /Holding page/ }).click()
  const holding = page.getByRole('dialog', { name: 'Holding page' })
  await expect(holding.getByRole('checkbox', { name: /Use the default page/ })).toBeChecked()
  const preview = holding.frameLocator('iframe[title="Holding page preview"]')
  await expect(preview.getByText('Site closed for now')).toBeVisible()
  await expect(preview.getByText('Cedar Gallery')).toBeVisible()

  await holding.getByRole('checkbox', { name: /Use the default page/ }).uncheck()
  await holding.getByLabel('With logo').check()
  const logo = readFileSync(join(process.cwd(), 'src', 'assets', 'login.webp'))
  await holding.getByLabel('Logo', { exact: true }).setInputFiles({ name: 'logo.webp', mimeType: 'image/webp', buffer: logo })
  await expect(holding.getByText(/Logo added/)).toBeVisible()
  await holding.getByLabel('Title', { exact: true }).fill('Updating the site')
  await holding.getByLabel('Text', { exact: true }).fill('We are back shortly.')
  await expect(preview.getByText('Updating the site')).toBeVisible()
  await expect(preview.locator('img.logo')).toHaveCount(1)
  await expect(preview.locator('img.logo')).toHaveAttribute('src', /^data:image\/webp;base64,/)
  await page.screenshot({ path: info.outputPath('02-site-holding.png'), animations: 'disabled' })
  await holding.getByRole('button', { name: 'Save page' }).click()
  await expect(page.getByText('Holding page saved.').last()).toBeVisible()

  // Maintenance with an end: origin answers 503 with the custom page, Retry-After and no-store;
  // a form post is refused.
  // Tomorrow at 18:00, chosen in the calendar of the panel.
  const tomorrow = new Date(Date.now() + 24 * 60 * 60_000)
  await holding.getByLabel('End (optional)').click()
  const calendar = page.locator('.date-popover')
  if (tomorrow.getDate() === 1) await calendar.getByRole('button', { name: /next month/i }).click()
  await calendar.getByRole('button', { name: new RegExp(`\\b${tomorrow.toLocaleString('en', { month: 'long' })} ${tomorrow.getDate()}(st|nd|rd|th)?,`) }).click()
  await holding.getByRole('button', { name: 'Start maintenance' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Start maintenance' }).click()
  await expect(page.getByText('Maintenance started.').last()).toBeVisible()
  await expect(holding.getByText(/Maintenance ends/)).toBeVisible()
  await expectOrigin(
    domain,
    '/',
    (r) =>
      r.status === 503 &&
      r.headers['cache-control'] === 'no-store' &&
      !!r.headers['retry-after'] &&
      r.body.includes('Updating the site') &&
      r.body.includes('data:image/webp;base64,'),
  )
  const maintenance = await originGet(domain, '/')
  expect(Number(maintenance.headers['retry-after'])).toBeGreaterThan(0)
  expect(maintenance.body).not.toContain('Cedar Gallery')
  await page.screenshot({ path: info.outputPath('03-maintenance.png'), animations: 'disabled' })
  expect((await originPost(domain, '/contact')).status).toBe(405)

  // Ending maintenance brings the real site back.
  await holding.getByRole('button', { name: 'End maintenance' }).click()
  await expect(page.getByText('Maintenance ended.').last()).toBeVisible()
  await expectOrigin(domain, '/', (r) => r.status === 200 && r.body.includes(`<h1>${name}</h1>`))

  // Returning the site to the default page removes the override; the suspended page is then
  // the contact template with the installation's customer contact details.
  await holding.getByRole('checkbox', { name: /Use the default page/ }).check()
  await Promise.all([
    page.waitForResponse((r) => r.url().includes(`/api/sites/`) && r.url().endsWith('/holding') && r.request().method() === 'PUT'),
    holding.getByRole('button', { name: 'Save page' }).click(),
  ])
  await expect(preview.getByText('Site closed for now')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(holding).toBeHidden()
  await siteSheet.getByRole('button', { name: /^Subscription/ }).click()
  const subscription = page.getByRole('dialog', { name: 'Subscription' })
  await subscription.getByRole('button', { name: 'Suspend site', exact: true }).click()
  const suspend = page.getByRole('alertdialog', { name: 'Suspend site' })
  await suspend.getByLabel(/^Type .* to confirm/).fill(domain)
  await suspend.getByRole('button', { name: 'Suspend site' }).click()
  await expectOrigin(
    domain,
    '/',
    (r) =>
      r.status === 503 &&
      r.headers['cache-control'] === 'no-store' &&
      !!r.headers['retry-after'] &&
      r.body.includes('Site closed for now') &&
      r.body.includes('Cedar Gallery') &&
      r.body.includes('hello@example.com') &&
      !r.body.includes('Updating the site'),
  )
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
