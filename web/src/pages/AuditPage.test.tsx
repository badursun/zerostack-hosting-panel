import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { I18nProvider } from '@/i18n/provider'
import { emptyAuditFilters, readAuditFilters, writeAuditFilters } from '@/lib/audit'
import { chooseOption } from '@/test/choose'
import { ToastProvider } from '@/ui/toast'
import { AuditPage } from './AuditPage'

type Handler = (url: URL) => unknown
let routes: Record<string, Handler>
let calls: string[]

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = new URL(input, 'http://localhost')
      const key = `${url.pathname}${url.search}`
      calls.push(key)
      const handler = Object.entries(routes).find(([pattern]) => {
        if (pattern.endsWith('*')) return url.pathname.startsWith(pattern.slice(0, -1))
        return pattern === key || pattern === url.pathname
      })?.[1]
      const body = handler ? handler(url) : { error: { code: 'request.not_found' } }
      return new Response(JSON.stringify(body), {
        status: handler ? 200 : 404,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderPage(path = '/audit') {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}>
          <ToastProvider>
            <SheetStackProvider>
              <AuditPage />
            </SheetStackProvider>
          </ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows readable actions, site names, details and loads older pages by cursor', async () => {
  routes = {
    '/api/sites': () => ({ sites: [{ id: 's_1', name: 'Alpha' }] }),
    '/api/audit*': (url) =>
      url.searchParams.get('cursor') === 'c1'
        ? {
            entries: [
              {
                id: 1,
                at: '2026-12-18T09:00:00Z',
                actor: 'admin',
                ip: '10.0.0.2',
                action: 'auth.login',
                target: '',
                result: 'denied',
                details: { reason: 'rate_limited' },
              },
            ],
            next_cursor: null,
          }
        : {
            entries: [
              {
                id: 2,
                at: '2026-12-18T10:00:00Z',
                actor: 'admin',
                ip: '10.0.0.1',
                action: 'site.create',
                target: 's_1',
                result: 'ok',
                details: { files: 3, source: 'url', calls: 2, input_tokens: 10, ms: 276 },
              },
            ],
            next_cursor: 'c1',
          },
  }
  renderPage()
  expect(await screen.findByText('Create site')).toBeInTheDocument()
  expect((await screen.findAllByText('Alpha')).length).toBeGreaterThan(0)
  // The row stays short; everything else is in the entry's own sheet.
  expect(screen.queryByText('File count')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Details' }))
  const sheet = within(await screen.findByRole('dialog', { name: 'Create site' }))
  const value = (label: string) => sheet.getByText(label).nextElementSibling?.textContent
  expect(value('User')).toBe('admin')
  expect(value('IP address')).toBe('10.0.0.1')
  expect(value('Site')).toBe('Alpha')
  expect(value('Target')).toBe('s_1')
  expect(value('Action name in the log')).toBe('site.create')
  expect(value('File count')).toBe('3')
  expect(value('Source')).toBe('From a URL')
  // The agent's numbers are named too, not shown by their raw key.
  expect(value('Model calls')).toBe('2')
  expect(value('Input tokens')).toBe('10')
  expect(value('Duration in milliseconds')).toBe('276')
  expect(sheet.getByRole('button', { name: 'Copy: IP address' })).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Close' }))
  fireEvent.click(screen.getByRole('button', { name: 'Older' }))
  expect(await screen.findByText('Sign in')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Details' }))
  expect(await screen.findByText('Too many sign-in attempts')).toBeInTheDocument()
  expect(calls.some((c) => c.includes('cursor=c1'))).toBe(true)
})

it('keeps filters in the address bar and queries the API with them', async () => {
  routes = {
    '/api/sites': () => ({ sites: [] }),
    '/api/audit*': () => ({ entries: [], next_cursor: null }),
  }
  renderPage('/audit?result=failed&action=site.delete')
  expect(await screen.findByText('No entries match these filters.')).toBeInTheDocument()
  await waitFor(() => {
    const url = calls.find((c) => c.startsWith('/api/audit?'))!
    const query = new URL(url, 'http://localhost').searchParams
    expect(query.get('action')).toBe('site.delete')
    expect(query.get('result')).toBe('failed')
    expect(query.get('limit')).toBe('50')
  })
  await chooseOption(screen.getByLabelText('Action'), 'Sign in')
  await waitFor(() => {
    const last = calls.toReversed().find((c) => c.startsWith('/api/audit?'))!
    const query = new URL(last, 'http://localhost').searchParams
    expect(query.get('action')).toBe('auth.login')
    expect(query.get('result')).toBe('failed')
  })
})

it('offers older entries when a search page is empty but a cursor remains', async () => {
  routes = {
    '/api/sites': () => ({ sites: [] }),
    '/api/audit*': (url) =>
      url.searchParams.get('cursor') === 'c2'
        ? {
            entries: [
              {
                id: 1,
                at: '2026-12-18T09:00:00Z',
                actor: 'admin',
                ip: '10.0.0.2',
                action: 'site.delete',
                target: '',
                result: 'ok',
                details: {},
              },
            ],
            next_cursor: '',
          }
        : { entries: [], next_cursor: 'c2' },
  }
  renderPage('/audit?q=history')
  expect(await screen.findByText('No matches on this page. Older entries may have some.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Older' }))
  expect(await screen.findByText('Delete site')).toBeInTheDocument()
  expect(calls.some((c) => c.includes('cursor=c2'))).toBe(true)
})

it('keeps a space while a search is typed', () => {
  const params = writeAuditFilters(new URLSearchParams(), { ...emptyAuditFilters, q: 'a ' })
  expect(readAuditFilters(params).q).toBe('a ')
  expect(writeAuditFilters(new URLSearchParams(), { ...emptyAuditFilters, q: '  ' }).has('q')).toBe(false)
})

it('names each site state change and separates the action from its target', async () => {
  const stateEntry = (id: number, state: string) => ({
    id,
    at: `2026-12-18T10:0${id}:00Z`,
    actor: 'admin',
    ip: '10.0.0.1',
    action: 'site.state',
    target: 's_1',
    result: 'ok',
    details: { state },
  })
  routes = {
    '/api/sites': () => ({ sites: [{ id: 's_1', name: 'Alpha' }] }),
    '/api/audit*': () => ({
      entries: [stateEntry(4, 'active'), stateEntry(3, 'maintenance'), stateEntry(2, 'active'), stateEntry(1, 'suspended')],
      next_cursor: null,
    }),
  }
  renderPage()
  expect(await screen.findByText('Site suspended')).toBeInTheDocument()
  expect(screen.getByText('Site resumed')).toBeInTheDocument()
  expect(screen.getByText('Maintenance started')).toBeInTheDocument()
  expect(screen.getByText('Maintenance ended')).toBeInTheDocument()
  expect(screen.getAllByText('Alpha')).toHaveLength(4)
  const row = screen.getByText('Site suspended').closest('li')!
  expect(within(row).getByText('Alpha')).toBeInTheDocument()
})

it('names the site agent and MCP clients, with the recorded name in the details', async () => {
  const entry = (id: number, actor: string) => ({ id, at: '2026-12-18T10:00:00Z', actor, ip: '', action: 'file.write', target: 's_1', result: 'ok', details: {} })
  routes = {
    '/api/sites': () => ({ sites: [{ id: 's_1', name: 'Alpha' }] }),
    '/api/audit*': () => ({ entries: [entry(3, 'agent:0123abcd'), entry(2, 'mcp:Laptop'), entry(1, 'admin')], next_cursor: null }),
  }
  renderPage()
  const row = (await screen.findByText('Site agent')).closest('li')!
  expect(within(row).getByText('Site agent').textContent).toBe('Site agent · Alpha')
  expect(screen.getByText('MCP · Laptop')).toBeInTheDocument()
  expect(screen.getByText('admin')).toBeInTheDocument()
  expect(screen.queryByText(/0123abcd/)).toBeNull()
  fireEvent.click(within(row).getByRole('button', { name: 'Details' }))
  const sheet = within(await screen.findByRole('dialog', { name: 'Save file' }))
  expect(sheet.getByText('User name in the log').nextElementSibling?.textContent).toBe('agent:0123abcd')
})
