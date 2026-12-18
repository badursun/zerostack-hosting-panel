import { expect, test } from '@playwright/test'
import { signIn } from './helpers'
import { startSMTP } from './smtp'

test('e-mail: one or two services in either order, test message', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const smtp = await startSMTP()
  try {
    await signIn(page)
    await page.goto('/settings/mail')
    const radio = (name: string) => page.getByRole('radio', { name, exact: true })

    // SMTP: the port follows the encryption. The first service that is set up also sends.
    await page.getByRole('button', { name: /^SMTP: (Set up|Edit)/ }).click()
    const form = page.getByRole('dialog', { name: 'SMTP' })
    await form.getByLabel('Encryption').selectOption('starttls')
    await form.getByLabel('Port').fill('587')
    await form.getByLabel('Encryption').selectOption('tls')
    await expect(form.getByLabel('Port')).toHaveValue('465')
    await form.getByLabel('Encryption').selectOption('none')
    await form.getByLabel('Server', { exact: true }).fill('127.0.0.1')
    await form.getByLabel('Port').fill(String(smtp.port))
    await form.getByLabel('Sender').fill('ZeroStack <noreply@example.com>')
    await page.screenshot({ path: info.outputPath('01-smtp.png'), fullPage: true })
    await form.getByRole('button', { name: 'Save' }).click()
    await expect(form).toBeHidden()
    await expect(radio('Only SMTP')).toBeChecked()

    await page.getByLabel('Recipients').fill('admin@example.com\nsecond@example.com')
    await page.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('No reminders are sent until you enter a recipient.')).toBeHidden()

    // Resend as another service; its key is never shown again.
    await page.getByRole('button', { name: 'Resend: Set up' }).click()
    const resend = page.getByRole('dialog', { name: 'Resend' })
    await resend.getByLabel('API key').fill('re_e2e_secret_key')
    await resend.getByLabel('Sender').fill('noreply@example.com')
    await resend.getByRole('button', { name: 'Save' }).click()
    await expect(resend).toBeHidden()
    expect(await page.content()).not.toContain('re_e2e_secret_key')

    // The order is one choice, stored at once.
    await radio('First Resend, then SMTP').click()
    await expect(radio('First Resend, then SMTP')).toBeEnabled()
    await page.reload()
    await expect(radio('First Resend, then SMTP')).toBeChecked()
    await page.screenshot({ path: info.outputPath('02-two.png'), fullPage: true })

    // SMTP is tested by itself although Resend comes first.
    await page.getByRole('button', { name: 'SMTP: Test' }).click()
    const test = page.getByRole('dialog', { name: 'Test SMTP' })
    await expect(test.getByLabel('Send to')).toHaveValue('admin@example.com')
    await test.getByRole('button', { name: 'Send test e-mail' }).click()
    await expect(test.getByText('Accepted by the service')).toBeVisible()
    expect(smtp.mails).toHaveLength(1)
    expect(smtp.mails[0]).toContain('To: admin@example.com')
    await page.keyboard.press('Escape')
    await expect(test).toBeHidden()

    // Removing the first service hands over to the other; without any, sending is off.
    for (const name of ['Resend', 'SMTP']) {
      await page.getByRole('button', { name: `${name}: Remove` }).click()
      await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
      await expect(page.getByRole('alertdialog')).toHaveCount(0)
      if (name === 'Resend') await expect(radio('Only SMTP')).toBeChecked()
    }
    await expect(page.getByText('Set up a service first.')).toBeVisible()
  } finally {
    smtp.stop()
  }
})
