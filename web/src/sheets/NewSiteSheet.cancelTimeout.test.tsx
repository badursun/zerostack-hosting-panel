import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { NewSiteSheet } from './NewSiteSheet'

// Keep the real helper's logic but shorten the default settle timeout for this test.
vi.mock('@/api/upload', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/upload')>()
  return {
    ...actual,
    waitUploadSettled: (id: string, options?: { timeoutMs?: number; intervalMs?: number }) => {
      const timeoutMs = options?.timeoutMs ?? 60
      const intervalMs = options?.intervalMs ?? 20
      return actual.waitUploadSettled(id, { timeoutMs, intervalMs })
    },
  }
})

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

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

const lateSite = {
  id: 's_late',
  name: 'Zip',
  state: 'active',
  opens_on: '2026-12-21',
  expires_on: '2027-12-21',
  renewal: 'ok',
  days_left: 365,
  generation: 1,
  created_at: 1,
  updated_at: 1,
  owner_email: '',
  owner_notice: false,
  domains: [{ name: 'alpha.example.com', display: 'alpha.example.com', primary: true, redirect: false, proxy_state: 'applied', tls_state: 'pending' }],
}

let running = true
let siteFound = false
let trackAbort = false
let lookups: boolean[] = []

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  running = true
  siteFound = false
  trackAbort = false
  lookups = []
  FakeUploadXHR.instances = []
  vi.stubGlobal('XMLHttpRequest', FakeUploadXHR)
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/sites' && method === 'GET') {
        if (trackAbort) lookups.push(running)
        return json({ sites: trackAbort && siteFound ? [lateSite] : [] })
      }
      if (path === '/api/system') return json({ version: 'test', proxy: 'none', public_ips: [], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 })
      if (path === '/api/git/accounts') return json({ accounts: [] })
      if (path === '/api/cloudflare/accounts') return json({ accounts: [] })
      if (path.startsWith('/api/progress/')) return json({ done: 1, total: 2, running })
      return json({ error: { code: 'request.not_found' } })
    }),
  )
})

afterEach(() => {
  running = false
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function renderSheet() {
  const onClose = vi.fn()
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

function startZipCreateAndCancel() {
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Zip' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'alpha.example.com' } })
  const input = document.getElementById('site-zip') as HTMLInputElement
  Object.defineProperty(input, 'files', { value: [new File(['zip'], 'site.zip', { type: 'application/zip' })], configurable: true })
  fireEvent.change(input)
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  return waitFor(() => expect(FakeUploadXHR.instances).toHaveLength(1)).then(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    const confirm = await screen.findByRole('alertdialog')
    trackAbort = true
    fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel upload' }))
  })
}

it('says the result is unknown when the server commit outlasts the wait, then reports it when known', async () => {
  const onClose = renderSheet()
  await startZipCreateAndCancel()

  expect(await screen.findByText('The result is not clear yet. Check the sites list in a few seconds.')).toBeInTheDocument()
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(screen.queryByText('The site was not created.')).toBeNull()
  expect(lookups).toEqual([])

  running = false
  siteFound = true
  expect(await screen.findByText('Zip is published.', undefined, { timeout: 3000 })).toBeInTheDocument()
  expect(screen.queryByText('The site was not created.')).toBeNull()
  expect(lookups[0]).toBe(false)
})

it('reports that the site was not created once a late server commit settles without it', async () => {
  const onClose = renderSheet()
  await startZipCreateAndCancel()
  expect(await screen.findByText('The result is not clear yet. Check the sites list in a few seconds.')).toBeInTheDocument()
  await waitFor(() => expect(onClose).toHaveBeenCalled())

  running = false
  siteFound = false
  expect(await screen.findByText('The site was not created.', undefined, { timeout: 3000 })).toBeInTheDocument()
  expect(screen.queryByText('Zip is published.')).toBeNull()
  expect(lookups).toEqual([false])
})
