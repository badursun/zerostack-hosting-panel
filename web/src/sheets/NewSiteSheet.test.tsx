import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useDashboard, useSiteHealth } from '@/api/hooks'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { NewSiteSheet } from './NewSiteSheet'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

/** Shows the numbers the start page and the health strip draw, to see that they refresh at once. */
function Probe() {
  const dashboard = useDashboard()
  const health = useSiteHealth()
  return (
    <>
      <output data-testid="dashboard-sites">{dashboard.data?.sites.total ?? 'loading'}</output>
      <output data-testid="health-sites">{health.data?.summary.total ?? 'loading'}</output>
    </>
  )
}

type UploadEvent = { lengthComputable: boolean; loaded: number; total: number }

class FakeUploadXHR {
  static instances: FakeUploadXHR[] = []
  upload = {
    onprogress: null as ((e: UploadEvent) => void) | null,
    onload: null as (() => void) | null,
  }
  onerror: (() => void) | null = null
  onabort: (() => void) | null = null
  onload: (() => void) | null = null
  withCredentials = false
  status = 0
  responseText = ''
  headers: Record<string, string> = {}

  constructor() {
    FakeUploadXHR.instances.push(this)
  }

  open() {}
  setRequestHeader(name: string, value: string) {
    this.headers[name] = value
  }
  send() {}
  abort() {
    this.onabort?.()
  }
}

let created = false
let progressPaths: string[] = []
let progressResponses: { done: number; total: number; running: boolean }[] = []
let abortSites: (typeof site)[] = []
let requestOrder: string[] | null = null
let progressGate: Promise<void> | null = null
let createGate: Promise<Response> | null = null
let twinGate: Promise<void> | null = null
let createRequests: { path: string; headers: Record<string, string>; body?: Record<string, unknown> }[] = []
const site = {
  id: 's_1', name: 'Alpha', state: 'active', opens_on: '2026-12-19', expires_on: '2027-12-19',
  renewal: 'ok', days_left: 365, generation: 1, created_at: 1, updated_at: 1, owner_email: '', owner_notice: false,
  domains: [{ name: 'alpha.example.com', display: 'alpha.example.com', primary: true, redirect: false, proxy_state: 'applied', tls_state: 'pending' }],
}

function renderSheet(onClose = vi.fn()) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <NewSiteSheet open onClose={onClose} />
              </TooltipProvider>
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  return onClose
}

/** Holds the next progress answer so the test can assert the state before the site lookup
 * without racing the app's poll timer when timers run late under load. */
function holdProgress() {
  let release!: () => void
  progressGate = new Promise<void>((resolve) => {
    release = resolve
  })
  return release
}

function fillZip(name: string, domain: string) {
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: name } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: domain } })
  const input = document.getElementById('site-zip') as HTMLInputElement
  Object.defineProperty(input, 'files', { value: [new File(['zip'], 'site.zip', { type: 'application/zip' })], configurable: true })
  fireEvent.change(input)
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  created = false
  progressPaths = []
  progressResponses = []
  abortSites = []
  requestOrder = null
  progressGate = null
  createGate = null
  createRequests = []
  twinGate = null
  FakeUploadXHR.instances = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/sites' && method === 'GET') {
        if (requestOrder) {
          requestOrder.push('sites')
          return json({ sites: abortSites })
        }
        return json({ sites: created ? [site] : [] })
      }
      if (path === '/api/system') return json({ version: 'test', proxy: 'none', public_ips: [], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 })
      if (path === '/api/git/accounts') return json({ accounts: [] })
      if (path === '/api/cloudflare/accounts') return json({ accounts: [] })
      if (path.startsWith('/api/progress/')) {
        progressPaths.push(path)
        requestOrder?.push('progress')
        const next = progressResponses.shift()
        if (progressGate) await progressGate
        return json(next ?? { done: 2, total: 4, running: true })
      }
      if (path === '/api/dashboard') {
        const total = created ? 1 : 0
        return json({ sites: { total, active: total, due_soon: 0, expired: 0 }, events: [], traffic: { requests: 0, bytes: 0, errors: 0, series: [] }, server: { disk_used: 0, disk_total: 0 }, ending: [] })
      }
      if (path === '/api/health/sites') {
        const total = created ? 1 : 0
        return json({ summary: { total, fine: total, attention: 0, neutral: 0, red: 0, yellow: 0 }, sites: [], checking: false })
      }
      if ((path === '/api/sites/from-url' || path === '/api/sites/from-git') && method === 'POST') {
        const headers = Object.fromEntries(new Headers(init?.headers as HeadersInit).entries())
        createRequests.push({ path, headers, body: JSON.parse(String(init?.body ?? '{}')) })
        if (createGate) {
          const gate = createGate
          return await new Promise<Response>((resolve, reject) => {
            if (init?.signal?.aborted) {
              reject(new DOMException('Aborted', 'AbortError'))
              return
            }
            init?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true })
            gate.then(resolve, reject)
          })
        }
        created = true
        return json({ site, report: { files: 1, bytes: 10, skipped: {}, skipped_total: 0 } })
      }
      if (path === '/api/sites/s_1/domains/check') return json({ site })
      if (path.startsWith('/api/domains/twin?')) {
        if (twinGate) await twinGate
        const d = new URL(path, 'http://x').searchParams.get('domain') ?? ''
        const twin = d === 'example.com' ? 'www.example.com' : ''
        return json({ domain: d, twin, twin_display: twin, twin_free: !!twin })
      }
      return json({ error: { code: 'request.not_found' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

it('refreshes the start page and site health at once after creating a site', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <Probe />
                <NewSiteSheet open onClose={vi.fn()} />
              </TooltipProvider>
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('dashboard-sites')).toHaveTextContent('0'))
  await waitFor(() => expect(screen.getByTestId('health-sites')).toHaveTextContent('0'))
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Alpha' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'alpha.example.com' } })
  fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
  fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(screen.getByTestId('dashboard-sites')).toHaveTextContent('1'))
  await waitFor(() => expect(screen.getByTestId('health-sites')).toHaveTextContent('1'))
})

it('sends an upload progress id and shows the server file count while a ZIP is published', async () => {
  vi.stubGlobal('XMLHttpRequest', FakeUploadXHR)
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <NewSiteSheet open onClose={vi.fn()} />
              </TooltipProvider>
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Zip' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'alpha.example.com' } })
  const input = document.getElementById('site-zip') as HTMLInputElement
  Object.defineProperty(input, 'files', { value: [new File(['zip'], 'site.zip', { type: 'application/zip' })], configurable: true })
  fireEvent.change(input)
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(FakeUploadXHR.instances).toHaveLength(1))
  const xhr = FakeUploadXHR.instances[0]!
  const progressId = xhr.headers['X-Progress-Id'] ?? ''
  expect(progressId).toMatch(/^[A-Za-z0-9_-]{1,64}$/)
  expect(xhr.headers['X-CSRF-Token']).toBeDefined()

  act(() => xhr.upload.onload?.())
  expect(await screen.findByText('Checking and publishing…')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByText('2 of 4 files')).toBeInTheDocument())
  expect(progressPaths).toEqual([`/api/progress/${progressId}`])
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '50')

  act(() => {
    xhr.status = 201
    xhr.responseText = JSON.stringify({ site: { ...site, name: 'Zip' }, report: { files: 1, bytes: 3, skipped: {}, skipped_total: 0 } })
    xhr.onload?.()
  })
  await waitFor(() => expect(screen.getByText('Zip is published.')).toBeInTheDocument())
})

it('waits for a late server commit after cancel and reports the created site', async () => {
  vi.stubGlobal('XMLHttpRequest', FakeUploadXHR)
  const late = { ...site, id: 's_late', name: 'Zip' }
  abortSites = [late]
  progressResponses = [
    { done: 1, total: 2, running: true },
    { done: 2, total: 2, running: false },
  ]
  const onClose = renderSheet()
  fillZip('Zip', 'alpha.example.com')
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(FakeUploadXHR.instances).toHaveLength(1))
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  const confirm = await screen.findByRole('alertdialog')
  expect(confirm).toHaveTextContent('The upload is still running. If you stop before publishing starts, the site will not be created. If publishing has already started, the site may still be created; the panel will tell you the result.')
  requestOrder = []
  const releaseProgress = holdProgress()
  fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel upload' }))

  await waitFor(() => expect(requestOrder).toContain('progress'))
  expect(requestOrder).not.toContain('sites')
  expect(within(confirm).getByRole('button', { name: 'Cancel upload' })).toBeDisabled()
  releaseProgress()

  await waitFor(() => expect(requestOrder).toContain('sites'))
  expect(requestOrder.indexOf('progress')).toBeLessThan(requestOrder.indexOf('sites'))
  expect(requestOrder.filter((x) => x === 'progress').length).toBeGreaterThanOrEqual(2)
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(await screen.findByText('Zip is published.')).toBeInTheDocument()
})

it('does not treat an older site with the same name as the one just created', async () => {
  vi.stubGlobal('XMLHttpRequest', FakeUploadXHR)
  const older = {
    ...site,
    id: 's_old',
    name: 'Zip',
    domains: [{ ...site.domains[0]!, name: 'older.example.com', display: 'older.example.com' }],
  }
  abortSites = [older]
  progressResponses = [{ done: 0, total: 1, running: false }]
  const onClose = renderSheet()
  fillZip('Zip', 'alpha.example.com')
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(FakeUploadXHR.instances).toHaveLength(1))
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  const confirm = await screen.findByRole('alertdialog')
  requestOrder = []
  fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel upload' }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(requestOrder).toContain('sites')
  expect(screen.queryByText('Zip is published.')).toBeNull()
})

async function testDeferredSourceCreate(kind: 'url' | 'git') {
  const late = { ...site, id: `s_late_${kind}`, name: 'Zip' }
  abortSites = [late]
  progressResponses = [
    { done: 1, total: 2, running: true },
    { done: 2, total: 2, running: false },
  ]
  createGate = new Promise<Response>(() => undefined)
  const onClose = renderSheet()
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Zip' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'alpha.example.com' } })
  if (kind === 'url') {
    fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
    fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
  } else {
    fireEvent.click(screen.getByRole('radio', { name: 'From Git' }))
    fireEvent.change(document.getElementById('git-repo')!, { target: { value: 'https://github.com/acme/site.git' } })
  }
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(createRequests).toHaveLength(1))
  expect(createRequests[0]!.path).toBe(kind === 'url' ? '/api/sites/from-url' : '/api/sites/from-git')
  expect(createRequests[0]!.headers['x-progress-id']).toMatch(/^[A-Za-z0-9_-]{1,64}$/)

  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  const confirm = await screen.findByRole('alertdialog')
  expect(confirm).toHaveTextContent('Download in progress')
  expect(confirm).toHaveTextContent('The download is still running. If you stop before publishing starts, the site will not be created. If publishing has already started, the site may still be created; the panel will tell you the result.')
  requestOrder = []
  const releaseProgress = holdProgress()
  fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel download' }))
  await waitFor(() => expect(requestOrder).toContain('progress'))
  expect(requestOrder).not.toContain('sites')
  expect(within(confirm).getByRole('button', { name: 'Cancel download' })).toBeDisabled()
  releaseProgress()
  await waitFor(() => expect(requestOrder).toContain('sites'))
  expect(requestOrder.indexOf('progress')).toBeLessThan(requestOrder.indexOf('sites'))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(await screen.findByText('Zip is published.')).toBeInTheDocument()
}

it('waits for a late URL create commit after cancel and reports the created site', async () => {
  await testDeferredSourceCreate('url')
})

it('waits for a late Git create commit after cancel and reports the created site', async () => {
  await testDeferredSourceCreate('git')
})

it('also answers www for an apex unless the switch is turned off', async () => {
  renderSheet()
  const create = async (alsoWww: boolean) => {
    fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Apex' } })
    fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'example.com' } })
    const box = await screen.findByRole('checkbox', { name: /Also answer www\.example\.com/ })
    expect(box).toBeChecked()
    if (!alsoWww) fireEvent.click(box)
    fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
    fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
    await waitFor(() => expect(createRequests).toHaveLength(1))
    return createRequests[0]!.body
  }
  expect(await create(true)).toMatchObject({ domain: 'example.com', www: true })
})

it('sends no www when the switch is off, and offers none for a subdomain', async () => {
  renderSheet()
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Sub' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'shop.example.com' } })
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([p]) => String(p).startsWith('/api/domains/twin?domain=shop.example.com'))).toBe(true))
  expect(screen.queryByRole('checkbox', { name: /Also answer/ })).toBeNull()

  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'example.com' } })
  fireEvent.click(await screen.findByRole('checkbox', { name: /Also answer www\.example\.com/ }))
  fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
  fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(createRequests).toHaveLength(1))
  expect(createRequests[0]!.body).toMatchObject({ domain: 'example.com', www: false })
})

it('asks for www even when Create comes before the twin lookup answers', async () => {
  twinGate = new Promise<void>(() => undefined) // never answers
  renderSheet()
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Quick' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'example.com' } })
  fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
  fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
  expect(screen.queryByRole('checkbox', { name: /Also answer/ })).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(createRequests).toHaveLength(1))
  expect(createRequests[0]!.body).toMatchObject({ domain: 'example.com', www: true })
})
