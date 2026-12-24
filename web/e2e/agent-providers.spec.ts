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
  await page.getByRole('button', { name: 'Add provider' }).click()
  const add = page.getByRole('dialog', { name: 'Add provider' })
  // No name to type: the vendor is the name.
  await expect(add.getByLabel('Name')).toHaveCount(0)
  await add.getByLabel('API key').fill('sk-ant-e2e-not-a-real-key-123')
  await add.getByRole('button', { name: 'Save and test' }).click()

  // A working key opens its models at once, in their own sheet: model — price, compact.
  const models = page.getByRole('dialog', { name: /^Models of Anthropic( \d+)?$/ })
  await expect(models).toBeVisible()
  const name = ((await models.getAttribute('aria-label')) ?? (await models.getByRole('heading').first().textContent()) ?? '').replace(/^Models of /, '')
  const list = models.getByRole('list', { name: 'Models' })
  const opus = list.getByRole('button', { name: 'Claude Opus 5.6: details and price' })
  await expect(opus).toContainText('$4.00 / $20.00 · estimated · prices of 2026-12-10')
  await expect(list.getByRole('button', { name: 'Claude New: details and price' })).toContainText('No price known: costs are not shown')
  await expectNoOverflow(page, `agent provider models ${info.project.name}`)
  await page.screenshot({ path: info.outputPath('01-models.png'), fullPage: true })

  // Tapping a model sets the user's own price; the line then shows it plainly.
  await opus.click()
  const form = page.getByRole('dialog', { name: 'Claude Opus 5.6' })
  await expect(form).toContainText('Context 1,000,000 · output 128,000 tokens')
  for (const [label, value] of [['Input', '3'], ['Output', '15'], ['Cache read', '0.3'], ['Cache write', '3.75']]) await form.getByLabel(label, { exact: true }).fill(value)
  await form.getByRole('button', { name: 'Save' }).click()
  await expect(form).toBeHidden()
  await expect(opus).toHaveText(/Claude Opus 5\.6\s*\$3\.00 \/ \$15\.00$/)
  await page.keyboard.press('Escape')

  // The provider's sheet: state, quota, limits.
  const sheet = page.getByRole('dialog', { name })
  // The list was read again from the server, which never saw the answered test: test again.
  await sheet.getByRole('button', { name: 'Test connection' }).click()
  await expect(sheet.getByText('Connected')).toBeVisible()
  await expect(sheet.getByText('Anthropic does not provide this.')).toBeVisible()
  await expect(sheet.getByText('2 models')).toBeVisible()
  await sheet.getByLabel('Money per day (USD)').fill('2.5')
  await expect(sheet.getByText('Counted from estimated costs')).toBeVisible()
  await sheet.getByRole('button', { name: 'Save limits' }).click()
  await expect(page.getByText('Saved').first()).toBeVisible()
  await page.keyboard.press('Escape')

  // One account per vendor: the add picker shows Anthropic as added and offers the next one.
  await page.getByRole('button', { name: 'Add provider' }).click()
  const again = page.getByRole('dialog', { name: 'Add provider' })
  await again.getByRole('combobox', { name: 'Vendor' }).click()
  await expect(page.getByRole('option', { name: 'Anthropic · added' })).toHaveAttribute('aria-disabled', 'true')
  await page.keyboard.press('Escape')
  await expect(again.getByRole('combobox', { name: 'Vendor' })).toContainText('OpenAI')
  await page.keyboard.press('Escape')
  await expect(again).toBeHidden()

  // The list shows it, without the key; removing it asks first.
  const providers = page.getByRole('list', { name: 'AI providers' })
  const row = providers.getByRole('listitem').filter({ hasText: name })
  await expect(providers).not.toContainText('sk-ant-e2e-not-a-real-key-123')
  await row.getByRole('button', { name: `Remove ${name}` }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove provider' }).click()
  await expect(page.getByText('Provider removed')).toBeVisible()
  await expect(providers.getByRole('listitem').filter({ hasText: new RegExp(`^${name}\\b`) })).toHaveCount(0)
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
})
