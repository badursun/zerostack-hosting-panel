import { expect, test } from '@playwright/test'
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { password as e2ePassword, signIn } from './helpers'
import { startS3 } from './s3'

function filesUnder(dir: string): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name)
    if (entry.isDirectory()) out.push(...filesUnder(full))
    else if (entry.isFile()) out.push(full)
  }
  return out
}

// A secret given to the server at start-up or stored through the API must never appear in the
// built browser bundle or in any asset the panel serves.
test('secrets never reach the browser bundle', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'the bundle is the same in every browser')
  const envSecret = 'ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=' // scripts/e2e-server.sh dev key
  const mailCanary = 're_e2e_bundle_canary_7142'
  const storageCanary = 'e2e-bundle-storage-canary-8831'
  const s3 = await startS3()
  try {
    await signIn(page)
    const stored = await page.evaluate(
      async ({ mailCanary, storageCanary, s3url }) => {
        const info = (await (await fetch('/api/session')).json()) as { csrf_token?: string }
        const headers = { 'Content-Type': 'application/json', 'X-CSRF-Token': info.csrf_token ?? '' }
        const mailCurrent = (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string }
        const mail = await fetch('/api/mail/settings', {
          method: 'PUT',
          headers,
          credentials: 'same-origin',
          body: JSON.stringify({
            version: mailCurrent.version ?? '',
            primary: 'resend',
            fallback_enabled: false,
            digest_enabled: false,
            recipients: ['ops@example.com'],
            retention_days: 90,
            language: 'auto',
            smtp: { host: '', port: 587, username: '', tls: 'starttls', from: '', password: '' },
            resend: { from: 'noreply@example.com', api_key: mailCanary },
          }),
        })
        const backupCurrent = (await (await fetch('/api/backups', { credentials: 'same-origin' })).json()) as { storage_version?: string }
        const backup = await fetch('/api/backups/storage', {
          method: 'PUT',
          headers,
          credentials: 'same-origin',
          body: JSON.stringify({
            version: backupCurrent.storage_version ?? '',
            endpoint: `${s3url}/bkt`,
            bucket: '',
            region: '',
            prefix: '',
            access_key: 'key',
            secret_key: storageCanary,
          }),
        })
        return { mail: mail.status, backup: backup.status }
      },
      { mailCanary, storageCanary, s3url: s3.url },
    )
    expect(stored.mail).toBe(200)
    expect(stored.backup).toBe(200)

    const canaries = [envSecret, mailCanary, storageCanary].map((c) => Buffer.from(c))
    const dist = join(process.cwd(), 'dist')
    const files = filesUnder(dist)
    expect(files.some((f) => f.endsWith('.js'))).toBe(true)
    for (const file of files) {
      const data = readFileSync(file)
      for (const canary of canaries) {
        expect(data.includes(canary), `${relative(dist, file)} contains a secret`).toBe(false)
      }
    }
    // The assets served over HTTP are the same files; also check the panel page itself.
    const html = await (await page.request.get('/')).text()
    for (const canary of canaries) expect(html).not.toContain(canary.toString())
    for (const file of files.filter((f) => /\.(js|css|html|json|svg)$/.test(f))) {
      const rel = '/' + relative(dist, file).split(sep).join('/')
      const res = await page.request.get(rel === '/index.html' ? '/' : rel)
      if (!res.ok()) continue
      const body = await res.text()
      for (const canary of canaries) {
        expect(body.includes(canary.toString()), `${rel} served a secret`).toBe(false)
      }
    }
  } finally {
    // Leave the shared server as it was found: the other tests start without storage and services.
    const left = await page.evaluate(async () => {
      const info = (await (await fetch('/api/session')).json()) as { csrf_token?: string }
      const send = async (method: string, path: string, body?: unknown) =>
        (await fetch(path, { method, headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': info.csrf_token ?? '' }, body: body ? JSON.stringify(body) : undefined })).ok
      const mail1 = (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string }
      const removed = await send('DELETE', '/api/mail/services/resend', { version: mail1.version ?? '' })
      const mail2 = (await (await fetch('/api/mail/settings', { credentials: 'same-origin' })).json()) as { version?: string }
      const reset = await send('PUT', '/api/mail/settings', {
        version: mail2.version ?? '',
        primary: '',
        fallback_enabled: false,
        digest_enabled: true,
        recipients: [],
        retention_days: 180,
        language: 'auto',
        smtp: { host: '', port: 587, username: '', tls: 'starttls', from: '', password: '' },
        resend: { from: '', api_key: '' },
      })
      const backup = (await (await fetch('/api/backups', { credentials: 'same-origin' })).json()) as { storage_version?: string }
      const disconnected = await send('DELETE', '/api/backups/storage', { version: backup.storage_version ?? '' })
      return [removed, reset, disconnected]
    })
    s3.stop()
    expect(left).toEqual([true, true, true])
  }
})

test('a wrong current password stays on the form, and changing it refreshes the sessions', async ({ page, browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'the shared admin password is restored; one browser is enough')
  const changedPassword = 'e2e changed password 123'
  await signIn(page)
  const base = new URL(page.url()).origin
  await page.goto('/settings/security')

  // A wrong current password is a field error, not the end of the session.
  await page.getByLabel('Current password').fill('not the current password')
  await page.getByLabel('New password', { exact: true }).fill(changedPassword)
  await page.getByLabel('Repeat password').fill(changedPassword)
  await page.getByRole('button', { name: 'Change password' }).click()
  await expect(page.getByText('The current password is wrong.')).toBeVisible()
  await expect(page.getByLabel('Current password')).toHaveAttribute('aria-invalid', 'true')
  await expect(page.getByRole('heading', { name: 'Settings' })).toBeVisible()
  const session = await page.request.get(`${base}/api/session`)
  expect(((await session.json()) as { authenticated?: boolean }).authenticated).toBe(true)

  const other = await browser.newContext({ userAgent: 'e2e-other-browser' })
  let switched = false
  try {
    const login = await other.request.post(`${base}/api/session`, {
      headers: { Origin: base },
      data: { username: 'admin', password: e2ePassword },
    })
    expect(login.ok()).toBe(true)
    await page.goto('/settings/security')
    await expect(page.getByText('e2e-other-browser')).toBeVisible()

    await page.getByLabel('Current password').fill(e2ePassword)
    await page.getByLabel('New password', { exact: true }).fill(changedPassword)
    await page.getByLabel('Repeat password').fill(changedPassword)
    const changeResponse = page.waitForResponse((r) => r.url().endsWith('/api/account/password') && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Change password' }).click()
    expect((await changeResponse).status()).toBe(200)
    switched = true
    await expect(page.getByText('Password changed. Other sessions were signed out.')).toBeVisible()
    // Other sessions are gone from the server: the list on this screen updates without a reload.
    await expect(page.getByText('e2e-other-browser')).toHaveCount(0)

    // A new session appears, and signing out the other sessions refreshes the list too.
    const relogin = await other.request.post(`${base}/api/session`, {
      headers: { Origin: base },
      data: { username: 'admin', password: changedPassword },
    })
    expect(relogin.ok()).toBe(true)
    await page.goto('/settings/security')
    await expect(page.getByText('e2e-other-browser')).toBeVisible()
    await page.getByRole('button', { name: 'Sign out other sessions' }).click()
    const confirm = page.getByRole('alertdialog')
    await confirm.getByRole('button', { name: 'Sign out other sessions' }).click()
    await expect(page.getByText('e2e-other-browser')).toHaveCount(0)
  } finally {
    if (switched) {
      await page.goto('/settings/security')
      await page.getByLabel('Current password').fill(changedPassword)
      await page.getByLabel('New password', { exact: true }).fill(e2ePassword)
      await page.getByLabel('Repeat password').fill(e2ePassword)
      await page.getByRole('button', { name: 'Change password' }).click()
      await expect(page.getByText('Password changed. Other sessions were signed out.')).toBeVisible()
    }
    await other.close()
  }
})
