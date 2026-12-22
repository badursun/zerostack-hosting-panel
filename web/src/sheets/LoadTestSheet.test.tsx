import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { PerformanceLoadtest, PerformanceLoadtestResult, PerformanceStats, SitePerformance } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { formatMs, formatPercent, formatRps } from '@/lib/performance'
import { LoadTestSheet } from './LoadTestSheet'

function stats(patch: Partial<PerformanceStats> = {}): PerformanceStats {
  return {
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
  }
}

const result: PerformanceLoadtestResult = {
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

const done: PerformanceLoadtest = {
  state: 'done',
  preset: 'light',
  requests: 500,
  concurrency: 10,
  max_seconds: 30,
  queued_at: 1_766_000_000_000,
  started_at: 1_766_000_001_000,
  finished_at: 1_766_000_005_000,
  result,
}

const NOTE = 'These numbers measure this server on this machine, not real visitors across the internet.'

function perf(loadtest: PerformanceLoadtest | null = null): SitePerformance {
  return {
    analysis: null,
    optimization: null,
    loadtest,
    pending: { analyze: false, optimize: false, loadtest: false },
  }
}

let calls: { method: string; path: string; body?: string }[]
let state: SitePerformance
let holdPost: boolean
let releasePost: (() => void) | null
let postFailure: { status: number; code: string; params?: Record<string, string | number> } | null
let afterPost: SitePerformance

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  state = perf()
  holdPost = false
  releasePost = null
  postFailure = null
  afterPost = perf(done)
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname, body: init?.body ? String(init.body) : undefined })
      if (method === 'GET' && url.pathname === '/api/sites/s_1/performance') {
        return new Response(JSON.stringify(state), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/loadtest') {
        if (holdPost) {
          await new Promise<void>((resolve) => {
            releasePost = resolve
          })
        }
        if (postFailure) {
          const failure = postFailure
          postFailure = null
          return new Response(JSON.stringify({ error: { code: failure.code, params: failure.params } }), {
            status: failure.status,
            headers: { 'Content-Type': 'application/json' },
          })
        }
        state = afterPost
        return new Response(JSON.stringify({ status: 'queued' }), { status: 202, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderLoadTest() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <SheetStackProvider>
          <LoadTestSheet siteId="s_1" display="example.com" open onClose={() => undefined} />
        </SheetStackProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows three numbers first, the note, and the table under Details', async () => {
  state = perf(done)
  renderLoadTest()
  const sheet = await screen.findByRole('dialog', { name: 'Load test' })
  expect(await screen.findByText('Requests per second')).toBeInTheDocument()
  expect(screen.getByText('Answer time (95 of 100 are faster)')).toBeInTheDocument()
  expect(within(sheet).getAllByText('Error rate').length).toBeGreaterThan(0)
  expect(within(sheet).getAllByText(formatRps('en', 124.5)).length).toBeGreaterThan(0)
  expect(within(sheet).getAllByText(formatMs('en', 42.7)).length).toBeGreaterThan(0)
  expect(within(sheet).getAllByText(formatPercent('en', 0.02)).length).toBeGreaterThan(0)

  const details = within(sheet).getByText('Details').closest('details')!
  expect(details).not.toHaveAttribute('open')
  fireEvent.click(within(details).getByText('Details'))
  expect(details).toHaveAttribute('open')
  expect(within(sheet).getByRole('button', { name: 'Run another test' })).toBeInTheDocument()
  const table = within(details).getByRole('table', { name: 'Details' })
  expect(within(table).getByText('All requests')).toBeInTheDocument()
  expect(within(table).getByText('First pass (empty cache)')).toBeInTheDocument()
  expect(within(table).getByText('Normal pass')).toBeInTheDocument()
  expect(within(table).getByText('Repeat with cache check')).toBeInTheDocument()
  expect(within(details).getByText(/Server CPU time:/)).toBeInTheDocument()
  expect(within(details).getByText(/Server memory change:/)).toBeInTheDocument()
  expect(within(sheet).queryByText(/backend note/)).toBeNull()
})

it('offers only three presets, folds advanced fields, validates inline and applies overrides', async () => {
  holdPost = true
  renderLoadTest()
  await screen.findByRole('dialog', { name: 'Load test' })
  expect(await screen.findByRole('group', { name: 'Test size' })).toBeInTheDocument()
  expect(screen.getByText(NOTE)).toBeInTheDocument()
  expect(screen.getAllByRole('radio')).toHaveLength(3)
  expect(screen.getByRole('radio', { name: /Light/ })).toBeChecked()
  expect(screen.getByText('Advanced limits').closest('details')).not.toHaveAttribute('open')

  fireEvent.change(screen.getByLabelText('Requests'), { target: { value: '10001' } })
  fireEvent.click(screen.getByRole('button', { name: 'Run load test' }))
  expect(screen.getByText('Enter a whole number from 1 to 10000.')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST')).toBe(false)

  fireEvent.click(screen.getByRole('radio', { name: /Standard/ }))
  fireEvent.change(screen.getByLabelText('Requests'), { target: { value: '120' } })
  fireEvent.change(screen.getByLabelText('At the same time'), { target: { value: '8' } })
  fireEvent.change(screen.getByLabelText('Time limit (seconds)'), { target: { value: '10' } })
  fireEvent.click(screen.getByRole('button', { name: 'Run load test' }))
  expect(await screen.findByText('Starting…')).toBeInTheDocument()
  const post = calls.find((c) => c.method === 'POST')
  expect(post).toBeTruthy()
  expect(JSON.parse(post!.body!)).toEqual({ preset: 'standard', requests: 120, concurrency: 8, max_seconds: 10 })
  await act(async () => {
    releasePost?.()
  })
  expect(await screen.findByText('Requests per second')).toBeInTheDocument()
})

it('shows the server wait when another test was run too soon', async () => {
  postFailure = { status: 429, code: 'loadtest.too_soon', params: { retry_after: 15 } }
  renderLoadTest()
  await screen.findByRole('group', { name: 'Test size' })
  fireEvent.click(screen.getByRole('button', { name: 'Run load test' }))
  expect(await screen.findByText('Wait 15 seconds before running another test for this site.')).toBeInTheDocument()
  expect(screen.getByRole('group', { name: 'Test size' })).toBeInTheDocument()
})

it('shows a failed test with its reason and lets the user run another one', async () => {
  state = perf({ ...done, state: 'failed', result: undefined, error: 'loadtest.origin_unreachable' })
  renderLoadTest()
  await screen.findByRole('dialog', { name: 'Load test' })
  expect(await screen.findByText('The web server could not be reached. Try again shortly.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Run another test' }))
  expect(await screen.findByRole('group', { name: 'Test size' })).toBeInTheDocument()
})
