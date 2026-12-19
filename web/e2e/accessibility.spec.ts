import { expect, test, type Page } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

function durationSeconds(value: string): number {
  const first = value.split(',')[0]!.trim()
  return first.endsWith('ms') ? Number.parseFloat(first) * 0.001 : Number.parseFloat(first)
}

async function createSite(page: Page, name: string, domain: string) {
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText(`${name} is published.`)).toBeVisible({ timeout: 25_000 })
}

test('focus returns through nested sheets, Escape, X, the back strip and browser history', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'desktop is enough for the keyboard tour')
  test.setTimeout(150_000)
  const problems = watchConsole(page)
  const stamp = Date.now()
  const domain = `a11y-${stamp}.example.com`
  const name = `Focus tour ${stamp}`
  await signIn(page)
  await createSite(page, name, domain)
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog', { name: 'New site' })).toBeHidden()

  await page.goto('/sites')
  const row = page.getByRole('button', { name, exact: true })
  await row.focus()
  await page.keyboard.press('Enter')
  const site = page.getByRole('dialog', { name, exact: true })
  await expect(site).toBeVisible()
  const filesButton = site.getByRole('button', { name: /^Files/ })

  // Browser Back closes the nested sheet and then the site sheet; focus follows each opener.
  await filesButton.focus()
  await page.keyboard.press('Enter')
  const files = page.getByRole('dialog', { name: 'Files' })
  await expect(files).toBeVisible()
  await page.goBack()
  await expect(files).toBeHidden()
  await expect(filesButton).toBeFocused()
  await page.goBack()
  await expect(site).toBeHidden()
  await expect(row).toBeFocused()

  // Three levels: site → Performance & optimization → Minify code.
  await page.keyboard.press('Enter')
  await expect(site).toBeVisible()
  const performanceButton = site.getByRole('button', { name: /^Performance & optimization/ })
  await performanceButton.focus()
  await page.keyboard.press('Enter')
  const performance = page.getByRole('dialog', { name: 'Performance & optimization' })
  await expect(performance).toBeVisible()
  const minifyButton = performance.getByRole('button', { name: /^Minify code/ })
  await minifyButton.focus()
  await page.keyboard.press('Enter')
  const minify = page.getByRole('dialog', { name: 'Minify code' })
  await expect(minify).toBeVisible()

  // Escape closes the top sheet and returns to the button inside the sheet below.
  await page.keyboard.press('Escape')
  await expect(minify).toBeHidden()
  await expect(minifyButton).toBeFocused()
  // The close button does the same.
  await page.keyboard.press('Enter')
  await expect(minify).toBeVisible()
  await minify.getByRole('button', { name: 'Close' }).click()
  await expect(minify).toBeHidden()
  await expect(minifyButton).toBeFocused()

  // The strip closes both sheets above the site and lands on the opener in the remaining sheet.
  await page.keyboard.press('Enter')
  await expect(minify).toBeVisible()
  const strip = page.getByRole('button', { name: `Back to ${name}` })
  await strip.click()
  await expect(minify).toBeHidden()
  await expect(performance).toBeHidden()
  await expect(site).toBeVisible()
  await expect(performanceButton).toBeFocused()

  // Closing the last sheet returns to the row on the page.
  await page.keyboard.press('Escape')
  await expect(site).toBeHidden()
  await expect(row).toBeFocused()
  expect(problems).toEqual([])
})

test('reduced motion settles animations at once without hanging sheets or focus', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'desktop is enough for the motion check')
  const problems = watchConsole(page)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await signIn(page)

  // Hold the dashboard answer so the loading skeleton is on screen.
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  const handler = async (route: Parameters<Parameters<Page['route']>[1]>[0]) => {
    await gate
    await route.continue()
  }
  await page.route('**/api/dashboard', handler)
  try {
    await page.goto('/')
    const skeleton = page.locator('[data-slot="skeleton"]').first()
    await expect(skeleton).toBeVisible()
    const pulse = await skeleton.evaluate((el) => {
      const style = getComputedStyle(el)
      return { duration: style.animationDuration, iterations: style.animationIterationCount }
    })
    expect(durationSeconds(pulse.duration)).toBeLessThanOrEqual(0.001)
    expect(pulse.iterations).toBe('1')
  } finally {
    release()
    await page.unroute('**/api/dashboard', handler).catch(() => undefined)
  }
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()

  // A Radix enter animation is shortened to a single instant iteration, yet still closes.
  await page.getByRole('button', { name: 'Account menu' }).click()
  const menu = page.getByRole('menu')
  await expect(menu).toBeVisible()
  const enter = await menu.evaluate((el) => {
    const style = getComputedStyle(el)
    return { duration: style.animationDuration, iterations: style.animationIterationCount }
  })
  expect(durationSeconds(enter.duration)).toBeLessThanOrEqual(0.001)
  expect(enter.iterations).toBe('1')
  await page.keyboard.press('Escape')
  await expect(menu).toBeHidden()

  // A sheet closes and gives focus back without hanging.
  await page.goto('/sites')
  const newSite = page.getByRole('button', { name: 'New site' }).first()
  await newSite.focus()
  await page.keyboard.press('Enter')
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await expect(sheet).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()
  await expect(newSite).toBeFocused()
  expect(problems).toEqual([])
})

test('the side menu marks the current page with aria-current', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'desktop is enough for the navigation check')
  await signIn(page)
  const nav = page.getByRole('list', { name: 'Main' })
  await expect(nav).toBeVisible()
  const overview = nav.getByRole('link', { name: 'Overview', exact: true })
  const sites = nav.getByRole('link', { name: 'Sites', exact: true })
  const audit = nav.getByRole('link', { name: 'Audit log', exact: true })
  await expect(sites).toHaveAttribute('aria-current', 'page')
  await expect(overview).not.toHaveAttribute('aria-current', 'page')

  await overview.click()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  await expect(overview).toHaveAttribute('aria-current', 'page')
  await expect(sites).not.toHaveAttribute('aria-current', 'page')

  await audit.click()
  await expect(page.getByRole('heading', { name: 'Audit log' })).toBeVisible()
  await expect(audit).toHaveAttribute('aria-current', 'page')
  await expect(overview).not.toHaveAttribute('aria-current', 'page')
})
