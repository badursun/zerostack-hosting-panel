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
  await page.screenshot({ path: info.outputPath('01-intro.png') })
  await images.getByRole('button', { name: 'Start converting' }).click()
  const log = images.getByRole('log', { name: 'Progress' })
  await expect(log).toContainText('12 pictures found in 2 files')
  await expect(log).toContainText('/img/p1.jpg → p1.webp')
  await page.screenshot({ path: info.outputPath('02-running.png') })
  await expect(images.getByText(/^12 pictures converted, .* less to download\.$/)).toBeVisible({ timeout: 60_000 })
  await expect(images.getByRole('region', { name: 'Pictures per page' })).toContainText('/index.html')
  await page.screenshot({ path: info.outputPath('03-result.png') })

  await expectOrigin(domain, '/', (r) => r.body.includes('img/p0.webp') && !r.body.includes('.jpg'))
  expect((await originGet(domain, '/css/site.css')).body).toContain('../img/p0.webp')
  expect((await originGet(domain, '/img/p0.webp')).headers['content-type']).toBe('image/webp')
  expect((await originGet(domain, '/img/p0.jpg')).status).toBe(200)
  // The map of the site names the pictures that are left over now.
  await images.getByRole('button', { name: 'Done' }).click()
  await tools.getByRole('button', { name: /^Analyze/ }).click()
  const analyze = page.getByRole('dialog', { name: 'Analyze' })
  await analyze.getByRole('button', { name: /^Analyze/ }).click()
  await expect(analyze.getByRole('region', { name: 'File map' })).toContainText('Pictures 24', { timeout: 20_000 })
  await expect(analyze.getByRole('button', { name: /^Files no page names\s*12 files/ })).toBeVisible()
  await page.screenshot({ path: info.outputPath('04-map.png') })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
