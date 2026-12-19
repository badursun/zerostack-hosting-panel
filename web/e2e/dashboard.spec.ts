import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

test('overview: real numbers, then a busy month in every size', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  const problems = watchConsole(page)
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill('Overview site')
  await sheet.getByLabel('Domain').fill(`overview-${info.project.name}-${Date.now()}.example.com`)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip('Overview site') })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText('Overview site is published.')).toBeVisible({ timeout: 20_000 })

  // The answer of the server, as it is.
  await page.goto('/')
  await expect(page.getByRole('link', { name: /^Sites/ }).last()).toBeVisible()
  await page.getByRole('link', { name: /^Expired/ }).click()
  await expect(page).toHaveURL(/\/sites\?show=expired$/)
  await expect(page.getByRole('combobox', { name: /filter/i })).toHaveText('Expired')

  // With visitors: the counters are collected once a minute, so their numbers are made up here.
  const now = Date.now()
  const view = (n: number, step: number) => {
    const points = Array.from({ length: n }, (_, i) => ({ at: now - (n - 1 - i) * step, requests: Math.round(900 + 700 * Math.sin(i / 3)), bytes: 5e7 }))
    const requests = points.reduce((a, p) => a + p.requests, 0)
    return { requests, bytes: n * 5e7, errors: 120, failures: 3, points, busiest: ['Acme', 'A site with a rather long name for a small phone', 'Bakery'].map((name, i) => ({ id: `s_${i}`, name, requests: 9000 - i * 2600, bytes: 4e8 })) }
  }
  await page.route('**/api/dashboard', async (route) => {
    const real = (await (await route.fetch()).json()) as Record<string, unknown>
    await route.fulfill({
      json: {
        ...real,
        traffic: { day: view(24, 3600e3), week: view(7, 864e5), month: view(30, 864e5) },
        server: { jobs: 2, points: Array.from({ length: 288 }, (_, i) => ({ at: now - (287 - i) * 3e5, cpu: i === 100 ? -1 : 20 + 15 * Math.sin(i / 20), mem_used: 5e9 + i * 1e7, mem_total: 16e9, disk_used: 88e9, disk_total: 100e9 })) },
        events: [{ kind: 'backup_failed', at: now }, { kind: 'forms_failed', site_id: 's_1', name: 'Bakery', count: 2 }],
      },
    })
  })
  await page.goto('/')
  await expect(page.getByText('The last backup failed')).toBeVisible()
  for (const period of ['24 hours', '7 days', '30 days']) {
    await page.getByRole('button', { name: period, exact: true }).click()
    const bars = page.locator('[data-bar]')
    await bars.nth(Math.floor((await bars.count()) / 2)).hover()
    await page.screenshot({ path: info.outputPath(`${period.replace(' ', '-')}.png`), fullPage: true, animations: 'disabled' })
  }
  // Nothing sticks out of its box; the page itself hides that.
  const wide = await page.evaluate(() =>
    [...document.querySelectorAll('[data-slot="card"]')].flatMap((card) => {
      const edge = card.getBoundingClientRect().right
      return [...card.querySelectorAll('li, button, dl, figure > div, svg')].filter((e) => e.getBoundingClientRect().right > edge + 1).map((e) => e.textContent)
    }),
  )
  expect(wide).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.screenshot({ path: info.outputPath('dark.png'), fullPage: true, animations: 'disabled' })
  expect(problems).toEqual([])
})
