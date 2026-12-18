import { expect, test } from '@playwright/test'
import { signIn, siteZip } from './helpers'

for (const reducedMotion of ['no-preference', 'reduce'] as const) {
  test(`first click in a sheet (${reducedMotion})`, async ({ page }) => {
    test.setTimeout(240_000)
    await page.emulateMedia({ reducedMotion })
    await signIn(page)
    const domain = `motion-${reducedMotion}-${Date.now()}.example.com`
    await page.getByRole('button', { name: 'New site' }).first().click()
    const sheet = page.getByRole('dialog', { name: 'New site' })
    await sheet.getByLabel('Site name').fill(domain)
    await sheet.getByLabel('Domain').fill(domain)
    await sheet.locator('input[type=file]').setInputFiles({ name: 's.zip', mimeType: 'application/zip', buffer: siteZip('M') })
    await sheet.getByRole('button', { name: 'Create site' }).click()
    await sheet.getByRole('button', { name: 'Open site' }).click()
    const site = page.getByRole('dialog', { name: domain })
    // Where each click really landed, and how far the top sheet still was from its place.
    await page.evaluate(() => {
      const w = window as unknown as { clicks: string[] }
      w.clicks = []
      for (const type of ['mousedown', 'mouseup', 'click'])
        addEventListener(type, (e) => {
          const top = document.querySelector('[data-sheet][data-top="true"]')
          const off = top ? Math.round(top.getBoundingClientRect().right - innerWidth) : -1
          const el = e.target as HTMLElement
          w.clicks.push(`${type}:${el.closest('button')?.textContent?.trim().slice(0, 12) ?? el.tagName}@${off}`)
        }, true)
    })
    let lost = 0
    const moving: number[] = []
    for (let i = 0; i < 40; i++) {
      await site.getByRole('button', { name: /^Redirects/ }).click()
      const r = page.getByRole('dialog', { name: 'Redirects' })
      await r.getByRole('button', { name: 'Add rule' }).click()
      moving.push(Math.round(await r.evaluate((e) => e.getBoundingClientRect().right - innerWidth)))
      const ok = await r.getByLabel('From path').waitFor({ timeout: 1000 }).then(() => true, () => false)
      if (!ok) {
        lost++
        console.log('LOST', reducedMotion, i, await page.evaluate(() => (window as unknown as { clicks: string[] }).clicks.slice(-6).join(' ')))
      }
      await page.keyboard.press('Escape')
      await expect(r).toBeHidden()
    }
    console.log(`MOTION ${reducedMotion}: lost ${lost}/40, sheet offset after the click: ${moving.filter((m) => m > 0).length} times > 0, max ${Math.max(...moving)}px`)
  })
}
