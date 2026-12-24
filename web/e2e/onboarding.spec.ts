import { expect, test } from '@playwright/test'
import { signIn, watchConsole } from './helpers'

test('the first steps after an installation', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const problems = watchConsole(page)
  const fits = async () => expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0)
  await signIn(page)
  // After the setup they open by themselves; here the administrator exists already.
  await page.goto('/settings/server')
  await page.getByRole('button', { name: 'Open the setup steps' }).click()
  await expect(page.getByRole('heading', { name: 'Is the server ready?' })).toBeVisible()
  const checks = page.getByRole('list', { name: 'Server' })
  await expect(checks.getByRole('listitem').filter({ hasText: 'Site server' })).toHaveAttribute('data-status', 'ok', { timeout: 20_000 })
  await expect(checks.getByRole('listitem').filter({ hasText: 'Web server' })).toHaveAttribute('data-status', 'warn')
  await page.screenshot({ path: info.outputPath('01-server.png'), fullPage: true })
  await fits()
  // A reload stays in the steps. The warning box itself carries the continue action, so the
  // next step is next to the message that says the work can be done later.
  await page.reload()
  const warning = page.getByRole('status').filter({ hasText: 'You can go on' })
  await expect(warning.getByRole('button', { name: 'Continue' })).toBeVisible()
  await warning.getByRole('button', { name: 'Continue' }).click()
  // The secret key: its ID is shown, the key itself never.
  await expect(page.getByRole('heading', { name: 'Copy the secret key to a safe place' })).toBeVisible()
  await expect(page.getByText('Without this key a backup cannot be fully restored.').first()).toBeVisible()
  // Another browser of the same run may have confirmed it already; the server is shared.
  const confirmedBefore = await page.getByRole('main').getByText('The copy of this key is confirmed.').isVisible()
  if (!confirmedBefore) await expect(page.getByRole('button', { name: 'Confirm' })).toBeDisabled()
  await page.getByRole('button', { name: confirmedBefore ? 'Continue' : 'Later' }).click()
  // Two-factor sign-in: the same card as in the settings, and it can wait.
  await expect(page.getByRole('heading', { name: 'Turn on two-factor sign-in' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Turn on two-factor sign-in' })).toBeVisible()
  await fits()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Reminders by e-mail' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-mail.png'), fullPage: true })
  await fits()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Connect Cloudflare' })).toBeVisible()
  await page.getByRole('button', { name: 'Add account' }).click()
  await expect(page.getByRole('dialog', { name: 'Add Cloudflare account' })).toBeVisible()
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Daily backups' })).toBeVisible()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Ready. You can start.' })).toBeVisible()
  // The checklist: two-factor sign-in left out, the updates one click away, the server's own part named.
  const ready = page.getByRole('list', { name: 'Ready' })
  await expect(ready.getByRole('listitem').filter({ hasText: 'Two-factor sign-in' })).toContainText('A password alone opens the panel')
  await expect(ready.getByRole('listitem').filter({ hasText: 'Updates' }).getByRole('button', { name: 'Open' })).toBeVisible()
  await expect(ready.getByRole('listitem').filter({ hasText: 'Firewall and SSH' })).toContainText('Only ports 22, 80 and 443 open')
  await page.screenshot({ path: info.outputPath('03-ready.png'), fullPage: true })
  await fits()
  // What was left out is one click away.
  await page.getByRole('button', { name: 'Set up' }).first().click()
  if (!confirmedBefore) {
    await expect(page.getByRole('heading', { name: 'Copy the secret key to a safe place' })).toBeVisible()
    await page.getByLabel('I copied the key to a safe place away from this server').check()
    await page.getByRole('button', { name: 'Confirm' }).click()
    await expect(page.getByRole('main').getByText('The copy of this key is confirmed.')).toBeVisible()
    await page.getByRole('button', { name: 'Continue' }).click()
  }
  await expect(page.getByRole('heading', { name: 'Turn on two-factor sign-in' })).toBeVisible()
  await page.getByRole('button', { name: 'Later' }).click()
  await expect(page.getByRole('heading', { name: 'Reminders by e-mail' })).toBeVisible()
  for (let i = 0; i < 3; i++) await page.getByRole('button', { name: 'Later' }).click()
  await page.getByRole('button', { name: 'Create the first site' }).click()
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeVisible()
  // They stay closed: the panel comes back with the sheet that was open.
  await page.reload()
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeVisible()
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
