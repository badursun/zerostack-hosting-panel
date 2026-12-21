import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, useLocation } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { SiteHealthResponse } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { HealthStrip } from './health-strip'

const answer: SiteHealthResponse = {
  summary: { total: 4, fine: 2, attention: 1, neutral: 1, red: 1, yellow: 0 },
  checking: false,
  sites: [
    { site_id: 's_1', name: 'Alpha', status: 'ok' },
    { site_id: 's_2', name: 'Beta', status: 'ok' },
    { site_id: 's_3', name: 'Gamma', status: 'red', reason: 'forms_failed' },
    { site_id: 's_4', name: 'Delta', status: 'grey', reason: 'suspended' },
  ],
}
let posts: string[] = []

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  posts = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (path === '/api/health/check' && init?.method === 'POST') posts.push(path)
      return new Response(JSON.stringify(answer), { headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function Where() {
  const loc = useLocation()
  return <output data-testid="where">{loc.pathname + loc.search}</output>
}

function show(path = '/') {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}>
          <HealthStrip />
          <Where />
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows counts, queues Check now and leads to the filtered site list', async () => {
  show('/')
  expect(await screen.findByRole('button', { name: '2 fine' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '1 needs attention' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '1 paused' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /not checked yet/ })).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '1 needs attention' }))
  expect(screen.getByTestId('where')).toHaveTextContent('/sites?show=attention')
  fireEvent.click(screen.getByRole('button', { name: 'Check now' }))
  await vi.waitFor(() => expect(posts).toEqual(['/api/health/check']))
})

it('marks the active segment from the address and clears it on a second click', async () => {
  show('/sites?show=fine')
  const fine = await screen.findByRole('button', { name: '2 fine' })
  expect(fine).toHaveAttribute('aria-pressed', 'true')
  fireEvent.click(fine)
  expect(screen.getByTestId('where')).toHaveTextContent(/^\/sites$/)
  expect(fine).toHaveAttribute('aria-pressed', 'false')
})

it('shows paused and not-checked counts separately and filters each', async () => {
  answer.summary = { total: 5, fine: 2, attention: 1, neutral: 2, paused: 1, unchecked: 1, red: 1, yellow: 0 }
  answer.sites = [...answer.sites, { site_id: 's_5', name: 'Epsilon', status: 'grey', reason: 'not_checked' }]
  show('/sites?show=neutral')
  expect(await screen.findByRole('button', { name: '1 paused' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '1 not checked yet' })).toBeInTheDocument()
  // The old neutral link still shows both kinds (the list filters on grey status).
  expect(screen.getByTestId('where')).toHaveTextContent('/sites?show=neutral')
  fireEvent.click(screen.getByRole('button', { name: '1 not checked yet' }))
  expect(screen.getByTestId('where')).toHaveTextContent('/sites?show=unchecked')
})
