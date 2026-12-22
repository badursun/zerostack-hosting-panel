import { expect, test } from '@playwright/test'
import { signIn, siteZip } from './helpers'

// Screenshots of every main screen for review (no assertions beyond reaching them).
test('screens', async ({ page }, info) => {
  test.skip(!process.env.SCREENS, 'set SCREENS=1 to capture review screenshots')
  await page.goto('/')
  await page.screenshot({ path: info.outputPath('00-login.png'), fullPage: true })
  await signIn(page)
  for (const [n, name] of [['a', 'Acme Corporate'], ['b', 'Blue Bakery']] as const) {
    await page.getByRole('button', { name: 'New site' }).first().click()
    const sheet = page.getByRole('dialog', { name: 'New site' })
    await sheet.getByLabel('Site name').fill(name)
    await sheet.getByLabel('Domain').fill(`${n}-${info.project.name}-${Date.now()}.example.com`)
    await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
    await sheet.getByRole('button', { name: 'Create site' }).click()
    await expect(sheet.getByText('is published.')).toBeVisible()
    if (n === 'a') await page.screenshot({ path: info.outputPath('01-new-site-report.png'), fullPage: true })
    await sheet.getByRole('button', { name: 'Done' }).click()
  }
  await page.waitForTimeout(500)
  await page.screenshot({ path: info.outputPath('02-sites.png'), fullPage: true })
  await page.getByRole('button', { name: /Acme Corporate/ }).first().click()
  await page.waitForTimeout(500)
  await page.screenshot({ path: info.outputPath('03-site.png'), fullPage: true })
  await page.getByRole('dialog', { name: 'Acme Corporate' }).getByRole('button', { name: /^Files/ }).first().click()
  await page.waitForTimeout(500)
  await page.screenshot({ path: info.outputPath('04-files.png'), fullPage: true })
  await page.goto('/settings')
  await page.screenshot({ path: info.outputPath('05-settings.png'), fullPage: true })
})
