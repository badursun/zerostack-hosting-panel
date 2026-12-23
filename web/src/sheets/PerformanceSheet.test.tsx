import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, useLocation } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { ImagesPlan, ImageStep, ImagesResult, PerformanceAnalysis, PerformanceOptimization, Site, SitePerformance } from '@/api/types'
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
  kinds: [
    { kind: 'images', files: 9, bytes: 4096, transfer: 4096 },
    { kind: 'pages', files: 2, bytes: 2048, transfer: 1024 },
  ],
  heaviest_pages: [{ path: '/index.html', files: 8, transfer: 4096 }],
  unnamed_files: [{ path: '/old.psd', size: 10 }],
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

const images: ImagesResult = {
  generation: 5,
  used: 3,
  converted: 2,
  skipped: { not_smaller: 1 },
  before_bytes: 3 * 1024 * 1024,
  after_bytes: 1024 * 1024,
  references: 6,
  files: 2,
  images: [],
  pages: [{ path: '/index.html', before: 3 * 1024 * 1024, after: 1024 * 1024 }],
}

function perf(patch: Partial<SitePerformance> = {}): SitePerformance {
  return {
    analysis: { analyzed_at: 1_766_000_000_000, result: analysis },
    optimization: null,
    images: { finished_at: 1, result: images },
    loadtest: null,
    pending: { analyze: false, optimize: false, loadtest: false },
    ...patch,
  }
}

let calls: { method: string; path: string; body?: string }[]
let state: SitePerformance
let holdOptimize: boolean
let imageSteps: ImageStep[]
let releaseOptimize: (() => void) | null
let holdAnalyze: boolean
let releaseAnalyze: (() => void) | null

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  state = perf()
  holdOptimize = false
  imageSteps = []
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
      if (url.pathname === '/api/sites/s_1/images/plan') {
        const plan: ImagesPlan = {
          generation: 7,
          images: [
            { path: '/img/a.jpg', size: 2048, files: ['/index.html', '/app.js'] },
            { path: '/img/b.png', size: 1024, files: ['/app.js'] },
            { path: '/img/c.jpg', size: 1024, files: ['/pinned.js'], reason: 'pinned' },
          ],
          files: [
            { path: '/app.js', images: ['/img/a.jpg', '/img/b.png'] },
            { path: '/index.html', images: ['/img/a.jpg'] },
          ],
          unused: [{ path: '/img/new.jpg', size: 2048, reason: 'unused' }],
          unused_total: 1,
        }
        return new Response(JSON.stringify(plan), { headers: { 'Content-Type': 'application/json' } })
      }
      if (url.pathname === '/api/sites/s_1/images') {
        state = perf({ images: null, pending: { analyze: false, optimize: false, loadtest: false, images: true } })
        return new Response(JSON.stringify({ status: 'queued' }), { status: 202, headers: { 'Content-Type': 'application/json' } })
      }
      if (url.pathname === '/api/sites/s_1/images/progress') {
        const after = Number(url.searchParams.get('after'))
        return new Response(JSON.stringify({ steps: imageSteps.slice(after), next: imageSteps.length, running: true }), { headers: { 'Content-Type': 'application/json' } })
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

function Where() {
  return <output aria-label="where">{useLocation().search}</output>
}

function renderSheet() {
  render(
    <MemoryRouter>
      <I18nProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <SheetStackProvider>
            <PerformanceSheet site={site} open onClose={() => undefined} />
          </SheetStackProvider>
          <Where />
        </QueryClientProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const tool = async (name: RegExp, title: string) => {
  fireEvent.click(await screen.findByRole('button', { name }))
  return within(await screen.findByRole('dialog', { name: title }))
}

it('offers the tools with their state and marks the next one', async () => {
  state = perf({ analysis: null })
  renderSheet()
  expect(await screen.findByRole('button', { name: /^Analyze.*Next step/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /^Optimize/ })).not.toHaveTextContent('Next step')
})

it('sorts the findings by how much they matter and opens one with its advice and files', async () => {
  renderSheet()
  const s = await tool(/^Analyze.*6 problems/, 'Analyze')
  const size = within(s.getByRole('region', { name: 'Download size' }))
  expect(size.getByText(formatBytes('en', 5 * 1024 * 1024))).toBeInTheDocument()
  expect(size.getByText(formatBytes('en', 1024 * 1024))).toBeInTheDocument()
  const names = (region: string) => within(s.getByRole('region', { name: region })).getAllByRole('button').map((b) => b.textContent)
  expect(names('Broken')).toHaveLength(3)
  expect(names('Could be better')).toHaveLength(3)
  expect(names('Good to know')).toHaveLength(4)
  expect(s.getByRole('region', { name: 'File map' })).toHaveTextContent('Pictures 9')
  expect(s.getByRole('region', { name: 'Heaviest pages' })).toHaveTextContent('/index.html8 files')
  expect(screen.queryByText(/derivative|fingerprint/i)).toBeNull()

  const large = await tool(/^Large files \(over 1 MB\)55 files/, 'Large files (over 1 MB)')
  expect(large.getByText('Compress, split or move them elsewhere.')).toBeInTheDocument()
  expect(large.getByText('/big-1.txt')).toBeInTheDocument()
  expect(large.queryByText('/big-51.txt')).toBeNull()
  fireEvent.click(large.getByRole('button', { name: 'Next' }))
  expect(large.getByText('/big-51.txt')).toBeInTheDocument()
  expect(large.getByText('Page 2 of 2')).toBeInTheDocument()
  fireEvent.click(large.getByRole('button', { name: 'Open files' }))
  expect(screen.getByLabelText('where')).toHaveTextContent('?panel=files')
})

it('says what the analysis does, runs it and shows the result', async () => {
  state = perf({ analysis: null })
  holdAnalyze = true
  renderSheet()
  const s = await tool(/^Analyze/, 'Analyze')
  expect(s.getByText('Only reads, changes nothing')).toBeInTheDocument()
  fireEvent.click(s.getByRole('button', { name: 'Analyze' }))
  expect(await s.findByText("Measuring the site's files…")).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/analyze')).toBe(true)
  await act(async () => releaseAnalyze?.())
  expect(await s.findByRole('region', { name: 'Download size' })).toBeInTheDocument()
  // From here it goes on to the next tool.
  fireEvent.click(s.getByRole('button', { name: 'Next: Optimize' }))
  expect(await screen.findByRole('dialog', { name: 'Optimize' })).toBeInTheDocument()
})

it('shows when the analysis stopped at the reference scan limit', async () => {
  state = perf({ analysis: { analyzed_at: 1_766_000_000_000, result: { ...analysis, references_scanned: 1000, reference_scan_limited: true } } })
  renderSheet()
  const s = await tool(/^Analyze/, 'Analyze')
  expect(await s.findByText('The reference scan limit was reached; 1000 references were checked. Some findings may be missing.')).toBeInTheDocument()
})

it('says when the analysis is quarantined after crashes', async () => {
  state = perf({ failed: { analyze: true, optimize: false, loadtest: false }, quarantined: { analyze: true } })
  renderSheet()
  const s = await tool(/^Analyze/, 'Analyze')
  expect(await s.findByText("This site's analysis crashed the panel and is quarantined. Publish new content or run the analysis manually to try again.")).toBeInTheDocument()
})

it('optimizes in three steps', async () => {
  holdOptimize = true
  renderSheet()
  const s = await tool(/^Optimize.*Next step/, 'Optimize')
  const step = () => s.getAllByRole('listitem').find((l) => l.getAttribute('aria-current') === 'step')?.textContent
  expect(step()).toContain('What happens')
  expect(s.getByText('Original files stay exactly as they are')).toBeInTheDocument()
  fireEvent.click(s.getByRole('button', { name: 'Start optimizing' }))
  expect(await s.findByText('Optimizing files…')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/optimize')).toBe(true)
  await act(async () => releaseOptimize?.())
  expect(await s.findByText(`Visitors download ${formatBytes('en', 1024 * 1024)} less.`)).toBeInTheDocument()
  expect(step()).toContain('Result')
  expect(s.getByText(/Release 4 · 60 files/)).toBeInTheDocument()
  fireEvent.click(s.getByRole('button', { name: 'Optimize again' }))
  expect(step()).toContain('What happens')
})

it('does not show an older result as the answer of a run that failed', async () => {
  state = { ...perf({ optimization: { optimized_at: 1, result: optimization } }), failed: { analyze: false, optimize: true, loadtest: false } }
  renderSheet()
  const s = await tool(/^Optimize.*Failed/, 'Optimize')
  expect(s.getByRole('alert')).toBeInTheDocument()
  expect(s.queryByText(/less\.$/)).toBeNull()
})

it('opens the load test', async () => {
  renderSheet()
  await tool(/^Load test/, 'Load test')
})

it('converts images with the progress line by line and shows what it brought', async () => {
  state = perf({ images: null })
  imageSteps = [
    { kind: 'scan', count: 2, done: 0, total: 3 },
    { kind: 'convert', path: '/img/a.jpg', to: '/img/a.webp', before: 2 * 1024 * 1024, after: 512 * 1024, done: 1, total: 3 },
  ]
  renderSheet()
  const s = await tool(/^Images to WebP.*Next step/, 'Images to WebP')
  // First what would change; leaving a file out also leaves out what only it names.
  expect(await s.findByText('2 pictures become WebP · names change in 2 files')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST')).toBe(false)
  expect(s.getByRole('checkbox', { name: /c\.jpg/ })).toBeDisabled()
  fireEvent.click(s.getByRole('checkbox', { name: /app\.js/ }))
  expect(s.getByText('1 picture becomes WebP · names change in 1 file')).toBeInTheDocument()
  fireEvent.click(s.getByRole('button', { name: 'Convert 1 picture' }))
  await waitFor(() => expect(JSON.parse(calls.find((c) => c.method === 'POST')?.body ?? '{}')).toEqual({ generation: 7, keep_images: [], keep_files: ['/app.js'] }))
  const log = await s.findByRole('log', { name: 'Progress' })
  await waitFor(() => expect(log).toHaveTextContent('3 pictures found in 2 files'))
  expect(log).toHaveTextContent('/img/a.jpg → a.webp')
  expect(log).toHaveTextContent('−75%')
  expect(s.getByText('1 of 3')).toBeInTheDocument()
  imageSteps = [...imageSteps, { kind: 'skip', path: '/img/b.png', reason: 'animated', before: 9, done: 2, total: 3 }]
  expect(await s.findByText('2 of 3')).toBeInTheDocument()
  expect(log.children).toHaveLength(3)
  expect(log).toHaveTextContent('Animated')
  state = perf()
  expect(await s.findByText(`2 pictures converted, ${formatBytes('en', 2 * 1024 * 1024)} less to download.`)).toBeInTheDocument()
  expect(s.getByRole('region', { name: 'Pictures per page' })).toHaveTextContent('/index.html')
  expect(s.getByRole('region', { name: 'Left as they are' })).toHaveTextContent('Already small enough1')
})

it('shows the plan and not an old result when the site changed since, with the pictures no page uses', async () => {
  state = perf({ images: { finished_at: 1, result: { ...images, generation: 2, used: 0, converted: 0 } } })
  renderSheet()
  const s = await tool(/^Images to WebP/, 'Images to WebP')
  const unused = await s.findByRole('region', { name: 'Not used in the pages' })
  expect(unused).toHaveTextContent('/img/new.jpg')
  expect(unused).toHaveTextContent('No page names it')
  expect(s.queryByText(/Nothing was changed/)).not.toBeInTheDocument()
})
