import { expect, test } from '@playwright/test'
import { password, quietSidebar, watchConsole } from './helpers'

// The test binary is a development build, which shows no "What's new". The session is given a
// release version here; "Got it" goes to the real endpoint shape, answered by the test.
test('"What\'s new" shows once after an update and not again after "Got it"', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-390', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const problems = watchConsole(page)
  let seen = '0.1.0'
  let marks = 0
  await page.route('**/api/session', async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    if (body.authenticated) Object.assign(body, { version: 'v0.2.0', whats_new_seen: seen })
    await route.fulfill({ response, json: body })
  })
  await page.route('**/api/whats-new/seen', async (route) => {
    expect(route.request().method()).toBe('POST')
    marks += 1
    seen = '0.2.0'
    await route.fulfill({ json: { whats_new_seen: seen } })
  })

  await quietSidebar(page)
  await page.goto('/')
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()

  const dialog = page.getByRole('dialog', { name: "What's new in v0.2.0" })
  await expect(dialog).toHaveAttribute('data-open', 'true')
  await expect(dialog.getByRole('listitem')).toHaveCount(6)
  await expect(dialog.getByRole('link', { name: 'Full change log' })).toHaveAttribute('href', /\/releases\/tag\/v0\.2\.0$/)
  await dialog.getByRole('button', { name: 'Got it' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  expect(marks).toBe(1)

  // Seen is kept on the server: a new page load does not show it again.
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  await expect(page.getByRole('dialog', { name: "What's new in v0.2.0" })).toHaveCount(0)
  expect(marks).toBe(1)
  expect(problems).toEqual([])
})
