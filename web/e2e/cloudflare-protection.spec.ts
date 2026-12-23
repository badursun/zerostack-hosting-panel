import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

const NOW = Date.now()
const ZONE = { zone_id: 'z1', zone_name: 'example.com', account_id: 'cf_1', account_label: 'Production' }

test('cloudflare attack and bot protection from the site summary', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const domain = `guard-${info.project.name}-${NOW}.example.com`
  const name = `Guard ${info.project.name}`
  let attack = {
    available: true,
    reason: '',
    missing_permission: '',
    enabled: false,
    partial: false,
    effective: false,
    enabled_at: 0,
    zones: [
      {
        ...ZONE,
        domains: [{ domain, proxied: true }],
        enabled: false,
        effective: false,
        enabled_at: 0,
        old_security_level: '',
        zone_security_level: 'high',
      },
    ],
    unmatched_domains: [],
  }
  let bot = {
    available: true,
    reason: '',
    missing_permission: '',
    zone_id: 'z1',
    zone_name: 'example.com',
    account_id: 'cf_1',
    account_label: 'Production',
    plan: 'free',
    enabled: false,
    enabled_externally: false,
    managed_by_us: false,
    enabled_at: 0,
    zone_sites: [
      { id: 's_guard', name, domains: [domain] },
      { id: 's_other', name: 'Other site', domains: ['other.example.com'] },
    ],
    panel_affected: true,
    panel_host: 'panel.example.com',
  }
  const protection = () => ({ configured: true, optional_missing_permissions: [], attack, bot })
  await page.route('**/api/sites/*/cloudflare', async (route) => {
    if (route.request().method() !== 'GET') return route.continue()
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        configured: true,
        auto_purge: false,
        domains: [
          {
            domain,
            zone_found: true,
            zone_id: 'z1',
            zone_name: 'example.com',
            account_id: 'cf_1',
            account_label: 'Production',
            proxied: true,
            ssl_mode: 'strict',
            warnings: [],
          },
        ],
        missing_permissions: [],
        account_problems: [],
        certificate_available: false,
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/protection', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(protection()) })
  })
  await page.route('**/api/sites/*/cloudflare/attack', async (route) => {
    const body = route.request().postDataJSON() as { enabled: boolean }
    const at = body.enabled ? Date.now() - 90 * 60_000 : 0
    attack = {
      ...attack,
      enabled: body.enabled,
      effective: body.enabled,
      enabled_at: at,
      zones: attack.zones.map((zone) => ({
        ...zone,
        enabled: body.enabled,
        effective: body.enabled,
        enabled_at: at,
        old_security_level: body.enabled ? 'high' : '',
      })),
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(attack) })
  })
  await page.route('**/api/sites/*/cloudflare/bot/preview', async (route) => {
    const body = route.request().postDataJSON() as { enabled: boolean }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        enabled: body.enabled,
        available: true,
        reason: '',
        missing_permission: '',
        ...ZONE,
        plan: 'free',
        current_enabled: !body.enabled,
        enabled_externally: false,
        managed_by_us: !body.enabled,
        zone_sites: bot.zone_sites,
        panel_affected: true,
        panel_host: 'panel.example.com',
        changes: [{ field: 'fight_mode', old: !body.enabled, new: body.enabled }],
        skipped: [{ field: 'sbfm_verified_bots', current: 'block', restore_to: 'allow' }],
        confirm: `bot-${body.enabled ? 'on' : 'off'}`,
      }),
    })
  })
  await page.route('**/api/sites/*/cloudflare/bot/apply', async (route) => {
    const body = route.request().postDataJSON() as { enabled: boolean; confirm: string }
    bot = { ...bot, enabled: body.enabled, managed_by_us: body.enabled, enabled_at: body.enabled ? Date.now() : 0 }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        requested: body.enabled,
        enabled: body.enabled,
        changed: true,
        ...ZONE,
        plan: 'free',
        zone_sites: bot.zone_sites,
        panel_affected: true,
        panel_host: 'panel.example.com',
        managed_by_us: body.enabled,
        enabled_externally: false,
        changes: [{ field: 'fight_mode', old: !body.enabled, new: body.enabled }],
        skipped: [],
      }),
    })
  })

  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('is published.')).toBeVisible()
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const site = page.getByRole('dialog', { name, exact: true })
  await expect(site).toBeInViewport()
  await site.getByRole('button', { name: 'More Cloudflare actions' }).click()
  await page.getByRole('menuitem', { name: 'Cloudflare details' }).click()
  const cloud = page.getByRole('dialog', { name: 'Cloudflare', exact: true })
  await expect(cloud.getByRole('button', { name: /Under attack mode/ })).toBeVisible()
  await expect(cloud.getByRole('button', { name: /Bot protection/ })).toBeVisible()

  // Under attack mode: only this site's hosts, confirmation, then on with duration.
  await cloud.getByRole('button', { name: /Under attack mode/ }).click()
  const attackSheet = page.getByRole('dialog', { name: 'Under attack mode' })
  await expect(attackSheet.getByText("Only this site's addresses get a browser challenge.")).toBeVisible()
  await attackSheet.getByRole('button', { name: 'Turn on' }).click()
  const attackConfirm = page.getByRole('alertdialog', { name: 'Turn on Under attack mode?' })
  await expect(attackConfirm.getByText(`Only this site's hosts: ${domain}. Nothing else in the zone is changed.`)).toBeVisible()
  await expect(attackConfirm.getByRole('table', { name: 'Security level' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-attack-confirm.png'), animations: 'disabled' })
  await attackConfirm.getByRole('button', { name: 'Turn on' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Under attack mode is on.' })).toBeVisible()
  await expect(attackSheet.getByText('Under attack mode is on for this site.')).toBeVisible()
  await expect(attackSheet.getByRole('button', { name: 'Turn off' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('03-attack-on.png'), animations: 'disabled' })
  await page.keyboard.press('Escape')
  await expect(attackSheet).toBeHidden()
  await expect(cloud.getByRole('button', { name: /Under attack mode/ })).toContainText('On')

  // Bot protection: preview shows affected sites, panel warning and skipped fields, then applies.
  await cloud.getByRole('button', { name: /Bot protection/ }).click()
  const botSheet = page.getByRole('dialog', { name: 'Bot protection' })
  await expect(botSheet.getByText('Bot protection covers the whole domain.')).toBeVisible()
  await botSheet.getByRole('button', { name: 'Turn on' }).click()
  const botConfirm = page.getByRole('alertdialog', { name: 'Turn on bot protection?' })
  await expect(botConfirm.getByText('example.com · Free')).toBeVisible()
  await expect(botConfirm.getByText(/The panel \(panel\.example\.com\) and Git webhooks may be affected/)).toBeVisible()
  await expect(botConfirm.getByRole('region', { name: 'Affected sites' })).toContainText('Other site')
  await expect(botConfirm.getByText('Bot Fight Mode').first()).toBeVisible()
  await expect(botConfirm.getByText('Changed by hand in Cloudflare; ZeroStack will not touch it.')).toBeVisible()
  await page.screenshot({ path: info.outputPath('04-bot-confirm.png'), animations: 'disabled' })
  await botConfirm.getByRole('button', { name: 'Turn on' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Bot protection is on.' })).toBeVisible()
  await expect(botSheet.getByText('Bot protection is on.')).toBeVisible()
  await expect(botSheet.getByRole('button', { name: 'Turn off' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('05-bot-on.png'), animations: 'disabled' })
  await page.keyboard.press('Escape')
  await expect(botSheet).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(cloud).toBeHidden()

  // Back on the site summary the active Under attack mode shows prominently with its duration.
  await expect(site.getByText('Under attack · 1h 29m')).toBeVisible()
  await page.screenshot({ path: info.outputPath('06-site-summary.png'), animations: 'disabled' })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)

  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
