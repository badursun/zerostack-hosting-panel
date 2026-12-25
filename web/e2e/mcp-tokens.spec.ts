import { expect, test } from '@playwright/test'
import { expectNoOverflow, signIn, watchConsole } from './helpers'

// The token API comes with the MCP server (M1); here it is answered by the test so the screen can
// be checked on every size: keyboard, one primary action, no overflow with a long name.
test('settings: AI access (MCP) tokens', async ({ page }, info) => {
  const problems = watchConsole(page)
  const endpoint = 'https://panel.example.com/mcp'
  const secret = 'zs_mcp_t_9_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG'
  const longName = 'Claude Code on the office laptop of the gallery manager, second floor'.slice(0, 60)
  let tokens = [
    { id: 't_1', name: longName, scopes: ['read', 'content', 'publish', 'lifecycle'], sites: [], confirm_publish: true, created_at: 1_798_000_000_000, expires_at: null as number | null, last_used_at: 1_798_000_100_000 as number | null, last_used_ip: '192.0.2.4', hint: 'zs_mcp_t_1_••••', state: 'active' },
  ]
  let posted: unknown = null
  await page.route('**/api/mcp/confirmations', (route) => route.fulfill({ json: { confirmations: [] } }))
  await page.route('**/api/mcp/tokens**', async (route) => {
    const req = route.request()
    if (req.method() === 'GET') return route.fulfill({ json: { endpoint, tokens } })
    if (req.method() === 'POST') {
      posted = req.postDataJSON()
      const body = posted as { name: string; scopes: string[] }
      const token = { ...tokens[0]!, id: 't_9', name: body.name, scopes: body.scopes, confirm_publish: false, expires_at: 1_805_776_000_000, last_used_at: null, hint: 'zs_mcp_t_9_••••' }
      tokens = [...tokens, token]
      return route.fulfill({ status: 201, json: { token, secret, endpoint } })
    }
    tokens = tokens.filter((t) => !req.url().endsWith(t.id))
    return route.fulfill({ json: { revoked: true } })
  })

  await signIn(page)
  await page.goto('/settings/ai')
  const list = page.getByRole('list', { name: 'Tokens' })
  await expect(list).toContainText('Read, Content, Publish, Suspend and resume · All sites · Confirm before publishing')
  await expect(list).toContainText('Never expires')
  await expect(page.getByText(endpoint)).toBeVisible()
  await expectNoOverflow(page, `mcp tokens ${info.project.name}`)
  await page.screenshot({ path: info.outputPath('01-list.png') })

  // Keyboard only, one click: open the sheet and connect with the defaults.
  const add = page.getByRole('button', { name: 'Connect an AI client' })
  await add.focus()
  await page.keyboard.press('Enter')
  const sheet = page.getByRole('dialog', { name: 'Connect an AI client' })
  await expect(sheet).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Connect' })).toBeInViewport()
  await expectNoOverflow(sheet, `mcp new token ${info.project.name}`)
  await page.screenshot({ path: info.outputPath('02-new.png') })
  await sheet.getByRole('button', { name: 'Connect' }).focus()
  await page.keyboard.press('Enter')
  await expect(sheet.getByText(/shown only this once/)).toBeVisible()
  await expect(sheet.getByText(`claude mcp add --transport http zerostack ${endpoint}`)).toBeVisible()
  const body = posted as { name: string; scopes: string[]; sites: string[]; expires_in_days: number; confirm_publish: boolean }
  expect(body.name).toMatch(/^Claude, /)
  expect(body).toMatchObject({ scopes: ['read', 'content', 'publish', 'lifecycle'], sites: [], expires_in_days: 90, confirm_publish: false })
  await expectNoOverflow(sheet, `mcp secret ${info.project.name}`)
  // The client tabs stay on one line on every size.
  const tops = await sheet.getByRole('tab').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().top))
  expect(new Set(tops).size).toBe(1)
  await page.screenshot({ path: info.outputPath('03-created.png') })
  await sheet.getByRole('tab', { name: 'Cursor' }).click()
  await expect(sheet.locator('pre')).toContainText('"Authorization": "Bearer ' + secret + '"')
  await page.screenshot({ path: info.outputPath('04-cursor.png') })
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByText(secret)).toHaveCount(0)
  const created = body.name

  // Revoke through the row's menu.
  await page.getByRole('button', { name: `Actions for ${created}` }).click()
  await page.getByRole('menuitem', { name: 'Revoke' }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Revoke this token?' })
  await confirm.getByRole('button', { name: 'Revoke' }).click()
  await expect(list.getByText(created)).toHaveCount(0)
  // WebKit reports the injected style of a third-party component as a refused stylesheet, as in the other specs.
  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
