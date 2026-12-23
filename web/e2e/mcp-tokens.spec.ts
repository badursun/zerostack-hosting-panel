import { expect, test } from '@playwright/test'
import { chooseOption, expectNoOverflow, signIn, watchConsole } from './helpers'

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

  // Keyboard only: open the sheet, name the token, create it.
  const add = page.getByRole('button', { name: 'New token' })
  await add.focus()
  await page.keyboard.press('Enter')
  const sheet = page.getByRole('dialog', { name: 'New token' })
  await expect(sheet).toBeVisible()
  await sheet.getByLabel(/^Name/).fill('Release robot')
  await chooseOption(sheet.getByLabel('Access'), 'Read only')
  await expectNoOverflow(sheet, `mcp new token ${info.project.name}`)
  await sheet.getByRole('button', { name: 'Create token' }).click()
  await expect(sheet.getByText('Copy the token now')).toBeVisible()
  await expect(sheet.getByText(secret, { exact: true })).toBeVisible()
  await expect(sheet.getByText(`claude mcp add --transport http zerostack ${endpoint}`)).toBeVisible()
  expect(posted).toEqual({ name: 'Release robot', scopes: ['read'], sites: [], expires_in_days: 90, confirm_publish: false })
  await expectNoOverflow(sheet, `mcp secret ${info.project.name}`)
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByText(secret)).toHaveCount(0)

  // Revoke through the row's menu.
  await page.getByRole('button', { name: 'Actions for Release robot' }).click()
  await page.getByRole('menuitem', { name: 'Revoke' }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Revoke this token?' })
  await confirm.getByRole('button', { name: 'Revoke' }).click()
  await expect(list.getByText('Release robot')).toHaveCount(0)
  expect(problems).toEqual([])
})
