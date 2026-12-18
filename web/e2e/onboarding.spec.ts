import { expect, test } from '@playwright/test'
import { signIn, watchConsole } from './helpers'

test('the first steps after an installation', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const problems = watchConsole(page)
  await signIn(page)
  // After the setup they open by themselves; here the administrator exists already.
  await page.goto('/settings/server')
  await page.getByRole('button', { name: 'Open the setup steps' }).click()
  await expect(page.getByRole('heading', { name: 'Is the server ready?' })).toBeVisible()
  const checks = page.getByRole('list', { name: 'Server' })
  await expect(checks.getByRole('listitem').filter({ hasText: 'Site server' })).toHaveAttribute('data-status', 'ok', { timeout: 20_000 })
  await expect(checks.getByRole('listitem').filter({ hasText: 'Web server' })).toHaveAttribute('data-status', 'warn')
  await page.screenshot({ path: info.outputPath('01-server.png'), fullPage: true })
  // A reload stays in the steps.
  await page.reload()
  await page.getByRole('button', { name: 'Later' }).or(page.getByRole('button', { name: 'Continue' })).click()
  await expect(page.getByRole('heading', { name: 'Reminders by e-mail' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-mail.png'), fullPage: true })
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Connect Cloudflare' })).toBeVisible()
  await page.getByRole('button', { name: 'Add account' }).click()
  await expect(page.getByRole('dialog', { name: 'Add Cloudflare account' })).toBeVisible()
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Daily backups' })).toBeVisible()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Ready. You can start.' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('03-ready.png'), fullPage: true })
  // What was left out is one click away.
  await page.getByRole('button', { name: 'Set up' }).first().click()
  await expect(page.getByRole('heading', { name: 'Reminders by e-mail' })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  for (let i = 0; i < 3; i++) await page.getByRole('button', { name: 'Later' }).click()
  await page.getByRole('button', { name: 'Create the first site' }).click()
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeVisible()
  // They stay closed: the panel comes back with the sheet that was open.
  await page.reload()
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeVisible()
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
