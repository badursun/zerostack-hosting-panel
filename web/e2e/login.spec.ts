import { expect, test } from '@playwright/test'

test('sign-in: the picture and the form fill the window exactly', async ({ page }, info) => {
  await page.goto('/')
  const button = page.getByRole('button', { name: 'Sign in' })
  await expect(button).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole('img', { name: 'ZeroStack' })).toBeInViewport({ ratio: 1 })
  await expect.poll(() => page.locator('header img').evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0)
  const window = page.viewportSize()!
  const side = (await page.locator('header').boundingBox())!
  if (window.width < 768) {
    expect(Math.abs(side.height - window.height * 0.2)).toBeLessThan(2)
    expect(side.width).toBe(window.width)
  } else {
    expect(side.height).toBe(window.height)
    expect(side.width).toBeGreaterThan(window.width * 0.5)
  }
  expect(await page.evaluate(() => [document.documentElement.scrollWidth - innerWidth, document.documentElement.scrollHeight - innerHeight])).toEqual([0, 0])
  await page.screenshot({ path: info.outputPath('login.png') })
})
