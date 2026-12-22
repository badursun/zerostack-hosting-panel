import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { chooseOption } from '@/test/choose'
import { MailLogPage } from './MailLogPage'

const entry = (id: number) => ({ id, started_at: 1_766_000_000_000 + id, provider: 'smtp', attempt_no: 1, outcome: 'accepted', recipient: `r${id}@example.com`, subject: `Subject ${id}` })
let calls: URL[]

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = new URL(input, 'http://localhost')
      let body: unknown = { sites: [] }
      if (url.pathname === '/api/mail/log') {
        calls.push(url)
        body = url.searchParams.get('cursor') === '2' ? { entries: [entry(1)], next_cursor: '' } : { entries: [entry(3), entry(2)], next_cursor: '2' }
      }
      return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

it('shows one page at a time and starts again when a filter changes', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={['/mail-log?provider=smtp']}>
          <MailLogPage />
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
  expect(await screen.findByText('Subject 3')).toBeInTheDocument()
  expect(calls[0]!.searchParams.get('provider')).toBe('smtp')
  fireEvent.click(screen.getByRole('button', { name: 'Older' }))
  expect(await screen.findByText('Subject 1')).toBeInTheDocument()
  expect(screen.queryByText('Subject 3')).toBeNull()
  expect(screen.getByRole('button', { name: 'Older' })).toBeDisabled()
  await chooseOption(screen.getByLabelText('Result'), 'Uncertain')
  expect(await screen.findByText('Page 1')).toBeInTheDocument()
  await waitFor(() => expect(calls.at(-1)!.searchParams.get('outcome')).toBe('timeout'))
  expect(calls.at(-1)!.searchParams.has('cursor')).toBe(false)
})
