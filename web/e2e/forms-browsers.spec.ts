import { expect, test } from '@playwright/test'
import { createServer, request as httpRequest } from 'node:http'
import type { AddressInfo } from 'node:net'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { zipSync } from 'fflate'
import { originGet, signIn } from './helpers'
import { startSMTP } from './smtp'

const formsPort = Number(process.env.E2E_FORMS_PORT ?? 18582)
const originPort = Number(process.env.E2E_ORIGIN_PORT ?? 18581)

/** The example test site as a ZIP, as a release ships it. */
function testSiteZip(): Buffer {
  const root = fileURLToPath(new URL('../../examples/test-site', import.meta.url))
  const files: Record<string, Uint8Array> = {}
  const walk = (dir: string) => {
    for (const name of readdirSync(dir)) {
      const path = join(dir, name)
      if (statSync(path).isDirectory()) walk(path)
      else files[relative(root, path).split('\\').join('/')] = readFileSync(path)
    }
  }
  walk(root)
  return Buffer.from(zipSync(files))
}

/**
 * The web server in front of the site, as Caddy or Traefik would be: the site from origin and
 * /_zerostack/ from the forms listener. The page is served from 127.0.0.1 here, so a present
 * Origin is renamed to the site's domain, as a visitor on that domain would send it; every other
 * header (Sec-Fetch-Site among them) passes as this browser sent it.
 */
async function startWebServer(host: string, address: string) {
  const server = createServer((req, res) => {
    const forms = req.url?.startsWith('/_zerostack/')
    const headers = { ...req.headers, host, 'x-forwarded-for': address, ...(req.headers.origin && req.headers.origin !== 'null' ? { origin: `https://${host}` } : {}) }
    const up = httpRequest({ host: '127.0.0.1', port: forms ? formsPort : originPort, path: req.url, method: req.method, headers }, (answer) => {
      res.writeHead(answer.statusCode ?? 502, answer.headers)
      answer.pipe(res)
    })
    up.on('error', () => res.writeHead(502).end())
    req.pipe(up)
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, stop: () => (server.closeAllConnections(), server.close()) }
}

// A real visitor's browser sends the example site's contact form and the message arrives:
// what the forms service checks about where a post comes from does not stop it, in Chromium,
// WebKit and Firefox.
test('a visitor sends the example site’s contact form', async ({ page, browser }, info) => {
  test.skip(!['desktop', 'webkit', 'firefox'].includes(info.project.name), 'one browser of each engine')
  test.setTimeout(90_000)
  const smtp = await startSMTP()
  const domain = `visitor-${info.project.name}-${Date.now()}.example.com`
  // A visitor address of its own per run: an address may send only a few messages at once.
  const address = `198.51.100.${10 + Math.floor(Math.random() * 240)}`
  const headers = async () => {
    const session = (await (await page.request.get('/api/session')).json()) as { csrf_token: string }
    return { 'X-CSRF-Token': session.csrf_token, Origin: new URL(page.url()).origin }
  }
  const web = await startWebServer(domain, address)
  try {
    await signIn(page)
    let res = await page.request.post('/api/sites', {
      headers: await headers(),
      multipart: { name: 'Visitor', domain, expires_on: '2030-01-01', owner_email: 'owner@example.com', file: { name: 'test-site.zip', mimeType: 'application/zip', buffer: testSiteZip() } },
    })
    expect(res.status(), await res.text()).toBe(201)
    const id = ((await res.json()) as { site: { id: string } }).site.id
    const mail = (await (await page.request.get('/api/mail/settings')).json()) as { version?: string }
    res = await page.request.put('/api/mail/settings', {
      headers: await headers(),
      data: { primary: 'smtp', recipients: [], retention_days: 90, language: 'auto', smtp: { host: '127.0.0.1', port: smtp.port, username: '', tls: 'none', from: 'noreply@example.com' }, version: mail.version ?? '' },
    })
    expect(res.status(), await res.text()).toBe(200)
    const forms = (await (await page.request.get(`/api/sites/${id}/forms`)).json()) as { version: string }
    res = await page.request.put(`/api/sites/${id}/forms`, { headers: await headers(), data: { enabled: true, version: forms.version } })
    expect(res.status(), await res.text()).toBe(200)

    // Origin picks up a new site within a moment; the visitor comes once it is served.
    await expect.poll(async () => (await originGet(domain, '/iletisim/')).status, { timeout: 15_000 }).toBe(200)
    const visitor = await browser.newPage()
    try {
      const posts: { status: number; site: string | null }[] = []
      visitor.on('response', (r) => {
        if (r.url().endsWith('/_zerostack/form') && r.request().method() === 'POST') posts.push({ status: r.status(), site: r.request().headers()['sec-fetch-site'] ?? null })
      })
      await visitor.goto(`${web.url}/iletisim/`)
      await visitor.getByLabel('Adınız').fill('Ada')
      await visitor.getByLabel('E-posta adresiniz').fill('ada@example.com')
      await visitor.locator('textarea[name=mesaj]').fill(`Merhaba from ${info.project.name}`)
      await visitor.waitForTimeout(2200) // as long as a person takes at least; faster is held back
      await visitor.getByRole('button', { name: 'Mesajı gönder' }).click()
      await expect.poll(() => posts.length, { timeout: 15_000 }).toBeGreaterThan(0)
      expect(posts[0]!.status, `the form post (Sec-Fetch-Site: ${posts[0]!.site})`).toBe(200)
    } finally {
      await visitor.close()
    }
    await expect.poll(() => smtp.mails.length, { timeout: 20_000 }).toBeGreaterThan(0)
    const parts = smtp.mails[0]!.split(/\r\n\r\n/).map((p) => Buffer.from(p.split('\r\n--')[0]!.replace(/\s/g, ''), 'base64').toString('utf8'))
    expect(parts.join('\n')).toContain(`Merhaba from ${info.project.name}`)
  } finally {
    // The server is shared with the other tests, which expect no e-mail service.
    const current = (await (await page.request.get('/api/mail/settings')).json()) as { version?: string }
    const removed = await page.request.delete('/api/mail/services/smtp', { headers: await headers(), data: { version: current.version ?? '' } })
    expect.soft(removed.status()).toBe(200)
    web.stop()
    smtp.stop()
  }
})
