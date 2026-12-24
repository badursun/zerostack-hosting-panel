import { expect, test } from '@playwright/test'
import { password as signInPassword, signIn, watchConsole } from './helpers'

const RELEASE = {
  version: 'v0.2.0',
  changelog: [
    '## What changed',
    '',
    'The panel now updates itself from signed releases.',
    '',
    '- **Signed** checks before installing',
    '- [Release notes](https://example.com/notes)',
    '',
    '<script>alert("raw")</script>',
  ].join('\n'),
  published_at: '2026-12-10T10:00:00Z',
  asset_size: 12_582_912,
  min_updatable_from: 'v0.1.0',
  schema_version: 16,
}

function updateInfo(patch: Record<string, unknown> = {}) {
  return {
    mode: 'in-app',
    version: 'v0.1.0',
    platform: 'linux/amd64',
    supported: true,
    reason: '',
    can_apply: true,
    prereleases: false,
    checked_at: Date.now() - 5 * 60_000,
    check_error: '',
    available: true,
    available_reason: '',
    release: RELEASE,
    trial: false,
    blocked: [],
    rollback: { available: false, version: '', snapshot: '' },
    job: { id: 0, state: '', version: '', error: '' },
    ...patch,
  }
}

function json(route: import('@playwright/test').Route, body: unknown, status = 200) {
  return route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
}

test('updates the panel from settings after showing the plan, then reconnects', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)

  let applied = false
  let polls = 0
  let healthCalls = 0
  let healthReady = false
  const applyCalls: { password?: string; version?: string }[] = []
  let checkCalls = 0
  let prereleaseCalls: { prereleases?: boolean }[] = []
  let current = updateInfo()

  await page.route('**/api/update', async (route) => {
    if (route.request().method() !== 'GET') return route.continue()
    if (!applied) return json(route, current)
    if (healthReady) {
      current = updateInfo({
        version: 'v0.2.0',
        checked_at: Date.now(),
        available: false,
        available_reason: 'update.not_newer',
        job: { id: 9, state: 'done', version: 'v0.2.0', error: '' },
      })
      return json(route, current)
    }
    polls++
    if (polls === 1) return json(route, updateInfo({ job: { id: 9, state: 'running', version: 'v0.2.0', error: '' } }))
    if (polls === 2) return json(route, updateInfo({ job: { id: 9, state: 'done', version: 'v0.2.0', error: '' } }))
    return json(route, { error: { code: 'internal' } }, 503)
  })
  // After the restart the session names the new version; its "What's new" was not seen yet.
  let seen = '0.1.0'
  let marks = 0
  await page.route('**/api/session', async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    if (body.authenticated) Object.assign(body, { version: healthReady ? 'v0.2.0' : 'v0.1.0', whats_new_seen: seen })
    await route.fulfill({ response, json: body })
  })
  await page.route('**/api/whats-new/seen', async (route) => {
    marks += 1
    seen = '0.2.0'
    await route.fulfill({ json: { whats_new_seen: seen } })
  })
  await page.route('**/api/update/check', async (route) => {
    checkCalls++
    current = { ...current, checked_at: Date.now() }
    return json(route, current)
  })
  await page.route('**/api/update/settings', async (route) => {
    const body = route.request().postDataJSON() as { prereleases?: boolean }
    prereleaseCalls.push(body)
    current = { ...current, prereleases: !!body.prereleases }
    return json(route, current)
  })
  await page.route('**/api/update/apply', async (route) => {
    const body = route.request().postDataJSON() as { password?: string; version?: string }
    applyCalls.push(body)
    if (body.password !== signInPassword) return json(route, { error: { code: 'update.invalid_password' } }, 422)
    if (body.version !== 'v0.2.0') return json(route, { error: { code: 'update.release_changed' } }, 409)
    applied = true
    return json(route, { job_id: 9, version: 'v0.2.0' }, 202)
  })
  await page.route('**/api/health', async (route) => {
    if (!applied) return json(route, { status: 'ok', version: 'v0.1.0' })
    healthCalls++
    if (healthCalls < 3) return json(route, { error: { code: 'internal' } }, 503)
    healthReady = true
    return json(route, { status: 'ok', version: 'v0.2.0' })
  })

  await signIn(page)
  const headerLink = page.getByRole('link', { name: 'New version available: v0.2.0' })
  await expect(headerLink).toBeVisible()
  await headerLink.click()
  await expect(page).toHaveURL(/\/settings\/update$/)
  await expect(page.getByRole('heading', { name: 'New version v0.2.0' })).toBeVisible()
  expect(await page.getByText('v0.1.0').count()).toBeGreaterThan(0)
  // The page keeps a short summary; the full notes open in their own sheet.
  await expect(page.getByText('The panel now updates itself from signed releases.')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Release notes' })).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('01-update-page.png'), animations: 'disabled' })
  await page.getByRole('button', { name: 'What changes' }).click()
  const notes = page.getByRole('dialog', { name: 'What changes in v0.2.0' })
  await expect(notes).toHaveAttribute('data-open', 'true')
  await expect(notes.getByRole('heading', { name: 'What changed' })).toBeVisible()
  await expect(notes.getByRole('link', { name: 'Release notes' })).toHaveAttribute('href', 'https://example.com/notes')
  await expect(notes.getByText('<script>alert("raw")</script>')).toBeVisible()
  expect(await page.locator('script').filter({ hasText: 'alert("raw")' }).count()).toBe(0)
  await page.screenshot({ path: info.outputPath('01b-update-notes.png'), animations: 'disabled' })
  await page.keyboard.press('Escape')
  await expect(notes).toBeHidden()

  await page.getByRole('button', { name: /Update to v0\.2\.0/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Update to v0.2.0' })
  await expect(sheet).toHaveAttribute('data-open', 'true')
  await expect(sheet.getByText('Update to v0.2.0?')).toBeVisible()
  for (const fact of [
    'Version v0.1.0 → v0.2.0',
    'The database is backed up first.',
    'The panel closes briefly.',
    'Sites stay online.',
    'If it fails, the old version is restored.',
  ]) {
    await expect(sheet.getByText(fact)).toBeVisible()
  }
  await page.screenshot({ path: info.outputPath('02-update-plan.png'), animations: 'disabled' })

  await sheet.getByRole('button', { name: 'Continue' }).click()
  const passwordInput = sheet.getByLabel('Your password')
  await expect(passwordInput).toBeVisible()
  await page.screenshot({ path: info.outputPath('03-update-password.png'), animations: 'disabled' })
  await passwordInput.fill('wrong password')
  await sheet.getByRole('button', { name: 'Start update' }).click()
  await expect(sheet.getByText('The password is wrong.')).toBeVisible()
  expect(applyCalls[0]).toEqual({ password: 'wrong password', version: 'v0.2.0' })

  await passwordInput.fill(signInPassword)
  await sheet.getByRole('button', { name: 'Start update' }).click()
  await expect(sheet.getByText('Panel restarting; sites stay online.')).toBeVisible({ timeout: 10_000 })
  await expect(sheet.getByText('Waiting for the panel to come back…')).toBeVisible({ timeout: 10_000 })
  await page.screenshot({ path: info.outputPath('04-update-progress.png'), animations: 'disabled' })

  await expect(sheet.getByText('The panel is now running v0.2.0.')).toBeVisible({ timeout: 20_000 })
  await expect(sheet.getByText('Sites stayed online.')).toBeVisible()
  const done = page.getByRole('status').filter({ hasText: 'Update installed. The panel is running v0.2.0.' })
  await expect(done).toBeVisible()
  // The toast stays clear of the sheet's close button.
  const toastBox = await done.boundingBox()
  const closeBox = await sheet.getByRole('button', { name: 'Close', exact: true }).boundingBox()
  if (toastBox && closeBox) expect(toastBox.y).toBeGreaterThanOrEqual(closeBox.y + closeBox.height - 1)
  expect(applyCalls[1]).toEqual({ password: signInPassword, version: 'v0.2.0' })
  expect(polls).toBeGreaterThanOrEqual(3)
  expect(healthCalls).toBe(3)
  await page.screenshot({ path: info.outputPath('05-update-result.png'), animations: 'disabled' })

  // Done loads the new version's panel, and its "What's new" opens by itself, once.
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  const news = page.getByRole('dialog', { name: "What's new in v0.2.0" })
  await expect(news).toHaveAttribute('data-open', 'true')
  await page.screenshot({ path: info.outputPath('05b-whats-new.png'), animations: 'disabled' })
  await news.getByRole('button', { name: 'Got it' }).click()
  await expect(news).toBeHidden()
  expect(marks).toBe(1)
  await expect(page.getByRole('heading', { name: 'New version v0.2.0' })).toBeHidden()
  await expect(page.getByText('v0.2.0').first()).toBeVisible()
  await expect(page.getByText('You have the newest version.')).toBeVisible()
  await expect(headerLink).toBeHidden()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('06-updated-page.png'), animations: 'disabled' })

  // The check and pre-release setting are reachable from the page as well.
  await page.getByRole('button', { name: 'Check now' }).click()
  await expect(page.getByText('No newer version found.')).toBeVisible()
  expect(checkCalls).toBe(1)
  const pre = page.getByRole('checkbox', { name: /Include pre-releases/ })
  await pre.click()
  await expect(pre).toBeChecked()
  await expect(page.getByText('Saved.')).toBeVisible()
  expect(prereleaseCalls.at(-1)).toEqual({ prereleases: true })

  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
