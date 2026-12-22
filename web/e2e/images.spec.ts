import { expect, test } from '@playwright/test'
import { strToU8, zipSync } from 'fflate'
import { expectOrigin, originGet, signIn, watchConsole } from './helpers'

// The real thing: pictures are converted by the server, and the pages name the new files.
test('images of a site become WebP', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  await signIn(page)
  const pictures = await page.evaluate(() =>
    Array.from({ length: 12 }, (_, n) => {
      const canvas = document.createElement('canvas')
      canvas.width = 1200
      canvas.height = 800
      const g = canvas.getContext('2d')!
      for (let i = 0; i < 4000; i++) {
        g.fillStyle = `hsl(${(i * 7 + n * 30) % 360} 60% ${30 + (i % 50)}%)`
        g.fillRect((i * 37) % 1200, (i * 91) % 800, 60, 40)
      }
      return canvas.toDataURL('image/jpeg', 0.95).split(',')[1]!
    }),
  )
  const name = `Pictures ${info.project.name}`
  const domain = `pictures-${info.project.name}-${Date.now()}.example.com`
  const files: Record<string, Uint8Array> = {
    'index.html': strToU8(`<link rel="stylesheet" href="css/site.css"><h1>${name}</h1>${pictures.map((_, i) => `<img src="img/p${i}.jpg" alt="">`).join('')}`),
    'css/site.css': strToU8('h1 { background: url("../img/p0.jpg") }'),
  }
  pictures.forEach((data, i) => (files[`img/p${i}.jpg`] = new Uint8Array(Buffer.from(data, 'base64'))))
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: Buffer.from(zipSync(files)) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText(`${name} is published.`)).toBeVisible({ timeout: 20_000 })
  await sheet.getByRole('button', { name: 'Open site' }).click()
  await expectOrigin(domain, '/', (r) => r.status === 200)

  await page.getByRole('dialog', { name }).getByRole('button', { name: /^Performance & optimization/ }).click()
  const tools = page.getByRole('dialog', { name: 'Performance & optimization' })
  await tools.getByRole('button', { name: /^Images to WebP/ }).click()
  const images = page.getByRole('dialog', { name: 'Images to WebP' })
  // What would change comes first, with the pictures themselves; one is left out.
  const choose = images.getByRole('region', { name: 'Pictures to convert' })
  await expect(choose.getByText('12 of 12')).toBeVisible()
  await expect.poll(() => choose.locator('img').first().evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(1200)
  expect((await originGet(domain, '/')).body).toContain('p0.jpg')
  await choose.getByRole('checkbox', { name: /p11\.jpg/ }).uncheck()
  await images.getByRole('button', { name: 'Details of /css/site.css' }).click()
  await page.screenshot({ path: info.outputPath('01-choose.png') })
  await images.getByRole('button', { name: 'Convert 11 pictures' }).click()
  const log = images.getByRole('log', { name: 'Progress' })
  await expect(log).toContainText('12 pictures found in 2 files')
  await expect(log).toContainText('/img/p1.jpg → p1.webp')
  await page.screenshot({ path: info.outputPath('02-running.png') })
  await expect(images.getByText(/^11 pictures converted, .* less to download\.$/)).toBeVisible({ timeout: 60_000 })
  await expect(images.getByRole('region', { name: 'Pictures per page' })).toContainText('/index.html')
  await page.screenshot({ path: info.outputPath('03-result.png') })

  await expectOrigin(domain, '/', (r) => r.body.includes('img/p0.webp') && r.body.includes('p11.jpg') && !r.body.includes('p10.jpg'))
  expect((await originGet(domain, '/css/site.css')).body).toContain('../img/p0.webp')
  expect((await originGet(domain, '/img/p0.webp')).headers['content-type']).toBe('image/webp')
  expect((await originGet(domain, '/img/p0.jpg')).status).toBe(200)
  // The map of the site names the pictures that are left over now.
  await images.getByRole('button', { name: 'Done' }).click()
  await tools.getByRole('button', { name: /^Analyze/ }).click()
  const analyze = page.getByRole('dialog', { name: 'Analyze' })
  await analyze.getByRole('button', { name: /^Analyze/ }).click()
  await expect(analyze.getByRole('region', { name: 'File map' })).toContainText('Pictures 23', { timeout: 20_000 })
  await expect(analyze.getByRole('button', { name: /^Files no page names\s*11 files/ })).toBeVisible()
  await page.screenshot({ path: info.outputPath('04-map.png') })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
