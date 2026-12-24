import { expect, test } from '@playwright/test'
import { expectNoOverflow, signIn, siteZip, watchConsole } from './helpers'

test('site health signs, list filter, check now and daily mail setting', async ({ page }, info) => {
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

  // Check now queues the existing checks for active sites; the suspended site stays grey.
  await page.goto('/')
  const strip = page.getByRole('region', { name: 'Site health' })
  const queued = page.waitForResponse((r) => r.url().endsWith('/api/health/check'))
  await strip.getByRole('button', { name: 'Check now' }).click()
  expect((await queued).status()).toBe(202)
  // The toast sits right below the header (owner's choice: near the top, not lower down).
  const toast = page.locator('[aria-live="polite"] [role="status"]').filter({ hasText: 'Checking sites…' })
  await expect(toast).toBeVisible()
  const geometry = await page.evaluate(() => {
    const box = (el: Element | null) => {
      if (!el) return null
      const r = el.getBoundingClientRect()
      return { x: r.x, y: r.y, right: r.right, bottom: r.bottom }
    }
    return {
      toast: box(document.querySelector('[aria-live="polite"] [role="status"]')),
      header: box(document.querySelector('header')),
    }
  })
  expect(geometry.toast).not.toBeNull()
  expect(geometry.header).not.toBeNull()
  expect(geometry.toast!.y).toBeGreaterThanOrEqual(geometry.header!.bottom - 1)
  expect(geometry.toast!.y).toBeLessThanOrEqual(geometry.header!.bottom + 24)
  // It may lie over the page's top actions: a click or tap goes through it.
  {
    const through = await page.evaluate(() => {
      const el = document.querySelector('[aria-live="polite"] [role="status"]')!
      const r = el.getBoundingClientRect()
      return !el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2))
    })
    expect(through, 'a click on the toast reaches the page').toBe(true)
  }
  await expect
    .poll(
      async () =>
        page.evaluate(async (domain) => {
          const r = (await (await fetch('/api/health/sites')).json()) as { sites: { domain?: string; status: string; reason?: string }[] }
          const active = r.sites.find((s) => s.domain === domain)
          return active ? `${active.status}:${active.reason ?? ''}` : 'missing'
        }, activeDomain),
      { timeout: 40_000 },
    )
    .toBe('red:domain_unreachable')

  // The strip on the overview leads to the sites that need attention, each with one short reason.
  await expect(strip.getByRole('button', { name: 'Check now' })).toBeEnabled({ timeout: 20_000 })
  await expect(strip.getByRole('button', { name: /^\d+ paused$/ })).toBeVisible()
  await expect(strip.getByRole('button', { name: /not checked yet/ })).toHaveCount(0)
  await page.screenshot({ path: info.outputPath('00-overview.png'), animations: 'disabled' })
  await strip.getByRole('button', { name: /needs? attention/ }).click()
  await expect(page).toHaveURL(/\/sites\?show=attention$/)
  await expect(page.getByText(activeName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(suspendedName).filter({ visible: true })).toHaveCount(0)
  await expect(page.getByText('Domain does not reach the site').filter({ visible: true }).first()).toBeVisible()
  // Suspended sites have their own filter, and the older neutral link still shows them.
  await page.goto('/sites?show=paused')
  await expect(page.getByText(suspendedName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(activeName).filter({ visible: true })).toHaveCount(0)
  await page.goto('/sites?show=neutral')
  await expect(page.getByText(suspendedName).filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByText(activeName).filter({ visible: true })).toHaveCount(0)
  await page.goto('/sites')
  const search = page.getByRole('searchbox', { name: 'Search name or domain' })
  await search.fill(activeName)
  await expect(page.getByText(activeName).filter({ visible: true }).first()).toBeVisible()
  await search.fill(suspendedName)
  await expect(page.getByText(suspendedName).filter({ visible: true }).first()).toBeVisible()
  await search.fill('')
  // Long names and domains stay in their cell or row; the page itself hides what sticks out.
  await expectNoOverflow(page, 'site list')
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
