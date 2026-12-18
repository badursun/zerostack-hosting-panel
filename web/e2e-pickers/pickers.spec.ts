import { expect, test, type Page } from '@playwright/test'

function ymd(date: Date): string {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

function addDays(date: Date, days: number): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days, 12)
}

function todayYMD(): string {
  return ymd(new Date())
}

function monthPrefix(): string {
  const now = new Date()
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`
}

function watchCsp(page: Page): string[] {
  const problems: string[] = []
  page.on('console', (message) => {
    if (message.type() === 'error' && /Content Security Policy|Refused to/i.test(message.text())) problems.push(message.text())
  })
  page.on('pageerror', (error) => problems.push(`pageerror: ${error.message}`))
  return problems
}

async function boot(page: Page, lang: 'en' | 'tr' = 'en') {
  await page.addInitScript((language) => localStorage.setItem('zerostack.language', language), lang)
  const response = await page.goto('/pickers.html')
  expect(response?.headers()['content-security-policy']).toContain("style-src-attr 'unsafe-inline'")
  await expect(page.locator('meta[name="csp-nonce"]')).toHaveAttribute('content', 'pickertest')
  await page.getByTestId('open-sheet').click()
  const sheet = page.getByRole('dialog', { name: lang === 'tr' ? 'Ayarlar' : 'Settings' })
  await expect(sheet).toBeVisible()
  return sheet
}

test('select and date pickers work inside a sheet; Escape closes only the picker', async ({ page }) => {
  const problems = watchCsp(page)
  const sheet = await boot(page)
  const trigger = sheet.getByRole('combobox', { name: 'Action' })
  await expect(trigger).toContainText('All actions')

  // Select: options, groups, choosing a value.
  await trigger.click()
  await expect(page.getByRole('listbox')).toBeVisible()
  await expect(page.getByText('Files')).toBeVisible()
  await page.getByRole('option', { name: 'Create site' }).click()
  await expect(sheet.getByTestId('select-value')).toHaveText('site.create')
  await expect(trigger).toContainText('Create site')

  // Escape closes the listbox, not the sheet, and focus returns to the trigger.
  await trigger.click()
  await expect(page.getByRole('listbox')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('listbox')).toBeHidden()
  await expect(sheet).toBeVisible()
  await expect(trigger).toBeFocused()

  // A grouped option and the empty ("all") option are selectable.
  await trigger.click()
  await page.getByRole('option', { name: 'Save file' }).click()
  await expect(sheet.getByTestId('select-value')).toHaveText('file.write')
  await trigger.click()
  await page.getByRole('option', { name: 'All actions' }).click()
  await expect(sheet.getByTestId('select-value')).toHaveText('')

  // Single date: Escape closes the calendar only.
  const dateTrigger = sheet.locator('#pick-date')
  await dateTrigger.click()
  await expect(page.locator('[data-day]').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('.date-popover')).toBeHidden()
  await expect(sheet).toBeVisible()
  await expect(dateTrigger).toBeFocused()

  await dateTrigger.click()
  await page.getByRole('button', { name: 'Today', exact: true }).click()
  await expect(sheet.getByTestId('date-value')).toHaveText(todayYMD())
  await expect(page.locator('.date-popover')).toBeHidden()

  await dateTrigger.click()
  const first = `${monthPrefix()}-01`
  await page.locator(`[data-day="${first}"] button`).click()
  await expect(sheet.getByTestId('date-value')).toHaveText(first)

  // Range: presets, two clicked ends and clear.
  const rangeTrigger = sheet.locator('#pick-range')
  await rangeTrigger.click()
  await expect(page.getByRole('button', { name: 'Last 7 days' })).toBeVisible()
  await page.getByRole('button', { name: 'Last 7 days' }).click()
  const today = new Date()
  await expect(sheet.getByTestId('range-value')).toHaveText(`${ymd(addDays(today, -6))}..${ymd(today)}`)
  await expect(page.locator('.date-popover')).toBeHidden()

  await rangeTrigger.click()
  const day1 = `${monthPrefix()}-01`
  const day2 = `${monthPrefix()}-02`
  await page.locator(`[data-day="${day1}"] button`).click()
  await expect(page.locator('.date-popover')).toBeVisible()
  await page.locator(`[data-day="${day2}"] button`).click()
  await expect(sheet.getByTestId('range-value')).toHaveText(`${day1}..${day2}`)
  await expect(page.locator('.date-popover')).toBeHidden()

  await rangeTrigger.click()
  await page.getByRole('button', { name: 'Clear', exact: true }).click()
  await expect(sheet.getByTestId('range-value')).toHaveText('')

  // Escape closes the range calendar, not the sheet.
  await rangeTrigger.click()
  await expect(page.locator('.date-popover')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('.date-popover')).toBeHidden()
  await expect(sheet).toBeVisible()
  await expect(rangeTrigger).toBeFocused()

  expect(problems).toEqual([])
})

test('wide screens show two months and the calendar works from the keyboard', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'wide screens only')
  const problems = watchCsp(page)
  const sheet = await boot(page)
  await sheet.locator('#pick-range').click()
  await expect(page.locator('.picker-month')).toHaveCount(2)

  const dayButton = page.locator(`[data-day="${monthPrefix()}-01"] button`)
  await dayButton.focus()
  await expect(dayButton).toBeFocused()
  await page.keyboard.press('ArrowRight')
  await expect(page.locator(`[data-day="${monthPrefix()}-02"] button`)).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(page.locator('.date-popover')).toBeHidden()
  await expect(sheet).toBeVisible()
  expect(problems).toEqual([])
})

test('pickers fit a 360px phone with 44px touch targets and one month', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone-360', 'phone only')
  const problems = watchCsp(page)
  const sheet = await boot(page)

  const trigger = sheet.getByRole('combobox', { name: 'Action' })
  const triggerBox = await trigger.boundingBox()
  expect(triggerBox!.height).toBeGreaterThanOrEqual(44)

  await sheet.locator('#pick-range').click()
  await expect(page.locator('.picker-month')).toHaveCount(1)
  const popover = page.locator('.date-popover')
  const box = await popover.boundingBox()
  expect(box).not.toBeNull()
  expect(box!.x).toBeGreaterThanOrEqual(0)
  expect(box!.x + box!.width).toBeLessThanOrEqual(360)
  expect(box!.y).toBeGreaterThanOrEqual(0)
  expect(box!.y + box!.height).toBeLessThanOrEqual(740)
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)).toBe(false)
  const dayButton = page.locator(`[data-day="${monthPrefix()}-01"] button`)
  const dayBox = await dayButton.boundingBox()
  expect(dayBox!.height).toBeGreaterThanOrEqual(43.5)
  await page.screenshot({ path: info.outputPath('pickers-phone-range.png'), fullPage: true })
  await page.keyboard.press('Escape')
  await expect(popover).toBeHidden()

  await trigger.click()
  const option = page.getByRole('option', { name: 'Create site' })
  const optionBox = await option.boundingBox()
  expect(optionBox!.height).toBeGreaterThanOrEqual(44)
  await page.screenshot({ path: info.outputPath('pickers-phone-select.png'), fullPage: true })
  await page.keyboard.press('Escape')
  expect(problems).toEqual([])
})

test('Turkish locale and Monday-first weeks', async ({ page }) => {
  const problems = watchCsp(page)
  const sheet = await boot(page, 'tr')
  await expect(sheet.getByRole('combobox')).toContainText('Tüm işlemler')
  await sheet.locator('#pick-range').click()
  await expect(page.getByRole('button', { name: 'Son 7 gün' })).toBeVisible()
  await expect(page.locator('.picker-weekday').first()).toHaveText(/^Pt/)
  await expect(page.locator('.date-popover')).toContainText(/Aralık|Ocak|Şubat|Mart|Nisan|Mayıs|Haziran|Temmuz|Ağustos|Eylül|Ekim|Kasım/)
  await page.keyboard.press('Escape')
  await expect(page.locator('.date-popover')).toBeHidden()
  await expect(sheet).toBeVisible()
  expect(problems).toEqual([])
})
