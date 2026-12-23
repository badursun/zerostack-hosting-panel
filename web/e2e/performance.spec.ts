import { expect, test } from '@playwright/test'
import { signIn, siteZip, watchConsole } from './helpers'

const TIMESTAMP = 1_766_000_000_000

const stats = (patch: Record<string, unknown> = {}) => ({
  count: 500,
  throughput_rps: 124.5,
  avg_ms: 12.3,
  p50_ms: 8.1,
  p95_ms: 42.7,
  p99_ms: 80.2,
  status_200: 450,
  status_304: 48,
  status_other: 2,
  encodings: { br: 400, gzip: 50, identity: 48, other: 2 },
  errors: 0,
  error_rate: 0.02,
  bytes_transferred: 1024 * 1024,
  ...patch,
})

const analysis = {
  files: 60,
  source_bytes: 5 * 1024 * 1024,
  transfer_bytes: 1024 * 1024,
  savings_bytes: 4 * 1024 * 1024,
  immutable_files: 12,
  revalidate_files: 48,
  compressible_without_derivatives: [{ path: '/small.txt', size: 512, type: 'text/plain', reason: 'too_small' }],
  unfingerprinted_assets: [{ path: '/assets/style.css', size: 2048, type: 'text/css' }],
  large_files: Array.from({ length: 55 }, (_, i) => ({ path: `/big-${i + 1}.txt`, size: 2 * 1024 * 1024, type: 'text/plain' })),
  large_images: [],
  oversized_images: [{ path: '/wide.png', size: 4096, width: 3000, height: 10 }],
  missing_references: [{ from: '/index.html', target: 'missing.png', path: '/missing.png' }],
  missing_charset: ['/index.html'],
  mixed_content: [{ from: '/index.html', url: 'http://old.example.net/x.js' }],
  absolute_links: [{ from: '/index.html', url: 'https://old.example.net/self', host: 'old.example.net', self: false }],
  asp_links: [{ from: '/index.html', target: 'old.asp', path: '/old.asp' }],
}

const optimization = {
  generation: 4,
  files: 60,
  brotli_quality: 11,
  before_transfer_bytes: 4 * 1024 * 1024,
  after_transfer_bytes: 3 * 1024 * 1024,
  savings_bytes: 1024 * 1024,
  fingerprint: 'fixture',
  derivatized_files: 40,
}

const loadtestResult = {
  requests: 500,
  concurrency: 10,
  max_seconds: 30,
  duration_ms: 4200,
  timed_out: false,
  cache_dropped: true,
  path_count: 25,
  overall: stats(),
  cold: stats({ count: 5, throughput_rps: 50, p95_ms: 120 }),
  warm: stats({ count: 350, throughput_rps: 140, p95_ms: 30 }),
  conditional: stats({ count: 145, throughput_rps: 160, p95_ms: 15 }),
  origin: { available: true, cpu_seconds: 0.42, rss_delta_bytes: 1024 * 1024 },
  note: 'backend note',
}

test('performance: analysis findings, optimize and load test', async ({ page }, info) => {
  test.skip(!['desktop', 'phone-360', 'webkit'].includes(info.project.name), 'three browsers are enough')
  test.setTimeout(120_000)
  const problems = watchConsole(page)
  const state: {
    analysis: { analyzed_at: number; result: typeof analysis } | null
    optimization: { optimized_at: number; result: typeof optimization } | null
    loadtest: Record<string, unknown> | null
    pending: { analyze: boolean; optimize: boolean; loadtest: boolean }
  } = {
    analysis: null,
    optimization: null,
    loadtest: null,
    pending: { analyze: false, optimize: false, loadtest: false },
  }
  await page.route('**/api/sites/*/performance', async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(state) })
      return
    }
    await route.continue()
  })
  await page.route('**/api/sites/*/analyze', async (route) => {
    state.pending.analyze = true
    setTimeout(() => {
      state.analysis = { analyzed_at: TIMESTAMP, result: analysis }
      state.pending.analyze = false
    }, 300)
    await route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ status: 'queued' }) })
  })
  await page.route('**/api/sites/*/optimize', async (route) => {
    state.pending.optimize = true
    setTimeout(() => {
      state.optimization = { optimized_at: TIMESTAMP + 100_000, result: optimization }
      state.pending.optimize = false
    }, 300)
    await route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ status: 'queued' }) })
  })
  await page.route('**/api/sites/*/loadtest', async (route) => {
    state.pending.loadtest = true
    setTimeout(() => {
      state.loadtest = {
        state: 'done',
        preset: 'standard',
        requests: 2000,
        concurrency: 50,
        max_seconds: 30,
        queued_at: TIMESTAMP,
        started_at: TIMESTAMP + 1000,
        finished_at: TIMESTAMP + 5200,
        result: loadtestResult,
      }
      state.pending.loadtest = false
    }, 300)
    await route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ status: 'queued' }) })
  })

  await signIn(page)
  const domain = `perf-${info.project.name}-${Date.now()}.example.com`
  const name = `Performance ${info.project.name}`
  await page.getByRole('button', { name: 'New site' }).first().click()
  const newSite = page.getByRole('dialog', { name: 'New site' })
  await newSite.getByLabel('Site name').fill(name)
  await newSite.getByLabel('Domain').fill(domain)
  await newSite.locator('input[type=file]').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: siteZip(name) })
  await newSite.getByRole('button', { name: 'Create site' }).click()
  await expect(newSite.getByText('is published.')).toBeVisible()
  await newSite.getByRole('button', { name: 'Open site' }).click()
  const site = page.getByRole('dialog', { name })
  await expect(site).toBeInViewport()
  const entry = site.getByRole('button', { name: /^Performance & optimization/ })
  await expect(entry).toHaveAccessibleDescription('Not analyzed yet.')
  await page.screenshot({ path: info.outputPath('01-site-performance-summary.png') })

  await entry.click()
  const sheet = page.getByRole('dialog', { name: 'Performance & optimization' })
  await expect(sheet.getByRole('button', { name: /^Analyze.*Next step/ })).toBeVisible()
  await page.screenshot({ path: info.outputPath('02-tools.png') })
  await sheet.getByRole('button', { name: /^Analyze/ }).click()
  const analyze = page.getByRole('dialog', { name: 'Analyze' })
  await expect(analyze.getByText('Only reads, changes nothing')).toBeVisible()
  await page.screenshot({ path: info.outputPath('02a-analyze-intro.png') })
  await analyze.getByRole('button', { name: 'Analyze', exact: true }).click()
  await expect(analyze.getByText("Measuring the site's files…")).toBeVisible()
  await expect(analyze.getByRole('region', { name: 'Broken' })).toBeVisible({ timeout: 10_000 })
  await page.screenshot({ path: info.outputPath('02b-analyze-result.png') })
  await analyze.getByRole('button', { name: /^Large files \(over 1 MB\)\s*55 files/ }).click()
  const large = page.getByRole('dialog', { name: 'Large files (over 1 MB)' })
  await expect(large.getByText('/big-1.txt')).toBeVisible()
  await page.screenshot({ path: info.outputPath('02c-finding.png') })
  await large.getByRole('button', { name: 'Next' }).click()
  await expect(large.getByText('/big-51.txt')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(large).toBeHidden()

  await expect(analyze.getByRole('button', { name: 'Next: Images' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(analyze).toBeHidden()
  await sheet.getByRole('button', { name: /^Optimize/ }).click()
  const optimize = page.getByRole('dialog', { name: 'Optimize' })
  await expect(optimize.getByText('Original files stay exactly as they are')).toBeVisible()
  await page.screenshot({ path: info.outputPath('03a-optimize.png') })
  await optimize.getByRole('button', { name: 'Start optimizing' }).click()
  await expect(optimize.getByText('Optimizing files…')).toBeVisible()
  await expect(optimize.getByText(/^Visitors download .* less\.$/)).toBeVisible({ timeout: 10_000 })
  await expect(optimize.getByText(/Release 4/)).toBeVisible()
  await page.screenshot({ path: info.outputPath('03b-optimized.png') })
  await optimize.getByRole('button', { name: 'Done' }).click()
  await expect(optimize).toBeHidden()

  await sheet.getByRole('button', { name: /^Load test/ }).click()
  const load = page.getByRole('dialog', { name: 'Load test' })
  await expect(load.getByRole('group', { name: 'Test size' })).toBeVisible()
  expect(await load.getByRole('radio').count()).toBe(3)
  await expect(load.getByText('Advanced limits').locator('..')).not.toHaveAttribute('open')
  await load.getByRole('radio', { name: /Standard/ }).click()
  await load.getByRole('button', { name: 'Run load test' }).click()
  await expect(load.getByText(/Starting…|Waiting to start the load test…|Running the load test/)).toBeVisible()
  await expect(load.getByText('Requests per second')).toBeVisible({ timeout: 10_000 })
  await expect(load.getByText('Answer time (95 of 100 are faster)')).toBeVisible()
  await page.screenshot({ path: info.outputPath('03-performance-loadtest.png') })
  const details = load.getByText('Details').locator('..')
  await load.getByText('Details').click()
  await expect(details).toHaveAttribute('open')
  await expect(load.getByRole('table', { name: 'Details' })).toBeVisible()
  await expect(load.getByText('All requests')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)

  if (info.project.name !== 'webkit') expect(problems).toEqual([])
  else expect(problems.filter((p) => !p.startsWith('Refused to apply a stylesheet'))).toEqual([])
})
