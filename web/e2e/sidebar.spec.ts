import { expect, test } from '@playwright/test'
import { signIn, watchConsole } from './helpers'

test('side menu: the week, the busiest sites and the services, in every size', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  const problems = watchConsole(page)
  await signIn(page)
  const phone = info.project.name !== 'desktop'
  const now = Date.now()
  await page.route('**/api/dashboard', async (route) => {
    const real = (await (await route.fetch()).json()) as { traffic: object; sites: object }
    await route.fulfill({
      json: {
        ...real,
        sites: { total: 5, active: 5, suspended: 0, maintenance: 0 },
        traffic: {
          ...real.traffic,
          week: {
            requests: 1234567, bytes: 5e9, errors: 12, failures: 0,
            points: Array.from({ length: 7 }, (_, i) => ({ at: now - (6 - i) * 864e5, requests: 100, bytes: 1 })),
            busiest: ['Acme', 'A site with a rather long name for a small menu', 'Bakery', 'Fourth'].map((name, i) => ({ id: `s_${i}`, name, requests: 912345 / (i + 1), bytes: 1, days: [3, 5, 4, 8, 6, 9, 7].map((n) => n * (i + 1)) })),
          },
        },
        heat: Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (__, h) => (d === 6 && h > 15 ? -1 : h < 3 ? 0 : Math.round(Math.max(0, 900 * Math.sin((h - 4) / 6) + 60 * d))))),
        connections: [{ kind: 'cloudflare', state: 'ok' }, { kind: 'backups', state: 'problem' }, { kind: 'mail', state: 'off' }],
      },
    })
  })
  for (const [lang, theme] of [['en', 'light'], ['tr', 'dark']] as const) {
    await page.evaluate((l) => localStorage.setItem('zerostack.language', l), lang)
    await page.emulateMedia({ colorScheme: theme })
    await page.goto('/audit')
    if (phone) await page.getByRole('button', { name: /Toggle sidebar|Kenar çubuğunu/i }).first().click()
    const card = page.getByRole('link', { name: /Last 7 days|Son 7 gün/ })
    await expect(card).toContainText(lang === 'en' ? '1.23M' : '1,23')
    await page.screenshot({ path: info.outputPath(`${lang}-${theme}.png`), animations: 'disabled' })
    const wide = await page.locator('[data-sidebar="sidebar"]').last().evaluate((menu) => {
      const edge = menu.getBoundingClientRect().right
      return [...menu.querySelectorAll('a, button, span, svg')].filter((e) => !e.closest('[data-slot="sidebar-rail"], .sr-only') && e.getBoundingClientRect().right > edge).map((e) => e.outerHTML.slice(0, 120))
    })
    expect(wide).toEqual([])
  }
  if (phone) return expect(problems).toEqual([])

  // The number changes to the hour under the pointer and back.
  await page.locator('[data-hour]').nth(2 * 24 + 12).hover()
  await expect(page.getByRole('link', { name: /Son 7 gün/ })).toContainText('12:00')
  await page.mouse.move(700, 400)
  await expect(page.getByRole('link', { name: /Son 7 gün/ })).toContainText('1,23')

  // On a low screen the middle scrolls; the account stays in view.
  await page.setViewportSize({ width: 1280, height: 600 })
  await expect(page.getByRole('button', { name: /Hesap/ })).toBeInViewport()
  await expect(page.getByRole('link', { name: /^Yedek deposu/ })).toBeInViewport({ ratio: 1 })
  await page.screenshot({ path: info.outputPath('low.png'), animations: 'disabled' })
  await page.setViewportSize({ width: 1280, height: 800 })

  // Narrow: only icons, the services keep their dots.
  await page.getByRole('button', { name: /Kenar çubuğunu/ }).first().click()
  await expect(page.getByRole('link', { name: /Son 7 gün/ })).toBeHidden()
  await expect(page.getByRole('link', { name: /^Yedek deposu/ })).toBeVisible()
  await page.screenshot({ path: info.outputPath('narrow.png'), animations: 'disabled' })
  expect(problems).toEqual([])
})
