import { expect, test } from '@playwright/test'
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { signIn } from './helpers'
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
        const mail = await fetch('/api/mail/settings', {
          method: 'PUT',
          headers,
          credentials: 'same-origin',
          body: JSON.stringify({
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
        const backup = await fetch('/api/backups/storage', {
          method: 'PUT',
          headers,
          credentials: 'same-origin',
          body: JSON.stringify({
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
      return [
        await send('DELETE', '/api/mail/services/resend'),
        await send('PUT', '/api/mail/settings', {
          primary: '',
          fallback_enabled: false,
          digest_enabled: true,
          recipients: [],
          retention_days: 180,
          language: 'auto',
          smtp: { host: '', port: 587, username: '', tls: 'starttls', from: '', password: '' },
          resend: { from: '', api_key: '' },
        }),
        await send('DELETE', '/api/backups/storage'),
      ]
    })
    s3.stop()
    expect(left).toEqual([true, true, true])
  }
})
