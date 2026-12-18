import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

test('cloudflare shortcuts in the site summary', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const domain = `shortcut-${info.project.name}-${Date.now()}.example.com`
  const name = `Shortcut ${info.project.name}`
  let purged = false
  const area = { id: 'z1', name: 'example.com', account_id: 'cf_1', account_label: 'Production' }
  await page.route('**/api/system', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ proxy: 'none', public_ips: ['192.0.2.10'] }),
    })
  })
  await page.route('**/api/sites/*/cloudflare', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        configured: true,
        auto_purge: false,
        domains: [
          {
            domain,
            zone_found: true,
            zone_id: 'z1',
            zone_name: 'example.com',
            account_label: 'Production',
            proxied: true,
            ssl_mode: 'strict',
            warnings: [],
          },
        ],
        missing_permissions: [],
        account_problems: [],
        ...(purged ? { last_purge: { at: Date.now(), status: 'accepted' } } : {}),
        certificate_available: false,
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/purge', async (route) => {
    purged = true
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: [domain], accepted: true }],
        unmatched: [],
        account_problems: [],
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/dns/preview*', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        domain,
        zone: area,
        current: [],
        desired: [{ type: 'A', name: domain, content: '192.0.2.10', ttl: 1, proxied: false }],
        changes: [],
        has_changes: false,
        confirm: 'token',
      }),
    })
  })

  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('is published.')).toBeVisible()
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const site = page.getByRole('dialog', { name, exact: true })
  await expect(site).toBeVisible()

  const section = site.getByRole('region', { name: 'Cloudflare' })
  await expect(section).toBeVisible()
  await expect(section).toContainText('Proxied through Cloudflare')
  await expect(section).toContainText('SSL: Full (strict)')
  await expect(section).toContainText('Not cleared yet.')
  await expect(section).toContainText('DNS does not point to this server yet.')
  const fix = section.getByRole('button', { name: 'Fix DNS' })
  await expect(fix).toBeEnabled()
  await expect(fix).toHaveAttribute('data-variant', 'default')
  await page.screenshot({ path: info.outputPath('01-shortcuts-summary.png') })

  await section.getByRole('button', { name: 'Clear cache' }).click()
  await expect(section.getByText(`example.com: purged ${domain}`)).toBeVisible()

  await section.getByRole('button', { name: 'All' }).click()
  const cloud = page.getByRole('dialog', { name: 'Cloudflare', exact: true })
  await expect(cloud.getByText('Zone: example.com · Production')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(cloud).toBeHidden()

  await fix.click()
  const dns = page.getByRole('dialog', { name: 'Fix DNS in Cloudflare' })
  await expect(dns.getByText('Cloudflare DNS records already match this server.')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dns).toBeHidden()

  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
