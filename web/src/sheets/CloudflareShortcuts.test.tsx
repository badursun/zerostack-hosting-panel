import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { CloudflareProtection, CloudflarePurgeResult, CloudflareSiteStatus, Site } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { ToastProvider } from '@/ui/toast'
import { CloudflareShortcuts } from './CloudflareShortcuts'

const STATUS_TIME = 1_766_000_000_000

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
    {
      name: 'a.example.com',
      display: 'a.example.com',
      primary: true,
      redirect: false,
      proxy_state: 'ok',
      tls_state: 'ready',
      dns_state: 'nxdomain',
    },
  ],
  created_at: 1,
  updated_at: 2,
}

function protectionOf(patch: Partial<CloudflareProtection['attack']> = {}): CloudflareProtection {
  return {
    configured: true,
    optional_missing_permissions: [],
    attack: {
      available: true,
      reason: '',
      missing_permission: '',
      enabled: false,
      partial: false,
      effective: false,
      enabled_at: 0,
      zones: [],
      unmatched_domains: [],
      ...patch,
    },
    bot: {
      available: true,
      reason: '',
      missing_permission: '',
      zone_id: 'z1',
      zone_name: 'example.com',
      account_id: 'cf_1',
      account_label: 'Production',
      plan: 'free',
      enabled: false,
      enabled_externally: false,
      managed_by_us: false,
      enabled_at: 0,
      zone_sites: [],
      panel_affected: false,
      panel_host: 'panel.example.com',
    },
  }
}

function statusOf(patch: Partial<CloudflareSiteStatus> = {}): CloudflareSiteStatus {
  return {
    configured: true,
    auto_purge: false,
    domains: [
      {
        domain: 'a.example.com',
        zone_found: true,
        zone_id: 'z1',
        zone_name: 'example.com',
        account_label: 'Production',
        proxied: true,
        ssl_mode: 'strict',
        warnings: [],
      },
    ],
    missing_permissions: [],
    account_problems: [],
    last_purge: { at: STATUS_TIME, status: 'accepted' },
    certificate_available: false,
    ...patch,
  }
}

let status: CloudflareSiteStatus
let protection: CloudflareProtection
let publicIps: string[]
let purgeResult: CloudflarePurgeResult
let purgeCalls: { method: string; path: string; body?: string }[]
let holdPurge: boolean
let accounts: { id: string }[]
let releaseStatus: Promise<void>
let releasePurge: (() => void) | null
let previewCalls: number

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  status = statusOf()
  protection = protectionOf()
  publicIps = ['192.0.2.10']
  purgeResult = {
    zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: ['a.example.com'], accepted: true }],
    unmatched: ['other.example'],
    account_problems: [],
  }
  purgeCalls = []
  holdPurge = false
  accounts = [{ id: 'cf_1' }]
  releaseStatus = Promise.resolve()
  releasePurge = null
  previewCalls = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare') {
        await releaseStatus
        return new Response(JSON.stringify(status), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare/protection') {
        return new Response(JSON.stringify(protection), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'GET' && url.pathname === '/api/cloudflare/accounts') {
        return new Response(JSON.stringify({ accounts }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'GET' && url.pathname === '/api/system') {
        return new Response(JSON.stringify({ proxy: 'none', public_ips: publicIps }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/purge') {
        purgeCalls.push({ method, path: url.pathname, body: init?.body ? String(init.body) : undefined })
        if (holdPurge) {
          await new Promise<void>((resolve) => {
            releasePurge = resolve
          })
        }
        return new Response(JSON.stringify(purgeResult), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/domains/check') {
        return new Response(JSON.stringify({ site }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare/dns/preview') {
        previewCalls += 1
        return new Response(
          JSON.stringify({
            domain: 'a.example.com',
            zone: { id: 'z1', name: 'example.com', account_id: 'cf_1', account_label: 'Production' },
            current: [],
            desired: [{ type: 'A', name: 'a.example.com', content: '192.0.2.10', ttl: 1, proxied: false }],
            changes: [],
            has_changes: false,
            confirm: 'token',
          }),
          { headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderShortcuts() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>
        <ToastProvider>
          <SheetStackProvider>
            <CloudflareShortcuts site={site} />
          </SheetStackProvider>
        </ToastProvider>
        </TooltipProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

const light = (section: HTMLElement, name: RegExp) => within(section).getByRole('button', { name })

it('holds its place while Cloudflare is asked, then shows the result there', async () => {
  let answer = () => {}
  releaseStatus = new Promise((resolve) => (answer = resolve))
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  expect(section).toHaveAttribute('aria-busy', 'true')
  expect(within(section).queryByRole('button')).toBeNull()
  await act(async () => answer())
  expect(await within(section).findByRole('button', { name: 'Clear cache' })).toBeInTheDocument()
  expect(section).toHaveAttribute('aria-busy', 'false')
})

it('is not there without a Cloudflare account', async () => {
  accounts = []
  status = statusOf({ configured: false, domains: [] })
  renderShortcuts()
  await act(async () => new Promise((resolve) => setTimeout(resolve, 20)))
  expect(screen.queryByRole('region', { name: 'Cloudflare' })).toBeNull()
})

it('says so when the main domain is not in the account', async () => {
  status = statusOf({ domains: [{ domain: 'a.example.com', zone_found: false, proxied: null, ssl_mode: 'unknown', warnings: [] }] })
  renderShortcuts()
  expect(await screen.findByText('The address of this site is not in your Cloudflare account.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Clear cache' })).toBeNull()
})

it('shows DNS, proxy, SSL and cache as small signs; details open the Cloudflare sheet', async () => {
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  await within(section).findByRole('button', { name: 'Clear cache' })
  expect(light(section, /^DNS: The domain has no DNS records yet/)).toHaveAttribute('data-kind', 'bad')
  expect(light(section, /^Proxy: Proxied through Cloudflare/)).toHaveAttribute('data-kind', 'ok')
  expect(light(section, /^SSL: SSL: Full \(strict\)/)).toHaveAttribute('data-kind', 'ok')
  expect(light(section, /^Cache: Last purge/)).toHaveAccessibleName(`Cache: Last purge: ${formatDateTime('en', STATUS_TIME)}`)
  fireEvent.keyDown(screen.getByRole('button', { name: 'More Cloudflare actions' }), { key: 'Enter' })
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Cloudflare details' }))
  const dialog = await screen.findByRole('dialog', { name: 'Cloudflare' })
  expect(await within(dialog).findByText('Zone: example.com · Production')).toBeInTheDocument()
})

it('marks what is off or wrong', async () => {
  status = statusOf({ last_purge: undefined })
  status.domains[0] = { ...status.domains[0]!, proxied: false, ssl_mode: 'flexible' }
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  await within(section).findByRole('button', { name: 'Clear cache' })
  expect(light(section, /^Proxy:/)).toHaveAttribute('data-kind', 'off')
  expect(light(section, /^SSL:/)).toHaveAttribute('data-kind', 'bad')
  expect(light(section, /^Cache: Not cleared yet/)).toHaveAttribute('data-kind', 'off')
})

it('clears the cache in one click and reports it in a toast', async () => {
  holdPurge = true
  renderShortcuts()
  const button = await screen.findByRole('button', { name: 'Clear cache' })
  fireEvent.click(button)
  await waitFor(() => expect(button).toBeDisabled())
  await waitFor(() => expect(purgeCalls).toHaveLength(1))
  await act(async () => releasePurge?.())
  const done = await screen.findByRole('status')
  expect(done).toHaveTextContent('Cache cleared: a.example.com')
  expect(done).toHaveTextContent('No Cloudflare zone matched: other.example')
  expect(screen.getByRole('region', { name: 'Cloudflare' })).not.toContainElement(done)
})

it('reports what was not cleared as a problem', async () => {
  purgeResult = {
    zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: ['a.example.com'], accepted: false, error: 'cloudflare.token_invalid' }],
    unmatched: [],
    account_problems: [{ account_id: 'cf_bad', account_label: 'Broken', error: 'cloudflare.token_invalid' }],
  }
  renderShortcuts()
  fireEvent.click(await screen.findByRole('button', { name: 'Clear cache' }))
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('example.com')
  expect(alert).toHaveTextContent('Broken: Cloudflare refused the token.')
  expect(screen.queryByText(/Cache cleared/)).toBeNull()
})

it('highlights Fix DNS only when DNS does not point here and opens CloudflareDnsFix', async () => {
  renderShortcuts()
  const fix = await screen.findByRole('button', { name: 'Fix DNS' })
  await waitFor(() => expect(fix).toBeEnabled())
  expect(fix).toHaveAttribute('data-variant', 'default')
  fireEvent.click(fix)
  const dialog = await screen.findByRole('dialog', { name: 'Fix DNS in Cloudflare' })
  expect(await within(dialog).findByText('Cloudflare DNS records already match this server.')).toBeInTheDocument()
  expect(previewCalls).toBe(1)
})

it('keeps Fix DNS in the menu when DNS points here', async () => {
  site.domains[0]!.dns_state = 'ok'
  try {
    renderShortcuts()
    const more = await screen.findByRole('button', { name: 'More Cloudflare actions' })
    expect(screen.getByRole('button', { name: 'DNS: DNS points to this server.' })).toHaveAttribute('data-kind', 'ok')
    expect(screen.queryByRole('button', { name: 'Fix DNS' })).toBeNull()
    fireEvent.keyDown(more, { key: 'Enter' })
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Fix DNS' }))
    expect(await screen.findByRole('dialog', { name: 'Fix DNS in Cloudflare' })).toBeInTheDocument()
  } finally {
    site.domains[0]!.dns_state = 'nxdomain'
  }
})

it('says why DNS cannot be fixed when the server has no public IP', async () => {
  publicIps = []
  renderShortcuts()
  const fix = await screen.findByRole('button', { name: 'Fix DNS' })
  await waitFor(() => expect(fix).toBeEnabled())
  fireEvent.click(fix)
  expect(await screen.findByRole('alert')).toHaveTextContent('No public IP address is configured for this server')
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('shows a prominent attack indicator with how long it has been on', async () => {
  protection = protectionOf({ enabled: true, effective: true, enabled_at: Date.now() - (2 * 60 + 5) * 60_000 - 5000 })
  renderShortcuts()
  const badge = await screen.findByText('Under attack · 2h 5m')
  expect(badge).toHaveClass('[--dot:var(--status-bad)]')
})

it('shows a partial attack indicator in yellow', async () => {
  protection = protectionOf({ enabled: true, partial: true, effective: true, enabled_at: Date.now() - 90_000 })
  renderShortcuts()
  const badge = await screen.findByText('Under attack (partly) · 1m')
  expect(badge).toHaveClass('[--dot:var(--status-warn)]')
})
