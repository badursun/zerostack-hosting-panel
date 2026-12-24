import { expect, test } from '@playwright/test'
import { chooseOption, signIn, siteZip } from './helpers'
import { startS3 } from './s3'

async function csrf(page: import('@playwright/test').Page): Promise<string> {
  return page.evaluate(async () => ((await (await fetch('/api/session')).json()) as { csrf_token?: string }).csrf_token ?? '')
}

test('audit log: filters, cursor paging, details and retention', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const phone = info.project.name === 'phone-360'
  await signIn(page)
  const domain = `audit-${info.project.name}-${Date.now()}.example.com`
  const name = `Audit ${info.project.name}`
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText('is published.')).toBeVisible()
  await sheet.getByRole('button', { name: 'Done' }).click()
  const id = await page.evaluate(async (siteName) => {
    const data = (await (await fetch('/api/sites')).json()) as { sites: { id: string; name: string }[] }
    return data.sites.find((s) => s.name === siteName)?.id ?? ''
  }, name)
  expect(id).not.toBe('')

  await page.goto('/audit')
  await expect(page.getByRole('heading', { name: 'Audit log' })).toBeVisible()
  const created = page.locator('li').filter({ hasText: 'Create site' }).first()
  await expect(created).toContainText(name)
  await expect(page.locator('li').filter({ hasText: 'Sign in' }).first()).toBeVisible()
  await page.screenshot({ path: info.outputPath('00-table.png') })
  await created.getByRole('button', { name: 'Details' }).click()
  const entry = page.getByRole('dialog', { name: 'Create site' })
  await expect(entry.getByText('File count')).toBeVisible()
  await expect(entry.getByText('site.create', { exact: true })).toBeVisible()
  await page.screenshot({ path: info.outputPath('00-entry.png') })
  await page.keyboard.press('Escape')
  await expect(entry).toHaveCount(0)

  if (phone) await page.getByRole('button', { name: /^Filters/ }).click()
  const actionFilter = page.getByRole('combobox', { name: 'Action', exact: true })
  const siteFilter = page.getByRole('combobox', { name: 'Site', exact: true })
  await chooseOption(actionFilter, 'Sign in')
  await expect(page).toHaveURL(/action=auth(\.|%2E)login/)
  await expect(page.locator('li').filter({ hasText: 'Create site' })).toHaveCount(0)
  await expect(page.locator('li').filter({ hasText: 'Sign in' }).first()).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).click()
  await expect(page.locator('li').filter({ hasText: 'Create site' }).first()).toBeVisible()

  await page.getByLabel('Search').fill('no-such-user-xyz')
  await expect(page.getByText('No entries match these filters.')).toBeVisible()
  // Sign-ins have no session yet, so their actor is anonymous; panel changes are by admin.
  await page.getByLabel('Search').fill('anonymous')
  await expect(page.locator('li').filter({ hasText: 'Sign in' }).first()).toBeVisible()
  await page.getByLabel('Search').fill('admin')
  await expect(page.locator('li').filter({ hasText: 'Create site' }).first()).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).click()

  // Dates: one field for the range, kept in the address bar.
  const range = page.getByRole('button', { name: 'Date range' })
  await range.click()
  await page.screenshot({ path: info.outputPath('00-range.png') })
  await page.getByRole('button', { name: 'Last 7 days' }).click()
  await expect(page).toHaveURL(/from=\d{4}-\d{2}-\d{2}.*to=\d{4}-\d{2}-\d{2}/)
  await expect(page.locator('li').filter({ hasText: 'Create site' }).first()).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).click()
  await expect(page).not.toHaveURL(/from=/)

  // Enough redirect updates to need a second page (page size 50).
  const token = await csrf(page)
  await page.evaluate(
    async ({ siteId, csrfToken }) => {
      const current = (await (await fetch(`/api/sites/${siteId}/redirects`, { credentials: 'same-origin' })).json()) as { version?: string }
      for (let i = 0; i < 52; i++) {
        await fetch(`/api/sites/${siteId}/redirects`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
          credentials: 'same-origin',
          body: JSON.stringify({ redirects: [], version: current.version ?? '' }),
        })
      }
    },
    { siteId: id, csrfToken: token },
  )
  await chooseOption(actionFilter, 'Update redirects')
  await expect(siteFilter).toContainText('All sites')
  await chooseOption(siteFilter, name)
  const older = page.getByRole('button', { name: 'Older' })
  await expect(older).toBeEnabled()
  await expect(page.locator('li').filter({ hasText: 'Update redirects' })).toHaveCount(50)
  // One page at a time: the list never grows.
  await older.click()
  await expect(page.locator('li').filter({ hasText: 'Update redirects' })).toHaveCount(2)
  await expect(page.getByText('Page 2')).toBeVisible()
  await expect(older).toBeDisabled()
  await page.getByRole('button', { name: 'Newer' }).click()
  await expect(page.locator('li').filter({ hasText: 'Update redirects' })).toHaveCount(50)
  await expect(page.getByRole('button', { name: 'Newer' })).toBeDisabled()
  await page.screenshot({ path: info.outputPath('01-audit-log.png'), fullPage: true })

  // Retention controls and the archive section live under Settings -> Security.
  await page.goto('/settings/security')
  const days = page.getByLabel('Keep entries for')
  await expect(days).toBeVisible()
  const save = page.getByRole('button', { name: 'Save' })
  if ((await days.textContent())?.includes('30 days')) {
    // Another browser project may have left the shortest period; extend first.
    await chooseOption(days, '365 days')
    await expect(days).toContainText('365 days')
    const [extended] = await Promise.all([
      page.waitForResponse((r) => r.url().includes('/api/audit/settings') && r.request().method() === 'PUT'),
      save.click(),
    ])
    expect(extended.ok()).toBe(true)
    await expect(save).toBeDisabled()
  }
  await chooseOption(days, '30 days')
  await expect(days).toContainText('30 days')
  await save.click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog.getByText('Shorten audit log retention')).toBeVisible()
  await expect(dialog).toContainText(/entries older than 30 days/)
  const confirm = dialog.getByRole('button', { name: /Shorten/ })
  if (await confirm.isDisabled()) await dialog.getByLabel(/^Type .* to confirm/).fill('30')
  const [shortened] = await Promise.all([
    page.waitForResponse((r) => r.url().includes('/api/audit/settings') && r.request().method() === 'PUT'),
    confirm.click(),
  ])
  expect(shortened.ok()).toBe(true)
  await expect(days).toContainText('30 days')
  await expect(save).toBeDisabled()
  // Put the server back on the longest period for the next project.
  await chooseOption(days, '365 days')
  await expect(days).toContainText('365 days')
  await expect(save).toBeEnabled()
  const [restored] = await Promise.all([
    page.waitForResponse((r) => r.url().includes('/api/audit/settings') && r.request().method() === 'PUT'),
    save.click(),
  ])
  expect(restored.ok()).toBe(true)
  await expect(days).toContainText('365 days')
  await expect(save).toBeDisabled()
  await expect(page.getByText('Audit archives')).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-audit-retention.png'), fullPage: true })
})

test('audit archives section reads the backup storage state', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  const s3 = await startS3()
  try {
    await signIn(page)
    await page.goto('/settings/backups')
    await page.getByRole('button', { name: 'Connect storage' }).click()
    await page.getByLabel('Address (S3 API)').fill(`${s3.url}/bkt`)
    await page.getByLabel('Access Key ID').fill('key')
    await page.getByLabel('Secret Access Key').fill('e2e-storage-secret')
    await page.getByRole('button', { name: 'Test and connect' }).click()
    await expect(page.getByText('Storage connected.')).toBeVisible()
    await page.goto('/settings/security')
    await expect(page.getByText('Backup storage is connected; expired entries are archived before deletion.')).toBeVisible()
    await expect(page.getByText('Audit archives')).toBeVisible()
    await expect(page.getByText('No archives yet.')).toBeVisible()
  } finally {
    const token = await csrf(page).catch(() => '')
    await page
      .evaluate(async (csrfToken) => {
        const current = (await (await fetch('/api/backups', { credentials: 'same-origin' })).json()) as { storage_version?: string }
        await fetch('/api/backups/storage', {
          method: 'DELETE',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
          credentials: 'same-origin',
          body: JSON.stringify({ version: current.storage_version ?? '' }),
        })
      }, token)
      .catch(() => undefined)
    s3.stop()
  }
})
