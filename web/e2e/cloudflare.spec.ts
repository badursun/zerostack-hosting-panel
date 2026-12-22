import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

test('cloudflare accounts and domain status', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(90_000)
  const problems = watchConsole(page)
  const now = Date.now()
  let accounts = [
    { id: 'cf_1', label: 'Production', token_hint: '••••1234', token_expires_on: now + 10 * 86_400_000, created_at: 1_766_000_000_000 },
    { id: 'cf_2', label: 'Staging', token_hint: '••••9876', token_expires_on: now - 86_400_000, created_at: 1_766_000_000_000 },
    { id: 'cf_3', label: 'Edge', token_hint: '••••1111', created_at: 1_766_000_000_000 },
    { id: 'cf_4', label: 'Preview', token_hint: '••••2222', created_at: 1_766_000_000_000 },
    { id: 'cf_5', label: 'Dev', token_hint: '••••3333', created_at: 1_766_000_000_000 },
    { id: 'cf_6', label: 'QA', token_hint: '••••4444', created_at: 1_766_000_000_000 },
  ]
  let posts = 0
  let savedAutoPurge: boolean | null = null
  let domain = ''
  let certificate: { hosts: string[]; uncovered: string[]; expires_at: number; created_at: number } | undefined
  const certCalls: string[] = []
  let extraDomain = ''
  let dnsApplied = false
  let propagateSiteCheck = false
  const dnsApplies: { domain: string; confirm: string }[] = []
  const dnsZone = { id: 'z1', name: 'example.com', account_id: 'cf_1', account_label: 'Production' }
  const oldRecord = (name: string) => ({ id: 'rec1', type: 'CNAME', name, content: 'old.example.net', ttl: 300, proxied: true })
  const desiredRecord = (name: string) => ({ type: 'A', name, content: '192.0.2.10', ttl: 1, proxied: false })
  const siteStatus = () => ({
    configured: true,
    auto_purge: savedAutoPurge ?? false,
    certificate_available: true,
    ...(certificate ? { certificate } : {}),
    domains: [
      {
        domain,
        zone_found: true,
        zone_id: 'z1',
        zone_name: 'example.com',
        account_label: 'Production',
        proxied: true,
        ssl_mode: 'flexible',
        warnings: ['ssl_flexible', 'missing_permission:dns_read', 'zone_error:cloudflare.api', 'dns_error:cloudflare.timeout'],
      },
      ...(extraDomain
        ? [
            {
              domain: extraDomain,
              zone_found: true,
              zone_id: 'z1',
              zone_name: 'example.com',
              account_label: 'Production',
              proxied: true,
              ssl_mode: 'flexible',
              warnings: [],
            },
          ]
        : []),
    ],
    missing_permissions: ['ssl_read'],
    account_problems: [{ account_id: 'cf_bad', account_label: 'Broken', error: 'cloudflare.token_invalid' }],
  })
  await page.route('**/api/cloudflare/accounts', async (route) => {
    const method = route.request().method()
    if (method === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ accounts }) })
      return
    }
    if (method === 'POST') {
      posts += 1
      const body = route.request().postDataJSON() as { token: string; label?: string }
      const account = { id: 'cf_new', label: body.label ?? '', token_hint: '••••9999', created_at: 1_766_000_000_000 }
      accounts = [...accounts, account]
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(account) })
      return
    }
    await route.continue()
  })
  let tokenFixed = false
  await page.route(/\/api\/cloudflare\/accounts\/[^/]+\/check(\/\w+)?$/, async (route) => {
    const name = /\/check\/(\w+)$/.exec(route.request().url())?.[1]
    if (name === 'cache_purge') await new Promise((resolve) => setTimeout(resolve, 800))
    const body = name
      ? { name, status: name === 'bot_edit' ? 'readable' : name === 'dns_write' && !tokenFixed ? 'missing' : 'ok' }
      : { zone_id: 'z1', zone: 'example.com', account_id: 'acc-1', zones: 1, zone_read: { name: 'zone_read', status: 'ok' } }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) })
  })
  await page.route('**/api/cloudflare/zones', async (route) => {
    const zones = [...Array.from({ length: 60 }, (_, i) => `z${String(i).padStart(2, '0')}.example`), 'free.example.com'].map((name) => ({ name, status: 'active', account_label: 'Production' }))
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ zones, names: [...zones.map((z) => z.name), 'example.com'], in_use: 2, account_problems: [] }) })
  })
  // Before the site exists: what would change, for approval.
  await page.route('**/api/cloudflare/dns/preview*', async (route) => {
    const query = new URL(route.request().url()).searchParams
    const name = query.get('domain') ?? ''
    const record = { ...desiredRecord(name), proxied: query.get('proxied') === 'true' }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ domain: name, zone: dnsZone, current: [], desired: [record], changes: [{ op: 'create', type: 'A', name, new: record }], has_changes: true, confirm: `new-${record.proxied}` }),
    })
  })
  await page.route('**/api/cloudflare/accounts/*', async (route) => {
    if (route.request().method() === 'DELETE') {
      accounts = accounts.filter((a) => a.id !== route.request().url().split('/').pop())
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ removed: true }) })
      return
    }
    await route.continue()
  })
  await page.route('**/api/sites/*/domains/check', async (route) => {
    if (!propagateSiteCheck) {
      await route.continue()
      return
    }
    propagateSiteCheck = false
    const response = await route.fetch()
    const body = (await response.json()) as { site?: { domains?: { dns_state?: string; dns_detail?: string; checked_at?: number }[] } }
    for (const d of body.site?.domains ?? []) {
      d.dns_state = 'propagating'
      d.dns_detail = ''
      d.checked_at = Date.now()
    }
    await route.fulfill({ response, json: body })
  })
  await page.route('**/api/sites/*/cloudflare', async (route) => {
    const method = route.request().method()
    if (method === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(siteStatus()) })
      return
    }
    if (method === 'PUT') {
      const body = route.request().postDataJSON() as { auto_purge: boolean }
      savedAutoPurge = body.auto_purge
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ auto_purge: savedAutoPurge }) })
      return
    }
    await route.continue()
  })
  await page.route('**/api/sites/*/cloudflare/purge', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: [domain], accepted: true }],
        unmatched: ['other.example'],
        error: 'cloudflare.api',
        account_problems: [
          { account_id: 'cf_old', account_label: 'Old', error: 'cloudflare.api' },
          { account_id: 'cf_rl', account_label: 'Limited', error: 'cloudflare.rate_limited' },
        ],
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/certificate', async (route) => {
    const method = route.request().method()
    certCalls.push(method)
    if (method === 'POST') {
      const at = Date.now()
      certificate = { hosts: [domain], uncovered: [], expires_at: at + 365 * 86_400_000, created_at: at }
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(certificate) })
      return
    }
    if (method === 'DELETE') {
      certificate = undefined
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ removed: true }) })
      return
    }
    await route.continue()
  })
  await page.route('**/api/sites/*/cloudflare/dns/preview*', async (route) => {
    const target = new URL(route.request().url()).searchParams.get('domain') ?? domain
    const current = dnsApplied ? [desiredRecord(target)] : [oldRecord(target)]
    const desired = [desiredRecord(target)]
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        domain: target,
        zone: dnsZone,
        current,
        desired,
        changes: dnsApplied
          ? []
          : [
              { op: 'delete', record_id: 'rec1', type: 'CNAME', name: target, old: oldRecord(target) },
              { op: 'create', type: 'A', name: target, new: desiredRecord(target) },
            ],
        has_changes: !dnsApplied,
        confirm: dnsApplied ? 'token-2' : 'token-1',
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/dns/apply', async (route) => {
    const body = route.request().postDataJSON() as { domain: string; confirm: string }
    dnsApplies.push(body)
    dnsApplied = true
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        domain: body.domain,
        zone: dnsZone,
        changed: true,
        applied: [
          { op: 'delete', record_id: 'rec1', type: 'CNAME', name: body.domain, old: oldRecord(body.domain) },
          { op: 'create', type: 'A', name: body.domain, new: desiredRecord(body.domain) },
        ],
      }),
    })
  })

  await signIn(page)
  await page.goto('/settings/cloudflare')
  await expect(page.getByText('Production')).toBeVisible()
  await expect(page.getByText('••••1234')).toBeVisible()
  await expect(page.getByText('Token expires in 10 days')).toBeVisible()
  await expect(page.getByText('Token expired')).toBeVisible()
  await page.screenshot({ path: info.outputPath('01-cloudflare-settings.png'), fullPage: true })

  // Filtering and client-side validation before any request is sent.
  await page.getByLabel('Filter accounts').fill('stag')
  await expect(page.getByText('Production')).toBeHidden()
  await expect(page.getByText('Staging')).toBeVisible()
  await page.getByLabel('Filter accounts').fill('')

  await page.getByRole('button', { name: 'Add account' }).click()
  let sheet = page.getByRole('dialog', { name: 'Add Cloudflare account' })
  const firstBox = sheet.getByRole('checkbox', { name: 'I did this: Open Cloudflare’s token form' })
  await expect(firstBox).not.toBeChecked()
  await firstBox.check()
  await expect(firstBox).toBeChecked()
  await expect(sheet.getByRole('checkbox', { name: 'I did this: Add an Account policy for Turnstile' })).not.toBeChecked()
  // The checklist is stored in this browser and survives a page reload; it never blocks the token.
  await expect(sheet.getByLabel('API token', { exact: true })).toBeEnabled()
  await page.reload()
  await expect(page.getByText('Production')).toBeVisible()
  await page.getByRole('button', { name: 'Add account' }).click()
  sheet = page.getByRole('dialog', { name: 'Add Cloudflare account' })
  await expect(sheet.getByRole('checkbox', { name: 'I did this: Open Cloudflare’s token form' })).toBeChecked()
  await sheet.getByRole('button', { name: 'Verify and connect' }).click()
  await expect(sheet.getByText('Enter an API token.')).toBeVisible()
  await page.screenshot({ path: info.outputPath('00-cloudflare-add.png') })
  await sheet.getByLabel('API token', { exact: true }).fill('bad token')
  await expect(sheet.getByText('The token must not contain spaces or line breaks.')).toBeVisible()
  expect(posts).toBe(0)
  await sheet.getByLabel('API token', { exact: true }).fill('cf-valid-token')
  await sheet.getByLabel('Label (optional)').fill('Demo')
  await sheet.getByRole('button', { name: 'Verify and connect' }).click()
  await expect(sheet.getByText('7 of 8')).toBeVisible()
  await page.screenshot({ path: info.outputPath('00a-cloudflare-checking.png') })
  await expect(sheet.getByText('1 permission is missing')).toBeVisible()
  await page.screenshot({ path: info.outputPath('00b-cloudflare-check.png') })
  tokenFixed = true
  await sheet.getByRole('button', { name: 'Check again' }).click()
  await expect(sheet.getByText('The token has what it needs.')).toBeVisible()
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  expect(await page.evaluate(() => localStorage.getItem('zerostack.cloudflare-token-checklist.v1'))).toBeNull()
  await expect(page.getByText('Demo')).toBeVisible()
  expect(posts).toBe(1)

  await page.getByRole('button', { name: 'Remove Demo' }).click()
  const confirm = page.getByRole('alertdialog')
  await confirm.getByLabel('Type Demo to confirm').fill('Demo')
  await confirm.getByRole('button', { name: 'Remove account' }).click()
  await expect(confirm).toBeHidden()
  await expect(page.getByText('Demo')).toBeHidden()

  // A site's Domains sheet shows the matched zone, warnings, auto purge and purge result.
  domain = `cf-${info.project.name}-${Date.now()}.example.com`
  const name = `Cloudflare ${info.project.name}`
  await page.goto('/sites')
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  // A domain of the account can be chosen; a subdomain may go in front of it.
  await newSite.getByRole('button', { name: 'Choose from Cloudflare' }).click()
  const zones = page.getByRole('dialog', { name: 'Choose from Cloudflare' })
  await expect(zones.getByText('11 more. Search to find them.')).toBeVisible()
  await zones.getByLabel('Search domains').fill('free')
  await page.screenshot({ path: info.outputPath('01b-zones.png') })
  await zones.getByRole('button', { name: /^free\.example\.com/ }).click()
  await expect(zones).toBeHidden()
  await expect(newSite.getByLabel('Domain')).toHaveValue('free.example.com')
  await page.screenshot({ path: info.outputPath('01c-new-site.png') })
  await newSite.getByLabel('Domain').fill(domain)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('checkbox', { name: /^Update DNS at Cloudflare/ }).check()
  await newSite.getByRole('button', { name: 'Create site' }).click()
  // The change is approved first; going back creates nothing.
  const approve = page.getByRole('dialog', { name: 'Confirm the DNS change' })
  await expect(approve.getByRole('table', { name: 'What will change' }).getByText('192.0.2.10')).toBeVisible()
  await approve.getByRole('button', { name: 'Back' }).click()
  await expect(approve).toBeHidden()
  expect(dnsApplies).toEqual([])
  expect(await page.evaluate(async () => ((await (await fetch('/api/sites')).json()) as { sites: { name: string }[] }).sites.map((x) => x.name))).not.toContain(name)
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await approve.getByRole('checkbox', { name: /^Through Cloudflare/ }).check()
  await expect(approve.getByText('Proxied', { exact: true })).toBeVisible()
  await page.screenshot({ path: info.outputPath('01d-approve-dns.png') })
  propagateSiteCheck = true
  await approve.getByRole('button', { name: 'Approve and create the site' }).click()
  await expect(approve).toBeHidden()
  await expect(newSite.getByText(/DNS is propagating/)).toBeVisible()
  await expect(newSite.getByText(/DNS was updated at Cloudflare\./)).toHaveCount(0)
  await expect(newSite.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toHaveCount(0)
  expect(dnsApplies).toEqual([{ domain, confirm: 'new-true', proxied: true }])
  // The rest of this test starts from a wrong record again.
  dnsApplied = false
  dnsApplies.length = 0
  await expect(newSite.getByText('is published.')).toBeVisible()
  // A domain in the account can be corrected right there once the check sees bad DNS.
  await newSite.getByRole('button', { name: 'Check now' }).click()
  await expect(newSite.getByRole('button', { name: 'Fix in Cloudflare' })).toBeVisible({ timeout: 25_000 })
  await expect(newSite.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeVisible()
  await expect(newSite.getByText(/DNS was updated at Cloudflare\./)).toHaveCount(0)
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const site = page.getByRole('dialog', { name })
  await site.getByRole('button', { name: /^Domains and SSL/ }).click()
  const domainsSheet = page.getByRole('dialog', { name: 'Domains and SSL' })
  await expect(domainsSheet.getByText('Needs attention')).toBeVisible()
  // Check now: the address card offers the Cloudflare fix for a linked domain.
  await domainsSheet.getByRole('button', { name: 'Check now' }).click()
  await expect(page.getByText('Domains checked.')).toBeVisible({ timeout: 25_000 })
  await domainsSheet.getByRole('button', { name: 'Fix in Cloudflare' }).click()
  const dnsSheet = page.getByRole('dialog', { name: 'Fix DNS in Cloudflare' })
  await expect(dnsSheet.getByRole('table', { name: 'What will change' })).toBeVisible()
  await expect(dnsSheet.getByText('old.example.net', { exact: true })).toBeVisible()
  await expect(dnsSheet.getByText('192.0.2.10', { exact: true })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-cloudflare-dns.png') })
  await dnsSheet.getByRole('button', { name: 'Apply changes' }).click()
  await expect(dnsSheet.getByText('Cloudflare DNS records were updated.')).toBeVisible()
  await expect.poll(() => dnsApplies.length).toBe(1)
  expect(dnsApplies[0]).toEqual({ domain, confirm: 'token-1' })
  await dnsSheet.getByRole('button', { name: 'Done' }).click()
  await expect(dnsSheet).toBeHidden()

  await domainsSheet.getByRole('button', { name: /^Cloudflare/ }).click()
  const domains = page.getByRole('dialog', { name: 'Cloudflare', exact: true })
  await expect(domains.getByText('Zone: example.com · Production')).toBeVisible()
  await expect(domains.getByText('Proxied through Cloudflare')).toBeVisible()
  await expect(domains.getByText('SSL: Flexible')).toBeVisible()
  await expect(domains.getByText(/Cloudflare connects to this server without encryption/)).toBeVisible()
  await expect(domains.getByText('The token is missing permissions: Zone Settings: Read.')).toBeVisible()
  await expect(domains.getByText('The token lacks the DNS: Read permission.')).toBeVisible()
  await expect(domains.getByText('Could not read the zone status: Cloudflare returned an error.')).toBeVisible()
  await expect(domains.getByText('Could not read the DNS record: Cloudflare did not answer in time.')).toBeVisible()
  await expect(domains.getByText('Broken: Cloudflare refused the token. Check that it is a valid API token.')).toBeVisible()

  const auto = domains.getByRole('checkbox', { name: /Purge cache after each publication/ })
  await auto.scrollIntoViewIfNeeded()
  await auto.click()
  await expect.poll(() => savedAutoPurge).toBe(true)
  await expect(auto).toBeChecked()
  await domains.getByRole('button', { name: 'Purge cache now' }).click()
  await expect(page.getByText(`Cache cleared: ${domain}`)).toBeVisible()
  await expect(page.getByRole('alert').getByText('No Cloudflare zone matched: other.example')).toBeVisible()
  await expect(page.getByRole('alert').getByText('Purge failed: Cloudflare returned an error.')).toBeVisible()
  await expect(page.getByRole('alert').getByText('Old: Cloudflare returned an error.')).toBeVisible()
  await expect(page.getByRole('alert').getByText('Limited: Cloudflare asked to wait; try again shortly.')).toBeVisible()
  await page.screenshot({ path: info.outputPath('03-cloudflare-domains.png') })
  // The server certificate is created and removed in its own stepped sheets.
  await expect(domains.getByText('Server certificate')).toBeVisible()
  await domains.getByRole('button', { name: 'Create', exact: true }).click()
  const createCert = page.getByRole('dialog', { name: 'Create server certificate' })
  await expect(createCert.getByText('Domains to cover')).toBeVisible()
  await expect(createCert.getByText(domain)).toBeVisible()
  await expect(createCert.getByText('The certificate is valid only between Cloudflare and this server.')).toBeVisible()
  await createCert.getByRole('button', { name: 'Create certificate' }).click()
  await expect(createCert.getByText('Server certificate is ready.')).toBeVisible()
  await expect(createCert.getByText(`Covers ${domain}`)).toBeVisible()
  await createCert.getByRole('button', { name: 'Done' }).click()
  await expect(createCert).toBeHidden()
  await expect(domains.getByText(`Covers ${domain}`)).toBeVisible()
  await domains.getByText(`Covers ${domain}`).scrollIntoViewIfNeeded()
  await page.screenshot({ path: info.outputPath('03-cloudflare-certificate.png') })

  await domains.getByRole('button', { name: 'Remove', exact: true }).click()
  const removeCert = page.getByRole('dialog', { name: 'Remove server certificate' })
  await expect(removeCert.getByText('The certificate is valid only between Cloudflare and this server.')).toBeVisible()
  await expect(removeCert.getByText('After removal, the web server will obtain its own certificate for this site automatically.')).toBeVisible()
  await expect(removeCert.getByText(/If the SSL mode at Cloudflare is Full \(strict\), visitors may see an error/)).toBeVisible()
  await removeCert.getByRole('button', { name: 'Remove certificate' }).click()
  await expect(removeCert.getByText('Server certificate removed.')).toBeVisible()
  await removeCert.getByRole('button', { name: 'Done' }).click()
  await expect(removeCert).toBeHidden()
  await expect(domains.getByRole('button', { name: 'Create', exact: true })).toBeVisible()
  expect(certCalls).toEqual(['POST', 'DELETE'])

  await page.keyboard.press('Escape')
  await expect(domains).toBeHidden()

  // The second DnsRecords place (step 2 of Add an address) also offers the fix for a linked domain.
  extraDomain = `fix.${domain}`
  await domainsSheet.getByRole('button', { name: 'Add an address' }).click()
  const add = page.getByRole('dialog', { name: 'Add an address' })
  await add.getByLabel('Subdomain').fill('fix')
  await add.getByRole('button', { name: 'Add and continue' }).click()
  await expect(add.getByText(`${extraDomain} was added.`)).toBeVisible()
  await expect(add.getByRole('button', { name: 'Fix in Cloudflare' })).toBeVisible()

  // WebKit still reports a few runtime <style> elements without the nonce (known issue, see
  // the P5 notes); every other browser must be free of CSP violations.
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
