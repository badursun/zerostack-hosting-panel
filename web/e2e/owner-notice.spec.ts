import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

test('site owner e-mail and expiry notice in New site and Subscription', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'desktop and phone-360 are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const domain = `owner-${info.project.name}-${Date.now()}.example.com`
  const name = `Owner ${info.project.name}`
  await signIn(page)
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  const owner = newSite.getByLabel('Owner e-mail (optional)')
  await owner.fill('not-an-email')
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('Enter a valid e-mail address.')).toBeVisible()
  await expect(newSite.getByText('is published.')).toHaveCount(0)
  await owner.fill('owner@example.com')
  await page.screenshot({ path: info.outputPath('01-new-site-owner.png'), animations: 'disabled' })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText(`${name} is published.`)).toBeVisible({ timeout: 20_000 })
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const site = page.getByRole('dialog', { name })
  await site.getByRole('button', { name: /^Subscription/ }).click()
  let subscription = page.getByRole('dialog', { name: 'Subscription' })
  let email = subscription.getByLabel("Site owner's e-mail")
  await expect(email).toHaveValue('owner@example.com')
  const notice = subscription.getByRole('checkbox', { name: /Send the expiry notice to the site owner/ })
  await expect(notice).not.toBeChecked()

  // Invalid address blocks saving; a valid address and the switch are saved together.
  await email.fill('bad')
  await notice.check()
  await expect(subscription.getByText('Enter a valid e-mail address.')).toBeVisible()
  await email.fill('owner@example.com')
  await subscription.getByRole('button', { name: 'Save owner settings' }).click()
  await expect(page.getByText('Saved.').last()).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-subscription-owner.png'), animations: 'disabled' })

  // Close and reopen: the server kept both values.
  await page.keyboard.press('Escape')
  await expect(subscription).toBeHidden()
  await site.getByRole('button', { name: /^Subscription/ }).click()
  subscription = page.getByRole('dialog', { name: 'Subscription' })
  email = subscription.getByLabel("Site owner's e-mail")
  await expect(email).toHaveValue('owner@example.com')
  await expect(subscription.getByRole('checkbox', { name: /Send the expiry notice to the site owner/ })).toBeChecked()

  // Clearing the address while the switch is on is refused; turning it off clears both.
  await email.fill('')
  await expect(subscription.getByText("Enter the site owner's e-mail address or turn the notice off.")).toBeVisible()
  await subscription.getByRole('button', { name: 'Save owner settings' }).click()
  await expect(subscription.getByText("Enter the site owner's e-mail address or turn the notice off.")).toBeVisible()
  await subscription.getByRole('checkbox', { name: /Send the expiry notice to the site owner/ }).uncheck()
  await subscription.getByRole('button', { name: 'Save owner settings' }).click()
  await expect(page.getByText('Saved.').last()).toBeVisible()
  const stored = await page.evaluate(async (d) => {
    const sites = await (await fetch('/api/sites')).json()
    return sites.sites.find((s: { domains: { name: string }[] }) => s.domains.some((x) => x.name === d)) as { owner_email?: string; owner_notice?: boolean }
  }, domain)
  expect(stored.owner_email).toBe('')
  expect(stored.owner_notice).toBe(false)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
