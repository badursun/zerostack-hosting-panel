import { expect, test } from '@playwright/test'
import { signIn } from './helpers'
import { startSMTP } from './smtp'

test('e-mail: one or two services in either order, test message', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const smtp = await startSMTP()
  try {
    await signIn(page)
    await page.goto('/settings/mail')
    const first = page.getByLabel('First service', { exact: true })
    const second = page.getByLabel('Second service (optional)')
    const save = async () => {
      const stored = page.waitForResponse((r) => r.url().endsWith('/api/mail/settings') && r.request().method() === 'PUT')
      await page.getByRole('button', { name: 'Save' }).click()
      expect((await stored).status()).toBe(200)
      await expect(page.getByRole('button', { name: 'Save' })).toBeEnabled()
    }

    // SMTP alone, on this machine without encryption; the port follows the encryption.
    await first.selectOption('smtp')
    await second.selectOption('') // browsers share one server
    await page.getByLabel('Encryption').selectOption('starttls')
    await page.getByLabel('Port').fill('587')
    await page.getByLabel('Encryption').selectOption('tls')
    await expect(page.getByLabel('Port')).toHaveValue('465')
    await page.getByLabel('Encryption').selectOption('none')
    await page.getByLabel('Server', { exact: true }).fill('127.0.0.1')
    await page.getByLabel('Port').fill(String(smtp.port))
    await page.getByLabel('Sender').fill('ZeroStack <noreply@example.com>')
    await page.getByLabel('Recipients').fill('admin@example.com\nsecond@example.com')
    await save()
    await expect(page.getByText('Saved.', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Send test' }).click()
    await expect(page.getByText('Accepted by the service')).toBeVisible()
    expect(smtp.mails).toHaveLength(1)
    expect(smtp.mails[0]).toContain('To: admin@example.com')
    await page.screenshot({ path: info.outputPath('01-smtp.png'), fullPage: true })

    // Resend as the second service, then swapped to the front.
    await second.selectOption('resend')
    await page.getByLabel('API key').fill('re_e2e_secret_key')
    await page.getByLabel('Sender').nth(1).fill('noreply@example.com')
    await save()
    await expect(page.getByText(/^Saved \(/)).toBeVisible()
    await expect(page.getByLabel('API key')).toHaveValue('')
    expect(await page.content()).not.toContain('re_e2e_secret_key')
    await page.getByRole('button', { name: 'Swap the order' }).click()
    await save()
    await expect(page.getByText('Sent through Resend')).toBeVisible()
    await page.reload()
    await expect(first).toHaveValue('resend')
    await expect(second).toHaveValue('smtp')
    await page.screenshot({ path: info.outputPath('02-two.png'), fullPage: true })

    // Back to one service, then off.
    await second.selectOption('')
    await save()
    await expect(page.getByLabel('Encryption')).toBeHidden()
    await first.selectOption('')
    await save()
    await expect(page.getByRole('button', { name: 'Send test' })).toBeHidden()
  } finally {
    smtp.stop()
  }
})
