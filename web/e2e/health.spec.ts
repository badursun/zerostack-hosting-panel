import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

test('site health strip, filter, check now and daily mail setting', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(180_000)
  const problems = watchConsole(page)
  const stamp = Date.now()
  const activeName = `Health Active ${info.project.name}`
  const suspendedName = `Health Suspended ${info.project.name}`
  const activeDomain = `health-a-${info.project.name}-${stamp}.example.com`
  const suspendedDomain = `health-s-${info.project.name}-${stamp}.example.com`
  await signIn(page)

  async function createSite(name: string, domain: string, suspend: boolean) {
    await page.getByRole('button', { name: 'New site' }).first().click()
    const newSite = page.getByRole('dialog', { name: 'New site' })
    await newSite.getByLabel('Site name').fill(name)
    await newSite.getByLabel('Domain').fill(domain)
    await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
    await newSite.getByRole('button', { name: 'Create site' }).click()
    await expect(newSite.getByText(`${name} is published.`)).toBeVisible({ timeout: 20_000 })
    await newSite.getByRole('button', { name: 'Open site' }).click()
    const site = page.getByRole('dialog', { name })
    await expect(site).toBeVisible()
    if (suspend) {
      await site.getByRole('button', { name: /^Subscription/ }).click()
      const subscription = page.getByRole('dialog', { name: 'Subscription' })
      await subscription.getByRole('button', { name: 'Suspend site', exact: true }).click()
      const confirm = page.getByRole('alertdialog', { name: 'Suspend site' })
      await confirm.getByLabel(/^Type .* to confirm/).fill(domain)
      await confirm.getByRole('button', { name: 'Suspend site' }).click()
      await expect(confirm).toBeHidden()
    }
    await page.goto('/sites')
    await expect(page.getByRole('heading', { name: 'Sites' })).toBeVisible()
  }

  await createSite(activeName, activeDomain, false)
  await createSite(suspendedName, suspendedDomain, true)
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Sites' })).toBeVisible()

  const strip = page.getByRole('region', { name: 'Site health' })
  await expect(strip).toBeVisible()
  // Check now queues the stored checks for active sites; the suspended site stays grey.
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/health/check') && r.request().method() === 'POST' && r.status() === 202),
    strip.getByRole('button', { name: 'Check now' }).click(),
  ])
  const attention = strip.getByRole('button', { name: /1 needs a look/ })
  await expect(attention).toBeVisible({ timeout: 40_000 })
  const neutral = strip.getByRole('button', { name: /1 paused or not checked/ })
  await expect(neutral).toBeVisible()

  // The attention segment filters to the active site and shows one short reason.
  await attention.click()
  await expect(attention).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByText(activeName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(suspendedName).filter({ visible: true })).toHaveCount(0)
  await expect(page.getByText('Domain does not reach the site').filter({ visible: true }).first()).toBeVisible()
  // The neutral segment filters to the suspended site; it is not counted as a problem.
  await neutral.click()
  await expect(neutral).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByText(suspendedName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(activeName).filter({ visible: true })).toHaveCount(0)
  // Clicking the same segment again clears the health filter.
  await neutral.click()
  await expect(neutral).toHaveAttribute('aria-pressed', 'false')
  await expect(page.getByText(activeName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(suspendedName).filter({ visible: true }).first()).toBeVisible()
  await page.screenshot({ path: info.outputPath('01-site-health.png'), animations: 'disabled' })

  // The daily health email is in E-mail settings and is off at first.
  await page.goto('/settings/mail')
  const toggle = page.getByRole('checkbox', { name: /Daily site health e-mail/ })
  await expect(toggle).not.toBeChecked()
  await toggle.click()
  await expect
    .poll(async () => {
      const r = await page.evaluate(async () => (await (await fetch('/api/mail/settings')).json()) as { health_daily_enabled?: boolean })
      return r.health_daily_enabled
    })
    .toBe(true)
  await expect(toggle).toBeChecked()
  await toggle.click()
  await expect
    .poll(async () => {
      const r = await page.evaluate(async () => (await (await fetch('/api/mail/settings')).json()) as { health_daily_enabled?: boolean })
      return r.health_daily_enabled
    })
    .toBe(false)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
