import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { MinifyPlan, MinifyResult, MinifyStep, PerformanceAnalysis, Site, SitePerformance } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { PerformanceSheet } from './PerformanceSheet'

const site: Site = {
  id: 's_1',
  name: 'Example',
  state: 'active',
  opens_on: '2026-01-01',
  expires_on: '2027-01-01',
  renewal: 'ok',
  days_left: 365,
  generation: 3,
  domains: [{ name: 'example.com', display: 'example.com', primary: true, redirect: false, proxy_state: 'ok', tls_state: 'ready' }],
  created_at: 1,
  updated_at: 2,
}

const analysis: PerformanceAnalysis = {
  files: 1,
  source_bytes: 10,
  transfer_bytes: 10,
  savings_bytes: 0,
  immutable_files: 0,
  revalidate_files: 1,
  compressible_without_derivatives: [],
  unfingerprinted_assets: [],
  large_files: [],
  large_images: [],
  oversized_images: [],
  missing_references: [],
  missing_charset: [],
  mixed_content: [],
  absolute_links: [],
  asp_links: [],
  kinds: [],
  heaviest_pages: [],
  unnamed_files: [],
}

function perf(patch: Partial<SitePerformance> = {}): SitePerformance {
  return {
    analysis: { analyzed_at: 1, result: analysis },
    optimization: null,
    loadtest: null,
    images: null,
    minify: null,
    minify_enabled: false,
    pending: { analyze: false, optimize: false, loadtest: false, minify: false },
    failed: { analyze: false, optimize: false, loadtest: false, minify: false },
    ...patch,
  }
}

const plan: MinifyPlan = {
  generation: 3,
  enabled: false,
  files: [
    { path: '/index.html', before: 4096, after: 3000 },
    { path: '/js/app.js', before: 8192, after: 5000 },
    { path: '/js/pinned.js', before: 2048, after: 2048, reason: 'integrity' },
  ],
  before: 12288,
  after: 8000,
}

const resultOn: MinifyResult = {
  generation: 4,
  enabled: true,
  files: 1,
  skipped: { chosen: 1, integrity: 1 },
  before_bytes: 6144,
  after_bytes: 4096,
}

let calls: { method: string; path: string; body?: string }[]
let state: SitePerformance
let planValue: MinifyPlan
let minifySteps: MinifyStep[]
let planError = false

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  state = perf()
  planValue = plan
  minifySteps = []
  planError = false
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname, body: init?.body ? String(init.body) : undefined })
      const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
      if (method === 'GET' && url.pathname === '/api/sites/s_1/performance') return json(state)
      if (method === 'GET' && url.pathname === '/api/sites/s_1/minify/plan') {
        if (planError) return json({ error: { code: 'internal' } }, 500)
        return json(planValue)
      }
      if (method === 'PUT' && url.pathname === '/api/sites/s_1/minify') {
        state = perf({ pending: { analyze: false, optimize: false, loadtest: false, minify: true }, minify_enabled: state.minify_enabled })
        return json({ status: 'queued' }, 202)
      }
      if (method === 'GET' && url.pathname === '/api/sites/s_1/minify/progress') {
        const after = Number(url.searchParams.get('after'))
        return json({ steps: minifySteps.slice(after), next: minifySteps.length, running: true })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderSheet() {
  render(
    <MemoryRouter>
      <I18nProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <SheetStackProvider>
            <PerformanceSheet site={site} open onClose={() => undefined} />
          </SheetStackProvider>
        </QueryClientProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

async function openMinify() {
  fireEvent.click(await screen.findByRole('button', { name: /^Minify code/ }))
  return within(await screen.findByRole('dialog', { name: 'Minify code' }))
}

it('shows the plan first, leaves files out and reports honest Brotli savings after the job', async () => {
  renderSheet()
  const s = await openMinify()
  expect(await s.findByText('2 of 2 files will be minified')).toBeInTheDocument()
  expect(s.getByText('Visitors download 12 kB → 7.8 kB.')).toBeInTheDocument()
  expect(s.getByRole('checkbox', { name: /pinned\.js/ })).toBeDisabled()
  expect(s.getByText('Named in a page with an integrity checksum')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'PUT')).toBe(false)
  fireEvent.click(s.getByRole('checkbox', { name: /index\.html/ }))
  expect(s.getByText('1 of 2 files will be minified')).toBeInTheDocument()
  expect(s.queryByText(/^Visitors download/)).toBeNull()
  minifySteps = [
    { kind: 'scan', count: 3, done: 0, total: 0 },
    { kind: 'minify', path: '/js/app.js', before: 8192, after: 5000, done: 2, total: 3 },
    { kind: 'skip', path: '/index.html', reason: 'chosen', done: 2, total: 3 },
    { kind: 'done', done: 3, total: 3 },
  ]
  fireEvent.click(s.getByRole('button', { name: 'Minify 1 file' }))
  await waitFor(() =>
    expect(JSON.parse(calls.find((c) => c.method === 'PUT')?.body ?? '{}')).toEqual({ generation: 3, enabled: true, keep_files: ['/index.html'] }),
  )
  const log = await s.findByRole('log', { name: 'Progress' })
  await waitFor(() => expect(log).toHaveTextContent('3 code files found'))
  expect(log).toHaveTextContent('/js/app.js')
  expect(log).toHaveTextContent('You left it out')
  expect(log).toHaveTextContent('Done.')
  state = perf({ minify_enabled: true, minify: { finished_at: 1_766_000_000_000, result: resultOn } })
  expect(await s.findByText('1 file minified; visitors download 2 kB less after Brotli.', undefined, { timeout: 4000 })).toBeInTheDocument()
  expect(s.getByRole('region', { name: 'Size after Brotli 11' })).toHaveTextContent('Download before')
  expect(s.getByText('Download before')).toBeInTheDocument()
  expect(s.getByText('Download after')).toBeInTheDocument()
  expect(s.getByRole('region', { name: 'Left as they are' })).toHaveTextContent('You left it out1')
  expect(s.getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
  expect(s.getByRole('button', { name: 'Done' })).toBeInTheDocument()
})

it('turns an already-on site off with the Turn off option', async () => {
  state = perf({ minify_enabled: true, minify: { finished_at: 1, result: { ...resultOn, generation: 2 } } })
  planValue = { ...plan, generation: 3, enabled: true }
  renderSheet()
  const s = await openMinify()
  expect(await s.findByText('Minification is on for this site. Original files stay unchanged; visitors get smaller copies.')).toBeInTheDocument()
  fireEvent.click(s.getByRole('button', { name: 'Turn off' }))
  await waitFor(() =>
    expect(JSON.parse(calls.find((c) => c.method === 'PUT')?.body ?? '{}')).toEqual({ generation: 3, enabled: false, keep_files: [] }),
  )
  await waitFor(() => expect(screen.getByRole('dialog', { name: 'Minify code' })).toHaveTextContent('Turning minification off…'))
  state = perf({ minify_enabled: false, minify: { finished_at: 2, result: { ...resultOn, generation: 4, enabled: false, files: 0, skipped: {}, before_bytes: 0, after_bytes: 0 } } })
  expect(await s.findByText('Minification is off. Original files are served again.', undefined, { timeout: 4000 })).toBeInTheDocument()
})

it('says so when no file gets smaller after Brotli', async () => {
  state = perf({ minify_enabled: true, minify: { finished_at: 1, result: { ...resultOn, generation: 3, files: 0, skipped: { not_smaller: 2 }, before_bytes: 0, after_bytes: 0 } } })
  renderSheet()
  const s = await openMinify()
  expect(await s.findByText('No file gets smaller after Brotli. Minification is on for later uploads.')).toBeInTheDocument()
  expect(s.getByRole('region', { name: 'Left as they are' })).toHaveTextContent('Already small enough2')
})

it('shows the error and lets the person retry when the plan read before turning off fails', async () => {
  state = perf({ minify_enabled: true, minify: { finished_at: 1, result: { ...resultOn, generation: 2 } } })
  planValue = { ...plan, generation: 3, enabled: true }
  renderSheet()
  const s = await openMinify()
  expect(await s.findByText('Minification is on for this site. Original files stay unchanged; visitors get smaller copies.')).toBeInTheDocument()
  planError = true
  fireEvent.click(s.getByRole('button', { name: 'Turn off' }))
  expect(await s.findByRole('alert')).toHaveTextContent('Something went wrong on the server.')
  expect(calls.some((c) => c.method === 'PUT')).toBe(false)
  planError = false
  fireEvent.click(s.getByRole('button', { name: 'Turn off' }))
  await waitFor(() =>
    expect(JSON.parse(calls.find((c) => c.method === 'PUT')?.body ?? '{}')).toEqual({ generation: 3, enabled: false, keep_files: [] }),
  )
  await waitFor(() => expect(s.queryByRole('alert')).toBeNull())
})
