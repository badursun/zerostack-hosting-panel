import { render, screen } from '@testing-library/react'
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
    domains: [{ name: `s${n}.example.com`, display: `s${n}.example.com`, primary: true, redirect: false, proxy_state: 'applied', tls_state: 'ready', dns_state: 'ok' }],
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
  expect(await screen.findByText('Site 01')).toBeInTheDocument()
  expect(screen.getByRole('status')).toHaveTextContent('Page 1 of 2')
  expect(screen.queryByText('Site 21')).toBeNull()
  screen.getByRole('button', { name: /Next/ }).click()
  expect(await screen.findByText('Site 21')).toBeInTheDocument()
  expect(screen.getByRole('status')).toHaveTextContent('Page 2 of 2')
  expect(screen.queryByText('Site 01')).toBeNull()
  // The health strip is over the list with fine and need-a-look counts.
  expect(await screen.findByRole('region', { name: 'Site health' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '20 fine' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '1 needs a look' })).toBeInTheDocument()
})

it('filters by a health sign from the address and shows the short reason', async () => {
  show('/sites?show=attention')
  expect(await screen.findByText('Site 05')).toBeInTheDocument()
  expect(screen.getByText('Form messages failed')).toBeInTheDocument()
  expect(screen.queryByText('Site 01')).toBeNull()
  expect(screen.queryByText('Site 21')).toBeNull()
  expect(screen.getByRole('status')).toHaveTextContent('Page 1 of 1')
})
