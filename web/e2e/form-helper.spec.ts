import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'

const helperPath = join(process.cwd(), '..', 'internal', 'formhelper', 'form-helper.js')
const helperSource = readFileSync(helperPath)

type Send = { contentType: string; fields: Record<string, string> }
type Fake = {
  url: string
  tokens: string[]
  sends: Send[]
  state: {
    turnstileKey: string
    noTokens?: boolean
    queue: { status: number; body: unknown }[]
    gate: Promise<void> | null
  }
  close: () => Promise<void>
}

function pageHtml(opts: { lang?: string; plain?: boolean; explicitStatus?: boolean; redirect?: string }) {
  const lang = opts.lang ?? 'en'
  const attrs = [
    'data-zerostack-form',
    'method="post"',
    'action="/_zerostack/form"',
    ...(opts.plain ? [] : ['data-success="Your message has been sent."', 'data-error="Please try again."']),
    ...(opts.redirect ? [`data-redirect="${opts.redirect}"`] : []),
  ].join(' ')
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Contact</title>
<link rel="stylesheet" href="/site.css">
<script src="/site.js" defer></script>
<script src="/_zerostack/form-helper.js" defer></script>
</head>
<body>
<form ${attrs}>
  <label for="name">Name</label><input id="name" name="name" required>
  <label for="email">E-mail</label><input id="email" name="email" type="email" required>
  <label for="message">Message</label><textarea id="message" name="message" required></textarea>
  <button type="submit">Send</button>
  ${opts.explicitStatus ? '<p data-form-status id="form-note"></p>' : ''}
</form>
<p id="site-error"></p>
</body>
</html>`
}

async function startFake(): Promise<Fake> {
  const tokens: string[] = []
  const sends: Send[] = []
  const state: Fake['state'] = { turnstileKey: '', queue: [], gate: null }
  let tokenCount = 0
  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://127.0.0.1')
    const csp = "default-src 'self'; script-src 'self' https://challenges.cloudflare.com; style-src 'self'; connect-src 'self'; frame-src https://challenges.cloudflare.com; form-action 'self'; base-uri 'self'"
    if (req.method === 'GET' && (url.pathname === '/' || url.pathname === '/thanks')) {
      if (url.pathname === '/thanks') {
        res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
        res.end('<!doctype html><html lang="en"><body><h1>Thank you</h1><p>Your message was received.</p></body></html>')
        return
      }
      const body = pageHtml({
        lang: url.searchParams.get('lang') ?? 'en',
        plain: url.searchParams.get('plain') === '1',
        explicitStatus: url.searchParams.get('status') === '1',
        redirect: url.searchParams.get('redirect') === '1' ? '/thanks' : undefined,
      })
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Content-Security-Policy': csp })
      res.end(body)
      return
    }
    if (req.method === 'GET' && url.pathname === '/site.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' })
      res.end('body { font-family: sans-serif; }\n')
      return
    }
    if (req.method === 'GET' && url.pathname === '/site.js') {
      res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8' })
      res.end(`document.querySelector('form[data-zerostack-form]').addEventListener('submit', function (event) {
        var email = event.currentTarget.elements.email.value
        if (String(email).indexOf('blocked') >= 0) {
          event.preventDefault()
          document.getElementById('site-error').textContent = 'Site validation failed'
        }
      });\n`)
      return
    }
    if (req.method === 'GET' && url.pathname === '/_zerostack/form-helper.js') {
      res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8', 'Cache-Control': 'public, max-age=3600' })
      res.end(helperSource)
      return
    }
    if (req.method === 'GET' && url.pathname === '/_zerostack/form/token') {
      if (state.noTokens) {
        res.writeHead(429, { 'Content-Type': 'application/json', 'Retry-After': '2' })
        res.end(JSON.stringify({ error: { code: 'form.busy' } }))
        return
      }
      tokenCount++
      const token = `token-${tokenCount}`
      tokens.push(token)
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
      res.end(JSON.stringify({ token, turnstile: state.turnstileKey }))
      return
    }
    if (req.method === 'POST' && url.pathname === '/_zerostack/form') {
      const chunks: Buffer[] = []
      for await (const chunk of req) chunks.push(chunk as Buffer)
      const raw = Buffer.concat(chunks).toString('utf8')
      const fields = Object.fromEntries(new URLSearchParams(raw).entries())
      sends.push({ contentType: String(req.headers['content-type'] ?? ''), fields })
      if (state.gate) await state.gate
      const queued = state.queue.shift()
      if (queued) {
        res.writeHead(queued.status, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify(queued.body))
        return
      }
      if (String(req.headers.accept ?? '').includes('application/json')) {
        res.writeHead(200, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify({ status: 'sent' }))
        return
      }
      res.writeHead(303, { Location: '/thanks' })
      res.end()
      return
    }
    res.writeHead(404)
    res.end('not found')
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/`,
    tokens,
    sends,
    state,
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections()
        server.close(() => resolve())
      }),
  }
}

async function fillForm(page: Page, values: { name?: string; email?: string; message?: string } = {}) {
  await page.getByLabel('Name').fill(values.name ?? 'Ada Lovelace')
  await page.getByLabel('E-mail').fill(values.email ?? 'ada@example.com')
  await page.getByLabel('Message').fill(values.message ?? 'Hello from the form.')
}

let fake!: Fake
let started: Fake | undefined
let external: string[]

test.beforeEach(async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  fake = started = await startFake()
  external = []
  await page.route('https://challenges.cloudflare.com/**', (route) => {
    external.push(route.request().url())
    return route.fulfill({
      status: 200,
      contentType: 'application/javascript',
      body: "window.turnstile={render:function(box,opts){box.setAttribute('data-fake-widget','1');var n=0;window.__fire=function(){n++;setTimeout(function(){opts.callback('ts-token-'+n)},0)};window.__fire();return 'w1'},reset:function(){window.__fire&&window.__fire()}};",
    })
  })
})
test.afterEach(async () => {
  await started?.close() // not there when the test was skipped
  started = undefined
})

test('sends a form without reloading and empties it', async ({ page }) => {
  await page.goto(fake.url)
  // The token is requested when the page opens, so a person is not "too fast" for the server.
  await expect.poll(() => fake.tokens.length).toBe(1)
  await page.evaluate(() => {
    const w = window as unknown as { __events: string[] }
    w.__events = []
    document.addEventListener('zerostack:sent', () => w.__events.push('sent'))
    document.addEventListener('zerostack:failed', () => w.__events.push('failed'))
  })
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends).toHaveLength(1)
  expect(fake.sends[0]?.fields).toMatchObject({
    name: 'Ada Lovelace',
    email: 'ada@example.com',
    message: 'Hello from the form.',
    _zs_trap: '',
    _zs_page: '/',
    _zs_token: 'token-1',
  })
  expect(fake.sends[0]?.fields['cf-turnstile-response']).toBeUndefined()
  expect(external).toHaveLength(0)
  expect(await page.evaluate(() => (window as unknown as { __events: string[] }).__events)).toEqual(['sent'])
  expect(page.url()).toBe(fake.url)
  // The next token is ready before the next click, so the second message is not "too fast" either.
  await expect.poll(() => fake.tokens.length).toBe(2)
  await expect(page.getByLabel('Message')).toHaveValue('')
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect.poll(() => fake.sends.length).toBe(2)
  expect(fake.sends[1]?.fields._zs_token).toBe('token-2')
  expect(fake.tokens.slice(0, 2)).toEqual(['token-1', 'token-2'])
})

test('failure keeps the typed text and can be sent again', async ({ page }) => {
  await page.goto(fake.url)
  await page.evaluate(() => {
    const w = window as unknown as { __failed: string[] }
    w.__failed = []
    document.addEventListener('zerostack:failed', (event) => w.__failed.push((event as CustomEvent<{ code: string }>).detail.code))
  })
  fake.state.queue.push({ status: 422, body: { error: { code: 'form.invalid' } } })
  await fillForm(page)
  const button = page.getByRole('button', { name: 'Send' })
  await button.click()
  await expect(page.getByRole('status')).toHaveText('Please try again.')
  await expect(page.getByLabel('Name')).toHaveValue('Ada Lovelace')
  await expect(page.getByLabel('E-mail')).toHaveValue('ada@example.com')
  await expect(page.getByLabel('Message')).toHaveValue('Hello from the form.')
  await expect(button).toBeEnabled()
  expect(await page.evaluate(() => (window as unknown as { __failed: string[] }).__failed)).toEqual(['form.invalid'])
  // A fresh attempt fetches a new token after the first one was used.
  await button.click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends.map((send) => send.fields._zs_token)).toEqual(['token-1', 'token-2'])
  await expect.poll(() => fake.tokens.length).toBe(3)
  expect(fake.tokens.slice(0, 2)).toEqual(['token-1', 'token-2'])
})

test('renews a used token from the refusal answer once without a separate GET', async ({ page }) => {
  await page.goto(fake.url)
  await expect.poll(() => fake.tokens.length).toBe(1)
  fake.state.queue.push({ status: 400, body: { error: { code: 'form.token' }, token: 'token-renewed' } })
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends.map((send) => send.fields._zs_token)).toEqual(['token-1', 'token-renewed'])
  await expect.poll(() => fake.tokens.length).toBe(2)
  expect(fake.tokens.slice(0, 1)).toEqual(['token-1'])
})

test('fetches a new token and retries once when the refusal carries none', async ({ page }) => {
  await page.goto(fake.url)
  await expect.poll(() => fake.tokens.length).toBe(1)
  fake.state.queue.push({ status: 400, body: { error: { code: 'form.token' } } })
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends.map((send) => send.fields._zs_token)).toEqual(['token-1', 'token-2'])
  await expect.poll(() => fake.tokens.length).toBe(3)
  expect(fake.tokens.slice(0, 2)).toEqual(['token-1', 'token-2'])
})

test('blocks a second submit while the first is in flight', async ({ page }) => {
  let release!: () => void
  fake.state.gate = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.goto(fake.url)
  await fillForm(page)
  const button = page.getByRole('button', { name: 'Send' })
  await button.click()
  await expect.poll(() => fake.sends.length).toBe(1)
  await expect(button).toBeDisabled()
  await page.evaluate(() => {
    const form = document.querySelector('form')
    if (form) {
      form.requestSubmit()
      form.requestSubmit()
    }
  })
  await page.waitForTimeout(60)
  expect(fake.sends).toHaveLength(1)
  release()
  fake.state.gate = null
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  await expect(button).toBeEnabled()
  expect(fake.sends).toHaveLength(1)
})

// As real sites do it: their script switches the button off and waits for a page that never comes.
test('a button that the site switched off can be pressed again after a failure', async ({ page }) => {
  await page.goto(fake.url)
  await page.evaluate(() => {
    const form = document.querySelector('form')!
    form.addEventListener('submit', () => (form.querySelector('button')!.disabled = true))
  })
  fake.state.queue.push({ status: 503, body: { error: { code: 'form.unavailable' } } })
  await fillForm(page)
  const button = page.getByRole('button', { name: 'Send' })
  await button.click()
  await expect(page.getByRole('status')).toHaveText('Please try again.')
  await expect(button).toBeEnabled()
  await button.click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  await expect(button).toBeEnabled()
})

test('a form without its own error text shows the localized unavailable message', async ({ page }) => {
  const cases = [
    { lang: 'en', text: 'Your message could not be accepted right now and was not sent. Please try again a little later.' },
    { lang: 'tr', text: 'Mesajınız şu anda kabul edilemedi ve gönderilmedi. Lütfen biraz sonra yeniden deneyin.' },
  ]
  for (const c of cases) {
    await page.goto(`${fake.url}?lang=${c.lang}&plain=1`)
    fake.state.queue.push({ status: 503, body: { error: { code: 'form.unavailable' } } })
    await fillForm(page)
    await page.getByRole('button', { name: 'Send' }).click()
    await expect(page.getByRole('status')).toHaveText(c.text)
  }
})

test('people do not meet the trap, programs that fill in everything do', async ({ page }) => {
  await page.goto(fake.url)
  const trap = page.locator('input[name="_zs_trap"]')
  await expect(trap).toHaveCount(1)
  await expect(trap).toBeHidden()
  await page.getByLabel('Message').focus()
  await page.keyboard.press('Tab')
  expect(await page.evaluate(() => document.activeElement?.getAttribute('name'))).not.toBe('_zs_trap')
  await page.evaluate(() => document.querySelectorAll('input').forEach((input) => (input.value = 'spam@example.com')))
  await page.getByLabel('Message').fill('spam')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect.poll(() => fake.sends.length).toBe(1)
  expect(fake.sends[0]?.fields._zs_trap).toBe('spam@example.com')
})

test('a message is sent without a token when none can be had', async ({ page }) => {
  fake.state.noTokens = true
  await page.goto(fake.url)
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends[0]?.fields._zs_token).toBe('')
})

test('waits once when the site is busy', async ({ page }) => {
  await page.goto(fake.url)
  await expect.poll(() => fake.tokens.length).toBe(1)
  fake.state.queue.push({ status: 429, body: { error: { code: 'form.busy' } } })
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends.map((send) => send.fields._zs_token)).toEqual(['token-1', 'token-1'])
})

test('runs after the site own validation and respects defaultPrevented', async ({ page }) => {
  await page.goto(fake.url)
  await expect.poll(() => fake.tokens.length).toBe(1)
  await fillForm(page, { email: 'blocked@example.com' })
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByText('Site validation failed')).toBeVisible()
  expect(fake.sends).toHaveLength(0)
  await page.getByLabel('E-mail').fill('ada@example.com')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  await expect.poll(() => fake.tokens.length).toBe(2)
  expect(fake.tokens[0]).toBe('token-1')
  expect(fake.sends).toHaveLength(1)
})

test('loads Turnstile only when the site answer carries a key', async ({ page }) => {
  await page.goto(fake.url)
  await expect.poll(() => fake.tokens.length).toBe(1)
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(external).toHaveLength(0)
  expect(fake.sends[0]?.fields['cf-turnstile-response']).toBeUndefined()
  await expect(page.locator('[data-zerostack-turnstile]')).toHaveCount(0)

  fake.state.turnstileKey = 'site-key'
  await page.reload()
  await expect(page.locator('[data-zerostack-turnstile]')).toHaveAttribute('data-fake-widget', '1')
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect.poll(() => fake.sends.length).toBe(2)
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(external).toHaveLength(1)
  expect(fake.sends[1]?.fields['cf-turnstile-response']).toBe('ts-token-1')
  await expect(page.locator('[data-zerostack-turnstile]')).toHaveCount(1)
})

test('loads Turnstile on page open when the token answer has a key and renews it on a token refusal', async ({ page }) => {
  fake.state.turnstileKey = 'site-key'
  fake.state.queue.push({ status: 400, body: { error: { code: 'form.token' }, token: 'token-renewed' } })
  await page.goto(fake.url)
  await expect(page.locator('[data-zerostack-turnstile]')).toHaveAttribute('data-fake-widget', '1')
  expect(fake.tokens).toEqual(['token-1'])
  expect(external).toHaveLength(1)
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect.poll(() => fake.sends.length).toBe(2)
  await expect(page.getByRole('status')).toHaveText('Your message has been sent.')
  expect(fake.sends.map((send) => send.fields._zs_token)).toEqual(['token-1', 'token-renewed'])
  expect(fake.sends.map((send) => send.fields['cf-turnstile-response'])).toEqual(['ts-token-1', 'ts-token-2'])
  await expect.poll(() => fake.tokens.length).toBe(2)
  expect(fake.tokens).toEqual(['token-1', 'token-2'])
})

test('uses an existing status target, localized defaults and redirect', async ({ page }) => {
  await page.goto(`${fake.url}?lang=tr&plain=1&status=1`)
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('#form-note')).toHaveText('Teşekkürler. Mesajınız gönderildi.')
  await expect(page.locator('#form-note')).toHaveAttribute('role', 'status')
  expect(fake.sends[0]?.fields._zs_page).toBe('/')

  await page.goto(`${fake.url}?redirect=1`)
  await fillForm(page)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page).toHaveURL(/\/thanks$/)
  await expect(page.getByRole('heading', { name: 'Thank you' })).toBeVisible()
})

test('without JavaScript the form still posts to the server', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false })
  const page = await context.newPage()
  await page.goto(fake.url)
  await fillForm(page, { name: 'Native', email: 'native@example.com', message: 'No JS' })
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('heading', { name: 'Thank you' })).toBeVisible()
  expect(fake.tokens).toHaveLength(0)
  expect(fake.sends).toHaveLength(1)
  expect(fake.sends[0]?.fields).toMatchObject({ name: 'Native', email: 'native@example.com', message: 'No JS' })
  await context.close()
})
