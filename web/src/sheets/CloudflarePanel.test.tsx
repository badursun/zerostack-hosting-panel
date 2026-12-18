import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { CloudflareSiteStatus } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { CloudflareSitePanel } from './CloudflarePanel'

let calls: { key: string; body?: string }[]

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ key: `${method} ${url.pathname}`, body: init?.body ? String(init.body) : undefined })
      if (method === 'PUT' && url.pathname === '/api/sites/s_1/cloudflare') {
        return new Response(JSON.stringify({ auto_purge: true }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/purge') {
        return new Response(
          JSON.stringify({
            zones: [{ zone_id: 'z1', zone_name: 'example.com', hosts: ['a.example.com'], accepted: true }],
            unmatched: ['other.test'],
            account_problems: [{ account_id: 'cf_old', account_label: 'Old', error: 'cloudflare.api' }],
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
  domains: [
    {
      domain: 'a.example.com',
      zone_found: true,
      zone_id: 'z1',
      zone_name: 'example.com',
      account_label: 'Production',
      proxied: true,
      ssl_mode: 'flexible',
      warnings: ['ssl_flexible', 'missing_permission:dns_read', 'zone_error:cloudflare.api', 'dns_error:cloudflare.timeout'],
    },
    { domain: 'other.test', zone_found: false, proxied: null, ssl_mode: 'unknown', warnings: ['zone_missing'] },
  ],
  missing_permissions: ['ssl_read'],
  account_problems: [{ account_id: 'cf_bad', account_label: 'Broken', error: 'cloudflare.token_invalid' }],
  last_purge: { at: 1_766_000_000_000, status: 'accepted' },
}

it('shows matched zone status, warnings, permissions and last purge', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <CloudflareSitePanel siteId="s_1" status={status} />
      </QueryClientProvider>
    </I18nProvider>,
  )
  expect(screen.getByText('Zone: example.com · Production')).toBeInTheDocument()
  expect(screen.getByText('Proxied through Cloudflare')).toBeInTheDocument()
  expect(screen.getByText('SSL: Flexible')).toBeInTheDocument()
  expect(screen.getByText(/Cloudflare does not verify HTTPS/)).toBeInTheDocument()
  expect(screen.getByText('The token lacks permission to read DNS: Read.')).toBeInTheDocument()
  expect(screen.getByText('The token is missing permissions: Zone Settings: Read.')).toBeInTheDocument()
  expect(screen.getByText('Could not read the zone status: Cloudflare returned an error.')).toBeInTheDocument()
  expect(screen.getByText('Could not read the DNS record: Cloudflare did not answer in time.')).toBeInTheDocument()
  expect(
    screen.getByText('Broken: Cloudflare refused the token. Check that it is a valid API token.'),
  ).toBeInTheDocument()
  expect(screen.queryByText(/other\.test/)).toBeNull()
  expect(screen.getByText(/Last purge:/)).toBeInTheDocument()
  expect(screen.getByText('Accepted')).toBeInTheDocument()
})

it('saves auto purge and shows purge results per zone', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <CloudflareSitePanel siteId="s_1" status={status} />
      </QueryClientProvider>
    </I18nProvider>,
  )
  fireEvent.click(screen.getByRole('checkbox', { name: /Purge cache after each publication/ }))
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/sites/s_1/cloudflare')
    expect(put).toBeTruthy()
    expect(JSON.parse(put!.body!)).toEqual({ auto_purge: true })
  })
  fireEvent.click(screen.getByRole('button', { name: 'Purge cache now' }))
  expect(await screen.findByText('example.com: purged a.example.com')).toBeInTheDocument()
  expect(screen.getByText('No Cloudflare zone matched: other.test')).toBeInTheDocument()
  expect(screen.getByText('Old: Cloudflare returned an error.')).toBeInTheDocument()
  expect(calls.some((c) => c.key === 'POST /api/sites/s_1/cloudflare/purge')).toBe(true)
})
