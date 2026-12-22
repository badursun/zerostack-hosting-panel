import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { chooseOption } from '@/test/choose'
import { AuditSettingsSection } from './AuditSettings'

type Handler = (method: string, body?: string) => unknown
let routes: Record<string, Handler>
let calls: { key: string; body?: string }[]

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const key = `${method} ${url.pathname}${url.search}`
      calls.push({ key, body: init?.body ? String(init.body) : undefined })
      const handler = Object.entries(routes).find(([pattern]) => {
        if (pattern.endsWith('*')) return `${method} ${url.pathname}`.startsWith(pattern.slice(0, -1))
        return pattern === key || pattern === `${method} ${url.pathname}`
      })?.[1]
      const body = handler ? handler(method, init?.body ? String(init.body) : undefined) : { error: { code: 'request.not_found' } }
      return new Response(JSON.stringify(body), {
        status: handler ? 200 : 404,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderSettings() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <AuditSettingsSection />
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('lists archives and confirms a shorter retention with the affected count', async () => {
  const settings = { retention_days: 90, allowed_days: [30, 90, 180, 365], source: 'panel', without_storage: 'keep', archive: { configured: true } }
  routes = {
    'GET /api/audit/settings': () => settings,
    'PUT /api/audit/settings': (_method, body) => ({ ...settings, ...JSON.parse(body ?? '{}') }),
    'GET /api/audit/archives': () => ({
      configured: true,
      archives: [{ name: '2026-11.jsonl.gz.enc', month: '2026-11', first_id: 1, last_id: 10, size: 2048, modified: '2026-12-01T00:00:00Z' }],
    }),
    'GET /api/audit/retention/impact': () => ({ affected: 5 }),
  }
  renderSettings()
  const daysSelect = await screen.findByLabelText('Keep entries for')
  expect(screen.getByText('Audit log retention')).toBeInTheDocument()
  expect(await screen.findByText('2026-11.jsonl.gz.enc')).toBeInTheDocument()
  const download = screen.getByRole('link', { name: 'Download' })
  expect(download).toHaveAttribute('href', '/api/audit/archives/2026-11.jsonl.gz.enc')
  expect(download).toHaveAttribute('download')

  await chooseOption(daysSelect, '30 days')
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Shorten audit log retention')).toBeInTheDocument()
  expect(screen.getByText('5 entries older than 30 days will be deleted.')).toBeInTheDocument()
  const confirm = screen.getByRole('button', { name: 'Shorten and delete' })
  expect(confirm).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Type 30 to confirm'), { target: { value: '30' } })
  expect(confirm).toBeEnabled()
  fireEvent.click(confirm)
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/audit/settings')
    expect(put).toBeTruthy()
    expect(JSON.parse(put!.body!)).toEqual({ retention_days: 30, without_storage: 'keep' })
  })
})

it('keeps the days read-only when the environment sets them, and asks before dropping kept entries', async () => {
  routes = {
    'PUT /api/audit/settings': () => ({ retention_days: 45, allowed_days: [30, 90, 180, 365], source: 'env', without_storage: 'delete', archive: { configured: false }, waiting: 0 }),
    'GET /api/audit/settings': () => ({
      retention_days: 45,
      allowed_days: [30, 90, 180, 365],
      source: 'env',
      without_storage: 'keep',
      archive: { configured: false },
      waiting: 2,
    }),
    'GET /api/audit/archives': () => ({ archives: [] }),
  }
  renderSettings()
  expect(await screen.findByLabelText('Keep entries for')).toBeDisabled()
  expect(screen.getByLabelText('Keep entries for')).toHaveTextContent('45 days')
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(screen.getByText(/environment file/)).toBeInTheDocument()
  expect(screen.getAllByText(/Backup storage is not connected/).length).toBeGreaterThan(0)
  expect(screen.getByText('2 entries are past the retention period and are waiting for backup storage to be connected.')).toBeInTheDocument()

  await chooseOption(screen.getByLabelText('Without archive storage'), 'Delete them without archiving')
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Delete entries without an archive')).toBeInTheDocument()
  expect(screen.getByText('2 entries older than 45 days will be deleted.')).toBeInTheDocument()
  expect(calls.some((c) => c.key === 'PUT /api/audit/settings')).toBe(false)
  fireEvent.change(screen.getByLabelText('Type 45 to confirm'), { target: { value: '45' } })
  fireEvent.click(screen.getByRole('button', { name: 'Delete entries' }))
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/audit/settings')
    expect(JSON.parse(put!.body!)).toEqual({ without_storage: 'delete' })
  })
})

it('explains that entries are kept when archive storage is not connected', async () => {
  const settings = { retention_days: 90, allowed_days: [30, 90, 180, 365], source: 'panel', without_storage: 'keep', archive: { configured: false } }
  routes = {
    'GET /api/audit/settings': () => settings,
    'PUT /api/audit/settings': (_method, body) => ({ ...settings, ...JSON.parse(body ?? '{}') }),
    'GET /api/audit/archives': () => ({ configured: false, archives: [] }),
    'GET /api/audit/retention/impact': () => ({ affected: 5 }),
  }
  renderSettings()
  await chooseOption(await screen.findByLabelText('Keep entries for'), '30 days')
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Shorten audit log retention')).toBeInTheDocument()
  expect(screen.getByText('5 entries older than 30 days will be kept until archive storage is connected.')).toBeInTheDocument()
  const keep = screen.getByRole('button', { name: 'Shorten retention' })
  expect(keep).toBeEnabled()
  fireEvent.click(keep)
  await waitFor(() => {
    const put = calls.find((c) => c.key === 'PUT /api/audit/settings')
    expect(put).toBeTruthy()
    expect(JSON.parse(put!.body!)).toEqual({ retention_days: 30, without_storage: 'keep' })
  })
})
