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

function proxiedSite(patch: Partial<Site['domains'][number]>): Site {
  return {
    ...siteWith('proxied', 20),
    domains: [
      {
        ...siteWith('proxied', 20, 'applied').domains[0]!,
        tls_state: 'ready',
        tls_edge_state: 'ready',
        tls_edge_zone: 'example.com.tr',
        ...patch,
      },
    ],
  }
}

function mockProxied(site: Site) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/system') return Promise.resolve(json({ version: 'test', proxy: 'none', public_ips: ['203.0.113.10'], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 }))
      if (path === '/api/cloudflare/accounts') return Promise.resolve(json({ accounts: [] }))
      if (path === '/api/sites/s_1/cloudflare') return Promise.resolve(json({ configured: false, domains: [] }))
      if (path === '/api/sites/s_1/domains/check' && method === 'POST') return Promise.resolve(json({ site }))
      if (path === '/api/sites/s_1' && method === 'GET') return Promise.resolve(json({ site }))
      return Promise.resolve(json({}))
    }),
  )
}

it('shows a proxied domain as ready through Cloudflare and notes when the origin certificate is not strict-ready', async () => {
  const site = proxiedSite({ tls_origin_state: 'mismatch', tls_expires_at: 1_900_000_000_000, tls_issuer: 'Cloudflare, Inc.' })
  mockProxied(site)
  renderSetup(site)
  expect(await screen.findByText('Ready through Cloudflare.')).toBeInTheDocument()
  expect(screen.getByText(/It works with Cloudflare SSL mode Full\. Full \(strict\) needs an origin certificate; do not use Flexible\./)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Request again' })).toBeNull()
})

it('shows a clear Cloudflare edge error with the one-level rule for a deep subdomain', async () => {
  const site = proxiedSite({ tls_state: 'error', tls_edge_state: 'error', tls_edge_error: 'handshake', tls_edge_deep: true, tls_edge_zone: 'example.com.tr' })
  mockProxied(site)
  renderSetup(site)
  expect(await screen.findByText(/Cloudflare refused the TLS handshake for alpha\.example\.com\./)).toBeInTheDocument()
  expect(screen.getByText(/Cloudflare's free certificate covers one level below example\.com\.tr only/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Request again' })).toBeNull()
})
