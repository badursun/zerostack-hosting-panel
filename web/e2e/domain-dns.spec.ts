import { expect, test, type Page } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

/** Creates a site from a ZIP and returns the sheet's DNS step. The server answers domain lookups
 * through the local responder in scripts/e2e-dns.py, so every result is fixed per domain name. */
async function createSite(page: Page, name: string, domain: string) {
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText(`${name} is published.`)).toBeVisible()
  return sheet.getByRole('region', { name: 'DNS and SSL' })
}

/** Removes a site these tests made so the shared test server keeps the same list for later specs. */
async function removeSite(page: Page, name: string) {
  await page.evaluate(async (siteName) => {
    const session = (await (await fetch('/api/session')).json()) as { csrf_token?: string }
    const headers = { 'Content-Type': 'application/json', 'X-CSRF-Token': session.csrf_token ?? '' }
    const list = (await (await fetch('/api/sites')).json()) as { sites: { id: string; name: string }[] }
    const site = list.sites.find((s) => s.name === siteName)
    if (!site) return
    await fetch(`/api/sites/${site.id}/state`, { method: 'POST', headers, body: JSON.stringify({ state: 'suspended' }) })
    await fetch(`/api/sites/${site.id}`, { method: 'DELETE', headers, body: JSON.stringify({ confirm: siteName }) })
  }, name)
}

test('a domain pointing here is shown as connected', async ({ page }, info) => {
  const problems = watchConsole(page)
  const domain = `dns-ok-${info.project.name}-${Date.now()}.example.com`
  const name = `DNS ok ${info.project.name}`
  await signIn(page)
  try {
    const setup = await createSite(page, name, domain)
    await expect(setup.getByRole('button', { name: 'DNS: DNS points to this server.' })).toBeVisible({ timeout: 25_000 })
    await expect(setup.getByRole('button', { name: 'Check now' })).toBeEnabled({ timeout: 25_000 })
    await expect(setup).not.toContainText('has not been checked')
    expect(problems).toEqual([])
  } finally {
    await removeSite(page, name).catch(() => undefined)
  }
})

test('a failed DNS lookup says it will retry and then checks again by itself', async ({ page }, info) => {
  const problems = watchConsole(page)
  const domain = `dns-retry-${info.project.name}-${Date.now()}.example.com`
  const name = `DNS retry ${info.project.name}`
  await signIn(page)
  try {
    const setup = await createSite(page, name, domain)
    await expect(setup.getByRole('button', { name: 'DNS: DNS could not be checked right now. It will be checked again automatically.' })).toBeVisible({ timeout: 25_000 })
    // No click: the panel checks again on its own and the local resolver now answers NXDOMAIN.
    await expect(setup.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeVisible({ timeout: 20_000 })
    await expect(setup.getByRole('button', { name: 'Check now' })).toBeEnabled()
    expect(problems).toEqual([])
  } finally {
    await removeSite(page, name).catch(() => undefined)
  }
})
