// Takes the README screenshots; started by readme-screenshots.sh, which runs the panel.
// The sample data and its rules are in screenshot-sample.mjs.
import { readFileSync, writeFileSync } from 'node:fs'
import { account, base, checkPrivacy, chromium, expect, fillPanel, main, password, toWebp, useSampleAgent, useSampleData } from './screenshot-sample.mjs'

const outDir = new URL('../assets/screenshots/', import.meta.url)

const browser = await chromium.launch()
try {
  const converter = await browser.newPage()
  for (const lang of ['en', 'tr']) {
    const texts = JSON.parse(readFileSync(new URL(`../web/src/locales/${lang}.json`, import.meta.url), 'utf8'))
    const t = (key, values = {}) => {
      if (!texts[key]) throw new Error(`${lang}.json has no ${key}`)
      return texts[key].replace(/\{(\w+)\}/g, (_, name) => values[name])
    }
    const context = await browser.newContext({ baseURL: base, timezoneId: 'UTC', colorScheme: 'light', reducedMotion: 'reduce' })
    await context.addInitScript((l) => {
      try {
        localStorage.setItem('zerostack.language', l)
      } catch {
        // The sandboxed site preview has no storage.
      }
    }, lang)
    const page = await context.newPage()
    page.setDefaultTimeout(15_000)
    const heading = (key) => expect(page.getByRole('heading', { name: t(key), exact: true }).first()).toBeVisible()
    const dialog = (name) => page.getByRole('dialog', { name, exact: true })
    const shoot = async (name) => {
      await page.mouse.move(0, 0)
      await page.waitForLoadState('networkidle')
      await page.evaluate(() => document.fonts.ready)
      await page.waitForTimeout(700)
      await checkPrivacy(page, `${name}-${lang}`)
      const webp = await toWebp(converter, await page.screenshot({ animations: 'disabled' }))
      writeFileSync(new URL(`${name}-${lang}.webp`, outDir), webp)
      console.log(`${name}-${lang}.webp ${Math.round(webp.length / 1024)} KB`)
    }

    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto('/')
    await expect(page.getByLabel(t('login.username'))).toBeVisible()
    await shoot('login')

    await page.getByLabel(t('login.username')).fill('admin')
    await page.getByLabel(t('login.password')).fill(password)
    await page.getByRole('button', { name: t('login.submit') }).click()
    await heading('nav.dashboard')
    if (!main.id) await fillPanel(context.request)
    await useSampleData(page)

    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/')
    await heading('nav.dashboard')
    await expect(page.locator('[data-bar]').first()).toBeVisible()
    await shoot('overview')

    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto('/sites')
    await heading('sites.title')
    await page.getByRole('button', { name: main.name, exact: true }).click()
    await expect(dialog(main.name)).toBeVisible()
    await shoot('site-summary')

    await dialog(main.name).getByRole('button', { name: t('site.files'), exact: true }).click()
    await expect(dialog(t('site.files')).getByText('index.html')).toBeVisible()
    await shoot('file-manager')

    await page.goto(`/sites?site=${main.id}&panel=forms`)
    await page.getByRole('button', { name: t('forms.turnstile.rowTitle') }).click()
    const turnstile = dialog(t('forms.turnstile.title'))
    await expect(turnstile.getByText(t('forms.turnstile.cloudflare.account', { account: account.account_label }))).toBeVisible()
    await turnstile.getByRole('button', { name: t('forms.turnstile.cloudflare.preview') }).click()
    await expect(turnstile.getByRole('region', { name: t('forms.turnstile.plan.title') })).toContainText('ZeroStack 1')
    await shoot('forms-turnstile')

    // The agent: a finished conversation with its list of changed files, on a desktop and a phone.
    const agentTitle = await useSampleAgent(page, lang)
    for (const [name, width, height] of [['agent', 1080, 844], ['agent-phone', 390, 844]]) {
      await page.setViewportSize({ width, height })
      await page.goto('/')
      await heading('nav.dashboard')
      await page.getByRole('button', { name: t('agent.open'), exact: true }).click()
      const agent = dialog(t('agent.title'))
      await agent.getByRole('button', { name: agentTitle }).click()
      await agent.getByRole('region', { name: t('agent.draft.title') }).getByRole('button', { expanded: false }).first().click()
      await expect(agent.getByRole('button', { name: 'images/bread.webp' })).toBeVisible()
      await expect(agent.getByRole('button', { name: t('agent.draft.publish'), exact: true })).toBeVisible()
      await shoot(name)
    }
    await context.close()
  }
} finally {
  await browser.close()
}
