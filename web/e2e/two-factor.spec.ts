import { createHmac } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { password, signIn, watchConsole } from './helpers'

// RFC 6238 code for a base32 secret, as an authenticator app computes it.
function totp(secret: string, offset = 0): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const c of secret.replace(/\s/g, '').toUpperCase()) bits += alphabet.indexOf(c).toString(2).padStart(5, '0')
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)))
  const msg = Buffer.alloc(8)
  msg.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 1000 / 30) + offset))
  const sum = createHmac('sha1', key).update(msg).digest()
  const off = sum[sum.length - 1]! & 0x0f
  return String((sum.readUInt32BE(off) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

async function signInWithCode(page: Page, code: { app?: string; recovery?: string }) {
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText('Enter the code from your authenticator app.')).toBeVisible()
  if (code.recovery) {
    await page.getByRole('button', { name: 'Use a recovery code' }).click()
    await page.getByLabel('Recovery code').fill(code.recovery)
  } else {
    await page.getByLabel('Code', { exact: true }).fill(code.app!)
  }
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
}

test('two-factor sign-in: turn on, sign in with the app and a recovery code, turn off', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360'].includes(info.project.name), 'one wide and one narrow screen are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  await signIn(page)
  let secret = ''
  let codes: string[] = []
  try {
    await page.goto('/settings/security')
    await page.getByRole('button', { name: 'Turn on two-factor sign-in' }).click()
    const sheet = page.getByRole('dialog', { name: 'Turn on two-factor sign-in' })
    await sheet.getByLabel('Current password').fill(password)
    await sheet.getByRole('button', { name: 'Continue' }).click()
    await expect(sheet.getByRole('img', { name: 'QR code for the authenticator app' })).toBeVisible()
    secret = (await sheet.locator('code').first().innerText()).replace(/\s/g, '')
    expect(secret).toMatch(/^[A-Z2-7]{32}$/)
    await sheet.getByLabel('Code from the app').fill(totp(secret))
    await sheet.getByRole('button', { name: 'Turn on', exact: true }).click()
    await expect(sheet.getByText('Save these recovery codes now')).toBeVisible()
    codes = await sheet.getByRole('list', { name: 'Recovery codes' }).getByRole('listitem').allInnerTexts()
    expect(codes).toHaveLength(10)
    await page.screenshot({ path: info.outputPath('01-recovery-codes.png') })
    await sheet.getByRole('button', { name: 'I saved them' }).click()
    await expect(page.getByText('10 recovery codes left')).toBeVisible()

    // Sign out, then in with the app's next code.
    await page.context().clearCookies()
    await page.goto('/')
    await signInWithCode(page, { app: totp(secret, 1) })

    // And with a recovery code.
    await page.context().clearCookies()
    await page.goto('/')
    await signInWithCode(page, { recovery: codes[0]! })
    await page.goto('/settings/security')
    await expect(page.getByText('9 recovery codes left')).toBeVisible()

    // Turn it off from its menu with the password and a recovery code.
    await page.getByRole('button', { name: 'Two-factor sign-in actions' }).click()
    await page.getByRole('menuitem', { name: 'Turn off two-factor sign-in' }).click()
    const off = page.getByRole('dialog', { name: 'Turn off two-factor sign-in' })
    await off.getByLabel('Current password').fill(password)
    await off.getByRole('button', { name: 'Use a recovery code' }).click()
    await off.getByLabel('Recovery code').fill(codes[1]!)
    await off.getByRole('button', { name: 'Turn off two-factor sign-in' }).click()
    await expect(page.getByRole('button', { name: 'Turn on two-factor sign-in' })).toBeVisible()
    secret = ''
  } finally {
    // Never leave the shared test administrator with a second step on.
    if (secret) {
      const session = await page.request.get('/api/session').then((r) => r.json())
      await page.request.post('/api/account/2fa/disable', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: new URL(page.url()).origin },
        data: { password, recovery_code: codes[9] },
      })
    }
  }
  expect(problems).toEqual([])
})
