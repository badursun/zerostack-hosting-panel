import { expect, test } from '@playwright/test'
import { chooseOption, expectOrigin, signIn, siteZip } from './helpers'
import { startS3 } from './s3'

test('backups: connect storage, back up, restore a changed site, disconnect', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const s3 = await startS3()
  const name = `Backup ${info.project.name}`
  const domain = `backup-${info.project.name}-${Date.now()}.example.com`
  try {
    await signIn(page)
    await page.getByRole('button', { name: 'New site' }).first().click()
    const sheet = page.getByRole('dialog', { name: 'New site' })
    await sheet.getByLabel('Site name').fill(name)
    await sheet.getByLabel('Domain').fill(domain)
    await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
    await sheet.getByRole('button', { name: 'Create site' }).click()
    await sheet.getByRole('button', { name: 'Open site' }).click()
    const id = new URL(page.url()).searchParams.get('site')

    // The address may end with the bucket, as R2 shows it.
    await page.goto('/settings/backups')
    await page.getByRole('button', { name: 'Connect storage' }).click()
    await page.getByLabel('Address (S3 API)').fill(`${s3.url}/bkt`)
    await page.getByLabel('Access Key ID').fill('key')
    await page.getByLabel('Secret Access Key').fill('e2e-storage-secret')
    await page.screenshot({ path: info.outputPath('01-connect.png'), fullPage: true })
    await page.getByRole('button', { name: 'Test and connect' }).click()
    await expect(page.getByText('Storage connected.')).toBeVisible()
    expect(await page.content()).not.toContain('e2e-storage-secret')

    await page.getByRole('button', { name: 'Back up now' }).click()
    // The manifest is written last: then the restore point exists.
    await expect.poll(() => [...s3.objects.keys()].some((k) => k.endsWith('/manifest.json')), { timeout: 20_000 }).toBe(true)
    await expect(page.getByRole('button', { name: /Open$/ }).first()).toBeVisible()
    expect([...s3.objects.keys()].some((k) => k.startsWith(`zerostack/sites/${id}/`))).toBe(true)

    // Change the live site, then bring the backup back.
    await page.goto(`/?site=${id}&panel=files&file=/index.html`)
    await page.locator('.monaco-editor .view-lines').click()
    await page.keyboard.press('Control+A')
    await page.keyboard.type('broken page')
    await page.keyboard.press('Control+S')
    await expectOrigin(domain, '/', (r) => r.body.includes('broken page'))
    // Add a redirect after the snapshot so the restore sheet reports the rules differing.
    const added = await page.evaluate(async (siteId) => {
      const info = (await (await fetch('/api/session')).json()) as { csrf_token?: string }
      const current = (await (await fetch(`/api/sites/${siteId}/redirects`, { credentials: 'same-origin' })).json()) as { version?: string }
      const res = await fetch(`/api/sites/${siteId}/redirects`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': info.csrf_token ?? '' },
        credentials: 'same-origin',
        body: JSON.stringify({ redirects: [{ from: '/old', to: '/', code: 301 }], version: current.version ?? '' }),
      })
      return res.ok
    }, id)
    expect(added).toBe(true)

    await page.goto('/settings/backups')
    await expect(page.getByText('Last backup')).toBeVisible()
    await page.screenshot({ path: info.outputPath('02-backups.png'), fullPage: true })
    await page.getByRole('button', { name: 'Backup history' }).click()
    const history = page.getByRole('dialog', { name: 'Backup history' })
    await expect(history.getByRole('list', { name: 'Backup history' }).getByRole('listitem').first()).toBeVisible()
    await chooseOption(history.getByLabel('Result'), 'Interrupted')
    await expect(history.getByText('No entries match these filters.')).toBeVisible()
    await page.screenshot({ path: info.outputPath('02b-history.png') })
    await page.keyboard.press('Escape')
    await expect(history).toBeHidden()
    await page.getByRole('button', { name: /Open$/ }).first().click()
    const restore = page.getByRole('dialog', { name: 'Restore from backup' })
    const row = restore.getByRole('listitem').filter({ hasText: name })
    await expect(row.getByText('Files differ')).toBeVisible()
    await row.getByRole('checkbox').check()
    await restore.getByLabel(/Include site details/).check()
    await expect(row.getByText('Redirect rules differ')).toBeVisible()
    // The primary action lives in the sheet footer, visible without scrolling the list.
    await expect(restore.getByRole('button', { name: 'Restore 1 site' })).toBeInViewport()
    await page.screenshot({ path: info.outputPath('03-restore.png'), fullPage: true })
    await restore.getByRole('button', { name: 'Restore 1 site' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm.getByRole('button', { name: 'Restore', exact: true })).toBeDisabled()
    await confirm.getByLabel(/^Type .* to confirm/).fill(name)
    await confirm.getByRole('button', { name: 'Restore', exact: true }).click()
    await expect(row.getByText('Restored.')).toBeVisible()
    await expectOrigin(domain, '/', (r) => r.body.includes(`<h1>${name}</h1>`))
    await expectOrigin(domain, '/old', (r) => r.status === 404)
    await expect(page.getByRole('alertdialog')).toHaveCount(0)
    await page.keyboard.press('Escape')
    await expect(restore).toBeHidden()

    await page.getByRole('button', { name: 'Disconnect storage' }).click()
    const remove = page.getByRole('alertdialog')
    await remove.getByLabel(/^Type .* to confirm/).fill('bkt')
    await remove.getByRole('button', { name: 'Disconnect storage' }).click()
    await expect(page.getByRole('button', { name: 'Connect storage', exact: true })).toBeVisible()
  } finally {
    s3.stop()
  }
})
