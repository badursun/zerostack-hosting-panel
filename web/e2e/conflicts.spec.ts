import { expect, test, type Page } from '@playwright/test'
import { password as e2ePassword, signIn, siteZip } from './helpers'
import { startS3 } from './s3'

async function createSite(page: Page, name: string, domain: string): Promise<string> {
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText('is published.')).toBeVisible({ timeout: 20_000 })
  await sheet.getByRole('button', { name: 'Done' }).click()
  const id = await page.evaluate(async (siteName) => {
    const data = (await (await fetch('/api/sites')).json()) as { sites: { id: string; name: string }[] }
    return data.sites.find((s) => s.name === siteName)?.id ?? ''
  }, name)
  expect(id).not.toBe('')
  return id
}

async function csrf(page: Page): Promise<string> {
  return page.evaluate(async () => ((await (await fetch('/api/session')).json()) as { csrf_token?: string }).csrf_token ?? '')
}

test('redirects: a stale tab shows what changed and can add its rule on top', async ({ page, context }, info) => {
  test.skip(info.project.name !== 'desktop', 'two tabs are checked on desktop')
  test.setTimeout(120_000)
  const stamp = Date.now()
  const domain = `conflict-redirects-${stamp}.example.com`
  await signIn(page)
  const id = await createSite(page, `Redirects ${stamp}`, domain)
  const url = `/sites?site=${id}&panel=redirects`

  const other = await context.newPage()
  await page.goto(url)
  await other.goto(url)
  const a = page.getByRole('dialog', { name: 'Redirects' })
  const b = other.getByRole('dialog', { name: 'Redirects' })
  await expect(a.getByRole('button', { name: 'Add rule' })).toBeVisible()
  await expect(b.getByRole('button', { name: 'Add rule' })).toBeVisible()

  await a.getByRole('button', { name: 'Add rule' }).click()
  await a.getByLabel('From path').fill('/from-a')
  await a.getByLabel('To', { exact: true }).fill('/to-a')
  const savedA = page.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}/redirects`) && r.request().method() === 'PUT')
  await a.getByRole('button', { name: 'Save', exact: true }).click()
  expect((await savedA).status()).toBe(200)

  // The second tab still holds the old (empty) list and its own typed rule.
  await b.getByRole('button', { name: 'Add rule' }).click()
  await b.getByLabel('From path').fill('/from-b')
  await b.getByLabel('To', { exact: true }).fill('/to-b')
  const stale = other.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}/redirects`) && r.request().method() === 'PUT')
  await b.getByRole('button', { name: 'Save', exact: true }).click()
  expect((await stale).status()).toBe(409)
  await expect(b.getByRole('alert').filter({ hasText: 'Changed elsewhere' })).toBeVisible()
  await expect(b.getByText('/from-a')).toBeVisible()
  await expect(b.getByLabel('From path')).toHaveValue('/from-b')

  const merged = other.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}/redirects`) && r.request().method() === 'PUT')
  await b.getByRole('button', { name: 'Keep my changes' }).click()
  expect((await merged).status()).toBe(200)
  await expect
    .poll(async () => {
      const body = (await (await page.request.get(`/api/sites/${id}/redirects`)).json()) as { redirects: { from: string; to: string }[] }
      return body.redirects.map((r) => `${r.from}=${r.to}`).sort()
    })
    .toEqual(['/from-a=/to-a', '/from-b=/to-b'])
  await other.close()
})

test('domains: a stale tab keeps its typed address and adds it on top', async ({ page, context }, info) => {
  test.skip(info.project.name !== 'desktop', 'two tabs are checked on desktop')
  test.setTimeout(120_000)
  const stamp = Date.now()
  const domain = `conflict-domains-${stamp}.example.com`
  await signIn(page)
  const id = await createSite(page, `Domains ${stamp}`, domain)
  const url = `/sites?site=${id}&panel=domains`
  const other = await context.newPage()
  await page.goto(url)
  await other.goto(url)
  const a = page.getByRole('dialog', { name: 'Domains and SSL' })
  const b = other.getByRole('dialog', { name: 'Domains and SSL' })
  await expect(a.getByRole('button', { name: 'Add an address' })).toBeVisible()
  await expect(b.getByRole('button', { name: 'Add an address' })).toBeVisible()

  await a.getByRole('button', { name: 'Add an address' }).click()
  const addA = page.getByRole('dialog', { name: 'Add an address' })
  await addA.getByLabel('Subdomain').fill('first')
  const savedA = page.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}`) && r.request().method() === 'PATCH')
  await addA.getByRole('button', { name: 'Add and continue' }).click()
  expect((await savedA).status()).toBe(200)
  await expect(addA.getByText(`first.${domain} was added.`)).toBeVisible()
  await addA.getByRole('button', { name: 'Done' }).click()

  await b.getByRole('button', { name: 'Add an address' }).click()
  const addB = other.getByRole('dialog', { name: 'Add an address' })
  await addB.getByLabel('Subdomain').fill('second')
  const stale = other.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}`) && r.request().method() === 'PATCH')
  await addB.getByRole('button', { name: 'Add and continue' }).click()
  expect((await stale).status()).toBe(409)
  await expect(addB.getByRole('alert').filter({ hasText: 'Changed elsewhere' })).toBeVisible()
  await expect(addB.getByText(`first.${domain}`)).toBeVisible()
  await expect(addB.getByLabel('Subdomain')).toHaveValue('second')
  const merged = other.waitForResponse((r) => r.url().endsWith(`/api/sites/${id}`) && r.request().method() === 'PATCH')
  await addB.getByRole('button', { name: 'Keep my changes' }).click()
  expect((await merged).status()).toBe(200)
  await expect
    .poll(async () => {
      const body = (await (await page.request.get(`/api/sites/${id}`)).json()) as { site: { domains: { name: string }[] } }
      return body.site.domains.map((d) => d.name).sort()
    })
    .toEqual([`first.${domain}`, `second.${domain}`, domain].sort())
  await other.close()
})

test('backup storage: a stale save reloads the complete overview without breaking the page', async ({ page, context }, info) => {
  test.skip(info.project.name !== 'desktop', 'two tabs are checked on desktop')
  test.setTimeout(120_000)
  const s3 = await startS3()
  try {
    await signIn(page)
    await page.goto('/settings/backups')
    await page.getByRole('button', { name: 'Connect storage' }).click()
    await page.getByLabel('Address (S3 API)').fill(`${s3.url}/bkt`)
    await page.getByLabel('Access Key ID').fill('key')
    await page.getByLabel('Secret Access Key').fill('e2e-storage-secret')
    await page.getByRole('button', { name: 'Test and connect' }).click()
    await expect(page.getByText('Storage connected.')).toBeVisible()

    const other = await context.newPage()
    await other.goto('/settings/backups')
    await expect(other.getByRole('button', { name: 'Change', exact: true })).toBeVisible()
    await other.getByRole('button', { name: 'Change', exact: true }).click()
    const form = other.getByRole('dialog', { name: 'Change' })

    // The first tab changes the folder while the second tab's form still holds the old one.
    const token = await csrf(page)
    const changed = await page.evaluate(async (t) => {
      const current = (await (await fetch('/api/backups', { credentials: 'same-origin' })).json()) as {
        storage_version?: string
        storage?: { endpoint: string; bucket: string; region: string; access_key: string }
      }
      const st = current.storage
      const res = await fetch('/api/backups/storage', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t },
        credentials: 'same-origin',
        body: JSON.stringify({
          version: current.storage_version ?? '',
          endpoint: st?.endpoint ?? '',
          bucket: st?.bucket ?? '',
          region: st?.region ?? '',
          prefix: 'newer',
          access_key: st?.access_key ?? 'key',
          secret_key: '',
        }),
      })
      return res.status
    }, token)
    expect(changed).toBe(200)

    const stale = other.waitForResponse((r) => r.url().endsWith('/api/backups/storage') && r.request().method() === 'PUT')
    await form.getByRole('button', { name: 'Test and connect' }).click()
    expect((await stale).status()).toBe(409)
    await expect(form.getByRole('alert').filter({ hasText: 'Changed elsewhere' })).toBeVisible()
    await expect(form.getByRole('listitem').filter({ hasText: 'newer' })).toBeVisible()
    await form.getByRole('button', { name: 'Load the newer version' }).click()
    // The cached overview is replaced with the complete current state; the page stays alive
    // and shows the newer folder instead of failing on missing runs/snapshots.
    await expect(other.getByRole('dialog', { name: 'Change' })).toBeVisible()
    await other.getByRole('dialog', { name: 'Change' }).getByRole('button', { name: 'Cancel' }).click()
    await expect(other.getByText('newer').first()).toBeVisible()
    await expect(other.getByText('Back up now')).toBeVisible()
  } finally {
    const token = await csrf(page).catch(() => '')
    await page
      .evaluate(async (t) => {
        const current = (await (await fetch('/api/backups', { credentials: 'same-origin' })).json()) as { configured?: boolean; storage_version?: string }
        if (!current.configured) return
        await fetch('/api/backups/storage', {
          method: 'DELETE',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t },
          credentials: 'same-origin',
          body: JSON.stringify({ version: current.storage_version ?? '' }),
        })
      }, token)
      .catch(() => undefined)
    s3.stop()
  }
})

test('editor: a session that ends elsewhere hides the text and restores the draft after signing in again', async ({ page, browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  test.setTimeout(120_000)
  const stamp = Date.now()
  const domain = `draft-${stamp}.example.com`
  const name = `Draft ${stamp}`
  const secretText = `draft text ${stamp} must survive`
  await signIn(page)
  const id = await createSite(page, name, domain)
  const url = `/sites?site=${id}&panel=files&file=%2Findex.html`
  await page.goto(url)
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(name)
  await page.locator('.monaco-editor .view-lines').click()
  await page.keyboard.press('Control+A')
  await page.keyboard.type(secretText)
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(secretText)

  // Another browser ends this session; the editor's save is refused with 401.
  const second = await browser.newContext()
  const other = await second.newPage()
  await signIn(other)
  const token = await csrf(other)
  const ended = await other.evaluate(async (t) => (await fetch('/api/account/sessions', { method: 'DELETE', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': t }, credentials: 'same-origin' })).status, token)
  expect(ended).toBe(200)
  await second.close()

  await page.getByRole('button', { name: 'Save', exact: true }).last().click()
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()
  // The login screen must not keep the old editor content in the DOM or in any browser storage.
  expect(await page.locator('body').innerText()).not.toContain(secretText)
  expect(await page.content()).not.toContain(secretText)
  expect(await page.locator('[role="dialog"]').count()).toBe(0)
  const storage = await page.evaluate(() => ({ local: { ...localStorage }, session: { ...sessionStorage }, url: location.href }))
  expect(JSON.stringify(storage.local)).not.toContain(secretText)
  expect(JSON.stringify(storage.session)).not.toContain(secretText)
  expect(storage.url).not.toContain(encodeURIComponent(secretText))

  // Signing in again in the same tab reopens the same file with the in-memory draft.
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill(e2ePassword)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(secretText)
  const saved = page.waitForResponse((r) => r.url().includes(`/api/sites/${id}/files/text`) && r.request().method() === 'PUT')
  await page.getByRole('button', { name: 'Save', exact: true }).last().click()
  expect((await saved).status()).toBe(200)
  await expect(page.getByText('Saved and published.')).toBeVisible()
  const stored = (await (await page.request.get(`/api/sites/${id}/files/text?path=%2Findex.html`)).json()) as { content: string }
  expect(stored.content).toContain(secretText)
})

test('editor: explicit sign out asks before discarding a draft, then clears it', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  test.setTimeout(120_000)
  const stamp = Date.now()
  const domain = `draft-logout-${stamp}.example.com`
  const name = `Logout ${stamp}`
  const draftText = `logout draft ${stamp}`
  await signIn(page)
  const id = await createSite(page, name, domain)
  await page.goto(`/sites?site=${id}&panel=files&file=%2Findex.html`)
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(name)
  await page.locator('.monaco-editor .view-lines').click()
  await page.keyboard.press('Control+A')
  await page.keyboard.type(draftText)
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(draftText)

  // The sheet backdrop covers the sidebar for the pointer; the same menu is reachable from
  // the keyboard by focusing its trigger, as a keyboard user would before the sheet opens.
  const openAccountMenu = async () => {
    await page.getByRole('button', { name: 'Account menu' }).focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('menuitem', { name: 'Sign out' })).toBeVisible()
  }
  await openAccountMenu()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog).toContainText('unsaved changes in the editor')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(draftText)

  await openAccountMenu()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()
  expect(await page.locator('body').innerText()).not.toContain(draftText)

  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill(e2ePassword)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(name)
  await expect(page.locator('.monaco-editor .view-lines')).not.toContainText(draftText)
})
