import { expect, test } from '@playwright/test'
import { createServer, request as httpRequest } from 'node:http'
import type { AddressInfo } from 'node:net'
import { strToU8, zipSync } from 'fflate'
import { chooseOption, originGet, signIn, watchConsole } from './helpers'
import { startSMTP } from './smtp'

const formsPort = Number(process.env.E2E_FORMS_PORT ?? 18582)

/** The web server in front: the site from origin, /_zerostack/ from the forms listener. */
async function startWebServer(host: string, address: string) {
  const server = createServer((req, res) => {
    const forms = req.url?.startsWith('/_zerostack/')
    const headers = { ...req.headers, host, 'x-forwarded-for': address, ...(req.headers.origin ? { origin: `https://${host}` } : {}) }
    const up = httpRequest({ host: '127.0.0.1', port: forms ? formsPort : Number(process.env.E2E_ORIGIN_PORT ?? 18581), path: req.url, method: req.method, headers }, (answer) => {
      res.writeHead(answer.statusCode ?? 502, answer.headers)
      answer.pipe(res)
    })
    up.on('error', () => res.writeHead(502).end())
    req.pipe(up)
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/`, stop: () => (server.closeAllConnections(), server.close()) }
}

/** What a visitor's browser sends without JavaScript: such a message is held back. */
function post(host: string, address: string, fields: Record<string, string>) {
  return new Promise<number>((resolve, reject) => {
    const body = new URLSearchParams(fields).toString()
    const req = httpRequest(
      {
        host: '127.0.0.1',
        port: formsPort,
        path: '/_zerostack/form',
        method: 'POST',
        headers: { Host: host, 'X-Forwarded-For': address, Origin: `https://${host}`, 'Content-Type': 'application/x-www-form-urlencoded', 'Content-Length': Buffer.byteLength(body), Accept: 'application/json' },
      },
      (res) => {
        res.resume()
        res.on('end', () => resolve(res.statusCode ?? 0))
      },
    )
    req.on('error', reject)
    req.end(body)
  })
}

test('forms: switch on, connect, test, a visitor writes, look at a held back message and send it', async ({ page, browser }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(60_000)
  page.setDefaultTimeout(10_000)
  const problems = watchConsole(page)
  const smtp = await startSMTP()
  const domain = `forms-${info.project.name}-${Date.now()}.example.com`
  // An address may leave three messages at once; the runs must not use up each other's.
  const address = info.project.name === 'desktop' ? '203.0.113.21' : '203.0.113.22'
  const headers = async () => {
    const session = (await (await page.request.get('/api/session')).json()) as { csrf_token: string }
    return { 'X-CSRF-Token': session.csrf_token, Origin: new URL(page.url()).origin }
  }
  const connectMail = async () => {
    const current = (await (await page.request.get('/api/mail/settings')).json()) as { version?: string }
    const res = await page.request.put('/api/mail/settings', {
      headers: await headers(),
      data: { primary: 'smtp', recipients: [], retention_days: 90, language: 'auto', smtp: { host: '127.0.0.1', port: smtp.port, username: '', tls: 'none', from: 'noreply@example.com' }, version: current.version ?? '' },
    })
    expect(res.status(), await res.text()).toBe(200)
  }
  try {
    await signIn(page)
    await page.getByRole('button', { name: 'New site' }).first().click()
    const create = page.getByRole('dialog', { name: 'New site' })
    await create.getByLabel('Site name').fill('Forms')
    await create.getByLabel('Domain').fill(domain)
    await create.locator('input[type="file"]').first().setInputFiles({
      name: 'site.zip',
      mimeType: 'application/zip',
      buffer: Buffer.from(zipSync({ 'index.html': strToU8('<!doctype html><html lang="en"><body><h1>Contact</h1><form action="send.asp" method="post"><input name="email"><textarea name="message"></textarea><button>Send</button></form></body></html>') })),
    })
    await create.getByRole('button', { name: 'Create site' }).click()
    await create.getByRole('button', { name: 'Open site' }).click({ timeout: 20_000 })
    const overview = page.getByRole('dialog', { name: 'Forms', exact: true })
    await overview.getByRole('button', { name: /Forms and e-mail/ }).click()
    const sheet = page.getByRole('dialog', { name: 'Forms and e-mail' })

    // On, with the owner's address; without an e-mail service the sheet says what is missing.
    await sheet.getByRole('button', { name: /Receive messages/ }).click()
    const receive = page.getByRole('dialog', { name: 'Receive messages' })
    await receive.getByLabel("Send the site's form messages by e-mail").check()
    await receive.getByLabel("Site owner's e-mail").fill('owner@example.com')
    await receive.getByRole('button', { name: 'Save' }).click()
    await expect(receive).toBeHidden()
    await expect(sheet.getByText('Messages wait here until an e-mail service is set up.')).toBeVisible()
    await connectMail()
    await page.reload()
    // The recipient is the description of the row (its hint), not a second line.
    await expect(sheet.getByRole('button', { name: /^Receive messages/ })).toHaveAccessibleDescription('owner@example.com')
    await expect(sheet.getByText('Messages wait here')).toBeHidden()

    // The form of the page, which led to a page that is not there.
    await sheet.getByRole('button', { name: /Connect forms/ }).click()
    await page.getByRole('dialog', { name: 'Connect forms' }).getByRole('button', { name: 'Connect 1 form' }).click()
    await expect.poll(async () => (await originGet(domain)).body).toContain('data-zerostack-form')

    await sheet.getByRole('button', { name: /Send a test message/ }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Send' }).click()
    await expect(page.getByText('Sent to owner@example.com.')).toBeVisible()
    expect(smtp.mails).toHaveLength(1)

    // A visitor fills in the connected form in a browser of their own; it arrives as an e-mail.
    const web = await startWebServer(domain, address)
    const visitor = await browser.newPage()
    try {
      await visitor.goto(web.url)
      await visitor.locator('input[name=email]').fill('ada@example.com')
      await visitor.locator('textarea').fill('Greetings from a visitor: ğüşıöç')
      await visitor.waitForTimeout(2200) // as long as a person takes at least; faster is held back
      await visitor.getByRole('button', { name: 'Send' }).click()
      await expect(visitor.getByRole('status')).toHaveText('Thank you. Your message has been sent.')
      await expect(visitor.locator('textarea')).toHaveValue('')
    } finally {
      await visitor.close()
      web.stop()
    }
    await expect.poll(() => smtp.mails.length).toBe(2)
    const parts = smtp.mails[1]!.split(/\r\n\r\n/).map((p) => Buffer.from(p.split('\r\n--')[0]!.replace(/\s/g, ''), 'base64').toString('utf8'))
    expect(parts.join('\n')).toContain('Greetings from a visitor: ğüşıöç')

    // A message without the helper is held back, read here as plain text, and sent by hand.
    expect(await post(domain, address, { email: 'visitor@example.com', message: '<b>Hello</b>' })).toBe(200)
    await sheet.getByRole('button', { name: /^Messages/ }).click()
    const list = page.getByRole('dialog', { name: 'Messages' })
    await chooseOption(list.getByLabel('Show'), 'Held back')
    await list.getByRole('list', { name: 'Messages' }).getByRole('button').first().click()
    const message = page.getByRole('dialog', { name: 'Message', exact: true })
    await expect(message.getByText('<b>Hello</b>')).toBeVisible()
    await page.screenshot({ path: info.outputPath('message.png') })
    await message.getByRole('button', { name: 'Send' }).click()
    await expect.poll(() => smtp.mails.length).toBe(3)
    await expect(list.getByText('No messages like this.')).toBeVisible()
    await chooseOption(list.getByLabel('Show'), 'All messages')
    await expect(list.getByRole('list', { name: 'Messages' }).getByRole('button', { name: /Sent/ })).toHaveCount(3, { timeout: 10_000 })
    await page.screenshot({ path: info.outputPath('messages.png') })
    await page.keyboard.press('Escape')
    await page.screenshot({ path: info.outputPath('forms.png') })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(problems).toEqual([])
  } finally {
    // The server is shared with the other tests, which expect no e-mail service.
    const current = (await (await page.request.get('/api/mail/settings')).json()) as { version?: string }
    const removed = await page.request.delete('/api/mail/services/smtp', { headers: await headers(), data: { version: current.version ?? '' } })
    expect.soft(removed.status()).toBe(200)
    smtp.stop()
  }
})
