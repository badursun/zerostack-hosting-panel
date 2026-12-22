import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Site, SiteHealthResponse } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { SitesPage } from './SitesPage'

const sites: Site[] = Array.from({ length: 21 }, (_, i) => {
  const n = String(i + 1).padStart(2, '0')
  return {
    id: `s_${n}`,
    name: `Site ${n}`,
    state: 'active',
    opens_on: '2026-01-01',
    expires_on: '2027-01-01',
    renewal: 'ok',
    days_left: 365,
    generation: 1,
    // Site 01 sits behind Cloudflare's proxy: the visitor's edge certificate is valid while the
    // origin has no matching certificate (SSL mode Full), which is ready, not pending.
    domains: [
      {
        name: `s${n}.example.com`,
        display: `s${n}.example.com`,
        primary: true,
        redirect: false,
        proxy_state: 'applied',
        tls_state: 'ready',
        dns_state: i === 0 ? 'proxied' : 'ok',
        ...(i === 0 ? { tls_edge_state: 'ready', tls_origin_state: 'mismatch' } : {}),
      },
    ],
    created_at: i,
    updated_at: i,
  }
})
const health: SiteHealthResponse = {
  summary: { total: 21, fine: 20, attention: 1, neutral: 0, red: 1, yellow: 0 },
  checking: false,
  sites: sites.map((s) =>
    s.id === 's_05'
      ? { site_id: s.id, name: s.name, domain: 's05.example.com', status: 'red', reason: 'forms_failed' }
      : { site_id: s.id, name: s.name, domain: `${s.id}.example.com`, status: 'ok' },
  ),
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) => {
      const body = path.startsWith('/api/health/sites') ? health : path.startsWith('/api/sites') ? { sites } : {}
      return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function show(path: string) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}>
          <SitesPage />
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('pages the list and shows the health sign and reason of each site', async () => {
  show('/sites')
  expect(await screen.findAllByText('Site 01')).not.toHaveLength(0)
  expect(await screen.findAllByText('Form messages failed')).not.toHaveLength(0)
  expect(screen.getByRole('status')).toHaveTextContent('Page 1 of 2')
  expect(screen.queryAllByText('Site 21')).toHaveLength(0)
  screen.getByRole('button', { name: /Next/ }).click()
  expect(await screen.findAllByText('Site 21')).not.toHaveLength(0)
  expect(screen.getByRole('status')).toHaveTextContent('Page 2 of 2')
  expect(screen.queryAllByText('Site 01')).toHaveLength(0)
})

it('filters by a health sign from the address and shows the short reason', async () => {
  show('/sites?show=attention')
  expect(await screen.findAllByText('Site 05')).not.toHaveLength(0)
  expect(screen.getAllByText('Form messages failed')).not.toHaveLength(0)
  expect(screen.queryAllByText('Site 01')).toHaveLength(0)
  expect(screen.queryAllByText('Site 21')).toHaveLength(0)
  expect(screen.queryByRole('navigation', { name: 'Pages' })).toBeNull()
})

it('shows a proxied domain with a valid edge certificate and origin mismatch as ready and fine', async () => {
  localStorage.setItem('zerostack.language', 'tr')
  show('/sites')
  const row = (await screen.findAllByRole('row')).find((r) => r.textContent?.includes('Site 01'))
  expect(row).toBeTruthy()
  const badge = within(row!).getByText('Cloudflare üzerinden hazır')
  expect(badge.className).toContain('--status-ok')
  expect(within(row!).getByText('İyi')).toBeInTheDocument()
  expect(screen.queryByText('SSL hazırlanıyor')).toBeNull()
  expect(screen.queryByText('SSL sertifikası eksik')).toBeNull()
})
