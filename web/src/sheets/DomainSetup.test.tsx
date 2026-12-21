import { act, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { Site } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { DomainSetup, dnsRetryDelayMs } from './DomainSetup'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

function siteWith(dnsState: string, checkedAt: number, proxyState = 'manual'): Site {
  return {
    id: 's_1',
    name: 'Alpha',
    state: 'active',
    opens_on: '2026-12-19',
    expires_on: '2027-12-19',
    renewal: 'ok',
    days_left: 365,
    generation: 1,
    domains: [
      {
        name: 'alpha.example.com',
        display: 'alpha.example.com',
        primary: true,
        redirect: false,
        proxy_state: proxyState,
        tls_state: 'not_checked',
        dns_state: dnsState,
        checked_at: checkedAt,
      },
    ],
    created_at: 1,
    updated_at: 1,
  }
}

function renderSetup(site: Site) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <I18nProvider>
      <QueryClientProvider client={client}>
        <ToastProvider>
          <TooltipProvider delayDuration={300}>
            <DomainSetup site={site} />
          </TooltipProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('keeps the check result when an older site read arrives afterwards', async () => {
  const created = siteWith('unknown', 0, 'pending')
  let finishRead: (response: Response) => void = () => undefined
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/system') return Promise.resolve(json({ version: 'test', proxy: 'none', public_ips: ['192.0.2.10'], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 }))
      if (path === '/api/cloudflare/accounts') return Promise.resolve(json({ accounts: [] }))
      if (path === '/api/sites/s_1/cloudflare') return Promise.resolve(json({ configured: false, domains: [] }))
      if (path === '/api/sites/s_1/domains/check' && method === 'POST') return Promise.resolve(json({ site: siteWith('nxdomain', 20) }))
      if (path === '/api/sites/s_1' && method === 'GET') return new Promise<Response>((resolve) => (finishRead = resolve))
      return Promise.resolve(json({}))
    }),
  )
  renderSetup(created)

  await waitFor(() => expect(screen.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeInTheDocument())
  await act(async () => {
    finishRead(json({ site: created }))
  })
  expect(screen.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'DNS: DNS has not been checked yet.' })).toBeNull()
})

it('says a failed DNS lookup will be retried and checks again by itself', async () => {
  vi.useFakeTimers()
  const created = siteWith('unknown', 0, 'pending')
  let checks = 0
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/system') return Promise.resolve(json({ version: 'test', proxy: 'none', public_ips: ['192.0.2.10'], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 }))
      if (path === '/api/cloudflare/accounts') return Promise.resolve(json({ accounts: [] }))
      if (path === '/api/sites/s_1/cloudflare') return Promise.resolve(json({ configured: false, domains: [] }))
      if (path === '/api/sites/s_1/domains/check' && method === 'POST') {
        checks += 1
        return Promise.resolve(json({ site: checks === 1 ? siteWith('error', 10) : siteWith('nxdomain', 20) }))
      }
      if (path === '/api/sites/s_1' && method === 'GET') return Promise.resolve(json({ site: created }))
      return Promise.resolve(json({}))
    }),
  )
  renderSetup(created)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(checks).toBe(1)
  expect(screen.getByRole('button', { name: 'DNS: DNS could not be checked right now. It will be checked again automatically.' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'DNS: DNS has not been checked yet.' })).toBeNull()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(dnsRetryDelayMs)
  })
  await act(async () => {
    await vi.runOnlyPendingTimersAsync()
  })
  expect(checks).toBe(2)
  expect(screen.getByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeInTheDocument()
})
