import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { CloudflareSiteStatus } from '@/api/types'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { CloudflareSitePanel } from './CloudflarePanel'

let calls: { key: string; body?: string }[]

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const raw = init?.body ? String(init.body) : undefined
      calls.push({ key: `${method} ${url.pathname}`, body: raw })
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare/protection') {
        return new Response(
          JSON.stringify({
            configured: true,
            optional_missing_permissions: [],
            attack: { available: true, reason: '', missing_permission: '', enabled: false, partial: false, effective: false, enabled_at: 0, zones: [], unmatched_domains: [] },
            bot: { available: true, reason: '', missing_permission: '', zone_id: 'z1', zone_name: 'example.com', account_id: 'cf_1', account_label: 'Production', plan: 'free', enabled: false, enabled_externally: false, managed_by_us: false, enabled_at: 0, zone_sites: [], panel_affected: false, panel_host: 'panel.example.com' },
          }),
          { headers: { 'Content-Type': 'application/json' } },
        )
      }
      if (method === 'PUT' && url.pathname === '/api/sites/s_1/cloudflare') {
        const body = JSON.parse(raw ?? '{}') as { auto_purge: boolean }
        return new Response(JSON.stringify({ auto_purge: body.auto_purge }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/purge') {
        return new Response(
          JSON.stringify({
            zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: ['a.example.com'], accepted: true }],
            unmatched: ['other.test'],
            error: 'cloudflare.api',
            account_problems: [
              { account_id: 'cf_old', account_label: 'Old', error: 'cloudflare.api' },
              { account_id: 'cf_rl', account_label: 'Limited', error: 'cloudflare.rate_limited' },
            ],
          }),
          { headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

const status: CloudflareSiteStatus = {
  configured: true,
  auto_purge: false,
  certificate_available: false,
  domains: [
    {
      domain: 'a.example.com',
      zone_found: true,
      zone_id: 'z1',
      zone_name: 'example.com',
      account_label: 'Production',
      proxied: true,
      ssl_mode: 'flexible',
      warnings: ['ssl_flexible', 'missing_permission:dns_read', 'zone_error:cloudflare.api', 'dns_error:cloudflare.timeout', 'origin_cert_unproxied'],
    },
    { domain: 'other.test', zone_found: false, proxied: null, ssl_mode: 'unknown', warnings: ['zone_missing'] },
  ],
  missing_permissions: ['ssl_read'],
  account_problems: [
    { account_id: 'cf_bad', account_label: 'Broken', error: 'cloudflare.token_invalid' },
    { account_id: 'cf_rl', account_label: 'Rate', error: 'cloudflare.rate_limited' },
  ],
  last_purge: { at: 1_766_000_000_000, status: 'accepted' },
}

const noZoneStatus: CloudflareSiteStatus = {
  ...status,
  auto_purge: false,
  domains: [{ domain: 'nomatch.test', zone_found: false, proxied: null, ssl_mode: 'unknown', warnings: [] }],
  missing_permissions: [],
  account_problems: [],
  last_purge: undefined,
}

function renderPanel(value: CloudflareSiteStatus) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <CloudflareSitePanel siteId="s_1" status={value} />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows matched zone status, warnings, permissions and last purge', async () => {
  renderPanel(status)
  expect(await screen.findByRole('button', { name: /Under attack mode/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Bot protection/ })).toBeInTheDocument()
  expect(screen.getByText('Zone: example.com · Production')).toBeInTheDocument()
  expect(screen.getByText('Proxied through Cloudflare')).toBeInTheDocument()
  expect(screen.getByText('SSL: Flexible')).toBeInTheDocument()
  expect(screen.getByText(/Cloudflare connects to this server without encryption/)).toBeInTheDocument()
  expect(screen.getByText('The token lacks the DNS: Read permission.')).toBeInTheDocument()
  expect(screen.getByText('The token is missing permissions: Zone Settings: Read.')).toBeInTheDocument()
  expect(screen.getByText('Could not read the zone status: Cloudflare returned an error.')).toBeInTheDocument()
  expect(screen.getByText('Could not read the DNS record: Cloudflare did not answer in time.')).toBeInTheDocument()
  expect(
    screen.getByText('Broken: Cloudflare refused the token. Check that it is a valid API token.'),
  ).toBeInTheDocument()
  expect(screen.getByText('Rate: Cloudflare asked to wait; try again shortly.')).toBeInTheDocument()
  expect(screen.getByText(/This domain uses the server certificate but no longer goes through Cloudflare/)).toHaveClass('text-destructive')
  expect(screen.queryByText(/other\.test/)).toBeNull()
  expect(screen.getByText(/Last purge:/)).toBeInTheDocument()
  expect(screen.getByText('Accepted')).toBeInTheDocument()
})

it('saves auto purge and shows purge results per zone', async () => {
  renderPanel(status)
  fireEvent.click(screen.getByRole('checkbox', { name: /Purge cache after each publication/ }))
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/sites/s_1/cloudflare')
    expect(put).toBeTruthy()
    expect(JSON.parse(put!.body!)).toEqual({ auto_purge: true })
  })
  fireEvent.click(screen.getByRole('button', { name: 'Purge cache now' }))
  expect(await screen.findByText('Cache cleared: a.example.com')).toBeInTheDocument()
  const problems = screen.getByRole('alert')
  expect(problems).toHaveTextContent('No Cloudflare zone matched: other.test')
  expect(problems).toHaveTextContent('Purge failed: Cloudflare returned an error.')
  expect(problems).toHaveTextContent('Old: Cloudflare returned an error.')
  expect(problems).toHaveTextContent('Limited: Cloudflare asked to wait; try again shortly.')
  expect(calls.some((c) => c.key === 'POST /api/sites/s_1/cloudflare/purge')).toBe(true)
})

it('hides auto purge and manual purge when no zone matches', () => {
  renderPanel(noZoneStatus)
  expect(screen.getByText('No domain of this site matches a connected Cloudflare zone.')).toBeInTheDocument()
  expect(screen.queryByRole('checkbox')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Purge cache now' })).toBeNull()
})

it('still lets auto purge be turned off without a zone match', async () => {
  renderPanel({ ...noZoneStatus, auto_purge: true })
  const checkbox = screen.getByRole('checkbox', { name: /Purge cache after each publication/ })
  expect(screen.queryByRole('button', { name: 'Purge cache now' })).toBeNull()
  fireEvent.click(checkbox)
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/sites/s_1/cloudflare')
    expect(put).toBeTruthy()
    expect(JSON.parse(put!.body!)).toEqual({ auto_purge: false })
  })
})
