import { expect, test } from '@playwright/test'
import { signIn, siteZip } from './helpers'

test('audit log: readable entries, filters, details and retention', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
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

  await page.goto('/audit')
  await expect(page.getByRole('heading', { name: 'Audit log' })).toBeVisible()
  const created = page.locator('li').filter({ hasText: 'Create site' }).first()
  await expect(created).toContainText(name)
  await expect(page.locator('li').filter({ hasText: 'Sign in' }).first()).toBeVisible()
  await created.getByText('Details').click()
  await expect(created.getByText('File count')).toBeVisible()

  if (phone) await page.getByRole('button', { name: /^Filters/ }).click()
  await page.getByLabel('Action').selectOption('auth.login')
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

  // Retention controls and the archive section live under Settings -> Security.
  await page.goto('/settings/security')
  await expect(page.getByText('Audit log retention')).toBeVisible()
  await page.getByLabel('Keep entries for').selectOption('30')
  await page.getByRole('button', { name: 'Save' }).click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog.getByText('Shorten audit log retention')).toBeVisible()
  await dialog.getByRole('button', { name: /Shorten/ }).click()
  await expect(page.getByText('Retention saved.')).toBeVisible()
  await expect(page.getByText('Audit archives')).toBeVisible()
})
