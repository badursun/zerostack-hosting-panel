import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, useLocation } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Dashboard, TrafficView } from '@/api/types'
import { SidebarProvider } from '@/components/ui/sidebar'
import { I18nProvider } from '@/i18n/provider'
import { SidebarBusiest, SidebarConnections, SidebarTraffic, SitesBadge } from './SidebarLive'

let answer: Dashboard
beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  const none: TrafficView = { requests: 0, bytes: 0, errors: 0, failures: 0, points: [], busiest: [] }
  const heat: number[][] = Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (__, h) => (d === 6 && h > 10 ? -1 : 0)))
  heat[6]![10] = 1234
  answer = {
    sites: { total: 4, active: 4, suspended: 0, maintenance: 0 },
    renewals: { ok: 4, due_soon: 0, expired: 0 },
    traffic: {
      day: none,
      month: none,
      week: {
        ...none, requests: 5678,
        points: Array.from({ length: 7 }, (_, i) => ({ at: new Date(2026, 2, 4 + i).getTime(), requests: 0, bytes: 0 })),
        busiest: ['Alpha', 'Beta', 'Gamma', 'Delta'].map((name, i) => ({ id: `s_${i}`, name, requests: 2000 - i, bytes: 1, days: [1, 2, 3, 4, 5, 6, 7] })),
      },
    },
    server: { points: [], jobs: 0 },
    ending: [],
    events: [],
    heat,
    connections: [{ kind: 'cloudflare', state: 'ok' }, { kind: 'backups', state: 'problem' }, { kind: 'mail', state: 'off' }],
  }
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }))
  vi.stubGlobal('fetch', vi.fn(async (path: string) => new Response(JSON.stringify(path === '/api/dashboard' ? answer : { summary: { total: 4, fine: 3, attention: 1, neutral: 0, red: 0, yellow: 1 }, sites: [], checking: false }), { headers: { 'Content-Type': 'application/json' } })))
})
afterEach(() => vi.unstubAllGlobals())

function Place() {
  const { pathname, search } = useLocation()
  return <output>{pathname + search}</output>
}

function show() {
  return render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={['/audit']}>
          <SidebarProvider>
            <SidebarTraffic />
            <SidebarBusiest />
            <SidebarConnections />
            <SitesBadge count={4} />
            <Place />
          </SidebarProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the week and the hour that is pointed at', async () => {
  const { container } = show()
  const card = await screen.findByRole('link', { name: 'Last 7 days: 5,678 requests. Open the overview.' })
  const hours = container.querySelectorAll('[data-hour]')
  expect(hours).toHaveLength(7 * 24)
  fireEvent.pointerEnter(hours[6 * 24 + 10]!)
  expect(card).toHaveTextContent('1,234Tue 10:00')
  // An hour that has not come yet has no number.
  fireEvent.pointerEnter(hours[6 * 24 + 11]!)
  expect(card).toHaveTextContent('5,678')
  expect(await screen.findByTitle('1 of 4 sites needs attention')).toBeInTheDocument()
  const sign = screen.getByRole('img', { name: '1 of 4 sites needs attention' })
  expect(sign).toBeInTheDocument()
  expect(sign.parentElement).toHaveTextContent(/^1$/)
  // The week is described in words: each day's total and its busiest hour, not a hidden grid.
  const description = document.getElementById(card.getAttribute('aria-describedby')!)
  expect(description).not.toBeNull()
  expect(description).toHaveTextContent('Wed: 0 requests, busiest 00:00')
  expect(description).toHaveTextContent('Tue: 1,234 requests, busiest 10:00')
  expect(description?.querySelector('table')).toBeNull()
})

it('opens the busiest sites and the settings of a service', async () => {
  show()
  const sites = await screen.findByRole('list', { name: 'Busiest sites' })
  expect(within(sites).getAllByRole('button')).toHaveLength(3)
  fireEvent.click(within(sites).getByRole('button', { name: 'Beta: 1,999 requests in 7 days' }))
  expect(screen.getByRole('status')).toHaveTextContent('/audit?site=s_1')
  expect(screen.getByRole('link', { name: 'Cloudflare: Working' })).toHaveAttribute('href', '/settings/cloudflare')
  expect(screen.getByRole('link', { name: 'Backup storage: Needs a look' })).toHaveAttribute('href', '/settings/backups')
  expect(screen.getByRole('link', { name: 'E-mail: Not connected' })).toHaveAttribute('href', '/settings/mail')
})

it('has no numbers before the first site', async () => {
  answer.sites.total = 0
  answer.traffic.week.busiest = []
  show()
  expect(await screen.findByRole('list', { name: 'Connections' })).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: /Last 7 days/ })).toBeNull()
  expect(screen.queryByRole('list', { name: 'Busiest sites' })).toBeNull()
})

it('shows the total site count when none need attention', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify({ summary: { total: 4, fine: 4, attention: 0, neutral: 0, red: 0, yellow: 0 }, sites: [], checking: false }), { headers: { 'Content-Type': 'application/json' } })),
  )
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <SitesBadge count={4} />
      </QueryClientProvider>
    </I18nProvider>,
  )
  await waitFor(() => expect(screen.getByText('4')).toBeInTheDocument())
  expect(screen.queryByRole('img')).toBeNull()
})
