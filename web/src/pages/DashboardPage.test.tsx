import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Dashboard, Site, TrafficView } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { niceMax } from '@/ui/charts'
import { DashboardPage } from './DashboardPage'

let answer: Dashboard
const site = { id: 's_1', name: 'Alpha', state: 'active', expires_on: '2026-12-01', domains: [] } as unknown as Site
const view = (points: number, requests: number): TrafficView => ({
  requests: points * requests, bytes: 2048, errors: requests, failures: 0,
  points: Array.from({ length: points }, (_, i) => ({ at: i * 3600_000, requests, bytes: 1024 })),
  busiest: requests ? [{ id: 's_1', name: 'Alpha', requests, bytes: 1024 }] : [],
})

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  answer = {
    sites: { total: 4, active: 2, suspended: 1, maintenance: 1 },
    renewals: { ok: 2, due_soon: 1, expired: 1 },
    traffic: { day: view(24, 10), week: view(7, 1000), month: view(30, 0) },
    server: { points: [{ at: 1, cpu: 10, mem_used: 1, mem_total: 2, disk_used: 95, disk_total: 100 }], jobs: 0 },
    ending: [{ id: 's_1', name: 'Alpha', domain: 'alpha.example.com', expires_on: '2026-12-01', days_left: -3, owner_told: true }],
    events: [{ kind: 'forms_failed', site_id: 's_1', name: 'Alpha', count: 2 }],
    heat: Array.from({ length: 7 }, () => Array.from({ length: 24 }, () => 0)),
    connections: [],
  }
  vi.stubGlobal('fetch', vi.fn(async (path: string) => new Response(JSON.stringify(path === '/api/dashboard' ? answer : path.startsWith('/api/sites/s_1/extend') ? { extension: { from: '2026-12-01', to: '2027-12-01' } } : path === '/api/sites' ? { sites: [site] } : path === '/api/health/sites' ? { summary: { total: 4, fine: 1, attention: 2, neutral: 1, red: 1, yellow: 1 }, sites: [], checking: false } : { accounts: [] }), { headers: { 'Content-Type': 'application/json' } })))
})
afterEach(() => vi.unstubAllGlobals())

function show() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <ToastProvider>
            <DashboardPage />
          </ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the numbers, leads to the filtered list and changes the period', async () => {
  show()
  expect(await screen.findByRole('link', { name: /End within 30 days/ })).toHaveAttribute('href', '/sites?show=due_soon')
  expect(screen.getByText('2 active · 1 suspended · 1 in maintenance')).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: /2 need attention/ })).toBeInTheDocument()
  expect(within(screen.getByRole('table', { name: 'Traffic' })).getAllByRole('row')).toHaveLength(25)
  expect(screen.getByText('4.2%')).toBeInTheDocument()
  expect(screen.getByText('95%')).toBeInTheDocument()
  // The server lines have their lowest, highest and last value in words.
  expect(screen.getByText('Processor: lowest 10%, highest 10%, last 10%.')).toBeInTheDocument()
  expect(screen.getByText('Memory: lowest 50%, highest 50%, last 50%.')).toBeInTheDocument()
  expect(screen.getByText('Disk: lowest 95%, highest 95%, last 95%.')).toBeInTheDocument()
  expect(screen.getByText('Owner was told')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /2 form messages not delivered/ })).toBeInTheDocument()
  // Extending asks first and says the new date.
  fireEvent.click(await screen.findByRole('button', { name: 'Extend by 1 year: Alpha' }))
  expect(await screen.findByText(/Dec 1, 2027/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  fireEvent.click(screen.getByRole('button', { name: '7 days' }))
  expect(within(screen.getByRole('table', { name: 'Traffic' })).getAllByRole('row')).toHaveLength(8)
  fireEvent.click(screen.getByRole('button', { name: '30 days' }))
  expect(screen.getByText('No requests in this period yet.')).toBeInTheDocument()
})

it('starts with the first site on an empty installation', async () => {
  answer.sites = { total: 0, active: 0, suspended: 0, maintenance: 0 }
  show()
  expect(await screen.findByText('No sites yet')).toBeInTheDocument()
  expect(screen.getAllByRole('button', { name: 'New site' })).toHaveLength(2)
  expect(screen.queryByRole('table')).toBeNull()
})

it('summarises each server line with lowest, highest and last values', async () => {
  answer.server.points = [
    { at: 1, cpu: 10, mem_used: 1, mem_total: 4, disk_used: 20, disk_total: 100 },
    { at: 2, cpu: 60, mem_used: 2, mem_total: 4, disk_used: 90, disk_total: 100 },
    { at: 3, cpu: 30, mem_used: 1, mem_total: 4, disk_used: 50, disk_total: 100 },
  ]
  show()
  expect(await screen.findByText('Processor: lowest 10%, highest 60%, last 30%.')).toBeInTheDocument()
  expect(screen.getByText('Memory: lowest 25%, highest 50%, last 25%.')).toBeInTheDocument()
  expect(screen.getByText('Disk: lowest 20%, highest 90%, last 50%.')).toBeInTheDocument()
})

it('ends the axis at a round number', () => {
  expect([0, 4, 5, 17, 40, 41, 99, 1234].map(niceMax)).toEqual([4, 4, 5, 20, 40, 50, 100, 2000])
})

it('shows the time of the last server sample, and waits while there is no valid one', async () => {
  const at = new Date(2026, 11, 24, 20, 11).getTime()
  answer.server.points = [{ at, cpu: 10, mem_used: 1, mem_total: 2, disk_used: 50, disk_total: 100 }]
  show()
  const time = new Intl.DateTimeFormat('en', { hour: '2-digit', minute: '2-digit' }).format(new Date(at))
  expect(await screen.findByText(`at ${time}`)).toBeInTheDocument()
})

it('waits for the first numbers while no sample has read anything', async () => {
  answer.server.points = [{ at: 1, cpu: -1, mem_used: 0, mem_total: 0, disk_used: 0, disk_total: 0 }]
  show()
  expect(await screen.findByText('The first numbers come within a few minutes.')).toBeInTheDocument()
  expect(screen.queryByText(/^at /)).toBeNull()
})
