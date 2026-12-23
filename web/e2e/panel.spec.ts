import { expect, test, type Locator } from '@playwright/test'
import { expectOrigin, originGet, signIn, siteZip, watchConsole } from './helpers'

const mod = 'Control'

/** The open sheet's content fits its width (nothing is cut off on phones). */
async function expectNoSideScroll(sheet: Locator) {
  const wide = await sheet.evaluate((el) =>
    [el, ...el.querySelectorAll('*')].some((e) => e.scrollWidth > e.clientWidth + 1 && ['auto', 'scroll'].includes(getComputedStyle(e).overflowY)),
  )
  expect(wide).toBe(false)
}

test('full site workflow', async ({ page }, info) => {
  test.setTimeout(150_000) // the longest flow; WebKit on CI needs more than the default minute
  const problems = watchConsole(page)
  const domain = `${info.project.name}-${Date.now()}.example.com`
  const name = `Site ${info.project.name}`
  await signIn(page)
  await page.screenshot({ path: info.outputPath('01-sites.png'), fullPage: true })

  // New site: name → domain (a pasted link becomes the domain) → expiry → ZIP.
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await expectNoSideScroll(sheet)
  await sheet.getByLabel('Site name').fill(name)
  await sheet.getByLabel('Domain').fill('not a domain')
  await sheet.getByLabel('Site name').focus()
  await expect(sheet.getByText('Enter a valid address')).toBeVisible()
  await sheet.getByLabel('Domain').fill(`https://${domain}/`)
  await sheet.getByLabel('Site name').focus()
  await expect(sheet.getByLabel('Domain')).toHaveValue(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await expect(sheet.getByText(`${name} is published.`)).toBeVisible()
  await expect(sheet.getByText('1 file was not published:')).toBeVisible()
  // Second step: the domain is checked by itself, and the record it needs is shown.
  const setup = sheet.getByRole('region', { name: 'DNS and SSL' })
  await expect(setup.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeVisible({ timeout: 25_000 })
  await expect(setup.getByText('192.0.2.10')).toBeVisible()
  await expect(setup.getByRole('button', { name: 'Check now' })).toBeEnabled({ timeout: 25_000 })
  await expectNoSideScroll(sheet)
  await page.screenshot({ path: info.outputPath('02-created.png'), fullPage: true })
  await sheet.getByRole('button', { name: 'Open site' }).click()

  await expectOrigin(domain, '/', (r) => r.status === 200 && r.body.includes(`<h1>${name}</h1>`))
  expect((await originGet(domain, '/hakkimizda.asp')).status).toBe(404)

  // Preview on the preview host, independent of DNS (opens a new tab).
  const [preview] = await Promise.all([page.waitForEvent('popup'), page.getByRole('dialog', { name }).getByRole('button', { name: 'Preview', exact: true }).click()])
  await expect(preview.getByRole('heading', { name })).toBeVisible()
  expect(new URL(preview.url()).hostname).toBe('p.localhost')
  await preview.close()

  // Site sheet → Files → editor.
  const site = page.getByRole('dialog', { name })
  await expect(site).toBeVisible()
  // The card shows the live home page, isolated from the panel, with its root-relative CSS.
  const thumb = site.locator('iframe')
  await expect(thumb).toHaveAttribute('sandbox', 'allow-scripts')
  const framed = site.frameLocator('iframe')
  await expect(framed.getByRole('heading', { name, includeHidden: true })).toBeAttached()
  await expect(framed.locator('body')).toHaveCSS('margin-top', '0px')
  await expectNoSideScroll(site)
  await page.screenshot({ path: info.outputPath('03-site.png'), fullPage: true })
  await site.getByRole('button', { name: /^Files/ }).click()
  const files = page.getByRole('dialog', { name: 'Files' })
  await expectNoSideScroll(files)
  // Upload is reachable from the keyboard and opens the file picker.
  const upload = files.getByRole('button', { name: 'Upload' })
  await upload.focus()
  const [chooser] = await Promise.all([page.waitForEvent('filechooser'), page.keyboard.press('Enter')])
  await chooser.setFiles({ name: 'keyboard.html', mimeType: 'text/html', buffer: Buffer.from('<h1>Keyboard</h1>') })
  await expect(files.getByRole('button', { name: 'keyboard.html', exact: true })).toBeVisible()
  await expect(page.getByText('1 file uploaded.')).toBeVisible()
  await files.getByRole('button', { name: 'index.html', exact: true }).click()
  const editor = page.getByTestId('monaco')
  await expect(editor).toBeVisible()
  await expect(page.locator('.monaco-editor .view-lines')).toContainText(name)
  // Long lines wrap by default and the choice is a toggle.
  const wrap = page.getByRole('button', { name: 'Wrap lines' })
  await expect(wrap).toHaveAttribute('aria-pressed', 'true')
  expect(await page.locator('.monaco-editor .view-line').count()).toBeGreaterThan(1)
  await wrap.click()
  await expect(page.locator('.monaco-editor .view-line')).toHaveCount(1)
  await wrap.click()
  if (['tablet', 'phone-390', 'phone-360'].includes(info.project.name)) {
    // Touch screens have no hardware shortcuts: undo and find are toolbar buttons.
    const undo = page.getByRole('button', { name: 'Undo' })
    const find = page.getByRole('button', { name: 'Find' })
    await expect(undo).toBeVisible()
    await expect(find).toBeVisible()
    await find.click()
    await expect(page.locator('.monaco-editor .find-widget')).toHaveAttribute('aria-hidden', 'false')
    await page.keyboard.press('Escape')
    await expect(page.locator('.monaco-editor .find-widget')).toHaveAttribute('aria-hidden', 'true')
    await page.locator('.monaco-editor .view-lines').click()
    await page.keyboard.press(`${mod}+A`)
    await page.keyboard.type('Temporary')
    await expect(page.locator('.monaco-editor .view-lines')).toContainText('Temporary')
    await undo.click()
    await expect(page.locator('.monaco-editor .view-lines')).not.toContainText('Temporary')
    // The viewport kept its scroll position; go back to the top to see the restored line.
    await page.locator('.monaco-editor .view-lines').click()
    await page.keyboard.press(`${mod}+Home`)
    await expect(page.locator('.monaco-editor .view-lines')).toContainText(name)
  }
  await page.screenshot({ path: info.outputPath('04-editor.png'), fullPage: true })
  await page.locator('.monaco-editor .view-lines').click()
  await page.keyboard.press(`${mod}+A`)
  await page.keyboard.type('Edited in the browser')
  await page.keyboard.press(`${mod}+S`)
  await expect(page.getByText('Saved and published.')).toBeVisible()
  await expectOrigin(domain, '/', (r) => r.body.includes('Edited in the browser'))

  // Close editor and files; the site sheet is underneath with its state intact. (Escape inside
  // the code editor belongs to the editor, so focus leaves it first.)
  await page.getByText('/index.html', { exact: true }).first().click()
  await page.keyboard.press('Escape')
  await expect(editor).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(files).toBeHidden()

  // Redirect for the legacy ASP page.
  await site.getByRole('button', { name: /^Redirects/ }).click()
  const redirects = page.getByRole('dialog', { name: 'Redirects' })
  await redirects.getByRole('button', { name: 'Add rule' }).click()
  await redirects.getByLabel('From path').fill('/hakkimizda.asp')
  await redirects.getByLabel('To', { exact: true }).fill('/')
  await expectNoSideScroll(redirects)
  await redirects.getByRole('button', { name: 'Save' }).click()
  await expect(redirects).toBeHidden()
  await expectOrigin(domain, '/hakkimizda.asp', (r) => r.status === 301 && r.headers.location === '/')

  // Release catalog: roll back to the first release (typed confirmation), then the edit is gone.
  await site.getByRole('button', { name: /^Releases/ }).click()
  const releases = page.getByRole('dialog', { name: 'Releases' })
  await expect(releases.getByText('Live')).toBeVisible()
  await expectNoSideScroll(releases)
  await releases.getByRole('listitem').filter({ hasText: '#1' }).getByRole('button', { name: 'Roll back' }).click()
  const rollback = page.getByRole('alertdialog', { name: 'Roll back to release #1' })
  await rollback.getByLabel(/^Type .* to confirm/).fill(domain)
  await rollback.getByRole('button', { name: 'Roll back' }).click()
  await expect(page.getByText('Release #1 is live again.')).toBeVisible()
  await expect(page.getByRole('alertdialog')).toHaveCount(0) // closing animation finished
  await expectOrigin(domain, '/', (r) => r.body.includes(`<h1>${name}</h1>`) && !r.body.includes('Edited in the browser'))
  await page.keyboard.press('Escape')
  await expect(releases).toBeHidden()

  // Git source for a private repository: deploy key and webhook secret (no network needed).
  await site.getByRole('button', { name: /^Deploy from Git/ }).click()
  const git = page.getByRole('dialog', { name: 'Deploy from Git' })
  await git.getByLabel('Repository').fill('git@github.com:acme/site.git')
  await git.getByLabel('Folder').fill('public')
  await git.getByRole('button', { name: 'Save' }).click()
  await expect(git.getByText('Not deployed yet.')).toBeVisible()
  await git.getByRole('button', { name: 'Generate deploy key' }).click()
  await expect(git.getByText(/^ssh-ed25519 \S+ zerostack s_/)).toBeVisible()
  await git.getByRole('button', { name: 'Create webhook secret' }).click()
  await expectNoSideScroll(git)
  await expect(git.getByText('Shown only now.', { exact: false })).toBeVisible()
  await expect(git.getByText(/\/hooks\/git\/s_/)).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(git).toBeHidden()

  // Downloads from private addresses are refused (SSRF).
  await site.getByRole('button', { name: /^Replace content/ }).click()
  const replace = page.getByRole('dialog', { name: 'Replace content' })
  await replace.getByRole('radio', { name: 'From a URL' }).click()
  await replace.getByLabel('From a URL').fill('https://127.0.0.1/site.zip')
  await replace.getByRole('button', { name: /^Replace/ }).click()
  const confirmReplace = page.getByRole('alertdialog')
  await confirmReplace.getByLabel(/^Type .* to confirm/).fill(domain)
  await confirmReplace.getByRole('button', { name: /^Replace/ }).click()
  await expect(replace.getByText('That address points into a private network')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(replace).toBeHidden()

  // Domains: add a subdomain, then move the site to a new main address; the old one forwards.
  await site.getByRole('button', { name: /^Domains and SSL/ }).click()
  const domains = page.getByRole('dialog', { name: 'Domains and SSL' })
  await domains.getByRole('button', { name: 'Add an address' }).click()
  const add = page.getByRole('dialog', { name: 'Add an address' })
  await add.getByLabel('Subdomain').fill('not valid')
  await add.getByRole('button', { name: 'Add and continue' }).click()
  await expect(add.getByText('Enter a valid address')).toBeVisible()
  await add.getByLabel('Subdomain').fill(`https://Shop.${domain}/page`)
  await expect(add.getByText(`shop.${domain}`, { exact: true })).toBeVisible()
  await expectNoSideScroll(add)
  await page.screenshot({ path: info.outputPath('04b-add-address.png') })
  await add.getByRole('button', { name: 'Add and continue' }).click()
  await expect(add.getByText(`shop.${domain} was added.`)).toBeVisible()
  await expect(add.getByRole('listitem').filter({ hasText: 'DNS and check' })).toHaveAttribute('aria-current', 'step')
  // The check starts by itself.
  await expect(page.getByText('Domains checked.')).toBeVisible({ timeout: 25_000 })
  await expect(page.getByText('Domains checked.')).toBeHidden({ timeout: 15_000 })
  await expectNoSideScroll(add)
  await page.screenshot({ path: info.outputPath('04c-address-dns.png') })
  await add.getByRole('button', { name: 'Done' }).click()
  await expect(add).toBeHidden()
  await expect(domains.getByRole('link', { name: `shop.${domain}` })).toBeVisible()
  await expectOrigin(`shop.${domain}`, '/', (r) => r.status === 200)
  await domains.getByRole('button', { name: 'Check now' }).click()
  await expect(page.getByText('Domains checked.')).toBeVisible({ timeout: 25_000 })
  await expectNoSideScroll(domains)
  await page.screenshot({ path: info.outputPath('05-domains.png'), fullPage: true })
  await domains.getByRole('button', { name: 'Change domain' }).click()
  const change = page.getByRole('dialog', { name: 'Change domain' })
  // The address there is stands in the field, to be edited.
  await expect(change.getByLabel('Main address')).toHaveValue(domain)
  await expect(change.getByRole('button', { name: 'Change domain' })).toBeDisabled()
  await change.getByLabel('Main address').fill(`new-${domain}`)
  await expect(change.getByRole('table', { name: 'Change domain' })).toBeVisible()
  await expectNoSideScroll(change)
  await page.screenshot({ path: info.outputPath('05b-change-domain.png') })
  await change.getByRole('button', { name: 'Change domain' }).click()
  const confirmChange = page.getByRole('alertdialog', { name: 'Change the main address?' })
  await expect(confirmChange.getByText(`Visitors of ${domain} are forwarded to the new address.`)).toBeVisible()
  await page.screenshot({ path: info.outputPath('05c-confirm-change.png') })
  await confirmChange.getByRole('button', { name: 'Change domain' }).click()
  await expect(change).toBeHidden()
  await expectOrigin(`new-${domain}`, '/', (r) => r.status === 200)
  await expectOrigin(domain, '/', (r) => r.status === 301 && r.headers.location === `https://new-${domain}/`)
  // And back again through the menu.
  await domains.getByRole('button', { name: `Actions for ${domain}`, exact: true }).click()
  await page.getByRole('menuitem', { name: 'Make main address' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Make main address' }).click()
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  await expectOrigin(domain, '/', (r) => r.status === 200)
  await page.keyboard.press('Escape')
  await expect(domains).toBeHidden()

  // Subscription: everything about the hosting period in one sheet.
  await site.getByRole('button', { name: /^Subscription/ }).click()
  const subscription = page.getByRole('dialog', { name: 'Subscription' })
  await expectNoSideScroll(subscription)
  await page.screenshot({ path: info.outputPath('06-subscription.png'), fullPage: true })

  // Extend by one year: the new date is shown before anything changes.
  await subscription.getByRole('button', { name: /^Extend by 1 year/ }).click()
  const extend = page.getByRole('alertdialog', { name: 'Extend by 1 year' })
  await expect(extend.getByText('The expiry date moves from')).toBeVisible()
  await extend.getByRole('button', { name: 'Extend', exact: true }).click()
  await expect(page.getByText(/Now expires on/)).toBeVisible()

  // Suspend needs the domain typed; then 503. Resume → 200.
  await subscription.getByRole('button', { name: 'Suspend site', exact: true }).click()
  const suspend = page.getByRole('alertdialog', { name: 'Suspend site' })
  await expect(suspend.getByRole('button', { name: 'Suspend site' })).toBeDisabled()
  await suspend.getByLabel(/^Type .* to confirm/).fill(domain)
  await suspend.getByRole('button', { name: 'Suspend site' }).click()
  await expectOrigin(domain, '/', (r) => r.status === 503 && r.headers['cache-control'] === 'no-store')
  await subscription.getByRole('button', { name: 'Resume site', exact: true }).click()
  await page.getByRole('alertdialog', { name: 'Resume site' }).getByRole('button', { name: 'Resume site' }).click()
  await expectOrigin(domain, '/', (r) => r.status === 200)

  // Delete: refused while active (offers to suspend), then typed confirmation.
  await subscription.getByRole('button', { name: 'Delete site' }).click()
  const first = page.getByRole('alertdialog', { name: 'Delete site' })
  await expect(first.getByText('Only a suspended site can be deleted')).toBeVisible()
  await first.getByRole('button', { name: 'Suspend site' }).click()
  const suspend2 = page.getByRole('alertdialog', { name: 'Suspend site' })
  await suspend2.getByLabel(/^Type .* to confirm/).fill(domain)
  await suspend2.getByRole('button', { name: 'Suspend site' }).click()
  await expect(suspend2).toBeHidden()
  await subscription.getByRole('button', { name: 'Delete site' }).click()
  const del = page.getByRole('alertdialog', { name: 'Delete site' })
  await del.getByLabel(/^Type .* to confirm/).fill(name)
  await del.getByRole('button', { name: 'Delete site' }).click()
  await expect(site).toBeHidden()
  await expectOrigin(domain, '/', (r) => r.status === 404)

  // Uploaded scripts never ran in the panel, and the page never violated its CSP.
  expect(await page.evaluate(() => (window as unknown as { pwned?: number }).pwned)).toBeUndefined()
  expect(await page.locator('iframe:not([sandbox="allow-scripts"])').count()).toBe(0)
  // WebKit still reports a few runtime <style> elements without the nonce (known issue, see
  // the P5 notes); every other browser must be free of CSP violations.
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})

test('touch inputs stay 16px and pages do not overscroll', async ({ page }, info) => {
  await page.goto('/')
  const viewport = await page.locator('meta[name=viewport]').getAttribute('content')
  expect(viewport).toContain('width=device-width')
  expect(viewport).toContain('initial-scale=1')
  expect(viewport).toContain('viewport-fit=cover')
  expect(viewport).toContain('interactive-widget=resizes-content')
  expect(viewport).not.toMatch(/user-scalable\s*=\s*no/i)
  expect(viewport).not.toMatch(/maximum-scale/i)
  const coarse = await page.evaluate(() => matchMedia('(pointer: coarse)').matches)
  // The touch projects must really be coarse, so the 16px check below is not skipped.
  if (['tablet', 'phone-390', 'phone-360'].includes(info.project.name)) expect(coarse).toBe(true)
  expect(
    await page.evaluate(() => [
      getComputedStyle(document.documentElement).overscrollBehaviorY,
      getComputedStyle(document.body).overscrollBehaviorY,
    ]),
  ).toEqual(['none', 'none'])
  const loginFont = await page.getByLabel('Username').evaluate((el) => parseFloat(getComputedStyle(el).fontSize))
  if (coarse) expect(loginFont).toBeGreaterThanOrEqual(16)
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  const nameFont = await sheet.getByLabel('Site name').evaluate((el) => parseFloat(getComputedStyle(el).fontSize))
  if (coarse) expect(nameFont).toBeGreaterThanOrEqual(16)
  expect(await sheet.locator('[data-sheet-content]').evaluate((el) => getComputedStyle(el).overscrollBehaviorY)).toBe('contain')
  expect(await page.evaluate(() => getComputedStyle(document.body).overflow)).toBe('hidden')
})

test('conflict between two editor tabs', async ({ browser, page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough')
  const domain = `conflict-${Date.now()}.example.com`
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  await sheet.getByLabel('Site name').fill('Conflict')
  await sheet.getByLabel('Domain').fill(domain)
  await sheet.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip('Conflict') })
  await sheet.getByRole('button', { name: 'Create site' }).click()
  await sheet.getByRole('button', { name: 'Open site' }).click()
  const url = new URL(page.url())
  url.searchParams.set('panel', 'files')
  url.searchParams.set('file', '/index.html')

  const second = await browser.newContext()
  const other = await second.newPage()
  await signIn(other)
  for (const p of [page, other]) {
    await p.goto(url.pathname + url.search)
    await expect(p.locator('.monaco-editor .view-lines')).toContainText('Conflict')
  }
  for (const [p, text] of [
    [page, 'first'],
    [other, 'second'],
  ] as const) {
    await p.locator('.monaco-editor .view-lines').click()
    await p.keyboard.press(`${mod}+A`)
    await p.keyboard.type(text)
    await p.keyboard.press(`${mod}+S`)
  }
  await expect(page.getByText('Saved and published.')).toBeVisible()
  await expect(other.getByText('This file was changed elsewhere')).toBeVisible()
  await other.getByRole('button', { name: 'Load the newer version' }).click()
  await expect(other.locator('.monaco-editor .view-lines')).toContainText('first')
  await second.close()
})

test('settings: sections, themes and Git accounts', async ({ page }, info) => {
  await signIn(page)
  await page.goto('/settings')
  const nav = page.getByRole('navigation', { name: 'Settings' })
  await expect(nav.getByRole('link')).toHaveCount(10)
  await page.screenshot({ path: info.outputPath('settings-appearance-light.png'), fullPage: true })
  await page.getByRole('radio', { name: 'Dark' }).click()
  await page.getByRole('radio', { name: 'Ocean' }).click()
  await page.screenshot({ path: info.outputPath('settings-ocean-dark.png'), fullPage: true })
  await page.getByRole('radio', { name: 'High contrast' }).click()
  await page.getByRole('radio', { name: 'Colour-blind safe' }).click()
  await page.reload()
  const html = page.locator('html')
  await expect(html).toHaveClass(/dark/)
  await expect(html).toHaveAttribute('data-theme', 'ocean')
  await expect(html).toHaveAttribute('data-contrast', 'high')
  await expect(html).toHaveAttribute('data-status', 'cvd')

  await nav.getByRole('link', { name: 'Security' }).click()
  await expect(page.getByLabel('Current password')).toBeVisible()
  await nav.getByRole('link', { name: 'Server' }).click()
  await expect(page.getByText('p.localhost')).toBeVisible()

  // A token is never sent into a private network.
  await nav.getByRole('link', { name: 'Git accounts' }).click()
  await expect(page.getByText('No account connected yet.')).toBeVisible()
  await page.getByRole('button', { name: 'Connect an account' }).click()
  await page.getByLabel('Access token').fill('token')
  await page.getByText('Own GitHub Enterprise or GitLab server').click()
  await page.getByLabel('Server address').fill('127.0.0.1')
  await page.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(page.getByText('That address points into a private network')).toBeVisible()
  await page.screenshot({ path: info.outputPath('settings-git.png'), fullPage: true })
})

test('header and settings menu stay while the content scrolls', async ({ page }, info) => {
  await signIn(page)
  await page.goto('/settings/appearance')
  const wide = (page.viewportSize()?.width ?? 0) >= 768
  await page.setViewportSize({ width: page.viewportSize()!.width, height: 480 })
  const header = page.locator('header').first()
  const nav = page.getByRole('navigation', { name: 'Settings' })
  const before = { header: await header.boundingBox(), nav: await nav.boundingBox() }
  const last = page.getByRole('radio', { name: 'Colour-blind safe' })
  await expect(last).not.toBeInViewport()
  await last.scrollIntoViewIfNeeded()
  await expect(last).toBeInViewport()
  expect((await header.boundingBox())?.y).toBe(before.header?.y)
  if (wide) {
    expect((await nav.boundingBox())?.y).toBe(before.nav?.y)
    // The page itself does not scroll, so nothing can slide above the header.
    expect(await page.evaluate(() => document.scrollingElement!.scrollHeight <= innerHeight)).toBe(true)
    // Another section starts at its top.
    await nav.getByRole('link', { name: 'Security' }).click()
    await expect(page.getByLabel('Current password')).toBeVisible()
    expect(await page.locator('[data-settings-scroll]').evaluate((e) => e.scrollTop)).toBe(0)
  }
  await page.screenshot({ path: info.outputPath('scrolled.png') })
})

test('new site: the end date opens at its own month', async ({ page }, info) => {
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const sheet = page.getByRole('dialog', { name: 'New site' })
  const ends = sheet.getByLabel('Hosting expires on')
  const year = String(new Date().getFullYear() + 1)
  await expect(ends).toHaveAccessibleDescription(new RegExp(year))
  await ends.click()
  await expect(page.getByRole('grid', { name: new RegExp(year) })).toBeVisible()
  await page.screenshot({ path: info.outputPath('end-date.png') })
  // Escape closes the calendar, not the sheet.
  await page.keyboard.press('Escape')
  await expect(page.getByRole('grid')).toBeHidden()
  await expect(sheet).toBeVisible()
})
