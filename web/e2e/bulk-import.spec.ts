import { expect, test } from '@playwright/test'
import { expectOrigin, signIn, siteZip, watchConsole } from './helpers'

test('new site: several ZIPs become several sites', async ({ page }, info) => {
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const stamp = `${info.project.name}-${Date.now()}`
  const plain = `${stamp}-a.example.com`
  const legacy = `${stamp}-legacy.example.com`
  const manifest = {
    format: 'zerostack-site-1',
    name: `Legacy ${stamp}`,
    domain: legacy,
    redirects: [{ from: '/haber.asp?id=7', to: '/', code: 301 }],
  }
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.locator('input[type=file]').setInputFiles([
    { name: `${plain}.zip`, mimeType: 'application/zip', buffer: siteZip('Plain') },
    { name: 'legacy.zip', mimeType: 'application/zip', buffer: siteZip('Legacy') },
    { name: 'legacy.site.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(manifest)) },
  ])

  // One row per ZIP, filled in from the file name or the export's site.json.
  const plainRow = sheet.getByRole('group', { name: `${plain}.zip` })
  const legacyRow = sheet.getByRole('group', { name: 'legacy.zip' })
  await expect(plainRow.getByLabel('Domain')).toHaveValue(plain)
  await expect(legacyRow.getByLabel('Site name')).toHaveValue(manifest.name)
  await expect(legacyRow.getByLabel('Domain')).toHaveValue(legacy)
  await expect(legacyRow.getByText('1 redirect comes with it.')).toBeVisible()

  // The same domain twice is marked and stops the import until it is fixed.
  await plainRow.getByLabel('Domain').fill(legacy)
  await expect(plainRow.getByText(`${legacy} is used twice in this list.`)).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Import 2 sites' })).toBeDisabled()
  await page.screenshot({ path: info.outputPath('bulk-rows.png'), fullPage: true })
  await plainRow.getByLabel('Domain').fill(plain)
  await sheet.getByRole('button', { name: 'Import 2 sites' }).click()

  await expect(plainRow.getByText(`${plain} is published on ${plain}.`)).toBeVisible({ timeout: 60_000 })
  await expect(legacyRow.getByText(`${manifest.name} is published on ${legacy}.`)).toBeVisible({ timeout: 60_000 })
  await expect(sheet.getByText('2 added, 0 failed.')).toBeVisible()
  await expectOrigin(plain, '/', (r) => r.status === 200 && r.body.includes('<h1>Plain</h1>'))
  await expectOrigin(legacy, '/haber.asp?id=7', (r) => r.status === 301 && r.headers.location === '/')
  await page.screenshot({ path: info.outputPath('bulk-import.png'), fullPage: true })

  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByText(manifest.name, { exact: true }).filter({ visible: true }).first()).toBeVisible()
  // WebKit reports runtime <style> elements without the nonce (known, see panel.spec.ts).
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
