import { expect, test } from '@playwright/test'
import { request as httpRequest } from 'node:http'
import { strToU8, zipSync } from 'fflate'
import { chooseOption, originGet, signIn, watchConsole } from './helpers'
import { startSMTP } from './smtp'

const formsPort = Number(process.env.E2E_FORMS_PORT ?? 18582)

/** What a visitor's browser sends without JavaScript: such a message is held back. */
function post(host: string, fields: Record<string, string>) {
  return new Promise<number>((resolve, reject) => {
    const body = new URLSearchParams(fields).toString()
    const req = httpRequest(
      {
        host: '127.0.0.1',
        port: formsPort,
        path: '/_zerostack/form',
        method: 'POST',
        headers: { Host: host, Origin: `https://${host}`, 'Content-Type': 'application/x-www-form-urlencoded', 'Content-Length': Buffer.byteLength(body), Accept: 'application/json' },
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

test('forms: switch on, connect, test, look at a held back message and send it', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(60_000)
  page.setDefaultTimeout(10_000)
  const problems = watchConsole(page)
  const smtp = await startSMTP()
  const domain = `forms-${info.project.name}-${Date.now()}.example.com`
  const settings = async (primary: string) => {
    const session = (await (await page.request.get('/api/session')).json()) as { csrf_token: string }
    const res = await page.request.put('/api/mail/settings', {
      headers: { 'X-CSRF-Token': session.csrf_token, Origin: new URL(page.url()).origin },
      data: { primary, recipients: [], retention_days: 90, language: 'auto', smtp: { host: '127.0.0.1', port: smtp.port, username: '', tls: 'none', from: 'noreply@example.com' } },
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
    await settings('smtp')
    await page.reload()
    await expect(sheet.getByText('owner@example.com')).toBeVisible()
    await expect(sheet.getByText('Messages wait here')).toBeHidden()

    // The form of the page, which led to a page that is not there.
    await sheet.getByRole('button', { name: /Connect forms/ }).click()
    await page.getByRole('dialog', { name: 'Connect forms' }).getByRole('button', { name: 'Connect 1 form' }).click()
    await expect.poll(async () => (await originGet(domain)).body).toContain('data-zerostack-form')

    await sheet.getByRole('button', { name: /Send a test message/ }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Send' }).click()
    await expect(page.getByText('Sent to owner@example.com.')).toBeVisible()
    expect(smtp.mails).toHaveLength(1)

    // A message without the helper is held back, read here as plain text, and sent by hand.
    expect(await post(domain, { email: 'visitor@example.com', message: '<b>Hello</b>' })).toBe(200)
    await sheet.getByRole('button', { name: /^Messages/ }).click()
    const list = page.getByRole('dialog', { name: 'Messages' })
    await chooseOption(list.getByLabel('Show'), 'Held back')
    await list.getByRole('list', { name: 'Messages' }).getByRole('button').first().click()
    const message = page.getByRole('dialog', { name: 'Message', exact: true })
    await expect(message.getByText('<b>Hello</b>')).toBeVisible()
    await page.screenshot({ path: info.outputPath('message.png') })
    await message.getByRole('button', { name: 'Send' }).click()
    await expect.poll(() => smtp.mails.length).toBe(2)
    await expect(list.getByText('No messages like this.')).toBeVisible()
    await chooseOption(list.getByLabel('Show'), 'All messages')
    await expect(list.getByRole('list', { name: 'Messages' }).getByRole('button', { name: /Sent/ })).toHaveCount(2, { timeout: 10_000 })
    await page.screenshot({ path: info.outputPath('messages.png') })
    await page.keyboard.press('Escape')
    await page.screenshot({ path: info.outputPath('forms.png') })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(problems).toEqual([])
  } finally {
    await settings('').catch(() => undefined) // the server is shared with the other tests
    smtp.stop()
  }
})
