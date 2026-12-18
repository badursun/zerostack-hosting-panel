import { expect, test } from '@playwright/test'
import { signIn } from './helpers'
import { startSMTP } from './smtp'

test('e-mail: one or two services in either order, test message', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  const smtp = await startSMTP()
  try {
    await signIn(page)
    await page.goto('/settings/mail')
    const row = (name: string) => page.getByRole('listitem', { name, exact: true })
    const order = async (...names: string[]) => {
      for (const [i, name] of names.entries()) await expect(page.getByRole('list', { name: 'Services' }).getByRole('listitem').nth(i)).toHaveAccessibleName(name)
    }
    const add = async (name: string) => {
      await page.getByRole('button', { name: 'Add service' }).click()
      await page.getByRole('menuitem', { name }).click()
    }

    // SMTP: the port follows the encryption.
    await add('SMTP')
    const form = page.getByRole('dialog', { name: 'SMTP' })
    await expect(form.getByLabel('Port')).toHaveValue('587')
    await form.getByLabel('Encryption').selectOption('tls')
    await expect(form.getByLabel('Port')).toHaveValue('465')
    await form.getByLabel('Encryption').selectOption('none')
    await form.getByLabel('Server', { exact: true }).fill('127.0.0.1')
    await form.getByLabel('Port').fill(String(smtp.port))
    await form.getByLabel('Sender').fill('ZeroStack <noreply@example.com>')
    await page.screenshot({ path: info.outputPath('01-smtp.png'), fullPage: true })
    await form.getByRole('button', { name: 'Save' }).click()
    await expect(form).toBeHidden()
    await expect(row('SMTP').getByText('Tried first')).toBeVisible()

    await page.getByLabel('Recipients').fill('admin@example.com\nsecond@example.com')
    await page.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('No reminders are sent until you enter a recipient.')).toBeHidden()

    // Resend joins below it; its key is never shown again.
    await add('Resend')
    const resend = page.getByRole('dialog', { name: 'Resend' })
    await resend.getByLabel('API key').fill('re_e2e_secret_key')
    await resend.getByLabel('Sender').fill('noreply@example.com')
    await resend.getByRole('button', { name: 'Save' }).click()
    await expect(resend).toBeHidden()
    expect(await page.content()).not.toContain('re_e2e_secret_key')
    await order('SMTP', 'Resend')
    await expect(page.getByRole('button', { name: 'Add service' })).toBeHidden()

    // The list is the order.
    await page.getByRole('button', { name: 'Move Resend up' }).click()
    await order('Resend', 'SMTP')
    await page.reload()
    await order('Resend', 'SMTP')
    await page.screenshot({ path: info.outputPath('02-two.png'), fullPage: true })

    // Off and on again: it comes back at the end.
    await row('Resend').getByRole('button', { name: 'Switch off' }).click()
    await order('SMTP', 'Resend')
    await expect(row('Resend').getByText('Off', { exact: true })).toBeVisible()
    await row('Resend').getByRole('button', { name: 'Switch on' }).click()
    await expect(row('Resend').getByText('Used if the one above')).toBeVisible()
    await page.getByRole('button', { name: 'Move SMTP down' }).click()
    await order('Resend', 'SMTP')

    // SMTP is tested by itself although Resend comes first.
    await row('SMTP').getByRole('button', { name: 'Test' }).click()
    const test = page.getByRole('dialog', { name: 'Test SMTP' })
    await expect(test.getByLabel('Send to')).toHaveValue('admin@example.com')
    await test.getByRole('button', { name: 'Send test e-mail' }).click()
    await expect(test.getByText('Accepted by the service')).toBeVisible()
    expect(smtp.mails).toHaveLength(1)
    expect(smtp.mails[0]).toContain('To: admin@example.com')
    await page.keyboard.press('Escape')
    await expect(test).toBeHidden()

    // Removing the first service leaves the other; without any, sending is off.
    for (const name of ['Resend', 'SMTP']) {
      await row(name).getByRole('button', { name: 'Remove' }).click()
      await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
      await expect(page.getByRole('alertdialog')).toHaveCount(0)
      if (name === 'Resend') await expect(row('SMTP').getByText('Tried first')).toBeVisible()
    }
    await expect(page.getByText('Add a service to send e-mail.')).toBeVisible()
  } finally {
    smtp.stop()
  }
})
