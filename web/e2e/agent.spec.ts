import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

// The agent sheet opens from every screen and follows a session over its stream. No provider is
// configured in the test server, so a turn ends with that reason, which the chat shows.
test('agent sheet: start a session and see the turn end, from any screen', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-390', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const problems = watchConsole(page)
  await signIn(page)

  // A site to work on.
  const name = `Agent ${info.project.name}`
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(`agent-${info.project.name}-${Date.now()}.example.com`)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('is published.')).toBeVisible()
  await newSite.getByRole('button', { name: 'Done' }).click()
  // In the top bar on wide screens, at the bottom corner on phones: one of them is shown.
  const open = page.getByRole('button', { name: 'Agent', exact: true }).filter({ visible: true })

  // Without providers the new-session form says where to add one.
  await open.click()
  const sheet = page.getByRole('dialog', { name: 'Site agent' })
  await expect(sheet).toBeVisible()
  await sheet.getByRole('button', { name: 'New session' }).click()
  await expect(page.getByText('No AI provider yet. Add one under Settings → AI providers.')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog', { name: 'New session' })).toBeHidden()

  // With a provider (its settings come with G1, answered here) a session starts and its turn
  // runs on the server; without a real provider it ends with that reason.
  await page.route('**/api/agent/providers', (route) => route.fulfill({ json: { providers: [{ id: 'p1', kind: 'anthropic', name: 'Test provider', state: 'ok' }] } }))
  await page.route('**/api/agent/providers/p1/models', (route) => route.fulfill({ json: { models: [{ id: 'm1', name: 'Model one', tools: true }] } }))
  await page.goto('/audit')
  await open.click()
  await page.getByRole('dialog', { name: 'Site agent' }).getByRole('button', { name: 'New session' }).click()
  const form = page.getByRole('dialog', { name: 'New session' })
  await form.getByRole('combobox', { name: 'Site' }).click()
  await page.getByRole('option', { name }).click()
  await form.getByRole('combobox', { name: 'Provider' }).click()
  await page.getByRole('option', { name: 'Test provider' }).click()
  await form.getByRole('combobox', { name: 'Model' }).click()
  await page.getByRole('option', { name: 'Model one' }).click()
  await form.getByRole('button', { name: 'Start' }).click()

  const chat = page.getByRole('dialog', { name: 'Site agent' })
  await chat.getByRole('textbox', { name: 'Message to the agent' }).fill('Change the title to Hello')
  await chat.getByRole('textbox', { name: 'Message to the agent' }).press('Enter')
  await expect(chat.getByText('Change the title to Hello')).toBeVisible()
  await expect(chat.getByText('No AI provider is set up for this session.', { exact: false })).toBeVisible()

  // Closed, another screen opened in the panel, opened again: the same conversation is there.
  await page.keyboard.press('Escape')
  await expect(chat).toBeHidden()
  if (info.project.name === 'phone-390') await page.getByRole('button', { name: 'Toggle sidebar' }).click()
  await page.getByRole('link', { name: 'Settings' }).click()
  await open.click()
  await expect(chat.getByText('Change the title to Hello')).toBeVisible()
  await chat.getByRole('button', { name: 'Sessions' }).click()
  await expect(chat.getByRole('button', { name: `Change the title to Hello ${name} Ready` })).toBeVisible()
  expect(problems).toEqual([])
})
