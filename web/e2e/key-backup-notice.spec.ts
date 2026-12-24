import { expect, test } from '@playwright/test'
import { signIn, watchConsole } from './helpers'

// Copying the key is optional: the overview's reminder can be closed for good, kept on the server.
// The server is shared and another spec may have confirmed the key, so the answer is shown as not
// confirmed here; whether the reminder was closed comes from the real server.
test('the reminder to copy the secret key closes for good', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-390'].includes(info.project.name), 'two layouts are enough')
  const problems = watchConsole(page)
  await page.route('**/api/key-backup', async (route) => {
    if (route.request().method() !== 'GET') return route.continue()
    const response = await route.fetch()
    const body = await response.json()
    await route.fulfill({ response, json: { ...body, confirmed: false } })
  })
  await signIn(page)
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  const reminder = page.getByText(/^Copy the secret key to a safe place\./)
  const close = page.getByRole('button', { name: "Don't remind me again" })
  // A browser of the same run may have closed it already.
  const dismissed = await page.evaluate(async () => ((await (await fetch('/api/key-backup')).json()) as { notice_dismissed?: boolean }).notice_dismissed)
  if (!dismissed) {
    await expect(reminder).toBeVisible()
    await page.screenshot({ path: info.outputPath('01-reminder.png'), animations: 'disabled' })
    await close.click()
  }
  await expect(reminder).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the secret key settings' })).toHaveCount(0)
  await expect(reminder).toHaveCount(0)
  // The settings card keeps the information and the confirmation.
  await page.goto('/settings/security')
  await expect(page.getByRole('button', { name: 'Confirm' })).toBeVisible()
  expect(problems).toEqual([])
})
