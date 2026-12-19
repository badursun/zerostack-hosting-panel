import { request as httpRequest } from 'node:http'
import { strToU8, zipSync } from "fflate"
import { expect, type Locator, type Page } from '@playwright/test'

export const password = process.env.E2E_PASSWORD ?? 'e2e test password'
const originPort = Number(process.env.E2E_ORIGIN_PORT ?? 18581)

/** GET from origin with a Host header (as the reverse proxy would send it). */
export function originGet(host: string, path = '/', headers: Record<string, string> = {}) {
  return new Promise<{ status: number; body: string; headers: Record<string, string | string[] | undefined> }>((resolve, reject) => {
    const req = httpRequest({ host: '127.0.0.1', port: originPort, path, headers: { Host: host, ...headers } }, (res) => {
      let body = ''
      res.setEncoding('utf8')
      res.on('data', (c) => (body += c))
      res.on('end', () => resolve({ status: res.statusCode ?? 0, body, headers: res.headers }))
    })
    req.on('error', reject)
    req.end()
  })
}

/** Waits until origin serves what we expect (manifest reload is asynchronous). */
export async function expectOrigin(host: string, path: string, check: (r: Awaited<ReturnType<typeof originGet>>) => boolean) {
  await expect.poll(async () => check(await originGet(host, path)), { timeout: 10_000 }).toBe(true)
}

export function siteZip(title: string): Buffer {
  return Buffer.from(
    zipSync({
      'site/index.html': strToU8(`<!doctype html><html><head><title>${title}</title><link rel="stylesheet" href="/css/site.css"></head><body><h1>${title}</h1><p>${'A long line of text. '.repeat(40)}</p><script>window.pwned = 1</script></body></html>`),
      'site/css/site.css': strToU8('body { margin: 0; font-family: sans-serif; }\n'.repeat(60)),
      'site/img/logo.svg': strToU8('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4" fill="teal"/></svg>'),
      'site/hakkimizda.asp': strToU8('<% response.write "legacy" %>'),
    }),
  )
}

/** Leaves the busiest sites out of the side menu: they come once a minute, and their names there would make
 * names on the page ambiguous. sidebar.spec.ts tests them. */
async function quietSidebar(page: Page) {
  await page.route('**/api/dashboard', async (route) => {
    const answer = await route.fetch().catch(() => null)
    if (!answer) return
    const json = answer.ok() ? ((await answer.json().catch(() => null)) as { traffic: { week: { busiest: unknown[] } } } | null) : null
    if (json) json.traffic.week.busiest = []
    await route.fulfill(json ? { response: answer, json } : { response: answer }).catch(() => undefined)
  })
}

export async function signIn(page: Page) {
  await quietSidebar(page)
  await page.goto('/')
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  await page.goto('/sites')
  await expect(page.getByRole('heading', { name: 'Sites' })).toBeVisible()
}

/** Opens a panel Select (Radix combobox) and picks an option by its readable label. */
export async function chooseOption(trigger: Locator, option: string | RegExp) {
  await trigger.click()
  await trigger.page().getByRole('option', { name: option, exact: typeof option === 'string' }).click()
}

/** Collects CSP violations and page errors; the test fails if any occurred. */
export function watchConsole(page: Page) {
  const problems: string[] = []
  page.on('console', (m) => {
    if (m.type() === 'error' && /Content Security Policy|Refused to/i.test(m.text())) problems.push(m.text())
  })
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}\n${e.stack ?? ''}`))
  return problems
}
