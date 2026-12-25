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

function renderSetup(site: Site, dnsUpdated = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <I18nProvider>
      <QueryClientProvider client={client}>
        <ToastProvider>
          <TooltipProvider delayDuration={300}>
            <DomainSetup site={site} dnsUpdated={dnsUpdated} />
          </TooltipProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

function stubDomainFetch(site: Site, cloudflare: unknown = { configured: false, domains: [] }) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/system') return Promise.resolve(json({ version: 'test', proxy: 'none', public_ips: ['192.0.2.10'], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 }))
      if (path === '/api/cloudflare/accounts') return Promise.resolve(json({ accounts: [] }))
      if (path === '/api/sites/s_1/cloudflare') return Promise.resolve(json(cloudflare))
      if (path === '/api/sites/s_1/domains/check' && method === 'POST') return Promise.resolve(json({ site }))
      if (path === '/api/sites/s_1' && method === 'GET') return Promise.resolve(json({ site }))
      return Promise.resolve(json({}))
    }),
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

it('shows a correct Cloudflare record that is still propagating in yellow with its time', async () => {
  const fiveMinAgo = Date.now() - 5 * 60_000
  const site = siteWith('propagating', fiveMinAgo)
  stubDomainFetch(site, {
    configured: true,
    auto_purge: false,
    domains: [{ domain: 'alpha.example.com', zone_found: true, proxied: true, record_updated_at: fiveMinAgo, ssl_mode: 'full', warnings: [] }],
    missing_permissions: [],
    account_problems: [],
    certificate_available: false,
  })
  renderSetup(site)
  const dns = await screen.findByRole('button', { name: /^DNS: DNS is propagating: Cloudflare has the correct records and public DNS is still catching up \(5m\)\./ })
  expect(dns).toHaveAttribute('data-kind', 'warn')
  expect(screen.getByText(/Cloudflare has the correct records and public DNS is still catching up \(5m\)/)).toBeInTheDocument()
})

it('never shows the green DNS updated note beside a red DNS cross', async () => {
  const bad = siteWith('nxdomain', 10)
  stubDomainFetch(bad)
  renderSetup(bad, true)
  expect(screen.queryByText(/DNS was updated at Cloudflare\./)).toBeNull()
  const dns = await screen.findByRole('button', { name: 'DNS: The domain has no DNS records yet.' })
  expect(dns).toHaveAttribute('data-kind', 'bad')
})

it('does not show the green DNS updated note beside a yellow propagating state', async () => {
  const site = siteWith('propagating', Date.now() - 30_000)
  stubDomainFetch(site)
  renderSetup(site, true)
  expect(await screen.findByRole('button', { name: /^DNS: DNS is propagating/ })).toHaveAttribute('data-kind', 'warn')
  expect(screen.queryByText(/DNS was updated at Cloudflare\./)).toBeNull()
})

it('uses the panel first-seen time when Cloudflare has no modified time', async () => {
  const fiveMinAgo = Date.now() - 5 * 60_000
  const site = siteWith('propagating', Date.now())
  site.domains[0]!.dns_propagating_since = fiveMinAgo
  stubDomainFetch(site)
  renderSetup(site)
  const dns = await screen.findByRole('button', { name: /^DNS: DNS is propagating: Cloudflare has the correct records and public DNS is still catching up \(5m\)\./ })
  expect(dns).toHaveAttribute('data-kind', 'warn')
})

it('changes the propagating message after an hour of stale public DNS', async () => {
  const site = siteWith('propagating_stale', Date.now() - 2 * 60 * 60_000)
  stubDomainFetch(site)
  renderSetup(site)
  const dns = await screen.findByRole('button', { name: /^DNS: Cloudflare has the correct records, but public DNS has differed for over an hour/ })
  expect(dns).toHaveAttribute('data-kind', 'warn')
  expect(screen.getByText(/Check the domain's nameserver records\./)).toBeInTheDocument()
})

it('shows the green DNS updated note once the domain is connected', async () => {
  const site = siteWith('ok', Date.now())
  stubDomainFetch(site)
  renderSetup(site, true)
  expect(await screen.findByText(/DNS was updated at Cloudflare\./)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /^DNS: DNS is propagating/ })).toBeNull()
  expect(screen.queryByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toBeNull()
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
  renderSetup(site, true)
  expect(await screen.findByText(/Cloudflare refused the TLS handshake for alpha\.example\.com\./)).toBeInTheDocument()
  expect(screen.getByText(/Cloudflare's free certificate covers one level below example\.com\.tr only/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Request again' })).toBeNull()
  expect(screen.queryByText(/DNS was updated at Cloudflare\./)).toBeNull()
})

it('shows the record for every address, the forwarding www included', async () => {
  const base = siteWith('nxdomain', 20)
  const apex = { ...base.domains[0]!, name: 'example.com', display: 'example.com' }
  const site: Site = { ...base, domains: [{ ...apex, name: 'www.example.com', display: 'www.example.com', primary: false, redirect: true }, apex] }
  stubDomainFetch(site)
  renderSetup(site)
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'DNS: The domain has no DNS records yet.' })).toHaveLength(2))
  const names = screen.getAllByText(/^(www\.)?example\.com$/).map((el) => el.textContent)
  expect(names.slice(0, 2)).toEqual(['example.com', 'www.example.com'])
})
