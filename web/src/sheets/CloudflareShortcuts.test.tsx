import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { CloudflarePurgeResult, CloudflareSiteStatus, Site } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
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
let publicIps: string[]
let purgeResult: CloudflarePurgeResult
let purgeCalls: { method: string; path: string; body?: string }[]
let holdPurge: boolean
let releasePurge: (() => void) | null
let previewCalls: number

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  status = statusOf()
  publicIps = ['192.0.2.10']
  purgeResult = {
    zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: ['a.example.com'], accepted: true }],
    unmatched: ['other.example'],
    account_problems: [],
  }
  purgeCalls = []
  holdPurge = false
  releasePurge = null
  previewCalls = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare') {
        return new Response(JSON.stringify(status), { headers: { 'Content-Type': 'application/json' } })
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
        <SheetStackProvider>
          <CloudflareShortcuts site={site} />
        </SheetStackProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('is hidden when the main domain is not in a connected Cloudflare account', async () => {
  status = statusOf({
    domains: [
      {
        domain: 'a.example.com',
        zone_found: false,
        proxied: null,
        ssl_mode: 'unknown',
        warnings: [],
      },
    ],
  })
  renderShortcuts()
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Cloudflare' })).toBeNull())
  expect(screen.queryByText('Clear cache')).toBeNull()
})

it('shows proxy, SSL and last clear status, and All opens the Cloudflare sheet', async () => {
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  expect(section).toHaveTextContent('Proxied through Cloudflare')
  expect(section).toHaveTextContent('SSL: Full (strict)')
  expect(section).toHaveTextContent(`Last purge: ${formatDateTime('en', STATUS_TIME)}`)
  expect(section).toHaveTextContent('Accepted')
  expect(screen.queryByRole('button', { name: /under attack|bot protection/i })).toBeNull()

  fireEvent.click(screen.getByRole('button', { name: 'All' }))
  const dialog = await screen.findByRole('dialog', { name: 'Cloudflare' })
  expect(await within(dialog).findByText('Zone: example.com · Production')).toBeInTheDocument()
})

it('shows that no cache was cleared yet', async () => {
  status = statusOf({ last_purge: undefined })
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  expect(section).toHaveTextContent('Not cleared yet.')
})

it('clears the cache in one click and shows the result in place', async () => {
  holdPurge = true
  purgeResult = {
    ...purgeResult,
    account_problems: [{ account_id: 'cf_bad', account_label: 'Broken', error: 'cloudflare.token_invalid' }],
  }
  renderShortcuts()
  await screen.findByRole('region', { name: 'Cloudflare' })
  fireEvent.click(screen.getByRole('button', { name: 'Clear cache' }))
  expect(await screen.findByRole('button', { name: 'Purging…' })).toBeDisabled()
  expect(purgeCalls.some((c) => c.method === 'POST')).toBe(true)
  await act(async () => {
    releasePurge?.()
  })
  expect(await screen.findByText('example.com: purged a.example.com')).toBeInTheDocument()
  expect(screen.getByText('No Cloudflare zone matched: other.example')).toBeInTheDocument()
  expect(screen.getByText('Broken: Cloudflare refused the token. Check that it is a valid API token.')).toBeInTheDocument()
})

it('highlights Fix DNS only when DNS does not point here and opens CloudflareDnsFix', async () => {
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  const fix = within(section).getByRole('button', { name: 'Fix DNS' })
  await waitFor(() => expect(fix).toBeEnabled())
  expect(fix).toHaveAttribute('data-variant', 'default')
  expect(section).toHaveTextContent('DNS does not point to this server yet.')

  fireEvent.click(fix)
  const dialog = await screen.findByRole('dialog', { name: 'Fix DNS in Cloudflare' })
  expect(await within(dialog).findByText('Cloudflare DNS records already match this server.')).toBeInTheDocument()
  expect(previewCalls).toBe(1)
})

it('keeps Fix DNS secondary when DNS points here', async () => {
  site.domains[0]!.dns_state = 'ok'
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  expect(within(section).getByRole('button', { name: 'Fix DNS' })).toHaveAttribute('data-variant', 'outline')
  expect(section).not.toHaveTextContent('DNS does not point to this server yet.')
  site.domains[0]!.dns_state = 'nxdomain'
})

it('disables Fix DNS and explains why when the server has no public IP', async () => {
  publicIps = []
  renderShortcuts()
  const section = await screen.findByRole('region', { name: 'Cloudflare' })
  const fix = within(section).getByRole('button', { name: 'Fix DNS' })
  await waitFor(() => expect(fix).toBeDisabled())
  expect(section).toHaveTextContent('No public IP address is configured for this server, so DNS cannot be fixed here.')
  fireEvent.click(fix)
  expect(screen.queryByRole('dialog')).toBeNull()
})
