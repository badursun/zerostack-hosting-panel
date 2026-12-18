import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { PerformanceAnalysis, PerformanceOptimization, Site, SitePerformance } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { formatBytes } from '@/lib/format'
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
  domains: [
    { name: 'example.com', display: 'example.com', primary: true, redirect: false, proxy_state: 'ok', tls_state: 'ready' },
  ],
  created_at: 1,
  updated_at: 2,
}

const analysis: PerformanceAnalysis = {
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

const optimization: PerformanceOptimization = {
  generation: 4,
  files: 60,
  brotli_quality: 11,
  before_transfer_bytes: 4 * 1024 * 1024,
  after_transfer_bytes: 3 * 1024 * 1024,
  savings_bytes: 1024 * 1024,
  fingerprint: 'secret',
  derivatized_files: 40,
}

function perf(patch: Partial<SitePerformance> = {}): SitePerformance {
  return {
    analysis: { analyzed_at: 1_766_000_000_000, result: analysis },
    optimization: null,
    loadtest: null,
    pending: { analyze: false, optimize: false, loadtest: false },
    ...patch,
  }
}

let calls: { method: string; path: string; body?: string }[]
let state: SitePerformance
let holdOptimize: boolean
let releaseOptimize: (() => void) | null
let holdAnalyze: boolean
let releaseAnalyze: (() => void) | null

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  state = perf()
  holdOptimize = false
  releaseOptimize = null
  holdAnalyze = false
  releaseAnalyze = null
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname, body: init?.body ? String(init.body) : undefined })
      if (method === 'GET' && url.pathname === '/api/sites/s_1/performance') {
        return new Response(JSON.stringify(state), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/optimize') {
        if (holdOptimize) {
          await new Promise<void>((resolve) => {
            releaseOptimize = resolve
          })
        }
        state = perf({ optimization: { optimized_at: 1_766_000_100_000, result: optimization } })
        return new Response(JSON.stringify({ status: 'queued' }), { status: 202, headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/analyze') {
        if (holdAnalyze) {
          await new Promise<void>((resolve) => {
            releaseAnalyze = resolve
          })
        }
        state = perf()
        return new Response(JSON.stringify({ status: 'queued' }), { status: 202, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderSheet() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <SheetStackProvider>
          <PerformanceSheet site={site} open onClose={() => undefined} />
        </SheetStackProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the outcome first, combines findings with advice and paginates file lists', async () => {
  renderSheet()
  const sheet = await screen.findByRole('dialog', { name: 'Performance & optimization' })
  await expect(screen.findByText(/is downloaded instead of/)).resolves.toHaveTextContent(
    `${formatBytes('en', 1024 * 1024)} is downloaded instead of ${formatBytes('en', 5 * 1024 * 1024)} across 60 files.`,
  )
  expect(sheet).toHaveTextContent('12 files can be cached for a long time; 48 are checked each time.')
  expect(screen.queryByText(/derivative|fingerprint/i)).toBeNull()

  fireEvent.click(screen.getByRole('button', { name: /Files without a compressed copy/ }))
  expect(screen.getByText('/small.txt')).toBeInTheDocument()
  expect(screen.getByText(/less than 1 KB/)).toBeInTheDocument()

  const large = screen.getByRole('button', { name: /Large files \(over 1 MB\)/ })
  expect(large).toHaveTextContent('55 files')
  expect(large).toHaveTextContent('Compress, split or move them elsewhere.')
  fireEvent.click(large)
  expect(screen.getByText('/big-1.txt')).toBeInTheDocument()
  expect(screen.queryByText('/big-51.txt')).toBeNull()
  expect(screen.getByText('Page 1 of 2')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Next' }))
  expect(screen.getByText('/big-51.txt')).toBeInTheDocument()
  expect(screen.queryByText('/big-1.txt')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
  expect(screen.getByText('/big-1.txt')).toBeInTheDocument()
})

it('runs analysis from an empty state', async () => {
  state = perf({ analysis: null })
  holdAnalyze = true
  renderSheet()
  await screen.findByRole('dialog', { name: 'Performance & optimization' })
  expect(await screen.findByText(/No analysis yet/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Analyze' }))
  expect(await screen.findByText("Measuring the site's files…")).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/analyze')).toBe(true)
  await act(async () => {
    releaseAnalyze?.()
  })
  expect(await screen.findByText(/is downloaded instead of/)).toBeInTheDocument()
})

it('confirms Optimize, shows progress and then the measured saving', async () => {
  holdOptimize = true
  renderSheet()
  await screen.findByRole('dialog', { name: 'Performance & optimization' })
  await screen.findByText(/is downloaded instead of/)

  fireEvent.click(screen.getByRole('button', { name: 'Optimize' }))
  expect(screen.getByText('What will happen')).toBeInTheDocument()
  expect(screen.getByText(/Original files stay exactly as they are/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Start optimizing' }))
  expect(await screen.findByText('Optimizing files…')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/optimize')).toBe(true)
  await act(async () => {
    releaseOptimize?.()
  })
  expect(
    await screen.findByText(
      `Visitors download ${formatBytes('en', 3 * 1024 * 1024)} instead of ${formatBytes('en', 4 * 1024 * 1024)}; Optimize saved ${formatBytes('en', 1024 * 1024)}.`,
    ),
  ).toBeInTheDocument()
  expect(screen.getByText(/Release 4 · 60 files/)).toBeInTheDocument()
  expect(screen.queryByText(/fingerprint|derivative/i)).toBeNull()
})

it('lets the user open the load test sheet from the performance sheet', async () => {
  renderSheet()
  await screen.findByRole('dialog', { name: 'Performance & optimization' })
  await waitFor(() => expect(screen.getByRole('button', { name: 'Open load test' })).toBeInTheDocument())
  fireEvent.click(screen.getByRole('button', { name: 'Open load test' }))
  expect(await screen.findByRole('dialog', { name: 'Load test' })).toBeInTheDocument()
})
