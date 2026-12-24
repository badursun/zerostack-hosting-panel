import { expect, test } from '@playwright/test'
import { expectNoOverflow, signIn, watchConsole } from './helpers'

// Adding, changing and removing a provider go to the real control. Test connection, the model list
// and the quota would reach a vendor, so the test answers them: CI never calls a real vendor.
test('settings: AI providers', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const problems = watchConsole(page)
  await page.route('**/api/agent/providers/*/check', (route) => route.fulfill({ json: { state: 'ok', checked_at: Date.now() } }))
  await page.route('**/api/agent/providers/*/quota', (route) => route.fulfill({ json: { provided: false } }))
  await page.route('**/api/agent/providers/*/models**', (route) =>
    route.fulfill({
      json: {
        listed_at: Date.now(),
        models: [
          { id: 'claude-opus-5-6', name: 'Claude Opus 5.6', context: 1000000, max_output: 128000, tools: true, reasoning: true, images: true, wire: 'messages', price: { input: 4, output: 20, cache_read: 0.2, cache_write: 5, source: 'table', date: '2026-12-10' } },
          { id: 'claude-new', name: 'Claude New', context: 0, max_output: 0, tools: true, reasoning: false, images: false, wire: 'messages', price: null },
        ],
      },
    }),
  )
  await signIn(page)
  await page.goto('/settings/ai')
  // Another browser of the same run may have left one; this test works on its own name.
  const name = `Office Claude ${info.project.name}`
  await page.getByRole('button', { name: 'Add provider' }).click()
  const add = page.getByRole('dialog', { name: 'Add provider' })
  await add.getByLabel('Name').fill(name)
  await add.getByLabel('API key').fill('sk-ant-e2e-not-a-real-key-123')
  await add.getByRole('button', { name: 'Save and test' }).click()

  // The provider's sheet opens with its state, models and the honest labels.
  const sheet = page.getByRole('dialog', { name })
  await expect(sheet.getByText('Connected')).toBeVisible()
  await expect(sheet.getByText('Anthropic does not provide this.')).toBeVisible()
  const models = sheet.getByRole('list', { name: 'Models' })
  await expect(models).toContainText('estimated · prices of 2026-12-10')
  await expect(models).toContainText('Context unknown · output unknown tokens')
  await expect(models).toContainText('No price known: costs are not shown')
  await expectNoOverflow(page, `agent providers ${info.project.name}`)
  await page.screenshot({ path: info.outputPath('01-provider.png'), fullPage: true })

  // Limits are saved on the real control.
  await sheet.getByLabel('Money per day (USD)').fill('2.5')
  await expect(sheet.getByText('Counted from estimated costs')).toBeVisible()
  await sheet.getByRole('button', { name: 'Save limits' }).click()
  await expect(page.getByText('Saved').first()).toBeVisible()
  await page.keyboard.press('Escape')

  // The list shows it, without the key; removing it asks first.
  const list = page.getByRole('list', { name: 'AI providers' })
  const row = list.getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('Anthropic')
  await expect(list).not.toContainText('sk-ant-e2e-not-a-real-key-123')
  await row.getByRole('button', { name: `Remove ${name}` }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove provider' }).click()
  await expect(page.getByText('Provider removed')).toBeVisible()
  await expect(list.getByRole('listitem').filter({ hasText: name })).toHaveCount(0)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
